package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func savedItems(c *client, q string) []map[string]any {
	c.t.Helper()
	var out []map[string]any
	for _, it := range list(c.mustOK("GET", "/api/v1/me/saved"+q, nil, 200).Body, "items") {
		out = append(out, it.(map[string]any))
	}
	return out
}

func savedIDs(c *client) []string {
	c.t.Helper()
	var out []string
	for _, id := range list(c.mustOK("GET", "/api/v1/me/saved/ids", nil, 200).Body, "message_ids") {
		out = append(out, id.(string))
	}
	return out
}

// TestSavedMessages: save, done, save again, remove; the list is per user.
func TestSavedMessages(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("private_channel", b)
	m1 := str(a.send(ch, "first").Body, "message", "id")
	m2 := str(b.send(ch, "second").Body, "message", "id")
	reply := str(a.mustOK("POST", "/api/v1/threads/"+m1+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "in thread"}, 201).Body, "message", "id")

	it := a.mustOK("PUT", "/api/v1/me/saved/"+m1, nil, 200).Body["item"].(map[string]any)
	if str(it, "message", "body") != "first" || it["done_at"] != nil || it["unavailable"] != nil || str(it, "conversation", "id") != ch {
		t.Fatalf("saved item: %v", it)
	}
	time.Sleep(5 * time.Millisecond) // distinct saved_at for the order below
	a.mustOK("PUT", "/api/v1/me/saved/"+m2, nil, 200)
	time.Sleep(5 * time.Millisecond)
	a.mustOK("PUT", "/api/v1/me/saved/"+reply, nil, 200)

	open := savedItems(a, "")
	if len(open) != 3 || open[0]["message_id"] != reply || open[2]["message_id"] != m1 {
		t.Fatalf("open, newest first: %v", open)
	}
	if open[0]["root_message_id"] != m1 || open[2]["root_message_id"] != nil {
		t.Fatalf("root_message_id: %v / %v", open[0]["root_message_id"], open[2]["root_message_id"])
	}
	if ids := savedIDs(a); len(ids) != 3 {
		t.Fatalf("ids: %v", ids)
	}
	// someone else's list is their own
	if n := len(savedItems(b, "")); n != 0 {
		t.Fatalf("b sees %d of a's items", n)
	}

	// pages
	p1 := a.mustOK("GET", "/api/v1/me/saved?limit=2", nil, 200)
	if len(list(p1.Body, "items")) != 2 || p1.Body["has_more"] != true {
		t.Fatalf("page 1: %s", p1.Raw)
	}
	p2 := a.mustOK("GET", "/api/v1/me/saved?limit=2&cursor="+str(p1.Body, "next_cursor"), nil, 200)
	if items := list(p2.Body, "items"); len(items) != 1 || items[0].(map[string]any)["message_id"] != m1 || p2.Body["has_more"] != false {
		t.Fatalf("page 2: %s", p2.Raw)
	}

	// done moves it to the done tab; saving again brings it back
	done := a.mustOK("PATCH", "/api/v1/me/saved/"+m2, map[string]any{"done": true}, 200).Body["item"].(map[string]any)
	if done["done_at"] == nil {
		t.Fatalf("done_at not set: %v", done)
	}
	if got := savedItems(a, "?state=done"); len(got) != 1 || got[0]["message_id"] != m2 {
		t.Fatalf("done tab: %v", got)
	}
	if len(savedItems(a, "")) != 2 || len(savedIDs(a)) != 2 {
		t.Fatal("a done item is still in progress")
	}
	if again := a.mustOK("PUT", "/api/v1/me/saved/"+m2, nil, 200).Body["item"].(map[string]any); again["done_at"] != nil {
		t.Fatalf("saving again should reopen: %v", again)
	}
	if open := savedItems(a, ""); open[0]["message_id"] != m2 {
		t.Fatalf("saved again should be on top: %v", open[0]["message_id"])
	}

	// remove; removing again is 404
	a.mustOK("DELETE", "/api/v1/me/saved/"+m2, nil, 204)
	if r := a.do("DELETE", "/api/v1/me/saved/"+m2, nil); r.Status != 404 {
		t.Fatalf("second delete: %d", r.Status)
	}
	if r := a.do("PATCH", "/api/v1/me/saved/"+m2, map[string]any{"done": true}); r.Status != 404 {
		t.Fatalf("patch removed: %d", r.Status)
	}
	if r := a.do("PATCH", "/api/v1/me/saved/"+m1, map[string]any{}); r.Status != 400 {
		t.Fatalf("patch without done: %d", r.Status)
	}
	if r := a.do("GET", "/api/v1/me/saved?state=later", nil); r.Status != 400 {
		t.Fatalf("bad state: %d", r.Status)
	}
}

