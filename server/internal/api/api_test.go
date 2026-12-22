package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"server/internal/auth"
)

func TestLoginAndCSRF(t *testing.T) {
	u := mkUser(t, "member")
	if r := u.do("GET", "/api/v1/me", nil); r.Status != 200 || str(r.Body, "user", "email") != u.email {
		t.Fatalf("me: %d %s", r.Status, r.Raw)
	}
	// cookie auth without CSRF header must fail
	c := newClient(t)
	r := c.login(u.email, testPassword)
	if r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	csrf := c.csrf
	c.csrf = ""
	if r := c.do("PATCH", "/api/v1/me", map[string]any{"title": "x"}); r.Status != 403 || errCode(r) != "CSRF_INVALID" {
		t.Fatalf("missing csrf: %d %s", r.Status, r.Raw)
	}
	c.csrf = "wrong"
	if r := c.do("PATCH", "/api/v1/me", map[string]any{"title": "x"}); errCode(r) != "CSRF_INVALID" {
		t.Fatalf("wrong csrf: %s", r.Raw)
	}
	c.csrf = csrf
	if r := c.do("PATCH", "/api/v1/me", map[string]any{"title": "x"}); r.Status != 200 {
		t.Fatalf("with csrf: %d %s", r.Status, r.Raw)
	}
	// a foreign Origin is rejected
	req, _ := http.NewRequest("PATCH", testHTTP.URL+"/api/v1/me", strings.NewReader(`{"title":"y"}`))
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("X-CSRF-Token", csrf)
	res, _ := c.http.Do(req)
	if res.StatusCode != 403 {
		t.Fatalf("evil origin: %d", res.StatusCode)
	}
	// bad credentials do not reveal which part was wrong
	if r := newClient(t).login(u.email, "nope"); r.Status != 401 || errCode(r) != "INVALID_CREDENTIALS" {
		t.Fatalf("bad password: %s", r.Raw)
	}
	if r := newClient(t).login("nobody@example.com", "nope"); errCode(r) != "INVALID_CREDENTIALS" {
		t.Fatalf("unknown user: %s", r.Raw)
	}
	// unauthenticated access
	if r := newClient(t).do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("anon: %d", r.Status)
	}
	// logout invalidates the session
	c.mustOK("POST", "/api/v1/auth/logout", nil, 204)
	if r := c.do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("after logout: %d", r.Status)
	}
}

func TestMustChangePasswordFlow(t *testing.T) {
	needDB(t)
	email := uniq("owner") + "@example.com"
	pw, err := CreateOwner(context.Background(), testPool, email, "Test Workspace")
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(t)
	r := c.login(email, pw)
	if r.Status != 200 || r.Body["must_change_password"] != true {
		t.Fatalf("login: %s", r.Raw)
	}
	if r := c.do("GET", "/api/v1/conversations/browse", nil); errCode(r) != "PASSWORD_CHANGE_REQUIRED" {
		t.Fatalf("gate: %s", r.Raw)
	}
	if r := c.do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Fatalf("me allowed: %s", r.Raw)
	}
	if r := c.do("POST", "/api/v1/auth/password/change", map[string]any{"current_password": pw, "new_password": "short"}); errCode(r) != "PASSWORD_POLICY_VIOLATION" {
		t.Fatalf("policy: %s", r.Raw)
	}
	c.mustOK("POST", "/api/v1/auth/password/change", map[string]any{"current_password": pw, "new_password": testPassword}, 204)
	if r := c.do("GET", "/api/v1/conversations/browse", nil); r.Status != 200 {
		t.Fatalf("after change: %s", r.Raw)
	}
}

// Privacy: neither admins nor owners can read private channels or DMs through any read endpoint.
func TestAdminCannotReadPrivate(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	admin, owner := mkUser(t, "admin"), mkUser(t, "owner")
	const secret = "zebracrossing-secret"
	priv := a.mkChannel("private_channel", b)
	m := a.send(priv, "the "+secret+" is here")
	msgID := str(m.Body, "message", "id")
	a.mustOK("PUT", "/api/v1/messages/"+msgID+"/reactions/%F0%9F%91%8D", nil, 204)
	a.mustOK("PUT", "/api/v1/conversations/"+priv+"/pins/"+msgID, nil, 204)
	rep := a.mustOK("POST", "/api/v1/threads/"+msgID+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": secret + " reply"}, 201)
	dm := a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": b.id}, 201)
	dmID := str(dm.Body, "conversation", "id")
	dmMsg := a.send(dmID, secret+" in dm")
	dmMsgID := str(dmMsg.Body, "message", "id")

	for _, who := range []*client{admin, owner} {
		for _, id := range []string{priv, dmID} {
			for _, p := range []string{"", "/messages", "/events?after_version=0", "/members", "/pins", "/files", "/messages?around_seq=1"} {
				r := who.do("GET", "/api/v1/conversations/"+id+p, nil)
				if r.Status != 404 || errCode(r) != "NOT_FOUND" {
					t.Errorf("%s GET %s%s: %d %s", who.role, id, p, r.Status, r.Raw)
				}
			}
			if r := who.do("POST", "/api/v1/conversations/"+id+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x"}); r.Status != 404 {
				t.Errorf("%s post: %d", who.role, r.Status)
			}
			if r := who.do("POST", "/api/v1/conversations/"+id+"/join", nil); r.Status != 404 {
				t.Errorf("%s join: %d", who.role, r.Status)
			}
		}
		for _, mid := range []string{msgID, dmMsgID} {
			for _, p := range []string{"", "/reactions"} {
				if r := who.do("GET", "/api/v1/messages/"+mid+p, nil); r.Status != 404 {
					t.Errorf("%s GET message %s: %d", who.role, p, r.Status)
				}
			}
		}
		rid := str(rep.Body, "message", "id")
		for _, p := range []string{"/api/v1/threads/" + msgID, "/api/v1/threads/" + msgID + "/messages", "/api/v1/threads/" + msgID + "/events?after_version=0", "/api/v1/messages/" + rid} {
			if r := who.do("GET", p, nil); r.Status != 404 {
				t.Errorf("%s GET %s: %d", who.role, p, r.Status)
			}
		}
		if r := who.do("PUT", "/api/v1/messages/"+msgID+"/reactions/%F0%9F%91%8D", nil); r.Status != 404 {
			t.Errorf("react: %d", r.Status)
		}
		if r := who.do("DELETE", "/api/v1/messages/"+dmMsgID, nil); r.Status != 404 {
			t.Errorf("admin delete dm msg: %d", r.Status)
		}
		if r := who.do("DELETE", "/api/v1/messages/"+msgID, nil); r.Status != 404 {
			t.Errorf("admin delete private msg: %d", r.Status)
		}
		for _, p := range []string{"/api/v1/search/messages?q=" + secret, "/api/v1/search/files?q=" + secret, "/api/v1/search/quick?q=chan"} {
			r := who.do("GET", p, nil)
			if r.Status != 200 {
				t.Fatalf("%s: %d", p, r.Status)
			}
			if bytes.Contains(r.Raw, []byte(secret)) || bytes.Contains(r.Raw, []byte(priv)) {
				t.Errorf("%s leaks private data: %s", p, r.Raw)
			}
		}
		// the sync feed only contains the caller's own conversations
		sync := who.mustOK("GET", "/api/v1/sync/conversations?cursor=0&limit=200", nil, 200)
		for _, it := range list(sync.Body, "items") {
			cid := str(it, "conversation", "id")
			if cid == priv || cid == dmID {
				t.Errorf("sync exposes %s to %s", cid, who.role)
			}
		}
		// admin listing: metadata only
		ad := who.mustOK("GET", "/api/v1/admin/conversations?type=private_channel&q="+str(m.Body, "message", "conversation_id")[:0], nil, 200)
		var found map[string]any
		for _, it := range list(ad.Body, "items") {
			if str(it, "id") == priv {
				found = it.(map[string]any)
			}
		}
		if found == nil {
			t.Fatal("private channel missing from admin metadata list")
		}
		for k := range found {
			switch k {
			case "id", "type", "name", "member_count", "created_by", "created_at", "archived_at":
			default:
				t.Errorf("admin list exposes field %q of a private channel", k)
			}
		}
		for _, it := range list(ad.Body, "items") {
			if str(it, "id") == dmID {
				t.Error("DMs must not appear in the admin list")
			}
		}
	}
	// but an admin can read public channels like any member
	pub := a.mkChannel("public_channel")
	a.send(pub, "hello public")
	if r := admin.do("GET", "/api/v1/conversations/"+pub+"/messages", nil); r.Status != 200 {
		t.Errorf("public read: %d", r.Status)
	}
	// and delete others' messages in public channels (audited), but not in private ones
	pm := a.send(pub, "to be moderated")
	admin.mustOK("DELETE", "/api/v1/messages/"+str(pm.Body, "message", "id"), nil, 204)
	ar := admin.mustOK("GET", "/api/v1/admin/audit?action=message.admin_delete", nil, 200)
	if len(list(ar.Body, "items")) == 0 {
		t.Error("admin delete not audited")
	}
	if bytes.Contains(ar.Raw, []byte("to be moderated")) {
		t.Error("audit contains message body")
	}
}

func TestSendSeqAndIdempotency(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	const n = 30
	var wg sync.WaitGroup
	seqs := make(chan int64, n*2)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			who := a
			if i%2 == 1 {
				who = b
			}
			r := who.send(ch, fmt.Sprintf("m%d", i))
			seqs <- num(r.Body, "message", "seq")
		}(i)
	}
	wg.Wait()
	close(seqs)
	seen := map[int64]bool{}
	for s := range seqs {
		seen[s] = true
	}
	for i := int64(1); i <= n; i++ {
		if !seen[i] {
			t.Fatalf("seq %d missing: seqs must be 1..%d contiguous: %v", i, n, seen)
		}
	}
	// idempotent retry: same client_msg_no returns the same message with 200
	body := map[string]any{"client_msg_no": "retry-1", "body": "once"}
	first := a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", body, 201)
	second := a.do("POST", "/api/v1/conversations/"+ch+"/messages", body)
	if second.Status != 200 || second.Header.Get("Idempotent-Replay") != "true" || str(second.Body, "message", "id") != str(first.Body, "message", "id") {
		t.Fatalf("replay: %d %s", second.Status, second.Raw)
	}
	h := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages?limit=200", nil, 200)
	if got := len(list(h.Body, "items")); got != n+1 {
		t.Fatalf("history has %d messages, want %d", got, n+1)
	}
	// a different sender may reuse the same client_msg_no
	if r := b.do("POST", "/api/v1/conversations/"+ch+"/messages", body); r.Status != 201 {
		t.Fatalf("other sender same cmn: %d", r.Status)
	}
	// validation
	if r := a.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": "x"}); errCode(r) != "VALIDATION_FAILED" {
		t.Fatalf("empty body: %s", r.Raw)
	}
	if r := a.do("GET", "/api/v1/conversations/"+ch+"/messages?after_seq=-1", nil); errCode(r) != "INVALID_SEQ_RANGE" {
		t.Fatalf("negative after_seq: %s", r.Raw)
	}
	if r := a.do("GET", "/api/v1/conversations/"+ch+"/messages?after_seq=5&before_seq=3", nil); errCode(r) != "INVALID_SEQ_RANGE" {
		t.Fatalf("reversed range: %s", r.Raw)
	}
	// paging: limit+1 look-ahead and around_seq
	p1 := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages?limit=10", nil, 200)
	if p1.Body["has_more"] != true || num(list(p1.Body, "items")[0], "seq") != n+2-9 {
		t.Fatalf("latest page: %s", p1.Raw)
	}
	all := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages?after_seq=0&limit=5", nil, 200)
	if num(list(all.Body, "items")[0], "seq") != 1 || all.Body["has_more"] != true {
		t.Fatalf("after_seq=0: %s", all.Raw)
	}
	ar := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages?around_seq=10&limit=6", nil, 200)
	if _, ok := ar.Body["has_more_before"]; !ok || len(list(ar.Body, "items")) != 6 {
		t.Fatalf("around: %s", ar.Raw)
	}
}

