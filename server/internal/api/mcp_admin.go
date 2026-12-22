package api

// AI apps (MCP service): what an employee connected and what it did, the
// personal tokens, and the owner's list of clients (allow, block, add by hand).

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/auth"
	"server/internal/httpx"
)

const maxPersonalTokens = 5

func clientJSON(c *oauthClient) map[string]any {
	return map[string]any{"id": c.ID, "client_id": c.ClientID, "kind": c.Kind, "name": c.Name, "host": nilIfEmpty(c.host())}
}

// ---------------------------------------------------------------- the employee's own

func (s *Server) hMyAIApps(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.scopes, g.created_at, g.last_used_at, `+prefixed("c", clientCols)+`
		FROM oauth_grants g JOIN oauth_clients c ON c.id=g.client_id WHERE g.user_id=$1 AND g.revoked_at IS NULL ORDER BY g.created_at DESC`, p.UserID)
	if err != nil {
		return err
	}
	apps := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var scopes []string
		var created time.Time
		var last *time.Time
		var c oauthClient
		if err := rows.Scan(&id, &scopes, &created, &last, &c.ID, &c.ClientID, &c.Kind, &c.Name, &c.RedirectURIs, &c.StaleAt, &c.Allowed, &c.Blocked); err != nil {
			rows.Close()
			return err
		}
		apps = append(apps, map[string]any{"id": id, "client": clientJSON(&c), "scopes": scopes, "created_at": ts(created),
			"last_used_at": tsp(last), "blocked": c.Blocked != nil})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tokens, err := s.personalTokens(ctx, p.UserID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"apps": apps, "personal_tokens": tokens})
	return nil
}

func (s *Server) personalTokens(ctx context.Context, uid uuid.UUID) ([]map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, scopes, created_at, expires_at, last_used_at FROM personal_tokens
		WHERE user_id=$1 AND revoked_at IS NULL AND expires_at > now() ORDER BY created_at DESC`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		var scopes []string
		var created, expires time.Time
		var last *time.Time
		if err := rows.Scan(&id, &name, &scopes, &created, &expires, &last); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "scopes": scopes, "created_at": ts(created), "expires_at": ts(expires), "last_used_at": tsp(last)})
	}
	return out, rows.Err()
}

