package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/audit"
	"server/internal/auth"
	"server/internal/httpx"
)

// Principal is the authenticated caller, derived only from the session token.
type Principal struct {
	UserID             uuid.UUID
	Role               string
	SessionID          uuid.UUID
	Client             string
	Email              string
	MustChangePassword bool
	TOTPEnabled        bool
	FromCookie         bool
	Token              string
	// Bot is set for a bot API token: Scopes says which routes it may call.
	Bot        bool
	Scopes     map[string]bool
	BotTokenID uuid.UUID
	// Via is set when an AI app calls through /mcp: its name, recorded on the
	// messages it sends.
	Via string
}

// IsAdmin reports admin or owner.
func (p *Principal) IsAdmin() bool { return p.Role == "admin" || p.Role == "owner" }

// IsGuest reports a guest account: it reads and posts only in the
// conversations it is a member of, and never manages anything (guests.go).
func (p *Principal) IsGuest() bool { return p.Role == "guest" }

type handlerFunc func(w http.ResponseWriter, r *http.Request) error
type authedFunc func(w http.ResponseWriter, r *http.Request, p *Principal) error

func (s *Server) sessionCookieName() string {
	if s.cfg.CookieSecure {
		return "__Host-session"
	}
	return "session"
}

// csrfFor derives the CSRF token for a session token (double-submit, HMAC bound to the session).
func (s *Server) csrfFor(sessionToken string) string {
	return base64.RawURLEncoding.EncodeToString(auth.Sign(s.csrfKey, sessionToken))
}

func (s *Server) setSessionCookies(w http.ResponseWriter, token string, ttl time.Duration) {
	max := int(ttl.Seconds())
	http.SetCookie(w, &http.Cookie{Name: s.sessionCookieName(), Value: token, Path: "/", HttpOnly: true,
		Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: max})
	http.SetCookie(w, &http.Cookie{Name: "csrf_token", Value: s.csrfFor(token), Path: "/", HttpOnly: false,
		Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: max})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter) {
	for _, n := range []string{s.sessionCookieName(), "csrf_token"} {
		http.SetCookie(w, &http.Cookie{Name: n, Value: "", Path: "/", MaxAge: -1, HttpOnly: n != "csrf_token", Secure: s.cfg.CookieSecure})
	}
}

func (s *Server) originAllowed(origin string) bool {
	for _, o := range s.cfg.AllowedOrigins() {
		if strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}

// withBase adds request id, panic recovery, request logging and the Origin check.
func (s *Server) withBase(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := uuid.Must(uuid.NewV7()).String()
		w.Header().Set("X-Request-Id", rid)
		setSecurityHeaders(w.Header(), *s.csp.Load(), strings.HasPrefix(s.cfg.PublicURL, "https://"))
		r = r.WithContext(context.WithValue(r.Context(), keyRequestID, rid))
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic", "request_id", rid, "panic", rec)
				if !sw.wrote {
					httpx.WriteError(sw, httpx.ErrInternal, rid)
				}
			}
			route := ""
			if rc := chi.RouteContext(r.Context()); rc != nil {
				route = rc.RoutePattern()
			}
			if route != "/healthz" && route != "/readyz" {
				// Only the route pattern is logged: paths can carry tokens, bodies are never logged.
				slog.Info("request", "request_id", rid, "method", r.Method, "route", route, "status", sw.status,
					"duration_ms", time.Since(start).Milliseconds())
			}
		}()
		if isUnsafe(r.Method) && strings.HasPrefix(r.URL.Path, "/api/v1/") {
			if o := r.Header.Get("Origin"); o != "" && !s.originAllowed(o) {
				httpx.WriteError(sw, httpx.E(403, "CSRF_INVALID", "origin not allowed"), rid)
				return
			}
		}
		next.ServeHTTP(sw, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(c int) {
	w.status, w.wrote = c, true
	w.ResponseWriter.WriteHeader(c)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// Flush and Hijack pass through for streaming and WebSocket upgrades.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func isUnsafe(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
}

// public wraps a handler that needs no login.
func (s *Server) public(fn handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			s.writeErr(w, r, err)
		}
	}
}

func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var he *httpx.Error
	if !errors.As(err, &he) {
		he = internalErr(r, err)
	}
	httpx.WriteError(w, he, requestID(r))
}

