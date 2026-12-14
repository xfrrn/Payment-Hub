package hub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"payment-hub/db"
	"payment-hub/internal/domain"
	"payment-hub/internal/provider"
	"payment-hub/internal/provider/mock"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

type fixture struct {
	h        *Service
	app      domain.Application
	merchant domain.Merchant
	adapter  *mock.Mock
}

func setup(t *testing.T) fixture {
	t.Helper()
	connection := os.Getenv("TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("设置 TEST_DATABASE_URL 运行 PostgreSQL 集成测试")
	}
	ctx := context.Background()
	base, err := pgxpool.New(ctx, connection)
	if err != nil {
		t.Fatal(err)
	}
	schema := domain.NewID("test")
	if _, err = base.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		base.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(connection)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		base.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		base.Close()
	})
	if err = db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	vault, err := security.NewVault(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	adapter := &mock.Mock{Pool: pool}
	h := &Service{Store: &store.Store{Pool: pool}, Vault: vault, Providers: provider.Registry{"mock": adapter}, Environment: "test", NotifyBaseURL: "http://localhost"}
	credentials, err := h.CreateApplication(ctx, "test", ApplicationInput{Name: "Test SaaS"})
	if err != nil {
		t.Fatal(err)
	}
	m := domain.Merchant{Name: "Merchant A", Binding: domain.Binding{ConnectionID: "mock", SubMchID: "1900000109", SubAppID: "wx0000000000000002", Scenes: []string{"JSAPI", "NATIVE"}}, AccountActive: true, ProviderBound: true, AppIDBound: true, PaymentEnabled: true, SplitProductEnabled: true, SplitAuthorized: true, ReturnAuthorized: true, Evidence: "mock test authorization"}
	m, err = h.SaveMerchant(ctx, "test", m)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.LinkMerchant(ctx, "test", credentials.Application.ID, m.ID, true, true); err != nil {
		t.Fatal(err)
	}
	_, err = h.CreateAgreement(ctx, "test", domain.Agreement{ApplicationID: credentials.Application.ID, MerchantID: m.ID, Mode: "REQUIRED_SPLIT", RateBP: 500, Trigger: "AFTER_PAYMENT", ReceiverAccount: "1900000888", ReceiverName: "Test Company", EffectiveAt: time.Now().Add(-time.Hour), Evidence: "test agreement"})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.VerifyMerchant(ctx, "test", credentials.Application.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	m, err = store.Merchant(ctx, pool, m.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{h, credentials.Application, m, adapter}
}

func (f fixture) create(t *testing.T, number string) *domain.Payment {
	t.Helper()
	p, err := f.h.CreateIntent(context.Background(), f.app.ID, "create-"+number, CreateIntent{MerchantID: f.merchant.ID, BusinessOrderNo: number, Amount: 10000, Currency: "CNY", Description: "test order"})
	if err != nil {
		t.Fatal(err)
	}
	p, err = f.h.CreateAttempt(context.Background(), f.app.ID, p.ID, AttemptInput{Scene: "JSAPI", OpenID: "test_openid"})
	if err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 1)
	return f.get(t, p.ID)
}

func (f fixture) get(t *testing.T, id string) *domain.Payment {
	t.Helper()
	p, err := f.h.Payment(context.Background(), f.app.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f fixture) tick(t *testing.T, id string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := f.h.Store.Pool.Exec(context.Background(), "UPDATE jobs SET next_at=now(),lease_until=NULL WHERE payment_id=$1", id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.h.ProcessOne(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
}

func (f fixture) paid(t *testing.T, id string) {
	t.Helper()
	p := f.get(t, id)
	if err := f.adapter.CompletePayment(context.Background(), p.Find(domain.Pay).ChannelNo); err != nil {
		t.Fatal(err)
	}
	f.tick(t, id, 7)
}

func TestPostgresPaymentRefundReturnLifecycle(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "lifecycle")
	f.paid(t, p.ID)
	p = f.get(t, p.ID)
	if p.Status != domain.Succeeded || p.Commission.Collected != 500 || p.Commission.UnfreezeStatus != "SUCCEEDED" {
		t.Fatalf("not collected and unfrozen: %+v", p)
	}
	for i, amount := range []int64{4000, 6000} {
		r, err := f.h.CreateRefund(ctx, f.app.ID, fmt.Sprintf("refund-key-%d", i), RefundInput{PaymentID: p.ID, BusinessRefundNo: fmt.Sprintf("r%d", i), Amount: amount, Reason: "test refund"})
		if err != nil {
			t.Fatal(err)
		}
		f.tick(t, p.ID, 7)
		o, _, err := f.h.Refund(ctx, f.app.ID, r.ID)
		if err != nil || o.Status != domain.Succeeded {
			t.Fatal(o, err)
		}
	}
	p = f.get(t, p.ID)
	if p.Total(domain.Refund, true) != 10000 || p.Commission.Returned != 500 || p.Commission.Expected != 0 || p.Commission.ReturnDue != 0 {
		t.Fatalf("refund conservation: %+v", p.Commission)
	}
	var paid, refund, collected, returned int64
	if err := f.h.Store.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount) FILTER(WHERE kind='PAY'),0),COALESCE(SUM(amount) FILTER(WHERE kind='REFUND'),0),COALESCE(SUM(amount) FILTER(WHERE kind='SPLIT'),0),COALESCE(SUM(amount) FILTER(WHERE kind='RETURN'),0) FROM fund_facts WHERE payment_id=$1`, p.ID).Scan(&paid, &refund, &collected, &returned); err != nil {
		t.Fatal(err)
	}
	if paid != refund || collected != returned {
		t.Fatal(paid, refund, collected, returned)
	}
	if _, err := f.h.Store.Pool.Exec(ctx, "UPDATE fund_facts SET amount=0 WHERE payment_id=$1", p.ID); err == nil {
		t.Fatal("financial facts mutable")
	}
}

func TestPostgresManagedIntentBindingAndRefundPermission(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ready, err := f.h.Readiness(ctx, f.app.ID, f.merchant.ID)
	if err != nil || ready.Binding == nil || ready.Agreement == nil || !ready.CanRefund || ready.VerifiedAt == nil {
		t.Fatalf("incomplete readiness projection: %+v %v", ready, err)
	}
	expected := IntentExpectation{ConnectionID: ready.Binding.ConnectionID, Provider: ready.Binding.Provider,
		SubMchID: ready.Binding.SubMchID, SubAppID: ready.Binding.SubAppID, AgreementID: ready.Agreement.ID,
		AgreementVersion: ready.Agreement.Version + 1, RefundStrategy: ready.RefundStrategy}
	input := CreateIntent{MerchantID: f.merchant.ID, BusinessOrderNo: "managed-1", Amount: 100, Currency: "CNY",
		Description: "managed order", Expected: &expected}
	if p, err := f.h.CreateIntent(ctx, f.app.ID, "managed-intent", input); p != nil || err == nil {
		t.Fatalf("stale agreement created an intent: %+v %v", p, err)
	}
	expected.AgreementVersion = ready.Agreement.Version
	p, err := f.h.CreateIntent(ctx, f.app.ID, "managed-intent", input)
	if err != nil || !p.Snapshot.ManagedReadiness || p.Snapshot.Agreement.ID != expected.AgreementID {
		t.Fatalf("matching binding did not create immutable snapshot: %+v %v", p, err)
	}
	if err := f.h.LinkMerchant(ctx, "test", f.app.ID, f.merchant.ID, false, true); err != nil {
		t.Fatal(err)
	}
	attempt := AttemptInput{Scene: "JSAPI", OpenID: "test_openid"}
	if _, err = f.h.CreateAttempt(ctx, f.app.ID, p.ID, attempt); !errors.Is(err, Forbidden) {
		t.Fatalf("revoked refund permission did not stop new payment: %v", err)
	}
	if _, err := f.h.Payment(ctx, f.app.ID, p.ID); err != nil {
		t.Fatalf("refund authorization affected historical payment query: %v", err)
	}
	if err := f.h.LinkMerchant(ctx, "test", f.app.ID, f.merchant.ID, true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.CreateAttempt(ctx, f.app.ID, p.ID, attempt); err != nil {
		t.Fatalf("matched and authorized payment attempt was rejected: %v", err)
	}
}

func TestPostgresIdempotencyAndConcurrentRefundReservations(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := CreateIntent{MerchantID: f.merchant.ID, BusinessOrderNo: "same", Amount: 10000, Currency: "CNY", Description: "same order"}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := f.h.CreateIntent(ctx, f.app.ID, "same-key-0001", in)
			if err != nil {
				errs <- err
			} else {
				ids <- p.ID
			}
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	var first string
	for id := range ids {
		if first == "" {
			first = id
		}
		if first != id {
			t.Fatal("duplicate intents")
		}
	}
	in.Amount++
	if _, err := f.h.CreateIntent(ctx, f.app.ID, "same-key-0001", in); err == nil {
		t.Fatal("conflicting idempotency request accepted")
	}
	p := f.create(t, "concurrent")
	f.paid(t, p.ID)
	var successes atomic.Int32
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := f.h.CreateRefund(ctx, f.app.ID, fmt.Sprintf("concurrent-%d", i), RefundInput{PaymentID: p.ID, BusinessRefundNo: fmt.Sprintf("r%d", i), Amount: 6000}); err == nil {
				successes.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("concurrent refunds accepted: %d", successes.Load())
	}
	p = f.get(t, p.ID)
	if p.Total(domain.Refund, false) != 6000 {
		t.Fatal("reservation missing")
	}
}

func TestPostgresDuplicateAndOutOfOrderInbox(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "inbox")
	pay := p.Find(domain.Pay)
	if err := f.adapter.CompletePayment(ctx, pay.ChannelNo); err != nil {
		t.Fatal(err)
	}
	var request provider.Request
	if err := json.Unmarshal(pay.Request, &request); err != nil {
		t.Fatal(err)
	}
	result, err := f.adapter.Query(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	n := provider.Notification{ID: "same-notification", Kind: domain.Pay, Number: pay.ChannelNo, Result: result}
	for i := 0; i < 3; i++ {
		if err = f.h.Receive(ctx, "mock", n); err != nil {
			t.Fatal(err)
		}
	}
	f.tick(t, p.ID, 1)
	n.ID = "late-processing"
	n.Result.Status = domain.Processing
	if err = f.h.Receive(ctx, "mock", n); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 1)
	p = f.get(t, p.ID)
	if p.Status != domain.Succeeded {
		t.Fatal("late event downgraded paid state")
	}
	var count int
	if err = f.h.Store.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM outbox WHERE event_type='payment.succeeded'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	n.ID = "tampered-amount"
	n.Result.Amount++
	if f.h.Receive(ctx, "mock", n) == nil {
		t.Fatal("amount mismatch accepted")
	}
}

type lostResponse struct {
	provider.Provider
	lost    bool
	submits int
}

func (p *lostResponse) Submit(ctx context.Context, r provider.Request) (provider.Result, error) {
	p.submits++
	res, err := p.Provider.Submit(ctx, r)
	if r.Kind == domain.Split && !p.lost && err == nil {
		p.lost = true
		return provider.Result{}, errors.New("connection lost after channel acceptance")
	}
	return res, err
}

func TestPostgresWorkerRecoversLostSplitResponse(t *testing.T) {
	f := setup(t)
	fault := &lostResponse{Provider: f.adapter}
	f.h.Providers["mock"] = fault
	p := f.create(t, "lost-response")
	f.paid(t, p.ID)
	p = f.get(t, p.ID)
	if !fault.lost || p.Commission.Collected != 500 || p.Find(domain.Split).SubmitCount != 1 {
		t.Fatalf("split recovery: %+v", p.Find(domain.Split))
	}
	var count int
	if err := f.h.Store.Pool.QueryRow(context.Background(), "SELECT COUNT(*) FROM mock_channel_operations WHERE kind='SPLIT'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

func TestPostgresAuthorizationRevocationKeepsHistoricalRefunds(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "before-revoke")
	f.paid(t, p.ID)
	m, err := store.Merchant(ctx, f.h.Store.Pool, f.merchant.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	m.SplitAuthorized = false
	if _, err = f.h.SaveMerchant(ctx, "test", m); err != nil {
		t.Fatal(err)
	}
	if _, err = f.h.CreateIntent(ctx, f.app.ID, "after-revoke-001", CreateIntent{MerchantID: m.ID, BusinessOrderNo: "after", Amount: 100, Currency: "CNY", Description: "test"}); err == nil {
		t.Fatal("new strict payment allowed after revocation")
	}
	if _, err = f.h.CreateRefund(ctx, f.app.ID, "historical-refund", RefundInput{PaymentID: p.ID, BusinessRefundNo: "historical", Amount: 10000}); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 7)
	p = f.get(t, p.ID)
	if p.Total(domain.Refund, true) != 10000 || p.Commission.Returned != 500 {
		t.Fatal(p.Commission)
	}
}

func TestPostgresScopeAndImmutableAgreementSnapshot(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "snapshot")
	other, err := f.h.CreateApplication(ctx, "test", ApplicationInput{Name: "Unrelated app"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.h.Payment(ctx, other.Application.ID, p.ID); !errors.Is(err, Forbidden) {
		t.Fatalf("cross-app access: %v", err)
	}
	if _, err = f.h.CreateRefund(ctx, other.Application.ID, "scope-refund-key", RefundInput{PaymentID: p.ID, BusinessRefundNo: "r", Amount: 1}); !errors.Is(err, Forbidden) {
		t.Fatalf("cross-app refund: %v", err)
	}
	a := p.Snapshot.Agreement
	a.RateBP = 1000
	a.EffectiveAt = time.Now().Add(-time.Minute)
	if _, err = f.h.CreateAgreement(ctx, "test", a); err != nil {
		t.Fatal(err)
	}
	f.paid(t, p.ID)
	p = f.get(t, p.ID)
	if p.Commission.Collected != 500 || p.Snapshot.Agreement.RateBP != 500 {
		t.Fatal("historical agreement changed")
	}
}

func TestPostgresWebhookSignatureRetryAndDeadLetter(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var attempts atomic.Int32
	var bodyID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e Event
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
			t.Error(err)
		}
		if bodyID == "" {
			bodyID = e.ID
		} else if bodyID != e.ID {
			t.Error("event id changed on retry")
		}
		attempts.Add(1)
		w.WriteHeader(503)
	}))
	defer server.Close()
	if err := f.h.UpdateApplication(ctx, "test", f.app.ID, f.app.Name, server.URL, true); err != nil {
		t.Fatal(err)
	}
	p := f.create(t, "webhook")
	f.paid(t, p.ID)
	if _, err := f.h.Store.Pool.Exec(ctx, "UPDATE outbox SET status='DISABLED' WHERE event_type<>'payment.succeeded'"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if _, err := f.h.Store.Pool.Exec(ctx, "UPDATE outbox SET next_at=now() WHERE event_type='payment.succeeded'"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.h.DeliverOne(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var status string
	if err := f.h.Store.Pool.QueryRow(ctx, "SELECT status FROM outbox WHERE event_type='payment.succeeded'").Scan(&status); err != nil {
		t.Fatal(err)
	}
	if attempts.Load() == 0 || status != "DEAD" {
		t.Fatal(attempts.Load(), status)
	}
}

func TestPostgresRefundBeforeFulfillmentAndFreezeDeadline(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a, err := store.Agreement(ctx, f.h.Store.Pool, f.app.ID, f.merchant.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.Trigger = "AFTER_FULFILLMENT"
	a.EffectiveAt = time.Now().Add(-time.Minute)
	if _, err = f.h.CreateAgreement(ctx, "test", a); err != nil {
		t.Fatal(err)
	}
	p := f.create(t, "before-fulfillment")
	f.paid(t, p.ID)
	if f.get(t, p.ID).Find(domain.Split) != nil {
		t.Fatal("split before fulfillment")
	}
	if _, err = f.h.CreateRefund(ctx, f.app.ID, "before-split-refund", RefundInput{PaymentID: p.ID, BusinessRefundNo: "r-before", Amount: 4000}); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 4)
	if err = f.h.ConfirmFulfillment(ctx, f.app.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 6)
	p = f.get(t, p.ID)
	if p.Commission.Collected != 300 || p.Total(domain.Refund, true) != 4000 {
		t.Fatal(p.Commission)
	}
	p2 := f.create(t, "deadline")
	f.paid(t, p2.ID)
	if err = f.h.Store.WithPayment(ctx, p2.ID, func(tx pgx.Tx, p *domain.Payment) error {
		past := time.Now().Add(-time.Minute)
		p.FreezeDeadline = &past
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p2.ID, 4)
	p2 = f.get(t, p2.ID)
	if p2.Find(domain.Split) != nil || p2.Commission.UnfreezeStatus != "SUCCEEDED" || p2.Commission.Outstanding != 500 {
		t.Fatal(p2.Commission)
	}
}

type badBill struct{ provider.Provider }

func (b badBill) Bills(ctx context.Context, binding domain.Binding, date string, includeSharing bool) (provider.Bill, error) {
	bill, err := b.Provider.Bills(ctx, binding, date, includeSharing)
	if err == nil {
		bill.Trade = []byte(strings.Replace(string(bill.Trade), "100.00", "99.00", 1))
	}
	return bill, err
}

func TestPostgresReconciliationCreatesActionableDifference(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := f.create(t, "bill")
	f.paid(t, p.ID)
	f.h.Providers["mock"] = badBill{f.adapter}
	date := time.Now().In(china).Format("2006-01-02")
	ids, err := f.h.createReconciliation(ctx, "test", f.merchant.ID, date)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.h.reconcile(ctx, ids[0], f.merchant.ID, date, f.merchant.Binding); err != nil {
		t.Fatal(err)
	}
	var status, kind string
	if err = f.h.Store.Pool.QueryRow(ctx, "SELECT status FROM reconciliation_runs WHERE id=$1", ids[0]).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if err = f.h.Store.Pool.QueryRow(ctx, "SELECT kind FROM reconciliation_differences WHERE run_id=$1", ids[0]).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if status != "DIFFERENCES" || kind != "AMOUNT_MISMATCH" {
		t.Fatal(status, kind)
	}
	if _, err = f.h.Store.Pool.Exec(ctx, "DELETE FROM channel_bills WHERE run_id=$1", ids[0]); err == nil {
		t.Fatal("bill evidence mutable")
	}
}

func TestPostgresConsumerRefundSurvivesFailedCommissionReturn(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	m, err := store.Merchant(ctx, f.h.Store.Pool, f.merchant.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	m.RefundStrategy = "CONSUMER_FIRST"
	if _, err = f.h.SaveMerchant(ctx, "test", m); err != nil {
		t.Fatal(err)
	}
	p := f.create(t, "return-failure")
	f.paid(t, p.ID)
	r, err := f.h.CreateRefund(ctx, f.app.ID, "return-failure-refund", RefundInput{PaymentID: p.ID, BusinessRefundNo: "r1", Amount: 4000})
	if err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 3)
	p = f.get(t, p.ID)
	ret := p.Find(domain.Return)
	if ret == nil {
		t.Fatal("return not planned")
	}
	if _, err = f.h.Store.Pool.Exec(ctx, `UPDATE mock_channel_operations SET result=jsonb_set(result,'{status}','"FAILED"') WHERE number=$1`, ret.ChannelNo); err != nil {
		t.Fatal(err)
	}
	f.tick(t, p.ID, 3)
	op, p, err := f.h.Refund(ctx, f.app.ID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if op.Status != domain.Succeeded || p.Commission.Returned != 0 || p.Commission.ReturnDue != 200 || p.Find(domain.Return).Status != domain.Failed {
		t.Fatal(op.Status, p.Commission)
	}
}
