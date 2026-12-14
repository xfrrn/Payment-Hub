package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"payment-hub/internal/config"
	"payment-hub/internal/domain"
	"payment-hub/internal/hub"
	"payment-hub/internal/security"
	"payment-hub/internal/store"
)

type Server struct {
	Hub    *hub.Service
	Config config.Config
}
type handler func(http.ResponseWriter, *http.Request) error
type contextKey int

const appKey contextKey = 1

func application(r *http.Request) string { return r.Context().Value(appKey).(string) }
func jsonResponse(w http.ResponseWriter, status int, value any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(value)
}
func decode(r *http.Request, value any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return hub.Bad("请求 JSON 格式或字段不合法")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return hub.Bad("只能发送一个 JSON 对象")
	}
	return nil
}

func (s *Server) wrap(fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			status, message := 500, "服务暂时不可用，请使用原请求幂等键重试或查询原单"
			var api *hub.Error
			var pg *pgconn.PgError
			if errors.As(err, &api) {
				status = api.Status
				message = api.Message
			} else if errors.Is(err, pgx.ErrNoRows) {
				status = 404
				message = "记录不存在"
			} else if errors.As(err, &pg) && pg.Code == "23505" {
				status = 409
				message = "记录已存在或资金操作发生并发冲突，请刷新后重试"
			} else {
				slog.Error("request failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
			}
			jsonResponse(w, status, map[string]any{"error": map[string]string{"message": message, "request_id": w.Header().Get("X-Request-ID")}})
		}
	}
}

func (s *Server) app(fn handler) http.HandlerFunc {
	return s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return &hub.Error{Status: 401, Message: "缺少服务端应用凭证"}
		}
		id, err := security.ParseKey(key)
		if err != nil {
			return &hub.Error{Status: 401, Message: "应用凭证无效"}
		}
		a, err := store.App(r.Context(), s.Hub.Store.Pool, id)
		if err != nil || !security.Equal(security.Hash(key), a.KeyHash) || !a.Active || a.Environment != s.Hub.Environment {
			return &hub.Error{Status: 401, Message: "应用凭证无效、停用或环境不匹配"}
		}
		return fn(w, r.WithContext(context.WithValue(r.Context(), appKey, id)))
	})
}

