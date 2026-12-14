package domain

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

const MaxAmount int64 = 100_000_000

type Status string

const (
	Queued     Status = "QUEUED"
	Unknown    Status = "UNKNOWN"
	Processing Status = "PROCESSING"
	Succeeded  Status = "SUCCEEDED"
	Failed     Status = "FAILED"
	Closed     Status = "CLOSED"
)

type Kind string

const (
	Pay      Kind = "PAY"
	Refund   Kind = "REFUND"
	Split    Kind = "SPLIT"
	Return   Kind = "RETURN"
	Unfreeze Kind = "UNFREEZE"
	Close    Kind = "CLOSE"
)

type Application struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Environment   string    `json:"environment"`
	Active        bool      `json:"active"`
	WebhookURL    string    `json:"webhook_url"`
	WebhookSecret string    `json:"-"`
	KeyHash       string    `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
}

type Binding struct {
	ConnectionID string   `json:"connection_id"`
	Provider     string   `json:"provider"`
	SPMchID      string   `json:"sp_mchid"`
	SPAppID      string   `json:"sp_appid"`
	SubMchID     string   `json:"sub_mchid"`
	SubAppID     string   `json:"sub_appid"`
	Scenes       []string `json:"scenes"`
}

func (b Binding) Equal(c Binding) bool {
	return b.ConnectionID == c.ConnectionID && b.Provider == c.Provider && b.SPMchID == c.SPMchID && b.SPAppID == c.SPAppID && b.SubMchID == c.SubMchID && b.SubAppID == c.SubAppID && slices.Equal(b.Scenes, c.Scenes)
}

type Merchant struct {
	AutoVerify          bool       `json:"auto_verify"`
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	VerifiedLegalName   string     `json:"verified_legal_name,omitempty"`
	Binding             Binding    `json:"binding"`
	AccountActive       bool       `json:"account_active"`
	ProviderBound       bool       `json:"provider_bound"`
	AppIDBound          bool       `json:"appid_bound"`
	PaymentEnabled      bool       `json:"payment_enabled"`
	RiskBlocked         bool       `json:"risk_blocked"`
	SplitProductEnabled bool       `json:"split_product_enabled"`
	SplitAuthorized     bool       `json:"split_authorized"`
	MaxRatioBP          int64      `json:"max_ratio_bp"`
	VerifiedAt          *time.Time `json:"verified_at"`
	VerifiedReceiver    string     `json:"verified_receiver"`
	ReturnAuthorized    bool       `json:"return_authorized"`
	APIRefundAuthorized bool       `json:"api_refund_authorized"`
	RefundStrategy      string     `json:"refund_strategy"`
	Evidence            string     `json:"evidence"`
	Revision            int64      `json:"revision"`
	CreatedAt           time.Time  `json:"created_at"`
}

type Agreement struct {
	CeilingBP       int64     `json:"ceiling_bp,omitempty"`
	FollowDefault   bool      `json:"follow_default,omitempty"`
	OriginRuleID    string    `json:"origin_rule_id,omitempty"`
	FeeRuleID       string    `json:"fee_rule_id,omitempty"`
	ID              string    `json:"id"`
	ApplicationID   string    `json:"application_id"`
	MerchantID      string    `json:"merchant_id"`
	Version         int64     `json:"version"`
	Mode            string    `json:"mode"`
	RateBP          int64     `json:"rate_bp"`
	Trigger         string    `json:"trigger"`
	DelaySeconds    int64     `json:"delay_seconds"`
	ReceiverAccount string    `json:"receiver_account"`
	ReceiverName    string    `json:"receiver_name"`
	EffectiveAt     time.Time `json:"effective_at"`
	Evidence        string    `json:"evidence"`
}

func (a Agreement) Validate() error {
	if a.CeilingBP < 0 || a.CeilingBP > 10000 || a.FollowDefault && a.CeilingBP == 0 || a.CeilingBP != 0 && (a.RateBP > a.CeilingBP || a.Mode != "REQUIRED_SPLIT" || a.Trigger != "AFTER_PAYMENT") {
		return errors.New("调价须有已约定的费率上限，且只支持支付后分账")
	}
	if a.RateBP < 0 || a.RateBP > 10000 || a.DelaySeconds < 0 || a.DelaySeconds > 27*86400 {
		return errors.New("费率或分账延迟不合法")
	}
	if a.Trigger != "AFTER_PAYMENT" && a.Trigger != "AFTER_FULFILLMENT" {
		return errors.New("分账触发条件不合法")
	}
	if a.Mode != "REQUIRED_SPLIT" && a.Mode != "NO_COMMISSION" && a.Mode != "OFFLINE_BILLING" {
		return errors.New("收费模式不合法")
	}
	if a.Mode == "NO_COMMISSION" && a.RateBP != 0 {
		return errors.New("免佣协议的费率必须为 0")
	}
	if a.Mode == "REQUIRED_SPLIT" && (a.ReceiverAccount == "" || a.ReceiverName == "") {
		return errors.New("必分账协议必须指定公司商户接收账户及全称")
	}
	if a.Evidence == "" || a.EffectiveAt.IsZero() {
		return errors.New("必须记录协议凭据及生效时间")
	}
	return nil
}

type Check struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Passed bool   `json:"passed"`
	Scope  string `json:"scope"`
}

type Readiness struct {
	CanAcceptPayment     bool                `json:"can_accept_payment"`
	CanCollectServiceFee bool                `json:"can_collect_service_fee"`
	Checks               []Check             `json:"checks"`
	Binding              *Binding            `json:"binding,omitempty"`
	Agreement            *ReadinessAgreement `json:"agreement,omitempty"`
	RefundStrategy       string              `json:"refund_strategy,omitempty"`
	CanRefund            bool                `json:"can_refund"`
	VerifiedAt           *time.Time          `json:"verified_at,omitempty"`
	VerifiedLegalName    string              `json:"verified_legal_name,omitempty"`
}

type ReadinessAgreement struct {
	RateBP        int64  `json:"rate_bp"`
	CeilingBP     int64  `json:"ceiling_bp,omitempty"`
	FollowDefault bool   `json:"follow_default"`
	FeeRuleID     string `json:"fee_rule_id,omitempty"`
	ID            string `json:"id"`
	Version       int64  `json:"version"`
	Mode          string `json:"mode"`
	Trigger       string `json:"trigger"`
}

func Ready(m Merchant, a Agreement, now time.Time) Readiness {
	r := Readiness{CanAcceptPayment: true, CanCollectServiceFee: true}
	add := func(code, label, scope string, ok bool) {
		r.Checks = append(r.Checks, Check{code, label, ok, scope})
		if !ok {
			r.CanCollectServiceFee = false
			if scope == "payment" {
				r.CanAcceptPayment = false
			}
		}
	}
	add("account", "特约商户账户有效", "payment", m.AccountActive && m.Binding.SubMchID != "")
	add("provider", "服务商受理关系已核验", "payment", m.ProviderBound && m.Binding.ConnectionID != "")
	add("appid", "小程序与商户号绑定已核验", "payment", m.AppIDBound && m.Binding.SubAppID != "")
	add("payment", "支付产品可用", "payment", m.PaymentEnabled && len(m.Binding.Scenes) > 0)
	add("risk", "无阻断交易的风险限制", "payment", !m.RiskBlocked)
	add("agreement", "服务费协议已生效", "fee", a.ID != "" && !a.EffectiveAt.After(now))
	add("split_product", "分账产品已开通", "fee", m.SplitProductEnabled)
	add("authorization", "分账授权有效且比例足够", "fee", m.SplitAuthorized && m.MaxRatioBP >= a.RateBP)
	add("receiver", "当前商家接收关系已核验", "fee", a.ReceiverAccount != "" && m.VerifiedReceiver == a.ReceiverAccount)
	add("verification", "渠道核验在 24 小时内", "fee", m.VerifiedAt != nil && now.Sub(*m.VerifiedAt) <= 24*time.Hour && !m.VerifiedAt.After(now.Add(time.Minute)))
	add("return", "接收方同意分账回退", "fee", m.ReturnAuthorized)
	return r
}

type Snapshot struct {
	Binding           Binding   `json:"binding"`
	Agreement         Agreement `json:"agreement"`
	NotifyURL         string    `json:"notify_url"`
	RefundFunding     string    `json:"refund_funding"`
	RefundStrategy    string    `json:"refund_strategy"`
	VerifiedLegalName string    `json:"verified_legal_name,omitempty"`
	ManagedReadiness  bool      `json:"managed_readiness,omitempty"`
}

type Payment struct {
	ID              string      `json:"id"`
	ApplicationID   string      `json:"application_id"`
	MerchantID      string      `json:"merchant_id"`
	BusinessOrderNo string      `json:"business_order_no"`
	Description     string      `json:"description"`
	Amount          int64       `json:"amount"`
	Currency        string      `json:"currency"`
	Status          Status      `json:"status"`
	Snapshot        Snapshot    `json:"snapshot"`
	TransactionID   string      `json:"transaction_id"`
	PaidAt          *time.Time  `json:"paid_at"`
	FulfilledAt     *time.Time  `json:"fulfilled_at"`
	ExpiresAt       time.Time   `json:"expires_at"`
	SplitDueAt      *time.Time  `json:"split_due_at"`
	FreezeDeadline  *time.Time  `json:"freeze_deadline"`
	CancelRequested bool        `json:"cancel_requested"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
	Operations      []Operation `json:"operations,omitempty"`
	Commission      Commission  `json:"commission"`
}

