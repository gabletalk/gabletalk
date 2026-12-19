package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/audit"
	"server/internal/auth"
	"server/internal/httpx"
)

// hHook handles POST /hooks/{token}: the token is the credential. Webhook
// messages never parse mentions (no @channel/@here).
func (s *Server) hHook(w http.ResponseWriter, r *http.Request) {
	rid := requestID(r)
	hash := auth.HashToken(urlParam(r, "token"))
	var id, convID uuid.UUID
	// A webhook posts on its creator's behalf: it stops working while the creator is
	// deactivated or, for a private channel, no longer a member of it.
	err := s.pool.QueryRow(r.Context(), `SELECT w.id, w.conversation_id FROM incoming_webhooks w
		JOIN users u ON u.id=w.created_by JOIN conversations c ON c.id=w.conversation_id
		WHERE w.token_hash=$1 AND w.revoked_at IS NULL AND u.status='active'
		  AND (c.type='public_channel' OR EXISTS (SELECT 1 FROM conversation_members m
		       WHERE m.conversation_id=c.id AND m.user_id=w.created_by AND m.left_at IS NULL))`, hash).Scan(&id, &convID)
	if err != nil {
		httpx.WriteError(w, httpx.ErrNotFound, rid)
		return
	}
	status, code := 201, ""
	record := func() {
		var ec *string
		if code != "" {
			ec = &code
		}
		ip := audit.MaskIP(audit.ClientIP(r))
		_, _ = s.pool.Exec(context.WithoutCancel(r.Context()), `INSERT INTO webhook_calls (webhook_id, status_code, error_code, ip_masked) VALUES ($1,$2,$3,$4)`, id, status, ec, ip)
		if status < 300 {
			_, _ = s.pool.Exec(context.WithoutCancel(r.Context()), `UPDATE incoming_webhooks SET last_used_at=now() WHERE id=$1`, id)
		}
	}
	fail := func(e *httpx.Error) {
		status, code = e.Status, e.Code
		record()
		httpx.WriteError(w, e, rid)
	}
	if res := s.rl.Allow("hook:"+id.String(), 120, time.Minute); !res.Allowed {
		setRL(w, res)
		w.Header().Set("Retry-After", "60")
		fail(httpx.E(429, "RATE_LIMITED", "too many requests").With("retry_after_s", int(res.ResetIn.Seconds())+1))
		return
	} else {
		setRL(w, res)
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		fail(httpx.E(400, "VALIDATION_FAILED", "Content-Type must be application/json"))
		return
	}
	var in struct {
		Text        string `json:"text"`
		ClientMsgNo string `json:"client_msg_no"`
	}
	if err := httpx.Decode(w, r, &in, 256<<10); err != nil {
		var he *httpx.Error
		if !errors.As(err, &he) {
			he = httpx.ErrInternal
		}
		fail(he)
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		fail(httpx.Invalid("text", "text is required"))
		return
	}
	c, err := s.getConv(r.Context(), s.pool, convID)
	if err != nil {
		fail(httpx.ErrNotFound)
		return
	}
	cmn := in.ClientMsgNo
	if cmn == "" {
		cmn = r.Header.Get("Idempotency-Key")
	}
	if cmn == "" {
		cmn = newID().String()
	}
	out, err := s.sendMessage(r.Context(), sendIn{Conv: c, Integration: &id, ClientMsgNo: cmn, Body: in.Text, ParseMentions: false})
	if err != nil {
		var he *httpx.Error
		if !errors.As(err, &he) {
			he = internalErr(r, err)
		}
		fail(he)
		return
	}
	if out.Replay {
		status = 200
		w.Header().Set("Idempotent-Replay", "true")
	}
	record()
	httpx.WriteJSON(w, status, map[string]any{"message_id": out.Msg.ID, "seq": out.Msg.Seq})
}

// ---- management

func (s *Server) webhookURL(token string) string { return s.cfg.PublicURL + "/hooks/" + token }

