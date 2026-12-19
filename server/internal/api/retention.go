package api

// Message retention.
//
// One workspace policy (default: keep forever) and optional per-channel overrides. Direct
// messages and group DMs always follow the workspace policy: admins cannot see them, so they
// cannot single one out either. Only the owner changes retention.
//
// The sweep deletes expired messages for good and advances each stream's visible floor
// (retention_through_seq): everything at or below it is gone, so clients drop their cached
// copies and the history and event endpoints never return them. A thread root that still has
// newer replies is emptied (like a deleted message) and removed with its last reply.
//
// A change that shortens what is kept is refused until confirmed (the response says how many
// messages and files it will delete) and then waits retentionGrace before it applies, so it can
// be undone. Lengthening applies at once.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/audit"
	"server/internal/httpx"
)

var (
	// retentionGrace is how long a shortened policy waits before the sweep applies it.
	retentionGrace = 24 * time.Hour
	// retentionSweepEvery is how often the sweep runs.
	retentionSweepEvery = time.Hour
	// retentionBatch is how many messages one sweep transaction removes.
	retentionBatch = 500
)

const maxRetentionDays = 36500

// retentionRow is one row of retention_policies.
type retentionRow struct {
	ConvID       *uuid.UUID
	KeepDays     *int
	Inherit      bool
	PrevKeepDays *int
	PrevInherit  bool
	EffectiveAt  time.Time
	UpdatedBy    *uuid.UUID
	UpdatedAt    time.Time
}

// at returns the value in force at t: the new one once effective_at has passed.
func (r *retentionRow) at(t time.Time) (keep *int, inherit bool) {
	if r == nil {
		return nil, false
	}
	if !t.Before(r.EffectiveAt) {
		return r.KeepDays, r.Inherit
	}
	return r.PrevKeepDays, r.PrevInherit
}

func (r *retentionRow) pending(t time.Time) bool { return r != nil && t.Before(r.EffectiveAt) }

type retentionSet struct {
	ws    *retentionRow
	convs map[uuid.UUID]*retentionRow
}

// keepAt resolves the number of days a conversation keeps at t (nil = forever).
func (rs retentionSet) keepAt(convID uuid.UUID, t time.Time) (keep *int, fromConv bool) {
	wsKeep, _ := rs.ws.at(t)
	if r := rs.convs[convID]; r != nil {
		if k, inherit := r.at(t); !inherit {
			return k, true
		}
	}
	return wsKeep, false
}

// shorter reports whether keeping a days keeps less than keeping b days (nil = forever).
func shorter(a, b *int) bool { return a != nil && (b == nil || *a < *b) }

func loadRetention(ctx context.Context, q querier) (retentionSet, error) {
	rs := retentionSet{convs: map[uuid.UUID]*retentionRow{}}
	rows, err := q.Query(ctx, `SELECT conversation_id, keep_days, inherit, prev_keep_days, prev_inherit, effective_at, updated_by, updated_at
		FROM retention_policies`)
	if err != nil {
		return rs, err
	}
	defer rows.Close()
	for rows.Next() {
		r := &retentionRow{}
		if err := rows.Scan(&r.ConvID, &r.KeepDays, &r.Inherit, &r.PrevKeepDays, &r.PrevInherit, &r.EffectiveAt, &r.UpdatedBy, &r.UpdatedAt); err != nil {
			return rs, err
		}
		if r.ConvID == nil {
			rs.ws = r
		} else {
			rs.convs[*r.ConvID] = r
		}
	}
	return rs, rows.Err()
}

func dbNow(ctx context.Context, q querier) (time.Time, error) {
	var t time.Time
	err := q.QueryRow(ctx, `SELECT now()`).Scan(&t)
	return t, err
}

// ---------------------------------------------------------------- what members see

