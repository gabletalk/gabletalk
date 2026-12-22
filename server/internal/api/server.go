// Package api implements the HTTP API, WebSocket gateway and the IM core.
//
// Design notes: the IM core follows these rules:
//   - per-stream monotonically increasing seq assigned under a row lock,
//   - client_msg_no idempotency scoped to the sender,
//   - edits/deletes/reactions only bump a per-stream event_version, never seq,
//     and are synced incrementally by version,
//   - history paging with limit+1 look-ahead and an explicit has_more/done flag
//     (an empty page never means "end"),
//   - read_seq is only a badge floor, not a read receipt,
//   - the conversation list is assembled from memberships and synced with a
//     global change_seq cursor, with tombstones for left conversations,
//   - the server validates seq ranges strictly (clients must clamp; negative
//     seq values caused real integration bugs in the past).
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"server/internal/audit"
	"server/internal/auth"
	"server/internal/config"
	"server/internal/httpx"
	"server/internal/jobs"
	"server/internal/mailer"
	"server/internal/ratelimit"
	"server/internal/realtime"
	"server/internal/storage"
)

// Server wires every dependency.
type Server struct {
	cfg   *config.Config
	pool  *pgxpool.Pool
	hub   *realtime.Hub
	audit *audit.Logger
	jobs  *jobs.Queue
	// stores holds every storage backend; files are read from the one in files.backend_id.
	stores *storage.Registry
	local  storage.ObjectStore
	// mail is swapped atomically when the owner saves SMTP settings.
	mail atomic.Pointer[mailer.Mailer]
	// mailSource is "env", "admin" or "none".
	mailSource atomic.Pointer[string]
	// modState holds each optional module's live state, keyed by module name (modules.go).
	modState sync.Map //nolint:unused // extension API: unused in a build without modules
	// csp is the app Content-Security-Policy; it lists the origins of redirect-mode buckets.
	csp atomic.Pointer[string]
	// eventSubs counts enabled event subscriptions; -1 = reload
	eventSubs atomic.Int64
	// svcMu serialises changes to service configuration.
	svcMu sync.Mutex
	rl    *ratelimit.Limiter
	// WebUI serves the embedded SPA; set by main.
	WebUI http.Handler

	csrfKey []byte
	fileKey []byte
	version string

	setMu    sync.Mutex
	setCache *wsCache

	// links fetches link previews in the background (linkpreviews.go).
	links *linkPreviews
}

// Options are the constructor inputs.
type Options struct {
	Config *config.Config
	Pool   *pgxpool.Pool
	// Store is the local-disk store (the builtin backend). Call LoadServices afterwards
	// to add the backends and SMTP settings stored in the database.
	Store   storage.ObjectStore
	Version string
	WebUI   http.Handler
}

// New builds a Server and registers job handlers and presence callbacks.
func New(o Options) *Server {
	s := &Server{cfg: o.Config, pool: o.Pool, local: o.Store, version: o.Version, WebUI: o.WebUI,
		hub: realtime.NewHub(), audit: audit.New(o.Pool), jobs: jobs.New(o.Pool), rl: ratelimit.New(), links: newLinkPreviews(),
		stores: storage.NewRegistry(storage.Backend{ID: storage.BuiltinLocalID, Store: o.Store})}
	s.setMailer(mailer.New(o.Config.SMTP), map[bool]string{true: "env", false: "none"}[o.Config.SMTP.Configured()])
	s.refreshCSP()
	s.eventSubs.Store(-1)
	s.csrfKey = auth.Derive(o.Config.SessionSecret, "csrf")
	s.fileKey = auth.Derive(o.Config.EncryptionKey, "file-url")
	s.hub.OnPresence = s.publishPresence
	s.registerJobs()
	return s
}

// Hub exposes the realtime hub (tests).
func (s *Server) Hub() *realtime.Hub { return s.hub }

// Run starts background workers until ctx is cancelled.
func (s *Server) Run(ctx context.Context) {
	go s.jobs.Run(ctx)
	go s.runRetention(ctx)
	s.runModules(ctx)
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		c := time.NewTicker(time.Hour)
		defer c.Stop()
		rm := time.NewTicker(reminderSweepEvery)
		defer rm.Stop()
		s.cleanup(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-rm.C:
				s.fireReminders(ctx)
			case <-t.C:
				s.hub.Sweep()
			case <-c.C:
				s.cleanup(ctx)
			}
		}
	}()
}

