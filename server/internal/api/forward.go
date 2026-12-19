package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/httpx"
)

// Forwarding. A forward is a new message in the target conversation:
// its body is the forwarder's comment and meta.forward is a snapshot of the original
// (sender, time, text and where it came from). The original's attachments are copied as
// new files rows of the target conversation that share the stored objects, so they follow
// the target's permissions. The snapshot does not follow later edits; when the original is
// deleted, every forward of it loses the snapshot and the copied attachments.

func isForward(meta []byte) bool {
	var m struct {
		Forward json.RawMessage `json:"forward"`
	}
	return json.Unmarshal(meta, &m) == nil && len(m.Forward) > 0 && string(m.Forward) != "null"
}

// forwardSnapshot reads meta.forward of a message, or nil.
func forwardSnapshot(meta []byte) map[string]any {
	var m struct {
		Forward map[string]any `json:"forward"`
	}
	if json.Unmarshal(meta, &m) != nil {
		return nil
	}
	return m.Forward
}

// copyForwardedFiles attaches copies of the given attachments to a new message.
// Attachments that are gone by now are skipped.
func copyForwardedFiles(ctx context.Context, tx pgx.Tx, messageID, convID uuid.UUID, src []uuid.UUID) error {
	pos := 0
	for _, f := range src {
		nid := newID()
		ct, err := tx.Exec(ctx, `INSERT INTO files (id, uploader_id, driver, storage_key, name, mime, size_bytes, sha256, width, height, thumb_key,
			status, purpose, conversation_id, attached_at, backend_id)
			SELECT $1, uploader_id, driver, storage_key, name, mime, size_bytes, sha256, width, height, thumb_key,
			'attached', 'attachment', $2, now(), backend_id FROM files WHERE id=$3 AND status='attached' AND purpose='attachment'`, nid, convID, f)
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO message_files (message_id, file_id, position) VALUES ($1,$2,$3)`, messageID, nid, pos); err != nil {
			return err
		}
		pos++
	}
	return nil
}

// forwardGone is a forward whose original was deleted, with the event_version of that change.
type forwardGone struct {
	m   *msgRow
	ver int64
}

// forwardSourceGone runs in the transaction that deletes message id: every forward of it
// keeps only "the original was deleted" and loses the copied attachments (their files rows
// are then removed by the cleanup job). It returns the forwards, for realtime updates.
func forwardSourceGone(ctx context.Context, tx pgx.Tx, id uuid.UUID) ([]forwardGone, error) {
	rows, err := tx.Query(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.forward_of=$1 AND m.deleted_at IS NULL FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	var list []*msgRow
	for rows.Next() {
		m := &msgRow{}
		if err := rows.Scan(m.scanDest()...); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, m)
	}
	rows.Close()
	out := make([]forwardGone, 0, len(list))
	for _, m := range list {
		if _, err := tx.Exec(ctx, `UPDATE messages SET meta = jsonb_set(meta, '{forward}', jsonb_build_object('message_id', $2::text, 'deleted', true))
			WHERE id=$1`, m.ID, id.String()); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM message_files WHERE message_id=$1`, m.ID); err != nil {
			return nil, err
		}
		ver, err := bumpMsgEvent(ctx, tx, m, "edited")
		if err != nil {
			return nil, err
		}
		out = append(out, forwardGone{m, ver})
	}
	return out, nil
}

// pushForwardsUpdated sends message.updated for forwards whose original was deleted.
func (s *Server) pushForwardsUpdated(ctx context.Context, list []forwardGone) {
	for _, f := range list {
		if m, err := s.getMessage(ctx, s.pool, f.m.ID); err == nil {
			s.pushUpdated(ctx, m, f.ver)
		}
	}
}