// conversationRetention is the "retention" object of GET /conversations/{id}: how long this
// conversation keeps messages, and a shorter value that is about to apply, if any.
func (s *Server) conversationRetention(ctx context.Context, c *convRow) (map[string]any, error) {
	rs, err := loadRetention(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	now, err := dbNow(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	keep, fromConv := rs.keepAt(c.ID, now)
	out := map[string]any{"keep_days": keep, "source": map[bool]string{true: "conversation", false: "workspace"}[fromConv], "upcoming": nil}
	// a pending change of either the workspace or this channel's policy
	var at *time.Time
	for _, r := range []*retentionRow{rs.ws, rs.convs[c.ID]} {
		if r.pending(now) && (at == nil || r.EffectiveAt.After(*at)) {
			e := r.EffectiveAt
			at = &e
		}
	}
	if at != nil {
		next, _ := rs.keepAt(c.ID, *at)
		if shorter(next, keep) {
			out["upcoming"] = map[string]any{"keep_days": next, "effective_at": ts(*at)}
		}
	}
	return out, nil
}

// workspaceRetentionDays is the workspace policy in force now (nil = keep forever).
func (s *Server) workspaceRetentionDays(ctx context.Context) *int {
	rs, err := loadRetention(ctx, s.pool)
	if err != nil {
		return nil
	}
	now, err := dbNow(ctx, s.pool)
	if err != nil {
		return nil
	}
	k, _ := rs.ws.at(now)
	return k
}

// ---------------------------------------------------------------- admin API (owner only)

func retentionJSON(r *retentionRow, now time.Time, conv bool) map[string]any {
	if r == nil {
		out := map[string]any{"keep_days": nil, "effective_at": nil, "pending": false, "previous": nil, "updated_by": nil, "updated_at": nil}
		if conv {
			out["inherit"] = true
		}
		return out
	}
	out := map[string]any{"keep_days": r.KeepDays, "effective_at": ts(r.EffectiveAt), "pending": r.pending(now), "previous": nil,
		"updated_by": r.UpdatedBy, "updated_at": ts(r.UpdatedAt)}
	if conv {
		out["inherit"] = r.Inherit
	}
	if r.pending(now) {
		prev := map[string]any{"keep_days": r.PrevKeepDays}
		if conv {
			prev["inherit"] = r.PrevInherit
		}
		out["previous"] = prev
	}
	return out
}

func (s *Server) hGetRetention(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	ctx := r.Context()
	rs, err := loadRetention(ctx, s.pool)
	if err != nil {
		return err
	}
	now, err := dbNow(ctx, s.pool)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.type, c.name FROM retention_policies rp JOIN conversations c ON c.id=rp.conversation_id
		ORDER BY c.name, c.id::text`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var typ string
		var name *string
		if err := rows.Scan(&id, &typ, &name); err != nil {
			return err
		}
		pol := rs.convs[id]
		if pol.Inherit && !pol.pending(now) {
			continue // back on the workspace policy; the sweep removes the row
		}
		items = append(items, map[string]any{"conversation": map[string]any{"id": id, "type": typ, "name": name}, "policy": retentionJSON(pol, now, true)})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"workspace": retentionJSON(rs.ws, now, false), "conversations": items,
		"grace_s": int(retentionGrace.Seconds()), "max_days": maxRetentionDays})
	return nil
}

// decodeKeepDays reads {"keep_days": N|null, "confirm": bool}; keep_days is required.
func decodeKeepDays(w http.ResponseWriter, r *http.Request) (*int, bool, error) {
	var in struct {
		KeepDays json.RawMessage `json:"keep_days"`
		Confirm  bool            `json:"confirm"`
	}
	if err := httpx.Decode(w, r, &in, 4<<10); err != nil {
		return nil, false, err
	}
	if len(in.KeepDays) == 0 {
		return nil, false, httpx.Invalid("keep_days", "keep_days is required (null keeps messages forever)")
	}
	var k *int
	if err := json.Unmarshal(in.KeepDays, &k); err != nil || (k != nil && (*k < 1 || *k > maxRetentionDays)) {
		return nil, false, httpx.Invalid("keep_days", "keep_days must be null or a whole number of days from 1 to "+strconv.Itoa(maxRetentionDays))
	}
	return k, in.Confirm, nil
}

func (s *Server) hPutRetention(w http.ResponseWriter, r *http.Request, p *Principal) error {
	k, confirm, err := decodeKeepDays(w, r)
	if err != nil {
		return err
	}
	return s.setRetention(w, r, p, nil, k, false, confirm)
}

// retentionChannel loads a channel for a per-conversation policy: DMs and group DMs follow the workspace.
func (s *Server) retentionChannel(r *http.Request) (*convRow, error) {
	id, err := pathUUID(r, "id")
	if err != nil {
		return nil, err
	}
	c, err := s.getConv(r.Context(), s.pool, id)
	if err != nil {
		return nil, err
	}
	if !c.isChannel() {
		return nil, httpx.E(400, "RETENTION_CHANNELS_ONLY", "direct messages and group DMs follow the workspace policy")
	}
	return c, nil
}

func (s *Server) hPutConvRetention(w http.ResponseWriter, r *http.Request, p *Principal) error {
	c, err := s.retentionChannel(r)
	if err != nil {
		return err
	}
	k, confirm, err := decodeKeepDays(w, r)
	if err != nil {
		return err
	}
	return s.setRetention(w, r, p, &c.ID, k, false, confirm)
}

// hDeleteConvRetention puts a channel back on the workspace policy (?confirm=true when that keeps less).
func (s *Server) hDeleteConvRetention(w http.ResponseWriter, r *http.Request, p *Principal) error {
	c, err := s.retentionChannel(r)
	if err != nil {
		return err
	}
	return s.setRetention(w, r, p, &c.ID, nil, true, r.URL.Query().Get("confirm") == "true")
}

func (s *Server) setRetention(w http.ResponseWriter, r *http.Request, p *Principal, convID *uuid.UUID, keep *int, inherit, confirm bool) error {
	ctx := r.Context()
	var out *retentionRow
	var now time.Time
	var old map[string]any
	var preview map[string]any
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('retention'))`); err != nil {
			return err
		}
		rs, err := loadRetention(ctx, tx)
		if err != nil {
			return err
		}
		if now, err = dbNow(ctx, tx); err != nil {
			return err
		}
		var cur *retentionRow
		var curKeep, newKeep *int
		if convID == nil {
			cur = rs.ws
			curKeep, _ = cur.at(now)
			newKeep = keep
		} else {
			cur = rs.convs[*convID]
			curKeep, _ = rs.keepAt(*convID, now)
			newKeep = keep
			if inherit {
				newKeep, _ = rs.ws.at(now)
			}
		}
		old = retentionJSON(cur, now, convID != nil)
		row := &retentionRow{ConvID: convID, KeepDays: keep, Inherit: inherit, EffectiveAt: now, UpdatedBy: &p.UserID, UpdatedAt: now}
		if shorter(newKeep, curKeep) {
			row.EffectiveAt = now.Add(retentionGrace)
			if !confirm {
				preview, err = s.retentionPreview(ctx, tx, rs, convID, newKeep, row.EffectiveAt)
				if err != nil {
					return err
				}
				return errRetentionConfirm
			}
			// until effective_at, whatever applies now keeps applying
			if cur != nil {
				row.PrevKeepDays, row.PrevInherit = cur.at(now)
			} else {
				row.PrevInherit = convID != nil
			}
		} else {
			row.PrevKeepDays, row.PrevInherit = keep, inherit
		}
		if convID == nil {
			_, err = tx.Exec(ctx, `INSERT INTO retention_policies (conversation_id, keep_days, inherit, prev_keep_days, prev_inherit, effective_at, updated_by, updated_at)
				VALUES (NULL,$1,false,$2,false,$3,$4,$5)
				ON CONFLICT ((true)) WHERE conversation_id IS NULL DO UPDATE SET keep_days=EXCLUDED.keep_days, prev_keep_days=EXCLUDED.prev_keep_days,
				  effective_at=EXCLUDED.effective_at, updated_by=EXCLUDED.updated_by, updated_at=EXCLUDED.updated_at`,
				row.KeepDays, row.PrevKeepDays, row.EffectiveAt, p.UserID, now)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO retention_policies (conversation_id, keep_days, inherit, prev_keep_days, prev_inherit, effective_at, updated_by, updated_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
				ON CONFLICT (conversation_id) DO UPDATE SET keep_days=EXCLUDED.keep_days, inherit=EXCLUDED.inherit, prev_keep_days=EXCLUDED.prev_keep_days,
				  prev_inherit=EXCLUDED.prev_inherit, effective_at=EXCLUDED.effective_at, updated_by=EXCLUDED.updated_by, updated_at=EXCLUDED.updated_at`,
				*convID, row.KeepDays, row.Inherit, row.PrevKeepDays, row.PrevInherit, row.EffectiveAt, p.UserID, now)
		}
		out = row
		return err
	})
	target, targetID := "workspace", ""
	if convID != nil {
		target, targetID = "conversation", convID.String()
	}
	if errors.Is(err, errRetentionConfirm) {
		e := httpx.E(409, "RETENTION_CONFIRM_REQUIRED", "this change deletes messages; send it again with confirm")
		for k, v := range preview {
			e = e.With(k, v)
		}
		return e
	}
	if err != nil {
		return err
	}
	pol := retentionJSON(out, now, convID != nil)
	s.auditReq(r, p, "retention.update", target, targetID, "ok", map[string]any{"old": old, "new": pol})
	if convID != nil {
		s.pushConversationUpdated(ctx, *convID)
	}
	httpx.WriteJSON(w, 200, map[string]any{"policy": pol})
	return nil
}

var errRetentionConfirm = errors.New("retention change needs confirmation")

// retentionPreview counts what the sweep will delete once a shortened policy applies at effective.
func (s *Server) retentionPreview(ctx context.Context, q querier, rs retentionSet, convID *uuid.UUID, keep *int, effective time.Time) (map[string]any, error) {
	cutoff := effective.Add(-time.Duration(*keep) * 24 * time.Hour)
	where, arg := "m.conversation_id = $2", any(nil)
	if convID != nil {
		arg = *convID
	} else { // the workspace policy covers every conversation without its own value at that time
		var own []uuid.UUID
		for id := range rs.convs {
			if _, fromConv := rs.keepAt(id, effective); fromConv {
				own = append(own, id)
			}
		}
		where, arg = "NOT (m.conversation_id = ANY($2))", own
		if own == nil {
			arg = []uuid.UUID{}
		}
	}
	var msgs, files int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM messages m WHERE m.created_at < $1 AND `+where, cutoff, arg).Scan(&msgs); err != nil {
		return nil, err
	}
	if err := q.QueryRow(ctx, `SELECT count(DISTINCT mf.file_id) FROM message_files mf JOIN messages m ON m.id=mf.message_id
		WHERE m.created_at < $1 AND `+where, cutoff, arg).Scan(&files); err != nil {
		return nil, err
	}
	return map[string]any{"messages": msgs, "files": files, "keep_days": *keep, "effective_at": ts(effective)}, nil
}

// ---------------------------------------------------------------- the sweep

// runRetention runs the sweep every retentionSweepEvery until ctx is cancelled.
func (s *Server) runRetention(ctx context.Context) {
	t := time.NewTicker(retentionSweepEvery)
	defer t.Stop()
	for {
		if _, err := s.RetentionSweep(ctx); err != nil && ctx.Err() == nil {
			slog.Error("retention sweep failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RetentionStats counts what one sweep removed.
type RetentionStats struct {
	Conversations int // conversations where something was removed
	Messages      int // messages deleted
	Emptied       int // thread roots emptied because newer replies remain
	Files         int // attachments deleted
}

// RetentionSweep applies the retention policies once. Only one sweep runs at a time.
func (s *Server) RetentionSweep(ctx context.Context) (RetentionStats, error) {
	var total RetentionStats
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return total, err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('retention-sweep'))`).Scan(&locked); err != nil || !locked {
		return total, err
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('retention-sweep'))`) }()

	rs, err := loadRetention(ctx, s.pool)
	if err != nil {
		return total, err
	}
	now, err := dbNow(ctx, s.pool)
	if err != nil {
		return total, err
	}
	var ids []uuid.UUID
	if wsKeep, _ := rs.ws.at(now); wsKeep != nil {
		rows, err := s.pool.Query(ctx, `SELECT id FROM conversations`)
		if err != nil {
			return total, err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return total, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return total, err
		}
	} else {
		for id := range rs.convs {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		keep, _ := rs.keepAt(id, now)
		if keep == nil {
			continue
		}
		st, err := s.retainConversation(ctx, id, now.Add(-time.Duration(*keep)*24*time.Hour))
		if err != nil {
			return total, err
		}
		if st.Messages+st.Emptied > 0 {
			total.Conversations++
			total.Messages += st.Messages
			total.Emptied += st.Emptied
			total.Files += st.Files
			s.audit.Log(ctx, audit.Entry{ActorKind: "system", Action: "retention.purge", TargetType: "conversation", TargetID: id.String(), Result: "ok",
				Details: map[string]any{"messages": st.Messages, "emptied_thread_roots": st.Emptied, "files": st.Files, "keep_days": *keep}})
		}
	}
	// channels back on the workspace policy no longer need their row
	if _, err := s.pool.Exec(ctx, `DELETE FROM retention_policies WHERE conversation_id IS NOT NULL AND inherit AND effective_at <= now()`); err != nil {
		return total, err
	}
	return total, nil
}

// retainConversation removes the messages of one conversation (top level and threads) created before cutoff.
func (s *Server) retainConversation(ctx context.Context, convID uuid.UUID, cutoff time.Time) (RetentionStats, error) {
	var st RetentionStats
	// thread replies first, so that a root whose replies all expired can go with them
	type streamEnd struct {
		id      uuid.UUID
		through int64
	}
	var threads []streamEnd
	rows, err := s.pool.Query(ctx, `SELECT stream_id, max(seq) FROM messages WHERE conversation_id=$1 AND stream_id<>$1 AND created_at < $2 GROUP BY stream_id`, convID, cutoff)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var e streamEnd
		if err := rows.Scan(&e.id, &e.through); err != nil {
			rows.Close()
			return st, err
		}
		threads = append(threads, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	for _, t := range threads {
		if err := s.purgeStream(ctx, convID, t.id, t.through, &st); err != nil {
			return st, err
		}
	}
	var through *int64
	if err := s.pool.QueryRow(ctx, `SELECT max(seq) FROM messages WHERE conversation_id=$1 AND stream_id=$1 AND created_at < $2`, convID, cutoff).Scan(&through); err != nil {
		return st, err
	}
	if through != nil {
		if err := s.purgeStream(ctx, convID, convID, *through, &st); err != nil {
			return st, err
		}
	}
	return st, nil
}

// purgeStream removes every message of a stream with seq <= through. The floor moves first, so
// the messages disappear from every endpoint even if the deletion is interrupted; the next sweep
// finishes it. A top-level message with replies left is emptied instead of deleted.
func (s *Server) purgeStream(ctx context.Context, convID, streamID uuid.UUID, through int64, st *RetentionStats) error {
	thread := streamID != convID
	if thread {
		if _, err := s.pool.Exec(ctx, `UPDATE threads SET retention_through_seq=$2, change_seq=next_change_seq()
			WHERE root_message_id=$1 AND retention_through_seq < $2`, streamID, through); err != nil {
			return err
		}
	} else {
		ct, err := s.pool.Exec(ctx, `UPDATE conversations SET retention_through_seq=$2, change_seq=next_change_seq(), updated_at=now()
			WHERE id=$1 AND retention_through_seq < $2`, convID, through)
		if err != nil {
			return err
		}
		if ct.RowsAffected() > 0 { // members online drop their copies now
			s.pushConversationUpdated(ctx, convID)
		}
	}
	after := int64(0)
	removed := false
	for {
		var ids []uuid.UUID
		var last int64
		rows, err := s.pool.Query(ctx, `SELECT id, seq FROM messages WHERE stream_id=$1 AND seq <= $2 AND seq > $3 ORDER BY seq LIMIT $4`,
			streamID, through, after, retentionBatch)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id, &last); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			if thread && removed {
				// the root's reply count changed: record it like a new reply does, so clients update the summary
				var ev int64
				if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
					ev, err = bumpEventTx(ctx, tx, convID, false, streamID, "thread_summary")
					return err
				}); err != nil {
					return err
				}
				s.pushThreadUpdated(ctx, convID, streamID, s.memberIDs(ctx, convID), ev)
			}
			return nil
		}
		after = last
		var forwards []forwardGone
		var objs []storedObject
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			// lock the rows, then decide: a new reply racing with us either commits first (the root
			// is emptied, not deleted) or fails its foreign key check on the deleted root
			if _, err := tx.Exec(ctx, `SELECT 1 FROM messages WHERE id = ANY($1) FOR UPDATE`, ids); err != nil {
				return err
			}
			var del, empty []uuid.UUID
			liveReplies := 0 // replies still counted in reply_count: deleting one already took it off
			if thread {
				del = ids
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM messages WHERE id = ANY($1) AND deleted_at IS NULL`, ids).Scan(&liveReplies); err != nil {
					return err
				}
			} else {
				// roots that still have replies; a plain index lookup on (stream_id, seq), because a
				// correlated EXISTS can be planned as a full scan per row
				hasReplies := map[uuid.UUID]bool{}
				rows, err := tx.Query(ctx, `SELECT DISTINCT stream_id FROM messages WHERE stream_id = ANY($1)`, ids)
				if err != nil {
					return err
				}
				for rows.Next() {
					var id uuid.UUID
					if err := rows.Scan(&id); err != nil {
						rows.Close()
						return err
					}
					hasReplies[id] = true
				}
				rows.Close()
				if err := rows.Err(); err != nil {
					return err
				}
				rows, err = tx.Query(ctx, `SELECT id, deleted_at IS NOT NULL FROM messages WHERE id = ANY($1)`, ids)
				if err != nil {
					return err
				}
				for rows.Next() {
					var id uuid.UUID
					var deleted bool
					if err := rows.Scan(&id, &deleted); err != nil {
						rows.Close()
						return err
					}
					switch {
					case !hasReplies[id]:
						del = append(del, id)
					case !deleted:
						empty = append(empty, id)
					}
				}
				rows.Close()
				if err := rows.Err(); err != nil {
					return err
				}
			}
			var e error
			forwards, objs, e = s.purgeMessagesTx(ctx, tx, del, empty)
			if e != nil {
				return e
			}
			if thread && len(del) > 0 {
				if _, err := tx.Exec(ctx, `UPDATE threads SET reply_count=GREATEST(reply_count-$2, 0), change_seq=next_change_seq()
					WHERE root_message_id=$1`, streamID, liveReplies); err != nil {
					return err
				}
			}
			st.Messages += len(del)
			st.Emptied += len(empty)
			removed = removed || len(del) > 0
			return nil
		})
		if err != nil {
			return err
		}
		st.Files += countMain(objs)
		s.pushForwardsUpdated(ctx, forwards)
		s.deleteObjects(ctx, objs)
	}
}

func countMain(objs []storedObject) int {
	n := 0
	for _, o := range objs {
		if o.key == o.main {
			n++
		}
	}
	return n
}

// purgeMessagesTx deletes the messages in del for good and empties the ones in empty (thread
// roots with replies left). It returns forwards elsewhere whose copy was cleared and the stored
// objects of attachments no message uses any more.
func (s *Server) purgeMessagesTx(ctx context.Context, tx pgx.Tx, del, empty []uuid.UUID) ([]forwardGone, []storedObject, error) {
	all := append(append([]uuid.UUID{}, del...), empty...)
	if len(all) == 0 {
		return nil, nil, nil
	}
	// attachments of these messages and of forwards of them (the forwards lose theirs below)
	var fileIDs []uuid.UUID
	rows, err := tx.Query(ctx, `SELECT file_id FROM message_files WHERE message_id = ANY($1)
		UNION SELECT mf.file_id FROM message_files mf JOIN messages m ON m.id=mf.message_id WHERE m.forward_of = ANY($1)`, all)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		fileIDs = append(fileIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// forwards elsewhere lose their copy of the content, as when the original is deleted
	var srcs []uuid.UUID
	rows, err = tx.Query(ctx, `SELECT DISTINCT forward_of FROM messages WHERE forward_of = ANY($1) AND deleted_at IS NULL`, all)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		srcs = append(srcs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var forwards []forwardGone
	for _, id := range srcs {
		list, err := forwardSourceGone(ctx, tx, id)
		if err != nil {
			return nil, nil, err
		}
		forwards = append(forwards, list...)
	}
	if len(Modules()) > 0 {
		for _, id := range all {
			if err := messageContentGone(ctx, tx, id); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, q := range []string{`DELETE FROM message_files WHERE message_id = ANY($1)`, `DELETE FROM mentions WHERE message_id = ANY($1)`,
		`DELETE FROM reactions WHERE message_id = ANY($1)`, `DELETE FROM pins WHERE message_id = ANY($1)`} {
		if _, err := tx.Exec(ctx, q, all); err != nil {
			return nil, nil, err
		}
	}
	if len(empty) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE messages SET body='', deleted_at=COALESCE(deleted_at, now()), meta = meta - 'forward' - 'link_previews'
			WHERE id = ANY($1)`, empty); err != nil {
			return nil, nil, err
		}
	}
	if len(del) > 0 {
		// saved_messages, drafts and module tables go with ON DELETE CASCADE
		for _, q := range []string{`DELETE FROM message_events WHERE message_id = ANY($1)`,
			`DELETE FROM thread_members WHERE root_message_id = ANY($1)`, `DELETE FROM message_events WHERE stream_id = ANY($1)`,
			`DELETE FROM threads WHERE root_message_id = ANY($1)`, `DELETE FROM messages WHERE id = ANY($1)`} {
			if _, err := tx.Exec(ctx, q, del); err != nil {
				return nil, nil, err
			}
		}
	}
	// attachments no message uses any more are deleted now, not by the hourly file cleanup
	var objs []storedObject
	if len(fileIDs) > 0 {
		rows, err := tx.Query(ctx, `UPDATE files f SET status='deleted' WHERE f.id = ANY($1) AND f.status<>'deleted'
			AND NOT EXISTS (SELECT 1 FROM message_files mf WHERE mf.file_id=f.id)
			RETURNING f.backend_id, f.storage_key, f.thumb_key`, fileIDs)
		if err != nil {
			return nil, nil, err
		}
		objs = scanObjects(rows)
	}
	// forwards that are themselves being removed need no update
	gone := map[uuid.UUID]bool{}
	for _, id := range del {
		gone[id] = true
	}
	kept := forwards[:0]
	for _, m := range forwards {
		if !gone[m.m.ID] {
			kept = append(kept, m)
		}
	}
	return kept, objs, nil
}