func TestWebhookIdempotencyAndPosting(t *testing.T) {
	admin, a := mkUser(t, "admin"), mkUser(t, "member")
	ch := admin.mkChannel("public_channel", a)
	if r := a.do("POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "ci"}); r.Status != 403 {
		t.Fatalf("member default must not create: %d", r.Status)
	}
	wr := admin.mustOK("POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "ci", "display_name": "CI Bot"}, 201)
	url := str(wr.Body, "url")
	path := url[strings.Index(url, "/hooks/"):]
	post := func(body string, hdr map[string]string) resp {
		return newClient(t).doReader("POST", path, strings.NewReader(body), "application/json", hdr)
	}
	r1 := post(`{"text":"build ok [@all](mention:channel)","client_msg_no":"b-1"}`, nil)
	if r1.Status != 201 || num(r1.Body, "seq") < 1 {
		t.Fatalf("hook: %d %s", r1.Status, r1.Raw)
	}
	r2 := post(`{"text":"build ok [@all](mention:channel)","client_msg_no":"b-1"}`, nil)
	if r2.Status != 200 || str(r2.Body, "message_id") != str(r1.Body, "message_id") {
		t.Fatalf("hook replay: %d %s", r2.Status, r2.Raw)
	}
	r3 := post(`{"text":"second"}`, nil)
	if num(r3.Body, "seq") != num(r1.Body, "seq")+1 {
		t.Fatalf("seq not contiguous: %s %s", r1.Raw, r3.Raw)
	}
	m := a.mustOK("GET", "/api/v1/messages/"+str(r1.Body, "message_id"), nil, 200)
	if str(m.Body, "message", "sender_kind") != "integration" || str(m.Body, "message", "integration", "display_name") != "CI Bot" {
		t.Fatalf("sender: %s", m.Raw)
	}
	if mm := m.Body["message"].(map[string]any)["mentions"].(map[string]any); mm["channel"] != false {
		t.Fatalf("webhook must not parse @channel: %s", m.Raw)
	}
	if r := post(`{"text":"x","display_name":"Evil"}`, nil); r.Status != 400 {
		t.Fatalf("unknown field: %d", r.Status)
	}
	if r := newClient(t).doReader("POST", "/hooks/not-a-token", strings.NewReader(`{"text":"x"}`), "application/json", nil); r.Status != 404 {
		t.Fatalf("bad token: %d", r.Status)
	}
	calls := admin.mustOK("GET", "/api/v1/admin/webhooks/"+str(wr.Body, "webhook", "id")+"/calls", nil, 200)
	if len(list(calls.Body, "items")) < 3 {
		t.Fatalf("calls: %s", calls.Raw)
	}
	admin.mustOK("POST", "/api/v1/webhooks/"+str(wr.Body, "webhook", "id")+"/revoke", nil, 204)
	if r := post(`{"text":"x"}`, nil); r.Status != 404 {
		t.Fatalf("revoked: %d", r.Status)
	}
	// members may create webhooks once the workspace allows it
	admin.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"webhook_creators": "members"}, 200)
	defer admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"webhook_creators": "admins"})
	if r := a.do("POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "x"}); r.Status != 403 {
		t.Fatalf("non-manager member: %d", r.Status)
	}
}

// syncState returns conversation id -> (last_seq, event_version, change_seq) from a full sync.
func fullSync(t *testing.T, c *client) map[string]map[string]any {
	out := map[string]map[string]any{}
	cursor := int64(0)
	for i := 0; i < 100; i++ {
		r := c.mustOK("GET", fmt.Sprintf("/api/v1/sync/conversations?cursor=%d&limit=3", cursor), nil, 200)
		for _, it := range list(r.Body, "items") {
			out[str(it, "conversation", "id")] = it.(map[string]any)
		}
		cursor = num(r.Body, "next_cursor")
		if r.Body["done"] == true {
			return out
		}
	}
	t.Fatal("sync never finished")
	return nil
}

