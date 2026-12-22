package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
)

// visibleSQL is the permission filter used by every search: conversations the
// user belongs to plus public channels (not for guests). Admins get nothing extra.
const visibleSQL = `(SELECT conversation_id FROM conversation_members WHERE user_id=$1 AND left_at IS NULL
	UNION SELECT id FROM conversations WHERE type='public_channel' AND $2::boolean)`

// errQueryTooShort answers a search term searchTermLongEnough refuses.
var errQueryTooShort = httpx.E(400, "QUERY_TOO_SHORT", "search term must be at least 2 characters, or 1 Chinese, Japanese or Korean character")

// searchTermLongEnough reports whether a trimmed search term is long enough: 2 characters, or a single
// Chinese, Japanese or Korean character, which is a word on its own in those languages.
func searchTermLongEnough(term string) bool {
	rs := []rune(term)
	if len(rs) >= 2 {
		return true
	}
	return len(rs) == 1 && unicode.In(rs[0], unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func (s *Server) hSearchMessages(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if err := s.limitHit(w, "search:"+p.UserID.String(), 120, time.Minute); err != nil {
		return err
	}
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("q"))
	if !searchTermLongEnough(term) {
		return errQueryTooShort
	}
	limit, err := queryLimit(r, 30, 100)
	if err != nil {
		return err
	}
	ms, types, names, err := s.searchMessages(r.Context(), p, term, q, limit)
	if err != nil {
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

// searchMessages returns up to limit+1 matching messages the user can see, newest first,
// with each message's conversation type and name.
func (s *Server) searchMessages(ctx context.Context, p *Principal, term string, q url.Values, limit int) ([]*msgRow, []string, []*string, error) {
	args := []any{p.UserID, p.Role != "guest", term, "%" + likeEscape(term) + "%"}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := []string{`m.conversation_id IN ` + visibleSQL, `m.deleted_at IS NULL`, `m.kind='text'`,
		`(m.body_tsv @@ plainto_tsquery('simple', $3) OR m.body ILIKE $4)`}
	if in := q["in"]; len(in) > 0 {
		var ids []uuid.UUID
		for _, x := range in {
			id, err := uuid.Parse(x)
			if err != nil {
				return nil, nil, nil, httpx.Invalid("in", "in must be a conversation id")
			}
			ids = append(ids, id)
		}
		where = append(where, "m.conversation_id = ANY("+add(ids)+")")
	}
	if f := q.Get("from"); f != "" {
		id, err := uuid.Parse(f)
		if err != nil {
			return nil, nil, nil, httpx.Invalid("from", "from must be a user id")
		}
		where = append(where, "m.sender_id = "+add(id))
	}
	for name, op := range map[string]string{"created_after": ">", "created_before": "<"} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return nil, nil, nil, httpx.Invalid(name, name+" must be RFC 3339")
			}
			where = append(where, "m.created_at "+op+" "+add(t))
		}
	}
	if q.Get("has_file") == "true" {
		where = append(where, "EXISTS (SELECT 1 FROM message_files mf WHERE mf.message_id=m.id)")
	}
	if c := q.Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return nil, nil, nil, err
		}
		where = append(where, "(m.created_at, m.id::text) < ("+add(cc.T)+","+add(cc.I)+")")
	}
	// QueryExecModeDescribeExec runs this as an unnamed statement, so PostgreSQL always plans it with
	// the actual term. A cached prepared statement may switch to a generic plan after five runs when
	// the planner's cost estimate favours it; the generic plan walks messages by created_at instead of
	// using the text indexes, so rare or missing terms scan the whole table (about 1 s on 1M messages,
	// measured with tools/search-poc). TestSearchScale checks this against the PoC database.
	rows, err := s.pool.Query(ctx, `SELECT `+msgCols+`, c.type, c.name FROM messages m JOIN conversations c ON c.id=m.conversation_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY m.created_at DESC, m.id::text DESC LIMIT `+add(limit+1), append([]any{pgx.QueryExecModeDescribeExec}, args...)...)
	if err != nil {
		return nil, nil, nil, err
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
			return nil, nil, nil, err
		}
		ms, types, names = append(ms, m), append(types, t), append(names, n)
	}
	rows.Close()
	return ms, types, names, rows.Err()
}

