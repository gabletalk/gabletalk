package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
	"server/internal/realtime"
)

// Saved messages: a personal "for later" list with a done state.
// Rows belong to one user and are only ever returned to that user. Access to the message
// is checked again on every read: once the message is deleted, or the owner can no longer
// read its conversation, the item stays in the list as a placeholder without content.

// savedItem is one row joined with what the list needs.
type savedItem struct {
	SavedAt    time.Time
	DoneAt     *time.Time
	RemindAt   *time.Time
	RemindedAt *time.Time
	Msg        *msgRow
	Type       string
	Name       *string
	CanRead    bool
}

// canReadSQL: whether user $1 may read message m's conversation now (members, plus public
// channels for everyone but guests when $2 is true). Same rule as search (visibleSQL).
const canReadSQL = `(m.conversation_id IN (SELECT conversation_id FROM conversation_members WHERE user_id=$1 AND left_at IS NULL)
	OR (c.type='public_channel' AND $2::boolean))`

const savedSelect = `SELECT s.saved_at, s.done_at, s.remind_at, s.reminded_at, ` + msgCols + `, c.type, c.name, ` + canReadSQL + `
	FROM saved_messages s JOIN messages m ON m.id=s.message_id JOIN conversations c ON c.id=m.conversation_id`

func scanSaved(row pgx.Row) (*savedItem, error) {
	it := &savedItem{Msg: &msgRow{}}
	dest := append([]any{&it.SavedAt, &it.DoneAt, &it.RemindAt, &it.RemindedAt}, it.Msg.scanDest()...)
	dest = append(dest, &it.Type, &it.Name, &it.CanRead)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	return it, nil
}

// savedJSON builds the response items. Content only for messages the owner can still read.
func (s *Server) savedJSON(ctx context.Context, viewer uuid.UUID, items []*savedItem) ([]map[string]any, error) {
	var readable []*msgRow
	for _, it := range items {
		if it.CanRead && it.Msg.DeletedAt == nil {
			readable = append(readable, it.Msg)
		}
	}
	js, err := s.hydrate(ctx, viewer, readable)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]map[string]any, len(js))
	for i, m := range readable {
		byID[m.ID] = js[i]
	}
	out := make([]map[string]any, len(items))
	for i, it := range items {
		j := map[string]any{"message_id": it.Msg.ID, "saved_at": ts(it.SavedAt), "done_at": tsp(it.DoneAt),
			"remind_at": tsp(it.RemindAt), "reminded_at": tsp(it.RemindedAt),
			"message": nil, "conversation": nil, "root_message_id": nil, "unavailable": nil}
		switch {
		case !it.CanRead:
			j["unavailable"] = "no_access" // nothing about the conversation, not even whether the message still exists
		case it.Msg.DeletedAt != nil:
			j["unavailable"] = "deleted"
			j["conversation"] = map[string]any{"id": it.Msg.ConversationID, "type": it.Type, "name": it.Name}
		default:
			j["message"] = byID[it.Msg.ID]
			j["conversation"] = map[string]any{"id": it.Msg.ConversationID, "type": it.Type, "name": it.Name}
			if it.Msg.isThreadReply() {
				j["root_message_id"] = it.Msg.StreamID
			}
		}
		out[i] = j
	}
	return out, nil
}

