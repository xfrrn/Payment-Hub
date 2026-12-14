package hub

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"

	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
)

type testOnboarding struct {
	provider.Provider
	state, sign  string
	mu           sync.Mutex
	code         string
	submissions  int
	loseResponse bool
}

func (p *testOnboarding) Binding() domain.Binding {
	return domain.Binding{Provider: "wechat_partner", SPMchID: "1900000012", ConnectionID: "partner", SPAppID: "wx0000000000000044"}
}
func (p *testOnboarding) UploadDocument(context.Context, []byte, string) (string, error) {
	return "private-media-id", nil
}
func (p *testOnboarding) Apply(_ context.Context, code string, a provider.Application) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if a.SettlementID != "123" || a.License != "private-media-id" || a.IDBack != "private-media-id" {
		return 0, errors.New("invalid application")
	}
	p.submissions++
	p.code = code
	if p.loseResponse {
		return 0, context.DeadlineExceeded
	}
	return 12345678912345678, nil
}
func (p *testOnboarding) ApplicationStatus(_ context.Context, code string) (provider.ApplicationStatus, error) {
	if code != p.code {
		return provider.ApplicationStatus{}, provider.ErrNotFound
	}
	return provider.ApplicationStatus{Code: code, ID: 12345678912345678, State: "APPLYMENT_STATE_" + p.state, SignURL: p.sign, SubMchID: "1900012377",
		Issues: []provider.Issue{{Field: "身份证", Reason: "图片不清晰"}}}, nil
}

