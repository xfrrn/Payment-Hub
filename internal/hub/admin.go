package hub

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/domain"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

type ApplicationInput struct {
	Name       string `json:"name"`
	WebhookURL string `json:"webhook_url"`
}
type Credentials struct {
	Application   domain.Application `json:"application"`
	APIKey        string             `json:"api_key"`
	WebhookSecret string             `json:"webhook_secret"`
}

func (h *Service) CreateApplication(ctx context.Context, actor string, in ApplicationInput) (Credentials, error) {
	var out Credentials
	if in.Name == "" || len(in.Name) > 100 {
		return out, Bad("应用名称长度必须为 1 到 100")
	}
	if err := security.ValidateWebhookURL(in.WebhookURL, h.Environment != "production"); err != nil {
		return out, Bad(err.Error())
	}
	a := domain.Application{ID: domain.NewID("app"), Name: in.Name, Environment: h.Environment, Active: true, WebhookURL: in.WebhookURL, CreatedAt: time.Now().UTC()}
	key, err := security.APIKey(a.ID)
	if err != nil {
		return out, err
	}
	webhook, err := security.APIKey("whsec")
	if err != nil {
		return out, err
	}
	a.KeyHash = security.Hash(key)
	a.WebhookSecret, err = h.Vault.Seal(webhook, a.ID)
	if err != nil {
		return out, err
	}
	err = h.Store.Tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO applications(id,name,environment,key_hash,webhook_url,webhook_secret,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, a.ID, a.Name, a.Environment, a.KeyHash, a.WebhookURL, a.WebhookSecret, a.CreatedAt)
		if err != nil {
			return err
		}
		return store.Audit(ctx, tx, actor, "application.created", a.ID, map[string]any{"name": a.Name})
	})
	return Credentials{a, key, webhook}, err
}

func (h *Service) UpdateApplication(ctx context.Context, actor, id, name, url string, active bool) error {
	if name == "" || len(name) > 100 {
		return Bad("应用名称不合法")
	}
	if err := security.ValidateWebhookURL(url, h.Environment != "production"); err != nil {
		return Bad(err.Error())
	}
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE applications SET name=$2,webhook_url=$3,active=$4 WHERE id=$1", id, name, url, active)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return store.Audit(ctx, tx, actor, "application.updated", id, map[string]any{"name": name, "webhook_url": url, "active": active})
	})
}

func (h *Service) RotateApplicationKey(ctx context.Context, actor, id string) (string, error) {
	key, err := security.APIKey(id)
	if err != nil {
		return "", err
	}
	err = h.Store.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE applications SET key_hash=$2 WHERE id=$1", id, security.Hash(key))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return store.Audit(ctx, tx, actor, "application.key_rotated", id, map[string]any{})
	})
	return key, err
}

var mchIDPattern = regexp.MustCompile(`^[0-9]{6,32}$`)
var appIDPattern = regexp.MustCompile(`^wx[A-Za-z0-9]{16}$`)

