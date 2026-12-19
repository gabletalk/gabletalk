package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/auth"
	"server/internal/httpx"
)

// Slash commands.
//
// Built-in commands call the same code as the matching endpoints, with the caller's
// permissions. A custom command belongs to a bot: the server POSTs the caller's text,
// signed like outbound events, to the command URL and waits up to 3 seconds. Nothing from
// the conversation is sent, only what the caller typed and where.

var builtinCommands = []string{"invite", "topic", "mute", "unmute"}

var commandNameRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

const commandTimeout = 3 * time.Second

type commandRow struct {
	ID, BotID   uuid.UUID
	Name        string
	Description string
	Usage       string
	URL         string
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Disabled    *time.Time
	BotName     string
	BotStatus   string
}

const commandCols = `c.id, c.bot_id, c.name, c.description, c.usage_hint, c.url, c.created_by, c.created_at, c.updated_at, c.disabled_at,
	u.display_name, u.status`

func (c *commandRow) dest() []any {
	return []any{&c.ID, &c.BotID, &c.Name, &c.Description, &c.Usage, &c.URL, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt, &c.Disabled, &c.BotName, &c.BotStatus}
}

func (c *commandRow) adminJSON() map[string]any {
	return map[string]any{"id": c.ID, "bot_id": c.BotID, "name": c.Name, "description": c.Description, "usage_hint": c.Usage,
		"url": c.URL, "enabled": c.Disabled == nil, "created_by": c.CreatedBy, "created_at": ts(c.CreatedAt), "updated_at": ts(c.UpdatedAt)}
}

// hListCommands (GET /commands) feeds the composer's "/" completion.
func (s *Server) hListCommands(w http.ResponseWriter, r *http.Request, p *Principal) error {
	items := []map[string]any{}
	for _, b := range builtinCommands {
		items = append(items, map[string]any{"name": b, "builtin": true, "description": "", "usage_hint": "", "bot_id": nil})
	}
	if !p.IsGuest() { // guests run built-in commands only
		rows, err := s.pool.Query(r.Context(), `SELECT `+commandCols+` FROM slash_commands c JOIN users u ON u.id = c.bot_id
			WHERE c.disabled_at IS NULL AND u.status = 'active' ORDER BY c.name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c commandRow
			if err := rows.Scan(c.dest()...); err != nil {
				return err
			}
			items = append(items, map[string]any{"name": c.Name, "builtin": false, "description": c.Description, "usage_hint": c.Usage,
				"bot_id": c.BotID})
		}
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

// hRunCommand (POST /conversations/{id}/commands) runs one command.
func (s *Server) hRunCommand(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Command      string     `json:"command"`
		Text         string     `json:"text"`
		ThreadRootID *uuid.UUID `json:"thread_root_id"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Command), "/"))
	if !commandNameRe.MatchString(name) {
		return httpx.Invalid("command", "command must be 1-32 characters: a-z, 0-9, _ and -")
	}
	if utf8.RuneCountInString(in.Text) > 4000 {
		return httpx.Invalid("text", "text is too long")
	}
	text := strings.TrimSpace(in.Text)
	if err := s.limitHit(w, "cmd:"+p.UserID.String(), 30, time.Minute); err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if !a.member {
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	ctx := r.Context()
	switch name {
	case "invite":
		ids := parseMentions(text).users
		if len(ids) == 0 {
			return httpx.Invalid("text", "mention the people to invite")
		}
		added, err := s.addMembers(ctx, p, id, ids)
		if err != nil {
			return err
		}
		return builtinResult(w, name, map[string]any{"added": added})
	case "topic":
		if err := s.patchConversation(ctx, p, id, nil, &text, nil); err != nil {
			return err
		}
		return builtinResult(w, name, map[string]any{"topic": text})
	case "mute", "unmute":
		if _, err := s.pool.Exec(ctx, `UPDATE conversation_members SET muted=$3, change_seq=next_change_seq()
			WHERE conversation_id=$1 AND user_id=$2`, id, p.UserID, name == "mute"); err != nil {
			return err
		}
		s.pushMembership(ctx, id, p.UserID, "settings")
		return builtinResult(w, name, map[string]any{"muted": name == "mute"})
	}
	if p.IsGuest() {
		return httpx.E(404, "COMMAND_NOT_FOUND", "no such command")
	}
	if err := a.requireWrite(); err != nil {
		return err
	}
	var c commandRow
	var enc []byte
	err = s.pool.QueryRow(ctx, `SELECT `+commandCols+`, c.secret_enc FROM slash_commands c JOIN users u ON u.id = c.bot_id
		WHERE c.name = $1 AND c.disabled_at IS NULL AND u.status = 'active'`, name).Scan(append(c.dest(), &enc)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.E(404, "COMMAND_NOT_FOUND", "no such command")
	}
	if err != nil {
		return err
	}
	var root *msgRow
	if in.ThreadRootID != nil {
		root, err = s.getMessage(ctx, s.pool, *in.ThreadRootID)
		if err != nil || root.ConversationID != id || root.isThreadReply() || root.DeletedAt != nil {
			return httpx.Invalid("thread_root_id", "thread_root_id must be a message of this conversation that starts a thread")
		}
	}
	secret, err := auth.Decrypt(s.eventKey(), enc)
	if err != nil {
		return err
	}
	var me struct{ name string }
	_ = s.pool.QueryRow(ctx, `SELECT display_name FROM users WHERE id=$1`, p.UserID).Scan(&me.name)
	inv := newID()
	body, err := json.Marshal(map[string]any{"type": "slash_command", "invocation_id": inv, "command": "/" + c.Name, "text": text,
		"user": map[string]any{"id": p.UserID, "display_name": me.name},
		"conversation": map[string]any{"id": id, "type": a.conv.Type}, "thread_root_id": in.ThreadRootID, "bot_id": c.BotID,
		"created_at": ts(time.Now())})
	if err != nil {
		return err
	}
	_, code, rb := postSigned(ctx, c.URL, string(secret), body, inv, "slash_command", commandTimeout)
	if code != "" {
		return httpx.E(502, "COMMAND_FAILED", "the command's service did not answer").With("reason", code)
	}
	var out struct {
		Text         string `json:"text"`
		ResponseType string `json:"response_type"`
	}
	if len(strings.TrimSpace(string(rb))) > 0 {
		if err := json.Unmarshal(rb, &out); err != nil || (out.ResponseType != "" && out.ResponseType != "ephemeral" && out.ResponseType != "in_channel") ||
			utf8.RuneCountInString(out.Text) > 4000 {
			return httpx.E(502, "COMMAND_FAILED", "the command's service gave an invalid answer").With("reason", "INVALID_RESPONSE")
		}
	}
	res := map[string]any{"response_type": "ephemeral", "text": nilIfEmpty(out.Text), "message": nil, "builtin": nil, "notice": nil}
	if out.ResponseType == "in_channel" && strings.TrimSpace(out.Text) != "" {
		msg, notice, err := s.postAsBot(ctx, c.BotID, id, root, out.Text, p.UserID)
		if err != nil {
			return err
		}
		if msg != nil {
			res["response_type"], res["message"], res["text"] = "in_channel", msg, nil
		} else {
			res["notice"] = notice
		}
	}
	httpx.WriteJSON(w, 200, res)
	return nil
}

func nilIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func builtinResult(w http.ResponseWriter, name string, result map[string]any) error {
	result["command"] = name
	httpx.WriteJSON(w, 200, map[string]any{"response_type": "ephemeral", "text": nil, "message": nil, "builtin": result, "notice": nil})
	return nil
}

// postAsBot sends an in_channel answer as the bot, only where the bot is a member and may
// post; otherwise it returns a notice and the answer stays with the caller. Mentions in the
// answer are not parsed: an outside system cannot @channel through someone's command.
func (s *Server) postAsBot(ctx context.Context, botID, convID uuid.UUID, root *msgRow, text string, viewer uuid.UUID) (map[string]any, string, error) {
	bp := &Principal{UserID: botID, Role: "member", Bot: true}
	a, err := s.access(ctx, s.pool, convID, bp)
	if err != nil || !a.member || a.requireWrite() != nil {
		return nil, "BOT_NOT_IN_CONVERSATION", nil
	}
	out, err := s.sendMessage(ctx, sendIn{Conv: a.conv, Root: root, SenderUser: &botID, SenderRole: "member",
		ClientMsgNo: newID().String(), Body: text, ParseMentions: false})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) && he.Status < 500 {
			return nil, "BOT_CANNOT_POST", nil
		}
		return nil, "", err
	}
	j, err := s.hydrateOne(ctx, viewer, out.Msg)
	return j, "", err
}

// ---- admin management (/admin/slash-commands)

func (s *Server) getCommand(ctx context.Context, id uuid.UUID) (*commandRow, error) {
	var c commandRow
	err := s.pool.QueryRow(ctx, `SELECT `+commandCols+` FROM slash_commands c JOIN users u ON u.id = c.bot_id WHERE c.id=$1`, id).Scan(c.dest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return &c, err
}

type commandIn struct {
	BotID       *uuid.UUID `json:"bot_id"`
	Name        *string    `json:"name"`
	Description *string    `json:"description"`
	UsageHint   *string    `json:"usage_hint"`
	URL         *string    `json:"url"`
	Enabled     *bool      `json:"enabled"`
}

func (in *commandIn) validate() error {
	if in.Name != nil {
		n := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(*in.Name), "/"))
		if !commandNameRe.MatchString(n) {
			return httpx.Invalid("name", "name must be 1-32 characters: a-z, 0-9, _ and -")
		}
		if slices.Contains(builtinCommands, n) {
			return httpx.E(409, "COMMAND_NAME_TAKEN", "a built-in command has this name")
		}
		in.Name = &n
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if utf8.RuneCountInString(d) > 100 {
			return httpx.Invalid("description", "description must be at most 100 characters")
		}
		in.Description = &d
	}
	if in.UsageHint != nil {
		u := strings.TrimSpace(*in.UsageHint)
		if utf8.RuneCountInString(u) > 100 {
			return httpx.Invalid("usage_hint", "usage_hint must be at most 100 characters")
		}
		in.UsageHint = &u
	}
	if in.URL != nil {
		u, err := validEventURL(*in.URL)
		if err != nil {
			return err
		}
		in.URL = &u
	}
	return nil
}

