// Package jobs is the PostgreSQL job queue (SELECT ... FOR UPDATE SKIP LOCKED).
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Handler processes one job payload.
type Handler func(ctx context.Context, payload json.RawMessage) error

// Queue enqueues and runs jobs.
type Queue struct {
	pool     *pgxpool.Pool
	mu       sync.RWMutex
	handlers map[string]Handler
	wake     chan struct{}
}

// New returns a Queue.
func New(p *pgxpool.Pool) *Queue {
	return &Queue{pool: p, handlers: map[string]Handler{}, wake: make(chan struct{}, 1)}
}

// Register installs a handler for a job kind.
func (q *Queue) Register(kind string, h Handler) {
	q.mu.Lock()
	q.handlers[kind] = h
	q.mu.Unlock()
}

// Enqueue inserts a job that is ready now.
func (q *Queue) Enqueue(ctx context.Context, kind string, payload any) error {
	return q.EnqueueAt(ctx, kind, payload, time.Time{})
}

// EnqueueAt inserts a job that becomes ready at runAt; the zero time means now.
func (q *Queue) EnqueueAt(ctx context.Context, kind string, payload any, runAt time.Time) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if runAt.IsZero() {
		_, err = q.pool.Exec(ctx, `INSERT INTO jobs (kind, payload) VALUES ($1,$2)`, kind, b)
	} else {
		_, err = q.pool.Exec(ctx, `INSERT INTO jobs (kind, payload, run_at) VALUES ($1,$2,$3)`, kind, b, runAt)
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return err
}

// Run polls until ctx is cancelled.
func (q *Queue) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		for q.runOne(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-q.wake:
		}
	}
}

// RunOne claims and runs a single ready job; it returns false if none was ready.
func (q *Queue) RunOne(ctx context.Context) bool { return q.runOne(ctx) }

func (q *Queue) runOne(ctx context.Context) bool {
	var id int64
	var kind string
	var payload json.RawMessage
	var attempts, maxAttempts int
	err := q.pool.QueryRow(ctx, `
		UPDATE jobs SET locked_until = now() + interval '5 minutes', attempts = attempts + 1
		 WHERE id = (SELECT id FROM jobs WHERE state='queued' AND run_at <= now()
		              AND (locked_until IS NULL OR locked_until < now())
		              ORDER BY run_at FOR UPDATE SKIP LOCKED LIMIT 1)
		RETURNING id, kind, payload, attempts, max_attempts`).Scan(&id, &kind, &payload, &attempts, &maxAttempts)
	if err != nil {
		if err != pgx.ErrNoRows && ctx.Err() == nil {
			slog.Error("job claim failed", "err", err)
		}
		return false
	}
	q.mu.RLock()
	h := q.handlers[kind]
	q.mu.RUnlock()
	var herr error
	if h == nil {
		herr = fmt.Errorf("no handler for job kind %q", kind)
	} else {
		func() {
			defer func() {
				if r := recover(); r != nil {
					herr = fmt.Errorf("panic: %v", r)
				}
			}()
			herr = h(ctx, payload)
		}()
	}
	bg := context.WithoutCancel(ctx)
	if herr == nil {
		_, _ = q.pool.Exec(bg, `UPDATE jobs SET state='done', payload='{}', locked_until=NULL, last_error=NULL WHERE id=$1`, id)
		return true
	}
	slog.Warn("job failed", "id", id, "kind", kind, "attempt", attempts, "err", herr)
	msg := herr.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	if attempts >= maxAttempts {
		_, _ = q.pool.Exec(bg, `UPDATE jobs SET state='dead', locked_until=NULL, last_error=$2 WHERE id=$1`, id, msg)
	} else {
		backoff := time.Duration(1<<min(attempts, 10)) * 5 * time.Second
		_, _ = q.pool.Exec(bg, `UPDATE jobs SET locked_until=NULL, last_error=$2, run_at=now()+$3::interval WHERE id=$1`,
			id, msg, fmt.Sprintf("%d seconds", int(backoff.Seconds())))
	}
	return true
}
