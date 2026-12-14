package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/reconciliation"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

var china = time.FixedZone("Asia/Shanghai", 8*60*60)

func (h *Service) CreateReconciliation(ctx context.Context, actor, merchantID, date string) ([]string, error) {
	day, err := time.ParseInLocation("2006-01-02", date, china)
	if err != nil {
		return nil, Bad("账单日期必须为 YYYY-MM-DD")
	}
	now := time.Now().In(china)
	if !day.Before(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, china)) || day.Before(now.AddDate(0, 0, -90)) {
		return nil, Bad("只能对账过去 90 天的已结束自然日")
	}
	return h.createReconciliation(ctx, actor, merchantID, date)
}

func (h *Service) createReconciliation(ctx context.Context, actor, merchantID, date string) ([]string, error) {
	var ids []string
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		m, err := store.Merchant(ctx, tx, merchantID, false)
		if err != nil {
			return err
		}
		bindings := []domain.Binding{m.Binding}
		rows, err := tx.Query(ctx, `SELECT DISTINCT body->'snapshot'->'binding' FROM payment_intents WHERE merchant_id=$1`, merchantID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var raw []byte
			var b domain.Binding
			if err = rows.Scan(&raw); err != nil {
				rows.Close()
				return err
			}
			if err = json.Unmarshal(raw, &b); err != nil {
				rows.Close()
				return err
			}
			bindings = append(bindings, b)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, b := range bindings {
			key := b.ConnectionID + ":" + b.SubMchID
			if seen[key] {
				continue
			}
			seen[key] = true
			raw, err := json.Marshal(b)
			if err != nil {
				return err
			}
			id := domain.NewID("rec")
			if _, err = tx.Exec(ctx, `INSERT INTO reconciliation_runs(id,merchant_id,bill_date,connection_id,sub_mchid,binding) VALUES($1,$2,$3::date,$4,$5,$6) ON CONFLICT(merchant_id,bill_date,connection_id,sub_mchid) DO NOTHING`, id, merchantID, date, b.ConnectionID, b.SubMchID, raw); err != nil {
				return err
			}
			if err = tx.QueryRow(ctx, "SELECT id FROM reconciliation_runs WHERE merchant_id=$1 AND bill_date=$2::date AND connection_id=$3 AND sub_mchid=$4", merchantID, date, b.ConnectionID, b.SubMchID).Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return store.Audit(ctx, tx, actor, "reconciliation.requested", merchantID, map[string]any{"bill_date": date, "run_ids": ids})
	})
	return ids, err
}