func (s *Server) hListSaved(w http.ResponseWriter, r *http.Request, p *Principal) error {
	limit, err := queryLimit(r, 30, 100)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	done := false
	switch q.Get("state") {
	case "", "open":
	case "done":
		done = true
	default:
		return httpx.Invalid("state", "state must be open or done")
	}
	args := []any{p.UserID, p.Role != "guest"}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	// newest first: by when it was saved, or by when it was done in the done tab
	col, where := "s.saved_at", " AND s.done_at IS NULL"
	if done {
		col, where = "s.done_at", " AND s.done_at IS NOT NULL"
	}
	if c := q.Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where += " AND (" + col + ", s.message_id::text) < (" + add(cc.T) + "," + add(cc.I) + ")"
	}
	rows, err := s.pool.Query(r.Context(), savedSelect+` WHERE s.user_id=$1`+where+`
		ORDER BY `+col+` DESC, s.message_id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	var items []*savedItem
	for rows.Next() {
		it, err := scanSaved(rows)
		if err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		last := items[limit-1]
		t := last.SavedAt
		if done {
			t = *last.DoneAt
		}
		c := encCursor(map[string]any{"t": t, "i": last.Msg.ID.String()})
		next = &c
	}
	js, err := s.savedJSON(r.Context(), p.UserID, items)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page(js, next, more))
	return nil
}

// hSavedIDs lists the ids of the messages in the "in progress" tab, so clients can label
// the save action, and the reminders among them. It names no conversation and carries no content.
func (s *Server) hSavedIDs(w http.ResponseWriter, r *http.Request, p *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT message_id, remind_at, reminded_at FROM saved_messages
		WHERE user_id=$1 AND done_at IS NULL ORDER BY saved_at DESC LIMIT 5000`, p.UserID)
	if err != nil {
		return err
	}
	ids := []uuid.UUID{}
	reminders := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var at, fired *time.Time
		if err := rows.Scan(&id, &at, &fired); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
		if at != nil {
			reminders = append(reminders, map[string]any{"message_id": id, "remind_at": ts(*at), "reminded_at": tsp(fired)})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"message_ids": ids, "reminders": reminders})
	return nil
}

// maxReminderAhead: how far ahead a reminder may be set.
const maxReminderAhead = 366 * 24 * time.Hour

// parseRemindAt reads an optional remind_at: absent (nil, false), null (nil, true) or a time.
// A time up to a minute in the past (a slow clock) counts as now; earlier is rejected.
func parseRemindAt(raw json.RawMessage) (*time.Time, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	if string(raw) == "null" {
		return nil, true, nil
	}
	var t time.Time
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, false, httpx.Invalid("remind_at", "remind_at must be an RFC 3339 time or null")
	}
	now := time.Now()
	switch {
	case t.Before(now.Add(-time.Minute)):
		return nil, false, httpx.Invalid("remind_at", "remind_at is in the past")
	case t.After(now.Add(maxReminderAhead)):
		return nil, false, httpx.Invalid("remind_at", "remind_at is more than a year ahead")
	case t.Before(now):
		t = now
	}
	return &t, true, nil
}

// loadSaved reads one of the caller's items; ErrNotFound when it is not in their list.
func (s *Server) loadSaved(ctx context.Context, p *Principal, mid uuid.UUID) (*savedItem, error) {
	it, err := scanSaved(s.pool.QueryRow(ctx, savedSelect+` WHERE s.user_id=$1 AND s.message_id=$3`, p.UserID, p.Role != "guest", mid))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return it, err
}

func (s *Server) writeSavedItem(w http.ResponseWriter, ctx context.Context, p *Principal, it *savedItem) error {
	js, err := s.savedJSON(ctx, p.UserID, []*savedItem{it})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"item": js[0]})
	return nil
}

// pushSaved tells all of a user's connections that one of their items changed (it == nil: removed).
func (s *Server) pushSaved(uid, mid uuid.UUID, it *savedItem) {
	d := map[string]any{"message_id": mid, "saved": it != nil, "done": false, "remind_at": nil, "reminded_at": nil}
	if it != nil {
		d["done"], d["remind_at"], d["reminded_at"] = it.DoneAt != nil, tsp(it.RemindAt), tsp(it.RemindedAt)
	}
	s.hub.SendToUsers([]string{uid.String()}, realtime.Encode("saved.updated", d))
}

