package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
)

func FeeRuleAt(ctx context.Context, q Queryer, app, agreement string, at time.Time) (domain.FeeRule, error) {
	var rule domain.FeeRule
	err := q.QueryRow(ctx, `SELECT body FROM fee_rules WHERE application_id=$1
 AND agreement_id IS NOT DISTINCT FROM NULLIF($2,'') AND effective_at<=COALESCE($3,now())
 ORDER BY effective_at DESC,revision DESC LIMIT 1`, app, agreement, nullableTime(at)).Scan(&rule)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FeeRule{}, nil
	}
	return rule, err
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Resolve on every read, including the checkout transaction. Timed changes
// therefore do not depend on the delivery time or order of webhook events.
func ResolveFees(ctx context.Context, q Queryer, a domain.Agreement, at time.Time) (domain.Agreement, error) {
	if a.CeilingBP == 0 {
		return a, nil
	}
	own, err := FeeRuleAt(ctx, q, a.ApplicationID, a.ID, at)
	if err != nil {
		return a, err
	}
	follow := a.FollowDefault
	if own.ID != "" {
		a.FeeRuleID = own.ID
		follow = own.Mode == "FOLLOW"
		if !follow {
			a.RateBP = own.RateBP
		}
	}
	a.FollowDefault = follow
	if !follow {
		return a, nil
	}
	// An ineligible default must never supersede the last admissible rate.
	var d domain.FeeRule
	err = q.QueryRow(ctx, `SELECT f.body FROM fee_rules f JOIN merchants m ON m.id=$2
 WHERE f.application_id=$1 AND f.agreement_id IS NULL AND f.effective_at<=COALESCE($3,now())
 AND f.body->>'receiver_account'=$4 AND f.body->>'receiver_name'=$5
 AND (f.body->>'rate_bp')::bigint <= $6
 AND (m.body->>'verified_at' IS NULL OR (f.body->>'rate_bp')::bigint <= (m.body->>'max_ratio_bp')::bigint)
 AND (f.effective_at>=$7 OR f.id=$8 OR f.id=(
   SELECT id FROM fee_rules WHERE application_id=$1 AND agreement_id IS NULL AND effective_at<=$7
   ORDER BY effective_at DESC,revision DESC LIMIT 1))
 ORDER BY f.effective_at DESC,f.revision DESC LIMIT 1`, a.ApplicationID, a.MerchantID, nullableTime(at), a.ReceiverAccount, a.ReceiverName, a.CeilingBP, a.EffectiveAt, a.OriginRuleID).Scan(&d)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return a, err
	}
	if d.ID != "" {
		a.RateBP = d.RateBP
		a.FeeRuleID = d.ID
	}
	return a, nil
}
