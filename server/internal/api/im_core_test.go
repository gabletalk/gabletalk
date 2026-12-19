package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

// A thread reply also sent to the channel has a copy there: editing the reply edits the
// copy, deleting it deletes the copy (its text must not stay visible in the channel).
func TestBroadcastCopyFollowsReply(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	root := str(a.send(ch, "root").Body, "message", "id")
	r := b.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "the password is x", "also_to_channel": true}, 201)
	reply, copyID := str(r.Body, "message", "id"), str(r.Body, "broadcast_message", "id")

	b.mustOK("PATCH", "/api/v1/messages/"+reply, map[string]any{"body": "fixed text"}, 200)
	c := a.mustOK("GET", "/api/v1/messages/"+copyID, nil, 200)
	if str(c.Body, "message", "body") != "fixed text" || str(c.Body, "message", "edited_at") == "" {
		t.Fatalf("copy not edited with the reply: %s", c.Raw)
	}

	b.mustOK("DELETE", "/api/v1/messages/"+reply, nil, 204)
	c = a.mustOK("GET", "/api/v1/messages/"+copyID, nil, 200)
	if str(c.Body, "message", "body") != "" || str(c.Body, "message", "deleted_at") == "" {
		t.Fatalf("copy still shows a deleted reply: %s", c.Raw)
	}
	// and the deletion is an event of the channel, so clients that sync events see it
	var n int
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM message_events WHERE stream_id=$1 AND message_id=$2 AND kind='deleted'`,
		uuid.MustParse(ch), uuid.MustParse(copyID)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("no deleted event for the copy: %d %v", n, err)
	}
}

// message.updated carries the event_version of its own change, not whatever the stream is
// at when the push goes out: with changes committing concurrently, a client that applies
// "version = mine + 1" would otherwise skip someone else's event.
func TestPushedEventVersionIsTheEventsOwn(t *testing.T) {
	a := mkUser(t, "member")
	ch := a.mkChannel("public_channel")
	var ids []string
	for i := 0; i < 12; i++ {
		ids = append(ids, str(a.send(ch, "m").Body, "message", "id"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, a.bearer().token)
	defer func() { _ = conn.CloseNow() }()
	rd := readAll(ctx, conn)

	var wg sync.WaitGroup
	for round := 0; round < 3; round++ {
		for i, id := range ids {
			wg.Add(1)
			go func(i int, id string) {
				defer wg.Done()
				if i%2 == 0 {
					a.do("PATCH", "/api/v1/messages/"+id, map[string]any{"body": uniq("edit")})
				} else if round%2 == 0 {
					a.do("PUT", "/api/v1/conversations/"+ch+"/pins/"+id, nil)
				} else {
					a.do("DELETE", "/api/v1/conversations/"+ch+"/pins/"+id, nil)
				}
			}(i, id)
		}
		wg.Wait()
	}
	checked := 0
	for {
		f := rd.next(func(f map[string]any) bool { return f["type"] == "message.updated" }, 2*time.Second)
		if f == nil {
			break
		}
		d := f["data"].(map[string]any)
		mid := d["message"].(map[string]any)["id"].(string)
		ver := int64(d["event_version"].(float64))
		var owner string
		if err := testPool.QueryRow(context.Background(), `SELECT message_id::text FROM message_events WHERE stream_id=$1 AND version=$2`,
			uuid.MustParse(ch), ver).Scan(&owner); err != nil {
			t.Fatalf("version %d: %v", ver, err)
		}
		if owner != mid {
			t.Errorf("message.updated for %s carries version %d, which is the event of %s", mid, ver, owner)
		}
		checked++
	}
	if checked < len(ids) {
		t.Fatalf("only %d message.updated frames", checked)
	}
}

// Forwarding a message while it is being deleted never leaves a live forward that still
// shows the deleted original (its text or attachments).
func TestForwardRacingDelete(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	src := a.mkChannel("public_channel", b)
	dst := b.mkChannel("public_channel")
	for i := 0; i < 15; i++ {
		body := uniq("secret")
		id := str(a.send(src, body).Body, "message", "id")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			b.do("POST", "/api/v1/messages/"+id+"/forward", map[string]any{"conversation_id": dst, "client_msg_no": uniq("f")})
		}()
		go func() {
			defer wg.Done()
			a.do("DELETE", "/api/v1/messages/"+id, nil)
		}()
		wg.Wait()
		var n int
		if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE forward_of=$1 AND deleted_at IS NULL
			AND meta->'forward'->>'body' IS NOT NULL`, uuid.MustParse(id)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("round %d: a forward keeps the text of a deleted original", i)
		}
	}
}