// ---------------------------------------------------------------- settings

// Settings is the typed view of workspace.settings (GET/PATCH /admin/settings and /admin/security).
type Settings struct {
	AllowedEmailDomains     []string            `json:"allowed_email_domains"`
	JoinByDomain            bool                `json:"join_by_domain"`
	InvitePolicy            string              `json:"invite_policy"`
	ChannelInviteScope      string              `json:"channel_invite_scope"`
	CanCreateChannels       string              `json:"can_create_channels"`
	MentionAllScope         string              `json:"mention_all_scope"`
	MentionConfirmThreshold int                 `json:"mention_confirm_threshold"`
	EditWindowS             *int                `json:"edit_window_s"`
	DeleteWindowS           *int                `json:"delete_window_s"`
	MaxUploadBytes          int64               `json:"max_upload_bytes"`
	GroupDMMaxMembers       int                 `json:"group_dm_max_members"`
	DefaultTheme            *string             `json:"default_theme"`
	DefaultDensity          string              `json:"default_density"`
	WebhookCreators         string              `json:"webhook_creators"`
	NotificationPreview     string              `json:"notification_preview"`
	AllowForwarding         bool                `json:"allow_forwarding"`
	LinkPreviews            bool                `json:"link_previews"`
	GuestAccounts           bool                `json:"guest_accounts"`
	Require2FA              string              `json:"require_2fa"`
	SessionTTLS             int                 `json:"session_ttl_s"`
	PasswordPolicy          auth.PasswordPolicy `json:"password_policy"`
	PrivacyNoticeURL        *string             `json:"privacy_notice_url"`
	// MCP service, owner-only: who may connect AI apps, what they may read.
	MCPAccess             string  `json:"mcp_access"`              // off | read | read_write
	MCPConversationScope  string  `json:"mcp_conversation_scope"`  // all | public_only
	MCPClientRegistration string  `json:"mcp_client_registration"` // open | allowlist
	MCPPersonalTokens     bool    `json:"mcp_personal_tokens"`
	MCPEnabledAt          *string `json:"mcp_enabled_at"` // set by the server when access leaves "off": the one-time notice
}

func defaultSettings() Settings {
	return Settings{AllowedEmailDomains: []string{}, InvitePolicy: "admins", ChannelInviteScope: "members",
		CanCreateChannels: "everyone", MentionAllScope: "everyone", MentionConfirmThreshold: 50,
		MaxUploadBytes: 104857600, GroupDMMaxMembers: 8, DefaultDensity: "comfortable", WebhookCreators: "admins",
		NotificationPreview: "allow", AllowForwarding: true, LinkPreviews: true, Require2FA: "off", SessionTTLS: 30 * 24 * 3600,
		PasswordPolicy: auth.PasswordPolicy{MinLength: 10},
		MCPAccess:      "off", MCPConversationScope: "all", MCPClientRegistration: "open"}
}

type wsCache struct {
	name   string
	logo   *uuid.UUID
	set    Settings
	raw    map[string]json.RawMessage
	loaded time.Time
}

