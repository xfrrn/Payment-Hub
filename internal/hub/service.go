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
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string      { return e.Message }
func Bad(message string) error      { return &Error{400, message} }
func Conflict(message string) error { return &Error{409, message} }

var Forbidden = &Error{403, "应用没有该商家或操作的权限"}

type Service struct {
	Virtual       *VirtualPayments
	Store         *store.Store
	Vault         *security.Vault
	Providers     provider.Registry
	Environment   string
	NotifyBaseURL string
	RefundFunding string
}

func Permission(ctx context.Context, q store.Queryer, appID, merchantID string, refund bool) error {
	var allowed bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM application_merchants am JOIN applications a ON a.id=am.application_id WHERE am.application_id=$1 AND am.merchant_id=$2 AND a.active AND am.active AND (NOT $3 OR am.can_refund))`, appID, merchantID, refund).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return Forbidden
	}
	return nil
}

func (h *Service) Payment(ctx context.Context, appID, id string) (*domain.Payment, error) {
	p, err := store.Payment(ctx, h.Store.Pool, id, false)
	if err != nil {
		return nil, err
	}
	if p.ApplicationID != appID {
		return nil, Forbidden
	}
	if err = Permission(ctx, h.Store.Pool, appID, p.MerchantID, false); err != nil {
		return nil, err
	}
	return p, nil
}

type CreateIntent struct {
	OrderExpiresAt  *time.Time         `json:"order_expires_at,omitempty"`
	MerchantID      string             `json:"merchant_id"`
	BusinessOrderNo string             `json:"business_order_no"`
	Amount          int64              `json:"amount"`
	Currency        string             `json:"currency"`
	Description     string             `json:"description"`
	Expected        *IntentExpectation `json:"expected,omitempty"`
}

type IntentExpectation struct {
	ConnectionID      string `json:"connection_id"`
	Provider          string `json:"provider"`
	SubMchID          string `json:"sub_mchid"`
	SubAppID          string `json:"sub_appid"`
	AgreementID       string `json:"agreement_id"`
	AgreementVersion  int64  `json:"agreement_version"`
	VerifiedLegalName string `json:"verified_legal_name,omitempty"`
	RefundStrategy    string `json:"refund_strategy"`
}

func (e *IntentExpectation) matches(b domain.Binding, a domain.Agreement, collector, refundStrategy string) bool {
	return e == nil || e.ConnectionID == b.ConnectionID && e.Provider == b.Provider &&
		e.SubMchID == b.SubMchID && e.SubAppID == b.SubAppID && e.AgreementID == a.ID && e.AgreementVersion == a.Version &&
		e.VerifiedLegalName == collector && e.RefundStrategy == refundStrategy
}

func idem(ctx context.Context, tx pgx.Tx, appID, key string, input any) (string, string, error) {
	if len(key) < 8 || len(key) > 128 {
		return "", "", Bad("Idempotency-Key 长度必须为 8 到 128")
	}
	b, err := json.Marshal(input)
	if err != nil {
		return "", "", err
	}
	hash := security.Hash(string(b))
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", appID+":"+key); err != nil {
		return "", "", err
	}
	var oldHash, id string
	err = tx.QueryRow(ctx, "SELECT request_hash,resource_id FROM idempotency_keys WHERE application_id=$1 AND key=$2", appID, key).Scan(&oldHash, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return hash, "", nil
	}
	if err != nil {
		return "", "", err
	}
	if oldHash != hash {
		return "", "", Conflict("相同幂等键不能用于不同请求")
	}
	return hash, id, nil
}

func saveIdem(ctx context.Context, tx pgx.Tx, appID, key, hash, id string) error {
	_, err := tx.Exec(ctx, "INSERT INTO idempotency_keys(application_id,key,request_hash,resource_id) VALUES($1,$2,$3,$4)", appID, key, hash, id)
	return err
}

func (h *Service) CreateIntent(ctx context.Context, appID, key string, in CreateIntent) (*domain.Payment, error) {
	var result *domain.Payment
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		if err := Permission(ctx, tx, appID, in.MerchantID, false); err != nil {
			return err
		}
		hash, id, err := idem(ctx, tx, appID, key, struct {
			Action string
			Input  CreateIntent
		}{"create_intent", in})
		if err != nil {
			return err
		}
		if id != "" {
			result, err = store.Payment(ctx, tx, id, false)
			if err == nil && !in.Expected.matches(result.Snapshot.Binding, result.Snapshot.Agreement, result.Snapshot.VerifiedLegalName, result.Snapshot.RefundStrategy) {
				return Conflict("订单绑定或协议已变化")
			}
			return err
		}
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", appID+":"+in.MerchantID+":"+in.BusinessOrderNo); err != nil {
			return err
		}
		var existing string
		err = tx.QueryRow(ctx, "SELECT id FROM payment_intents WHERE application_id=$1 AND merchant_id=$2 AND business_order_no=$3", appID, in.MerchantID, in.BusinessOrderNo).Scan(&existing)
		if err == nil {
			p, err := store.Payment(ctx, tx, existing, false)
			if err != nil {
				return err
			}
			if p.Amount != in.Amount || p.Currency != in.Currency || p.Description != in.Description {
				return Conflict("业务订单号已存在，金额、币种和描述不能改变")
			}
			if !in.Expected.matches(p.Snapshot.Binding, p.Snapshot.Agreement, p.Snapshot.VerifiedLegalName, p.Snapshot.RefundStrategy) {
				return Conflict("订单绑定或协议已变化")
			}
			result = p
			return saveIdem(ctx, tx, appID, key, hash, p.ID)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		m, err := store.Merchant(ctx, tx, in.MerchantID, true)
		if err != nil {
			return err
		}
		a, err := store.Agreement(ctx, tx, appID, in.MerchantID)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		r := domain.Ready(m, a, now)
		if a.ID == "" {
			return Conflict("商家没有已生效的服务费或免佣协议")
		}
		collector := m.VerifiedLegalName
		if m.Binding.Provider == "mock" {
			collector = ""
		}
		if !in.Expected.matches(m.Binding, a, collector, m.RefundStrategy) {
			return Conflict("订单绑定或协议已变化")
		}
		if in.Expected != nil {
			if err := Permission(ctx, tx, appID, in.MerchantID, true); err != nil {
				return err
			}
			if m.Binding.Provider != "mock" && (!m.APIRefundAuthorized || collector == "") {
				return Conflict("商家收款主体或服务商 API 退款授权未核验")
			}
		}
		if !r.CanAcceptPayment {
			return Conflict("商家收款条件未就绪")
		}
		if a.Mode == "REQUIRED_SPLIT" && !r.CanCollectServiceFee {
			return Conflict("商家必须分账，但授权、比例或接收关系未就绪")
		}
		if _, err = h.Providers.Get(m.Binding); err != nil {
			return Conflict(err.Error())
		}
		p := &domain.Payment{ID: domain.NewID("pi"), ApplicationID: appID, MerchantID: m.ID, BusinessOrderNo: in.BusinessOrderNo, Amount: in.Amount, Currency: in.Currency, Description: in.Description, Status: domain.Queued, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(30 * time.Minute), Snapshot: domain.Snapshot{Binding: m.Binding, Agreement: a, NotifyURL: h.NotifyBaseURL + "/callbacks/" + m.Binding.ConnectionID, RefundFunding: h.RefundFunding}}
		if in.OrderExpiresAt != nil {
			if in.Expected == nil || !in.OrderExpiresAt.After(now) || in.OrderExpiresAt.After(now.Add(24*time.Hour)) {
				return Bad("订单有效期不合法")
			}
			p.ExpiresAt = in.OrderExpiresAt.UTC()
		}
		p.Snapshot.RefundStrategy = m.RefundStrategy
		p.Snapshot.VerifiedLegalName = collector
		p.Snapshot.ManagedReadiness = in.Expected != nil
		if err = p.Validate(); err != nil {
			return Bad(err.Error())
		}
		if err = store.SavePayment(ctx, tx, p); err != nil {
			return err
		}
		if err = saveIdem(ctx, tx, appID, key, hash, p.ID); err != nil {
			return err
		}
		result = p
		return store.Audit(ctx, tx, appID, "payment_intent.created", p.ID, map[string]any{"amount": p.Amount, "merchant_id": p.MerchantID})
	})
	return result, err
}

type AttemptInput struct {
	Scene  string `json:"scene"`
	OpenID string `json:"openid"`
}

func (h *Service) CreateAttempt(ctx context.Context, appID, id string, in AttemptInput) (*domain.Payment, error) {
	if in.Scene != "JSAPI" && in.Scene != "NATIVE" {
		return nil, Bad("支付场景必须为 JSAPI 或 NATIVE")
	}
	if in.Scene == "JSAPI" && (len(in.OpenID) < 5 || len(in.OpenID) > 128) {
		return nil, Bad("JSAPI 必须传入当前商家小程序下的 OpenID")
	}
	err := h.Store.WithPayment(ctx, id, func(tx pgx.Tx, p *domain.Payment) error {
		if p.ApplicationID != appID {
			return Forbidden
		}
		if err := Permission(ctx, tx, appID, p.MerchantID, false); err != nil {
			return err
		}
		if o := p.Find(domain.Pay); o != nil {
			var req provider.Request
			if err := json.Unmarshal(o.Request, &req); err != nil {
				return err
			}
			if req.Scene != in.Scene || req.OpenID != in.OpenID {
				return Conflict("支付尝试已存在，场景及付款身份不能改变")
			}
			return nil
		}
		if p.Status != domain.Queued || time.Now().After(p.ExpiresAt) {
			return Conflict("支付意图已结束或已过期")
		}
		m, err := store.Merchant(ctx, tx, p.MerchantID, true)
		if err != nil {
			return err
		}
		a := p.Snapshot.Agreement
		if p.Snapshot.ManagedReadiness {
			if err := Permission(ctx, tx, appID, p.MerchantID, true); err != nil {
				return err
			}
			current, err := store.Agreement(ctx, tx, appID, p.MerchantID)
			if err != nil {
				return err
			}
			if current.ID != a.ID || current.Version != a.Version || m.RefundStrategy != p.Snapshot.RefundStrategy ||
				(m.Binding.Provider != "mock" && (!m.APIRefundAuthorized || m.VerifiedLegalName != p.Snapshot.VerifiedLegalName)) {
				return Conflict("商家收款主体、分账协议或退款授权已变更")
			}
		}
		r := domain.Ready(m, a, time.Now())
		if !r.CanAcceptPayment || (a.Mode == "REQUIRED_SPLIT" && !r.CanCollectServiceFee) {
			return Conflict("商家当前支付或分账授权未就绪")
		}
		if !m.Binding.Equal(p.Snapshot.Binding) {
			return Conflict("商家账户配置已变更，请创建新的支付意图")
		}
		allowed := false
		for _, scene := range p.Snapshot.Binding.Scenes {
			if scene == in.Scene {
				allowed = true
			}
		}
		if !allowed {
			return Conflict("商家未开通此支付场景")
		}
		now := time.Now().UTC()
		o := domain.NewOperation(p, domain.Pay, p.Amount, now)
		req := provider.Request{Kind: domain.Pay, Number: o.ChannelNo, PaymentNumber: o.ChannelNo, Snapshot: p.Snapshot, Amount: p.Amount, Total: p.Amount, Description: p.Description, Scene: in.Scene, OpenID: in.OpenID, ExpiresAt: p.ExpiresAt}
		o.Request, err = json.Marshal(req)
		if err != nil {
			return err
		}
		o.RequestHash = security.Hash(string(o.Request))
		p.Operations = append(p.Operations, o)
		p.Status = domain.Processing
		return store.ScheduleNow(ctx, tx, p.ID)
	})
	if err != nil {
		return nil, err
	}
	return h.Payment(ctx, appID, id)
}

type RefundInput struct {
	PaymentID        string `json:"payment_intent_id"`
	BusinessRefundNo string `json:"business_refund_no"`
	Amount           int64  `json:"amount"`
	Reason           string `json:"reason"`
}

func (h *Service) CreateRefund(ctx context.Context, appID, key string, in RefundInput) (*domain.Operation, error) {
	if in.BusinessRefundNo == "" || len(in.BusinessRefundNo) > 64 || len(in.Reason) > 80 {
		return nil, Bad("业务退款号或原因不合法")
	}
	var result *domain.Operation
	err := h.Store.Tx(ctx, func(tx pgx.Tx) error {
		hash, oldID, err := idem(ctx, tx, appID, key, struct {
			Action string
			Input  RefundInput
		}{"refund", in})
		if err != nil {
			return err
		}
		p, err := store.Payment(ctx, tx, in.PaymentID, true)
		if err != nil {
			return err
		}
		if p.ApplicationID != appID {
			return Forbidden
		}
		if err = Permission(ctx, tx, appID, p.MerchantID, true); err != nil {
			return err
		}
		for i := range p.Operations {
			o := &p.Operations[i]
			if o.Kind == domain.Refund && (o.ID == oldID || o.BusinessKey == in.BusinessRefundNo) {
				if o.Amount != in.Amount || o.Reason != in.Reason {
					return Conflict("重复退款号的金额和原因不能改变")
				}
				result = o
				if oldID != "" {
					return nil
				}
				return saveIdem(ctx, tx, appID, key, hash, o.ID)
			}
		}
		if oldID != "" {
			return errors.New("幂等记录关联的退款不存在")
		}
		if err = p.ValidateRefund(in.Amount); err != nil {
			return Conflict(err.Error())
		}
		o := domain.NewOperation(p, domain.Refund, in.Amount, time.Now().UTC())
		o.BusinessKey = in.BusinessRefundNo
		o.Reason = in.Reason
		p.Operations = append(p.Operations, o)
		if err = store.SavePayment(ctx, tx, p); err != nil {
			return err
		}
		if err = saveIdem(ctx, tx, appID, key, hash, o.ID); err != nil {
			return err
		}
		if err = store.Schedule(ctx, tx, p.ID, time.Now()); err != nil {
			return err
		}
		result = &o
		return store.Audit(ctx, tx, appID, "refund.requested", o.ID, map[string]any{"payment_id": p.ID, "amount": in.Amount})
	})
	return result, err
}

func (h *Service) ConfirmFulfillment(ctx context.Context, appID, id string) error {
	return h.ConfirmFulfillmentAs(ctx, appID, id, appID)
}

func (h *Service) ConfirmFulfillmentAs(ctx context.Context, appID, id, actor string) error {
	return h.Store.WithPayment(ctx, id, func(tx pgx.Tx, p *domain.Payment) error {
		if p.ApplicationID != appID {
			return Forbidden
		}
		if err := Permission(ctx, tx, appID, p.MerchantID, false); err != nil {
			return err
		}
		if p.Status != domain.Succeeded {
			return Conflict("只有已支付订单可以确认履约")
		}
		if p.FulfilledAt != nil {
			return nil
		}
		now := time.Now().UTC()
		p.FulfilledAt = &now
		if err := store.Schedule(ctx, tx, p.ID, now); err != nil {
			return err
		}
		return store.Audit(ctx, tx, actor, "fulfillment.confirmed", p.ID, map[string]any{})
	})
}

func (h *Service) Cancel(ctx context.Context, appID, id string) error {
	return h.Store.WithPayment(ctx, id, func(tx pgx.Tx, p *domain.Payment) error {
		if p.ApplicationID != appID {
			return Forbidden
		}
		if err := Permission(ctx, tx, appID, p.MerchantID, false); err != nil {
			return err
		}
		if p.Status == domain.Succeeded {
			return Conflict("订单已支付，请发起退款")
		}
		if p.Status == domain.Closed {
			return nil
		}
		p.CancelRequested = true
		if p.Find(domain.Pay) == nil {
			p.Status = domain.Closed
			return h.Event(ctx, tx, p, "payment.closed", p.ID)
		}
		return store.Schedule(ctx, tx, p.ID, time.Now())
	})
}

func (h *Service) Readiness(ctx context.Context, appID, merchantID string) (domain.Readiness, error) {
	if err := Permission(ctx, h.Store.Pool, appID, merchantID, false); err != nil {
		return domain.Readiness{}, err
	}
	m, err := store.Merchant(ctx, h.Store.Pool, merchantID, false)
	if err != nil {
		return domain.Readiness{}, err
	}
	a, err := store.Agreement(ctx, h.Store.Pool, appID, merchantID)
	if err != nil {
		return domain.Readiness{}, err
	}
	r := domain.Ready(m, a, time.Now())
	r.Binding = &m.Binding
	r.Agreement = &domain.ReadinessAgreement{RateBP: a.RateBP, CeilingBP: a.CeilingBP, FeeRuleID: a.FeeRuleID, FollowDefault: a.FollowDefault, ID: a.ID, Version: a.Version, Mode: a.Mode, Trigger: a.Trigger}
	r.RefundStrategy = m.RefundStrategy
	r.VerifiedAt = m.VerifiedAt
	r.VerifiedLegalName = m.VerifiedLegalName
	refundErr := Permission(ctx, h.Store.Pool, appID, merchantID, true)
	if refundErr != nil && !errors.Is(refundErr, Forbidden) {
		return domain.Readiness{}, refundErr
	}
	r.CanRefund = refundErr == nil && (m.Binding.Provider == "mock" || m.APIRefundAuthorized)
	return r, nil
}

func (h *Service) Refund(ctx context.Context, appID, id string) (*domain.Operation, *domain.Payment, error) {
	var paymentID string
	if err := h.Store.Pool.QueryRow(ctx, "SELECT payment_id FROM money_operations WHERE id=$1 AND kind='REFUND'", id).Scan(&paymentID); err != nil {
		return nil, nil, err
	}
	p, err := h.Payment(ctx, appID, paymentID)
	if err != nil {
		return nil, nil, err
	}
	for i := range p.Operations {
		if p.Operations[i].ID == id {
			return &p.Operations[i], p, nil
		}
	}
	return nil, nil, fmt.Errorf("refund missing: %s", id)
}