// Archiving a channel while someone replies in a thread never lets the reply (or its
// channel copy) in after the archive.
func TestThreadReplyRacingArchive(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	for i := 0; i < 15; i++ {
		ch := a.mkChannel("public_channel", b)
		root := str(a.send(ch, "root").Body, "message", "id")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			b.do("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "late", "also_to_channel": true})
		}()
		go func() {
			defer wg.Done()
			a.do("POST", "/api/v1/conversations/"+ch+"/archive", nil)
		}()
		wg.Wait()
		var n int
		if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM messages m JOIN conversations c ON c.id=m.conversation_id
			WHERE c.id=$1 AND c.archived_at IS NOT NULL AND m.created_at > c.archived_at`, uuid.MustParse(ch)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("round %d: %d messages arrived in the channel after it was archived", i, n)
		}
	}
}

// Two messages forwarded into each other's conversations can be deleted at the same time:
// the deletes lock in one order and both succeed.
func TestCrossForwardDeletesNoDeadlock(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	x := a.mkChannel("public_channel", b)
	y := b.mkChannel("public_channel", a)
	for i := 0; i < 15; i++ {
		mx := str(a.send(x, "in x").Body, "message", "id")
		my := str(b.send(y, "in y").Body, "message", "id")
		a.mustOK("POST", "/api/v1/messages/"+mx+"/forward", map[string]any{"conversation_id": y, "client_msg_no": uniq("f")}, 201)
		b.mustOK("POST", "/api/v1/messages/"+my+"/forward", map[string]any{"conversation_id": x, "client_msg_no": uniq("f")}, 201)
		var wg sync.WaitGroup
		codes := make([]int, 2)
		wg.Add(2)
		go func() { defer wg.Done(); codes[0] = a.do("DELETE", "/api/v1/messages/"+mx, nil).Status }()
		go func() { defer wg.Done(); codes[1] = b.do("DELETE", "/api/v1/messages/"+my, nil).Status }()
		wg.Wait()
		if codes[0] != 204 || codes[1] != 204 {
			t.Fatalf("round %d: concurrent deletes: %v", i, codes)
		}
	}
}

var _ = json.Marshal
var _ = websocket.MessageText

// A change numbered earlier but committed later is not skipped by incremental sync: the
// cursor never moves past a number an open transaction still holds.
func TestSyncWaitsForEarlierUncommittedChange(t *testing.T) {
	a := mkUser(t, "member")
	x := a.mkChannel("public_channel")
	y := a.mkChannel("public_channel")
	syncFrom := func(cur int64) (int64, map[string]bool) {
		seen := map[string]bool{}
		for i := 0; i < 100; i++ {
			r := a.mustOK("GET", "/api/v1/sync/conversations?cursor="+itoa(int(cur)), nil, 200)
			for _, it := range list(r.Body, "items") {
				seen[str(it, "conversation", "id")] = true
			}
			cur = num(r.Body, "next_cursor")
			if r.Body["done"] == true {
				return cur, seen
			}
		}
		t.Fatal("sync did not finish")
		return 0, nil
	}
	cur, _ := syncFrom(0)

	// x changes in a transaction that stays open; y changes after it and commits first
	ctx := context.Background()
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var held int64
	if err := tx.QueryRow(ctx, `UPDATE conversations SET topic='late', change_seq=next_change_seq() WHERE id=$1 RETURNING change_seq`, uuid.MustParse(x)).Scan(&held); err != nil {
		t.Fatal(err)
	}
	a.send(y, "committed first")

	next, seen := syncFrom(cur)
	if next >= held {
		t.Fatalf("cursor moved to %d, past %d still held by an open transaction", next, held)
	}
	if seen[y] {
		t.Errorf("a change above the open transaction's number was returned before it")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	_, seen = syncFrom(next)
	if !seen[x] || !seen[y] {
		t.Fatalf("after the commit, sync must bring both: x=%v y=%v", seen[x], seen[y])
	}
}

// "My threads" sync tells other devices to drop a thread: unfollowed, its conversation
// left, or its last reply deleted. The removal record says nothing about the thread now.
func TestThreadSyncReportsRemovals(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	pub := b.mkChannel("public_channel", a)
	priv := b.mkChannel("private_channel", a)
	thread := func(ch string) string {
		root := str(b.send(ch, "root").Body, "message", "id")
		a.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "mine"}, 201)
		return root
	}
	unfollowed := thread(pub)
	inPriv := thread(priv)
	emptied := thread(pub)
	syncFrom := func(cur int64) (int64, map[string]map[string]any) {
		got := map[string]map[string]any{}
		for i := 0; i < 100; i++ {
			r := a.mustOK("GET", "/api/v1/sync/threads?cursor="+itoa(int(cur)), nil, 200)
			for _, it := range list(r.Body, "items") {
				got[str(it, "root_message", "id")] = it.(map[string]any)
			}
			cur = num(r.Body, "next_cursor")
			if r.Body["done"] == true {
				return cur, got
			}
		}
		t.Fatal("sync did not finish")
		return 0, nil
	}
	cur, got := syncFrom(0)
	for _, id := range []string{unfollowed, inPriv, emptied} {
		if got[id] == nil || got[id]["membership"].(map[string]any)["following"] != true {
			t.Fatalf("thread %s missing from the first sync", id)
		}
	}

	a.mustOK("PUT", "/api/v1/threads/"+unfollowed+"/follow", map[string]any{"following": false}, 200)
	b.mustOK("DELETE", "/api/v1/conversations/"+priv+"/members/"+a.id, nil, 204)
	b.mustOK("PATCH", "/api/v1/conversations/"+priv, map[string]any{"topic": "after a left"}, 200)
	b.mustOK("POST", "/api/v1/threads/"+inPriv+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "secret reply"}, 201)
	// the only reply in "emptied" is a's: deleting it leaves no replies
	var mine string
	for _, m := range list(a.mustOK("GET", "/api/v1/threads/"+emptied+"/messages", nil, 200).Body, "items") {
		mine = str(m, "id")
	}
	a.mustOK("DELETE", "/api/v1/messages/"+mine, nil, 204)

	_, got = syncFrom(cur)
	for name, id := range map[string]string{"unfollowed": unfollowed, "left": inPriv, "emptied": emptied} {
		it := got[id]
		if it == nil {
			t.Errorf("%s thread: no removal record", name)
			continue
		}
		if it["membership"].(map[string]any)["following"] != false {
			t.Errorf("%s thread: still following: %v", name, it)
		}
	}
	if it := got[inPriv]; it != nil {
		raw, _ := json.Marshal(it)
		if strings.Contains(string(raw), "secret reply") || str(it, "root_message", "body") != "" || num(it, "thread", "reply_count") != 0 {
			t.Errorf("removal record for a left private channel shows its state: %s", raw)
		}
	}
	// a fresh device (cursor 0) gets no removal records
	_, got = syncFrom(0)
	for _, id := range []string{unfollowed, inPriv, emptied} {
		if got[id] != nil {
			t.Errorf("first sync carries a removal record for %s", id)
		}
	}
}

// The sender's own connections get message.created with client_msg_no, so a client whose
// HTTP response was lost still matches the message to its pending copy; nobody else does.
func TestCreatedFrameCarriesClientMsgNoForSender(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ac, bc := dialWS(t, ctx, a.bearer().token), dialWS(t, ctx, b.bearer().token)
	defer func() { _ = ac.CloseNow(); _ = bc.CloseNow() }()
	ar, br := readAll(ctx, ac), readAll(ctx, bc)
	no := uniq("c")
	a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": no, "body": "hi"}, 201)
	clientNo := func(f map[string]any) any {
		return f["data"].(map[string]any)["message"].(map[string]any)["client_msg_no"]
	}
	fa, fb := ar.next(frameOf("message.created", ch), 3*time.Second), br.next(frameOf("message.created", ch), 3*time.Second)
	if fa == nil || fb == nil {
		t.Fatal("message.created not delivered")
	}
	if clientNo(fa) != no {
		t.Errorf("sender's frame without its client_msg_no: %v", fa)
	}
	if clientNo(fb) != nil {
		t.Errorf("another member got the sender's client_msg_no: %v", fb)
	}
}

// Deleting a thread reply updates the thread's reply count, in the root's summary and in
// a thread.updated push to the conversation.
func TestDeletedReplyUpdatesThreadSummary(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	root := str(a.send(ch, "root").Body, "message", "id")
	b.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "one"}, 201)
	r2 := b.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "two"}, 201)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ac := dialWS(t, ctx, a.bearer().token)
	defer func() { _ = ac.CloseNow() }()
	ar := readAll(ctx, ac)
	b.mustOK("DELETE", "/api/v1/messages/"+str(r2.Body, "message", "id"), nil, 204)
	if n := num(a.mustOK("GET", "/api/v1/messages/"+root, nil, 200).Body, "message", "thread", "reply_count"); n != 1 {
		t.Errorf("reply_count after deleting one of two replies: %d", n)
	}
	f := ar.next(func(f map[string]any) bool { return f["type"] == "thread.updated" }, 3*time.Second)
	if f == nil || f["data"].(map[string]any)["reply_count"].(float64) != 1 {
		t.Fatalf("thread.updated after a deleted reply: %v", f)
	}
}

// Every change_seq comes from next_change_seq() (see migration 0019): a plain nextval would not mark
// the number as held, and sync could skip it.
func TestChangeSeqOnlyFromNextChangeSeq(t *testing.T) {
	banned := "nextval('" + "change_seq_global')"
	for _, dir := range []string{".", "../commercial"} {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			continue // the community export has no commercial code
		}
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err == nil && strings.Contains(string(b), banned) {
				t.Errorf("%s allocates change_seq with nextval; use next_change_seq()", p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