type Operation struct {
	ID              string          `json:"id"`
	PaymentID       string          `json:"payment_id"`
	Kind            Kind            `json:"kind"`
	ChannelNo       string          `json:"channel_no"`
	BusinessKey     string          `json:"business_key,omitempty"`
	Amount          int64           `json:"amount"`
	Status          Status          `json:"status"`
	Reason          string          `json:"reason,omitempty"`
	Request         json.RawMessage `json:"request,omitempty"`
	RequestHash     string          `json:"request_hash,omitempty"`
	Evidence        json.RawMessage `json:"evidence,omitempty"`
	Launch          json.RawMessage `json:"launch,omitempty"`
	SubmitCount     int             `json:"submit_count"`
	QueryCount      int             `json:"query_count"`
	LastError       string          `json:"last_error,omitempty"`
	LastAction      string          `json:"last_action,omitempty"`
	LastSubmittedAt *time.Time      `json:"last_submitted_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

func NewOperation(p *Payment, kind Kind, amount int64, now time.Time) Operation {
	id := NewID("op")
	return Operation{ID: id, PaymentID: p.ID, Kind: kind, ChannelNo: NewID("h"), Amount: amount, Status: Queued, CreatedAt: now, UpdatedAt: now}
}

func NewID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s Status) Terminal() bool    { return s == Succeeded || s == Failed || s == Closed }
func (o Operation) Reserved() bool { return o.Status != Failed && o.Status != Closed }

func Fee(amount, rateBP int64) int64 { return (amount*rateBP + 5000) / 10000 }

func (p *Payment) Total(kind Kind, successfulOnly bool) int64 {
	var n int64
	for _, o := range p.Operations {
		if o.Kind == kind && ((!successfulOnly && o.Reserved()) || o.Status == Succeeded) {
			n += o.Amount
		}
	}
	return n
}

func (p *Payment) Find(kind Kind) *Operation {
	for i := len(p.Operations) - 1; i >= 0; i-- {
		if p.Operations[i].Kind == kind {
			return &p.Operations[i]
		}
	}
	return nil
}

type Commission struct {
	Expected         int64  `json:"expected"`
	Collected        int64  `json:"collected"`
	Processing       int64  `json:"processing"`
	Returned         int64  `json:"returned"`
	ReturnProcessing int64  `json:"return_processing"`
	Outstanding      int64  `json:"outstanding"`
	ReturnDue        int64  `json:"return_due"`
	OfflineDue       int64  `json:"offline_due"`
	UnfreezeStatus   string `json:"unfreeze_status"`
}

func (p *Payment) Refresh() {
	a := p.Snapshot.Agreement
	c := Commission{Expected: Fee(p.Amount-p.Total(Refund, true), a.RateBP), Collected: p.Total(Split, true), Returned: p.Total(Return, true), UnfreezeStatus: "NOT_REQUIRED"}
	c.Processing = p.Total(Split, false) - c.Collected
	c.ReturnProcessing = p.Total(Return, false) - c.Returned
	c.Outstanding = max(0, c.Expected-(c.Collected-c.Returned))
	c.ReturnDue = max(0, c.Collected-c.Returned-c.Expected)
	if a.Mode == "OFFLINE_BILLING" {
		c.OfflineDue = c.Expected
	}
	if a.Mode == "REQUIRED_SPLIT" && p.Status == Succeeded {
		c.UnfreezeStatus = "WAITING"
		if o := p.Find(Unfreeze); o != nil {
			c.UnfreezeStatus = string(o.Status)
		}
		if p.Total(Refund, true) == p.Amount && p.Total(Split, false) == 0 {
			c.UnfreezeStatus = "NOT_REQUIRED"
		}
	}
	p.Commission = c
}

func (p *Payment) ValidateRefund(amount int64) error {
	if p.Status != Succeeded {
		return errors.New("只有已成功支付的订单可以退款")
	}
	if amount <= 0 || amount > p.Amount-p.Total(Refund, false) {
		return errors.New("退款金额超过可退款额度（含处理中及未知退款预占）")
	}
	return nil
}

func (p *Payment) Validate() error {
	if p.Amount <= 0 || p.Amount > MaxAmount || p.Currency != "CNY" {
		return fmt.Errorf("金额必须为 1 到 %d 分的整数，币种必须为 CNY", MaxAmount)
	}
	if p.BusinessOrderNo == "" || len(p.BusinessOrderNo) > 64 || p.Description == "" || len(p.Description) > 127 {
		return errors.New("业务订单号或订单描述不合法")
	}
	return nil
}
