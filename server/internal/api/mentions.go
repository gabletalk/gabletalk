package api

import (
	"net/http"
	"time"

	"server/internal/httpx"
)

// hMyMentions handles GET /me/mentions: messages that mention the caller,
// newest first, in the same item shape as GET /search/messages.
//
// A message counts when it names the caller (@user, or @here expanded to the
// caller at send time) or uses @channel in a conversation the caller is a
// member of. The caller's own messages never count.
func (s *Server) hMyMentions(w http.ResponseWriter, r *http.Request, p *Principal) error {
	limit, err := queryLimit(r, 30, 100)
	if err != nil {
		return err
	}
	args := []any{p.UserID}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	cursor := ""
	if c := r.URL.Query().Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		cursor = " AND (m.created_at, m.id::text) < (" + add(cc.T) + "," + add(cc.I) + ")"
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+msgCols+`, c.type, c.name
		FROM messages m JOIN conversations c ON c.id = m.conversation_id
		WHERE m.deleted_at IS NULL
		  AND m.sender_id IS DISTINCT FROM $1
		  AND m.conversation_id IN (SELECT conversation_id FROM conversation_members WHERE user_id=$1 AND left_at IS NULL)
		  AND m.id IN (SELECT message_id FROM mentions WHERE user_id=$1 OR kind='channel')`+cursor+`
		ORDER BY m.created_at DESC, m.id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	var ms []*msgRow
	var types []string
	var names []*string
	for rows.Next() {
		m := &msgRow{}
		var t string
		var n *string
		if err := rows.Scan(append(m.scanDest(), &t, &n)...); err != nil {
			rows.Close()
			return err
		}
		ms, types, names = append(ms, m), append(types, t), append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	more := len(ms) > limit
	var next *string
	if more {
		ms = ms[:limit]
		c := encCursor(map[string]any{"t": ms[limit-1].CreatedAt, "i": ms[limit-1].ID.String()})
		next = &c
	}
	js, err := s.hydrate(r.Context(), p.UserID, ms)
	if err != nil {
		return err
	}
	items := make([]map[string]any, len(ms))
	for i, m := range ms {
		it := map[string]any{"message": js[i], "conversation": map[string]any{"id": m.ConversationID, "type": types[i], "name": names[i]}, "root_message_id": nil}
		if m.isThreadReply() {
			it["root_message_id"] = m.StreamID
		}
		items[i] = it
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}
