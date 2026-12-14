package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
)

type work struct{ PaymentID, Lease string }

func (h *Service) claimPayment(ctx context.Context, id string) (work, error) {
	w := work{Lease: domain.NewID("lease")}
	err := h.Store.Pool.QueryRow(ctx, `UPDATE jobs SET lease_id=$1,lease_until=now()+interval '60 seconds',next_at=now()+interval '30 minutes',attempts=attempts+1
	WHERE payment_id=(SELECT payment_id FROM jobs WHERE next_at<=now() AND (lease_until IS NULL OR lease_until<now()) AND ($2='' OR payment_id=$2) ORDER BY next_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING payment_id`, w.Lease, id).Scan(&w.PaymentID)
	return w, err
}

func backoff(attempt int) time.Duration { return time.Duration(1<<min(attempt, 10)) * time.Second }

// ProcessOne also lets the API obtain launch parameters without holding a SQL transaction over HTTP.
func (h *Service) ProcessOne(ctx context.Context, id string) (bool, error) {
	w, err := h.claimPayment(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	jobCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	next, err := h.processPayment(jobCtx, w)
	last := ""
	if err != nil {
		last = err.Error()
		if len(last) > 500 {
			last = last[:500]
		}
		next = time.Now().Add(10 * time.Second)
	}
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finishCancel()
	_, finishErr := h.Store.Pool.Exec(finishCtx, `UPDATE jobs SET lease_id='',lease_until=NULL,next_at=LEAST(next_at,$3),last_error=$4 WHERE payment_id=$1 AND lease_id=$2`, w.PaymentID, w.Lease, next, last)
	if err != nil {
		return true, err
	}
	return true, finishErr
}

func (h *Service) processPayment(ctx context.Context, w work) (time.Time, error) {
	next := time.Now().Add(30 * time.Minute)
	var req provider.Request
	var opID string
	var query bool
	var submits int
	var updated time.Time
	var needLaunch bool
	err := h.Store.WithPayment(ctx, w.PaymentID, func(tx pgx.Tx, p *domain.Payment) error {
		var lease string
		if err := tx.QueryRow(ctx, "SELECT lease_id FROM jobs WHERE payment_id=$1", p.ID).Scan(&lease); err != nil {
			return err
		}
		if lease != w.Lease {
			return errors.New("worker lease superseded")
		}
		if err := h.consumeInbox(ctx, tx, p); err != nil {
			return err
		}
		if pay := p.Find(domain.Pay); pay != nil && pay.SubmitCount == 0 && (p.CancelRequested || !time.Now().Before(p.ExpiresAt)) {
			pay.Status = domain.Closed
			p.Status = domain.Closed
			return h.Event(ctx, tx, p, "payment.closed", pay.ID)
		}
		o, due := plan(p, time.Now().UTC())
		next = due
		if o == nil {
			return nil
		}
		if o.Kind == domain.Split && o.Status == domain.Queued {
			m, err := store.Merchant(ctx, tx, p.MerchantID, true)
			if err != nil {
				return err
			}
			if !m.SplitAuthorized || !m.SplitProductEnabled || m.RiskBlocked || !m.AccountActive {
				o.LastError = "分账授权或商户状态不可用，已暂停分账"
				next = time.Now().Add(time.Minute)
				if p.FreezeDeadline != nil && !time.Now().Before(*p.FreezeDeadline) {
					o.Status = domain.Failed
					return store.Audit(ctx, tx, "worker", "commission.deadline_reached", p.ID, map[string]any{"operation_id": o.ID, "reason": o.LastError})
				}
				return nil
			}
		}
		if err := freezeRequest(p, o); err != nil {
			return err
		}
		if err := json.Unmarshal(o.Request, &req); err != nil {
			return err
		}
		opID = o.ID
		needLaunch = o.Kind == domain.Pay && len(o.Launch) == 0
		query = o.SubmitCount > 0
		submits = o.SubmitCount
		updated = o.CreatedAt
		if o.LastSubmittedAt != nil {
			updated = *o.LastSubmittedAt
		}
		o.Status = domain.Unknown
		if query {
			o.QueryCount++
			o.LastAction = "QUERY"
		} else {
			o.SubmitCount++
			o.LastAction = "SUBMIT"
			now := time.Now().UTC()
			o.LastSubmittedAt = &now
		}
		o.UpdatedAt = time.Now().UTC()
		return nil
	})
	if err != nil || opID == "" {
		return next, err
	}
	adapter, err := h.Providers.Get(req.Snapshot.Binding)
	if err != nil {
		return next, err
	}
	var result provider.Result
	if query {
		result, err = adapter.Query(ctx, req)
		if (errors.Is(err, provider.ErrNotFound) || (err == nil && req.Kind == domain.Pay && result.Status == domain.Processing && needLaunch)) && time.Since(updated) >= backoff(submits) {
			// Reuse the exact durable request; a lost response never gets a new channel number.
			err = h.Store.WithPayment(ctx, w.PaymentID, func(tx pgx.Tx, p *domain.Payment) error {
				for i := range p.Operations {
					if p.Operations[i].ID == opID {
						o := &p.Operations[i]
						if o.Status.Terminal() {
							return errors.New("operation already completed")
						}
						o.SubmitCount++
						o.LastAction = "SUBMIT"
						o.UpdatedAt = time.Now().UTC()
						now := time.Now().UTC()
						o.LastSubmittedAt = &now
						return nil
					}
				}
				return errors.New("operation missing")
			})
			if err == nil {
				result, err = adapter.Submit(ctx, req)
			}
		}
	} else {
		result, err = adapter.Submit(ctx, req)
	}
	if err != nil {
		var notSubmitted *provider.NotSubmitted
		knownNotSubmitted := errors.As(err, &notSubmitted) && !query
		message := err.Error()
		if len(message) > 500 {
			message = message[:500]
		}
		saveErr := h.Store.WithPayment(ctx, w.PaymentID, func(tx pgx.Tx, p *domain.Payment) error {
			for i := range p.Operations {
				if p.Operations[i].ID == opID && !p.Operations[i].Status.Terminal() {
					o := &p.Operations[i]
					o.LastError = message
					if knownNotSubmitted && o.SubmitCount == 1 && o.QueryCount == 0 {
						o.Status = domain.Queued
						o.SubmitCount = 0
						o.LastSubmittedAt = nil
						o.LastAction = "PREFLIGHT_BLOCKED"
						o.Request = nil
						o.RequestHash = ""
					}
				}
			}
			return nil
		})
		if saveErr != nil {
			return next, saveErr
		}
		return time.Now().Add(5 * time.Second), nil
	}
	err = h.Store.WithPayment(ctx, w.PaymentID, func(tx pgx.Tx, p *domain.Payment) error {
		return h.ApplyResult(ctx, tx, p, opID, result)
	})
	if result.Status.Terminal() {
		next = time.Now()
	}
	return next, err
}

func (h *Service) RunWorker(ctx context.Context) error {
	// Keep channel latency off the payment job loop.
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := h.refreshOnboarding(ctx); err != nil && ctx.Err() == nil {
					slog.Error("merchant onboarding refresh failed", "error", err)
				}
			}
		}
	}()
	defer func() { <-done }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	maintenance := time.NewTicker(time.Minute)
	defer maintenance.Stop()
	for {
		for i := 0; i < 25; i++ {
			if ctx.Err() != nil {
				return nil
			}
			did, err := h.ProcessOne(ctx, "")
			if err != nil {
				slog.Error("payment job failed", "error", err)
			}
			sent, sendErr := h.DeliverOne(ctx)
			if sendErr != nil {
				slog.Error("webhook job failed", "error", sendErr)
			}
			reconciled, reconcileErr := h.ReconcileOne(ctx)
			if reconcileErr != nil {
				slog.Error("reconciliation job failed", "error", reconcileErr)
			}
			if !did && !sent && !reconciled {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-maintenance.C:
			if err := h.ScheduleDailyBills(ctx); err != nil {
				slog.Error("schedule bills failed", "error", err)
			}
			if err := h.RefreshMerchants(ctx); err != nil {
				slog.Error("merchant refresh failed", "error", err)
			}
			if err := h.WarnDeadlines(ctx); err != nil {
				slog.Error("freeze deadline check failed", "error", err)
			}
		case <-ticker.C:
		}
	}
}