func TestEditAndReactionBumpVersions(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("private_channel", b)
	m := a.send(ch, "first")
	id := str(m.Body, "message", "id")
	before := fullSync(t, b)[ch]
	cs0, ev0 := num(before, "conversation", "change_seq"), num(before, "conversation", "event_version")

	e := a.mustOK("PATCH", "/api/v1/messages/"+id, map[string]any{"body": "first (edited)"}, 200)
	if num(e.Body, "message", "seq") != 1 || str(e.Body, "message", "edited_at") == "" {
		t.Fatalf("edit keeps seq: %s", e.Raw)
	}
	mid := fullSync(t, b)[ch]
	if num(mid, "conversation", "event_version") != ev0+1 || num(mid, "conversation", "change_seq") <= cs0 {
		t.Fatalf("edit must bump event_version and change_seq: %v -> %v", before, mid)
	}
	b.mustOK("PUT", "/api/v1/messages/"+id+"/reactions/%F0%9F%8E%89", nil, 204)
	b.mustOK("PUT", "/api/v1/messages/"+id+"/reactions/%F0%9F%8E%89", nil, 204) // idempotent
	after := fullSync(t, a)[ch]
	if num(after, "conversation", "event_version") != ev0+2 || num(after, "conversation", "change_seq") <= num(mid, "conversation", "change_seq") {
		t.Fatalf("reaction must bump versions: %v", after)
	}
	ev := a.mustOK("GET", "/api/v1/conversations/"+ch+"/events?after_version=0", nil, 200)
	items := list(ev.Body, "items")
	if ev.Body["done"] != true || len(items) != 1 || num(items[0], "version") != ev0+2 || str(items[0], "message", "body") != "first (edited)" {
		t.Fatalf("events merge into one item with current state: %s", ev.Raw)
	}
	rs := list(items[0].(map[string]any)["message"], "reactions")
	if len(rs) != 1 || num(rs[0], "count") != 1 {
		t.Fatalf("reactions: %s", ev.Raw)
	}
	// non-authors cannot edit; deleted messages cannot be edited or reacted to
	if r := b.do("PATCH", "/api/v1/messages/"+id, map[string]any{"body": "hack"}); r.Status != 403 {
		t.Fatalf("edit others: %d", r.Status)
	}
	a.mustOK("DELETE", "/api/v1/messages/"+id, nil, 204)
	if r := a.do("PATCH", "/api/v1/messages/"+id, map[string]any{"body": "x"}); errCode(r) != "MESSAGE_DELETED" {
		t.Fatalf("edit deleted: %s", r.Raw)
	}
	if r := b.do("PUT", "/api/v1/messages/"+id+"/reactions/%F0%9F%8E%89", nil); errCode(r) != "MESSAGE_DELETED" {
		t.Fatalf("react deleted: %s", r.Raw)
	}
	h := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages", nil, 200)
	first := list(h.Body, "items")[0]
	if str(first, "body") != "" || str(first, "deleted_at") == "" || num(first, "seq") != 1 {
		t.Fatalf("deleted placeholder keeps its seq: %s", h.Raw)
	}
}

func TestUnreadExcludesSelfAndThreadReplies(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	m1 := a.send(ch, "one")
	a.send(ch, "two")
	b.send(ch, "mine")                            // not unread for b
	a.send(ch, "hey [@B](mention:user:"+b.id+")") // mention for b
	a.mustOK("POST", "/api/v1/threads/"+str(m1.Body, "message", "id")+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "in thread"}, 201)

	it := fullSync(t, b)[ch]
	if got := num(it, "membership", "unread_count"); got != 3 {
		t.Fatalf("b unread = %d, want 3 (two + hey, not own, not thread reply): %v", got, it)
	}
	if got := num(it, "membership", "mention_count"); got != 1 {
		t.Fatalf("b mentions = %d", got)
	}
	// the sender's own messages never count for the sender; b's message does for a
	if got := num(fullSync(t, a)[ch], "membership", "unread_count"); got != 1 {
		t.Fatalf("a unread = %d, want 1", got)
	}
	r := b.mustOK("POST", "/api/v1/conversations/"+ch+"/read", map[string]any{"last_read_seq": 100}, 200)
	if num(r.Body, "unread_count") != 0 || num(r.Body, "last_read_seq") != 4 {
		t.Fatalf("read clamps to last_seq: %s", r.Raw)
	}
	// read never moves backwards, only "mark unread" does
	r = b.mustOK("POST", "/api/v1/conversations/"+ch+"/read", map[string]any{"last_read_seq": 1}, 200)
	if num(r.Body, "last_read_seq") != 4 {
		t.Fatalf("read moved backwards: %s", r.Raw)
	}
	r = b.mustOK("POST", "/api/v1/conversations/"+ch+"/unread", map[string]any{"from_seq": 4}, 200)
	if num(r.Body, "last_read_seq") != 3 || num(r.Body, "unread_count") != 1 {
		t.Fatalf("mark unread: %s", r.Raw)
	}
}

func TestSyncPaginationEndsWithDone(t *testing.T) {
	a := mkUser(t, "member")
	var ids []string
	for i := 0; i < 7; i++ {
		ids = append(ids, a.mkChannel("public_channel"))
	}
	cursor, pages, seen := int64(0), 0, map[string]bool{}
	for {
		r := a.mustOK("GET", fmt.Sprintf("/api/v1/sync/conversations?cursor=%d&limit=3", cursor), nil, 200)
		pages++
		for _, it := range list(r.Body, "items") {
			seen[str(it, "conversation", "id")] = true
		}
		if r.Body["done"] == true {
			if next := num(r.Body, "next_cursor"); next < cursor {
				t.Fatal("cursor went backwards")
			}
			cursor = num(r.Body, "next_cursor")
			break
		}
		if len(list(r.Body, "items")) == 0 {
			t.Fatal("non-final page must not be empty")
		}
		cursor = num(r.Body, "next_cursor")
		if pages > 10 {
			t.Fatal("did not finish")
		}
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatalf("conversation %s missing from sync", id)
		}
	}
	if pages < 3 {
		t.Fatalf("expected several pages, got %d", pages)
	}
	// an up-to-date client gets an empty final page with done=true
	r := a.mustOK("GET", fmt.Sprintf("/api/v1/sync/conversations?cursor=%d", cursor), nil, 200)
	if r.Body["done"] != true || len(list(r.Body, "items")) != 0 || num(r.Body, "next_cursor") != cursor {
		t.Fatalf("empty page: %s", r.Raw)
	}
	// leaving yields a tombstone
	a.mustOK("POST", "/api/v1/conversations/"+ids[0]+"/leave", nil, 204)
	r = a.mustOK("GET", fmt.Sprintf("/api/v1/sync/conversations?cursor=%d", cursor), nil, 200)
	its := list(r.Body, "items")
	if len(its) != 1 || str(its[0], "membership", "left_at") == "" {
		t.Fatalf("tombstone: %s", r.Raw)
	}
	if r := a.do("GET", "/api/v1/sync/conversations?cursor=abc", nil); errCode(r) != "INVALID_CURSOR" {
		t.Fatalf("bad cursor: %s", r.Raw)
	}
}

func TestSearchPermissionFilter(t *testing.T) {
	a, b, c := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	tok := uniq("quokka")
	priv := a.mkChannel("private_channel", b)
	pub := a.mkChannel("public_channel")
	a.send(priv, "private "+tok)
	a.send(pub, "public "+tok)
	count := func(who *client) int {
		return len(list(who.mustOK("GET", "/api/v1/search/messages?q="+tok, nil, 200).Body, "items"))
	}
	if count(a) != 2 || count(b) != 2 || count(c) != 1 {
		t.Fatalf("a=%d b=%d c=%d, want 2 2 1", count(a), count(b), count(c))
	}
	// substring (trigram) matching and short query
	if len(list(c.mustOK("GET", "/api/v1/search/messages?q="+tok[2:], nil, 200).Body, "items")) != 1 {
		t.Fatal("substring search failed")
	}
	if r := c.do("GET", "/api/v1/search/messages?q=a", nil); errCode(r) != "QUERY_TOO_SHORT" {
		t.Fatalf("short: %s", r.Raw)
	}
	// a single Chinese character is a word: it is searched, by substring
	han := string([]rune{0x4e00 + rune(time.Now().UnixNano()%20000)})
	a.send(pub, "order "+han+" "+uniq("han"))
	if hits := list(a.mustOK("GET", "/api/v1/search/messages?q="+url.QueryEscape(han), nil, 200).Body, "items"); len(hits) == 0 {
		t.Fatal("single Han character found nothing")
	}
	if r := c.do("GET", "/api/v1/search/files?q=x", nil); errCode(r) != "QUERY_TOO_SHORT" {
		t.Fatalf("short file search: %s", r.Raw)
	}
	// % and _ are escaped
	if len(list(c.mustOK("GET", "/api/v1/search/messages?q=%25%25", nil, 200).Body, "items")) != 0 {
		t.Fatal("wildcards must be literal")
	}
	// after leaving a private channel its messages disappear from search
	b.mustOK("POST", "/api/v1/conversations/"+priv+"/leave", nil, 204)
	if count(b) != 1 {
		t.Fatalf("after leave b=%d", count(b))
	}
}