// TestSavedPrivacy: only readable messages can be saved, and the list never shows content the
// owner can no longer read.
func TestSavedPrivacy(t *testing.T) {
	a, b, out := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "admin")
	ch := a.mkChannel("private_channel", b)
	secret := uniq("secret")
	m := str(a.send(ch, secret).Body, "message", "id")

	// not a member: same answer as a message that does not exist
	for method, body := range map[string]any{"PUT": map[string]any{}, "PATCH": map[string]any{"done": true}, "DELETE": nil} {
		if r := out.do(method, "/api/v1/me/saved/"+m, body); r.Status != 404 || strings.Contains(string(r.Raw), secret) {
			t.Fatalf("outsider %s: %d %s", method, r.Status, r.Raw)
		}
	}

	// public channel: readable without joining, so it can be saved
	pub := a.mkChannel("public_channel")
	pm := str(a.send(pub, "public note").Body, "message", "id")
	if it := out.mustOK("PUT", "/api/v1/me/saved/"+pm, nil, 200).Body["item"].(map[string]any); str(it, "message", "body") != "public note" {
		t.Fatalf("public save: %v", it)
	}

	// b saves, then leaves: the item stays, without content or the conversation
	b.mustOK("PUT", "/api/v1/me/saved/"+m, nil, 200)
	b.mustOK("POST", "/api/v1/conversations/"+ch+"/leave", nil, 204)
	r := b.mustOK("GET", "/api/v1/me/saved", nil, 200)
	if strings.Contains(string(r.Raw), secret) || strings.Contains(string(r.Raw), ch) {
		t.Fatalf("lost access, still sees content: %s", r.Raw)
	}
	it := list(r.Body, "items")[0].(map[string]any)
	if it["unavailable"] != "no_access" || it["message"] != nil || it["conversation"] != nil {
		t.Fatalf("placeholder: %v", it)
	}
	if r := b.do("PUT", "/api/v1/me/saved/"+m, nil); r.Status != 404 {
		t.Fatalf("save again without access: %d", r.Status)
	}
	// still tidy-able
	b.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"done": true}, 200)
	b.mustOK("DELETE", "/api/v1/me/saved/"+m, nil, 204)

	// deleted message: placeholder, no body; cannot be saved again
	a.mustOK("PUT", "/api/v1/me/saved/"+m, nil, 200)
	a.mustOK("DELETE", "/api/v1/messages/"+m, nil, 204)
	r = a.mustOK("GET", "/api/v1/me/saved", nil, 200)
	if strings.Contains(string(r.Raw), secret) {
		t.Fatalf("deleted message content in list: %s", r.Raw)
	}
	it = list(r.Body, "items")[0].(map[string]any)
	if it["unavailable"] != "deleted" || it["message"] != nil || str(it, "conversation", "id") != ch {
		t.Fatalf("deleted placeholder: %v", it)
	}
	if r := a.do("PUT", "/api/v1/me/saved/"+m, nil); r.Status != 409 || errCode(r) != "MESSAGE_DELETED" {
		t.Fatalf("save deleted: %d %s", r.Status, r.Raw)
	}
}

