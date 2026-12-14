package hub

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
)

type OnboardingSubmission struct {
	Revision       int64                `json:"revision"`
	PolicyRevision int64                `json:"policy_revision"`
	Application    provider.Application `json:"application"`
}

type OnboardingStatus struct {
	Offer          *domain.FeeOffer           `json:"fee_offer,omitempty"`
	Agreement      *domain.ReadinessAgreement `json:"agreement,omitempty"`
	Checks         []domain.Check             `json:"checks,omitempty"`
	ApplicationID  string                     `json:"application_id"`
	Scope          string                     `json:"scope"`
	AppID          string                     `json:"app_id,omitempty"`
	State          string                     `json:"state"`
	Revision       int64                      `json:"revision"`
	PolicyRevision int64                      `json:"policy_revision"`
	Industries     []Industry                 `json:"industries,omitempty"`
	SignURL        string                     `json:"sign_url,omitempty"`
	Issues         []provider.Issue           `json:"issues,omitempty"`
	SubMchID       string                     `json:"sub_mch_id,omitempty"`
	MerchantID     string                     `json:"merchant_id,omitempty"`
}

type onboarding struct {
	App, Scope, Code, State, Name, Merchant string
	Binding                                 domain.Binding
	ID, Revision                            int64
	Updated                                 time.Time
}

func lookupOnboarding(ctx context.Context, q store.Queryer, app, scope string) (onboarding, error) {
	r := onboarding{App: app, Scope: scope}
	err := q.QueryRow(ctx, `SELECT business_code,applyment_id,state,short_name,binding,revision,updated_at,COALESCE(merchant_id,'')
 FROM merchant_onboardings WHERE application_id=$1 AND scope=$2`, app, scope).
		Scan(&r.Code, &r.ID, &r.State, &r.Name, &r.Binding, &r.Revision, &r.Updated, &r.Merchant)
	if errors.Is(err, pgx.ErrNoRows) {
		r.State = "NEW"
		return r, nil
	}
	return r, err
}

func (r onboarding) status(p OnboardingPolicy) OnboardingStatus {
	out := OnboardingStatus{ApplicationID: r.App, Scope: r.Scope, State: r.State, Revision: r.Revision, PolicyRevision: p.Revision, AppID: r.Binding.SubAppID}
	if r.State == "FINISHED" {
		out.MerchantID = r.Merchant
		out.SubMchID = r.Binding.SubMchID
	}
	if editable(r.State) && p.Enabled {
		out.Industries = p.Rules
	}
	if r.State == "NEW" && !p.Enabled {
		out.State = "DISABLED"
	}
	return out
}

func editable(state string) bool {
	switch state {
	case "NEW", "REJECTED", "INVALID", "EDITTING", "CANCELED":
		return true
	}
	return false
}

var channelUnavailable = &Error{502, "微信支付进件暂时无法确认，请刷新原申请"}
var staleApplication = Conflict("进件状态已改变，请刷新原申请")

// Persist the unique business code before contacting WeChat. Never hold the SQL
// transaction open over the network. A lost HTTP response can only resume via query.
func (h *Service) SubmitOnboarding(ctx context.Context, app, scope string, in OnboardingSubmission) (OnboardingStatus, error) {
	var empty OnboardingStatus
	p, ch, err := h.activePolicy(ctx, app, scope)
	if err != nil {
		return empty, err
	}
	if p.Revision != in.PolicyRevision {
		return empty, staleApplication
	}
	a := in.Application
	if err = h.prepareApplication(app, scope, p, &a); err != nil {
		return empty, err
	}
	binding := h.Providers[p.Connection].Binding()
	binding.SubAppID = a.AppID
	binding.Scenes = []string{"JSAPI"}
	var r onboarding
	err = h.Store.Tx(ctx, func(tx pgx.Tx) error {
		var revision int64
		if err := tx.QueryRow(ctx, "SELECT revision FROM onboarding_policies WHERE application_id=$1 FOR SHARE", app).Scan(&revision); err != nil {
			return err
		}
		if revision != p.Revision {
			return staleApplication
		}
		current, err := lookupOnboarding(ctx, tx, app, scope)
		if err != nil {
			return err
		}
		if current.Revision != in.Revision || !editable(current.State) {
			return staleApplication
		}
		code := current.Code
		if current.State == "NEW" || current.State == "CANCELED" {
			code = domain.NewID(binding.SPMchID)
		} else if !binding.Equal(current.Binding) {
			return Conflict("必须使用原服务商与商家小程序重新提交")
		}
		tag, err := tx.Exec(ctx, `INSERT INTO merchant_onboardings(application_id,scope,binding,short_name,business_code,state,next_check)
  VALUES($1,$2,$3,$4,$5,'SUBMITTING',now()+interval '45 seconds')
  ON CONFLICT(application_id,scope) DO UPDATE SET binding=$3,short_name=$4,business_code=$5,applyment_id=0,
  state='SUBMITTING',revision=merchant_onboardings.revision+1,next_check=EXCLUDED.next_check,updated_at=now()
  WHERE merchant_onboardings.revision=$6`, app, scope, binding, a.ShortName, code, in.Revision)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return staleApplication
		}
		r, err = lookupOnboarding(ctx, tx, app, scope)
		if err != nil {
			return err
		}
		return store.Audit(ctx, tx, app, "onboarding.submitted", code, map[string]any{"revision": r.Revision, "industry": a.Industry, "settlement_id": a.SettlementID})
	})
	if err != nil {
		return empty, err
	}
	id, err := ch.Apply(ctx, r.Code, a)
	next := "SUBMITTED"
	if errors.Is(err, provider.ErrInvalidApplication) {
		next = "INVALID"
		id = 0
	} else if err != nil || id <= 0 {
		return empty, channelUnavailable
	}
	if err = h.updateOnboarding(ctx, &r, next, id, ""); err != nil {
		return empty, err
	}
	return r.status(p), nil
}

