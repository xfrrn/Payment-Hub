package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"payment-hub/db"
	"payment-hub/internal/config"
	"payment-hub/internal/domain"
	"payment-hub/internal/hub"
	"payment-hub/internal/provider"
	"payment-hub/internal/provider/mock"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

func TestHTTPAuthenticationScopeAndInputBoundary(t *testing.T) {
	connection := os.Getenv("TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("设置 TEST_DATABASE_URL 运行 HTTP/PostgreSQL 集成测试")
	}
	ctx := context.Background()
	base, err := pgxpool.New(ctx, connection)
	if err != nil {
		t.Fatal(err)
	}
	schema := domain.NewID("api_test")
	if _, err = base.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(connection)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 4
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
	h := &hub.Service{Store: &store.Store{Pool: pool}, Vault: vault, Providers: provider.Registry{"mock": &mock.Mock{Pool: pool}}, Environment: "test", NotifyBaseURL: "http://localhost"}
	credentials, err := h.CreateApplication(ctx, "test", hub.ApplicationInput{Name: "HTTP app"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := h.CreateApplication(ctx, "test", hub.ApplicationInput{Name: "Other app"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := h.SaveMerchant(ctx, "test", domain.Merchant{Name: "HTTP merchant", Binding: domain.Binding{ConnectionID: "mock", SubMchID: "1900000199", SubAppID: "wx0000000000000199", Scenes: []string{"JSAPI"}}, AccountActive: true, ProviderBound: true, AppIDBound: true, PaymentEnabled: true, Evidence: "mock HTTP test"})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.LinkMerchant(ctx, "test", credentials.Application.ID, m.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err = h.CreateAgreement(ctx, "test", domain.Agreement{ApplicationID: credentials.Application.ID, MerchantID: m.ID, Mode: "NO_COMMISSION", Trigger: "AFTER_PAYMENT", EffectiveAt: time.Now().Add(-time.Minute), Evidence: "HTTP test agreement"}); err != nil {
		t.Fatal(err)
	}
	admin := strings.Repeat("a", 40)
	confirmation := strings.Repeat("b", 40)
	server := (&Server{Hub: h, Config: config.Config{Environment: "test", Provider: "mock", AdminToken: admin, ConfirmationToken: confirmation}}).Handler()
	call := func(method, path, key, confirm, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		if confirm != "" {
			r.Header.Set("X-Admin-Confirmation", confirm)
		}
		r.Header.Set("Idempotency-Key", "http-create-order-001")
		if strings.HasPrefix(path, "/v1/refunds") {
			r.Header.Set("Idempotency-Key", "http-refund-order-001")
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}
	applicationPolicy := "/admin/applications/" + credentials.Application.ID + "/onboarding"
	onboarding := "/v1/merchant-onboarding/" + strings.Repeat("a", 64)
	for _, path := range []string{"/admin/overview", "/v1/payment-intents/missing", applicationPolicy, onboarding} {
		if got := call("GET", path, "", "", "").Code; got != 401 {
			t.Fatalf("missing credentials %s: %d", path, got)
		}
	}
	if got := call("GET", "/admin/overview", credentials.APIKey, "", "").Code; got != 401 {
		t.Fatal("application credential became admin", got)
	}
	if got := call("PUT", applicationPolicy, credentials.APIKey, confirmation, "{}").Code; got != 401 {
		t.Fatal("application managed its own onboarding rules", got)
	}
	if got := call("PUT", applicationPolicy, admin, "", "{}").Code; got != 403 {
		t.Fatal("missing onboarding confirmation accepted", got)
	}
	if got := call("GET", onboarding, credentials.APIKey, "", ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"state":"DISABLED"`) || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("onboarding must be explicitly enabled", got.Code)
	}
	if got := call("GET", "/v1/merchant-onboarding/invalid", credentials.APIKey, "", "").Code; got != 400 {
		t.Fatal("invalid onboarding scope", got)
	}
	for _, path := range []string{onboarding, onboarding + "/documents", "/v1/virtual-payments/launch"} {
		if got := call("POST", path, admin, confirmation, "{}").Code; got != 401 {
			t.Fatal("admin impersonated a client application", got)
		}
	}
	if got := call("POST", onboarding+"/documents", credentials.APIKey, "", "{}").Code; got != 403 {
		t.Fatal("unconfigured document channel", got)
	}
	if got := call("POST", "/v1/virtual-payments/launch", credentials.APIKey, "", "{}").Code; got != 400 {
		t.Fatal("virtual payment did not require an environment", got)
	}
	if got := call("POST", "/admin/applications", admin, "", `{"name":"unauthorized"}`).Code; got != 403 {
		t.Fatal("missing confirmation accepted", got)
	}
	body := `{"merchant_id":"` + m.ID + `","business_order_no":"HTTP-001","amount":10000,"currency":"CNY","description":"test"}`
	if got := call("POST", "/v1/payment-intents", credentials.APIKey, "", strings.TrimSuffix(body, "}")+`,"rate_bp":0}`).Code; got != 400 {
		t.Fatal("caller changed fee rules", got)
	}
	if got := call("POST", "/v1/payment-intents", credentials.APIKey, "", strings.Replace(body, "10000", "1.5", 1)).Code; got != 400 {
		t.Fatal("fractional cents accepted", got)
	}
	w := call("POST", "/v1/payment-intents", credentials.APIKey, "", body)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var p domain.Payment
	if err = json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	w = call("GET", "/v1/payment-intents/"+p.ID, other.APIKey, "", "")
	if w.Code != 403 {
		t.Fatal("cross-application access", w.Code, w.Body.String())
	}
	w = call("POST", "/v1/refunds", credentials.APIKey, "", `{"payment_intent_id":"`+p.ID+`","business_refund_no":"r1","amount":1}`)
	if w.Code != 403 {
		t.Fatal("refund privilege not enforced", w.Code, w.Body.String())
	}
	w = call("POST", "/v1/payment-intents/"+p.ID+"/attempts", credentials.APIKey, "", `{"scene":"JSAPI","openid":"test_openid"}`)
	if w.Code != http.StatusAccepted {
		t.Fatal(w.Code, w.Body.String())
	}
	if err = json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Find(domain.Pay) == nil || len(p.Find(domain.Pay).Launch) == 0 {
		t.Fatal("durable launch missing")
	}
}