func (s *Server) hAdminListCommands(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+commandCols+` FROM slash_commands c JOIN users u ON u.id = c.bot_id ORDER BY c.name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var c commandRow
		if err := rows.Scan(c.dest()...); err != nil {
			return err
		}
		items = append(items, c.adminJSON())
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items, "builtin": builtinCommands})
	return rows.Err()
}

func (s *Server) hAdminCreateCommand(w http.ResponseWriter, r *http.Request, p *Principal) error {
	var in commandIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.BotID == nil || in.Name == nil || in.URL == nil {
		return httpx.Invalid("name", "bot_id, name and url are required")
	}
	if err := in.validate(); err != nil {
		return err
	}
	if !s.botActive(r.Context(), *in.BotID) {
		var exists bool
		_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM bots WHERE user_id=$1)`, *in.BotID).Scan(&exists)
		if !exists {
			return httpx.Invalid("bot_id", "no such bot")
		}
		return httpx.E(409, "BOT_DEACTIVATED", "reactivate the bot first")
	}
	var n int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM slash_commands`).Scan(&n); err != nil {
		return err
	}
	if n >= 100 {
		return httpx.E(409, "LIMIT_REACHED", "a workspace can have at most 100 custom commands")
	}
	secret, enc, err := s.newEventSecret()
	if err != nil {
		return err
	}
	desc, usage := "", ""
	if in.Description != nil {
		desc = *in.Description
	}
	if in.UsageHint != nil {
		usage = *in.UsageHint
	}
	id := newID()
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO slash_commands (id, bot_id, name, description, usage_hint, url, secret_enc, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, *in.BotID, *in.Name, desc, usage, *in.URL, enc, p.UserID); err != nil {
		if isUnique(err, "") {
			return httpx.E(409, "COMMAND_NAME_TAKEN", "a command with this name exists")
		}
		return err
	}
	s.auditReq(r, p, "slash_command.create", "slash_command", id.String(), "ok", map[string]any{"name": *in.Name, "bot_id": *in.BotID})
	c, err := s.getCommand(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 201, map[string]any{"command": c.adminJSON(), "secret": secret})
	return nil
}

func (s *Server) hAdminPatchCommand(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	c, err := s.getCommand(r.Context(), id)
	if err != nil {
		return err
	}
	var in commandIn
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.BotID != nil {
		return httpx.Invalid("bot_id", "a command cannot move to another bot")
	}
	if err := in.validate(); err != nil {
		return err
	}
	if in.Enabled != nil && *in.Enabled && c.BotStatus != "active" {
		return httpx.E(409, "BOT_DEACTIVATED", "reactivate the bot first")
	}
	var disabled *bool
	if in.Enabled != nil {
		d := !*in.Enabled
		disabled = &d
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE slash_commands SET name=COALESCE($2,name), description=COALESCE($3,description),
		usage_hint=COALESCE($4,usage_hint), url=COALESCE($5,url), updated_at=now(),
		disabled_at = CASE WHEN $6::boolean IS NULL THEN disabled_at WHEN $6 THEN COALESCE(disabled_at, now()) ELSE NULL END
		WHERE id=$1`, id, in.Name, in.Description, in.UsageHint, in.URL, disabled); err != nil {
		if isUnique(err, "") {
			return httpx.E(409, "COMMAND_NAME_TAKEN", "a command with this name exists")
		}
		return err
	}
	fields := []string{}
	for k, v := range map[string]bool{"name": in.Name != nil, "description": in.Description != nil, "usage_hint": in.UsageHint != nil,
		"url": in.URL != nil, "enabled": in.Enabled != nil} {
		if v {
			fields = append(fields, k)
		}
	}
	slices.Sort(fields)
	s.auditReq(r, p, "slash_command.update", "slash_command", id.String(), "ok", map[string]any{"fields": fields})
	c, err = s.getCommand(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"command": c.adminJSON()})
	return nil
}

func (s *Server) hAdminDeleteCommand(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM slash_commands WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "slash_command.delete", "slash_command", id.String(), "ok", nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) hAdminRotateCommandSecret(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	secret, enc, err := s.newEventSecret()
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE slash_commands SET secret_enc=$2, updated_at=now() WHERE id=$1`, id, enc)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "slash_command.rotate_secret", "slash_command", id.String(), "ok", nil)
	httpx.WriteJSON(w, 200, map[string]any{"secret": secret})
	return nil
}

func init() {
	botDeactivateHooks = append(botDeactivateHooks, func(s *Server, ctx context.Context, botID uuid.UUID) error {
		_, err := s.pool.Exec(ctx, `UPDATE slash_commands SET disabled_at = now(), updated_at = now() WHERE bot_id=$1 AND disabled_at IS NULL`, botID)
		return err
	})
}