func (h *Service) updateOnboarding(ctx context.Context, r *onboarding, state string, id int64, sub string) error {
	var due *time.Time
	if !editable(state) && state != "FINISHED" {
		at := time.Now().Add(5 * time.Minute)
		due = &at
	}
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		var version int64
		if err := tx.QueryRow(ctx, "SELECT revision FROM merchant_onboardings WHERE business_code=$1 FOR UPDATE", r.Code).Scan(&version); err != nil {
			return err
		}
		if version != r.Revision {
			return staleApplication
		}
		if state == "FINISHED" {
			if !mchIDPattern.MatchString(sub) {
				return channelUnavailable
			}
			r.Binding.SubMchID = sub
			// Create a disabled merchant. No payment, refund or sharing authority can
			// be inferred from the signature. Only the existing admin flow grants them.
			m := domain.Merchant{ID: domain.NewID("mch"), Name: r.Name, Binding: r.Binding, RefundStrategy: "RETURN_FIRST", Revision: 1, CreatedAt: time.Now().UTC()}
			if _, err := tx.Exec(ctx, "INSERT INTO merchants(id,name,body) VALUES($1,$2,$3)", m.ID, m.Name, m); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO application_merchants(application_id,merchant_id,active,can_refund) VALUES($1,$2,true,false)", r.App, m.ID); err != nil {
				return err
			}
			r.Merchant = m.ID
		}
		err := tx.QueryRow(ctx, `UPDATE merchant_onboardings SET state=$2,applyment_id=$3,binding=$4,merchant_id=NULLIF($5,''),next_check=$6,revision=revision+1,updated_at=now()
  WHERE business_code=$1 RETURNING revision`, r.Code, state, id, r.Binding, r.Merchant, due).Scan(&r.Revision)
		if err != nil {
			return err
		}
		r.State = state
		r.ID = id
		return store.Audit(ctx, tx, "channel", "onboarding.state", r.Code, map[string]any{"application_id": r.App, "state": state, "merchant_id": r.Merchant, "revision": r.Revision})
	})
}

func validSignURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Fragment == "" && (u.Host == "pay.weixin.qq.com" || u.Host == "pay.wechatpay.cn") && len(raw) <= 2048
}

func (h *Service) OnboardingStatus(ctx context.Context, app, scope string) (OnboardingStatus, error) {
	var empty OnboardingStatus
	if !scopePattern.MatchString(scope) {
		return empty, Bad("进件范围无效")
	}
	p, err := h.OnboardingPolicy(ctx, app)
	if err != nil {
		return empty, err
	}
	r, err := lookupOnboarding(ctx, h.Store.Pool, app, scope)
	if err != nil {
		return empty, err
	}
	if r.State == "FINISHED" || r.State == "NEW" || r.State == "INVALID" || r.State == "CANCELED" || r.State == "EDITTING" ||
		(r.State == "SUBMITTING" && time.Since(r.Updated) < 30*time.Second) {
		return h.feeStatus(ctx, r, p)
	}
	original, err := h.Providers.Get(r.Binding)
	if err != nil {
		return empty, channelUnavailable
	}
	ch, ok := original.(provider.Onboarding)
	if !ok {
		return empty, channelUnavailable
	}
	result, err := ch.ApplicationStatus(ctx, r.Code)
	if errors.Is(err, provider.ErrNotFound) && r.State == "SUBMITTING" && r.ID == 0 {
		if err = h.updateOnboarding(ctx, &r, "INVALID", 0, ""); err != nil {
			return empty, err
		}
		return r.status(p), nil
	}
	if err != nil || result.Code != r.Code || result.ID <= 0 || r.ID != 0 && r.ID != result.ID {
		return empty, channelUnavailable
	}
	state, ok := strings.CutPrefix(result.State, "APPLYMENT_STATE_")
	if !ok {
		return empty, channelUnavailable
	}
	switch state {
	case "EDITTING", "AUDITING", "REJECTED", "TO_BE_CONFIRMED", "TO_BE_SIGNED", "SIGNING", "FINISHED", "CANCELED":
	default:
		return empty, channelUnavailable
	}
	if r.State != state {
		if err = h.updateOnboarding(ctx, &r, state, result.ID, result.SubMchID); err != nil {
			return empty, err
		}
	}
	if state == "FINISHED" {
		return h.feeStatus(ctx, r, p)
	}
	out := r.status(p)
	if state == "REJECTED" {
		out.Issues = result.Issues
	}
	if state == "TO_BE_CONFIRMED" || state == "TO_BE_SIGNED" || state == "AUDITING" {
		if result.SignURL != "" && !validSignURL(result.SignURL) {
			return empty, channelUnavailable
		}
		out.SignURL = result.SignURL
	}
	return out, nil
}

// The sign URL is short-lived and is returned only to the authenticated caller.
func (h *Service) refreshOnboarding(ctx context.Context) error {
	var app, scope string
	err := h.Store.Pool.QueryRow(ctx, `UPDATE merchant_onboardings SET next_check=now()+interval '5 minutes' WHERE business_code=(
 SELECT business_code FROM merchant_onboardings WHERE next_check<=now() ORDER BY next_check LIMIT 1 FOR UPDATE SKIP LOCKED)
 RETURNING application_id,scope`).Scan(&app, &scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = h.OnboardingStatus(ctx, app, scope)
	return err
}