func (h *Service) ScheduleDailyBills(ctx context.Context) error {
	now := time.Now().In(china)
	if now.Hour() < 10 || (now.Hour() == 10 && now.Minute() < 30) {
		return nil
	}
	rows, err := h.Store.Pool.Query(ctx, "SELECT DISTINCT p.merchant_id FROM payment_intents p JOIN fund_facts f ON f.payment_id=p.id WHERE f.occurred_at>=now()-interval '8 days' ORDER BY p.merchant_id LIMIT 500")
	if err != nil {
		return err
	}
	var merchants []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		merchants = append(merchants, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range merchants {
		for d := 1; d <= 7; d++ {
			date := now.AddDate(0, 0, -d).Format("2006-01-02")
			var activity bool
			if err = h.Store.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fund_facts f JOIN payment_intents p ON p.id=f.payment_id WHERE p.merchant_id=$1 AND (f.occurred_at AT TIME ZONE 'Asia/Shanghai')::date=$2::date)`, id, date).Scan(&activity); err != nil {
				return err
			}
			if !activity {
				continue
			}
			var exists bool
			if err = h.Store.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM reconciliation_runs WHERE merchant_id=$1 AND bill_date=$2::date)", id, date).Scan(&exists); err != nil {
				return err
			}
			if exists {
				continue
			}
			if _, err = h.createReconciliation(ctx, "worker", id, date); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *Service) ReconcileOne(ctx context.Context) (bool, error) {
	lease := domain.NewID("lease")
	var id, merchant, date string
	var raw []byte
	var attempts int
	err := h.Store.Pool.QueryRow(ctx, `UPDATE reconciliation_runs SET lease_id=$1,lease_until=now()+interval '90 seconds',attempts=attempts+1 WHERE id=(SELECT id FROM reconciliation_runs WHERE status='PENDING' AND next_at<=now() AND (lease_until IS NULL OR lease_until<now()) ORDER BY next_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING id,merchant_id,to_char(bill_date,'YYYY-MM-DD'),binding,attempts`, lease).Scan(&id, &merchant, &date, &raw, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var binding domain.Binding
	if err = json.Unmarshal(raw, &binding); err != nil {
		return true, err
	}
	jobCtx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	err = h.reconcile(jobCtx, id, merchant, date, binding)
	if err != nil {
		status := "PENDING"
		if attempts >= 12 {
			status = "FAILED"
		}
		_, saveErr := h.Store.Pool.Exec(ctx, "UPDATE reconciliation_runs SET status=$3,last_error=$4,next_at=$5,lease_id='',lease_until=NULL WHERE id=$1 AND lease_id=$2", id, lease, status, err.Error(), time.Now().Add(backoff(attempts)*10))
		if saveErr != nil {
			return true, saveErr
		}
		return true, nil
	}
	_, err = h.Store.Pool.Exec(ctx, "UPDATE reconciliation_runs SET lease_id='',lease_until=NULL WHERE id=$1 AND lease_id=$2", id, lease)
	return true, err
}

func (h *Service) reconcile(ctx context.Context, id, merchant, date string, binding domain.Binding) error {
	var bill provider.Bill
	rows, err := h.Store.Pool.Query(ctx, "SELECT kind,body,digest,source_state FROM channel_bills WHERE run_id=$1", id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var kind, digest, source string
		var b []byte
		if err = rows.Scan(&kind, &b, &digest, &source); err != nil {
			rows.Close()
			return err
		}
		if kind == "TRADE" {
			bill.Trade = b
			bill.TradeHash = digest
			bill.TradeSource = source
		} else {
			bill.Sharing = b
			bill.SharingHash = digest
			bill.SharingSource = source
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if bill.Trade == nil || bill.Sharing == nil {
		p, err := h.Providers.Get(binding)
		if err != nil {
			return err
		}
		var includeSharing bool
		if err = h.Store.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM payment_intents WHERE merchant_id=$1 AND body->'snapshot'->'binding'->>'connection_id'=$2 AND body->'snapshot'->'binding'->>'sub_mchid'=$3 AND body->'snapshot'->'agreement'->>'mode'='REQUIRED_SPLIT')`, merchant, binding.ConnectionID, binding.SubMchID).Scan(&includeSharing); err != nil {
			return err
		}
		bill, err = p.Bills(ctx, binding, date, includeSharing)
		if err != nil {
			return err
		}
		if err = h.validateMissingBills(ctx, bill, merchant, date, binding); err != nil {
			return err
		}
		err = h.Store.Tx(ctx, func(tx pgx.Tx) error {
			for _, b := range []struct {
				kind   string
				data   []byte
				source string
			}{{"TRADE", bill.Trade, bill.TradeSource}, {"SHARING", bill.Sharing, bill.SharingSource}} {
				if _, err := tx.Exec(ctx, "INSERT INTO channel_bills(run_id,kind,digest,body,source_state) VALUES($1,$2,$3,$4,$5) ON CONFLICT(run_id,kind) DO NOTHING", id, b.kind, security.Hash(string(b.data)), b.data, b.source); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, "UPDATE reconciliation_runs SET trade_hash=$2,sharing_hash=$3 WHERE id=$1", id, bill.TradeHash, bill.SharingHash)
			return err
		})
		if err != nil {
			return err
		}
	}
	trade, err := reconciliation.ParseTrade(bill.Trade, binding.SubMchID)
	if err != nil {
		return err
	}
	sharing, err := reconciliation.ParseSharing(bill.Sharing, binding.SubMchID)
	if err != nil {
		return err
	}
	entries := append(trade, sharing...)
	numbers := make([]string, 0, len(entries))
	var fees int64
	for _, e := range entries {
		numbers = append(numbers, e.Number)
		fees += e.Fee
	}
	rows, err = h.Store.Pool.Query(ctx, `SELECT o.kind,o.channel_no,o.amount,o.status,p.body->'snapshot'->'agreement'->>'receiver_account',
	EXISTS(SELECT 1 FROM fund_facts f WHERE f.operation_id=o.id AND (f.occurred_at AT TIME ZONE 'Asia/Shanghai')::date=$4::date)
	FROM money_operations o JOIN payment_intents p ON p.id=o.payment_id WHERE p.merchant_id=$1 AND p.body->'snapshot'->'binding'->>'connection_id'=$2 AND p.body->'snapshot'->'binding'->>'sub_mchid'=$3
	AND o.kind IN ('PAY','REFUND','SPLIT','RETURN') AND (o.channel_no=ANY($5::text[]) OR EXISTS(SELECT 1 FROM fund_facts f WHERE f.operation_id=o.id AND (f.occurred_at AT TIME ZONE 'Asia/Shanghai')::date=$4::date))`, merchant, binding.ConnectionID, binding.SubMchID, date, numbers)
	if err != nil {
		return err
	}
	var local []reconciliation.Local
	for rows.Next() {
		var l reconciliation.Local
		if err = rows.Scan(&l.Kind, &l.Number, &l.Amount, &l.Status, &l.Receiver, &l.ExpectedOnDate); err != nil {
			rows.Close()
			return err
		}
		local = append(local, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	differences := reconciliation.Compare(local, entries)
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		for _, d := range differences {
			if _, err := tx.Exec(ctx, `INSERT INTO reconciliation_differences(id,run_id,difference_key,kind,channel_no,expected,actual,detail) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(run_id,difference_key) DO NOTHING`, domain.NewID("diff"), id, d.Key, d.Kind, d.Number, d.Expected, d.Actual, d.Detail); err != nil {
				return err
			}
		}
		status := "SUCCEEDED"
		if len(differences) > 0 {
			status = "DIFFERENCES"
		}
		summary, _ := json.Marshal(map[string]any{"trade_entries": len(trade), "sharing_entries": len(sharing), "channel_fees": fees, "differences": len(differences), "trade_source": bill.TradeSource, "sharing_source": bill.SharingSource})
		if _, err := tx.Exec(ctx, "UPDATE reconciliation_runs SET status=$2,body=$3,last_error='' WHERE id=$1", id, status, summary); err != nil {
			return err
		}
		return store.Audit(ctx, tx, "worker", "reconciliation.completed", id, map[string]any{"status": status, "differences": len(differences)})
	})
}

func (h *Service) ResolveDifference(ctx context.Context, actor, id, resolution string) error {
	if len(resolution) < 8 || len(resolution) > 2000 {
		return Bad("处理说明须为 8 到 2000 字符，并包含核验凭据")
	}
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE reconciliation_differences SET status='RESOLVED',resolution=$2,resolved_at=now() WHERE id=$1 AND status='OPEN'", id, resolution)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return Conflict("差异不存在或已经处理")
		}
		return store.Audit(ctx, tx, actor, "reconciliation.difference_resolved", id, map[string]any{"resolution": resolution})
	})
}

