package hub

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
)

type Event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Version    string    `json:"version"`
	OccurredAt time.Time `json:"occurred_at"`
	Data       EventData `json:"data"`
}

type EventData struct {
	PaymentID       string            `json:"payment_intent_id"`
	ApplicationID   string            `json:"application_id"`
	MerchantID      string            `json:"merchant_id"`
	BusinessOrderNo string            `json:"business_order_no"`
	Amount          int64             `json:"amount"`
	Currency        string            `json:"currency"`
	PaymentStatus   domain.Status     `json:"payment_status"`
	OperationID     string            `json:"operation_id"`
	Commission      domain.Commission `json:"commission"`
}

func (h *Service) Event(ctx context.Context, tx pgx.Tx, p *domain.Payment, eventType, operationID string) error {
	p.Refresh()
	a, err := store.App(ctx, tx, p.ApplicationID)
	if err != nil {
		return err
	}
	e := Event{ID: domain.NewID("evt"), Type: eventType, Version: "2026-01", OccurredAt: time.Now().UTC(), Data: EventData{PaymentID: p.ID, ApplicationID: p.ApplicationID, MerchantID: p.MerchantID, BusinessOrderNo: p.BusinessOrderNo, Amount: p.Amount, Currency: p.Currency, PaymentStatus: p.Status, OperationID: operationID, Commission: p.Commission}}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	status := "PENDING"
	if a.WebhookURL == "" {
		status = "DISABLED"
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox(id,application_id,event_key,event_type,body,webhook_url,webhook_secret,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(event_key) DO NOTHING`, e.ID, a.ID, eventType+":"+operationID, eventType, b, a.WebhookURL, a.WebhookSecret, status)
	return err
}

func ValidateResult(p *domain.Payment, o *domain.Operation, r provider.Result) error {
	b := p.Snapshot.Binding
	if r.SPMchID != b.SPMchID || r.SubMchID != b.SubMchID {
		return errors.New("渠道证据的收款商户与订单不一致")
	}
	if r.Currency != "CNY" || r.Amount != o.Amount || r.Total != p.Amount {
		return errors.New("渠道证据的金额或币种与原操作不一致")
	}
	if o.Kind == domain.Pay {
		if r.SPAppID != b.SPAppID || r.SubAppID != b.SubAppID {
			return errors.New("渠道证据的 AppID 与订单不一致")
		}
		if r.Status == domain.Succeeded && r.TransactionID == "" {
			return errors.New("成功支付缺少渠道交易号")
		}
	}
	if p.TransactionID != "" && r.TransactionID != "" && r.TransactionID != p.TransactionID {
		return errors.New("渠道交易号与历史证据不一致")
	}
	if len(r.Evidence) == 0 || !json.Valid(r.Evidence) {
		return errors.New("渠道结果缺少有效证据")
	}
	if r.Status == domain.Succeeded && o.Kind != domain.Close && o.Kind != domain.Unfreeze && r.OccurredAt.IsZero() {
		return errors.New("成功资金记录缺少渠道实际完成时间")
	}
	return nil
}

func (h *Service) ApplyResult(ctx context.Context, tx pgx.Tx, p *domain.Payment, operationID string, r provider.Result) error {
	var o *domain.Operation
	for i := range p.Operations {
		if p.Operations[i].ID == operationID {
			o = &p.Operations[i]
			break
		}
	}
	if o == nil {
		return errors.New("资金操作不存在")
	}
	if err := ValidateResult(p, o, r); err != nil {
		return err
	}
	if o.Kind == domain.Close && r.Status == domain.Failed && r.Reason == "PAYMENT_ALREADY_SUCCEEDED" && r.TransactionID != "" {
		pay := p.Find(domain.Pay)
		if pay == nil {
			return errors.New("原支付操作不存在")
		}
		paid := r
		paid.Status = domain.Succeeded
		paid.Amount = p.Amount
		paid.Reason = ""
		if err := h.ApplyResult(ctx, tx, p, pay.ID, paid); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "INSERT INTO operation_evidence(operation_id,body) VALUES($1,$2)", o.ID, r.Evidence); err != nil {
		return err
	}
	if o.Status == domain.Succeeded || ((o.Status == domain.Closed || o.Status == domain.Failed) && r.Status != domain.Succeeded) {
		return nil
	}
	old := o.Status
	o.Status = r.Status
	o.Evidence = r.Evidence
	o.UpdatedAt = time.Now().UTC()
	o.LastError = r.Reason
	if len(r.Launch) > 0 {
		o.Launch = r.Launch
	}
	if !r.Status.Terminal() {
		return nil
	}
	eventType := ""
	if r.Status == domain.Succeeded {
		switch o.Kind {
		case domain.Pay:
			p.Status = domain.Succeeded
			p.TransactionID = r.TransactionID
			paidAt := r.OccurredAt
			if paidAt.IsZero() {
				paidAt = time.Now().UTC()
			}
			p.PaidAt = &paidAt
			due := paidAt.Add(time.Duration(p.Snapshot.Agreement.DelaySeconds) * time.Second)
			p.SplitDueAt = &due
			deadline := paidAt.Add(29 * 24 * time.Hour)
			p.FreezeDeadline = &deadline
			eventType = "payment.succeeded"
		case domain.Refund:
			eventType = "refund.succeeded"
		case domain.Split:
			eventType = "commission.collected"
		case domain.Return:
			eventType = "commission.returned"
		case domain.Unfreeze:
			eventType = "funds.unfrozen"
		case domain.Close:
			if p.Status != domain.Succeeded {
				p.Status = domain.Closed
				eventType = "payment.closed"
				if pay := p.Find(domain.Pay); pay != nil && pay.Status != domain.Succeeded {
					pay.Status = domain.Closed
				}
			}
		}
		if o.Kind != domain.Close {
			occurred := r.OccurredAt
			if occurred.IsZero() {
				occurred = time.Now().UTC()
			}
			_, err := tx.Exec(ctx, `INSERT INTO fund_facts(id,event_key,payment_id,operation_id,kind,amount,evidence,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(event_key) DO NOTHING`, domain.NewID("fact"), string(o.Kind)+":"+o.ID, p.ID, o.ID, o.Kind, o.Amount, r.Evidence, occurred)
			if err != nil {
				return err
			}
		}
	} else {
		switch o.Kind {
		case domain.Pay:
			if p.Status != domain.Succeeded {
				p.Status = domain.Closed
				eventType = "payment.closed"
			}
		case domain.Refund:
			eventType = "refund.failed"
		case domain.Split:
			eventType = "commission.failed"
		case domain.Return:
			eventType = "commission.return_failed"
		case domain.Unfreeze:
			eventType = "funds.unfreeze_failed"
		}
	}
	if eventType != "" && old != o.Status {
		if err := h.Event(ctx, tx, p, eventType, o.ID); err != nil {
			return err
		}
	}
	return store.Schedule(ctx, tx, p.ID, time.Now())
}

func (h *Service) Receive(ctx context.Context, connectionID string, n provider.Notification) error {
	if n.ID == "" || len(n.ID) > 128 {
		return Bad("通知事件 ID 不合法")
	}
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		var paymentID, opID string
		err := tx.QueryRow(ctx, "SELECT payment_id,id FROM money_operations WHERE channel_no=$1 AND kind=$2", n.Number, n.Kind).Scan(&paymentID, &opID)
		if err != nil {
			return err
		}
		p, err := store.Payment(ctx, tx, paymentID, true)
		if err != nil {
			return err
		}
		if p.Snapshot.Binding.ConnectionID != connectionID {
			return Bad("通知渠道身份不一致")
		}
		var op *domain.Operation
		for i := range p.Operations {
			if p.Operations[i].ID == opID {
				op = &p.Operations[i]
			}
		}
		if op == nil {
			return errors.New("通知关联操作不存在")
		}
		if err = ValidateResult(p, op, n.Result); err != nil {
			return Bad(err.Error())
		}
		b, err := json.Marshal(n)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO inbox(connection_id,event_id,payment_id,operation_id,body) VALUES($1,$2,$3,$4,$5) ON CONFLICT(connection_id,event_id) DO NOTHING`, connectionID, n.ID, p.ID, opID, b)
		if err != nil {
			return err
		}
		return store.Schedule(ctx, tx, p.ID, time.Now())
	})
}

func (h *Service) consumeInbox(ctx context.Context, tx pgx.Tx, p *domain.Payment) error {
	rows, err := tx.Query(ctx, "SELECT connection_id,event_id,operation_id,body FROM inbox WHERE payment_id=$1 AND processed_at IS NULL ORDER BY received_at", p.ID)
	if err != nil {
		return err
	}
	type item struct {
		connection, id, operation string
		n                         provider.Notification
	}
	var items []item
	for rows.Next() {
		var x item
		var b []byte
		if err = rows.Scan(&x.connection, &x.id, &x.operation, &b); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal(b, &x.n); err != nil {
			rows.Close()
			return err
		}
		items = append(items, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, x := range items {
		if err = h.ApplyResult(ctx, tx, p, x.operation, x.n.Result); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE inbox SET processed_at=now() WHERE connection_id=$1 AND event_id=$2", x.connection, x.id); err != nil {
			return err
		}
	}
	return nil
}
