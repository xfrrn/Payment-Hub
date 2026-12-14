package hub

import (
	"context"
	"strings"
	"testing"
	"time"

	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/store"
)

func exampleRule(app string) domain.FeeRule {
	return domain.FeeRule{ApplicationID: app, Mode: "DEFAULT", ReceiverAccount: "1900000888", ReceiverName: "Test Company", RateBP: 300, CeilingBP: 800, Evidence: "contract-42"}
}

func TestFeeDelegationScopeAndAcknowledgment(t *testing.T) {
	h, p, app, scope, in := onboardingFixture(t)
	ctx := context.Background()
	r, err := h.PublishFeeRule(ctx, "admin", exampleRule(app))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.SubmitOnboarding(ctx, app, scope, in); err != nil {
		t.Fatal(err)
	}
	p.state = "FINISHED"
	out, err := h.OnboardingStatus(ctx, app, scope)
	if err != nil || out.Offer == nil || out.Offer.RuleID != r.ID || out.Offer.ReceiverTail != "0888" {
		t.Fatal("missing offer", err)
	}
	req := FeeAcceptance{Confirmed: true, RuleID: r.ID, MerchantID: out.MerchantID, Actor: "test-owner"}
	if h.AcceptFees(ctx, app, strings.Repeat("2", 64), req) == nil || h.AcceptFees(ctx, "other", scope, req) == nil {
		t.Fatal("scope bypass")
	}
	bad := req
	bad.Confirmed = false
	if h.AcceptFees(ctx, app, scope, bad) == nil {
		t.Fatal("accepted without affirmative consent")
	}
	bad = req
	bad.MerchantID = "wrong"
	if h.AcceptFees(ctx, app, scope, bad) == nil {
		t.Fatal("wrong merchant")
	}
	r.RateBP = 400
	r.EffectiveAt = time.Time{}
	r, err = h.PublishFeeRule(ctx, "admin", r)
	if err != nil {
		t.Fatal(err)
	}
	if h.AcceptFees(ctx, app, scope, req) == nil {
		t.Fatal("stale offer accepted")
	}
	req.RuleID = r.ID
	// An application-level refund grant alone must not mark a WeChat account as authorized.
	if err = h.LinkMerchant(ctx, "admin", app, out.MerchantID, true, true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = h.AcceptFees(ctx, app, scope, req); err != nil {
			t.Fatal(err)
		}
	}
	var valid int
	if err = h.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE event_type='merchant.readiness_changed' AND application_id=$1
        AND body#>>'{data,merchant_id}'=$2 AND body#>>'{data,agreement_version}'='1' AND body#>>'{data,can_refund}'='false'`, app, out.MerchantID).Scan(&valid); err != nil || valid != 1 {
		t.Fatal("inaccurate or duplicate agreement notice", valid, err)
	}
	st, err := h.OnboardingStatus(ctx, app, scope)
	if err != nil || st.Offer != nil || st.Agreement.Version != 1 || st.Agreement.RateBP != 400 || !st.Agreement.FollowDefault {
		t.Fatal("incorrect agreement", err)
	}
	ready, err := h.Readiness(ctx, app, out.MerchantID)
	if err != nil || ready.CanAcceptPayment || ready.CanRefund || ready.CanCollectServiceFee {
		t.Fatal("fee acknowledgment granted funds access", err)
	}
}

