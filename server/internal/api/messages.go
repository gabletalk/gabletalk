package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
	"server/internal/realtime"
)

const maxBodyRunes = 20000

type msgRow struct {
	ID             uuid.UUID
	ConversationID uuid.UUID
	StreamID       uuid.UUID
	Seq            int64
	SenderID       *uuid.UUID
	SenderKind     string
	IntegrationID  *uuid.UUID
	ClientMsgNo    *string
	Kind           string
	Body           string
	Meta           []byte
	BroadcastOf    *uuid.UUID
	EditedAt       *time.Time
	DeletedAt      *time.Time
	CreatedAt      time.Time
}

const msgCols = `m.id, m.conversation_id, m.stream_id, m.seq, m.sender_id, m.sender_kind, m.integration_id, m.client_msg_no, m.kind,
	m.body, m.meta, m.broadcast_of, m.edited_at, m.deleted_at, m.created_at`

func (m *msgRow) scanDest() []any {
	return []any{&m.ID, &m.ConversationID, &m.StreamID, &m.Seq, &m.SenderID, &m.SenderKind, &m.IntegrationID, &m.ClientMsgNo, &m.Kind,
		&m.Body, &m.Meta, &m.BroadcastOf, &m.EditedAt, &m.DeletedAt, &m.CreatedAt}
}

func (m *msgRow) isThreadReply() bool { return m.StreamID != m.ConversationID }