// authenticate resolves the session from cookie or bearer token.
func (s *Server) authenticate(r *http.Request) (*Principal, error) {
	token, fromCookie := "", false
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		token = strings.TrimSpace(h[7:])
	} else if c, err := r.Cookie(s.sessionCookieName()); err == nil {
		token, fromCookie = c.Value, true
	}
	if token == "" {
		return nil, httpx.ErrUnauthenticated
	}
	if strings.HasPrefix(token, botTokenPrefix) {
		if fromCookie {
			return nil, httpx.ErrUnauthenticated
		}
		return s.authenticateBot(r.Context(), token)
	}
	p := &Principal{Token: token, FromCookie: fromCookie}
	var expires time.Time
	var revoked *time.Time
	var last time.Time
	var status string
	err := s.pool.QueryRow(r.Context(), `
		SELECT s.id, s.user_id, s.client, s.expires_at, s.revoked_at, s.last_seen_at,
		       u.role, u.status, u.must_change_password, u.email, (t.enabled_at IS NOT NULL)
		  FROM sessions s JOIN users u ON u.id = s.user_id
		  LEFT JOIN user_totp t ON t.user_id = u.id
		 WHERE s.token_hash = $1`, auth.HashToken(token)).
		Scan(&p.SessionID, &p.UserID, &p.Client, &expires, &revoked, &last, &p.Role, &status, &p.MustChangePassword, &p.Email, &p.TOTPEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	if revoked != nil || time.Now().After(expires) {
		return nil, httpx.E(401, "SESSION_EXPIRED", "session expired")
	}
	if status != "active" {
		return nil, httpx.E(403, "ACCOUNT_DEACTIVATED", "account deactivated")
	}
	if p.Role == "guest" && !s.Settings(r.Context()).GuestAccounts {
		return nil, errGuestsDisabled // turning guest accounts off locks every guest out at once
	}
	if time.Since(last) > time.Minute {
		_, _ = s.pool.Exec(r.Context(), `UPDATE sessions SET last_seen_at = now() WHERE id=$1`, p.SessionID)
	}
	return p, nil
}

func (s *Server) checkCSRF(r *http.Request, p *Principal) error {
	if !p.FromCookie || !isUnsafe(r.Method) {
		return nil
	}
	hdr := r.Header.Get("X-CSRF-Token")
	c, err := r.Cookie("csrf_token")
	if hdr == "" || err != nil || subtle.ConstantTimeCompare([]byte(hdr), []byte(c.Value)) != 1 ||
		subtle.ConstantTimeCompare([]byte(hdr), []byte(s.csrfFor(p.Token))) != 1 {
		return httpx.E(403, "CSRF_INVALID", "missing or invalid CSRF token")
	}
	return nil
}

var pwExempt = map[string]bool{"/api/v1/auth/password/change": true, "/api/v1/auth/logout": true, "/api/v1/me": true}

// gate enforces password-change and 2FA-enrolment requirements; a bot
// has neither and may only call the routes its token's scopes allow.
func (s *Server) gate(r *http.Request, p *Principal) error {
	if p.Bot {
		return checkBotRoute(r, p)
	}
	path := r.URL.Path
	if p.MustChangePassword && (!pwExempt[path] || (path == "/api/v1/me" && r.Method != http.MethodGet)) {
		return httpx.E(403, "PASSWORD_CHANGE_REQUIRED", "password change required")
	}
	if !p.TOTPEnabled && !pwExempt[path] && !strings.HasPrefix(path, "/api/v1/auth/2fa") {
		req := s.Settings(r.Context()).Require2FA
		if req == "all" || (req == "admins" && p.IsAdmin()) {
			return httpx.E(403, "TWO_FACTOR_ENROLL_REQUIRED", "two-factor authentication must be enabled")
		}
	}
	return nil
}

// authed wraps a handler that needs a valid session.
func (s *Server) authed(fn authedFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := s.authenticate(r)
		if err == nil {
			err = s.checkCSRF(r, p)
		}
		if err == nil {
			err = s.gate(r, p)
		}
		if err == nil {
			err = s.limitHit(w, "u:"+p.UserID.String(), 1200, time.Minute)
		}
		if err == nil {
			err = fn(w, r, p)
		}
		if err != nil {
			s.writeErr(w, r, err)
		}
	}
}

// admin wraps a handler that needs admin or owner.
func (s *Server) admin(fn authedFunc) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request, p *Principal) error {
		if !p.IsAdmin() {
			return httpx.ErrForbidden
		}
		return fn(w, r, p)
	})
}

// owner wraps a handler that needs owner.
func (s *Server) owner(fn authedFunc) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request, p *Principal) error {
		if p.Role != "owner" {
			if p.IsAdmin() {
				return httpx.E(403, "OWNER_REQUIRED", "only an owner can do this")
			}
			return httpx.ErrForbidden
		}
		return fn(w, r, p)
	})
}

func (s *Server) auditReq(r *http.Request, p *Principal, action, targetType, targetID, result string, details map[string]any) {
	e := audit.Entry{Action: action, TargetType: targetType, TargetID: targetID, Result: result, IP: audit.ClientIP(r), Details: details}
	if p != nil {
		e.ActorID = p.UserID.String()
	}
	s.audit.Log(context.WithoutCancel(r.Context()), e)
}

// appCSP allows only same-origin code. Inline styles stay allowed because
// components set style attributes; message HTML is sanitized before render.
const appCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src 'self' blob:; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// setSecurityHeaders sets defaults on every response; handlers may override
// them (file downloads use a stricter sandbox CSP).
// buildCSP adds the origins of redirect-mode buckets to img-src and media-src, because
// browsers check the final URL of a redirected image or video against the policy.
func buildCSP(origins []string) string {
	if len(origins) == 0 {
		return appCSP
	}
	extra := " " + strings.Join(origins, " ")
	c := strings.Replace(appCSP, "img-src 'self' data: blob:", "img-src 'self' data: blob:"+extra, 1)
	return strings.Replace(c, "media-src 'self' blob:", "media-src 'self' blob:"+extra, 1)
}

func setSecurityHeaders(h http.Header, csp string, https bool) {
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if https {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}
