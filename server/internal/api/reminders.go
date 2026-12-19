package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/realtime"
)

// Message reminders. A reminder is a time on a saved message
// (saved_messages.remind_at). The sweeper below runs every few seconds; it claims the
// reminders that are due with FOR UPDATE SKIP LOCKED, so one never goes off twice and a
// restart loses none (it simply fires late). Access is checked at that moment: when the
// message was deleted or the owner can no longer read it, the reminder is cancelled
// instead. Otherwise the owner's connections get saved.updated and, outside do not
// disturb, a notify with reason "reminder". Offline owners see the due count next time.

const reminderBatch = 200

// reminderSweepEvery is how often the server looks for due reminders.
const reminderSweepEvery = 15 * time.Second

type dueReminder struct {
	userID, msgID uuid.UUID
	ok            bool // still readable and not deleted
}

// fireReminders handles every reminder that is due now. It returns how many it handled.
func (s *Server) fireReminders(ctx context.Context) int {
	total := 0
	for {
		n, err := s.fireReminderBatch(ctx)
		total += n
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("reminders: sweep failed", "err", err)
			}
			return total
		}
		if n < reminderBatch {
			return total
		}
	}
}

func (s *Server) fireReminderBatch(ctx context.Context) (int, error) {
	var due []dueReminder
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT s.user_id, s.message_id,
			  m.deleted_at IS NULL AND u.status='active' AND (
			    EXISTS (SELECT 1 FROM conversation_members cm WHERE cm.conversation_id=m.conversation_id AND cm.user_id=s.user_id AND cm.left_at IS NULL)
			    OR (c.type='public_channel' AND u.role<>'guest'))
			FROM saved_messages s JOIN messages m ON m.id=s.message_id JOIN conversations c ON c.id=m.conversation_id JOIN users u ON u.id=s.user_id
			WHERE s.remind_at <= now() AND s.reminded_at IS NULL AND s.remind_at IS NOT NULL
			ORDER BY s.remind_at LIMIT $1 FOR UPDATE OF s SKIP LOCKED`, reminderBatch)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d dueReminder
			if err := rows.Scan(&d.userID, &d.msgID, &d.ok); err != nil {
				rows.Close()
				return err
			}
			due = append(due, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, d := range due {
			q := `UPDATE saved_messages SET reminded_at=now() WHERE user_id=$1 AND message_id=$2`
			if !d.ok {
				q = `UPDATE saved_messages SET remind_at=NULL, reminded_at=NULL WHERE user_id=$1 AND message_id=$2`
			}
			if _, err := tx.Exec(ctx, q, d.userID, d.msgID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, d := range due {
		s.announceReminder(ctx, d)
	}
	return len(due), nil
}

// announceReminder tells the owner's connections, after the change is committed.
func (s *Server) announceReminder(ctx context.Context, d dueReminder) {
	p := &Principal{UserID: d.userID}
	var role string
	if err := s.pool.QueryRow(ctx, `SELECT role FROM users WHERE id=$1`, d.userID).Scan(&role); err != nil {
		return
	}
	p.Role = role
	it, err := s.loadSaved(ctx, p, d.msgID)
	if err != nil {
		return
	}
	s.pushSaved(d.userID, d.msgID, it)
	if !d.ok || s.hub.Status(d.userID.String()) == "offline" {
		return
	}
	var until *time.Time
	var sched []byte
	var tz string
	if err := s.pool.QueryRow(ctx, `SELECT p.dnd_until, p.dnd_schedule, u.timezone FROM users u LEFT JOIN user_prefs p ON p.user_id=u.id WHERE u.id=$1`,
		d.userID).Scan(&until, &sched, &tz); err != nil {
		return
	}
	if dndActive(until, sched, tz, time.Now()) {
		return
	}
	m := it.Msg
	preview := plainPreview(m.Body)
	if s.Settings(ctx).NotificationPreview == "hidden" {
		preview = ""
	}
	s.hub.SendToUsers([]string{d.userID.String()}, realtime.Encode("notify", map[string]any{"reason": "reminder", "conversation_id": m.ConversationID,
		"stream_id": m.StreamID, "message_id": m.ID, "seq": m.Seq, "sender_id": m.SenderID, "preview": preview}))
}
