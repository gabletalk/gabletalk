package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/auth"
	"server/internal/httpx"
	"server/internal/realtime"
)

// Bot accounts and API tokens.
//
// A bot is a users row with kind='bot' and role='member'. It reads and writes only the
// conversations it belongs to, through the same handlers as everyone else. What it may
// call is decided by botRoutes below: every route not listed there is refused, so a new
// route is closed to bots until someone decides which scope it needs.

const botTokenPrefix = "bot_"

const maxBotTokens = 10

// botScopes is every scope a token can carry.
var botScopes = []string{"conversations:read", "conversations:join", "messages:read", "messages:write",
	"files:read", "files:write", "users:read"}

// botRoutes maps "METHOD pattern" to the scope it needs; "" means any bot token may call it.
var botRoutes = map[string]string{
	"GET /api/v1/me":        "",
	"GET /api/v1/workspace": "",

	"GET /api/v1/conversations/{id}":         "conversations:read",
	"GET /api/v1/conversations/{id}/members": "conversations:read",
	"GET /api/v1/sync/conversations":         "conversations:read",

	"POST /api/v1/conversations/{id}/join":  "conversations:join",
	"POST /api/v1/conversations/{id}/leave": "conversations:join",

	"GET /api/v1/conversations/{id}/messages":         "messages:read",
	"GET /api/v1/conversations/{id}/events":           "messages:read",
	"GET /api/v1/messages/{id}":                       "messages:read",
	"GET /api/v1/messages/{id}/reactions":             "messages:read",
	"GET /api/v1/threads/{root_message_id}":           "messages:read",
	"GET /api/v1/threads/{root_message_id}/messages":  "messages:read",
	"GET /api/v1/threads/{root_message_id}/events":    "messages:read",
	"GET /api/v1/sync/threads":                        "messages:read",
	"POST /api/v1/conversations/{id}/messages":        "messages:write",
	"POST /api/v1/threads/{root_message_id}/messages": "messages:write",
	"PATCH /api/v1/messages/{id}":                     "messages:write",
	"DELETE /api/v1/messages/{id}":                    "messages:write",
	"PUT /api/v1/messages/{id}/reactions/{emoji}":     "messages:write",
	"DELETE /api/v1/messages/{id}/reactions/{emoji}":  "messages:write",

	"GET /api/v1/files/{id}":        "files:read",
	"GET /api/v1/files/{id}/thumb":  "files:read",
	"GET /api/v1/files/{id}/inline": "files:read",
	"POST /api/v1/files":            "files:write",

	"GET /api/v1/users":              "users:read",
	"GET /api/v1/users/{id}":         "users:read",
	"GET /api/v1/presence":           "users:read",
	"GET /api/v1/emoji":              "users:read",
	"GET /api/v1/emoji/{name}/image": "users:read",
}

var errBotForbidden = httpx.E(403, "BOT_FORBIDDEN", "bots cannot use this endpoint")