func (s *Server) getMessage(ctx context.Context, q querier, id uuid.UUID) (*msgRow, error) {
	m := &msgRow{}
	err := q.QueryRow(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.id=$1`, id).Scan(m.scanDest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return m, err
}

// hydrate turns rows into API Message objects with batched lookups.
// viewer may be uuid.Nil (realtime broadcasts), in which case per-viewer fields are neutral.
func (s *Server) hydrate(ctx context.Context, viewer uuid.UUID, rows []*msgRow) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(rows))
	var integ []uuid.UUID
	for _, m := range rows {
		ids = append(ids, m.ID)
		if m.IntegrationID != nil {
			integ = append(integ, *m.IntegrationID)
		}
	}
	files := map[uuid.UUID][]map[string]any{}
	fr, err := s.pool.Query(ctx, `SELECT mf.message_id, f.id, f.name, f.mime, f.size_bytes, f.width, f.height, (f.thumb_key IS NOT NULL)
		FROM message_files mf JOIN files f ON f.id=mf.file_id WHERE mf.message_id = ANY($1) ORDER BY mf.message_id, mf.position`, ids)
	if err != nil {
		return nil, err
	}
	for fr.Next() {
		var mid, fid uuid.UUID
		var name, mime string
		var size int64
		var w, h *int
		var thumb bool
		if err := fr.Scan(&mid, &fid, &name, &mime, &size, &w, &h, &thumb); err != nil {
			fr.Close()
			return nil, err
		}
		files[mid] = append(files[mid], map[string]any{"id": fid, "name": name, "mime": mime, "size_bytes": size, "width": w, "height": h, "has_thumb": thumb})
	}
	fr.Close()

	type mn struct {
		users         []uuid.UUID
		channel, here bool
	}
	mentions := map[uuid.UUID]*mn{}
	mr, err := s.pool.Query(ctx, `SELECT message_id, kind, user_id FROM mentions WHERE message_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	for mr.Next() {
		var mid uuid.UUID
		var kind string
		var uid *uuid.UUID
		if err := mr.Scan(&mid, &kind, &uid); err != nil {
			mr.Close()
			return nil, err
		}
		x := mentions[mid]
		if x == nil {
			x = &mn{}
			mentions[mid] = x
		}
		switch kind {
		case "user":
			x.users = append(x.users, *uid)
		case "channel":
			x.channel = true
		case "here":
			x.here = true
		}
	}
	mr.Close()

	reactions := map[uuid.UUID][]map[string]any{}
	rr, err := s.pool.Query(ctx, `SELECT message_id, emoji, count(*), bool_or(user_id=$2) FROM reactions WHERE message_id = ANY($1)
		GROUP BY message_id, emoji ORDER BY message_id, min(created_at), emoji`, ids, viewer)
	if err != nil {
		return nil, err
	}
	for rr.Next() {
		var mid uuid.UUID
		var emoji string
		var n int
		var me bool
		if err := rr.Scan(&mid, &emoji, &n, &me); err != nil {
			rr.Close()
			return nil, err
		}
		reactions[mid] = append(reactions[mid], map[string]any{"emoji": emoji, "count": n, "me": me})
	}
	rr.Close()

	threads := map[uuid.UUID]map[string]any{}
	tr, err := s.pool.Query(ctx, `SELECT t.root_message_id, t.reply_count, t.last_reply_at,
		ARRAY(SELECT sender_id FROM (SELECT sender_id, max(seq) ms FROM messages WHERE stream_id=t.root_message_id AND sender_id IS NOT NULL AND deleted_at IS NULL
		      GROUP BY sender_id ORDER BY ms DESC LIMIT 3) x),
		COALESCE((SELECT following FROM thread_members tm WHERE tm.root_message_id=t.root_message_id AND tm.user_id=$2), false)
		FROM threads t WHERE t.root_message_id = ANY($1)`, ids, viewer)
	if err != nil {
		return nil, err
	}
	for tr.Next() {
		var root uuid.UUID
		var cnt int
		var last *time.Time
		var parts []uuid.UUID
		var following bool
		if err := tr.Scan(&root, &cnt, &last, &parts, &following); err != nil {
			tr.Close()
			return nil, err
		}
		if parts == nil {
			parts = []uuid.UUID{}
		}
		threads[root] = map[string]any{"reply_count": cnt, "last_reply_at": tsp(last), "participant_ids": parts, "following": following}
	}
	tr.Close()

	pinned := map[uuid.UUID]bool{}
	pr, err := s.pool.Query(ctx, `SELECT message_id FROM pins WHERE message_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	for pr.Next() {
		var id uuid.UUID
		if err := pr.Scan(&id); err != nil {
			pr.Close()
			return nil, err
		}
		pinned[id] = true
	}
	pr.Close()

	integrations := map[uuid.UUID]map[string]any{}
	if len(integ) > 0 {
		ir, err := s.pool.Query(ctx, `SELECT id, display_name, avatar_file_id FROM incoming_webhooks WHERE id = ANY($1)`, integ)
		if err != nil {
			return nil, err
		}
		for ir.Next() {
			var id uuid.UUID
			var dn string
			var av *uuid.UUID
			if err := ir.Scan(&id, &dn, &av); err != nil {
				ir.Close()
				return nil, err
			}
			integrations[id] = map[string]any{"id": id, "display_name": dn, "avatar_file_id": av}
		}
		ir.Close()
	}

	for _, m := range rows {
		deleted := m.DeletedAt != nil
		meta := map[string]any{}
		_ = json.Unmarshal(m.Meta, &meta)
		if deleted {
			delete(meta, "forward") // cleared on delete; never show a snapshot of a deleted message
			delete(meta, "link_previews")
		}
		j := map[string]any{"id": m.ID, "conversation_id": m.ConversationID, "stream_id": m.StreamID, "seq": m.Seq, "kind": m.Kind,
			"sender_id": m.SenderID, "sender_kind": m.SenderKind, "body": m.Body, "meta": meta, "broadcast_of": m.BroadcastOf,
			"pinned": pinned[m.ID], "edited_at": tsp(m.EditedAt), "deleted_at": tsp(m.DeletedAt), "created_at": ts(m.CreatedAt),
			"files": []any{}, "reactions": []any{}, "mentions": map[string]any{"user_ids": []uuid.UUID{}, "channel": false, "here": false},
			"thread": nil}
		if m.SenderKind == "integration" && m.IntegrationID != nil {
			j["integration"] = integrations[*m.IntegrationID]
		}
		if m.ClientMsgNo != nil && m.SenderID != nil && *m.SenderID == viewer {
			j["client_msg_no"] = *m.ClientMsgNo
		}
		if !deleted {
			if f := files[m.ID]; f != nil {
				j["files"] = f
			}
			if rc := reactions[m.ID]; rc != nil {
				j["reactions"] = rc
			}
			if x := mentions[m.ID]; x != nil {
				us := x.users
				if us == nil {
					us = []uuid.UUID{}
				}
				j["mentions"] = map[string]any{"user_ids": us, "channel": x.channel, "here": x.here}
			}
		}
		if t := threads[m.ID]; t != nil {
			j["thread"] = t
		}
		out = append(out, j)
	}
	return out, nil
}

func (s *Server) hydrateOne(ctx context.Context, viewer uuid.UUID, m *msgRow) (map[string]any, error) {
	r, err := s.hydrate(ctx, viewer, []*msgRow{m})
	if err != nil {
		return nil, err
	}
	return r[0], nil
}

// ---------------------------------------------------------------- mentions

var mentionRe = regexp.MustCompile(`\[[^\]]*\]\(mention:(user:([0-9a-fA-F-]{36})|channel|here)\)`)

type parsedMentions struct {
	users         []uuid.UUID
	channel, here bool
}

func parseMentions(body string) parsedMentions {
	var pm parsedMentions
	seen := map[uuid.UUID]bool{}
	for _, m := range mentionRe.FindAllStringSubmatch(body, -1) {
		switch m[1] {
		case "channel":
			pm.channel = true
		case "here":
			pm.here = true
		default:
			if id, err := uuid.Parse(m[2]); err == nil && !seen[id] {
				seen[id] = true
				pm.users = append(pm.users, id)
			}
		}
	}
	return pm
}

// ---------------------------------------------------------------- sending

type sendIn struct {
	Conv              *convRow
	Root              *msgRow // non-nil for thread replies
	SenderUser        *uuid.UUID
	Integration       *uuid.UUID
	SenderRole        string // user role
	SenderManager     bool
	ClientMsgNo       string
	Body              string
	FileIDs           []uuid.UUID
	AlsoToChannel     bool
	ConfirmMentionAll bool
	ParseMentions     bool // false for webhook messages (no @channel/@here/user parsing)
	// forwarding: the snapshot stored in meta.forward, the original's id and the
	// attachments to copy (new rows sharing the stored objects, in this order)
	Forward   map[string]any
	ForwardOf *uuid.UUID
	CopyFiles []uuid.UUID
	// System makes a kind='system' message without a sender (postSystemMessage); Meta is
	// stored in messages.meta. No mentions, notifications or bot events.
	System bool
	Meta   map[string]any
	// Via marks a message sent by an AI app on the sender's behalf: meta.via = {kind, name}.
	Via string
}

type sendOut struct {
	Msg        *msgRow
	Broadcast  *msgRow
	Replay     bool
	SummaryVer int64 // the parent conversation's event_version of this reply's thread_summary
}

func (in *sendIn) senderKey() uuid.UUID {
	if in.SenderUser != nil {
		return *in.SenderUser
	}
	return *in.Integration
}

func validateBody(body string, hasFiles bool) error {
	n := len([]rune(body))
	if n > maxBodyRunes {
		return httpx.E(413, "BODY_TOO_LARGE", "message body is too long")
	}
	if n == 0 && !hasFiles {
		return httpx.Invalid("body", "body must not be empty")
	}
	return nil
}

// sendMessage stores a message under the stream's next seq. The row lock taken by the
// seq UPDATE serialises writers of one stream; the unique index on
// (sender, client_msg_no) makes retries idempotent.
func (s *Server) sendMessage(ctx context.Context, in sendIn) (*sendOut, error) {
	if err := validateBody(in.Body, len(in.FileIDs) > 0 || in.Forward != nil); err != nil {
		return nil, err
	}
	meta := []byte("{}")
	if in.System {
		in.ParseMentions = false
		b, err := json.Marshal(in.Meta)
		if err != nil {
			return nil, err
		}
		meta = b
	} else if in.Forward != nil {
		b, err := json.Marshal(map[string]any{"forward": in.Forward})
		if err != nil {
			return nil, err
		}
		meta = b
	} else if in.Via != "" {
		b, err := json.Marshal(map[string]any{"via": map[string]any{"kind": "ai_app", "name": in.Via}})
		if err != nil {
			return nil, err
		}
		meta = b
	}
	if in.ClientMsgNo == "" || len(in.ClientMsgNo) > 64 {
		return nil, httpx.Invalid("client_msg_no", "client_msg_no is required (max 64 characters)")
	}
	c := in.Conv
	var pm parsedMentions
	if in.ParseMentions {
		pm = parseMentions(in.Body)
		if !c.isChannel() {
			pm.channel, pm.here = false, false
		}
		if pm.channel || pm.here {
			st := s.Settings(ctx)
			ok := false
			switch st.MentionAllScope {
			case "everyone":
				ok = true
			case "managers":
				ok = in.SenderManager || in.SenderRole == "admin" || in.SenderRole == "owner"
			case "admins":
				ok = in.SenderRole == "admin" || in.SenderRole == "owner"
			}
			if in.SenderRole == "guest" {
				ok = false // guests never notify a whole channel
			}
			if !ok {
				return nil, httpx.E(403, "MENTION_ALL_FORBIDDEN", "you cannot mention everyone in this workspace")
			}
			if c.MemberCount > st.MentionConfirmThreshold && !in.ConfirmMentionAll {
				return nil, httpx.E(409, "MENTION_CONFIRM_REQUIRED", "confirm_mention_all is required for large channels")
			}
		}
	}
	// only active members can be mentioned; others stay plain text
	if len(pm.users) > 0 {
		var valid []uuid.UUID
		rows, err := s.pool.Query(ctx, `SELECT user_id FROM conversation_members WHERE conversation_id=$1 AND left_at IS NULL AND user_id = ANY($2)`, c.ID, pm.users)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			valid = append(valid, id)
		}
		rows.Close()
		pm.users = valid
	}
	var hereUsers []uuid.UUID
	if pm.here {
		for _, id := range s.memberIDs(ctx, c.ID) {
			u, _ := uuid.Parse(id)
			if (in.SenderUser == nil || u != *in.SenderUser) && s.hub.IsOnline(id) {
				hereUsers = append(hereUsers, u)
			}
		}
	}

	existing := func(q querier) (*sendOut, error) {
		if in.System {
			return nil, nil // no sender, so no idempotency key
		}
		m := &msgRow{}
		err := q.QueryRow(ctx, `SELECT `+msgCols+` FROM messages m WHERE COALESCE(m.sender_id, m.integration_id)=$1 AND m.client_msg_no=$2`,
			in.senderKey(), in.ClientMsgNo).Scan(m.scanDest()...)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// the same client_msg_no in another conversation or thread is not a retry of this
		// send: answering with that message would show it to someone who may no longer read it
		want := c.ID
		if in.Root != nil {
			want = in.Root.ID
		}
		if m.StreamID != want {
			return nil, httpx.E(409, "IDEMPOTENCY_CONFLICT", "client_msg_no was already used for a message elsewhere")
		}
		o := &sendOut{Msg: m, Replay: true}
		if b := (&msgRow{}); q.QueryRow(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.broadcast_of=$1`, m.ID).Scan(b.scanDest()...) == nil {
			o.Broadcast = b
		}
		return o, nil
	}
	if o, err := existing(s.pool); err != nil || o != nil {
		return o, err
	}

	var out sendOut
	var threadFollowers []string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		out = sendOut{}
		kind, senderKind := "text", "user"
		if in.Integration != nil {
			senderKind = "integration"
		}
		if in.System {
			kind, senderKind = "system", "system"
		}
		senderID := in.SenderUser
		// Locks are taken in the order message, thread, conversation, as in deleteLocks.
		// A forward holds its original until it commits: a concurrent delete of the original
		// then waits for it and clears the new forward too, or wins and the forward is refused.
		if in.ForwardOf != nil {
			var live bool
			if err := tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM messages WHERE id=$1 FOR SHARE`, *in.ForwardOf).Scan(&live); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return httpx.E(409, "MESSAGE_DELETED", "the original message was deleted")
				}
				return err
			}
			if !live {
				return httpx.E(409, "MESSAGE_DELETED", "the original message was deleted")
			}
		}
		// allocate seq under a row lock
		var seq int64
		streamID := c.ID
		if in.Root != nil {
			streamID = in.Root.ID
			if _, err := tx.Exec(ctx, `INSERT INTO threads (root_message_id, conversation_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, in.Root.ID, c.ID); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `UPDATE threads SET last_seq=last_seq+1, reply_count=reply_count+1, last_reply_at=now(), change_seq=next_change_seq()
				WHERE root_message_id=$1 RETURNING last_seq`, in.Root.ID).Scan(&seq); err != nil {
				return err
			}
			// checked under the lock, as for top-level messages: the conversation may have
			// been archived since the caller's access check (the summary bump below updates
			// this row anyway, so FOR UPDATE adds no waiting)
			var archived bool
			if err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM conversations WHERE id=$1 FOR UPDATE`, c.ID).Scan(&archived); err != nil {
				return err
			}
			if archived {
				return httpx.E(409, "CONVERSATION_ARCHIVED", "conversation is archived")
			}
		} else {
			err := tx.QueryRow(ctx, `UPDATE conversations SET last_seq=last_seq+1, change_seq=next_change_seq(), last_message_at=now(), updated_at=now()
				WHERE id=$1 AND archived_at IS NULL RETURNING last_seq`, c.ID).Scan(&seq)
			if errors.Is(err, pgx.ErrNoRows) {
				return httpx.E(409, "CONVERSATION_ARCHIVED", "conversation is archived")
			}
			if err != nil {
				return err
			}
		}
		m := &msgRow{ID: newID(), ConversationID: c.ID, StreamID: streamID, Seq: seq, SenderID: senderID, SenderKind: senderKind,
			IntegrationID: in.Integration, ClientMsgNo: &in.ClientMsgNo, Kind: kind, Body: in.Body, Meta: meta}
		err := tx.QueryRow(ctx, `INSERT INTO messages (id, conversation_id, stream_id, seq, sender_id, sender_kind, integration_id, client_msg_no, kind, body, meta, forward_of)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING created_at`,
			m.ID, c.ID, streamID, seq, senderID, senderKind, in.Integration, in.ClientMsgNo, kind, in.Body, meta, in.ForwardOf).Scan(&m.CreatedAt)
		if err != nil {
			return err
		}
		out.Msg = m
		// mentions
		addMention := func(uid *uuid.UUID, kind string) error {
			_, err := tx.Exec(ctx, `INSERT INTO mentions (message_id, conversation_id, stream_id, seq, sender_id, user_id, kind) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				m.ID, c.ID, streamID, seq, senderID, uid, kind)
			return err
		}
		for i := range pm.users {
			if err := addMention(&pm.users[i], "user"); err != nil {
				return err
			}
		}
		if pm.channel {
			if err := addMention(nil, "channel"); err != nil {
				return err
			}
		}
		for i := range hereUsers {
			if err := addMention(&hereUsers[i], "here"); err != nil {
				return err
			}
		}
		// files
		if len(in.FileIDs) > 0 {
			ct, err := tx.Exec(ctx, `UPDATE files SET status='attached', conversation_id=$3, attached_at=now()
				WHERE id = ANY($1) AND uploader_id=$2 AND status='pending' AND purpose='attachment'`, in.FileIDs, in.SenderUser, c.ID)
			if err != nil {
				return err
			}
			if int(ct.RowsAffected()) != len(in.FileIDs) {
				return httpx.Invalid("file_ids", "every file must be one of your pending uploads")
			}
			for i, f := range in.FileIDs {
				if _, err := tx.Exec(ctx, `INSERT INTO message_files (message_id, file_id, position) VALUES ($1,$2,$3)`, m.ID, f, i); err != nil {
					return err
				}
			}
		}
		if err := copyForwardedFiles(ctx, tx, m.ID, c.ID, in.CopyFiles); err != nil {
			return err
		}
		// sender's membership floats the conversation up; DMs reappear for hidden members
		if in.SenderUser != nil && in.Root == nil {
			if _, err := tx.Exec(ctx, `UPDATE conversation_members SET activated_at=now(), hidden=false, change_seq=next_change_seq()
				WHERE conversation_id=$1 AND user_id=$2`, c.ID, *in.SenderUser); err != nil {
				return err
			}
		}
		if in.Root == nil && (c.Type == "dm" || c.Type == "group_dm") {
			if _, err := tx.Exec(ctx, `UPDATE conversation_members SET hidden=false, activated_at=now(), change_seq=next_change_seq()
				WHERE conversation_id=$1 AND hidden`, c.ID); err != nil {
				return err
			}
		}
		if in.Root != nil {
			// thread membership: sender participates; root author and mentioned users follow
			follow := func(uid uuid.UUID, participated bool) error {
				_, err := tx.Exec(ctx, `INSERT INTO thread_members (root_message_id, user_id, following, participated) VALUES ($1,$2,true,$3)
					ON CONFLICT (root_message_id, user_id) DO UPDATE SET following = true, participated = thread_members.participated OR $3,
					change_seq = next_change_seq() WHERE $3 AND (NOT thread_members.following OR NOT thread_members.participated)`, in.Root.ID, uid, participated)
				return err
			}
			if in.SenderUser != nil {
				if err := follow(*in.SenderUser, true); err != nil {
					return err
				}
			}
			auto := append([]uuid.UUID{}, pm.users...)
			if in.Root.SenderID != nil {
				auto = append(auto, *in.Root.SenderID)
			}
			for _, u := range auto {
				if in.SenderUser != nil && u == *in.SenderUser {
					continue
				}
				if _, err := tx.Exec(ctx, `INSERT INTO thread_members (root_message_id, user_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, in.Root.ID, u); err != nil {
					return err
				}
			}
			// parent conversation: thread summary changed
			if out.SummaryVer, err = s.bumpEvent(ctx, tx, c.ID, false, in.Root.ID, "thread_summary"); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT user_id::text FROM thread_members WHERE root_message_id=$1 AND following`, in.Root.ID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				threadFollowers = append(threadFollowers, id)
			}
			rows.Close()
			if in.AlsoToChannel {
				var cseq int64
				if err := tx.QueryRow(ctx, `UPDATE conversations SET last_seq=last_seq+1, change_seq=next_change_seq(), last_message_at=now(), updated_at=now()
					WHERE id=$1 RETURNING last_seq`, c.ID).Scan(&cseq); err != nil {
					return err
				}
				bm := &msgRow{ID: newID(), ConversationID: c.ID, StreamID: c.ID, Seq: cseq, SenderID: senderID, SenderKind: senderKind,
					IntegrationID: in.Integration, Kind: "text", Body: in.Body, Meta: []byte(`{"thread_root_id":"` + in.Root.ID.String() + `"}`), BroadcastOf: &m.ID}
				if err := tx.QueryRow(ctx, `INSERT INTO messages (id, conversation_id, stream_id, seq, sender_id, sender_kind, integration_id, kind, body, meta, broadcast_of)
					VALUES ($1,$2,$3,$4,$5,$6,$7,'text',$8,$9,$10) RETURNING created_at`, bm.ID, c.ID, c.ID, cseq, senderID, senderKind, in.Integration, in.Body, bm.Meta, m.ID).Scan(&bm.CreatedAt); err != nil {
					return err
				}
				for i, f := range in.FileIDs {
					if _, err := tx.Exec(ctx, `INSERT INTO message_files (message_id, file_id, position) VALUES ($1,$2,$3)`, bm.ID, f, i); err != nil {
						return err
					}
				}
				out.Broadcast = bm
			}
		}
		return nil
	})
	if err != nil {
		if isUnique(err, "messages_idempotency") {
			o, e2 := existing(s.pool)
			if e2 != nil {
				return nil, e2
			}
			if o != nil {
				return o, nil
			}
		}
		return nil, err
	}
	s.afterSend(ctx, in, &out, pm, hereUsers, threadFollowers)
	s.queueLinkPreviews(ctx, out.Msg)
	s.queueLinkPreviews(ctx, out.Broadcast)
	return &out, nil
}

