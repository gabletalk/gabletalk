package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
)

// validEmoji accepts system emoji sequences. The list of valid emoji is not
// shipped; this structural check accepts
// symbols, ZWJ/variation selectors, skin tones, flags, keycaps and tag
// sequences, and rejects letters, plain digits, spaces and control characters.
func validEmoji(e string) bool {
	if e == "" || len(e) > 64 {
		return false
	}
	runes := []rune(e)
	hasSymbol := false
	for i, r := range runes {
		switch {
		case r == 0x200D, r == 0xFE0F, r == 0x20E3, r >= 0xE0020 && r <= 0xE007F:
		case unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r):
			hasSymbol = true
		case (r >= '0' && r <= '9') || r == '#' || r == '*':
			// keycap base: must be followed by VS16 or the keycap mark
			if i+1 >= len(runes) || (runes[i+1] != 0xFE0F && runes[i+1] != 0x20E3) {
				return false
			}
			hasSymbol = true
		default:
			return false
		}
	}
	return hasSymbol
}

func (s *Server) reactionTarget(r *http.Request, p *Principal) (*msgRow, *convAccess, error) {
	id, err := pathUUID(r, "id")
	if err != nil {
		return nil, nil, err
	}
	return s.messageAccess(r.Context(), id, p)
}

func (s *Server) hAddReaction(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.reaction(w, r, p, true)
}

func (s *Server) hRemoveReaction(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.reaction(w, r, p, false)
}

