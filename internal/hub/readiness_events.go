package hub

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/store"
)

func (h *Service) readinessEvents(ctx context.Context, tx pgx.Tx, merchantID string) error {
	m, err := store.Merchant(ctx, tx, merchantID, false)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT a.id,a.webhook_url,a.webhook_secret,a.active,am.active,am.can_refund FROM applications a JOIN application_merchants am ON am.application_id=a.id WHERE am.merchant_id=$1`, merchantID)
	if err != nil {
		return err
	}
	type target struct {
		id, url, secret           string
		appActive, access, refund bool
	}
	var targets []target
	for rows.Next() {
		var a target
		if err = rows.Scan(&a.id, &a.url, &a.secret, &a.appActive, &a.access, &a.refund); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, a := range targets {
		// A newly accepted agreement can be newer than the transaction timestamp.
		now := time.Now().UTC()
		agreement, err := store.AgreementAt(ctx, tx, a.id, merchantID, now)
		if err != nil {
			return err
		}
		readiness := domain.Ready(m, agreement, now)
		readiness.CanRefund = a.refund && a.access && a.appActive && (m.Binding.Provider == "mock" || m.APIRefundAuthorized)
		if !a.appActive || !a.access {
			readiness.CanAcceptPayment = false
			readiness.CanCollectServiceFee = false
			readiness.Checks = append(readiness.Checks, domain.Check{Code: "application_access", Label: "应用商家权限有效", Passed: false, Scope: "payment"})
		}
		id := domain.NewID("evt")
		body, err := json.Marshal(map[string]any{"id": id, "type": "merchant.readiness_changed", "version": "2026-01", "occurred_at": now, "data": map[string]any{"application_id": a.id, "merchant_id": merchantID, "merchant_revision": m.Revision, "agreement_version": agreement.Version, "can_refund": readiness.CanRefund, "readiness": readiness}})
		if err != nil {
			return err
		}
		status := "PENDING"
		if a.url == "" {
			status = "DISABLED"
		}
		if _, err = tx.Exec(ctx, `INSERT INTO outbox(id,application_id,event_key,event_type,body,webhook_url,webhook_secret,status) VALUES($1,$2,$3,'merchant.readiness_changed',$4,$5,$6,$7)`, id, a.id, "merchant.readiness_changed:"+id, body, a.url, a.secret, status); err != nil {
			return err
		}
	}
	return nil
}
