package api

import (
	"context"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
	"server/internal/realtime"
)

// Drafts synced across devices. A draft is the unsent text of one composer: a
// conversation's (stream_id = conversation id) or a thread's (stream_id = root message id). Text
// only: attachments stay on the device that picked them. Clients keep their own copy and push
// changes; the last write wins. Sending a message does not touch the draft here: the client clears
// it (DELETE) after sending, so a message that waited in an offline outbox cannot wipe a newer draft.

const maxDrafts = 1000

type draftRow struct {
	StreamID       uuid.UUID
	ConversationID uuid.UUID
	RootMessageID  *uuid.UUID
	Body           string
	UpdatedAt      time.Time
}

func (d *draftRow) json() map[string]any {
	return map[string]any{"stream_id": d.StreamID, "conversation_id": d.ConversationID, "root_message_id": d.RootMessageID,
		"body": d.Body, "updated_at": ts(d.UpdatedAt)}
}

// pushDraft tells all of the user's connections that a draft changed; body "" means it was removed.
func (s *Server) pushDraft(uid uuid.UUID, d map[string]any) {
	s.hub.SendToUsers([]string{uid.String()}, realtime.Encode("draft.updated", d))
}

// draftTarget resolves a stream id the caller can read: a conversation, or a top-level message
// (the root of a thread, existing or not yet started). Anything else is NOT_FOUND.
func (s *Server) draftTarget(ctx context.Context, p *Principal, id uuid.UUID) (conv uuid.UUID, root *uuid.UUID, err error) {
	if _, err := s.access(ctx, s.pool, id, p); err == nil {
		return id, nil, nil
	} else if !errors.Is(err, httpx.ErrNotFound) {
		return uuid.Nil, nil, err
	}
	m, _, err := s.messageAccess(ctx, id, p)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if m.StreamID != m.ConversationID || m.Kind == "system" {
		return uuid.Nil, nil, httpx.ErrNotFound // replies and system messages have no thread composer
	}
	return m.ConversationID, &m.ID, nil
}

// hListDrafts returns every draft whose conversation the caller can still read, newest first.
func (s *Server) hListDrafts(w http.ResponseWriter, r *http.Request, p *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT d.stream_id, d.conversation_id, d.root_message_id, d.body, d.updated_at
		FROM drafts d JOIN conversations c ON c.id = d.conversation_id
		WHERE d.user_id=$1 AND ((c.type='public_channel' AND $3::boolean) OR EXISTS (SELECT 1 FROM conversation_members m
		  WHERE m.conversation_id=c.id AND m.user_id=$1 AND m.left_at IS NULL))
		ORDER BY d.updated_at DESC LIMIT $2`, p.UserID, maxDrafts, !p.IsGuest())
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var d draftRow
		if err := rows.Scan(&d.StreamID, &d.ConversationID, &d.RootMessageID, &d.Body, &d.UpdatedAt); err != nil {
			return err
		}
		items = append(items, d.json())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

// hPutDraft saves the text of one composer. An empty body removes the draft (same as DELETE).
func (s *Server) hPutDraft(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "stream_id")
	if err != nil {
		return err
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := s.decode(w, r, &in); err != nil {
		return err
	}
	if utf8.RuneCountInString(in.Body) > maxBodyRunes {
		return httpx.E(413, "BODY_TOO_LARGE", "draft is too long")
	}
	ctx := r.Context()
	conv, root, err := s.draftTarget(ctx, p, id)
	if err != nil {
		return err
	}
	if in.Body == "" {
		return s.deleteDraft(w, ctx, p, id)
	}
	d := draftRow{StreamID: id, ConversationID: conv, RootMessageID: root, Body: in.Body}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		// serialise this user's draft writes so the count check below holds
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('drafts:' || $1::text))`, p.UserID); err != nil {
			return err
		}
		var n int
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(bool_or(stream_id=$2), false) FROM drafts WHERE user_id=$1`, p.UserID, id).Scan(&n, &exists); err != nil {
			return err
		}
		if !exists && n >= maxDrafts {
			return httpx.E(409, "TOO_MANY_DRAFTS", "too many drafts; send or clear some first")
		}
		return tx.QueryRow(ctx, `INSERT INTO drafts (user_id, stream_id, conversation_id, root_message_id, body) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (user_id, stream_id) DO UPDATE SET body=EXCLUDED.body, updated_at=now() RETURNING updated_at`,
			p.UserID, id, conv, root, in.Body).Scan(&d.UpdatedAt)
	})
	if err != nil {
		return err
	}
	j := d.json()
	s.pushDraft(p.UserID, j)
	httpx.WriteJSON(w, 200, map[string]any{"draft": j})
	return nil
}

// hDeleteDraft removes a draft. It answers 204 whether or not there was one, and works even after
// the caller lost access to the conversation (the row is theirs).
func (s *Server) hDeleteDraft(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "stream_id")
	if err != nil {
		return err
	}
	return s.deleteDraft(w, r.Context(), p, id)
}

func (s *Server) deleteDraft(w http.ResponseWriter, ctx context.Context, p *Principal, id uuid.UUID) error {
	var d draftRow
	err := s.pool.QueryRow(ctx, `DELETE FROM drafts WHERE user_id=$1 AND stream_id=$2 RETURNING conversation_id, root_message_id`, p.UserID, id).
		Scan(&d.ConversationID, &d.RootMessageID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	default:
		d.StreamID, d.UpdatedAt = id, time.Now()
		s.pushDraft(p.UserID, d.json())
	}
	w.WriteHeader(204)
	return nil
}