func (s *Server) hRevokeMyAIApp(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var name string
	err = s.pool.QueryRow(ctx, `SELECT c.name FROM oauth_grants g JOIN oauth_clients c ON c.id=g.client_id
		WHERE g.id=$1 AND g.user_id=$2 AND g.revoked_at IS NULL`, id, p.UserID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	revokeGrant(ctx, s.pool, id)
	s.auditReq(r, p, "mcp.revoke", "oauth_grant", id.String(), "ok", map[string]any{"client": name})
	w.WriteHeader(204)
	return nil
}

// callsPage lists mcp_calls rows; mine shows the conversation, the admin list never does.
func (s *Server) callsPage(w http.ResponseWriter, r *http.Request, viewer uuid.UUID, mine bool) error {
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	cur := int64(1 << 62)
	if c := r.URL.Query().Get("cursor"); c != "" {
		if cur, err = strconv.ParseInt(c, 10, 64); err != nil {
			return httpx.E(400, "INVALID_CURSOR", "invalid cursor")
		}
	}
	where, args := "m.id < $1", []any{cur}
	if mine {
		where += " AND m.user_id = $3"
		args = append(args, limit+1, viewer)
	} else {
		args = append(args, limit+1)
		if v := r.URL.Query().Get("user_id"); v != "" {
			uid, err := uuid.Parse(v)
			if err != nil {
				return httpx.Invalid("user_id", "invalid id")
			}
			where += " AND m.user_id = $3"
			args = append(args, uid)
		}
	}
	rows, err := s.pool.Query(r.Context(), `SELECT m.id, m.at, m.user_id, u.display_name, COALESCE(c.name, pt.name, ''), (m.personal_token_id IS NOT NULL),
		m.tool, m.conversation_id, m.result_count, m.error_code
		FROM mcp_calls m JOIN users u ON u.id=m.user_id LEFT JOIN oauth_clients c ON c.id=m.client_id LEFT JOIN personal_tokens pt ON pt.id=m.personal_token_id
		WHERE `+where+` ORDER BY m.id DESC LIMIT $2`, args...)
	if err != nil {
		return err
	}
	type row struct {
		id        int64
		at        time.Time
		uid       uuid.UUID
		user, app string
		pat       bool
		tool      string
		conv      *uuid.UUID
		n         int
		errCode   *string
	}
	var rs []row
	convIDs := []string{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.at, &x.uid, &x.user, &x.app, &x.pat, &x.tool, &x.conv, &x.n, &x.errCode); err != nil {
			rows.Close()
			return err
		}
		rs = append(rs, x)
		if mine && x.conv != nil {
			convIDs = append(convIDs, x.conv.String())
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	more := len(rs) > limit
	if more {
		rs = rs[:limit]
	}
	var names map[string]map[string]any
	if mine {
		names = s.convNames(r.Context(), viewer, convIDs)
	}
	items := []map[string]any{}
	for _, x := range rs {
		it := map[string]any{"at": ts(x.at), "app": x.app, "personal_token": x.pat, "tool": x.tool, "result_count": x.n, "error_code": x.errCode}
		if mine {
			var conv any
			if x.conv != nil {
				conv = names[x.conv.String()]
			}
			it["conversation"] = conv
		} else {
			it["user"] = map[string]any{"id": x.uid, "display_name": x.user}
		}
		items = append(items, it)
	}
	var next *string
	if more {
		n := strconv.FormatInt(rs[len(rs)-1].id, 10)
		next = &n
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hMyAICalls(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if err := s.mcpMemberCheck(r.Context(), p); err != nil {
		return err
	}
	return s.callsPage(w, r, p.UserID, true)
}

func (s *Server) hCreatePersonalToken(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	st := s.Settings(ctx)
	if !st.MCPPersonalTokens {
		return httpx.E(403, "PERSONAL_TOKENS_OFF", "personal tokens are turned off in this workspace")
	}
	var in struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays int      `json:"expires_in_days"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return httpx.Invalid("name", "name must be 1-80 characters")
	}
	if in.ExpiresInDays < 1 || in.ExpiresInDays > 90 {
		return httpx.Invalid("expires_in_days", "a personal token must expire within 1-90 days")
	}
	for _, sc := range in.Scopes {
		if sc != scopeMCPRead && sc != scopeMCPWrite {
			return httpx.Invalid("scopes", "scopes may only contain mcp:read and mcp:write")
		}
	}
	if len(in.Scopes) == 0 {
		in.Scopes = []string{scopeMCPRead}
	}
	if slices.Contains(in.Scopes, scopeMCPWrite) && st.MCPAccess != "read_write" {
		return httpx.E(403, "WRITE_NOT_ALLOWED", "AI apps may only read in this workspace")
	}
	scopes := grantedScopes(in.Scopes, st.MCPAccess)
	secret := personalTokenPrefix + auth.NewToken()
	id := newID()
	expires := time.Now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM personal_tokens WHERE user_id=$1 AND revoked_at IS NULL AND expires_at > now()`, p.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= maxPersonalTokens {
			return httpx.E(409, "LIMIT_REACHED", "you can have at most 5 personal tokens")
		}
		_, err := tx.Exec(ctx, `INSERT INTO personal_tokens (id, user_id, name, token_hash, scopes, expires_at) VALUES ($1,$2,$3,$4,$5,$6)`,
			id, p.UserID, in.Name, auth.HashToken(secret), scopes, expires)
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "mcp.personal_token_create", "personal_token", id.String(), "ok", map[string]any{"scopes": scopes, "expires_in_days": in.ExpiresInDays})
	httpx.WriteJSON(w, 201, map[string]any{"token": map[string]any{"id": id, "name": in.Name, "scopes": scopes, "created_at": ts(time.Now()),
		"expires_at": ts(expires), "last_used_at": nil}, "secret": secret})
	return nil
}

func (s *Server) hRevokePersonalToken(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	if err := s.mcpMemberCheck(ctx, p); err != nil {
		return err
	}
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	ct, err := s.pool.Exec(ctx, `UPDATE personal_tokens SET revoked_at=now() WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, id, p.UserID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "mcp.personal_token_revoke", "personal_token", id.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

// ---------------------------------------------------------------- owner and admins

func prefixed(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// hAdminAIApps lists every client anyone tried or uses, with how many people connected it.
// No conversation and no message appear here.
func (s *Server) hAdminAIApps(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+prefixed("c", clientCols)+`, c.created_at, c.last_used_at,
		(SELECT count(DISTINCT g.user_id) FROM oauth_grants g WHERE g.client_id=c.id AND g.revoked_at IS NULL)
		FROM oauth_clients c ORDER BY c.last_used_at DESC NULLS LAST, c.created_at DESC LIMIT 500`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var c oauthClient
		var created time.Time
		var last *time.Time
		var users int
		if err := rows.Scan(&c.ID, &c.ClientID, &c.Kind, &c.Name, &c.RedirectURIs, &c.StaleAt, &c.Allowed, &c.Blocked, &created, &last, &users); err != nil {
			return err
		}
		it := clientJSON(&c)
		it["redirect_uris"], it["allowed"], it["blocked_at"], it["created_at"], it["last_used_at"], it["users"] =
			c.RedirectURIs, c.Allowed || c.Kind == "registered", tsp(c.Blocked), ts(created), tsp(last), users
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

func (s *Server) adminClient(ctx context.Context, r *http.Request) (*oauthClient, error) {
	id, err := pathUUID(r, "id")
	if err != nil {
		return nil, err
	}
	c, err := scanClient(s.pool.QueryRow(ctx, `SELECT `+clientCols+` FROM oauth_clients WHERE id=$1`, id))
	if errors.Is(err, errUnknownClient) {
		return nil, httpx.ErrNotFound
	}
	return c, err
}

// hAdminRegisterAIApp adds a client by hand: for offline deployments that cannot fetch
// metadata documents, and for apps that support neither documents nor registration.
func (s *Server) hAdminRegisterAIApp(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		Name         string   `json:"name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	doc, err := validClientMetadata(in.Name, in.RedirectURIs, "")
	if err == nil && doc.Name == "" {
		err = errors.New("name is required")
	}
	if err != nil {
		return httpx.Invalid("redirect_uris", err.Error())
	}
	id, clientID := newID(), ownerClientPrefix+auth.NewToken()
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO oauth_clients (id, client_id, kind, name, redirect_uris, allowed, created_by) VALUES ($1,$2,'registered',$3,$4,true,$5)`,
		id, clientID, doc.Name, doc.RedirectURIs, p.UserID); err != nil {
		return err
	}
	s.auditReq(r, p, "mcp.client_register", "oauth_client", id.String(), "ok", map[string]any{"name": doc.Name})
	c := &oauthClient{ID: id, ClientID: clientID, Kind: "registered", Name: doc.Name, RedirectURIs: doc.RedirectURIs, Allowed: true}
	out := clientJSON(c)
	out["redirect_uris"], out["allowed"], out["blocked_at"], out["created_at"], out["last_used_at"], out["users"] = doc.RedirectURIs, true, nil, ts(time.Now()), nil, 0
	httpx.WriteJSON(w, 201, map[string]any{"client": out})
	return nil
}

// hAdminPatchAIApp allows a client (allowlist mode) or blocks it; blocking ends every grant.
func (s *Server) hAdminPatchAIApp(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	c, err := s.adminClient(ctx, r)
	if err != nil {
		return err
	}
	var in struct {
		Allowed *bool `json:"allowed"`
		Blocked *bool `json:"blocked"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.Allowed == nil && in.Blocked == nil {
		return httpx.Invalid("allowed", "give allowed or blocked")
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if in.Allowed != nil {
			if _, err := tx.Exec(ctx, `UPDATE oauth_clients SET allowed=$2 WHERE id=$1`, c.ID, *in.Allowed); err != nil {
				return err
			}
		}
		if in.Blocked != nil {
			if *in.Blocked {
				if _, err := tx.Exec(ctx, `UPDATE oauth_clients SET blocked_at=COALESCE(blocked_at, now()) WHERE id=$1`, c.ID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE oauth_tokens SET revoked_at=now() WHERE revoked_at IS NULL AND grant_id IN (SELECT id FROM oauth_grants WHERE client_id=$1)`, c.ID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE oauth_grants SET revoked_at=now() WHERE client_id=$1 AND revoked_at IS NULL`, c.ID); err != nil {
					return err
				}
			} else if _, err := tx.Exec(ctx, `UPDATE oauth_clients SET blocked_at=NULL WHERE id=$1`, c.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	details := map[string]any{"name": c.Name}
	if in.Allowed != nil {
		details["allowed"] = *in.Allowed
	}
	if in.Blocked != nil {
		details["blocked"] = *in.Blocked
	}
	s.auditReq(r, p, "mcp.client_update", "oauth_client", c.ID.String(), "ok", details)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminDeleteAIApp(w http.ResponseWriter, r *http.Request, p *Principal) error {
	ctx := r.Context()
	c, err := s.adminClient(ctx, r)
	if err != nil {
		return err
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mcp_calls SET client_id=NULL WHERE client_id=$1`, c.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM oauth_clients WHERE id=$1`, c.ID)
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "mcp.client_delete", "oauth_client", c.ID.String(), "ok", map[string]any{"name": c.Name})
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminAICalls(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.callsPage(w, r, p.UserID, false)
}