func TestThreads(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	root := a.send(ch, "root")
	rid := str(root.Body, "message", "id")
	r1 := b.mustOK("POST", "/api/v1/threads/"+rid+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "reply one", "also_to_channel": true}, 201)
	if num(r1.Body, "message", "seq") != 1 || r1.Body["broadcast_message"] == nil || num(r1.Body, "thread", "reply_count") != 1 {
		t.Fatalf("first reply: %s", r1.Raw)
	}
	if str(r1.Body, "message", "stream_id") != rid || num(r1.Body, "broadcast_message", "seq") != 2 {
		t.Fatalf("stream ids: %s", r1.Raw)
	}
	b.mustOK("POST", "/api/v1/threads/"+rid+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "reply two"}, 201)
	// replies cannot be nested
	if r := a.do("POST", "/api/v1/threads/"+str(r1.Body, "message", "id")+"/messages", map[string]any{"client_msg_no": uniq("t"), "body": "x"}); errCode(r) != "THREAD_NESTING_NOT_ALLOWED" {
		t.Fatalf("nesting: %s", r.Raw)
	}
	th := a.mustOK("GET", "/api/v1/threads/"+rid, nil, 200)
	if num(th.Body, "thread", "reply_count") != 2 || num(th.Body, "thread", "last_seq") != 2 || th.Body["membership"].(map[string]any)["following"] != true {
		t.Fatalf("thread: %s", th.Raw) // root author auto-follows
	}
	h := a.mustOK("GET", "/api/v1/threads/"+rid+"/messages", nil, 200)
	if len(list(h.Body, "items")) != 2 {
		t.Fatalf("thread history: %s", h.Raw)
	}
	top := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages", nil, 200)
	if len(list(top.Body, "items")) != 2 { // root + broadcast, no thread replies
		t.Fatalf("top-level history must not contain replies: %s", top.Raw)
	}
	if num(list(top.Body, "items")[0], "thread", "reply_count") != 2 {
		t.Fatalf("root summary: %s", top.Raw)
	}
	// my threads + sync
	mt := a.mustOK("GET", "/api/v1/me/threads", nil, 200)
	if len(list(mt.Body, "items")) != 1 || num(list(mt.Body, "items")[0], "membership", "unread_count") != 2 {
		t.Fatalf("me/threads: %s", mt.Raw)
	}
	a.mustOK("POST", "/api/v1/threads/"+rid+"/read", map[string]any{"last_read_seq": 2}, 200)
	if len(list(a.mustOK("GET", "/api/v1/me/threads?unread_only=true", nil, 200).Body, "items")) != 0 {
		t.Fatal("unread_only must hide read threads")
	}
	s := a.mustOK("GET", "/api/v1/sync/threads?cursor=0", nil, 200)
	if s.Body["done"] != true || len(list(s.Body, "items")) != 1 || num(list(s.Body, "items")[0], "change_seq") == 0 {
		t.Fatalf("sync/threads: %s", s.Raw)
	}
	a.mustOK("PUT", "/api/v1/threads/"+rid+"/follow", map[string]any{"following": false}, 200)
	if len(list(a.mustOK("GET", "/api/v1/me/threads", nil, 200).Body, "items")) != 0 {
		t.Fatal("unfollowed thread must leave my threads")
	}
	// the thread summary bumps the parent's event_version (visible through sync)
	if num(fullSync(t, a)[ch], "conversation", "event_version") < 2 {
		t.Fatal("thread summary must bump parent event_version")
	}
}

func TestDMsGroupsAndMembership(t *testing.T) {
	a, b, c, d := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	r1 := a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": b.id}, 201)
	r2 := b.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": a.id}, 200)
	if str(r1.Body, "conversation", "id") != str(r2.Body, "conversation", "id") {
		t.Fatal("one DM per pair")
	}
	self := a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": a.id}, 201)
	if num(self.Body, "conversation", "member_count") != 1 {
		t.Fatalf("self dm: %s", self.Raw)
	}
	g := a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "group_dm", "user_ids": []string{b.id, c.id}}, 201)
	gid := str(g.Body, "conversation", "id")
	if r := a.do("POST", "/api/v1/conversations/"+gid+"/members", map[string]any{"user_ids": []string{d.id}}); r.Status != 409 || errCode(r) != "CONVERSATION_MEMBERS_FIXED" {
		t.Fatalf("group add: %s", r.Raw)
	}
	if r := a.do("DELETE", "/api/v1/conversations/"+gid+"/members/"+b.id, nil); errCode(r) != "CONVERSATION_MEMBERS_FIXED" {
		t.Fatalf("group remove: %s", r.Raw)
	}
	if r := a.do("POST", "/api/v1/conversations", map[string]any{"type": "group_dm", "user_ids": []string{b.id}}); r.Status != 400 {
		t.Fatalf("group of two: %d", r.Status)
	}
	// channels: names are unique case-insensitively, join/leave, manager rights
	name := uniq("Team")
	a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": name}, 201)
	if r := b.do("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": strings.ToLower(name)}); errCode(r) != "CHANNEL_NAME_TAKEN" {
		t.Fatalf("name taken: %s", r.Raw)
	}
	pub := a.mkChannel("public_channel")
	if r := b.do("POST", "/api/v1/conversations/"+pub+"/messages", map[string]any{"client_msg_no": "x", "body": "hi"}); errCode(r) != "NOT_A_MEMBER" {
		t.Fatalf("non-member write: %s", r.Raw)
	}
	b.mustOK("POST", "/api/v1/conversations/"+pub+"/join", nil, 200)
	b.send(pub, "now i can")
	if r := b.do("PATCH", "/api/v1/conversations/"+pub, map[string]any{"name": "renamed"}); r.Status != 403 {
		t.Fatalf("non-manager rename: %d", r.Status)
	}
	b.mustOK("PATCH", "/api/v1/conversations/"+pub, map[string]any{"topic": "anyone can set topics"}, 200)
	a.mustOK("POST", "/api/v1/conversations/"+pub+"/archive", nil, 200)
	if r := b.do("POST", "/api/v1/conversations/"+pub+"/messages", map[string]any{"client_msg_no": "y", "body": "hi"}); errCode(r) != "CONVERSATION_ARCHIVED" {
		t.Fatalf("archived: %s", r.Raw)
	}
	br := a.mustOK("GET", "/api/v1/conversations/browse?joined=all&limit=100", nil, 200)
	if len(list(br.Body, "items")) == 0 {
		t.Fatal("browse empty")
	}
	// private channel invites obey channel_invite_scope
	priv := a.mkChannel("private_channel", b)
	b.mustOK("POST", "/api/v1/conversations/"+priv+"/members", map[string]any{"user_ids": []string{c.id}}, 200)
	if r := d.do("GET", "/api/v1/conversations/"+priv, nil); r.Status != 404 {
		t.Fatalf("outsider: %d", r.Status)
	}
	// membership settings
	mm := a.mustOK("PATCH", "/api/v1/conversations/"+priv+"/membership", map[string]any{"starred": true, "notify_level": "all"}, 200)
	if mm.Body["membership"].(map[string]any)["starred"] != true {
		t.Fatalf("membership: %s", mm.Raw)
	}
}

