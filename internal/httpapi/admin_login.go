package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"payment-hub/internal/hub"
)

type adminSession struct {
	Subject, Role, Grant string
	Expires, Idle        time.Time
}

type adminLogins struct {
	mu       sync.Mutex
	sessions map[string]adminSession
}

const flowCookie = "hub-flow"
const loginCookie = "hub-session"
const idleLimit = 30 * time.Minute

func newSecret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (s *Server) authRoutes(mux *http.ServeMux) {
	s.logins = &adminLogins{sessions: make(map[string]adminSession)}
	mux.HandleFunc("GET /auth/options", s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		return jsonResponse(w, 200, map[string]bool{"session": s.cookieValue(r, loginCookie) != "", "sso": s.Config.SSO.Issuer != "", "development": s.Config.Environment == "development" && s.Config.SSO.Issuer == ""})
	}))
	if s.Config.SSO.Issuer == "" {
		return
	}
	mux.HandleFunc("GET /auth/start", s.startLogin)
	mux.HandleFunc("POST /auth/callback", s.finishLogin)
	mux.HandleFunc("POST /auth/logout", s.wrap(s.logout))
}

func (s *Server) cookie(name, value string, ttl int) *http.Cookie {
	secure := strings.HasPrefix(s.Config.NotifyBaseURL, "https://")
	if secure {
		name = "__Host-" + name
	}
	return &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: ttl}
}
func (s *Server) cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(s.cookie(name, "", 0).Name)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) startLogin(w http.ResponseWriter, r *http.Request) {
	verifier := newSecret()
	challenge := sha256.Sum256([]byte(verifier))
	http.SetCookie(w, s.cookie(flowCookie, verifier, 300))
	mode := r.URL.Query().Get("mode")
	if mode != "password" && mode != "sms" {
		mode = "sso"
	}
	target := s.Config.SSO.Issuer + "/portal?entry=headquarters&payment=" + mode + "#payment=" + base64.RawURLEncoding.EncodeToString(challenge[:])
	http.Redirect(w, r, target, http.StatusSeeOther)
}

type portalReply struct {
	Subject string `json:"subject"`
	Grant   string `json:"grant"`
}

func (s *Server) portal(ctx context.Context, path string, input any) (portalReply, error) {
	var reply portalReply
	unavailable := &hub.Error{Status: 503, Message: "暂时无法连接总部验证服务，请稍后重试"}
	body, err := json.Marshal(input)
	if err != nil {
		return reply, unavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Config.SSO.Issuer+"/api/v1/payment-hub/sso/"+path, bytes.NewReader(body))
	if err != nil {
		return reply, unavailable
	}
	req.Header.Set("Authorization", "Bearer "+s.Config.SSO.Secret)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return reply, unavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
		if json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&reply) != nil || reply.Subject == "" {
			return reply, unavailable
		}
		return reply, nil
	case 400, 422:
		return reply, &hub.Error{Status: 400, Message: "验证码无效、已使用或已过期"}
	case 401, 403:
		return reply, loginRequired()
	case 429:
		return reply, &hub.Error{Status: 429, Message: "验证请求过于频繁，请稍后重试"}
	default:
		return reply, unavailable
	}
}

func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request) {
	fail := func(reason string) { http.Redirect(w, r, "/?login="+reason, http.StatusSeeOther) }
	if r.Header.Get("Origin") != s.Config.SSO.Issuer {
		fail("invalid")
		return
	}
	verifier := s.cookieValue(r, flowCookie)
	http.SetCookie(w, s.cookie(flowCookie, "", -1))
	if len(verifier) != 43 || r.ParseForm() != nil || len(r.PostForm.Get("code")) != 43 {
		fail("invalid")
		return
	}
	reply, err := s.portal(r.Context(), "exchange", map[string]string{"code": r.PostForm.Get("code"), "verifier": verifier})
	if err != nil || len(reply.Grant) != 43 {
		fail("invalid")
		return
	}
	s.dropSession(s.cookieValue(r, loginCookie))
	role := s.Config.SSO.Grants[reply.Subject]
	if role == "" {
		http.SetCookie(w, s.cookie(loginCookie, "", -1))
		slog.Warn("payment login denied", "subject", reply.Subject)
		fail("denied")
		return
	}
	now := time.Now()
	key := newSecret()
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()

	for id, entry := range s.logins.sessions {
		if !now.Before(entry.Idle) || !now.Before(entry.Expires) {
			delete(s.logins.sessions, id)
		}
	}
	if len(s.logins.sessions) >= 4096 {
		fail("busy")
		return
	}
	s.logins.sessions[key] = adminSession{Subject: reply.Subject, Grant: reply.Grant, Role: role, Expires: now.Add(8 * time.Hour), Idle: now.Add(idleLimit)}
	http.SetCookie(w, s.cookie(loginCookie, key, 8*3600))
	slog.Info("payment login", "subject", reply.Subject, "role", role)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if !s.sameOrigin(r) {
		return denied()
	}
	s.dropSession(s.cookieValue(r, loginCookie))
	http.SetCookie(w, s.cookie(loginCookie, "", -1))
	http.SetCookie(w, s.cookie(flowCookie, "", -1))
	return jsonResponse(w, http.StatusOK, map[string]bool{"signed_out": true})
}

func (s *Server) dropSession(key string) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	if entry, ok := s.logins.sessions[key]; ok {
		delete(s.logins.sessions, key)
		slog.Info("payment session closed", "subject", entry.Subject)
	}
}

func (s *Server) session(key string) (adminSession, bool) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	entry, ok := s.logins.sessions[key]
	now := time.Now()
	if !ok || !now.Before(entry.Idle) || !now.Before(entry.Expires) || s.Config.SSO.Grants[entry.Subject] != entry.Role {
		delete(s.logins.sessions, key)
		return adminSession{}, false
	}
	entry.Idle = now.Add(idleLimit)
	s.logins.sessions[key] = entry
	return entry, true
}