// postSystemMessage adds a system message to a conversation (e.g. "Call ended", written by
// the calls module). body is the English fallback text clients show when they do not know
// meta; meta says what happened.
//
//nolint:unused // extension API: unused in a build without modules (the community edition)
func (s *Server) postSystemMessage(ctx context.Context, convID uuid.UUID, body string, meta map[string]any) (*msgRow, error) {
	c, err := s.getConv(ctx, s.pool, convID)
	if err != nil {
		return nil, err
	}
	out, err := s.sendMessage(ctx, sendIn{Conv: c, System: true, Meta: meta, Body: body, ClientMsgNo: "sys-" + newID().String()})
	if err != nil {
		return nil, err
	}
	return out.Msg, nil
}

// afterSend pushes realtime events and notifications (best effort, after commit).
func (s *Server) afterSend(ctx context.Context, in sendIn, out *sendOut, pm parsedMentions, here []uuid.UUID, threadFollowers []string) {
	ctx = context.WithoutCancel(ctx)
	c := in.Conv
	members := s.memberIDs(ctx, c.ID)
	msg, err := s.hydrateOne(ctx, uuid.Nil, out.Msg)
	if err != nil {
		return
	}
	// the sender's copy carries client_msg_no (hydrate adds it for the sender as viewer)
	var senderFrame func(extra map[string]any) []byte
	if in.SenderUser != nil {
		if mine, err := s.hydrateOne(ctx, *in.SenderUser, out.Msg); err == nil {
			senderFrame = func(extra map[string]any) []byte {
				d := map[string]any{"message": mine}
				for k, v := range extra {
					d[k] = v
				}
				return realtime.Encode("message.created", d)
			}
		}
	}
	created := func(extra map[string]any) ([]byte, []byte) {
		d := map[string]any{"message": msg}
		for k, v := range extra {
			d[k] = v
		}
		var sf []byte
		if senderFrame != nil {
			sf = senderFrame(extra)
		}
		return realtime.Encode("message.created", d), sf
	}
	if in.Root != nil {
		f, sf := created(map[string]any{"thread_root_id": in.Root.ID})
		s.pushSent(ctx, c.ID, threadFollowers, in.Root.ID.String(), f, in.SenderUser, sf)
		s.pushThreadUpdated(ctx, c.ID, in.Root.ID, members, out.SummaryVer)
		if out.Broadcast != nil {
			if bj, err := s.hydrateOne(ctx, uuid.Nil, out.Broadcast); err == nil {
				s.push(ctx, c.ID, members, "", realtime.Encode("message.created", map[string]any{"message": bj}))
			}
		}
	} else {
		f, sf := created(nil)
		s.pushSent(ctx, c.ID, members, "", f, in.SenderUser, sf)
	}
	mentioned := map[uuid.UUID]bool{}
	for _, u := range pm.users {
		mentioned[u] = true
	}
	for _, u := range here {
		mentioned[u] = true
	}
	if in.System {
		return
	}
	s.notifyMessage(ctx, notifyIn{Conv: c, Msg: out.Msg, Root: in.Root, Mentioned: mentioned, Channel: pm.channel, ThreadFollowers: threadFollowers, Members: members})
	s.emitMessageEvents(ctx, out.Msg, pm.users)
}