// authenticateBot resolves a bot API token.
func (s *Server) authenticateBot(ctx context.Context, token string) (*Principal, error) {
	p := &Principal{Token: token, Bot: true, Client: "bot"}
	var status string
	var scopes []string
	var last *time.Time
	err := s.pool.QueryRow(ctx, `SELECT t.id, t.bot_id, t.scopes, t.last_used_at, u.status, u.role
		FROM bot_tokens t JOIN users u ON u.id = t.bot_id
		WHERE t.token_hash = $1 AND t.revoked_at IS NULL AND u.kind = 'bot'`, auth.HashToken(token)).
		Scan(&p.BotTokenID, &p.UserID, &scopes, &last, &status, &p.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	if status != "active" {
		return nil, httpx.E(403, "ACCOUNT_DEACTIVATED", "account deactivated")
	}
	p.Scopes = map[string]bool{}
	for _, sc := range scopes {
		p.Scopes[sc] = true
	}
	if last == nil || time.Since(*last) > time.Minute {
		_, _ = s.pool.Exec(ctx, `UPDATE bot_tokens SET last_used_at = now() WHERE id=$1`, p.BotTokenID)
	}
	return p, nil
}

// routeKey is "METHOD /full/route/pattern" for the request being served.
func routeKey(r *http.Request) string {
	pat := ""
	if rc := chi.RouteContext(r.Context()); rc != nil {
		pat = strings.ReplaceAll(rc.RoutePattern(), "/*/", "/")
	}
	return r.Method + " " + pat
}

// checkBotRoute refuses routes outside the allowlist and tokens without the route's scope.
func checkBotRoute(r *http.Request, p *Principal) error {
	scope, ok := botRoutes[routeKey(r)]
	if !ok {
		return errBotForbidden
	}
	if scope != "" && !p.Scopes[scope] {
		return httpx.E(403, "SCOPE_REQUIRED", "this token lacks the scope this endpoint needs").With("scope", scope)
	}
	return nil
}

// ---- admin management (/admin/bots)

type botTokenRow struct {
	ID        uuid.UUID
	Name      string
	Scopes    []string
	CreatedAt time.Time
	LastUsed  *time.Time
	Revoked   *time.Time
}

func (t *botTokenRow) json() map[string]any {
	return map[string]any{"id": t.ID, "name": t.Name, "scopes": t.Scopes, "created_at": ts(t.CreatedAt),
		"last_used_at": tsp(t.LastUsed), "revoked_at": tsp(t.Revoked)}
}

// botJSON is the admin view of one bot with its tokens (never the secrets).
func (s *Server) botJSON(ctx context.Context, id uuid.UUID) (map[string]any, error) {
	u, err := s.getUser(ctx, id)
	if err != nil {
		return nil, err
	}
	var desc string
	var by *uuid.UUID
	var created time.Time
	if err := s.pool.QueryRow(ctx, `SELECT description, created_by, created_at FROM bots WHERE user_id=$1`, id).Scan(&desc, &by, &created); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httpx.ErrNotFound
		}
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, name, scopes, created_at, last_used_at, revoked_at FROM bot_tokens
		WHERE bot_id=$1 ORDER BY revoked_at IS NOT NULL, created_at DESC`, id)
	if err != nil {
		return nil, err
	}
	toks := []map[string]any{}
	for rows.Next() {
		var t botTokenRow
		if err := rows.Scan(&t.ID, &t.Name, &t.Scopes, &t.CreatedAt, &t.LastUsed, &t.Revoked); err != nil {
			rows.Close()
			return nil, err
		}
		toks = append(toks, t.json())
	}
	rows.Close()
	return map[string]any{"user": userJSON(u, false), "description": desc, "created_by": by, "created_at": ts(created), "tokens": toks}, nil
}

func (s *Server) loadBot(r *http.Request) (uuid.UUID, error) {
	id, err := pathUUID(r, "id")
	if err != nil {
		return id, err
	}
	var ok bool
	if err := s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM bots WHERE user_id=$1)`, id).Scan(&ok); err != nil {
		return id, err
	}
	if !ok {
		return id, httpx.ErrNotFound
	}
	return id, nil
}

func validBotName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return "", httpx.Invalid("display_name", "display_name must be 1-80 characters")
	}
	return name, nil
}

func validBotDesc(d string) (string, error) {
	d = strings.TrimSpace(d)
	if utf8.RuneCountInString(d) > 250 {
		return "", httpx.Invalid("description", "description must be at most 250 characters")
	}
	return d, nil
}

func (s *Server) hAdminListBots(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT b.user_id FROM bots b JOIN users u ON u.id=b.user_id
		ORDER BY u.status, lower(u.display_name), u.id`)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	items := []map[string]any{}
	for _, id := range ids {
		b, err := s.botJSON(r.Context(), id)
		if err != nil {
			return err
		}
		items = append(items, b)
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

func (s *Server) hAdminCreateBot(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		DisplayName string `json:"display_name"`
		Description string `json:"description"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	name, err := validBotName(in.DisplayName)
	if err != nil {
		return err
	}
	desc, err := validBotDesc(in.Description)
	if err != nil {
		return err
	}
	var n int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM bots`).Scan(&n); err != nil {
		return err
	}
	if n >= 100 {
		return httpx.E(409, "LIMIT_REACHED", "a workspace can have at most 100 bots")
	}
	id := newID()
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		// no identities row: a bot can never sign in; the address is never shown or mailed
		if _, err := tx.Exec(r.Context(), `INSERT INTO users (id, email, display_name, role, kind, status) VALUES ($1,$2,$3,'member','bot','active')`,
			id, "bot-"+id.String()+"@bots.invalid", name); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO user_prefs (user_id) VALUES ($1)`, id); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `INSERT INTO bots (user_id, description, created_by) VALUES ($1,$2,$3)`, id, desc, p.UserID)
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "bot.create", "user", id.String(), "ok", map[string]any{"display_name": name})
	b, err := s.botJSON(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, map[string]any{"bot": b})
	return nil
}

