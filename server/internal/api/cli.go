package api

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"server/internal/audit"
	"server/internal/auth"
)

// CreateOwner creates the first owner with a one-time random password and
// must_change_password set. On a fresh workspace it also creates a default
// "general" channel so the app is usable immediately.
func CreateOwner(ctx context.Context, pool *pgxpool.Pool, email, workspaceName string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return "", errors.New("a valid --email is required")
	}
	if err := EnsureWorkspace(ctx, pool, workspaceName); err != nil {
		return "", err
	}
	pw := auth.RandomPassword()
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return "", err
	}
	id := newID()
	name := email[:strings.Index(email, "@")]
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := createUserTx(ctx, tx, id, email, name, "owner", hash, true); err != nil {
			if isUnique(err, "") {
				return fmt.Errorf("a user with email %s already exists", email)
			}
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM conversations`).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			cid := newID()
			if _, err := tx.Exec(ctx, `INSERT INTO conversations (id, type, name, topic, is_default, created_by) VALUES ($1,'public_channel','general','Company-wide announcements and chat',true,$2)`, cid, id); err != nil {
				return err
			}
			if _, err := addMemberTx(ctx, tx, cid, id, "manager"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	audit.New(pool).Log(ctx, audit.Entry{ActorKind: "cli", Action: "user.create_owner", TargetType: "user", TargetID: id.String()})
	return pw, nil
}

// ResolveUser turns a user id or an email address (as shown in Admin → Members) into the user's id.
func ResolveUser(ctx context.Context, pool *pgxpool.Pool, idOrEmail string) (uuid.UUID, error) {
	if id, err := uuid.Parse(idOrEmail); err == nil {
		return id, nil
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE email=$1`, strings.TrimSpace(idOrEmail)).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, errors.New("user not found")
		}
		return uuid.Nil, err
	}
	return id, nil
}

// PurgeMessages soft-deletes every message sent by a user (operator CLI command).
// It is idempotent and writes one audit entry with the count only.
func PurgeMessages(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID) (int, error) {
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1)`, userID).Scan(&exists); err != nil || !exists {
		return 0, errors.New("user not found")
	}
	rows, err := pool.Query(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.sender_id=$1 AND m.deleted_at IS NULL ORDER BY m.created_at`, userID)
	if err != nil {
		return 0, err
	}
	var list []*msgRow
	for rows.Next() {
		m := &msgRow{}
		if err := rows.Scan(m.scanDest()...); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, m)
	}
	rows.Close()
	for _, m := range list {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE messages SET body='', deleted_at=now(), meta = meta - 'forward' - 'link_previews' WHERE id=$1`, m.ID); err != nil {
				return err
			}
			// forwards elsewhere lose their copy of the content; clients catch up through the event log
			if _, err := forwardSourceGone(ctx, tx, m.ID); err != nil {
				return err
			}
			for _, q := range []string{`DELETE FROM message_files WHERE message_id=$1`, `DELETE FROM mentions WHERE message_id=$1`,
				`DELETE FROM reactions WHERE message_id=$1`, `DELETE FROM pins WHERE message_id=$1`} {
				if _, err := tx.Exec(ctx, q, m.ID); err != nil {
					return err
				}
			}
			if err := messageContentGone(ctx, tx, m.ID); err != nil {
				return err
			}
			_, err := bumpMsgEvent(ctx, tx, m, "deleted")
			return err
		})
		if err != nil {
			return 0, err
		}
	}
	audit.New(pool).Log(ctx, audit.Entry{ActorKind: "cli", Action: "user.purge_messages", TargetType: "user", TargetID: userID.String(), Details: map[string]any{"count": len(list)}})
	return len(list), nil
}