func (s *Server) hSearchFiles(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if err := s.limitHit(w, "search:"+p.UserID.String(), 120, time.Minute); err != nil {
		return err
	}
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("q"))
	if !searchTermLongEnough(term) {
		return errQueryTooShort
	}
	limit, err := queryLimit(r, 30, 100)
	if err != nil {
		return err
	}
	args := []any{p.UserID, p.Role != "guest", "%" + likeEscape(term) + "%"}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := []string{`f.conversation_id IN ` + visibleSQL, `f.status='attached'`, `f.purpose='attachment'`, `f.name ILIKE $3`}
	if in := q["in"]; len(in) > 0 {
		var ids []uuid.UUID
		for _, x := range in {
			id, err := uuid.Parse(x)
			if err != nil {
				return httpx.Invalid("in", "in must be a conversation id")
			}
			ids = append(ids, id)
		}
		where = append(where, "f.conversation_id = ANY("+add(ids)+")")
	}
	if c := q.Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where = append(where, "(f.created_at, f.id::text) < ("+add(cc.T)+","+add(cc.I)+")")
	}
	rows, err := s.pool.Query(r.Context(), `SELECT f.id, f.name, f.mime, f.size_bytes, f.width, f.height, (f.thumb_key IS NOT NULL), mf.message_id, f.created_at, c.id, c.type, c.name
		FROM files f JOIN message_files mf ON mf.file_id=f.id JOIN messages m ON m.id=mf.message_id AND m.deleted_at IS NULL
		JOIN conversations c ON c.id=f.conversation_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY f.created_at DESC, f.id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var times []time.Time
	var ids []string
	for rows.Next() {
		var fid, mid, cid uuid.UUID
		var name, mm, ct string
		var cn *string
		var size int64
		var wd, ht *int
		var thumb bool
		var at time.Time
		if err := rows.Scan(&fid, &name, &mm, &size, &wd, &ht, &thumb, &mid, &at, &cid, &ct, &cn); err != nil {
			return err
		}
		items = append(items, map[string]any{
			"file":         map[string]any{"id": fid, "name": name, "mime": mm, "size_bytes": size, "width": wd, "height": ht, "has_thumb": thumb},
			"message_id":   mid,
			"conversation": map[string]any{"id": cid, "type": ct, "name": cn}})
		times, ids = append(times, at), append(ids, fid.String())
	}
	if items == nil {
		items = []map[string]any{}
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		c := encCursor(map[string]any{"t": times[limit-1], "i": ids[limit-1]})
		next = &c
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func (s *Server) hSearchQuick(w http.ResponseWriter, r *http.Request, p *Principal) error {
	term := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, err := queryLimit(r, 10, 50)
	if err != nil {
		return err
	}
	if term == "" {
		httpx.WriteJSON(w, 200, map[string]any{"conversations": []any{}, "users": []any{}})
		return nil
	}
	like := "%" + likeEscape(term) + "%"
	convs := []map[string]any{}
	rows, err := s.pool.Query(r.Context(), `SELECT `+convCols+`, (m.user_id IS NOT NULL AND m.left_at IS NULL)
		FROM conversations c LEFT JOIN conversation_members m ON m.conversation_id=c.id AND m.user_id=$1
		WHERE c.type IN ('public_channel','private_channel') AND c.name ILIKE $2 AND c.archived_at IS NULL
		  AND ((m.user_id IS NOT NULL AND m.left_at IS NULL) OR (c.type='public_channel' AND $3::boolean))
		ORDER BY (m.user_id IS NOT NULL AND m.left_at IS NULL) DESC, c.name LIMIT $4`, p.UserID, like, p.Role != "guest", limit)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c convRow
		var member bool
		if err := rows.Scan(append(c.scanDest(), &member)...); err != nil {
			rows.Close()
			return err
		}
		convs = append(convs, map[string]any{"conversation": convJSONBase(&c), "is_member": member})
	}
	rows.Close()
	// a guest finds only the people they can see (guests.go)
	urows, err := s.pool.Query(r.Context(), userSelect+` WHERE u.status='active' AND (u.display_name ILIKE $1 OR u.email::text ILIKE $2)
		AND (NOT $4 OR `+guestSeesUserSQL("$5::uuid", "u.id")+`) ORDER BY u.display_name LIMIT $3`,
		like, emailPattern(term, p), limit, p.IsGuest(), p.UserID)
	if err != nil {
		return err
	}
	defer urows.Close()
	users := []map[string]any{}
	for urows.Next() {
		u, err := scanUser(urows)
		if err != nil {
			return err
		}
		users = append(users, userJSON(u, p.IsAdmin()))
	}
	httpx.WriteJSON(w, 200, map[string]any{"conversations": convs, "users": users})
	return nil
}