// hForwardMessage is POST /messages/{id}/forward.
func (s *Server) hForwardMessage(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		ConversationID    uuid.UUID `json:"conversation_id"`
		ClientMsgNo       string    `json:"client_msg_no"`
		Comment           string    `json:"comment"`
		ConfirmPrivate    bool      `json:"confirm_private"`
		ConfirmMentionAll bool      `json:"confirm_mention_all"`
	}
	if err := httpx.Decode(w, r, &in, 256<<10); err != nil {
		return err
	}
	if in.ConversationID == uuid.Nil {
		return httpx.Invalid("conversation_id", "conversation_id is required")
	}
	ctx := r.Context()
	if !s.Settings(ctx).AllowForwarding {
		return httpx.E(403, "FORWARDING_DISABLED", "forwarding is turned off in this workspace")
	}
	if err := s.limitHit(w, "send:"+p.UserID.String(), 300, time.Minute); err != nil {
		return err
	}
	// only what the caller can read (404 otherwise, as for any message)
	src, sa, err := s.messageAccess(ctx, id, p)
	if err != nil {
		return err
	}
	if src.DeletedAt != nil {
		return httpx.E(409, "MESSAGE_DELETED", "message was deleted")
	}
	if src.Kind == "system" {
		return httpx.E(409, "MESSAGE_NOT_FORWARDABLE", "system messages cannot be forwarded")
	}
	ta, err := s.access(ctx, s.pool, in.ConversationID, p)
	if err != nil {
		return err
	}
	if err := ta.requireWrite(); err != nil {
		return err
	}

	// Forwarding a forward passes on the original's snapshot (the comment in between is not kept),
	// so every copy points at the original and goes when it is deleted.
	snap := forwardSnapshot(src.Meta)
	var of uuid.UUID
	if snap != nil {
		if d, _ := snap["deleted"].(bool); d {
			return httpx.E(409, "MESSAGE_DELETED", "the original message was deleted")
		}
		mid, _ := snap["message_id"].(string)
		if of, err = uuid.Parse(mid); err != nil {
			return httpx.E(409, "MESSAGE_NOT_FORWARDABLE", "this message cannot be forwarded")
		}
	} else {
		of = src.ID
		var senderName any
		if src.SenderKind == "integration" && src.IntegrationID != nil {
			var dn string
			if s.pool.QueryRow(ctx, `SELECT display_name FROM incoming_webhooks WHERE id=$1`, *src.IntegrationID).Scan(&dn) == nil {
				senderName = dn
			}
		}
		var convName any
		if sa.conv.Type == "public_channel" && sa.conv.Name != nil {
			convName = *sa.conv.Name // private names are never copied out
		}
		snap = map[string]any{"message_id": src.ID, "conversation_id": src.ConversationID, "conversation_type": sa.conv.Type,
			"conversation_name": convName, "stream_id": src.StreamID, "seq": src.Seq, "sender_id": src.SenderID,
			"sender_kind": src.SenderKind, "sender_name": senderName, "body": src.Body, "created_at": ts(src.CreatedAt), "deleted": false}
	}
	// content from a private channel, a DM or a group DM: the forwarder confirms that the
	// target's members will see it (not needed within the same conversation)
	origType, _ := snap["conversation_type"].(string)
	private := sa.conv.Type != "public_channel" || origType != "public_channel"
	if private && ta.conv.ID != sa.conv.ID && !in.ConfirmPrivate {
		return httpx.E(409, "FORWARD_CONFIRM_REQUIRED", "confirm_private is required to forward from a private conversation")
	}

	var files []uuid.UUID
	fr, err := s.pool.Query(ctx, `SELECT file_id FROM message_files WHERE message_id=$1 ORDER BY position`, src.ID)
	if err != nil {
		return err
	}
	for fr.Next() {
		var f uuid.UUID
		if err := fr.Scan(&f); err != nil {
			fr.Close()
			return err
		}
		files = append(files, f)
	}
	fr.Close()

	out, err := s.sendMessage(ctx, sendIn{Conv: ta.conv, SenderUser: &p.UserID, SenderRole: p.Role, SenderManager: ta.isManager(),
		ClientMsgNo: in.ClientMsgNo, Body: in.Comment, ConfirmMentionAll: in.ConfirmMentionAll, ParseMentions: true,
		Forward: snap, ForwardOf: &of, CopyFiles: files})
	if err != nil {
		return err
	}
	msg, err := s.hydrateOne(ctx, p.UserID, out.Msg)
	if err != nil {
		return err
	}
	var last, ev int64
	_ = s.pool.QueryRow(ctx, `SELECT last_seq, event_version FROM conversations WHERE id=$1`, ta.conv.ID).Scan(&last, &ev)
	st := 201
	if out.Replay {
		st = 200
		w.Header().Set("Idempotent-Replay", "true")
	}
	httpx.WriteJSON(w, st, map[string]any{"message": msg, "stream": map[string]any{"last_seq": last, "event_version": ev}})
	return nil
}
