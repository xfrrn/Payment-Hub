package hub

import (
	"encoding/json"
	"time"

	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/security"
)

// plan changes only local records. The caller commits before any channel request.
func plan(p *domain.Payment, now time.Time) (*domain.Operation, time.Time) {
	later := now.Add(30 * time.Minute)
	pay := p.Find(domain.Pay)
	if pay == nil {
		return nil, later
	}
	if p.Status != domain.Succeeded {
		if p.Status == domain.Closed {
			return nil, later
		}
		if p.CancelRequested || !now.Before(p.ExpiresAt) {
			if o := p.Find(domain.Close); o != nil {
				if !o.Status.Terminal() {
					return o, now.Add(5 * time.Second)
				}
				return nil, later
			}
			o := domain.NewOperation(p, domain.Close, 0, now)
			p.Operations = append(p.Operations, o)
			return &p.Operations[len(p.Operations)-1], now.Add(5 * time.Second)
		}
		return pay, now.Add(5 * time.Second)
	}
	for i := range p.Operations {
		o := &p.Operations[i]
		if o.Kind != domain.Pay && o.Kind != domain.Refund && (o.Status == domain.Unknown || o.Status == domain.Processing || (o.Kind == domain.Return && o.Status == domain.Queued)) {
			return o, now.Add(3 * time.Second)
		}
	}
	// Resolve submitted refunds before creating any new movement of the same funds.
	for i := range p.Operations {
		o := &p.Operations[i]
		if o.Kind == domain.Refund && (o.Status == domain.Unknown || o.Status == domain.Processing) {
			return o, now.Add(3 * time.Second)
		}
	}
	split := p.Find(domain.Split)
	unfreeze := p.Find(domain.Unfreeze)
	for i := range p.Operations {
		o := &p.Operations[i]
		if o.Kind == domain.Refund && o.Status == domain.Queued {
			if split != nil && split.SubmitCount > 0 && unfreeze == nil {
				return appendOperation(p, domain.Unfreeze, 0, now), now.Add(time.Second)
			}
			if unfreeze != nil && unfreeze.Status != domain.Succeeded {
				return nil, now.Add(time.Minute)
			}
			if p.Snapshot.RefundStrategy == "RETURN_FIRST" && split != nil && split.Status == domain.Succeeded {
				projectedFee := domain.Fee(p.Amount-p.Total(domain.Refund, true)-o.Amount, p.Snapshot.Agreement.RateBP)
				needed := p.Total(domain.Split, true) - p.Total(domain.Return, false) - projectedFee
				if needed > 0 {
					if previous := p.Find(domain.Return); previous != nil && previous.Status == domain.Failed {
						o.LastError = "原分账回退失败，按商家资金策略等待处理后再退款"
						return nil, later
					}
					return appendOperation(p, domain.Return, needed, now), now.Add(time.Second)
				}
			}
			return o, now.Add(time.Second)
		}
	}
	for i := range p.Operations {
		o := &p.Operations[i]
		if o.Kind != domain.Pay && o.Kind != domain.Refund && o.Status == domain.Queued {
			if o.Kind == domain.Split && o.SubmitCount == 0 && p.FreezeDeadline != nil && !now.Before(*p.FreezeDeadline) {
				o.Status = domain.Closed
				o.LastError = "冻结处理期限已到；未提交分账，转入解冻并保留未收服务费"
				continue
			}
			if o.Kind == domain.Split && o.SubmitCount == 0 {
				o.Amount = domain.Fee(p.Amount-p.Total(domain.Refund, true), p.Snapshot.Agreement.RateBP)
				if o.Amount == 0 {
					o.Status = domain.Closed
					continue
				}
			}
			return o, now.Add(3 * time.Second)
		}
	}
	p.Refresh()
	c := p.Commission
	returnAmount := c.ReturnDue - c.ReturnProcessing
	if returnAmount > 0 {
		// A confirmed failed return remains an exception; never invent a new return number.
		if o := p.Find(domain.Return); o != nil && o.Status == domain.Failed {
			return nil, later
		}
		return appendOperation(p, domain.Return, returnAmount, now), now.Add(time.Second)
	}
	if p.Snapshot.Agreement.Mode != "REQUIRED_SPLIT" || unfreeze != nil {
		return nil, later
	}
	if p.Total(domain.Refund, true) == p.Amount && p.Total(domain.Split, false) == 0 {
		return nil, later
	}
	if split != nil {
		if split.Status == domain.Succeeded {
			return appendOperation(p, domain.Unfreeze, 0, now), now.Add(time.Second)
		}
		if p.FreezeDeadline == nil || now.Before(*p.FreezeDeadline) {
			return nil, later
		}
	}
	if p.FreezeDeadline != nil && !now.Before(*p.FreezeDeadline) {
		return appendOperation(p, domain.Unfreeze, 0, now), now.Add(time.Second)
	}
	if p.SplitDueAt != nil && now.Before(*p.SplitDueAt) {
		return nil, *p.SplitDueAt
	}
	if p.Snapshot.Agreement.Trigger == "AFTER_FULFILLMENT" && p.FulfilledAt == nil {
		return nil, minTime(later, p.FreezeDeadline)
	}
	if c.Expected == 0 {
		return appendOperation(p, domain.Unfreeze, 0, now), now.Add(time.Second)
	}
	return appendOperation(p, domain.Split, c.Expected, now), now.Add(time.Second)
}

func minTime(a time.Time, b *time.Time) time.Time {
	if b != nil && b.Before(a) {
		return *b
	}
	return a
}

func appendOperation(p *domain.Payment, kind domain.Kind, amount int64, now time.Time) *domain.Operation {
	p.Operations = append(p.Operations, domain.NewOperation(p, kind, amount, now))
	return &p.Operations[len(p.Operations)-1]
}

func freezeRequest(p *domain.Payment, o *domain.Operation) error {
	if len(o.Request) > 0 {
		return nil
	}
	pay := p.Find(domain.Pay)
	req := provider.Request{Kind: o.Kind, Number: o.ChannelNo, Snapshot: p.Snapshot, PaymentNumber: pay.ChannelNo, TransactionID: p.TransactionID, Amount: o.Amount, Total: p.Amount, Description: o.Reason, ExpiresAt: p.ExpiresAt}
	if req.Description == "" {
		req.Description = "Payment Hub 技术服务费"
	}
	if o.Kind == domain.Return {
		if split := p.Find(domain.Split); split != nil {
			req.OriginalSplitNo = split.ChannelNo
		}
	}
	if o.Kind == domain.Refund {
		if u := p.Find(domain.Unfreeze); u != nil && u.Status == domain.Succeeded {
			req.FundsAccount = p.Snapshot.RefundFunding
		}
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	o.Request = b
	o.RequestHash = security.Hash(string(b))
	return nil
}
