package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
)

type Industry struct {
	Name           string `json:"name"`
	SettlementID   string `json:"settlement_id"`
	NeedsDocuments bool   `json:"needs_documents"`
}

type OnboardingPolicy struct {
	Connection string     `json:"connection_id"`
	Enabled    bool       `json:"enabled"`
	Rules      []Industry `json:"rules"`
	Revision   int64      `json:"revision"`
}

var scopePattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var numberPattern = regexp.MustCompile(`^[0-9]{1,32}$`)
var phonePattern = regexp.MustCompile(`^[0-9+-]{5,20}$`)
var creditPattern = regexp.MustCompile(`^9[0-9A-HJ-NPQRTUWXY]{17}$`)
var identityPattern = regexp.MustCompile(`^[0-9]{17}[0-9X]$`)

func field(v string, min, max int) bool {
	n := utf8.RuneCountInString(v)
	return n >= min && n <= max && strings.TrimSpace(v) == v && !strings.ContainsFunc(v, unicode.IsControl)
}

func (h *Service) OnboardingPolicy(ctx context.Context, app string) (OnboardingPolicy, error) {
	var p OnboardingPolicy
	err := h.Store.Pool.QueryRow(ctx, "SELECT connection_id,enabled,rules,revision FROM onboarding_policies WHERE application_id=$1", app).Scan(&p.Connection, &p.Enabled, &p.Rules, &p.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	return p, err
}

func (h *Service) SaveOnboardingPolicy(ctx context.Context, actor, app string, p OnboardingPolicy) error {
	if _, ok := h.Providers[p.Connection].(provider.Onboarding); !ok || h.Providers[p.Connection].Binding().Provider != "wechat_partner" {
		return Bad("请选择已配置的微信支付服务商账户")
	}
	if len(p.Rules) < 1 || len(p.Rules) > 50 {
		return Bad("请配置 1 到 50 个行业")
	}
	seen := map[string]bool{}
	for _, r := range p.Rules {
		if !field(r.Name, 1, 100) || seen[r.Name] || !numberPattern.MatchString(r.SettlementID) {
			return Bad("行业重复、名称或微信结算规则 ID 无效")
		}
		seen[r.Name] = true
	}
	return h.Store.Tx(ctx, func(tx pgx.Tx) error {
		var revision int64
		err := tx.QueryRow(ctx, `INSERT INTO onboarding_policies(application_id,connection_id,rules,enabled) VALUES($1,$2,$3,$4)
  ON CONFLICT(application_id) DO UPDATE SET connection_id=$2,rules=$3,enabled=$4,revision=onboarding_policies.revision+1
  WHERE onboarding_policies.revision=$5 RETURNING revision`, app, p.Connection, p.Rules, p.Enabled, p.Revision).Scan(&revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return Conflict("进件配置已改变，请刷新")
		}
		if err != nil {
			return err
		}
		return store.Audit(ctx, tx, actor, "onboarding.policy", app, map[string]any{"revision": revision, "enabled": p.Enabled, "connection_id": p.Connection, "rules": p.Rules})
	})
}

func (h *Service) activePolicy(ctx context.Context, app, scope string) (OnboardingPolicy, provider.Onboarding, error) {
	if !scopePattern.MatchString(scope) {
		return OnboardingPolicy{}, nil, Bad("无效的商家范围")
	}
	p, err := h.OnboardingPolicy(ctx, app)
	if err != nil {
		return p, nil, err
	}
	channel, ok := h.Providers[p.Connection].(provider.Onboarding)
	if !p.Enabled || !ok || h.Providers[p.Connection].Binding().Provider != "wechat_partner" {
		return p, nil, Forbidden
	}
	return p, channel, nil
}

type DocumentInput struct {
	Kind  string `json:"kind"`
	Image []byte `json:"image"`
}

type documentReceipt struct {
	ID    string `json:"id"`
	Until int64  `json:"until"`
}

// Receipts cannot be reused for a different tenant, app, connection, or document kind.
func documentContext(app, scope, kind string, p OnboardingPolicy) string {
	return fmt.Sprintf("onboard:%s:%s:%s:%d:%s", app, scope, p.Connection, p.Revision, kind)
}

func (h *Service) UploadDocument(ctx context.Context, app, scope string, d DocumentInput) (string, error) {
	p, ch, err := h.activePolicy(ctx, app, scope)
	if err != nil {
		return "", err
	}
	switch d.Kind {
	case "license", "id_front", "id_back", "qualification", "screenshot", "owner_front", "owner_back":
	default:
		return "", Bad("资料类型无效")
	}
	if len(d.Image) == 0 || len(d.Image) > 2<<20 {
		return "", Bad("图片大小超过限制")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(d.Image))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 20000000 {
		return "", Bad("图片格式或分辨率无效")
	}
	if _, _, err = image.Decode(bytes.NewReader(d.Image)); err != nil {
		return "", Bad("图片内容无效")
	}
	id, err := ch.UploadDocument(ctx, d.Image, "image/"+format)
	if err != nil || id == "" {
		return "", &Error{502, "微信支付未接受该图片，请检查后重试"}
	}
	b, err := json.Marshal(documentReceipt{id, time.Now().Add(time.Hour).Unix()})
	if err != nil {
		return "", err
	}
	return h.Vault.Seal(string(b), documentContext(app, scope, d.Kind, p))
}

func validDocument(number, begin, end string) bool {
	from, err := time.Parse(time.DateOnly, begin)
	if err != nil || !identityPattern.MatchString(number) || from.Year() < 1900 || !from.Before(time.Now()) {
		return false
	}
	if end == "长期" {
		return true
	}
	until, err := time.Parse(time.DateOnly, end)
	return err == nil && until.After(from) && until.Add(24*time.Hour).After(time.Now())
}

func (h *Service) prepareApplication(app, scope string, p OnboardingPolicy, a *provider.Application) error {
	if !appIDPattern.MatchString(a.AppID) || !field(a.ShortName, 1, 64) || !field(a.LegalName, 2, 128) || !field(a.Representative, 2, 100) ||
		!creditPattern.MatchString(a.CreditCode) && !(a.SubjectType == "individual_business" && len(a.CreditCode) == 15 && numberPattern.MatchString(a.CreditCode)) {
		return Bad("请检查营业执照及小程序信息")
	}
	if a.SubjectType == "enterprise" {
		if a.Personal || !field(a.Address, 1, 512) || a.SoleOwner != (len(a.Beneficiaries) == 0) || len(a.Beneficiaries) > 4 {
			return Bad("请核对企业账户及受益人信息")
		}
	} else if a.SubjectType != "individual_business" || len(a.Beneficiaries) != 0 || a.Address != "" {
		return Bad("不支持该主体或证件类型")
	}
	email, err := mail.ParseAddress(a.Email)
	if err != nil || email.Address != a.Email || !phonePattern.MatchString(a.Mobile) || !phonePattern.MatchString(a.ServicePhone) || !validDocument(a.IDNumber, a.Begin, a.End) {
		return Bad("请核对管理员联系方式和身份证有效期")
	}
	if !field(a.Bank, 1, 128) || !field(a.Branch, 0, 128) || !numberPattern.MatchString(a.AccountNumber) || len(a.AccountNumber) < 6 {
		return Bad("结算银行资料无效")
	}
	for _, rule := range p.Rules {
		if a.Industry == rule.Name && (!rule.NeedsDocuments || len(a.Qualifications) > 0) {
			a.SettlementID = rule.SettlementID
		}
	}
	if a.SettlementID == "" || len(a.Qualifications) > 5 || len(a.Screenshots) > 5 {
		return Bad("所属行业、资质或小程序截图不符合要求")
	}
	var invalid bool
	open := func(kind string, v *string) {
		raw, err := h.Vault.Open(*v, documentContext(app, scope, kind, p))
		var receipt documentReceipt
		if err != nil || json.Unmarshal([]byte(raw), &receipt) != nil || receipt.ID == "" || receipt.Until < time.Now().Unix() {
			invalid = true
			return
		}
		*v = receipt.ID
	}
	open("license", &a.License)
	open("id_front", &a.IDFront)
	open("id_back", &a.IDBack)
	for i := range a.Beneficiaries {
		b := &a.Beneficiaries[i]
		if !field(b.Name, 2, 100) || !field(b.Address, 1, 512) || !validDocument(b.IDNumber, b.Begin, b.End) {
			return Bad("受益人资料无效")
		}
		open("owner_front", &b.Front)
		open("owner_back", &b.Back)
	}
	for i := range a.Qualifications {
		open("qualification", &a.Qualifications[i])
	}
	for i := range a.Screenshots {
		open("screenshot", &a.Screenshots[i])
	}
	if invalid {
		return Bad("进件图片缺失、已失效或与申请不符，请重新上传")
	}
	return nil
}