// hSave adds a message to the list. Saving one that is already there, done or not, moves it
// back to the top of "in progress". An optional body {remind_at} sets a reminder at the same time.
func (s *Server) hSave(w http.ResponseWriter, r *http.Request, p *Principal) error {
	mid, err := pathUUID(r, "message_id")
	if err != nil {
		return err
	}
	var in struct {
		RemindAt json.RawMessage `json:"remind_at"`
	}
	if r.ContentLength != 0 {
		if err := s.decode(w, r, &in); err != nil {
			return err
		}
	}
	remindAt, setRemind, err := parseRemindAt(in.RemindAt)
	if err != nil {
		return err
	}
	m, _, err := s.messageAccess(r.Context(), mid, p)
	if err != nil {
		return err
	}
	if m.DeletedAt != nil {
		return httpx.E(409, "MESSAGE_DELETED", "message was deleted")
	}
	if m.Kind == "system" {
		return httpx.E(409, "MESSAGE_NOT_SAVABLE", "system messages cannot be saved")
	}
	// without remind_at an existing reminder is kept; with it (a time or null) it is replaced
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO saved_messages (user_id, message_id, remind_at) VALUES ($1,$2,$3)
		ON CONFLICT (user_id, message_id) DO UPDATE SET saved_at=now(), done_at=NULL,
		  remind_at = CASE WHEN $4 THEN EXCLUDED.remind_at ELSE saved_messages.remind_at END,
		  reminded_at = CASE WHEN $4 THEN NULL ELSE saved_messages.reminded_at END`, p.UserID, mid, remindAt, setRemind); err != nil {
		return err
	}
	it, err := s.loadSaved(r.Context(), p, mid)
	if err != nil {
		return err
	}
	s.pushSaved(p.UserID, mid, it)
	return s.writeSavedItem(w, r.Context(), p, it)
}

// hPatchSaved marks an item done or not done, and sets, moves or cancels its reminder.
// Done cancels the reminder; a new reminder moves a done item back to "in progress".
// Done and not done work on items whose message the caller can no longer read, so the
// list can still be tidied; a reminder needs read access, like saving.
func (s *Server) hPatchSaved(w http.ResponseWriter, r *http.Request, p *Principal) error {
	mid, err := pathUUID(r, "message_id")
	if err != nil {
		return err
	}
	var in struct {
		Done     *bool           `json:"done"`
		RemindAt json.RawMessage `json:"remind_at"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	remindAt, setRemind, err := parseRemindAt(in.RemindAt)
	if err != nil {
		return err
	}
	if in.Done == nil && !setRemind {
		return httpx.Invalid("done", "done or remind_at is required")
	}
	if in.Done != nil && *in.Done && remindAt != nil {
		return httpx.Invalid("remind_at", "a done item cannot have a reminder")
	}
	cur, err := s.loadSaved(r.Context(), p, mid)
	if err != nil {
		return err
	}
	if remindAt != nil && (!cur.CanRead || cur.Msg.DeletedAt != nil) {
		return httpx.ErrNotFound
	}
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if in.Done != nil {
			if _, err := tx.Exec(r.Context(), `UPDATE saved_messages SET done_at = CASE WHEN $3 THEN COALESCE(done_at, now()) ELSE NULL END,
				remind_at = CASE WHEN $3 THEN NULL ELSE remind_at END, reminded_at = CASE WHEN $3 THEN NULL ELSE reminded_at END
				WHERE user_id=$1 AND message_id=$2`, p.UserID, mid, *in.Done); err != nil {
				return err
			}
		}
		if setRemind {
			if _, err := tx.Exec(r.Context(), `UPDATE saved_messages SET remind_at=$3, reminded_at=NULL,
				done_at = CASE WHEN $3::timestamptz IS NULL THEN done_at ELSE NULL END
				WHERE user_id=$1 AND message_id=$2`, p.UserID, mid, remindAt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	it, err := s.loadSaved(r.Context(), p, mid)
	if err != nil {
		return err
	}
	s.pushSaved(p.UserID, mid, it)
	return s.writeSavedItem(w, r.Context(), p, it)
}

func (s *Server) hUnsave(w http.ResponseWriter, r *http.Request, p *Principal) error {
	mid, err := pathUUID(r, "message_id")
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `DELETE FROM saved_messages WHERE user_id=$1 AND message_id=$2`, p.UserID, mid)
	if err != nil {
		return err
	}
	// 404 rather than 204 when it was not in the list: a request about a message the
	// caller never saved must not behave differently for messages they cannot see
	if tag.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.pushSaved(p.UserID, mid, nil)
	w.WriteHeader(204)
	return nil
}