func (s *Server) admin(fn handler) http.HandlerFunc {
	return s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !security.Equal(key, s.Config.AdminToken) {
			return &hub.Error{Status: 401, Message: "管理员凭证无效"}
		}
		if r.Method != "GET" && !security.Equal(r.Header.Get("X-Admin-Confirmation"), s.Config.ConfirmationToken) {
			return &hub.Error{Status: 403, Message: "敏感操作需要独立的确认令牌"}
		}
		return fn(w, r)
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		return jsonResponse(w, 200, map[string]string{"status": "ok"})
	}))
	mux.HandleFunc("GET /readyz", s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.Hub.Store.Pool.Ping(ctx); err != nil {
			return &hub.Error{Status: 503, Message: "database unavailable"}
		}
		return jsonResponse(w, 200, map[string]string{"status": "ready"})
	}))
	mux.HandleFunc("GET /v1/payment-intents/{id}", s.app(func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.Hub.Payment(r.Context(), application(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, p)
	}))
	mux.HandleFunc("POST /v1/payment-intents", s.app(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.CreateIntent
		if err := decode(r, &in); err != nil {
			return err
		}
		p, err := s.Hub.CreateIntent(r.Context(), application(r), r.Header.Get("Idempotency-Key"), in)
		if err != nil {
			return err
		}
		return jsonResponse(w, 201, p)
	}))
	mux.HandleFunc("POST /v1/payment-intents/{id}/attempts", s.app(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.AttemptInput
		if err := decode(r, &in); err != nil {
			return err
		}
		id := r.PathValue("id")
		if _, err := s.Hub.CreateAttempt(r.Context(), application(r), id, in); err != nil {
			return err
		}
		if _, err := s.Hub.ProcessOne(r.Context(), id); err != nil {
			slog.Warn("launch deferred to worker", "payment_id", id)
		}
		p, err := s.Hub.Payment(r.Context(), application(r), id)
		if err != nil {
			return err
		}
		return jsonResponse(w, 202, p)
	}))
	mux.HandleFunc("POST /v1/payment-intents/{id}/cancel", s.app(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Hub.Cancel(r.Context(), application(r), r.PathValue("id")); err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]string{"status": "accepted"})
	}))
	mux.HandleFunc("POST /v1/payment-intents/{id}/fulfillment-confirmations", s.app(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Hub.ConfirmFulfillment(r.Context(), application(r), r.PathValue("id")); err != nil {
			return err
		}
		return jsonResponse(w, 202, map[string]string{"status": "accepted"})
	}))
	mux.HandleFunc("POST /v1/refunds", s.app(func(w http.ResponseWriter, r *http.Request) error {
		var in hub.RefundInput
		if err := decode(r, &in); err != nil {
			return err
		}
		o, err := s.Hub.CreateRefund(r.Context(), application(r), r.Header.Get("Idempotency-Key"), in)
		if err != nil {
			return err
		}
		return jsonResponse(w, 202, o)
	}))
	mux.HandleFunc("GET /v1/refunds/{id}", s.app(func(w http.ResponseWriter, r *http.Request) error {
		o, p, err := s.Hub.Refund(r.Context(), application(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, map[string]any{"refund": o, "commission": p.Commission, "operations": p.Operations})
	}))
	mux.HandleFunc("GET /v1/merchants/{id}/readiness", s.app(func(w http.ResponseWriter, r *http.Request) error {
		readiness, err := s.Hub.Readiness(r.Context(), application(r), r.PathValue("id"))
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, readiness)
	}))
	mux.HandleFunc("GET /v1/payment-methods", s.app(s.methods))
	mux.HandleFunc("POST /v1/virtual-payments/{operation}", s.app(func(w http.ResponseWriter, r *http.Request) error {
		// Never default a missing environment to production (0).
		in := hub.VirtualRequest{Environment: -1}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.Environment != 0 && in.Environment != 1 {
			return hub.Bad("必须明确指定虚拟支付环境")
		}
		out, err := s.Hub.VirtualPayment(r.Context(), application(r), r.PathValue("operation"), in)
		if err != nil {
			return err
		}
		return jsonResponse(w, 200, out)
	}))
	mux.HandleFunc("POST /callbacks/{connection}", s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		p, ok := s.Hub.Providers[r.PathValue("connection")]
		if !ok {
			return &hub.Error{Status: 404, Message: "渠道身份不存在"}
		}
		n, err := p.VerifyNotification(r.Context(), r)
		if err != nil {
			return hub.Bad(err.Error())
		}
		if err = s.Hub.Receive(r.Context(), r.PathValue("connection"), n); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}))
	s.adminRoutes(mux)
	s.onboardingRoutes(mux)
	mux.HandleFunc("GET /api/openapi.yaml", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "api/openapi.yaml") })
	mux.HandleFunc("GET /", s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", domain.NewID("req"))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if s.Config.Provider == config.ProviderDisabled &&
			((r.Method != http.MethodGet && r.Method != http.MethodHead) ||
				strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/callbacks/")) {
			_ = jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]string{
				"message": "支付渠道尚未启用，进件和交易已关闭", "request_id": w.Header().Get("X-Request-ID"),
			}})
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		limit := int64(1 << 20)
		if _, pattern := mux.Handler(r); pattern == "POST "+documentPath {
			limit = 3 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		defer func() {
			if recover() != nil {
				slog.Error("HTTP handler panic", "request_id", w.Header().Get("X-Request-ID"))
				http.Error(w, "internal server error", 500)
			}
		}()
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/admin/") || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/callbacks/") {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(s.Config.WebDir)
	if err != nil {
		http.Error(w, "管理台尚未构建。请先执行 npm --prefix web/admin ci 和 npm --prefix web/admin run build。", 503)
		return
	}
	defer root.Close()
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	file, err := root.Open(filepath.FromSlash(path))
	if err != nil {
		file, err = root.Open("index.html")
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func (s *Server) methods(w http.ResponseWriter, r *http.Request) error {
	id := r.URL.Query().Get("merchant_id")
	appID := application(r)
	ready, err := s.Hub.Readiness(r.Context(), appID, id)
	if err != nil {
		return err
	}
	m, err := store.Merchant(r.Context(), s.Hub.Store.Pool, id, false)
	if err != nil {
		return err
	}
	a, err := store.Agreement(r.Context(), s.Hub.Store.Pool, appID, id)
	if err != nil {
		return err
	}
	var methods []map[string]any
	for _, scene := range m.Binding.Scenes {
		methods = append(methods, map[string]any{"provider": m.Binding.Provider, "scene": scene, "available": a.ID != "" && ready.CanAcceptPayment && (a.Mode != "REQUIRED_SPLIT" || ready.CanCollectServiceFee), "supports_service_fee": ready.CanCollectServiceFee})
	}
	return jsonResponse(w, 200, map[string]any{"methods": methods, "readiness": ready})
}