func (s *Server) loadWorkspace(ctx context.Context) (*wsCache, error) {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	if s.setCache != nil && time.Since(s.setCache.loaded) < 5*time.Second {
		return s.setCache, nil
	}
	var name string
	var logo *uuid.UUID
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT name, logo_file_id, settings FROM workspace`).Scan(&name, &logo, &raw); err != nil {
		return nil, err
	}
	st := defaultSettings()
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &m)
	s.setCache = &wsCache{name: name, logo: logo, set: st, raw: m, loaded: time.Now()}
	return s.setCache, nil
}

func (s *Server) invalidateWorkspace() {
	s.setMu.Lock()
	s.setCache = nil
	s.setMu.Unlock()
}

// Settings returns the current workspace settings.
func (s *Server) Settings(ctx context.Context) Settings {
	w, err := s.loadWorkspace(ctx)
	if err != nil {
		return defaultSettings()
	}
	return w.set
}

func (s *Server) maxUpload(st Settings) int64 {
	m := s.cfg.UploadMaxBytes
	if st.MaxUploadBytes > 0 && st.MaxUploadBytes < m {
		m = st.MaxUploadBytes
	}
	return m
}

// EnsureWorkspace creates the singleton workspace row on first start.
func EnsureWorkspace(ctx context.Context, p *pgxpool.Pool, name string) error {
	_, err := p.Exec(ctx, `INSERT INTO workspace (id, name) VALUES ($1,$2) ON CONFLICT (singleton) DO NOTHING`,
		uuid.Must(uuid.NewV7()), name)
	return err
}

// ---------------------------------------------------------------- helpers

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

// ts formats a timestamp as RFC 3339 UTC with milliseconds.
func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func tsp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

type ctxKey int

const (
	keyPrincipal ctxKey = iota
	keyRequestID
)

func requestID(r *http.Request) string {
	if v, ok := r.Context().Value(keyRequestID).(string); ok {
		return v
	}
	return ""
}

func (s *Server) tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, fn)
}

func isUnique(err error, constraintLike string) bool {
	var pe interface{ SQLState() string }
	if errors.As(err, &pe) && pe.SQLState() == "23505" {
		if constraintLike == "" {
			return true
		}
		var cn interface{ ConstraintName() string }
		_ = cn
		return strings.Contains(err.Error(), constraintLike)
	}
	return false
}

// cursor helpers: opaque base64url(JSON)
func encCursor(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decCursor(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, v) != nil {
		return httpx.E(400, "INVALID_CURSOR", "invalid cursor")
	}
	return nil
}

func queryLimit(r *http.Request, def, max int) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, httpx.Invalid("limit", "limit must be a positive integer")
	}
	if n > max {
		n = max
	}
	return n, nil
}

func pathUUID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return uuid.Nil, httpx.ErrNotFound
	}
	return id, nil
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) error {
	return httpx.Decode(w, r, v, 1<<20)
}

// page is the standard list response.
func page(items any, next *string, more bool) map[string]any {
	return map[string]any{"items": items, "next_cursor": next, "has_more": more}
}

// limitHit applies a rate limit and writes RateLimit-* headers.
func (s *Server) limitHit(w http.ResponseWriter, key string, limit int, window time.Duration) error {
	res := s.rl.Allow(key, limit, window)
	setRL(w, res)
	if !res.Allowed {
		secs := int(res.ResetIn.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		return httpx.E(429, "RATE_LIMITED", "too many requests").With("retry_after_s", secs)
	}
	return nil
}

func setRL(w http.ResponseWriter, res ratelimit.Result) {
	w.Header().Set("RateLimit-Limit", strconv.Itoa(res.Limit))
	w.Header().Set("RateLimit-Remaining", strconv.Itoa(res.Remaining))
	w.Header().Set("RateLimit-Reset", strconv.Itoa(int(res.ResetIn.Seconds())+1))
}

func internalErr(r *http.Request, err error) *httpx.Error {
	slog.Error("internal error", "request_id", requestID(r), "err", err.Error())
	return httpx.ErrInternal
}

// idempotent wraps creation handlers with Idempotency-Key semantics.
// The handler returns status+body; the first response is stored for 24 hours.
func (s *Server) idempotent(w http.ResponseWriter, r *http.Request, p *Principal, body any, fn func() (int, any, error)) error {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		st, resp, err := fn()
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, st, resp)
		return nil
	}
	if len(key) > 64 {
		return httpx.Invalid("Idempotency-Key", "Idempotency-Key is too long")
	}
	hb, _ := json.Marshal(body)
	hash := auth.HashToken(r.Method + r.URL.Path + string(hb))
	var (
		reqHash []byte
		status  int
		resp    []byte
	)
	err := s.pool.QueryRow(r.Context(), `SELECT request_hash, status_code, response FROM idempotency_keys
		WHERE user_id=$1 AND key=$2 AND created_at > now() - interval '24 hours'`, p.UserID, key).Scan(&reqHash, &status, &resp)
	if err == nil {
		if !auth.SafeEqual(reqHash, hash) {
			return httpx.E(409, "IDEMPOTENCY_CONFLICT", "Idempotency-Key was used with a different request")
		}
		w.Header().Set("Idempotent-Replay", "true")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(resp)
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return internalErr(r, err)
	}
	st, out, ferr := fn()
	if ferr != nil {
		return ferr
	}
	b, _ := json.Marshal(out)
	_, _ = s.pool.Exec(r.Context(), `INSERT INTO idempotency_keys (key,user_id,method,path,request_hash,status_code,response)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (user_id,key) DO UPDATE SET created_at=now(),request_hash=$5,status_code=$6,response=$7`,
		key, p.UserID, r.Method, r.URL.Path, hash, st, b)
	httpx.WriteJSON(w, st, out)
	return nil
}