func (h *Service) WarnDeadlines(ctx context.Context) error {
	_, err := h.Store.Pool.Exec(ctx, `INSERT INTO audit_log(actor,action,subject,metadata)
	SELECT 'worker','commission.freeze_deadline',p.id,jsonb_build_object('deadline',p.body->>'freeze_deadline') FROM payment_intents p
	WHERE p.status='SUCCEEDED' AND p.body->'snapshot'->'agreement'->>'mode'='REQUIRED_SPLIT'
	AND (p.body->>'freeze_deadline')::timestamptz < now()+interval '2 days'
	AND NOT EXISTS(SELECT 1 FROM money_operations o WHERE o.payment_id=p.id AND o.kind='UNFREEZE' AND o.status='SUCCEEDED')
	AND NOT EXISTS(SELECT 1 FROM audit_log a WHERE a.subject=p.id AND a.action='commission.freeze_deadline')`)
	return err
}

func (h *Service) RefreshMerchants(ctx context.Context) error {
	rows, err := h.Store.Pool.Query(ctx, `SELECT m.id,a.application_id FROM merchants m JOIN LATERAL (
 SELECT DISTINCT ON (g.application_id) g.id,g.application_id,g.body FROM merchant_agreements g JOIN applications app ON app.id=g.application_id AND app.active
 JOIN application_merchants am ON am.application_id=g.application_id AND am.merchant_id=g.merchant_id AND am.active
 WHERE g.merchant_id=m.id AND g.effective_at<=now() ORDER BY g.application_id,g.effective_at DESC,g.version DESC
 ) a ON true LEFT JOIN LATERAL (SELECT max(created_at) AS checked FROM merchant_verifications WHERE agreement_id=a.id) v ON true
 WHERE a.body->>'mode'='REQUIRED_SPLIT' AND NOT (m.body->>'risk_blocked')::boolean
 AND ((m.body->>'split_authorized')::boolean OR (m.body->>'auto_verify')::boolean)
 AND (m.body->>'verified_at' IS NULL OR (m.body->>'verified_at')::timestamptz<now()-interval '12 hours'
 OR m.body->>'verified_receiver'<>a.body->>'receiver_account'
   OR ((m.body->>'auto_verify')::boolean AND NOT (m.body->>'split_authorized')::boolean))
 AND (v.checked IS NULL OR v.checked<now()-interval '5 minutes') ORDER BY v.checked ASC NULLS FIRST,m.id LIMIT 20`)
	if err != nil {
		return err
	}
	type pair struct{ merchant, app string }
	var list []pair
	for rows.Next() {
		var x pair
		if err = rows.Scan(&x.merchant, &x.app); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, x := range list {
		if err = h.VerifyMerchant(ctx, "worker", x.app, x.merchant); err != nil {
			slog.Warn("merchant verification unavailable", "merchant_id", x.merchant, "error", fmt.Sprintf("%T", err))
		}
	}
	return nil
}
