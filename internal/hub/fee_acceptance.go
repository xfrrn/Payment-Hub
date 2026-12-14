package hub

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/store"
)

type FeeAcceptance struct {
	Actor      string `json:"actor"`
	RuleID     string `json:"rule_id"`
	MerchantID string `json:"merchant_id"`
	Confirmed  bool   `json:"confirmed"`
}

// The authenticated business application supplies the owner identity. This
// records a commercial agreement only. It cannot grant any WeChat permission.
func (h *Service) AcceptFees(ctx context.Context, app, scope string, in FeeAcceptance) error {
	if !scopePattern.MatchString(scope) || !in.Confirmed || strings.TrimSpace(in.Actor) == "" || len(in.Actor) > 80 || in.RuleID == "" || in.MerchantID == "" {
		return Bad("需要店主确认当前服务费协议")
	}
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		if _, err := lockRules(ctx, tx, app); err != nil {
			return err
		}
		r, err := lookupOnboarding(ctx, tx, app, scope)
		if err != nil {
			return err
		}
		if r.State != "FINISHED" || r.Merchant != in.MerchantID {
			return Forbidden
		}
		m, err := store.Merchant(ctx, tx, r.Merchant, true)
		if err != nil {
			return err
		}
		if !m.Binding.Equal(r.Binding) {
			return Conflict("商户绑定已变更")
		}
		if err = Permission(ctx, tx, app, r.Merchant, false); err != nil {
			return err
		}
		var origin string
		err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT COALESCE(body->>'origin_rule_id','manual') FROM merchant_agreements WHERE application_id=$1 AND merchant_id=$2 ORDER BY version DESC LIMIT 1),'')`, app, r.Merchant).Scan(&origin)
		if err != nil {
			return err
		}
		if origin == in.RuleID {
			return nil
		}
		var enabled bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM onboarding_policies WHERE application_id=$1 AND enabled AND connection_id=$2 FOR SHARE)`, app, r.Binding.ConnectionID).Scan(&enabled); err != nil {
			return err
		}
		if !enabled {
			return Conflict("进件配置已变更，请联系总部")
		}
		// Capture the instant after the application lock, not the start of a
		// transaction that might have waited on a concurrent publication.
		acceptedAt := time.Now().UTC()
		rule, err := store.FeeRuleAt(ctx, tx, app, "", acceptedAt)
		if err != nil {
			return err
		}
		if origin != "" || rule.ID != in.RuleID {
			return Conflict("服务费协议已变化，请重新查看")
		}
		a := domain.Agreement{ApplicationID: app, MerchantID: r.Merchant, Mode: "REQUIRED_SPLIT", Trigger: "AFTER_PAYMENT", RateBP: rule.RateBP, CeilingBP: rule.CeilingBP, FollowDefault: true, OriginRuleID: rule.ID, ReceiverAccount: rule.ReceiverAccount, ReceiverName: rule.ReceiverName, EffectiveAt: acceptedAt, Evidence: "owner-acceptance:v1:" + rule.ID}
		return h.saveAgreement(ctx, tx, "owner:"+in.Actor, &a)
	})
}

func (h *Service) feeStatus(ctx context.Context, r onboarding, p OnboardingPolicy) (OnboardingStatus, error) {
	out := r.status(p)
	if r.State != "FINISHED" {
		return out, nil
	}
	ready, err := h.Readiness(ctx, r.App, r.Merchant)
	if err != nil {
		return out, err
	}
	out.Agreement = ready.Agreement
	out.Checks = ready.Checks
	out.Checks = append(out.Checks, domain.Check{Code: "api_refund", Label: "服务商 API 退款和应用退款权限", Passed: ready.CanRefund, Scope: "payment"})
	if ready.Agreement.ID == "" && p.Enabled && p.Connection == r.Binding.ConnectionID {
		var future bool
		if err = h.Store.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM merchant_agreements WHERE application_id=$1 AND merchant_id=$2)`, r.App, r.Merchant).Scan(&future); err != nil || future {
			return out, err
		}
		rule, err := store.FeeRuleAt(ctx, h.Store.Pool, r.App, "", time.Time{})
		if err != nil {
			return out, err
		}
		out.Offer = rule.Offer()
	}
	return out, nil
}