// TestSavedEvent: the owner's other devices hear about changes; nobody else does.
func TestSavedEvent(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	m := str(a.send(ch, "for later").Body, "message", "id")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	other := dialWS(t, ctx, a.bearer().token)
	defer func() { _ = other.CloseNow() }()
	spy := dialWS(t, ctx, b.bearer().token)
	defer func() { _ = spy.CloseNow() }()
	if fr := readFrame(t, ctx, other); fr["type"] != "hello" {
		t.Fatalf("first frame: %v", fr)
	}
	if fr := readFrame(t, ctx, spy); fr["type"] != "hello" {
		t.Fatalf("first frame: %v", fr)
	}

	a.mustOK("PUT", "/api/v1/me/saved/"+m, nil, 200)
	a.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"done": true}, 200)
	a.mustOK("DELETE", "/api/v1/me/saved/"+m, nil, 204)
	want := []string{"true false", "true true", "false false"}
	for i := 0; i < len(want); {
		fr := readFrame(t, ctx, other)
		if fr["type"] != "saved.updated" {
			continue
		}
		d := fr["data"].(map[string]any)
		got := strings.TrimSpace(strings.Join([]string{boolStr(d["saved"]), boolStr(d["done"])}, " "))
		if d["message_id"] != m || got != want[i] {
			t.Fatalf("event %d: %v, want %s", i, d, want[i])
		}
		i++
	}

	// b's connection: drain until a pong, and no saved.updated on the way
	if err := spy.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"end","data":{}}`)); err != nil {
		t.Fatal(err)
	}
	for {
		fr := readFrame(t, ctx, spy)
		if fr["type"] == "saved.updated" {
			t.Fatalf("another user received a saved event: %v", fr)
		}
		if fr["type"] == "pong" {
			break
		}
	}
}

func boolStr(v any) string {
	if v == true {
		return "true"
	}
	return "false"
}

// dueNow moves a reminder into the past, as if its time had come.
func dueNow(t *testing.T, user *client, msgID string) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(), `UPDATE saved_messages SET remind_at=now()-interval '1 second' WHERE user_id=$1 AND message_id=$2`, user.id, msgID); err != nil {
		t.Fatal(err)
	}
}

func savedRow(t *testing.T, user *client, msgID string) (remindAt, remindedAt *time.Time) {
	t.Helper()
	if err := testPool.QueryRow(context.Background(), `SELECT remind_at, reminded_at FROM saved_messages WHERE user_id=$1 AND message_id=$2`, user.id, msgID).Scan(&remindAt, &remindedAt); err != nil {
		t.Fatal(err)
	}
	return
}

// framesUntilPong sends a ping and returns every frame that arrives before the pong.
func framesUntilPong(t *testing.T, ctx context.Context, conn *websocket.Conn) []map[string]any {
	t.Helper()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"sync","data":{}}`)); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for {
		fr := readFrame(t, ctx, conn)
		if fr["type"] == "pong" {
			return out
		}
		out = append(out, fr)
	}
}

func frameTypes(frs []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, fr := range frs {
		d, _ := fr["data"].(map[string]any)
		if fr["type"] == "notify" {
			out["notify:"+str(d, "reason")] = d
		} else {
			out[fr["type"].(string)] = d
		}
	}
	return out
}