func TestTOTPUnit(t *testing.T) {
	// RFC 6238 appendix B, SHA-1: T=59s gives 94287082; the 6-digit code is its low 6 digits.
	secret := []byte("12345678901234567890")
	if got := auth.TOTPCode(secret, 59/30); got != "287082" {
		t.Fatalf("RFC 6238 vector: %s", got)
	}
	if got := auth.TOTPCode(secret, 1111111109/30); got != "081804" {
		t.Fatalf("RFC 6238 vector 2: %s", got)
	}
	now := time.Unix(1234567890, 0)
	if _, ok := auth.VerifyTOTP(secret, auth.TOTPCode(secret, auth.TOTPStep(now)+1), now); !ok {
		t.Fatal("one step of clock skew must be accepted")
	}
	if _, ok := auth.VerifyTOTP(secret, auth.TOTPCode(secret, auth.TOTPStep(now)+3), now); ok {
		t.Fatal("three steps away must be rejected")
	}
	if _, ok := auth.VerifyTOTP(secret, "12345", now); ok {
		t.Fatal("short code")
	}
}

func TestTOTPFlowReplayAndRecovery(t *testing.T) {
	u := mkUser(t, "member")
	setup := u.mustOK("POST", "/api/v1/auth/2fa/setup", nil, 200)
	if !strings.HasPrefix(str(setup.Body, "otpauth_uri"), "otpauth://totp/") {
		t.Fatal(string(setup.Raw))
	}
	secret, err := b32decode(str(setup.Body, "secret"))
	if err != nil {
		t.Fatal(err)
	}
	if r := u.do("POST", "/api/v1/auth/2fa/enable", map[string]any{"code": "000000"}); errCode(r) != "TOTP_INVALID" {
		t.Fatalf("bad code: %s", r.Raw)
	}
	step := auth.TOTPStep(time.Now())
	en := u.mustOK("POST", "/api/v1/auth/2fa/enable", map[string]any{"code": auth.TOTPCode(secret, step)}, 200)
	codes := list(en.Body, "recovery_codes")
	if len(codes) != 10 {
		t.Fatalf("recovery codes: %s", en.Raw)
	}
	// password login now needs a second step
	c := newClient(t)
	r := c.login(u.email, testPassword)
	if str(r.Body, "status") != "totp_required" || str(r.Body, "challenge") == "" {
		t.Fatalf("totp_required: %s", r.Raw)
	}
	challenge := str(r.Body, "challenge")
	// the step used for enabling cannot be replayed
	if r := c.do("POST", "/api/v1/auth/login/totp", map[string]any{"challenge": challenge, "code": auth.TOTPCode(secret, step)}); errCode(r) != "TOTP_INVALID" {
		t.Fatalf("replay of enable step must fail: %s", r.Raw)
	}
	good := auth.TOTPCode(secret, step+1)
	r = c.do("POST", "/api/v1/auth/login/totp", map[string]any{"challenge": challenge, "code": good, "client": "web"})
	if r.Status != 200 || str(r.Body, "user", "email") != u.email {
		t.Fatalf("totp login: %s", r.Raw)
	}
	// the challenge is single use, and the same code can never be used again
	r = newClient(t).login(u.email, testPassword)
	ch2 := str(r.Body, "challenge")
	if r := newClient(t).do("POST", "/api/v1/auth/login/totp", map[string]any{"challenge": ch2, "code": good}); errCode(r) != "TOTP_INVALID" {
		t.Fatalf("replayed code: %s", r.Raw)
	}
	// recovery code works once
	rc, _ := codes[0].(string)
	if r := newClient(t).do("POST", "/api/v1/auth/login/totp", map[string]any{"challenge": ch2, "recovery_code": rc}); r.Status != 200 {
		t.Fatalf("recovery login: %s", r.Raw)
	}
	ch3 := str(newClient(t).login(u.email, testPassword).Body, "challenge")
	if r := newClient(t).do("POST", "/api/v1/auth/login/totp", map[string]any{"challenge": ch3, "recovery_code": rc}); errCode(r) != "TOTP_INVALID" {
		t.Fatalf("recovery code reuse: %s", r.Raw)
	}
	// admin can reset 2FA, then password login works again
	admin := mkUser(t, "admin")
	admin.mustOK("POST", "/api/v1/admin/members/"+u.id+"/2fa/reset", nil, 204)
	if r := newClient(t).login(u.email, testPassword); r.Status != 200 || r.Body["user"] == nil {
		t.Fatalf("after reset: %s", r.Raw)
	}
}

func b32decode(s string) ([]byte, error) {
	return b32Enc.DecodeString(s)
}

