package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"payment-hub/internal/config"
	"payment-hub/internal/hub"
)

func TestPaymentRoles(t *testing.T) {
	for _, tc := range []struct {
		role, route string
		ok          bool
	}{
		{"super_admin", "POST /admin/applications/{id}/rotate-key", true},
		{"finance", "POST /admin/refunds", true},
		{"finance", "POST /admin/agreements", false},
		{"super_admin", "POST /admin/fee-rules", true},
		{"finance", "POST /admin/fee-rules", false},
		{"operations", "POST /admin/fee-rules", false},
		{"viewer", "POST /admin/fee-rules", false},
		{"finance", "PUT /admin/applications/{id}/onboarding", false},
		{"finance", "GET /admin/audit", false},
		{"operations", "GET /admin/onboardings", true},
		{"operations", "GET /admin/merchants", true},
		{"operations", "POST /admin/refunds", false},
		{"operations", "GET /admin/payments", false},
		{"viewer", "GET /admin/overview", true},
		{"viewer", "POST /admin/merchants/{id}/verify", false},
		{"other", "GET /admin/session", false},
	} {
		if allowed(tc.role, tc.route) != tc.ok {
			t.Errorf("role %s route %s", tc.role, tc.route)
		}
	}
}

func TestSSOLoginAndRevocation(t *testing.T) {
	const origin = "https://pay.example.test"
	const subject = "12345678-abcd-1234-abcd-0123456789ab"
	secret, grant := newSecret(), newSecret()
	var mu sync.Mutex
	var challenge, code, action string
	revoked := false
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+secret || r.Method != "POST" || r.URL.RawQuery != "" {
			t.Error("bad server credential")
			w.WriteHeader(401)
			return
		}
		var input struct {
			Code, Verifier, Grant, Action string
			Send                          bool
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/api/v1/payment-hub/sso/exchange":
			hash := sha256.Sum256([]byte(input.Verifier))
			if input.Code != code || code == "" || base64.RawURLEncoding.EncodeToString(hash[:]) != challenge {
				w.WriteHeader(401)
				return
			}
			code = ""
			_ = json.NewEncoder(w).Encode(portalReply{Subject: subject, Grant: grant})
		case "/api/v1/payment-hub/sso/check":
			if input.Grant != grant || revoked {
				w.WriteHeader(401)
				return
			}
			if input.Send {
				action = input.Action
			}
			if input.Action != "" && !input.Send {
				if input.Action != action || input.Code != "123456" {
					w.WriteHeader(400)
					return
				}
				action = ""
			}
			_ = json.NewEncoder(w).Encode(portalReply{Subject: subject})
		default:
			t.Error("unexpected path")
		}
	}))
	defer issuer.Close()
	cfg := config.Config{SSO: config.AdminSSO{Issuer: issuer.URL, Secret: secret, Grants: map[string]string{}}, Provider: "disabled", NotifyBaseURL: origin, AdminToken: newSecret()}
	s := &Server{Hub: &hub.Service{}, Config: cfg}
	handler := s.Handler()
	original := handler
	request := func(method, path, source, body string, cookie *http.Cookie, proof string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if source != "" {
			req.Header.Set("Origin", source)
		}
		if path == "/auth/callback" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req.Header.Set("Authorization", "Bearer "+cfg.AdminToken)
		req.Header.Set("X-Hub-Request", "1")
		if proof == "send" {
			req.Header.Set("X-Hub-Proof", "send")
		} else if proof != "" {
			req.Header.Set("X-Admin-Confirmation", proof)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
		}
		if strings.Contains(w.Body.String(), grant) || strings.Contains(w.Body.String(), secret) {
			t.Fatal("server credentials disclosed")
		}
		return w
	}
	var session *http.Cookie
	login := func(authorized bool) {
		t.Helper()
		start := request("GET", "/auth/start?mode=sms&return=https://other.example/", "", "", nil, "", 303)
		u, err := url.Parse(start.Header().Get("Location"))
		if err != nil || u.Scheme+"://"+u.Host != issuer.URL || u.Query().Get("payment") != "sms" || u.Query().Get("return") != "" {
			t.Fatal("untrusted redirect or invalid mode")
		}
		mu.Lock()
		challenge = strings.TrimPrefix(u.Fragment, "payment=")
		flow := start.Result().Cookies()[0]
		if !flow.Secure || !flow.HttpOnly || !strings.HasPrefix(flow.Name, "__Host-") || flow.Domain != "" {
			t.Fatal("unsafe flow cookie")
		}
		code = newSecret()
		form := "code=" + code
		mu.Unlock()
		for _, source := range []string{"https://untrusted.example", issuer.URL} {
			var cookie *http.Cookie
			if source != issuer.URL {
				cookie = flow
			}
			if request("POST", "/auth/callback", source, form, cookie, "", 303).Header().Get("Location") != "/?login=invalid" {
				t.Fatal("missing browser proof or wrong origin accepted")
			}
		}
		callback := request("POST", "/auth/callback", issuer.URL, form, flow, "", 303)
		if !authorized {
			if callback.Header().Get("Location") != "/?login=denied" {
				t.Fatal("unassigned administrator admitted")
			}
			return
		}
		session = nil
		if callback.Header().Get("Location") != "/" {
			t.Fatal("login failed")
		}
		for _, cookie := range callback.Result().Cookies() {
			if cookie.Name == "__Host-hub-session" && cookie.MaxAge > 0 {
				session = cookie
			}
		}
		if session == nil || !session.Secure || !session.HttpOnly || session.Domain != "" || session.Value == grant || session.SameSite != http.SameSiteLaxMode {
			t.Fatal("unsafe login cookie")
		}
		if request("POST", "/auth/callback", issuer.URL, form, flow, "", 303).Header().Get("Location") != "/?login=invalid" {
			t.Fatal("code replayed")
		}
	}
	request("GET", "/admin/session", "", "", nil, "", 401)
	login(false)
	cfg.SSO.Grants[subject] = "finance"
	login(true)
	for range 2 {
		w := request("GET", "/admin/session", "", "", session, "", 200)
		if !strings.Contains(w.Body.String(), subject) || !strings.Contains(w.Body.String(), "finance") {
			t.Fatal("wrong actor")
		}
	}
	request("GET", "/admin/audit", "", "", session, "", 403)
	request("POST", "/admin/refunds", origin, "{}", session, "send", 503)
	request("POST", "/auth/logout", "https://other.example", "", session, "", 403)
	request("POST", "/auth/logout", origin, "", session, "", 200)
	request("GET", "/admin/session", "", "", session, "", 401)
	login(true)
	s.Config.Provider = "mock"
	request("POST", "/admin/refunds", origin, "{}", session, "", 403)
	request("POST", "/admin/refunds", "https://other.example", "{}", session, "send", 403)
	request("POST", "/admin/agreements", origin, "{}", session, "send", 403)
	request("POST", "/admin/refunds", origin, "{}", session, "send", 200)
	mu.Lock()
	size := len(action)
	mu.Unlock()
	if size != 64 {
		t.Fatal("missing action binding")
	}
	request("POST", "/admin/refunds", origin, "{\"amount\":1}", session, "123456", 400)
	executed := 0
	probe := http.NewServeMux()
	probe.HandleFunc("POST /admin/refunds", s.admin(func(w http.ResponseWriter, r *http.Request) error {
		if adminActor(r) != subject {
			t.Error("wrong operator")
		}
		executed++
		w.WriteHeader(204)
		return nil
	}))
	handler = probe
	request("POST", "/admin/refunds", origin, "{}", session, "123456", 204)
	request("POST", "/admin/refunds", origin, "{}", session, "123456", 400)
	if executed != 1 {
		t.Fatal("proof reused")
	}
	handler = original
	mu.Lock()
	revoked = true
	mu.Unlock()
	request("GET", "/admin/session", "", "", session, "", 401)
	mu.Lock()
	revoked = false
	mu.Unlock()
	request("GET", "/admin/session", "", "", session, "", 401)
	login(true)
	item := s.logins.sessions[session.Value]
	item.Idle = time.Now().Add(-time.Minute)
	s.logins.sessions[session.Value] = item
	request("GET", "/admin/session", "", "", session, "", 401)
	login(true)
	delete(cfg.SSO.Grants, subject)
	request("GET", "/admin/session", "", "", session, "", 401)
}