// pushThreadUpdated sends the thread summary to the parent conversation's members. ev is
// the parent's event_version of the thread_summary event this push reports (bumpEvent's
// result, not the version read now: a later event may have committed in between).
func (s *Server) pushThreadUpdated(ctx context.Context, convID, root uuid.UUID, members []string, ev int64) {
	var cnt int
	var last *time.Time
	var parts []uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT t.reply_count, t.last_reply_at,
		ARRAY(SELECT sender_id FROM (SELECT sender_id, max(seq) ms FROM messages WHERE stream_id=t.root_message_id AND sender_id IS NOT NULL AND deleted_at IS NULL GROUP BY sender_id ORDER BY ms DESC LIMIT 3) x)
		FROM threads t WHERE t.root_message_id=$1`, root).Scan(&cnt, &last, &parts); err != nil {
		return
	}
	if parts == nil {
		parts = []uuid.UUID{}
	}
	s.push(ctx, convID, members, "", realtime.Encode("thread.updated", map[string]any{"conversation_id": convID,
		"root_message_id": root, "reply_count": cnt, "last_reply_at": tsp(last), "participant_ids": parts, "event_version": ev}))
}

// bumpEvent increments the stream's event_version, records the change and
// marks the conversation (and thread) as changed for incremental sync.
func (s *Server) bumpEvent(ctx context.Context, q querier, convID uuid.UUID, isThread bool, messageID uuid.UUID, kind string) (int64, error) {
	return bumpEventTx(ctx, q, convID, isThread, messageID, kind)
}

func bumpEventTx(ctx context.Context, q querier, convID uuid.UUID, isThread bool, messageID uuid.UUID, kind string) (int64, error) {
	var ver int64
	streamID := convID
	if isThread {
		// messageID is the thread root only for summaries; for thread messages the caller passes the stream via threadStream
		return 0, errors.New("use bumpThreadEventTx")
	}
	if err := q.QueryRow(ctx, `UPDATE conversations SET event_version=event_version+1, change_seq=next_change_seq(), updated_at=now()
		WHERE id=$1 RETURNING event_version`, convID).Scan(&ver); err != nil {
		return 0, err
	}
	_, err := q.Exec(ctx, `INSERT INTO message_events (stream_id, version, message_id, kind) VALUES ($1,$2,$3,$4)`, streamID, ver, messageID, kind)
	return ver, err
}

func bumpThreadEventTx(ctx context.Context, q querier, convID, root, messageID uuid.UUID, kind string) (int64, error) {
	var ver int64
	if err := q.QueryRow(ctx, `UPDATE threads SET event_version=event_version+1, change_seq=next_change_seq()
		WHERE root_message_id=$1 RETURNING event_version`, root).Scan(&ver); err != nil {
		return 0, err
	}
	if _, err := q.Exec(ctx, `INSERT INTO message_events (stream_id, version, message_id, kind) VALUES ($1,$2,$3,$4)`, root, ver, messageID, kind); err != nil {
		return 0, err
	}
	return ver, bumpConv(ctx, q, convID)
}

// bumpMsgEvent bumps the event_version of whichever stream the message lives in.
func bumpMsgEvent(ctx context.Context, q querier, m *msgRow, kind string) (int64, error) {
	if m.isThreadReply() {
		return bumpThreadEventTx(ctx, q, m.ConversationID, m.StreamID, m.ID, kind)
	}
	return bumpEventTx(ctx, q, m.ConversationID, false, m.ID, kind)
}

// pushStreamEvent routes an event of a message stream to the right audience.
func (s *Server) pushStreamEvent(ctx context.Context, m *msgRow, typ string, data map[string]any) {
	ctx = context.WithoutCancel(ctx)
	frame := realtime.Encode(typ, data)
	if m.isThreadReply() {
		rows, err := s.pool.Query(ctx, `SELECT user_id::text FROM thread_members WHERE root_message_id=$1 AND following`, m.StreamID)
		if err != nil {
			return
		}
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		s.push(ctx, m.ConversationID, ids, m.StreamID.String(), frame)
		return
	}
	s.push(ctx, m.ConversationID, s.memberIDs(ctx, m.ConversationID), "", frame)
}

// ---------------------------------------------------------------- handlers

func (s *Server) hSendMessage(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		ClientMsgNo       string      `json:"client_msg_no"`
		Body              string      `json:"body"`
		FileIDs           []uuid.UUID `json:"file_ids"`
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
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if err := a.requireWrite(); err != nil {
		return err
	}
	out, err := s.sendMessage(r.Context(), sendIn{Conv: a.conv, SenderUser: &p.UserID, SenderRole: p.Role, SenderManager: a.isManager(),
		ClientMsgNo: in.ClientMsgNo, Body: in.Body, FileIDs: in.FileIDs, ConfirmMentionAll: in.ConfirmMentionAll, ParseMentions: true, Via: p.Via})
	if err != nil {
		return err
	}
	msg, err := s.hydrateOne(r.Context(), p.UserID, out.Msg)
	if err != nil {
		return err
	}
	var last, ev int64
	_ = s.pool.QueryRow(r.Context(), `SELECT last_seq, event_version FROM conversations WHERE id=$1`, id).Scan(&last, &ev)
	st := 201
	if out.Replay {
		st = 200
		w.Header().Set("Idempotent-Replay", "true")
	}
	httpx.WriteJSON(w, st, map[string]any{"message": msg, "stream": map[string]any{"last_seq": last, "event_version": ev}})
	return nil
}

// messageAccess loads a message and the caller's access to its conversation.
func (s *Server) messageAccess(ctx context.Context, id uuid.UUID, p *Principal) (*msgRow, *convAccess, error) {
	m, err := s.getMessage(ctx, s.pool, id)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.access(ctx, s.pool, m.ConversationID, p)
	if err != nil {
		return nil, nil, err
	}
	return m, a, nil
}

func (s *Server) hGetMessage(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	m, _, err := s.messageAccess(r.Context(), id, p)
	if err != nil {
		return err
	}
	j, err := s.hydrateOne(r.Context(), p.UserID, m)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"message": j})
	return nil
}

func withinWindow(created time.Time, window *int) bool {
	return window == nil || time.Since(created) <= time.Duration(*window)*time.Second
}

func (s *Server) hEditMessage(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := httpx.Decode(w, r, &in, 256<<10); err != nil {
		return err
	}
	if err := s.limitHit(w, "send:"+p.UserID.String(), 300, time.Minute); err != nil {
		return err
	}
	m, a, err := s.messageAccess(r.Context(), id, p)
	if err != nil {
		return err
	}
	if m.SenderID == nil || *m.SenderID != p.UserID || m.SenderKind != "user" {
		if !a.member {
			return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
		}
		return httpx.ErrForbidden
	}
	if err := a.requireWrite(); err != nil {
		return err
	}
	if m.DeletedAt != nil {
		return httpx.E(409, "MESSAGE_DELETED", "message was deleted")
	}
	if !withinWindow(m.CreatedAt, s.Settings(r.Context()).EditWindowS) {
		return httpx.E(403, "EDIT_WINDOW_EXPIRED", "the edit window has passed")
	}
	var nfiles int
	_ = s.pool.QueryRow(r.Context(), `SELECT count(*) FROM message_files WHERE message_id=$1`, id).Scan(&nfiles)
	if err := validateBody(in.Body, nfiles > 0 || isForward(m.Meta)); err != nil {
		return err
	}
	pm := parseMentions(in.Body)
	var users []uuid.UUID
	if len(pm.users) > 0 {
		rows, err := s.pool.Query(r.Context(), `SELECT user_id FROM conversation_members WHERE conversation_id=$1 AND left_at IS NULL AND user_id = ANY($2)`, m.ConversationID, pm.users)
		if err != nil {
			return err
		}
		for rows.Next() {
			var u uuid.UUID
			if err := rows.Scan(&u); err != nil {
				rows.Close()
				return err
			}
			users = append(users, u)
		}
		rows.Close()
	}
	var ver, bcVer int64
	var bc *msgRow
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE messages SET body=$2, edited_at=now() WHERE id=$1`, id, in.Body); err != nil {
			return err
		}
		// copies of the old text kept by optional modules go with it
		if err := messageContentGone(r.Context(), tx, id); err != nil {
			return err
		}
		if err := dropStaleLinkPreviews(r.Context(), tx, id, m.Meta, in.Body); err != nil {
			return err
		}
		// user mentions follow the new text; channel/here rows (expanded at send time) are kept only while still present
		if _, err := tx.Exec(r.Context(), `DELETE FROM mentions WHERE message_id=$1 AND (kind='user' OR (kind='channel' AND NOT $2) OR (kind='here' AND NOT $3))`, id, pm.channel, pm.here); err != nil {
			return err
		}
		for _, u := range users {
			if _, err := tx.Exec(r.Context(), `INSERT INTO mentions (message_id, conversation_id, stream_id, seq, sender_id, user_id, kind) VALUES ($1,$2,$3,$4,$5,$6,'user')`,
				id, m.ConversationID, m.StreamID, m.Seq, m.SenderID, u); err != nil {
				return err
			}
		}
		var err error
		if ver, err = bumpMsgEvent(r.Context(), tx, m, "edited"); err != nil {
			return err
		}
		// a reply also sent to the channel: the copy there shows the same text
		if bc, err = broadcastCopy(r.Context(), tx, id); err != nil || bc == nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE messages SET body=$2, edited_at=now() WHERE id=$1`, bc.ID, in.Body); err != nil {
			return err
		}
		if err := messageContentGone(r.Context(), tx, bc.ID); err != nil {
			return err
		}
		if err := dropStaleLinkPreviews(r.Context(), tx, bc.ID, bc.Meta, in.Body); err != nil {
			return err
		}
		bcVer, err = bumpMsgEvent(r.Context(), tx, bc, "edited")
		return err
	})
	if err != nil {
		return err
	}
	if nm, err := s.getMessage(r.Context(), s.pool, id); err == nil {
		s.queueLinkPreviews(r.Context(), nm)
		s.emitBotEvent(r.Context(), botEvent{Type: "message.updated", ConvID: nm.ConversationID, MessageID: &id, ActorID: &p.UserID})
	}
	if bc != nil {
		if nb, err := s.getMessage(r.Context(), s.pool, bc.ID); err == nil {
			s.queueLinkPreviews(r.Context(), nb)
			s.pushUpdated(r.Context(), nb, bcVer)
		}
	}
	return s.respondUpdated(w, r, p, id, ver)
}

// broadcastCopy locks and returns the live channel copy of a thread reply sent with
// also_to_channel, or nil.
func broadcastCopy(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*msgRow, error) {
	m := &msgRow{}
	err := tx.QueryRow(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.broadcast_of=$1 AND m.deleted_at IS NULL FOR UPDATE`, id).Scan(m.scanDest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return m, err
}

