package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"payment-hub/internal/hub"
	"payment-hub/internal/security"
)

const adminKey contextKey = 2

func principal(r *http.Request) adminSession { return r.Context().Value(adminKey).(adminSession) }
func adminActor(r *http.Request) string      { return principal(r).Subject }
func loginRequired() *hub.Error {
	return &hub.Error{Status: 401, Message: "请重新登录支付中心"}
}
func denied() *hub.Error {
	return &hub.Error{Status: 403, Message: "当前账号没有该操作的支付权限"}
}

func allowed(role, pattern string) bool {
	switch role {
	case "super_admin":
		return true
	case "viewer":
		return strings.HasPrefix(pattern, "GET /admin/")
	case "operations":
		switch pattern {
		case "GET /admin/session", "GET /admin/connections", "GET /admin/onboardings", "GET /admin/application-merchants",
			"GET /admin/merchants", "GET /admin/merchants/{id}/readiness",
			"POST /admin/merchants/{id}/verify":
			return true
		}
	case "finance":
		switch pattern {
		case "GET /admin/session", "GET /admin/overview", "GET /admin/payments", "GET /admin/payments/{id}",
			"GET /admin/operations", "GET /admin/merchants", "GET /admin/fund-facts", "GET /admin/agreements",
			"GET /admin/reconciliation-runs", "GET /admin/reconciliation-runs/{id}/bills/{kind}", "GET /admin/differences",
			"POST /admin/payments/{id}/fulfillment", "POST /admin/operations/{id}/query", "POST /admin/operations/{id}/retry",
			"POST /admin/refunds", "POST /admin/reconciliation-runs", "POST /admin/reconciliation-runs/{id}/retry",
			"POST /admin/differences/{id}/resolve":
			return true
		}
	}
	return false
}

func (s *Server) sameOrigin(r *http.Request) bool {
	return r.Header.Get("Origin") == s.Config.NotifyBaseURL && r.Header.Get("X-Hub-Request") == "1"
}

func (s *Server) admin(fn handler) http.HandlerFunc {
	return s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		write := r.Method != "GET" && r.Method != "HEAD"
		var entry adminSession
		if s.Config.SSO.Issuer == "" {
			// Standalone automation and local development only. Never a fallback
			// when an issuer is configured, even if it cannot be contacted.
			key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || key == "" || !security.Equal(key, s.Config.AdminToken) ||
				(s.Config.Environment != "development" && (r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "")) {
				return loginRequired()
			}
			if write && (s.Config.ConfirmationToken == "" || !security.Equal(r.Header.Get("X-Admin-Confirmation"), s.Config.ConfirmationToken)) {
				return &hub.Error{Status: 403, Message: "敏感操作需要独立的确认令牌"}
			}
			entry = adminSession{Subject: "admin", Role: "super_admin"}
		} else {
			key := s.cookieValue(r, loginCookie)
			var ok bool
			entry, ok = s.session(key)
			if !ok {
				return loginRequired()
			}
			if !allowed(entry.Role, r.Pattern) || (write && !s.sameOrigin(r)) ||
				r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				slog.Warn("payment admin access denied", "subject", entry.Subject, "route", r.Pattern)
				return denied()
			}
			input := map[string]any{"grant": entry.Grant}
			send := r.Header.Get("X-Hub-Proof") == "send"
			if write {
				code := r.Header.Get("X-Admin-Confirmation")
				if send == (code != "") || len(code) > 12 {
					return &hub.Error{Status: 403, Message: "请先获取并输入本次操作的短信验证码"}
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return hub.Bad("操作内容过大或不完整")
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				input["action"] = security.Hash(strings.Join([]string{r.Method, r.URL.RequestURI(), r.Header.Get("Idempotency-Key"), string(body)}, "\n"))
				input["send"] = send
				input["code"] = code
			}
			reply, err := s.portal(r.Context(), "check", input)
			if err != nil {
				var api *hub.Error
				if errors.As(err, &api) && api.Status == 401 {
					s.dropSession(key)
				}
				return err
			}
			if reply.Subject != entry.Subject {
				s.dropSession(key)
				return loginRequired()
			}
			if _, ok = s.session(key); !ok {
				return loginRequired()
			}
			if write && send {
				return jsonResponse(w, http.StatusOK, map[string]bool{"sent": true})
			}
		}
		err := fn(w, r.WithContext(context.WithValue(r.Context(), adminKey, entry)))
		slog.Info("payment admin access", "subject", entry.Subject, "role", entry.Role, "route", r.Pattern, "request_id", w.Header().Get("X-Request-ID"), "success", err == nil)
		return err
	})
}
