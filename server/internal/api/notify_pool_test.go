package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"server/internal/realtime"
)

// Regression (found by tools/loadtest): notifyMessage kept its result rows
// open while asking for the workspace settings, which needs a second pool
// connection. With every pool connection held that way the pool deadlocked and
// the whole server stopped answering. It must complete with a single connection.
func TestNotifyNeedsOnlyOnePoolConn(t *testing.T) {
	needDB(t)
	ctx := context.Background()
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	r := a.send(ch, "hello")
	msgID := uuid.MustParse(str(r.Body, "message", "id"))

	cfg := testPool.Config().Copy()
	cfg.MaxConns = 1
	pool1, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	s1 := New(Options{Config: testSrv.cfg, Pool: pool1, Store: testSrv.local, Version: "test"})
	conv, err := s1.getConv(ctx, pool1, uuid.MustParse(ch))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s1.getMessage(ctx, pool1, msgID)
	if err != nil {
		t.Fatal(err)
	}
	s1.hub.Add(realtime.NewConn(b.id, func(int, string) {}), false) // b is online
	s1.invalidateWorkspace()                                        // force a settings reload inside notifyMessage

	done := make(chan struct{})
	go func() {
		s1.notifyMessage(ctx, notifyIn{Conv: conv, Msg: msg, Mentioned: map[uuid.UUID]bool{}, Members: []string{a.id, b.id}})
		close(done)
	}()
	select {
	case <-done:
		pool1.Close()
	case <-time.After(10 * time.Second):
		// pool1 is leaked on purpose: Close would wait for the stuck connection forever
		t.Fatal("notifyMessage blocked waiting for a second pool connection")
	}
}

// notifyMessage delivers `notify` only to online, non-muted members whose level asks for it.
func TestNotifyRecipients(t *testing.T) {
	needDB(t)
	ctx := context.Background()
	a, b, c, d := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b, c, d)
	if _, err := testPool.Exec(ctx, `UPDATE conversation_members SET notify_level='all' WHERE conversation_id=$1 AND user_id = ANY($2::uuid[])`,
		ch, []string{b.id, c.id}); err != nil {
		t.Fatal(err)
	}
	r := a.send(ch, "ping all")
	msg, err := testSrv.getMessage(ctx, testPool, uuid.MustParse(str(r.Body, "message", "id")))
	if err != nil {
		t.Fatal(err)
	}
	conv, err := testSrv.getConv(ctx, testPool, uuid.MustParse(ch))
	if err != nil {
		t.Fatal(err)
	}
	// b: online, level all -> notified; c: level all but offline; d: online, default level (mentions) -> not notified
	cb, cd := realtime.NewConn(b.id, func(int, string) {}), realtime.NewConn(d.id, func(int, string) {})
	testSrv.hub.Add(cb, false)
	testSrv.hub.Add(cd, false)
	defer testSrv.hub.Remove(cb)
	defer testSrv.hub.Remove(cd)
	drain := func(c *realtime.Conn) (n int) {
		for {
			select {
			case f := <-c.Send:
				if strings.Contains(string(f), `"type":"notify"`) {
					n++
				}
			default:
				return n
			}
		}
	}
	drain(cb)
	drain(cd)
	testSrv.notifyMessage(ctx, notifyIn{Conv: conv, Msg: msg, Mentioned: map[uuid.UUID]bool{}, Members: []string{a.id, b.id, c.id, d.id}})
	if n := drain(cb); n != 1 {
		t.Fatalf("b should get one notify, got %d", n)
	}
	if n := drain(cd); n != 0 {
		t.Fatalf("d (mentions only) should get none, got %d", n)
	}
}
