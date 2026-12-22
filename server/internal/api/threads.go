package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
	"server/internal/realtime"
)

// threadRoot loads a top-level message the caller may read.
func (s *Server) threadRoot(ctx context.Context, r *http.Request, p *Principal) (*msgRow, *convAccess, error) {
	id, err := pathUUID(r, "root_message_id")
	if err != nil {
		return nil, nil, err
	}
	m, a, err := s.messageAccess(ctx, id, p)
	if err != nil {
		return nil, nil, err
	}
	if m.isThreadReply() {
		return nil, nil, httpx.E(400, "THREAD_NESTING_NOT_ALLOWED", "threads cannot be nested")
	}
	return m, a, nil
}

type threadState struct {
	LastSeq, EventVersion int64
	RetentionThroughSeq   int64 // visible floor of the thread stream (retention)
	ReplyCount            int
	LastReplyAt           *time.Time
}

func (s *Server) loadThread(ctx context.Context, root uuid.UUID) (threadState, error) {
	var t threadState
	err := s.pool.QueryRow(ctx, `SELECT last_seq, event_version, reply_count, last_reply_at, retention_through_seq FROM threads WHERE root_message_id=$1`, root).
		Scan(&t.LastSeq, &t.EventVersion, &t.ReplyCount, &t.LastReplyAt, &t.RetentionThroughSeq)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, nil
	}
	return t, err
}

func (t threadState) json() map[string]any {
	return map[string]any{"reply_count": t.ReplyCount, "last_reply_at": tsp(t.LastReplyAt), "last_seq": t.LastSeq, "event_version": t.EventVersion,
		"retention_through_seq": t.RetentionThroughSeq}
}

type threadMem struct {
	Following, Participated bool
	LastReadSeq             int64
	Unread                  int
}

func (m threadMem) json() map[string]any {
	return map[string]any{"following": m.Following, "participated": m.Participated, "last_read_seq": m.LastReadSeq, "unread_count": m.Unread}
}