func onboardingFixture(t *testing.T) (*Service, *testOnboarding, string, string, OnboardingSubmission) {
	t.Helper()
	ctx := context.Background()
	f := setup(t)
	h, app, scope := f.h, f.app.ID, strings.Repeat("1", 64)
	partner := &testOnboarding{Provider: f.adapter, sign: "https://pay.weixin.qq.com/public/sign?sign=sensitive"}
	h.Providers["partner"] = partner
	if p, err := h.OnboardingStatus(ctx, app, scope); err != nil || p.State != "DISABLED" {
		t.Fatal("must opt in", err)
	}
	policy := OnboardingPolicy{Connection: "partner", Enabled: true, Rules: []Industry{{Name: "测试行业", SettlementID: "123"}}}
	if err := h.SaveOnboardingPolicy(ctx, "test-operator", app, policy); err != nil {
		t.Fatal(err)
	}
	if err := h.SaveOnboardingPolicy(ctx, "test-operator", app, policy); err == nil {
		t.Fatal("stale policy accepted")
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	upload := func(kind string) string {
		receipt, err := h.UploadDocument(ctx, app, scope, DocumentInput{kind, b.Bytes()})
		if err != nil || strings.Contains(receipt, "private-media-id") {
			t.Fatal("document", err)
		}
		return receipt
	}
	a := provider.Application{AppID: "wx0000000000000012", LegalName: "测试公司", Representative: "测试法人", CreditCode: "91350211M000100Y43", ShortName: "测试商家", SubjectType: "enterprise", Industry: "测试行业", SoleOwner: true,
		Mobile: "13800138000", Email: "owner@example.test", ServicePhone: "4000000000", IDNumber: "110101199001010000", Address: "测试地址", Begin: "2020-01-01", End: "长期", Bank: "测试银行", AccountNumber: "11223344556677",
		License: upload("license"), IDFront: upload("id_front"), IDBack: upload("id_back")}
	return h, partner, app, scope, OnboardingSubmission{PolicyRevision: 1, Application: a}
}

func TestOnboardingIsolationAndSigning(t *testing.T) {
	h, p, app, scope, in := onboardingFixture(t)
	ctx := context.Background()
	other := strings.Repeat("2", 64)
	if _, err := h.SubmitOnboarding(ctx, app, other, in); err == nil {
		t.Fatal("foreign receipts accepted")
	}
	bad := in
	bad.Application.IDBack = bad.Application.IDFront
	if _, err := h.SubmitOnboarding(ctx, app, scope, bad); err == nil {
		t.Fatal("document kinds interchanged")
	}
	bad = in
	bad.Application.Personal = true
	if _, err := h.SubmitOnboarding(ctx, app, scope, bad); err == nil {
		t.Fatal("enterprise personal account")
	}
	bad = in
	bad.Application.SoleOwner = false
	if _, err := h.SubmitOnboarding(ctx, app, scope, bad); err == nil {
		t.Fatal("unreported owners")
	}
	bad = in
	bad.Application.Industry = "其他行业"
	if _, err := h.SubmitOnboarding(ctx, app, scope, bad); err == nil {
		t.Fatal("unknown industry")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = h.SubmitOnboarding(ctx, app, scope, in) }()
	}
	wg.Wait()
	if p.submissions != 1 {
		t.Fatal("duplicate channel submission", p.submissions)
	}
	if out, err := h.OnboardingStatus(ctx, app, other); err != nil || out.State != "NEW" || out.SignURL != "" {
		t.Fatal("cross-tenant read", err)
	}
	if out, err := h.OnboardingStatus(ctx, "other", scope); err != nil || out.State != "DISABLED" || out.SignURL != "" {
		t.Fatal("cross-app read", err)
	}
	get := func(state string) OnboardingStatus {
		p.state = state
		out, err := h.OnboardingStatus(ctx, app, scope)
		if err != nil || out.State != state {
			t.Fatalf("%s: %v", state, err)
		}
		return out
	}
	initial := p.code
	rejected := get("REJECTED")
	if len(rejected.Issues) != 1 || rejected.SignURL != "" {
		t.Fatal("missing rejection")
	}
	in.Revision = rejected.Revision
	if _, err := h.SubmitOnboarding(ctx, app, scope, in); err != nil || initial != p.code {
		t.Fatal("failed to correct same application", err)
	}
	for _, state := range []string{"AUDITING", "TO_BE_CONFIRMED", "TO_BE_SIGNED"} {
		out := get(state)
		if out.SignURL != p.sign || out.SubMchID != "" || out.MerchantID != "" {
			t.Fatal("early payment binding or missing signature")
		}
	}
	p.sign = "https://pay.weixin.qq.com.example.test/sign"
	if _, err := h.OnboardingStatus(ctx, app, scope); err == nil {
		t.Fatal("untrusted sign URL")
	}
	if r := get("SIGNING"); r.SignURL != "" || r.SubMchID != "" {
		t.Fatal("premature activation")
	}
	done := get("FINISHED")
	if done.SubMchID != "1900012377" || done.MerchantID == "" || done.SignURL != "" || get("FINISHED").MerchantID != done.MerchantID {
		t.Fatal("completion not idempotent")
	}
	m, err := store.Merchant(ctx, h.Store.Pool, done.MerchantID, false)
	if err != nil || m.Binding.SubAppID != in.Application.AppID || m.AccountActive || m.APIRefundAuthorized || m.PaymentEnabled || m.SplitAuthorized || m.VerifiedAt != nil || m.Evidence != "" {
		t.Fatal("unverified permissions", err)
	}
	m.PaymentEnabled = true
	if _, err = h.SaveMerchant(ctx, "test", m); err == nil {
		t.Fatal("a signed application was accepted as proof of payment authority")
	}
	if err = Permission(ctx, h.Store.Pool, app, m.ID, true); err == nil {
		t.Fatal("auto-authorized refunds")
	}
	if _, err = h.SubmitOnboarding(ctx, app, scope, in); err == nil || p.submissions != 2 {
		t.Fatal("completed application re-submitted")
	}
	var raw string
	if err = h.Store.Pool.QueryRow(ctx, `SELECT row_to_json(o)::text || (SELECT json_agg(metadata)::text FROM audit_log) FROM merchant_onboardings o WHERE scope=$1`, scope).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"private-media-id", in.Application.IDNumber, in.Application.Mobile, in.Application.AccountNumber, "sign=sensitive", in.Application.Address} {
		if strings.Contains(raw, v) {
			t.Fatal("sensitive material persisted")
		}
	}
}

func TestOnboardingWorkerRecoversUnknownSubmission(t *testing.T) {
	h, p, app, scope, in := onboardingFixture(t)
	ctx := context.Background()
	p.loseResponse = true
	if _, err := h.SubmitOnboarding(ctx, app, scope, in); err == nil {
		t.Fatal("lost response reported as success")
	}
	if _, err := h.SubmitOnboarding(ctx, app, scope, in); err == nil || p.submissions != 1 {
		t.Fatal("repeated submission")
	}
	p.state = "FINISHED"
	if _, err := h.Store.Pool.Exec(ctx, "UPDATE merchant_onboardings SET updated_at=now()-interval '1 minute',next_check=now()"); err != nil {
		t.Fatal(err)
	}
	if err := h.refreshOnboarding(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := lookupOnboarding(ctx, h.Store.Pool, app, scope)
	if err != nil || r.Merchant == "" || r.State != "FINISHED" || p.submissions != 1 {
		t.Fatal("lost result not reconciled", err)
	}
}