func (h *Service) RetryReconciliation(ctx context.Context, actor, id string) error {
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE reconciliation_runs SET status='PENDING',attempts=0,next_at=now() WHERE id=$1 AND status='FAILED'", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("仅允许重试 FAILED 对账任务")
		}
		return store.Audit(ctx, tx, actor, "reconciliation.requeued", id, map[string]any{})
	})
}

func (h *Service) validateMissingBills(ctx context.Context, bill provider.Bill, merchant, date string, binding domain.Binding) error {
	var err error

	for _, check := range []struct {
		source string
		kinds  []string
	}{{bill.TradeSource, []string{"PAY", "REFUND"}}, {bill.SharingSource, []string{"SPLIT", "RETURN"}}} {
		if check.source != "NO_STATEMENT_EXIST" {
			continue
		}
		var expected bool
		if err = h.Store.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM money_operations o JOIN payment_intents p ON p.id=o.payment_id WHERE p.merchant_id=$1 AND p.body->'snapshot'->'binding'->>'connection_id'=$2 AND p.body->'snapshot'->'binding'->>'sub_mchid'=$3 AND o.kind=ANY($4::text[]) AND ((o.status IN ('UNKNOWN','PROCESSING') AND (o.body->>'submit_count')::int>0) OR EXISTS(SELECT 1 FROM fund_facts f WHERE f.operation_id=o.id AND (f.occurred_at AT TIME ZONE 'Asia/Shanghai')::date=$5::date)))`, merchant, binding.ConnectionID, binding.SubMchID, check.kinds, date).Scan(&expected); err != nil {
			return err
		}
		if expected {
			return fmt.Errorf("渠道未出具账单，但本地有当日成功或结果未定的资金操作，继续核验")
		}
	}
	return nil
}