func (s *Server) hAdminPatchBot(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := s.loadBot(r)
	if err != nil {
		return err
	}
	var in struct {
		DisplayName *string `json:"display_name"`
		Description *string `json:"description"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	changed := []string{}
	if in.DisplayName != nil {
		name, err := validBotName(*in.DisplayName)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(r.Context(), `UPDATE users SET display_name=$2, updated_at=now() WHERE id=$1`, id, name); err != nil {
			return err
		}
		changed = append(changed, "display_name")
	}
	if in.Description != nil {
		d, err := validBotDesc(*in.Description)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(r.Context(), `UPDATE bots SET description=$2 WHERE user_id=$1`, id, d); err != nil {
			return err
		}
		changed = append(changed, "description")
	}
	if len(changed) > 0 {
		s.auditReq(r, p, "bot.update", "user", id.String(), "ok", map[string]any{"fields": changed})
	}
	b, err := s.botJSON(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"bot": b})
	return nil
}

// hAdminDeactivateBot (DELETE /admin/bots/{id}) deactivates the account and revokes every
// token. Messages it sent stay. Modules, event subscriptions and slash commands switch off what belongs to it.
func (s *Server) hAdminDeactivateBot(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := s.loadBot(r)
	if err != nil {
		return err
	}
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE users SET status='deactivated', deactivated_at=now(), updated_at=now() WHERE id=$1 AND status='active'`, id); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `UPDATE bot_tokens SET revoked_at=now() WHERE bot_id=$1 AND revoked_at IS NULL`, id)
		return err
	})
	if err != nil {
		return err
	}
	for _, f := range botDeactivateHooks {
		if err := f(s, r.Context(), id); err != nil {
			return err
		}
	}
	s.hub.CloseUser(id.String(), realtime.CloseSession, "bot deactivated")
	s.auditReq(r, p, "bot.deactivate", "user", id.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

// botWSScopes are needed to open the WebSocket: it pushes messages and conversation changes.
var botWSScopes = []string{"conversations:read", "messages:read"}

// botTokenSession is the hub session id of WebSocket connections opened with a bot token.
func botTokenSession(tokenID uuid.UUID) string { return "bot-token:" + tokenID.String() }

// botDeactivateHooks switch off what belongs to a bot (event subscriptions, commands).
var botDeactivateHooks []func(s *Server, ctx context.Context, botID uuid.UUID) error

func (s *Server) hAdminReactivateBot(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := s.loadBot(r)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE users SET status='active', deactivated_at=NULL, updated_at=now() WHERE id=$1`, id); err != nil {
		return err
	}
	s.auditReq(r, p, "bot.reactivate", "user", id.String(), "ok", nil)
	b, err := s.botJSON(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"bot": b})
	return nil
}

func (s *Server) hAdminCreateBotToken(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := s.loadBot(r)
	if err != nil {
		return err
	}
	var in struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return httpx.Invalid("name", "name must be 1-80 characters")
	}
	if len(in.Scopes) == 0 {
		return httpx.Invalid("scopes", "choose at least one scope")
	}
	scopes := []string{}
	for _, sc := range in.Scopes {
		if !slices.Contains(botScopes, sc) {
			return httpx.Invalid("scopes", "unknown scope: "+sc)
		}
		if !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	slices.Sort(scopes)
	var status string
	var n int
	if err := s.pool.QueryRow(r.Context(), `SELECT u.status, (SELECT count(*) FROM bot_tokens t WHERE t.bot_id=u.id AND t.revoked_at IS NULL)
		FROM users u WHERE u.id=$1`, id).Scan(&status, &n); err != nil {
		return err
	}
	if status != "active" {
		return httpx.E(409, "BOT_DEACTIVATED", "reactivate the bot before issuing a token")
	}
	if n >= maxBotTokens {
		return httpx.E(409, "LIMIT_REACHED", "a bot can have at most 10 active tokens")
	}
	secret := botTokenPrefix + auth.NewToken()
	t := botTokenRow{ID: newID(), Name: in.Name, Scopes: scopes}
	if err := s.pool.QueryRow(r.Context(), `INSERT INTO bot_tokens (id, bot_id, name, token_hash, scopes, created_by) VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING created_at`, t.ID, id, t.Name, auth.HashToken(secret), scopes, p.UserID).Scan(&t.CreatedAt); err != nil {
		return err
	}
	s.auditReq(r, p, "bot.token_create", "user", id.String(), "ok", map[string]any{"token_id": t.ID, "scopes": scopes})
	httpx.WriteJSON(w, 201, map[string]any{"token": t.json(), "secret": secret})
	return nil
}

func (s *Server) hAdminRevokeBotToken(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := s.loadBot(r)
	if err != nil {
		return err
	}
	tid, err := pathUUID(r, "token_id")
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE bot_tokens SET revoked_at=COALESCE(revoked_at, now()) WHERE id=$1 AND bot_id=$2`, tid, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.hub.CloseSession(botTokenSession(tid), realtime.CloseSession, "token revoked")
	s.auditReq(r, p, "bot.token_revoke", "user", id.String(), "ok", map[string]any{"token_id": tid})
	w.WriteHeader(204)
	return nil
}