// TestReminders: set, move, go off once, cancel; access checked when due.
func TestReminders(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("private_channel", b)
	m := str(a.send(ch, "renew the certificate").Body, "message", "id")
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)

	// limits
	for _, bad := range []any{time.Now().Add(-2 * time.Hour).Format(time.RFC3339), time.Now().Add(400 * 24 * time.Hour).Format(time.RFC3339), "tomorrow"} {
		if r := a.do("PUT", "/api/v1/me/saved/"+m, map[string]any{"remind_at": bad}); r.Status != 400 {
			t.Fatalf("remind_at %v: %d", bad, r.Status)
		}
	}
	it := a.mustOK("PUT", "/api/v1/me/saved/"+m, map[string]any{"remind_at": at.Format(time.RFC3339)}, 200).Body["item"].(map[string]any)
	if str(it, "remind_at") == "" || it["reminded_at"] != nil {
		t.Fatalf("reminder not set: %v", it)
	}
	ids := a.mustOK("GET", "/api/v1/me/saved/ids", nil, 200).Body
	if rs := list(ids, "reminders"); len(rs) != 1 || rs[0].(map[string]any)["message_id"] != m {
		t.Fatalf("ids reminders: %v", ids)
	}
	// saving again without remind_at keeps the reminder
	if again := a.mustOK("PUT", "/api/v1/me/saved/"+m, nil, 200).Body["item"].(map[string]any); str(again, "remind_at") == "" {
		t.Fatalf("plain save dropped the reminder: %v", again)
	}
	// not due yet: nothing happens
	testSrv.fireReminders(context.Background())
	if _, fired := savedRow(t, a, m); fired != nil {
		t.Fatal("fired early")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, a.bearer().token)
	defer func() { _ = conn.CloseNow() }()
	readFrame(t, ctx, conn) // hello
	other := dialWS(t, ctx, b.bearer().token)
	defer func() { _ = other.CloseNow() }()
	readFrame(t, ctx, other)

	dueNow(t, a, m)
	testSrv.fireReminders(context.Background())
	got := frameTypes(framesUntilPong(t, ctx, conn))
	if d := got["notify:reminder"]; d == nil || d["message_id"] != m || str(d, "preview") != "renew the certificate" {
		t.Fatalf("no reminder notify: %v", got)
	}
	if d := got["saved.updated"]; d == nil || d["reminded_at"] == nil {
		t.Fatalf("no saved.updated with reminded_at: %v", got)
	}
	for k := range frameTypes(framesUntilPong(t, ctx, other)) {
		if k == "notify:reminder" || k == "saved.updated" {
			t.Fatalf("someone else heard about the reminder: %s", k)
		}
	}
	// once only
	testSrv.fireReminders(context.Background())
	if got := frameTypes(framesUntilPong(t, ctx, conn)); got["notify:reminder"] != nil {
		t.Fatal("reminder went off twice")
	}
	if list := savedItems(a, ""); list[0]["reminded_at"] == nil {
		t.Fatalf("list does not show it went off: %v", list[0])
	}

	// a new time resets it; done cancels it
	it = a.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"remind_at": at.Add(time.Hour).Format(time.RFC3339)}, 200).Body["item"].(map[string]any)
	if it["reminded_at"] != nil || str(it, "remind_at") == "" {
		t.Fatalf("moved reminder: %v", it)
	}
	it = a.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"done": true}, 200).Body["item"].(map[string]any)
	if it["remind_at"] != nil || it["done_at"] == nil {
		t.Fatalf("done should cancel the reminder: %v", it)
	}
	// a reminder on a done item reopens it; null cancels
	it = a.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"remind_at": at.Format(time.RFC3339)}, 200).Body["item"].(map[string]any)
	if it["done_at"] != nil {
		t.Fatalf("reminder should reopen: %v", it)
	}
	it = a.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"remind_at": nil}, 200).Body["item"].(map[string]any)
	if it["remind_at"] != nil || it["done_at"] != nil {
		t.Fatalf("cancel: %v", it)
	}
	if r := a.do("PATCH", "/api/v1/me/saved/"+m, map[string]any{"done": true, "remind_at": at.Format(time.RFC3339)}); r.Status != 400 {
		t.Fatalf("done with a reminder: %d", r.Status)
	}

	// do not disturb: it goes off (the list shows it) but nothing pops up
	a.mustOK("PATCH", "/api/v1/me/saved/"+m, map[string]any{"remind_at": at.Format(time.RFC3339)}, 200)
	framesUntilPong(t, ctx, conn)
	a.mustOK("PUT", "/api/v1/me/dnd", map[string]any{"minutes": 30}, 200)
	dueNow(t, a, m)
	testSrv.fireReminders(context.Background())
	got = frameTypes(framesUntilPong(t, ctx, conn))
	if got["notify:reminder"] != nil || got["saved.updated"] == nil {
		t.Fatalf("during do not disturb: %v", got)
	}
	a.mustOK("DELETE", "/api/v1/me/dnd", nil, 204)

	// lost access: cancelled, no notify, no content
	mb := str(a.send(ch, "for b").Body, "message", "id")
	b.mustOK("PUT", "/api/v1/me/saved/"+mb, map[string]any{"remind_at": at.Format(time.RFC3339)}, 200)
	b.mustOK("POST", "/api/v1/conversations/"+ch+"/leave", nil, 204)
	if r := b.do("PATCH", "/api/v1/me/saved/"+mb, map[string]any{"remind_at": at.Format(time.RFC3339)}); r.Status != 404 {
		t.Fatalf("new reminder without access: %d", r.Status)
	}
	dueNow(t, b, mb)
	testSrv.fireReminders(context.Background())
	if r, fired := savedRow(t, b, mb); r != nil || fired != nil {
		t.Fatalf("lost access, reminder not cancelled: %v %v", r, fired)
	}
	for k, d := range frameTypes(framesUntilPong(t, ctx, other)) {
		if k == "notify:reminder" {
			t.Fatalf("notified without access: %v", d)
		}
	}

	// deleted message: cancelled
	md := str(a.send(ch, "soon gone").Body, "message", "id")
	a.mustOK("PUT", "/api/v1/me/saved/"+md, map[string]any{"remind_at": at.Format(time.RFC3339)}, 200)
	a.mustOK("DELETE", "/api/v1/messages/"+md, nil, 204)
	dueNow(t, a, md)
	testSrv.fireReminders(context.Background())
	if r, _ := savedRow(t, a, md); r != nil {
		t.Fatal("reminder on a deleted message not cancelled")
	}
	if got := frameTypes(framesUntilPong(t, ctx, conn)); got["notify:reminder"] != nil {
		t.Fatal("notified about a deleted message")
	}
}