type whRow struct {
	ID, ConvID, CreatedBy uuid.UUID
	Name, DisplayName     string
	Avatar                *uuid.UUID
	CreatedAt             time.Time
	LastUsed, Revoked     *time.Time
}

const whCols = `id, conversation_id, name, display_name, avatar_file_id, created_by, created_at, last_used_at, revoked_at`

func (w *whRow) dest() []any {
	return []any{&w.ID, &w.ConvID, &w.Name, &w.DisplayName, &w.Avatar, &w.CreatedBy, &w.CreatedAt, &w.LastUsed, &w.Revoked}
}

func (w *whRow) json(admin bool) map[string]any {
	m := map[string]any{"id": w.ID, "conversation_id": w.ConvID, "name": w.Name, "display_name": w.DisplayName, "avatar_file_id": w.Avatar,
		"created_at": ts(w.CreatedAt), "last_used_at": tsp(w.LastUsed), "revoked_at": tsp(w.Revoked)}
	if admin {
		m["created_by"] = w.CreatedBy
	}
	return m
}

func (s *Server) hCreateWebhook(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in struct {
		ConversationID uuid.UUID  `json:"conversation_id"`
		Name           string     `json:"name"`
		DisplayName    string     `json:"display_name"`
		AvatarFileID   *uuid.UUID `json:"avatar_file_id"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if p.IsGuest() {
		return errGuestForbidden
	}
	in.Name, in.DisplayName = strings.TrimSpace(in.Name), strings.TrimSpace(in.DisplayName)
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		return httpx.Invalid("name", "name must be 1-80 characters")
	}
	if in.DisplayName == "" {
		in.DisplayName = in.Name
	}
	if len([]rune(in.DisplayName)) > 80 {
		return httpx.Invalid("display_name", "display_name must be at most 80 characters")
	}
	return s.idempotent(w, r, p, in, func() (int, any, error) {
		a, err := s.access(r.Context(), s.pool, in.ConversationID, p)
		if err != nil {
			return 0, nil, err
		}
		if !a.conv.isChannel() {
			return 0, nil, httpx.Invalid("conversation_id", "webhooks can only post into channels")
		}
		if s.Settings(r.Context()).WebhookCreators == "admins" {
			if !p.IsAdmin() {
				return 0, nil, httpx.ErrForbidden
			}
		} else if !p.IsAdmin() && !a.isManager() {
			return 0, nil, httpx.ErrForbidden
		}
		if a.conv.ArchivedAt != nil {
			return 0, nil, httpx.E(409, "CONVERSATION_ARCHIVED", "conversation is archived")
		}
		if in.AvatarFileID != nil {
			if err := s.claimAvatar(r.Context(), *in.AvatarFileID, p.UserID); err != nil {
				return 0, nil, err
			}
		}
		tok := auth.NewToken()
		row := &whRow{}
		err = s.pool.QueryRow(r.Context(), `INSERT INTO incoming_webhooks (id, conversation_id, name, token_hash, display_name, avatar_file_id, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+whCols, newID(), in.ConversationID, in.Name, auth.HashToken(tok), in.DisplayName, in.AvatarFileID, p.UserID).Scan(row.dest()...)
		if err != nil {
			return 0, nil, err
		}
		s.auditReq(r, p, "webhook.create", "webhook", row.ID.String(), "ok", map[string]any{"conversation_id": in.ConversationID.String()})
		return 201, map[string]any{"webhook": row.json(false), "url": s.webhookURL(tok)}, nil
	})
}

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request, where string, args []any, admin bool) error {
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	if c := r.URL.Query().Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where += " AND (created_at, id::text) < (" + add(cc.T) + "," + add(cc.I) + ")"
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+whCols+` FROM incoming_webhooks WHERE `+where+` ORDER BY created_at DESC, id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []*whRow
	for rows.Next() {
		x := &whRow{}
		if err := rows.Scan(x.dest()...); err != nil {
			return err
		}
		list = append(list, x)
	}
	more := len(list) > limit
	var next *string
	if more {
		list = list[:limit]
		c := encCursor(map[string]any{"t": list[limit-1].CreatedAt, "i": list[limit-1].ID.String()})
		next = &c
	}
	items := []map[string]any{}
	for _, x := range list {
		items = append(items, x.json(admin))
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hListMyWebhooks(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.listWebhooks(w, r, "created_by=$1", []any{p.UserID}, false)
}

// loadWebhookFor returns a webhook the caller created (or any, for admins).
func (s *Server) loadWebhookFor(ctx context.Context, id uuid.UUID, p *Principal) (*whRow, error) {
	x := &whRow{}
	err := s.pool.QueryRow(ctx, `SELECT `+whCols+` FROM incoming_webhooks WHERE id=$1`, id).Scan(x.dest()...)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && x.CreatedBy != p.UserID && !p.IsAdmin()) {
		return nil, httpx.ErrNotFound
	}
	return x, err
}

func (s *Server) hPatchWebhook(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name         *string    `json:"name"`
		DisplayName  *string    `json:"display_name"`
		AvatarFileID *uuid.UUID `json:"avatar_file_id"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if _, err := s.loadWebhookFor(r.Context(), id, p); err != nil {
		return err
	}
	for _, v := range []*string{in.Name, in.DisplayName} {
		if v != nil && (strings.TrimSpace(*v) == "" || len([]rune(*v)) > 80) {
			return httpx.Invalid("name", "name and display_name must be 1-80 characters")
		}
	}
	if in.AvatarFileID != nil {
		if err := s.claimAvatar(r.Context(), *in.AvatarFileID, p.UserID); err != nil {
			return err
		}
	}
	x := &whRow{}
	err = s.pool.QueryRow(r.Context(), `UPDATE incoming_webhooks SET name=COALESCE($2,name), display_name=COALESCE($3,display_name),
		avatar_file_id=COALESCE($4,avatar_file_id) WHERE id=$1 RETURNING `+whCols, id, in.Name, in.DisplayName, in.AvatarFileID).Scan(x.dest()...)
	if err != nil {
		return err
	}
	s.auditReq(r, p, "webhook.update", "webhook", id.String(), "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"webhook": x.json(p.IsAdmin())})
	return nil
}

func (s *Server) hRotateWebhook(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	wh, err := s.loadWebhookFor(r.Context(), id, p)
	if err != nil {
		return err
	}
	// a new URL posts into the channel, so the caller must be able to read it
	// (for a private channel: be a member, admins included)
	if _, _, ok := s.canReadConv(r.Context(), wh.ConvID, p.UserID); !ok {
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this webhook's channel")
	}
	// only an admin re-enables a revoked webhook: the creator cannot undo an admin's revoke
	if wh.Revoked != nil && !p.IsAdmin() {
		return httpx.E(409, "WEBHOOK_REVOKED", "this webhook was revoked; create a new one")
	}
	tok := auth.NewToken()
	x := &whRow{}
	err = s.pool.QueryRow(r.Context(), `UPDATE incoming_webhooks SET token_hash=$2, revoked_at=NULL WHERE id=$1 RETURNING `+whCols, id, auth.HashToken(tok)).Scan(x.dest()...)
	if err != nil {
		return err
	}
	s.auditReq(r, p, "webhook.rotate", "webhook", id.String(), "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"webhook": x.json(p.IsAdmin()), "url": s.webhookURL(tok)})
	return nil
}

func (s *Server) revokeWebhook(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.loadWebhookFor(r.Context(), id, p); err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE incoming_webhooks SET revoked_at=COALESCE(revoked_at, now()) WHERE id=$1`, id); err != nil {
		return err
	}
	s.auditReq(r, p, "webhook.revoke", "webhook", id.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}