func (h *Service) SaveMerchant(ctx context.Context, actor string, m domain.Merchant) (domain.Merchant, error) {
	if m.RefundStrategy == "" {
		m.RefundStrategy = "RETURN_FIRST"
	}
	if m.RefundStrategy != "RETURN_FIRST" && m.RefundStrategy != "CONSUMER_FIRST" {
		return m, Bad("退款策略必须为 RETURN_FIRST 或 CONSUMER_FIRST")
	}
	if m.Name == "" || len(m.Name) > 100 || len(m.Evidence) > 2000 {
		return m, Bad("商家名称或核验凭据不合法")
	}
	m.VerifiedLegalName = strings.TrimSpace(m.VerifiedLegalName)
	if utf8.RuneCountInString(m.VerifiedLegalName) > 120 || strings.ContainsFunc(m.VerifiedLegalName, unicode.IsControl) ||
		(m.VerifiedLegalName != "" && m.Evidence == "") {
		return m, Bad("已核验的收款主体全称及核验凭据不合法")
	}
	p, ok := h.Providers[m.Binding.ConnectionID]
	if !ok {
		return m, Bad("渠道接入身份不存在")
	}
	base := p.Binding()
	m.Binding.Provider = base.Provider
	m.Binding.SPMchID = base.SPMchID
	m.Binding.SPAppID = base.SPAppID
	if !mchIDPattern.MatchString(m.Binding.SubMchID) || !appIDPattern.MatchString(m.Binding.SubAppID) {
		return m, Bad("特约商户号或商家小程序 AppID 不合法")
	}
	if len(m.Binding.Scenes) == 0 || len(m.Binding.Scenes) > 2 {
		return m, Bad("至少配置一种支付场景")
	}
	seen := map[string]bool{}
	for _, s := range m.Binding.Scenes {
		if (s != "JSAPI" && s != "NATIVE") || seen[s] {
			return m, Bad("支付场景不合法或重复")
		}
		seen[s] = true
	}
	if m.AutoVerify && (m.Binding.Provider != "wechat_partner" || !m.AccountActive || !m.ProviderBound || !m.SplitProductEnabled || m.VerifiedLegalName == "" || strings.TrimSpace(m.Evidence) == "") {
		return m, Bad("自动核验需要微信服务商渠道、已核对的收款主体、有效受理关系和分账产品")
	}
	if (m.AccountActive || m.ProviderBound || m.AppIDBound || m.PaymentEnabled || m.SplitProductEnabled || m.SplitAuthorized || m.ReturnAuthorized || m.APIRefundAuthorized) && m.Evidence == "" {
		return m, Bad("启用能力前必须保存商户平台核验或授权凭据")
	}
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		if m.ID == "" {
			m.ID = domain.NewID("mch")
			m.CreatedAt = time.Now().UTC()
			m.Revision = 1
			m.VerifiedAt = nil
			m.VerifiedReceiver = ""
			m.MaxRatioBP = 0
		} else {
			old, err := store.Merchant(ctx, tx, m.ID, true)
			if err != nil {
				return err
			}
			if m.Revision != old.Revision {
				return Conflict("商家配置已被其他操作修改，请刷新后重试")
			}
			m.CreatedAt = old.CreatedAt
			m.Revision = old.Revision + 1
			m.MaxRatioBP = old.MaxRatioBP
			m.VerifiedAt = old.VerifiedAt
			m.VerifiedReceiver = old.VerifiedReceiver
			if !old.Binding.Equal(m.Binding) || old.VerifiedLegalName != m.VerifiedLegalName || !m.SplitAuthorized || !m.SplitProductEnabled {
				m.VerifiedAt = nil
				m.VerifiedReceiver = ""
				m.MaxRatioBP = 0
			}
		}
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO merchants(id,name,body) VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,body=EXCLUDED.body", m.ID, m.Name, b)
		if err != nil {
			return err
		}
		if err = store.Audit(ctx, tx, actor, "merchant.configured", m.ID, map[string]any{"revision": m.Revision, "sub_mchid": m.Binding.SubMchID, "split_authorized": m.SplitAuthorized, "auto_verify": m.AutoVerify, "risk_blocked": m.RiskBlocked, "legal_name_verified": m.VerifiedLegalName != ""}); err != nil {
			return err
		}
		return h.readinessEvents(ctx, tx, m.ID)
	})
	return m, err
}