func (s *Server) reaction(w http.ResponseWriter, r *http.Request, p *Principal, add bool) error {
	m, a, err := s.reactionTarget(r, p)
	if err != nil {
		return err
	}
	emoji, err := url.PathUnescape(strings.TrimSpace(urlParam(r, "emoji")))
	custom, isCustom := customEmojiRef(emoji)
	if err != nil || (!isCustom && !validEmoji(emoji)) {
		return httpx.Invalid("emoji", "emoji is not a valid emoji")
	}
	if err := s.limitHit(w, "send:"+p.UserID.String(), 300, 60e9); err != nil {
		return err
	}
	if add {
		if err := a.requireWrite(); err != nil {
			return err
		}
		if m.DeletedAt != nil {
			return httpx.E(409, "MESSAGE_DELETED", "message was deleted")
		}
		// a custom emoji can be added only while it exists; removing works after it was deleted
		if isCustom {
			ok, err := s.emojiExists(r, custom)
			if err != nil {
				return err
			}
			if !ok {
				return httpx.Invalid("emoji", "there is no custom emoji with this name")
			}
		}
	} else if m.DeletedAt != nil {
		w.WriteHeader(204)
		return nil
	} else if !a.member {
		return httpx.E(403, "NOT_A_MEMBER", "you are not a member of this conversation")
	}
	var ver int64
	var count int
	changed := false
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		var ct int64
		if add {
			var n int
			if err := tx.QueryRow(r.Context(), `SELECT count(DISTINCT emoji) FROM reactions WHERE message_id=$1 AND emoji<>$2`, m.ID, emoji).Scan(&n); err != nil {
				return err
			}
			if n >= 20 {
				return httpx.Invalid("emoji", "too many different reactions on this message")
			}
			c, err := tx.Exec(r.Context(), `INSERT INTO reactions (message_id, user_id, emoji) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, m.ID, p.UserID, emoji)
			if err != nil {
				return err
			}
			ct = c.RowsAffected()
		} else {
			c, err := tx.Exec(r.Context(), `DELETE FROM reactions WHERE message_id=$1 AND user_id=$2 AND emoji=$3`, m.ID, p.UserID, emoji)
			if err != nil {
				return err
			}
			ct = c.RowsAffected()
		}
		if ct == 0 {
			return nil
		}
		changed = true
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM reactions WHERE message_id=$1 AND emoji=$2`, m.ID, emoji).Scan(&count); err != nil {
			return err
		}
		ver, err = bumpMsgEvent(r.Context(), tx, m, "reactions")
		return err
	})
	if err != nil {
		return err
	}
	if changed {
		op := "remove"
		if add {
			op = "add"
		}
		s.pushStreamEvent(r.Context(), m, "reaction.changed", map[string]any{"message_id": m.ID, "conversation_id": m.ConversationID,
			"stream_id": m.StreamID, "event_version": ver, "emoji": emoji, "user_id": p.UserID, "op": op, "count": count})
		mid := m.ID
		s.emitBotEvent(r.Context(), botEvent{Type: "reaction." + map[bool]string{true: "added", false: "removed"}[add], ConvID: m.ConversationID,
			MessageID: &mid, ActorID: &p.UserID, UserID: &p.UserID, Emoji: emoji})
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) hListReactions(w http.ResponseWriter, r *http.Request, p *Principal) error {
	m, _, err := s.reactionTarget(r, p)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	if m.DeletedAt == nil {
		rows, err := s.pool.Query(r.Context(), `SELECT emoji, count(*), (array_agg(user_id ORDER BY created_at))[1:50] FROM reactions WHERE message_id=$1
			GROUP BY emoji ORDER BY min(created_at), emoji`, m.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var emoji string
			var n int
			var users []uuid.UUID
			if err := rows.Scan(&emoji, &n, &users); err != nil {
				return err
			}
			us := make([]map[string]any, len(users))
			for i, u := range users {
				us[i] = map[string]any{"user_id": u}
			}
			items = append(items, map[string]any{"emoji": emoji, "count": n, "users": us})
		}
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

// ---------------------------------------------------------------- sync

// hSyncConversations returns conversations and memberships changed since the client's cursor. Items are
// ordered by max(conversation.change_seq, membership.change_seq); the client
// finishes only when done=true (an empty page does not mean the end).
func (s *Server) hSyncConversations(w http.ResponseWriter, r *http.Request, p *Principal) error {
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
	// After leaving, a membership is reported once (when m.change_seq moves): later changes
	// to the conversation no longer bring it back, so a former member of a private
	// conversation stops learning its name, topic, size or activity.
	rows, err := s.pool.Query(r.Context(), `SELECT `+convCols+`, `+memCols+`,
		CASE WHEN m.left_at IS NULL THEN GREATEST(c.change_seq, m.change_seq) ELSE m.change_seq END AS cs,
		CASE WHEN m.left_at IS NULL THEN (SELECT count(*) FROM (SELECT 1 FROM messages x WHERE x.stream_id=c.id AND x.seq>m.last_read_seq
		     AND x.sender_id IS DISTINCT FROM m.user_id AND x.deleted_at IS NULL LIMIT 100) a) ELSE 0 END,
		CASE WHEN m.left_at IS NULL THEN (SELECT count(*) FROM (SELECT DISTINCT mn.message_id FROM mentions mn JOIN messages mm ON mm.id=mn.message_id
		     WHERE mn.stream_id=c.id AND mn.seq>m.last_read_seq AND (mn.user_id=m.user_id OR mn.kind='channel')
		       AND mn.sender_id IS DISTINCT FROM m.user_id AND mm.deleted_at IS NULL LIMIT 100) b) ELSE 0 END,
		CASE WHEN m.left_at IS NULL THEN (SELECT x.id FROM messages x WHERE x.stream_id=c.id ORDER BY x.seq DESC LIMIT 1) END
		FROM conversation_members m JOIN conversations c ON c.id=m.conversation_id
		WHERE m.user_id=$1 AND ((m.left_at IS NULL AND c.change_seq > $2) OR m.change_seq > $2)
		  AND CASE WHEN m.left_at IS NULL THEN GREATEST(c.change_seq, m.change_seq) ELSE m.change_seq END <= $4
		ORDER BY cs LIMIT $3`, p.UserID, cur, limit+1, bound)
	if err != nil {
		return err
	}
	type item struct {
		c    convRow
		m    memberRow
		cs   int64
		last *uuid.UUID
	}
	var its []*item
	for rows.Next() {
		it := &item{}
		dest := append(it.c.scanDest(), it.m.scanDest()...)
		dest = append(dest, &it.cs, &it.m.Unread, &it.m.MentionCount, &it.last)
		if err := rows.Scan(dest...); err != nil {
			rows.Close()
			return err
		}
		its = append(its, it)
	}
	rows.Close()
	done := len(its) <= limit
	if !done {
		its = its[:limit]
	}
	next := cur
	if len(its) > 0 {
		next = its[len(its)-1].cs
	}
	var lastRows []*msgRow
	idx := map[uuid.UUID]int{}
	var lastIDs []uuid.UUID
	for _, it := range its {
		if it.last != nil {
			lastIDs = append(lastIDs, *it.last)
		}
	}
	if len(lastIDs) > 0 {
		ms, err := s.queryMsgs(r.Context(), "m.id = ANY($1)", "ASC", len(lastIDs), lastIDs)
		if err != nil {
			return err
		}
		lastRows = ms
	}
	js, err := s.hydrate(r.Context(), p.UserID, lastRows)
	if err != nil {
		return err
	}
	for i, m := range lastRows {
		idx[m.ID] = i
	}
	items := make([]map[string]any, 0, len(its))
	for _, it := range its {
		var cj map[string]any
		if it.m.LeftAt != nil && it.c.Type != "public_channel" {
			cj = leftConvJSON(&it.c)
		} else if cj, err = s.convJSON(r.Context(), s.pool, &it.c); err != nil {
			return err
		}
		var lm any
		if it.last != nil {
			if i, ok := idx[*it.last]; ok {
				lm = js[i]
			}
		}
		items = append(items, map[string]any{"conversation": cj, "membership": it.m.json(), "last_message": lm, "change_seq": it.cs})
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items, "next_cursor": next, "done": done})
	return nil
}

// leftConvJSON is what a former member of a non-public conversation gets in sync:
// the id and type to drop it by, and nothing about its current state.
func leftConvJSON(c *convRow) map[string]any {
	return map[string]any{"id": c.ID, "type": c.Type, "name": nil, "topic": "", "description": "",
		"is_default": false, "archived_at": nil, "member_count": 0, "created_by": nil, "created_at": ts(c.CreatedAt),
		"last_seq": 0, "event_version": 0, "change_seq": 0, "last_message_at": nil, "retention_through_seq": 0}
}

// syncBound is the highest change_seq an incremental sync may return now: below every
// number a transaction still open holds (migration 0019). Read it before the rows: a change
// above it may yet be joined by an earlier number committing later, so it waits for the
// next sync instead of moving the cursor past that number.
func (s *Server) syncBound(ctx context.Context) (int64, error) {
	var b int64
	err := s.pool.QueryRow(ctx, `SELECT change_seq_sync_bound()`).Scan(&b)
	return b, err
}

var _ = context.Background