func (s *Server) loadThreadMem(ctx context.Context, root, uid uuid.UUID) (threadMem, error) {
	var m threadMem
	err := s.pool.QueryRow(ctx, `SELECT following, participated, last_read_seq FROM thread_members WHERE root_message_id=$1 AND user_id=$2`, root, uid).
		Scan(&m.Following, &m.Participated, &m.LastReadSeq)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return m, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM messages WHERE stream_id=$1 AND seq>$3 AND sender_id IS DISTINCT FROM $2 AND deleted_at IS NULL LIMIT 100) x`,
		root, uid, m.LastReadSeq).Scan(&m.Unread)
	return m, err
}

func (s *Server) hThreadReply(w http.ResponseWriter, r *http.Request, p *Principal) error {
	root, a, err := s.threadRoot(r.Context(), r, p)
	if err != nil {
		return err
	}
	var in struct {
		ClientMsgNo       string      `json:"client_msg_no"`
		Body              string      `json:"body"`
		FileIDs           []uuid.UUID `json:"file_ids"`
		AlsoToChannel     bool        `json:"also_to_channel"`
		ConfirmMentionAll bool        `json:"confirm_mention_all"`
	}
	if err := httpx.Decode(w, r, &in, 256<<10); err != nil {
		return err
	}
	if len(in.FileIDs) > 10 {
		return httpx.Invalid("file_ids", "at most 10 files per message")
	}
	if err := s.limitHit(w, "send:"+p.UserID.String(), 300, time.Minute); err != nil {
		return err
	}
	if err := a.requireWrite(); err != nil {
		return err
	}
	if root.DeletedAt != nil {
		return httpx.E(409, "MESSAGE_DELETED", "message was deleted")
	}
	out, err := s.sendMessage(r.Context(), sendIn{Conv: a.conv, Root: root, SenderUser: &p.UserID, SenderRole: p.Role, SenderManager: a.isManager(),
		ClientMsgNo: in.ClientMsgNo, Body: in.Body, FileIDs: in.FileIDs, AlsoToChannel: in.AlsoToChannel, ConfirmMentionAll: in.ConfirmMentionAll, ParseMentions: true,
		Via: p.Via})
	if err != nil {
		return err
	}
	msg, err := s.hydrateOne(r.Context(), p.UserID, out.Msg)
	if err != nil {
		return err
	}
	th, err := s.loadThread(r.Context(), root.ID)
	if err != nil {
		return err
	}
	resp := map[string]any{"message": msg, "thread": th.json()}
	if out.Broadcast != nil {
		if bj, err := s.hydrateOne(r.Context(), p.UserID, out.Broadcast); err == nil {
			resp["broadcast_message"] = bj
		}
	}
	st := 201
	if out.Replay {
		st = 200
		w.Header().Set("Idempotent-Replay", "true")
	}
	httpx.WriteJSON(w, st, resp)
	return nil
}

func (s *Server) hGetThread(w http.ResponseWriter, r *http.Request, p *Principal) error {
	root, _, err := s.threadRoot(r.Context(), r, p)
	if err != nil {
		return err
	}
	rj, err := s.hydrateOne(r.Context(), p.UserID, root)
	if err != nil {
		return err
	}
	th, err := s.loadThread(r.Context(), root.ID)
	if err != nil {
		return err
	}
	tm, err := s.loadThreadMem(r.Context(), root.ID, p.UserID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"root_message": rj, "thread": th.json(), "membership": tm.json()})
	return nil
}

func (s *Server) hThreadMessages(w http.ResponseWriter, r *http.Request, p *Principal) error {
	root, _, err := s.threadRoot(r.Context(), r, p)
	if err != nil {
		return err
	}
	th, err := s.loadThread(r.Context(), root.ID)
	if err != nil {
		return err
	}
	return s.history(w, r, p, root.ID, th.LastSeq, th.EventVersion, th.RetentionThroughSeq)
}

func (s *Server) hThreadEvents(w http.ResponseWriter, r *http.Request, p *Principal) error {
	root, _, err := s.threadRoot(r.Context(), r, p)
	if err != nil {
		return err
	}
	th, err := s.loadThread(r.Context(), root.ID)
	if err != nil {
		return err
	}
	return s.events(w, r, p, root.ID, th.LastSeq, th.EventVersion, th.RetentionThroughSeq)
}

func (s *Server) ensureThread(ctx context.Context, root *msgRow) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO threads (root_message_id, conversation_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, root.ID, root.ConversationID)
	return err
}

func (s *Server) hThreadFollow(w http.ResponseWriter, r *http.Request, p *Principal) error {
	root, _, err := s.threadRoot(r.Context(), r, p)
	if err != nil {
		return err
	}
	var in struct {
		Following *bool `json:"following"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.Following == nil {
		return httpx.Invalid("following", "following is required")
	}
	if err := s.ensureThread(r.Context(), root); err != nil {
		return err
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO thread_members (root_message_id, user_id, following) VALUES ($1,$2,$3)
		ON CONFLICT (root_message_id, user_id) DO UPDATE SET following=$3, change_seq=next_change_seq()`, root.ID, p.UserID, *in.Following); err != nil {
		return err
	}
	tm, err := s.loadThreadMem(r.Context(), root.ID, p.UserID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"membership": tm.json()})
	return nil
}

func (s *Server) hThreadRead(w http.ResponseWriter, r *http.Request, p *Principal) error {
	root, _, err := s.threadRoot(r.Context(), r, p)
	if err != nil {
		return err
	}
	var in struct {
		LastReadSeq *int64 `json:"last_read_seq"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if in.LastReadSeq == nil || *in.LastReadSeq < 0 {
		return httpx.Invalid("last_read_seq", "last_read_seq must be >= 0")
	}
	th, err := s.loadThread(r.Context(), root.ID)
	if err != nil {
		return err
	}
	if err := s.ensureThread(r.Context(), root); err != nil {
		return err
	}
	target := min(*in.LastReadSeq, th.LastSeq)
	// a reader who never joined the thread gets a non-following row to keep the position
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO thread_members (root_message_id, user_id, following) VALUES ($1,$2,false) ON CONFLICT DO NOTHING`, root.ID, p.UserID); err != nil {
		return err
	}
	ct, err := s.pool.Exec(r.Context(), `UPDATE thread_members SET last_read_seq=$3, change_seq=next_change_seq()
		WHERE root_message_id=$1 AND user_id=$2 AND last_read_seq < $3`, root.ID, p.UserID, target)
	if err != nil {
		return err
	}
	tm, err := s.loadThreadMem(r.Context(), root.ID, p.UserID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() > 0 {
		s.hub.SendToUsers([]string{p.UserID.String()}, realtime.Encode("read.updated", map[string]any{"conversation_id": root.ConversationID,
			"thread_root_id": root.ID, "last_read_seq": tm.LastReadSeq, "unread_count": tm.Unread, "mention_count": 0}))
	}
	httpx.WriteJSON(w, 200, map[string]any{"last_read_seq": tm.LastReadSeq, "unread_count": tm.Unread})
	return nil
}

type threadListRow struct {
	Root uuid.UUID
	Conv uuid.UUID
	Th   threadState
	Mem  threadMem
	CS   int64
	Gone bool // sync only: no longer one of my threads (unfollowed, conversation left, no replies left)
}

// listThreads is shared by GET /me/threads and GET /sync/threads.
func (s *Server) listThreads(ctx context.Context, uid uuid.UUID, extraWhere, order string, limit int, args ...any) ([]threadListRow, error) {
	all := append([]any{uid}, args...)
	rows, err := s.pool.Query(ctx, `SELECT t.root_message_id, t.conversation_id, t.last_seq, t.event_version, t.reply_count, t.last_reply_at, t.retention_through_seq,
		tm.following, tm.participated, tm.last_read_seq, GREATEST(t.change_seq, tm.change_seq) AS cs,
		(SELECT count(*) FROM (SELECT 1 FROM messages x WHERE x.stream_id=t.root_message_id AND x.seq>tm.last_read_seq
		   AND x.sender_id IS DISTINCT FROM tm.user_id AND x.deleted_at IS NULL LIMIT 100) q)
		FROM thread_members tm JOIN threads t ON t.root_message_id=tm.root_message_id
		WHERE tm.user_id=$1 AND tm.following AND t.reply_count > 0
		  AND EXISTS (SELECT 1 FROM conversation_members cm WHERE cm.conversation_id=t.conversation_id AND cm.user_id=tm.user_id AND cm.left_at IS NULL)
		  `+extraWhere+` ORDER BY `+order+` LIMIT `+strconv.Itoa(limit), all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []threadListRow
	for rows.Next() {
		var x threadListRow
		if err := rows.Scan(&x.Root, &x.Conv, &x.Th.LastSeq, &x.Th.EventVersion, &x.Th.ReplyCount, &x.Th.LastReplyAt, &x.Th.RetentionThroughSeq,
			&x.Mem.Following, &x.Mem.Participated, &x.Mem.LastReadSeq, &x.CS, &x.Mem.Unread); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Server) threadItems(ctx context.Context, uid uuid.UUID, rows []threadListRow, withCS bool) ([]map[string]any, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, x := range rows {
		ids[i] = x.Root
	}
	byID := map[uuid.UUID]*msgRow{}
	if len(ids) > 0 {
		ms, err := s.queryMsgs(ctx, "m.id = ANY($1)", "ASC", len(ids), ids)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			byID[m.ID] = m
		}
	}
	var list []*msgRow
	var kept []threadListRow
	for _, x := range rows {
		if m := byID[x.Root]; m != nil {
			list, kept = append(list, m), append(kept, x)
		}
	}
	js, err := s.hydrate(ctx, uid, list)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(kept))
	for i, x := range kept {
		root := js[i]
		if x.Gone {
			// a removal record: following=false tells the client to drop the thread; nothing
			// about the thread's current content or activity goes with it
			x.Th, x.Mem = threadState{}, threadMem{}
			root = goneRootJSON(js[i])
		}
		it := map[string]any{"root_message": root, "conversation_id": x.Conv, "thread": x.Th.json(), "membership": x.Mem.json()}
		if withCS {
			it["change_seq"] = x.CS
		}
		items = append(items, it)
	}
	return items, nil
}

func (s *Server) hMyThreads(w http.ResponseWriter, r *http.Request, p *Principal) error {
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	extra := ""
	args := []any{}
	if r.URL.Query().Get("unread_only") == "true" {
		extra += ` AND EXISTS (SELECT 1 FROM messages x WHERE x.stream_id=t.root_message_id AND x.seq>tm.last_read_seq AND x.sender_id IS DISTINCT FROM tm.user_id AND x.deleted_at IS NULL)`
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		args = append(args, cc.T, cc.I)
		extra += ` AND (t.last_reply_at, t.root_message_id::text) < ($2, $3)`
	}
	rows, err := s.listThreads(r.Context(), p.UserID, extra, `t.last_reply_at DESC, t.root_message_id::text DESC`, limit+1, args...)
	if err != nil {
		return err
	}
	more := len(rows) > limit
	var next *string
	if more {
		rows = rows[:limit]
		last := rows[limit-1]
		c := encCursor(map[string]any{"t": last.Th.LastReplyAt, "i": last.Root.String()})
		next = &c
	}
	items, err := s.threadItems(r.Context(), p.UserID, rows, false)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

func parseSyncCursor(r *http.Request) (int64, error) {
	v := r.URL.Query().Get("cursor")
	if v == "" {
		return 0, httpx.E(400, "INVALID_CURSOR", "cursor is required (use 0 for the first request)")
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, httpx.E(400, "INVALID_CURSOR", "invalid cursor")
	}
	return n, nil
}

func (s *Server) hSyncThreads(w http.ResponseWriter, r *http.Request, p *Principal) error {
	cur, err := parseSyncCursor(r)
	if err != nil {
		return err
	}
	limit, err := queryLimit(r, 100, 200)
	if err != nil {
		return err
	}
	bound, err := s.syncBound(r.Context())
	if err != nil {
		return err
	}
	rows, err := s.syncThreadRows(r.Context(), p.UserID, cur, bound, limit+1)
	if err != nil {
		return err
	}
	done := len(rows) <= limit
	if !done {
		rows = rows[:limit]
	}
	next := cur
	if len(rows) > 0 {
		next = rows[len(rows)-1].CS
	}
	items, err := s.threadItems(r.Context(), p.UserID, rows, true)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items, "next_cursor": next, "done": done})
	return nil
}

// syncThreadRows is the page of "my threads" changes after cur (up to bound). Besides my
// threads, it reports once each thread that stopped being one, so that other devices drop
// it: unfollowed (thread_members.change_seq moved), its conversation left (the membership's
// change_seq moved) or its last reply gone. A first sync (cur 0) has nothing to drop.
func (s *Server) syncThreadRows(ctx context.Context, uid uuid.UUID, cur, bound int64, limit int) ([]threadListRow, error) {
	rows, err := s.pool.Query(ctx, `WITH x AS (
		SELECT t.root_message_id, t.conversation_id, t.last_seq, t.event_version, t.reply_count, t.last_reply_at, t.retention_through_seq,
			tm.following, tm.participated, tm.last_read_seq, tm.user_id,
			(tm.following AND t.reply_count > 0 AND cm.left_at IS NULL AND cm.user_id IS NOT NULL) AS live,
			t.change_seq AS t_cs, tm.change_seq AS tm_cs,
			CASE WHEN cm.left_at IS NOT NULL THEN cm.change_seq ELSE 0 END AS left_cs
		FROM thread_members tm JOIN threads t ON t.root_message_id=tm.root_message_id
		LEFT JOIN conversation_members cm ON cm.conversation_id=t.conversation_id AND cm.user_id=tm.user_id
		WHERE tm.user_id=$1), y AS (
		SELECT x.*, CASE WHEN live THEN GREATEST(t_cs, tm_cs)
			ELSE GREATEST(tm_cs, left_cs, CASE WHEN reply_count = 0 THEN t_cs ELSE 0 END) END AS cs FROM x)
		SELECT root_message_id, conversation_id, last_seq, event_version, reply_count, last_reply_at, retention_through_seq,
			following, participated, last_read_seq, cs, NOT live,
			CASE WHEN live THEN (SELECT count(*) FROM (SELECT 1 FROM messages m WHERE m.stream_id=y.root_message_id AND m.seq>y.last_read_seq
			   AND m.sender_id IS DISTINCT FROM y.user_id AND m.deleted_at IS NULL LIMIT 100) q) ELSE 0 END
		FROM y WHERE cs > $2 AND cs <= $3 AND (live OR $2 > 0)
		ORDER BY cs LIMIT $4`, uid, cur, bound, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []threadListRow
	for rows.Next() {
		var x threadListRow
		if err := rows.Scan(&x.Root, &x.Conv, &x.Th.LastSeq, &x.Th.EventVersion, &x.Th.ReplyCount, &x.Th.LastReplyAt, &x.Th.RetentionThroughSeq,
			&x.Mem.Following, &x.Mem.Participated, &x.Mem.LastReadSeq, &x.CS, &x.Gone, &x.Mem.Unread); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// goneRootJSON is the root message of a thread removal record: its ids and stream position
// only, shaped like a deleted message.
func goneRootJSON(m map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"id", "conversation_id", "stream_id", "seq", "sender_id", "sender_kind", "kind", "created_at", "broadcast_of"} {
		out[k] = m[k]
	}
	out["body"], out["meta"], out["files"], out["reactions"], out["pinned"] = "", map[string]any{}, []any{}, []any{}, false
	out["mentions"] = map[string]any{"channel": false, "here": false, "user_ids": []any{}}
	out["edited_at"], out["thread"] = nil, nil
	out["deleted_at"] = m["deleted_at"]
	if out["deleted_at"] == nil {
		out["deleted_at"] = m["created_at"]
	}
	return out
}
