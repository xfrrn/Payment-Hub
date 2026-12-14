package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"payment-hub/internal/config"
	"payment-hub/internal/hub"
)

func TestDisabledProductionIsReadOnly(t *testing.T) {
	c := config.Config{Environment: "production", Provider: config.ProviderDisabled,
		AdminToken: strings.Repeat("a", 40), ConfirmationToken: strings.Repeat("b", 40)}
	handler := (&Server{Hub: &hub.Service{}, Config: c}).Handler()
	request := func(method, path string, admin bool, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if admin {
			req.Header.Set("Authorization", "Bearer "+c.AdminToken)
			req.Header.Set("X-Admin-Confirmation", c.ConfirmationToken)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
		}
		return w.Body.String()
	}
	request("GET", "/healthz", false, http.StatusOK)
	request("GET", "/admin/session", false, http.StatusUnauthorized)
	if !strings.Contains(request("GET", "/admin/session", true, 200), `"provider":"disabled"`) {
		t.Fatal("wrong provider label")
	}
	if !strings.Contains(request("GET", "/admin/connections", true, 200), `"items":[]`) {
		t.Fatal("disabled mode has a channel")
	}
	for _, path := range []string{"/admin/applications", "/admin/merchants", "/v1/payment-intents",
		"/v1/refunds", "/v1/virtual-payments/launch", "/v1/merchant-onboarding/test",
		"/v1/merchant-onboarding/test/documents", "/v1/merchant-onboarding/test/accept-fees", "/admin/fee-rules", "/callbacks/test"} {
		request("POST", path, true, http.StatusServiceUnavailable)
	}
	request("GET", "/v1/merchant-onboarding/test", true, http.StatusServiceUnavailable)
	request("HEAD", "/v1/payment-intents/unknown", true, http.StatusServiceUnavailable)
	request("PUT", "/admin/applications/test/onboarding", true, http.StatusServiceUnavailable)
}