// respondUpdated re-reads a message, pushes message.updated and writes the response.
// ver is the event_version the change got in its transaction.
func (s *Server) respondUpdated(w http.ResponseWriter, r *http.Request, p *Principal, id uuid.UUID, ver int64) error {
	m, err := s.getMessage(r.Context(), s.pool, id)
	if err != nil {
		return err
	}
	s.pushUpdated(r.Context(), m, ver)
	j, err := s.hydrateOne(r.Context(), p.UserID, m)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"message": j})
	return nil
}

// pushUpdated sends message.updated with the event_version the change got in its
// transaction (never the stream's version read afterwards: a later event may have
// committed in between, and a client would then skip that one).
func (s *Server) pushUpdated(ctx context.Context, m *msgRow, ver int64) {
	if bj, err := s.hydrateOne(ctx, uuid.Nil, m); err == nil {
		s.pushStreamEvent(ctx, m, "message.updated", map[string]any{"message": bj, "stream_id": m.StreamID, "event_version": ver})
	}
}

func (s *Server) hDeleteMessage(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	m, a, err := s.messageAccess(r.Context(), id, p)
	if err != nil {
		return err
	}
	own := m.SenderID != nil && *m.SenderID == p.UserID
	adminDelete := false
	switch {
	case own:
		if err := a.requireWrite(); err != nil {
			return err
		}
		if !withinWindow(m.CreatedAt, s.Settings(r.Context()).DeleteWindowS) {
			return httpx.E(403, "EDIT_WINDOW_EXPIRED", "the delete window has passed")
		}
	case p.IsAdmin() && a.conv.Type == "public_channel":
		adminDelete = true // admins may delete others' messages in public channels only
	case !a.member:
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	default:
		return httpx.ErrForbidden
	}
	if m.DeletedAt != nil {
		w.WriteHeader(204)
		return nil
	}
	var gone []deletedMsg
	var forwards []forwardGone
	var summaryVer int64
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		if live, err := deleteLocks(r.Context(), tx, m); err != nil || !live {
			return err // !live: deleted meanwhile by someone else, nothing to do
		}
		// a reply also sent to the channel takes its copy there with it
		bc, err := broadcastCopy(r.Context(), tx, id)
		if err != nil {
			return err
		}
		for _, x := range []*msgRow{m, bc} {
			if x == nil {
				continue
			}
			ver, fw, err := deleteMessageTx(r.Context(), tx, x)
			if err != nil {
				return err
			}
			gone = append(gone, deletedMsg{x, ver})
			forwards = append(forwards, fw...)
		}
		// a reply less: the thread's count and the root's summary in the conversation follow
		if m.isThreadReply() {
			if _, err := tx.Exec(r.Context(), `UPDATE threads SET reply_count=GREATEST(reply_count-1, 0), change_seq=next_change_seq()
				WHERE root_message_id=$1`, m.StreamID); err != nil {
				return err
			}
			summaryVer, err = bumpEventTx(r.Context(), tx, m.ConversationID, false, m.StreamID, "thread_summary")
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if adminDelete {
		s.auditReq(r, p, "message.admin_delete", "message", id.String(), "ok", map[string]any{"conversation_id": m.ConversationID.String()})
	}
	for _, g := range gone {
		s.pushStreamEvent(r.Context(), g.m, "message.deleted", map[string]any{"message_id": g.m.ID, "conversation_id": g.m.ConversationID,
			"stream_id": g.m.StreamID, "event_version": g.ver, "deleted_at": ts(time.Now())})
	}
	s.pushForwardsUpdated(r.Context(), forwards)
	if summaryVer > 0 {
		s.pushThreadUpdated(r.Context(), m.ConversationID, m.StreamID, s.memberIDs(r.Context(), m.ConversationID), summaryVer)
	}
	s.emitBotEvent(r.Context(), botEvent{Type: "message.deleted", ConvID: m.ConversationID, MessageID: &id, ActorID: &p.UserID})
	w.WriteHeader(204)
	return nil
}

// deleteLocks takes, in the order every writer uses (message, thread, conversations by id),
// the locks deleting m needs: m itself, its thread for a reply, and the conversations of m,
// of its channel copy and of every forward of either. A forward being sent holds m first
// (sendMessage), so the forwards found here are all there will be. Two deletes whose
// messages were forwarded into each other's conversations no longer lock in opposite order.
// It reports false when m was deleted in the meantime.
func deleteLocks(ctx context.Context, tx pgx.Tx, m *msgRow) (bool, error) {
	var live bool
	if err := tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM messages WHERE id=$1 FOR UPDATE`, m.ID).Scan(&live); err != nil || !live {
		return false, err
	}
	if m.isThreadReply() {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE root_message_id=$1 FOR UPDATE`, m.StreamID); err != nil {
			return false, err
		}
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM conversations WHERE id IN (
			SELECT $2::uuid
			UNION SELECT f.conversation_id FROM messages f WHERE f.deleted_at IS NULL
			  AND (f.forward_of=$1 OR f.forward_of IN (SELECT b.id FROM messages b WHERE b.broadcast_of=$1)))
		ORDER BY id FOR UPDATE`, m.ID, m.ConversationID)
	return true, err
}

type deletedMsg struct {
	m   *msgRow
	ver int64
}

// deleteMessageTx soft-deletes one message: its text, attachments, mentions, reactions and
// pin go, and so does every forward's copy of it. It returns the stream's new event_version.
func deleteMessageTx(ctx context.Context, tx pgx.Tx, m *msgRow) (int64, []forwardGone, error) {
	if _, err := tx.Exec(ctx, `UPDATE messages SET body='', deleted_at=now(), meta = meta - 'forward' - 'link_previews' WHERE id=$1`, m.ID); err != nil {
		return 0, nil, err
	}
	for _, q := range []string{`DELETE FROM message_files WHERE message_id=$1`, `DELETE FROM mentions WHERE message_id=$1`,
		`DELETE FROM reactions WHERE message_id=$1`, `DELETE FROM pins WHERE message_id=$1`} {
		if _, err := tx.Exec(ctx, q, m.ID); err != nil {
			return 0, nil, err
		}
	}
	if err := messageContentGone(ctx, tx, m.ID); err != nil {
		return 0, nil, err
	}
	// the message's own stream first, then the forwards' streams (forwardSourceGone)
	ver, err := bumpMsgEvent(ctx, tx, m, "deleted")
	if err != nil {
		return 0, nil, err
	}
	forwards, err := forwardSourceGone(ctx, tx, m.ID)
	return ver, forwards, err
}

// ---- history and events

type seqParams struct {
	before, after, around *int64
	limit                 int
}

func parseSeqParams(r *http.Request) (*seqParams, error) {
	q := r.URL.Query()
	sp := &seqParams{}
	parse := func(name string, min int64) (*int64, error) {
		v := q.Get(name)
		if v == "" {
			return nil, nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < min {
			return nil, httpx.E(400, "INVALID_SEQ_RANGE", name+" is out of range").With("field", name)
		}
		return &n, nil
	}
	var err error
	if sp.before, err = parse("before_seq", 1); err != nil {
		return nil, err
	}
	if sp.after, err = parse("after_seq", 0); err != nil {
		return nil, err
	}
	if sp.around, err = parse("around_seq", 1); err != nil {
		return nil, err
	}
	if sp.around != nil && (sp.before != nil || sp.after != nil) {
		return nil, httpx.E(400, "INVALID_SEQ_RANGE", "around_seq cannot be combined with other seq parameters")
	}
	if sp.before != nil && sp.after != nil && *sp.after >= *sp.before {
		return nil, httpx.E(400, "INVALID_SEQ_RANGE", "after_seq must be smaller than before_seq")
	}
	if sp.limit, err = queryLimit(r, 50, 200); err != nil {
		return nil, err
	}
	return sp, nil
}

func (s *Server) queryMsgs(ctx context.Context, where string, order string, limit int, args ...any) ([]*msgRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+msgCols+` FROM messages m WHERE `+where+` ORDER BY m.seq `+order+` LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*msgRow
	for rows.Next() {
		m := &msgRow{}
		if err := rows.Scan(m.scanDest()...); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func reverse(a []*msgRow) {
	for i, j := 0, len(a)-1; i < j; i, j = i+1, j-1 {
		a[i], a[j] = a[j], a[i]
	}
}

// history serves GET .../messages for a conversation stream or a thread stream.
// Paging uses a limit+1 look-ahead; an empty page never signals the end by itself.
// floor is the stream's retention_through_seq: messages at or below it are never returned.
func (s *Server) history(w http.ResponseWriter, r *http.Request, p *Principal, streamID uuid.UUID, lastSeq, eventVersion, floor int64) error {
	sp, err := parseSeqParams(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	var items []*msgRow
	resp := map[string]any{}
	base := "m.stream_id=$1 AND m.seq > " + strconv.FormatInt(floor, 10)
	switch {
	case sp.around != nil:
		half := max(sp.limit/2, 1)
		before, err := s.queryMsgs(ctx, base+" AND m.seq <= $2", "DESC", half+1, streamID, *sp.around)
		if err != nil {
			return err
		}
		after, err := s.queryMsgs(ctx, base+" AND m.seq > $2", "ASC", half+1, streamID, *sp.around)
		if err != nil {
			return err
		}
		resp["has_more_before"], resp["has_more_after"] = len(before) > half, len(after) > half
		if len(before) > half {
			before = before[:half]
		}
		if len(after) > half {
			after = after[:half]
		}
		reverse(before)
		items = append(before, after...)
	case sp.after != nil && sp.before != nil:
		items, err = s.queryMsgs(ctx, base+" AND m.seq > $2 AND m.seq < $3", "ASC", sp.limit+1, streamID, *sp.after, *sp.before)
	case sp.after != nil:
		items, err = s.queryMsgs(ctx, base+" AND m.seq > $2", "ASC", sp.limit+1, streamID, *sp.after)
	case sp.before != nil:
		items, err = s.queryMsgs(ctx, base+" AND m.seq < $2", "DESC", sp.limit+1, streamID, *sp.before)
	default:
		items, err = s.queryMsgs(ctx, base, "DESC", sp.limit+1, streamID)
	}
	if err != nil {
		return err
	}
	if sp.around == nil {
		more := len(items) > sp.limit
		if more {
			items = items[:sp.limit]
		}
		if sp.after == nil { // descending queries (latest page / before_seq) are returned ascending

			reverse(items)
		}
		resp["has_more"] = more
	}
	js, err := s.hydrate(ctx, p.UserID, items)
	if err != nil {
		return err
	}
	resp["items"] = js
	resp["stream"] = map[string]any{"last_seq": lastSeq, "event_version": eventVersion, "retention_through_seq": floor}
	httpx.WriteJSON(w, 200, resp)
	return nil
}

// events serves GET .../events: changes since after_version merged per message.
func (s *Server) events(w http.ResponseWriter, r *http.Request, p *Principal, streamID uuid.UUID, lastSeq, evVersion, floor int64) error {
	after, err := strconv.ParseInt(r.URL.Query().Get("after_version"), 10, 64)
	if err != nil || after < 0 {
		return httpx.Invalid("after_version", "after_version is required and must be >= 0")
	}
	limit, err := queryLimit(r, 100, 200)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT message_id, max(version) v, array_agg(DISTINCT kind) FROM message_events
		WHERE stream_id=$1 AND version > $2 AND version <= $3 GROUP BY message_id ORDER BY v LIMIT $4`, streamID, after, evVersion, limit+1)
	if err != nil {
		return err
	}
	type ev struct {
		id    uuid.UUID
		v     int64
		kinds []string
	}
	var evs []ev
	for rows.Next() {
		var e ev
		if err := rows.Scan(&e.id, &e.v, &e.kinds); err != nil {
			rows.Close()
			return err
		}
		evs = append(evs, e)
	}
	rows.Close()
	done := len(evs) <= limit
	if !done {
		evs = evs[:limit]
	}
	next := after
	if len(evs) > 0 {
		next = evs[len(evs)-1].v
	}
	if done {
		next = max(evVersion, after)
	}
	ids := make([]uuid.UUID, len(evs))
	for i, e := range evs {
		ids[i] = e.id
	}
	byID := map[uuid.UUID]*msgRow{}
	if len(ids) > 0 {
		ms, err := s.queryMsgs(r.Context(), "m.id = ANY($1)", "ASC", len(ids), ids)
		if err != nil {
			return err
		}
		for _, m := range ms {
			byID[m.ID] = m
		}
	}
	var list []*msgRow
	var kept []ev
	for _, e := range evs {
		// below the retention floor: an emptied thread root the client has already dropped
		if m := byID[e.id]; m != nil && m.Seq > floor {
			list = append(list, m)
			kept = append(kept, e)
		}
	}
	js, err := s.hydrate(r.Context(), p.UserID, list)
	if err != nil {
		return err
	}
	items := make([]map[string]any, 0, len(kept))
	for i, e := range kept {
		items = append(items, map[string]any{"message_id": e.id, "version": e.v, "kinds": e.kinds, "message": js[i]})
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items, "next_version": next, "done": done,
		"stream": map[string]any{"last_seq": lastSeq, "event_version": evVersion, "retention_through_seq": floor}})
	return nil
}

func (s *Server) hConvMessages(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	return s.history(w, r, p, id, a.conv.LastSeq, a.conv.EventVersion, a.conv.RetentionThroughSeq)
}

func (s *Server) hConvEvents(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	return s.events(w, r, p, id, a.conv.LastSeq, a.conv.EventVersion, a.conv.RetentionThroughSeq)
}

// ---- pins

func (s *Server) hListPins(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.access(r.Context(), s.pool, id, p); err != nil {
		return err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+msgCols+`, pn.pinned_by, pn.pinned_at FROM pins pn JOIN messages m ON m.id=pn.message_id
		WHERE pn.conversation_id=$1 AND m.deleted_at IS NULL ORDER BY pn.pinned_at DESC LIMIT 200`, id)
	if err != nil {
		return err
	}
	var ms []*msgRow
	var by []uuid.UUID
	var at []time.Time
	for rows.Next() {
		m := &msgRow{}
		var b uuid.UUID
		var t time.Time
		if err := rows.Scan(append(m.scanDest(), &b, &t)...); err != nil {
			rows.Close()
			return err
		}
		ms, by, at = append(ms, m), append(by, b), append(at, t)
	}
	rows.Close()
	js, err := s.hydrate(r.Context(), p.UserID, ms)
	if err != nil {
		return err
	}
	for i := range js {
		js[i]["pinned_by"], js[i]["pinned_at"] = by[i], ts(at[i])
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": js})
	return nil
}

func (s *Server) setPin(w http.ResponseWriter, r *http.Request, p *Principal, pin bool) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	mid, err := pathUUID(r, "message_id")
	if err != nil {
		return err
	}
	a, err := s.access(r.Context(), s.pool, id, p)
	if err != nil {
		return err
	}
	if err := a.requireWrite(); err != nil {
		return err
	}
	if err := a.requireNotGuest(); err != nil {
		return err
	}
	m, err := s.getMessage(r.Context(), s.pool, mid)
	if err != nil || m.ConversationID != id {
		return httpx.ErrNotFound
	}
	if m.DeletedAt != nil {
		if pin {
			return httpx.E(409, "MESSAGE_DELETED", "message was deleted")
		}
		w.WriteHeader(204)
		return nil
	}
	changed := false
	var ver int64
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		var ct int64
		if pin {
			c, err := tx.Exec(r.Context(), `INSERT INTO pins (conversation_id, message_id, pinned_by) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, id, mid, p.UserID)
			if err != nil {
				return err
			}
			ct = c.RowsAffected()
		} else {
			c, err := tx.Exec(r.Context(), `DELETE FROM pins WHERE conversation_id=$1 AND message_id=$2`, id, mid)
			if err != nil {
				return err
			}
			ct = c.RowsAffected()
		}
		if ct == 0 {
			return nil
		}
		changed = true
		kind := "unpinned"
		if pin {
			kind = "pinned"
		}
		var err error
		ver, err = bumpMsgEvent(r.Context(), tx, m, kind)
		return err
	})
	if err != nil {
		return err
	}
	if changed {
		s.pushUpdated(r.Context(), m, ver)
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) hPin(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.setPin(w, r, p, true)
}
func (s *Server) hUnpin(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.setPin(w, r, p, false)
}