func TestAdjustableFeesDoNotRepricePendingOrder(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	app, id := f.app.ID, f.merchant.ID
	a, err := store.Agreement(ctx, f.h.Store.Pool, app, id)
	if err != nil {
		t.Fatal(err)
	}
	a.CeilingBP = 800
	a.FollowDefault = true
	a.EffectiveAt = time.Now().Add(-time.Minute)
	a, err = f.h.CreateAgreement(ctx, "admin", a)
	if err != nil {
		t.Fatal(err)
	}
	rev := int64(0)
	publish := func(r domain.FeeRule) {
		t.Helper()
		r.ApplicationID = app
		r.Revision = rev
		r.Evidence = "contract-42"
		saved, err := f.h.PublishFeeRule(ctx, "admin", r)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Revision != rev+1 {
			t.Fatal("non-monotonic revision")
		}
		rev = saved.Revision
	}
	check := func(want int64) {
		t.Helper()
		ready, err := f.h.Readiness(ctx, app, id)
		if err != nil || !ready.CanCollectServiceFee || ready.Agreement.RateBP != want || ready.Agreement.ID != a.ID {
			t.Fatalf("want %d, got %+v, %v", want, ready.Agreement, err)
		}
	}
	d := exampleRule(app)
	publish(d)
	if _, err = f.h.PublishFeeRule(ctx, "admin", d); err == nil {
		t.Fatal("stale update accepted")
	}
	check(300)
	b := f.merchant.Binding
	input := CreateIntent{MerchantID: id, BusinessOrderNo: "before-update", Amount: 10000, Currency: "CNY", Description: "test",
		Expected: &IntentExpectation{ConnectionID: b.ConnectionID, Provider: b.Provider, SubMchID: b.SubMchID, SubAppID: b.SubAppID, AgreementID: a.ID, AgreementVersion: a.Version, RefundStrategy: f.merchant.RefundStrategy}}
	deadline := time.Now().UTC().Add(45 * time.Minute).Truncate(time.Microsecond)
	invalid := input
	expired := deadline.Add(-time.Hour)
	invalid.OrderExpiresAt = &expired
	if _, err := f.h.CreateIntent(ctx, app, "expired-order", invalid); err == nil {
		t.Fatal("expired intent accepted")
	}
	input.OrderExpiresAt = &deadline
	intent, err := f.h.CreateIntent(ctx, app, "create-before-update", input)
	if err != nil {
		t.Fatal(err)
	}
	if !intent.ExpiresAt.Equal(deadline) || len(intent.Operations) != 0 {
		t.Fatal("reservation changed order deadline or placed a channel order")
	}
	d.RateBP = 500
	publish(d)
	repeated, err := f.h.CreateIntent(ctx, app, "create-before-update", input)
	if err != nil || repeated.ID != intent.ID || repeated.Snapshot.Agreement.RateBP != 300 {
		t.Fatal("reservation replay lost its original rate", err)
	}
	check(500)
	p, err := f.h.CreateAttempt(ctx, app, intent.ID, AttemptInput{Scene: "JSAPI", OpenID: "test_payer"})
	if err != nil || p.Snapshot.Agreement.RateBP != 300 {
		t.Fatal("pending order repriced or blocked", err)
	}
	if got := f.create(t, "new-order"); got.Snapshot.Agreement.RateBP != 500 {
		t.Fatal("new order has old fee")
	}
	d.CeilingBP = 1000
	d.RateBP = 900
	publish(d)
	check(500)
	d.RateBP = 600
	d.ReceiverAccount = "1900000777"
	publish(d)
	check(500)
	own := domain.FeeRule{AgreementID: a.ID, Mode: "FIXED", RateBP: 200}
	publish(own)
	check(200)
	d.ReceiverAccount = "1900000888"
	publish(d)
	check(200)
	own.Mode = "WAIVE"
	own.RateBP = 0
	publish(own)
	check(0)
	own.Mode = "FOLLOW"
	publish(own)
	check(600)
	own.Mode = "FIXED"
	own.RateBP = 801
	own.ApplicationID = app
	own.Revision = rev
	own.Evidence = "contract"
	if _, err = f.h.PublishFeeRule(ctx, "admin", own); err == nil {
		t.Fatal("merchant ceiling bypassed")
	}
	d.EffectiveAt = time.Now().Add(time.Hour)
	d.RateBP = 700
	publish(d)
	check(600)
	preview, err := store.ResolveFees(ctx, f.h.Store.Pool, a, time.Now().Add(2*time.Hour))
	if err != nil || preview.RateBP != 700 {
		t.Fatal("scheduled rate not applied", err)
	}
	settings, err := f.h.FeeSettings(ctx, app)
	if err != nil || settings.Revision != rev || len(settings.Stores) != 1 || settings.Stores[0].RateBP != 600 {
		t.Fatal("wrong settings", err)
	}
}

type checkedPartner struct {
	*testOnboarding
	calls int
	fail  bool
}

func (p *checkedPartner) Verify(ctx context.Context, m domain.Merchant, a domain.Agreement) (provider.Verification, error) {
	p.calls++
	if p.fail {
		return provider.Verification{}, context.DeadlineExceeded
	}
	if m.Binding.SubMchID != "1900012377" || a.ReceiverAccount != "1900000888" {
		return provider.Verification{}, Forbidden
	}
	return provider.Verification{MaxRatioBP: 500}, nil
}
func TestAutoVerificationOnlyUpdatesChannelEvidence(t *testing.T) {
	h, p, app, scope, in := onboardingFixture(t)
	ctx := context.Background()
	r, err := h.PublishFeeRule(ctx, "admin", exampleRule(app))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.SubmitOnboarding(ctx, app, scope, in); err != nil {
		t.Fatal(err)
	}
	p.state = "FINISHED"
	out, err := h.OnboardingStatus(ctx, app, scope)
	if err != nil {
		t.Fatal(err)
	}
	id := out.MerchantID
	if err = h.AcceptFees(ctx, app, scope, FeeAcceptance{Confirmed: true, RuleID: r.ID, MerchantID: id, Actor: "shop"}); err != nil {
		t.Fatal(err)
	}
	ch := &checkedPartner{testOnboarding: p}
	h.Providers["partner"] = ch
	if err = h.RefreshMerchants(ctx); err != nil || ch.calls != 0 {
		t.Fatal("verified without operator approval", err)
	}
	m, err := store.Merchant(ctx, h.Store.Pool, id, false)
	if err != nil {
		t.Fatal(err)
	}
	m.AutoVerify = true
	if _, err = h.SaveMerchant(ctx, "admin", m); err == nil {
		t.Fatal("verification without evidence")
	}
	m.VerifiedLegalName, m.Evidence = "approved shop", "checked"
	m.AccountActive, m.ProviderBound, m.SplitProductEnabled = true, true, true
	if _, err = h.SaveMerchant(ctx, "admin", m); err != nil {
		t.Fatal(err)
	}
	if err = h.RefreshMerchants(ctx); err != nil {
		t.Fatal(err)
	}
	m, err = store.Merchant(ctx, h.Store.Pool, id, false)
	if err != nil || ch.calls != 1 || !m.SplitAuthorized || m.VerifiedReceiver != r.ReceiverAccount || m.MaxRatioBP != 500 || m.VerifiedAt == nil {
		t.Fatal("missing channel evidence", err)
	}
	if m.ReturnAuthorized || m.APIRefundAuthorized || m.PaymentEnabled || m.AppIDBound {
		t.Fatal("unrelated authority granted")
	}
	if err = h.RefreshMerchants(ctx); err != nil || ch.calls != 1 {
		t.Fatal("repeated verification", err)
	}
	ch.fail = true
	if err = h.VerifyMerchant(ctx, "worker", app, id); err == nil {
		t.Fatal("missing channel error")
	}
	m, err = store.Merchant(ctx, h.Store.Pool, id, false)
	if err != nil || m.SplitAuthorized || m.VerifiedAt != nil || m.VerifiedReceiver != "" || m.MaxRatioBP != 0 {
		t.Fatal("failed verification retained authority", err)
	}
}