func (h *Service) LinkMerchant(ctx context.Context, actor, appID, merchantID string, canRefund, active bool) error {
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO application_merchants(application_id,merchant_id,can_refund,active) VALUES($1,$2,$3,$4) ON CONFLICT(application_id,merchant_id) DO UPDATE SET can_refund=EXCLUDED.can_refund,active=EXCLUDED.active`, appID, merchantID, canRefund, active)
		if err != nil {
			return err
		}
		if err = store.Audit(ctx, tx, actor, "application.merchant_access", appID, map[string]any{"merchant_id": merchantID, "can_refund": canRefund, "active": active}); err != nil {
			return err
		}
		return h.readinessEvents(ctx, tx, merchantID)
	})
}

func (h *Service) CreateAgreement(ctx context.Context, actor string, a domain.Agreement) (domain.Agreement, error) {
	a.OriginRuleID, a.FeeRuleID = "", ""
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		if a.FollowDefault {
			if _, err := lockRules(ctx, tx, a.ApplicationID); err != nil {
				return err
			}
			d, err := store.FeeRuleAt(ctx, tx, a.ApplicationID, "", a.EffectiveAt)
			if err != nil {
				return err
			}
			if d.ID != "" && (d.ReceiverAccount != a.ReceiverAccount || d.ReceiverName != a.ReceiverName || d.RateBP != a.RateBP) {
				return Conflict("跟随默认时，初始费率和接收方必须与生效时的商城默认设置一致")
			}
		}
		return h.saveAgreement(ctx, tx, actor, &a)
	})
	return a, err
}

func (h *Service) saveAgreement(ctx context.Context, tx pgx.Tx, actor string, a *domain.Agreement) error {
	if err := a.Validate(); err != nil {
		return Bad(err.Error())
	}
	if len(a.ReceiverName) > 200 || len(a.ReceiverAccount) > 32 || len(a.Evidence) > 2000 {
		return Bad("协议字段长度超过限制")
	}
	if a.Mode == "REQUIRED_SPLIT" && !mchIDPattern.MatchString(a.ReceiverAccount) {
		return Bad("首期只支持公司商户号作为接收方")
	}
	if _, err := store.Merchant(ctx, tx, a.MerchantID, true); err != nil {
		return err
	}
	var linked bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM application_merchants WHERE application_id=$1 AND merchant_id=$2 AND active)", a.ApplicationID, a.MerchantID).Scan(&linked); err != nil {
		return err
	}
	if !linked {
		return Bad("先关联应用与商家")
	}
	if err := tx.QueryRow(ctx, "SELECT COALESCE(MAX(version),0)+1 FROM merchant_agreements WHERE application_id=$1 AND merchant_id=$2", a.ApplicationID, a.MerchantID).Scan(&a.Version); err != nil {
		return err
	}
	a.ID = domain.NewID("agr")
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO merchant_agreements(id,application_id,merchant_id,version,effective_at,body) VALUES($1,$2,$3,$4,$5,$6)", a.ID, a.ApplicationID, a.MerchantID, a.Version, a.EffectiveAt, b); err != nil {
		return err
	}
	if err = store.Audit(ctx, tx, actor, "agreement.created", a.ID, map[string]any{"application_id": a.ApplicationID, "merchant_id": a.MerchantID, "version": a.Version, "rate_bp": a.RateBP, "receiver_account": a.ReceiverAccount, "mode": a.Mode}); err != nil {
		return err
	}
	return h.readinessEvents(ctx, tx, a.MerchantID)
}

func (h *Service) VerifyMerchant(ctx context.Context, actor, appID, merchantID string) error {
	m, err := store.Merchant(ctx, h.Store.Pool, merchantID, false)
	if err != nil {
		return err
	}
	if err = Permission(ctx, h.Store.Pool, appID, merchantID, false); err != nil {
		return err
	}
	a, err := store.Agreement(ctx, h.Store.Pool, appID, merchantID)
	if err != nil {
		return err
	}
	if a.Mode != "REQUIRED_SPLIT" {
		return Bad("只有已配置必分账协议的商家需要分账核验")
	}
	p, err := h.Providers.Get(m.Binding)
	if err != nil {
		return err
	}
	verification, verifyErr := p.Verify(ctx, m, a)
	err = h.Store.Tx(ctx, func(tx pgx.Tx) error {
		current, err := store.Merchant(ctx, tx, merchantID, true)
		if err != nil {
			return err
		}
		if current.Revision != m.Revision {
			return Conflict("核验期间商家配置发生变化，请重新核验")
		}
		currentAgreement, err := store.Agreement(ctx, tx, appID, merchantID)
		if err != nil {
			return err
		}
		if currentAgreement.ID != a.ID {
			return Conflict("核验期间协议发生变化，请重新核验")
		}
		if err = Permission(ctx, tx, appID, merchantID, false); err != nil {
			return err
		}
		if current.AutoVerify && current.Binding.Provider == "wechat_partner" {
			// A successful channel check verifies BOTH the per-store maximum and
			// the relationship with the receiver. Never infer refunds or return rights.
			current.SplitAuthorized = verifyErr == nil && verification.MaxRatioBP > 0
		}
		current.Revision++
		current.VerifiedAt = nil
		current.MaxRatioBP = 0
		current.VerifiedReceiver = ""
		action := "merchant.verification_failed"
		if verifyErr == nil {
			now := time.Now().UTC()
			current.VerifiedAt = &now
			current.VerifiedReceiver = a.ReceiverAccount
			current.MaxRatioBP = verification.MaxRatioBP
			action = "merchant.verified"
		}
		b, err := json.Marshal(current)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE merchants SET body=$2 WHERE id=$1", merchantID, b); err != nil {
			return err
		}
		proof := verification.Evidence
		if len(proof) == 0 {
			proof = json.RawMessage(`{}`)
		}
		if _, err = tx.Exec(ctx, "INSERT INTO merchant_verifications(id,merchant_id,agreement_id,success,evidence) VALUES($1,$2,$3,$4,$5)", domain.NewID("verify"), merchantID, a.ID, verifyErr == nil, proof); err != nil {
			return err
		}
		if err = store.Audit(ctx, tx, actor, action, merchantID, map[string]any{"agreement_id": a.ID, "max_ratio_bp": current.MaxRatioBP, "success": verifyErr == nil}); err != nil {
			return err
		}
		return h.readinessEvents(ctx, tx, merchantID)
	})
	if err != nil {
		return err
	}
	if verifyErr != nil {
		return &Error{502, "渠道核验失败：" + verifyErr.Error()}
	}
	return nil
}

func (h *Service) RetryOutbox(ctx context.Context, actor, id string) error {
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE outbox SET status='PENDING',attempts=0,next_at=now() WHERE id=$1 AND status='DEAD'", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("仅允许重投 DEAD 通知")
		}
		return store.Audit(ctx, tx, actor, "webhook.requeued", id, map[string]any{})
	})
}
