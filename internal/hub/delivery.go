package hub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/security"
)

func (h *Service) DeliverOne(ctx context.Context) (bool, error) {
	lease := domain.NewID("lease")
	var id, appID, destination, sealed string
	var body []byte
	var attempts int
	err := h.Store.Pool.QueryRow(ctx, `UPDATE outbox SET lease_id=$1,lease_until=now()+interval '30 seconds',attempts=attempts+1 WHERE id=(SELECT id FROM outbox WHERE status='PENDING' AND next_at<=now() AND (lease_until IS NULL OR lease_until<now()) ORDER BY next_at FOR UPDATE SKIP LOCKED LIMIT 1)
	RETURNING id,application_id,webhook_url,webhook_secret,body,attempts`, lease).Scan(&id, &appID, &destination, &sealed, &body, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secret, err := h.Vault.Open(sealed, appID)
	if err == nil {
		err = security.ValidateWebhookURL(destination, h.Environment != "production")
	}
	if err == nil {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, destination, bytes.NewReader(body))
		if err == nil {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Payment-Hub-Event-ID", id)
			req.Header.Set("Payment-Hub-Timestamp", ts)
			req.Header.Set("Payment-Hub-Version", "v1")
			req.Header.Set("Payment-Hub-Signature", security.SignWebhook(secret, id, ts, body))
			var resp *http.Response
			resp, err = security.WebhookClient(h.Environment != "production").Do(req)
			if err == nil {
				io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					err = fmt.Errorf("Webhook HTTP %d", resp.StatusCode)
				}
			}
		}
	}
	status := "DELIVERED"
	last := ""
	var delivered *time.Time
	if err != nil {
		status = "PENDING"
		last = fmt.Sprintf("%T", err)
		if attempts >= 12 {
			status = "DEAD"
		}
	} else {
		now := time.Now().UTC()
		delivered = &now
	}
	_, saveErr := h.Store.Pool.Exec(ctx, `UPDATE outbox SET status=$3,last_error=$4,next_at=$5,delivered_at=$6,lease_id='',lease_until=NULL WHERE id=$1 AND lease_id=$2`, id, lease, status, last, time.Now().Add(backoff(attempts)), delivered)
	return true, saveErr
}