func TestWebSocketReceivesMessageCreated(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	bb := b.bearer()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(testHTTP.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + bb.token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	read := func() map[string]any {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var f map[string]any
		_ = json.Unmarshal(data, &f)
		return f
	}
	if f := read(); f["type"] != "hello" || str(f, "data", "user_id") != b.id {
		t.Fatalf("hello: %v", f)
	}
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"p1","data":{"active":true}}`))
	if f := read(); f["type"] != "pong" || f["id"] != "p1" {
		t.Fatalf("pong: %v", f)
	}
	a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("w"), "body": "over the wire"}, 201)
	got := map[string]bool{}
	for i := 0; i < 5 && !got["message.created"]; i++ {
		f := read()
		typ, _ := f["type"].(string)
		got[typ] = true
		if typ == "message.created" && str(f, "data", "message", "body") != "over the wire" {
			t.Fatalf("payload: %v", f)
		}
	}
	if !got["message.created"] {
		t.Fatalf("no message.created: %v", got)
	}
	// browsers must pass the Origin check when authenticating with a cookie
	if _, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: b.http, HTTPHeader: http.Header{"Origin": {"https://evil.example"}}}); err == nil {
		t.Fatal("evil origin must be refused")
	}
	// unauthenticated handshake fails
	if _, res, err := websocket.Dial(ctx, wsURL, nil); err == nil || res == nil || res.StatusCode != 401 {
		t.Fatalf("anon ws: %v %v", err, res)
	}
}

func TestSlowConsumerIsDisconnected(t *testing.T) {
	needDB(t)
	closed := make(chan int, 1)
	c := newTestConn(func(code int) { closed <- code })
	for i := 0; i < 300; i++ {
		c.Enqueue([]byte("x"))
	}
	select {
	case code := <-closed:
		if code != 4429 {
			t.Fatalf("close code %d", code)
		}
	case <-time.After(time.Second):
		t.Fatal("slow consumer was not disconnected")
	}
}

func pngBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		img.Set(x, 5, color.RGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func upload(t *testing.T, c *client, name, purpose string, data []byte) resp {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if purpose != "" {
		_ = mw.WriteField("purpose", purpose)
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, name))
	h.Set("Content-Type", "application/octet-stream")
	pw, _ := mw.CreatePart(h)
	_, _ = pw.Write(data)
	_ = mw.Close()
	return c.doReader("POST", "/api/v1/files", &buf, mw.FormDataContentType(), nil)
}

// The stable /api/v1 file URLs: checked against the caller, cacheable for a year.
func TestFilesStableURLsCacheable(t *testing.T) {
	a, b, outsider := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	priv := a.mkChannel("private_channel", b)
	up := upload(t, a, "pic.png", "", pngBytes())
	fid := str(up.Body, "id")
	if r := b.do("GET", "/api/v1/files/"+fid+"/inline", nil); r.Status != 404 {
		t.Fatalf("pending file visible to others: %d", r.Status)
	}
	if r := a.do("GET", "/api/v1/files/"+fid+"/thumb", nil); r.Status != 404 {
		t.Fatalf("no thumbnail yet: %d", r.Status)
	}
	msg := a.mustOK("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "see", "file_ids": []string{fid}}, 201)
	for testSrv.jobs.RunOne(context.Background()) {
	}
	for _, v := range []string{"thumb", "inline"} {
		u := "/api/v1/files/" + fid + "/" + v
		r := b.do("GET", u, nil)
		if r.Status != 200 || len(r.Raw) == 0 {
			t.Fatalf("%s: %d", v, r.Status)
		}
		if cc := r.Header.Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
			t.Fatalf("%s cache-control: %q", v, cc)
		}
		if r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "inline") {
			t.Fatalf("%s headers: %v", v, r.Header)
		}
		if v == "inline" && !bytes.Equal(r.Raw, pngBytes()) {
			t.Fatalf("inline bytes differ")
		}
		etag := r.Header.Get("ETag")
		if nm := b.doReader("GET", u, nil, "", map[string]string{"If-None-Match": etag}); etag == "" || nm.Status != 304 {
			t.Fatalf("%s revalidation: etag %q status %d", v, etag, nm.Status)
		}
		if r := outsider.do("GET", u, nil); r.Status != 404 {
			t.Fatalf("%s outsider: %d", v, r.Status)
		}
		if r := newClient(t).do("GET", u, nil); r.Status != 401 {
			t.Fatalf("%s anonymous: %d", v, r.Status)
		}
	}
	// a page never runs uploaded HTML: it is sent as an attachment
	h := upload(t, a, "x.html", "", []byte("<script>alert(1)</script>"))
	a.mustOK("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "html", "file_ids": []string{str(h.Body, "id")}}, 201)
	if r := b.do("GET", "/api/v1/files/"+str(h.Body, "id")+"/inline", nil); r.Status != 200 || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("html inline: %d %q", r.Status, r.Header.Get("Content-Disposition"))
	}
	// deleting the message hides the file at once
	a.mustOK("DELETE", "/api/v1/messages/"+str(msg.Body, "message", "id"), nil, 204)
	if r := b.do("GET", "/api/v1/files/"+fid+"/inline", nil); r.Status != 404 {
		t.Fatalf("after delete: %d", r.Status)
	}
	// signing out asks the browser to drop what it cached
	if r := b.do("POST", "/api/v1/auth/logout", nil); r.Status != 204 || r.Header.Get("Clear-Site-Data") != `"cache"` {
		t.Fatalf("logout: %d %q", r.Status, r.Header.Get("Clear-Site-Data"))
	}
}

func TestFilesSignedURLsRangeAndThumbnail(t *testing.T) {
	a, b, outsider := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	priv := a.mkChannel("private_channel", b)
	up := upload(t, a, "pic.png", "", pngBytes())
	if up.Status != 201 || str(up.Body, "mime") != "image/png" || str(up.Body, "status") != "pending" {
		t.Fatalf("upload: %d %s", up.Status, up.Raw)
	}
	fid := str(up.Body, "id")
	if r := b.do("GET", "/api/v1/files/"+fid, nil); r.Status != 404 {
		t.Fatalf("pending file visible to others: %d", r.Status)
	}
	a.mustOK("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "see", "file_ids": []string{fid}}, 201)
	if r := outsider.do("GET", "/api/v1/files/"+fid, nil); r.Status != 404 {
		t.Fatalf("outsider: %d", r.Status)
	}
	// run the thumbnail job
	for testSrv.jobs.RunOne(context.Background()) {
	}
	info := b.mustOK("GET", "/api/v1/files/"+fid, nil, 200)
	dl := str(info.Body, "download_url")
	if dl == "" || str(info.Body, "thumb_url") == "" {
		t.Fatalf("file info: %s", info.Raw)
	}
	anon := newClient(t)
	full := anon.do("GET", dl, nil)
	if full.Status != 200 || !bytes.Equal(full.Raw, pngBytes()) {
		t.Fatalf("download: %d", full.Status)
	}
	rg := anon.doReader("GET", dl, nil, "", map[string]string{"Range": "bytes=0-9"})
	if rg.Status != 206 || len(rg.Raw) != 10 || rg.Header.Get("Content-Range") == "" {
		t.Fatalf("range: %d len=%d", rg.Status, len(rg.Raw))
	}
	if th := anon.do("GET", str(info.Body, "thumb_url"), nil); th.Status != 200 {
		t.Fatalf("thumb: %d", th.Status)
	}
	if r := anon.do("GET", dl[:len(dl)-3]+"abc", nil); r.Status != 403 {
		t.Fatalf("tampered signature: %d", r.Status)
	}
	if r := anon.do("GET", strings.Replace(dl, "disposition=attachment", "disposition=inline", 1), nil); r.Status != 403 {
		t.Fatalf("disposition is part of the signature: %d", r.Status)
	}
	// a file cannot be attached twice or by someone else
	if r := b.do("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "steal", "file_ids": []string{fid}}); r.Status != 400 {
		t.Fatalf("reuse: %d", r.Status)
	}
	// avatars must be images and are readable by every member
	if r := upload(t, a, "x.txt", "avatar", []byte("hello")); r.Status != 400 {
		t.Fatalf("text avatar: %d", r.Status)
	}
	av := upload(t, a, "me.png", "avatar", pngBytes())
	a.mustOK("PATCH", "/api/v1/me", map[string]any{"avatar_file_id": str(av.Body, "id")}, 200)
	if r := outsider.do("GET", "/api/v1/files/"+str(av.Body, "id"), nil); r.Status != 200 {
		t.Fatalf("avatar visibility: %d", r.Status)
	}
	// size limit
	big := bytes.Repeat([]byte("a"), 6<<20)
	if r := upload(t, a, "big.bin", "", big); r.Status != 413 || errCode(r) != "FILE_TOO_LARGE" {
		t.Fatalf("too large: %d %s", r.Status, r.Raw)
	}
	cf := a.mustOK("GET", "/api/v1/conversations/"+priv+"/files", nil, 200)
	if len(list(cf.Body, "items")) != 1 {
		t.Fatalf("conversation files: %s", cf.Raw)
	}
}

func TestAdminSettingsAndOwnerRules(t *testing.T) {
	owner, admin, m := mkUser(t, "owner"), mkUser(t, "admin"), mkUser(t, "member")
	if r := m.do("GET", "/api/v1/admin/settings", nil); r.Status != 403 {
		t.Fatalf("member admin access: %d", r.Status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"invite_policy": "members", "channel_invite_scope": "managers"}); r.Status != 403 || errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin owner-only key: %s", r.Raw)
	}
	admin.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"channel_invite_scope": "managers", "edit_window_s": 600}, 200)
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"channel_invite_scope": "members", "edit_window_s": nil, "allowed_email_domains": []string{"Example.com"}}, 200)
	if r := admin.do("GET", "/api/v1/admin/security", nil); errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("security read: %s", r.Raw)
	}
	if r := owner.do("PATCH", "/api/v1/admin/security", map[string]any{"password_policy": map[string]any{"min_length": 2}}); r.Status != 400 {
		t.Fatalf("weak policy: %d", r.Status)
	}
	if r := owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"nonsense": 1}); r.Status != 400 {
		t.Fatalf("unknown key: %d", r.Status)
	}
	// the privacy notice link: http(s) only, no credentials; shown to everyone in /me
	for _, bad := range []string{"javascript:alert(1)", "https://user:pw@acme.com/p", "ftp://acme.com/p", "https:///nohost"} {
		if r := owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"privacy_notice_url": bad}); r.Status != 400 {
			t.Fatalf("privacy url %q: %d", bad, r.Status)
		}
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"privacy_notice_url": "https://acme.com/p"}); errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin sets privacy url: %s", r.Raw)
	}
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"privacy_notice_url": " https://intranet.acme.com/privacy "}, 200)
	if me := m.mustOK("GET", "/api/v1/me", nil, 200); me.Body["workspace"].(map[string]any)["privacy_notice_url"] != "https://intranet.acme.com/privacy" {
		t.Fatalf("privacy url in /me: %s", me.Raw)
	}
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"privacy_notice_url": ""}, 200)
	if me := m.mustOK("GET", "/api/v1/me", nil, 200); me.Body["workspace"].(map[string]any)["privacy_notice_url"] != nil {
		t.Fatalf("privacy url cleared: %s", me.Raw)
	}
	// granting admin needs an owner; the last owner is protected
	if r := admin.do("PATCH", "/api/v1/admin/members/"+m.id, map[string]any{"role": "admin"}); errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin grants admin: %s", r.Raw)
	}
	owner.mustOK("PATCH", "/api/v1/admin/members/"+m.id, map[string]any{"role": "admin"}, 200)
	owner.mustOK("PATCH", "/api/v1/admin/members/"+m.id, map[string]any{"role": "member"}, 200)
	if r := admin.do("POST", "/api/v1/admin/members/"+owner.id+"/deactivate", nil); r.Status != 403 {
		t.Fatalf("admin deactivates owner: %d", r.Status)
	}
	// deactivation kills sessions at once
	victim := mkUser(t, "member")
	admin.mustOK("POST", "/api/v1/admin/members/"+victim.id+"/deactivate", nil, 204)
	if r := victim.do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("deactivated session: %d", r.Status)
	}
	if r := newClient(t).login(victim.email, testPassword); r.Status != 403 || errCode(r) != "ACCOUNT_DEACTIVATED" {
		t.Fatalf("deactivated login: %s", r.Raw)
	}
	// reset link (no SMTP): one-time, usable once
	target := mkUser(t, "member")
	lr := admin.mustOK("POST", "/api/v1/admin/members/"+target.id+"/password/reset-link", nil, 201)
	url := str(lr.Body, "url")
	token := url[strings.LastIndex(url, "/")+1:]
	newPw := "Another-Pass-77"
	anon := newClient(t)
	anon.mustOK("POST", "/api/v1/auth/password/reset", map[string]any{"token": token, "new_password": newPw}, 204)
	if r := anon.do("POST", "/api/v1/auth/password/reset", map[string]any{"token": token, "new_password": newPw}); errCode(r) != "RESET_TOKEN_INVALID" {
		t.Fatalf("reuse: %s", r.Raw)
	}
	if r := newClient(t).login(target.email, newPw); r.Status != 200 {
		t.Fatalf("login with new password: %s", r.Raw)
	}
	if r := target.do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("old sessions must be revoked: %d", r.Status)
	}
	// no SMTP: email-based flows report it
	if r := admin.do("POST", "/api/v1/admin/members/invite", map[string]any{"emails": []string{"x@example.com"}}); errCode(r) != "SMTP_NOT_CONFIGURED" {
		t.Fatalf("smtp: %s", r.Raw)
	}
	if r := anon.do("POST", "/api/v1/auth/password/forgot", map[string]any{"email": target.email}); errCode(r) != "SMTP_NOT_CONFIGURED" {
		t.Fatalf("forgot: %s", r.Raw)
	}
	// invite link flow
	inv := admin.mustOK("POST", "/api/v1/admin/invites", map[string]any{"role": "member", "max_uses": 2}, 201)
	itok := str(inv.Body, "url")
	itok = itok[strings.LastIndex(itok, "/")+1:]
	if r := newClient(t).do("GET", "/api/v1/invites/"+itok, nil); r.Status != 200 {
		t.Fatalf("invite lookup: %s", r.Raw)
	}
	nu := newClient(t)
	acc := nu.do("POST", "/api/v1/invites/"+itok+"/accept", map[string]any{"display_name": "New Person", "password": testPassword, "email": uniq("new") + "@example.com"})
	if acc.Status != 201 || str(acc.Body, "user", "role") != "member" {
		t.Fatalf("accept: %d %s", acc.Status, acc.Raw)
	}
	if r := newClient(t).do("GET", "/api/v1/invites/nonsense", nil); r.Status != 410 || errCode(r) != "INVITE_INVALID" {
		t.Fatalf("bad invite: %d", r.Status)
	}
	// audit list and csv export
	au := admin.mustOK("GET", "/api/v1/admin/audit?action=settings.&limit=5", nil, 200)
	if len(list(au.Body, "items")) == 0 {
		t.Fatalf("audit empty: %s", au.Raw)
	}
	from, to := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	ex := admin.do("GET", "/api/v1/admin/audit/export?from="+from+"&to="+to, nil)
	if ex.Status != 200 || !bytes.HasPrefix(ex.Raw, []byte("id,at,actor_id")) || ex.Header.Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Fatalf("export: %d %s", ex.Status, ex.Raw[:min(80, len(ex.Raw))])
	}
	if r := admin.do("GET", "/api/v1/admin/audit/export", nil); r.Status != 400 {
		t.Fatalf("export needs from/to: %d", r.Status)
	}
	dash := admin.mustOK("GET", "/api/v1/admin/dashboard", nil, 200)
	if str(dash.Body, "health", "database") != "ok" || dash.Body["email"].(map[string]any)["configured"] != false {
		t.Fatalf("dashboard: %s", dash.Raw)
	}
}

func TestAuditLogIsAppendOnly(t *testing.T) {
	needDB(t)
	mkUser(t, "member")
	_, err := testPool.Exec(context.Background(), `INSERT INTO audit_log (actor_kind, action, result) VALUES ('system','test.append','ok')`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testPool.Exec(context.Background(), `UPDATE audit_log SET action='x'`); err == nil {
		t.Fatal("UPDATE must be rejected")
	}
	if _, err := testPool.Exec(context.Background(), `DELETE FROM audit_log`); err == nil {
		t.Fatal("DELETE must be rejected")
	}
}

func TestAnonymizeAndPurge(t *testing.T) {
	admin, u, other := mkUser(t, "admin"), mkUser(t, "member"), mkUser(t, "member")
	ch := u.mkChannel("public_channel", other)
	u.send(ch, "to be purged")
	u.send(ch, "to be purged too")
	byEmail, err := ResolveUser(context.Background(), testPool, strings.ToUpper(u.email))
	if err != nil || byEmail.String() != u.id {
		t.Fatalf("resolve by email: %v %v", byEmail, err)
	}
	if _, err := ResolveUser(context.Background(), testPool, "nobody@example.com"); err == nil {
		t.Fatal("an unknown email must be an error")
	}
	n, err := PurgeMessages(context.Background(), testPool, byEmail)
	if err != nil || n != 2 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if n, _ := PurgeMessages(context.Background(), testPool, uuidMust(u.id)); n != 0 {
		t.Fatalf("purge must be idempotent: %d", n)
	}
	h := other.mustOK("GET", "/api/v1/conversations/"+ch+"/messages", nil, 200)
	for _, it := range list(h.Body, "items") {
		if str(it, "body") != "" || str(it, "deleted_at") == "" {
			t.Fatalf("not purged: %s", h.Raw)
		}
	}
	if r := admin.do("POST", "/api/v1/admin/members/"+u.id+"/anonymize", map[string]any{}); r.Status != 400 {
		t.Fatalf("needs confirmation: %d", r.Status)
	}
	admin.mustOK("POST", "/api/v1/admin/members/"+u.id+"/anonymize", map[string]any{"confirm": true}, 204)
	got := other.mustOK("GET", "/api/v1/users/"+u.id, nil, 200)
	if str(got.Body, "display_name") != "Former member" || str(got.Body, "status") != "deactivated" {
		t.Fatalf("anonymized: %s", got.Raw)
	}
	if r := newClient(t).login(u.email, testPassword); r.Status != 401 {
		t.Fatalf("anonymized login: %d", r.Status)
	}
}

func TestMentionsAndNotifyRules(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	r := a.send(ch, "hi [@B](mention:user:"+b.id+") and [@x](mention:user:"+newID().String()+")")
	ms := r.Body["message"].(map[string]any)["mentions"].(map[string]any)
	if us := ms["user_ids"].([]any); len(us) != 1 || us[0] != b.id {
		t.Fatalf("only members can be mentioned: %v", ms)
	}
	// @channel confirmation threshold and scope
	owner := mkUser(t, "owner")
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mention_confirm_threshold": 1}, 200)
	defer owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"mention_confirm_threshold": 50, "mention_all_scope": "everyone"})
	testSrv.invalidateWorkspace()
	if r := a.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "[@channel](mention:channel) hello"}); r.Status != 409 || errCode(r) != "MENTION_CONFIRM_REQUIRED" {
		t.Fatalf("confirm: %d %s", r.Status, r.Raw)
	}
	a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "[@channel](mention:channel) hello", "confirm_mention_all": true}, 201)
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mention_all_scope": "admins"}, 200)
	if r := a.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "[@here](mention:here)", "confirm_mention_all": true}); errCode(r) != "MENTION_ALL_FORBIDDEN" {
		t.Fatalf("scope: %s", r.Raw)
	}
	// preview and DND logic
	if p := plainPreview("**bold** [link](http://x) [@Bob](mention:user:1)"); p != "bold link @Bob" {
		t.Fatalf("preview %q", p)
	}
	until := time.Now().Add(time.Hour)
	if !dndActive(&until, nil, "UTC", time.Now()) || dndActive(nil, nil, "UTC", time.Now()) {
		t.Fatal("temporary dnd")
	}
	sched := []byte(`{"enabled":true,"days":[],"start":"22:00","end":"08:00"}`)
	if !dndActive(nil, sched, "UTC", time.Date(2026, 1, 5, 23, 0, 0, 0, time.UTC)) || dndActive(nil, sched, "UTC", time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("schedule across midnight")
	}
}

func TestPrefsAndPresence(t *testing.T) {
	a := mkUser(t, "member")
	a.mustOK("PATCH", "/api/v1/me/prefs", map[string]any{"theme": "graphite", "density": "compact", "mode": "dark", "default_notify": "all"}, 200)
	p := a.mustOK("GET", "/api/v1/me/prefs", nil, 200)
	if str(p.Body, "theme") != "graphite" || str(p.Body, "default_notify") != "all" {
		t.Fatalf("prefs: %s", p.Raw)
	}
	if r := a.do("PATCH", "/api/v1/me/prefs", map[string]any{"mode": "neon"}); r.Status != 400 {
		t.Fatalf("bad mode: %d", r.Status)
	}
	a.mustOK("PUT", "/api/v1/me/dnd", map[string]any{"minutes": 30}, 200)
	if a.mustOK("GET", "/api/v1/users/"+a.id, nil, 200).Body["dnd_active"] != true {
		t.Fatal("dnd_active")
	}
	a.mustOK("DELETE", "/api/v1/me/dnd", nil, 204)
	pr := a.mustOK("GET", "/api/v1/presence?user_ids="+a.id, nil, 200)
	if str(list(pr.Body, "items")[0], "status") != "offline" {
		t.Fatalf("presence: %s", pr.Raw)
	}
	_ = io.EOF
}

func TestMessagesRequireMembershipEdgeCases(t *testing.T) {
	a := mkUser(t, "member")
	if r := a.do("GET", "/api/v1/conversations/not-a-uuid", nil); r.Status != 404 {
		t.Fatalf("bad id: %d", r.Status)
	}
	if r := a.do("GET", "/api/v1/conversations/"+newID().String(), nil); r.Status != 404 {
		t.Fatalf("unknown id: %d", r.Status)
	}
	if r := a.do("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": "Bad Name!", "unknown": 1}); r.Status != 400 {
		t.Fatalf("unknown field: %d", r.Status)
	}
	if r := a.do("GET", "/healthz", nil); r.Status != 200 {
		t.Fatalf("healthz: %d", r.Status)
	}
	if r := a.do("GET", "/readyz", nil); r.Status != 200 {
		t.Fatalf("readyz: %d", r.Status)
	}
	// SPA fallback for non-API GETs; API paths never fall back
	if r := newClient(t).do("GET", "/some/client/route", nil); r.Status != 404 { // WebUI is nil in tests
		t.Fatalf("unexpected: %d", r.Status)
	}
}

func TestMyMentions(t *testing.T) {
	a, b, c := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	a.send(ch, "hey [@B](mention:user:"+b.id+")")
	a.send(ch, "all hands [@channel](mention:channel)")
	a.send(ch, "no mention here")
	b.send(ch, "my own [@channel](mention:channel)")

	got := list(b.mustOK("GET", "/api/v1/me/mentions", nil, 200).Body, "items")
	if len(got) != 2 {
		t.Fatalf("b mentions = %d, want 2 (own @channel excluded)", len(got))
	}
	// c is not a member of the channel: neither the @channel nor anything else counts.
	if n := len(list(c.mustOK("GET", "/api/v1/me/mentions", nil, 200).Body, "items")); n != 0 {
		t.Fatalf("non-member mentions = %d, want 0", n)
	}
	// a sees b's @channel but not its own.
	if n := len(list(a.mustOK("GET", "/api/v1/me/mentions", nil, 200).Body, "items")); n != 1 {
		t.Fatalf("a mentions = %d, want 1", n)
	}
}

func TestDashboardSeriesExportAndRetryAll(t *testing.T) {
	admin, u, member := mkUser(t, "admin"), mkUser(t, "member"), mkUser(t, "member")
	ch := u.mkChannel("public_channel", member)
	u.send(ch, "one")
	u.send(ch, "two")
	member.send(ch, "three")

	d := admin.mustOK("GET", "/api/v1/admin/dashboard?range=7d&tz=Asia/Shanghai", nil, 200)
	series, _ := d.Body["series"].([]any)
	if len(series) != 7 || str(d.Body, "tz") != "Asia/Shanghai" {
		t.Fatalf("series: %s", d.Raw)
	}
	today := series[6].(map[string]any)
	if num(today, "messages") < 3 || num(today, "active_senders") < 2 {
		t.Fatalf("today: %v", today)
	}
	if _, ok := d.Body["messages"].(map[string]any)["previous_range"]; !ok {
		t.Fatalf("previous_range missing: %s", d.Raw)
	}
	if num(d.Body, "members", "new_in_range") < 3 {
		t.Fatalf("new_in_range: %s", d.Raw)
	}
	if d30 := admin.mustOK("GET", "/api/v1/admin/dashboard?range=30d", nil, 200); len(d30.Body["series"].([]any)) != 30 || str(d30.Body, "tz") != "UTC" {
		t.Fatalf("30d: %s", d30.Raw)
	}
	if r := admin.do("GET", "/api/v1/admin/dashboard?tz=Not/AZone", nil); r.Status != 400 {
		t.Fatalf("bad tz: %d", r.Status)
	}
	if r := member.do("GET", "/api/v1/admin/dashboard", nil); r.Status != 403 {
		t.Fatalf("member dashboard: %d", r.Status)
	}

	ex := admin.do("GET", "/api/v1/admin/dashboard/export?range=7d", nil)
	if ex.Status != 200 || !bytes.HasPrefix(ex.Raw, []byte("date,messages,active_senders\n")) || bytes.Count(ex.Raw, []byte("\n")) != 8 {
		t.Fatalf("dashboard export: %d %q", ex.Status, ex.Raw)
	}
	if r := member.do("GET", "/api/v1/admin/dashboard/export", nil); r.Status != 403 {
		t.Fatalf("member export: %d", r.Status)
	}

	ctx := context.Background()
	var a, b int64
	if err := testPool.QueryRow(ctx, `INSERT INTO jobs (kind, payload, state, attempts, last_error) VALUES ('test.noop','{}','dead',10,'boom') RETURNING id`).Scan(&a); err != nil {
		t.Fatal(err)
	}
	if err := testPool.QueryRow(ctx, `INSERT INTO jobs (kind, payload, state, attempts, last_error) VALUES ('test.noop','{}','dead',10,'boom') RETURNING id`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	if r := member.do("POST", "/api/v1/admin/jobs/retry-all", nil); r.Status != 403 {
		t.Fatalf("member retry-all: %d", r.Status)
	}
	ra := admin.mustOK("POST", "/api/v1/admin/jobs/retry-all", nil, 200)
	if num(ra.Body, "retried") < 2 {
		t.Fatalf("retry-all: %s", ra.Raw)
	}
	var dead int
	_ = testPool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE id IN ($1,$2) AND state='dead'`, a, b).Scan(&dead)
	if dead != 0 {
		t.Fatalf("jobs still dead: %d", dead)
	}
	au := admin.mustOK("GET", "/api/v1/admin/audit?action=job.retry_all&limit=5", nil, 200)
	if len(list(au.Body, "items")) == 0 {
		t.Fatalf("retry_all not audited: %s", au.Raw)
	}
}
