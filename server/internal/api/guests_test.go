package api

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Guest accounts. A guest may read and act only in the conversations
// it was added to. These tests walk every route the way TestPrivacyBoundary
// does for admins, adding a public channel the guest was not invited to.

// enableGuests turns guest accounts on for the test and back off afterwards.
func enableGuests(t *testing.T) *client {
	t.Helper()
	owner := mkUser(t, "owner")
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"guest_accounts": true}, 200)
	t.Cleanup(func() { owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"guest_accounts": false}) })
	return owner
}

// fillTarget puts content in every place a reader could look: a topic, a
// message with a file, a thread reply, a reaction and a pin.
func fillTarget(t *testing.T, f *privFixture, kind, conv string, poster, replier *client) privTarget {
	t.Helper()
	tg := privTarget{kind: kind, conv: conv}
	poster.mustOK("PATCH", "/api/v1/conversations/"+conv, map[string]any{"topic": f.secret + " topic"}, 200)
	up := upload(t, poster, f.secret+"-"+kind+".txt", "", []byte(f.secret+" file body"))
	if up.Status != 201 {
		t.Fatalf("upload: %d %s", up.Status, up.Raw)
	}
	tg.file = str(up.Body, "id")
	tg.cmn = uniq("cmn")
	m := poster.mustOK("POST", "/api/v1/conversations/"+conv+"/messages", map[string]any{"client_msg_no": tg.cmn,
		"body": "the " + f.secret + " in " + kind, "file_ids": []string{tg.file}}, 201)
	tg.msg = str(m.Body, "message", "id")
	tg.reply = str(replier.mustOK("POST", "/api/v1/threads/"+tg.msg+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": f.secret + " reply"}, 201).Body, "message", "id")
	replier.mustOK("PUT", "/api/v1/messages/"+tg.msg+"/reactions/%F0%9F%91%8D", nil, 204)
	poster.mustOK("PUT", "/api/v1/conversations/"+conv+"/pins/"+tg.msg, nil, 204)
	return tg
}

type guestFixture struct {
	*privFixture
	guest   *client
	shared  string // private channel the guest was added to (by an admin)
	pubTgt  privTarget
	allTgts []privTarget
}

func newGuestFixture(t *testing.T) *guestFixture {
	t.Helper()
	enableGuests(t)
	f := newPrivFixture(t)
	g := &guestFixture{privFixture: f, guest: mkUser(t, "guest")}
	// a public channel the guest was never invited to, full of content
	pub := str(f.a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("pubsecret"), "user_ids": []string{f.b.id}}, 201).Body, "conversation", "id")
	g.pubTgt = fillTarget(t, f, "public_channel", pub, f.a, f.b)
	for testSrv.jobs.RunOne(context.Background()) {
	}
	g.allTgts = append(append([]privTarget{}, f.targets...), g.pubTgt)
	f.forbiddenIDs = append(f.forbiddenIDs, pub, f.pub)
	// the guest's own channel, with someone to talk to
	g.shared = str(f.admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("vendor"), "user_ids": []string{g.guest.id, f.c.id}}, 201).Body, "conversation", "id")
	f.c.send(g.shared, "hello guest")
	return g
}

// assertNoLeakAll is assertNoLeak with the public target counted as private.
func (g *guestFixture) assertNoLeakAll(t *testing.T, label string, r resp, memberFeed bool) {
	t.Helper()
	g.assertNoLeak(t, g.guest, label, r, memberFeed)
	for _, id := range []string{g.pubTgt.msg, g.pubTgt.reply, g.pubTgt.file} {
		if bytes.Contains(r.Raw, []byte(id)) {
			t.Errorf("guest %s leaks a public-channel message or file id: %.400s", label, r.Raw)
		}
	}
}

func TestGuestBoundaryAllRoutes(t *testing.T) {
	g := newGuestFixture(t)
	f := g.privFixture
	// sanity: the guest does read its own channel
	if r := g.guest.mustOK("GET", "/api/v1/conversations/"+g.shared+"/messages", nil, 200); !bytes.Contains(r.Raw, []byte("hello guest")) {
		t.Fatalf("guest cannot read its own channel: %s", r.Raw)
	}
	for _, who := range []*client{g.guest, g.guest.bearer()} {
		for pattern, build := range privateGETs {
			for _, tg := range g.allTgts {
				for _, p := range build(tg, f) {
					r := who.do("GET", p, nil)
					if !denied(r.Status) {
						t.Errorf("guest GET %s (%s, %s): status %d, want 403/404: %.300s", p, pattern, tg.kind, r.Status, r.Raw)
					}
					g.assertNoLeakAll(t, "GET "+p, r, false)
				}
			}
		}
		for pattern, fr := range feedGETs {
			for _, p := range fr.paths(f) {
				r := who.do("GET", p, nil)
				expect := fr.want
				switch {
				case strings.HasPrefix(pattern, "/api/v1/admin/"):
					expect = 403
				case pattern == "/api/v1/users/{id}":
					expect = 404 // f.a shares nothing with the guest
				}
				if r.Status >= 500 || (expect != 0 && r.Status != expect) {
					t.Errorf("guest GET %s: status %d want %d: %.300s", p, r.Status, expect, r.Raw)
				}
				g.assertNoLeakAll(t, "GET "+p, r, fr.memberFeed)
			}
		}
	}
	// people the guest shares nothing with are invisible everywhere
	for _, p := range []string{"/api/v1/users?limit=100", "/api/v1/users?ids=" + f.a.id + "," + f.b.id + "," + f.admin.id, "/api/v1/search/quick?q=User",
		"/api/v1/presence?user_ids=" + f.a.id + "," + f.b.id} {
		r := g.guest.mustOK("GET", p, nil, 200)
		for _, id := range []string{f.a.id, f.b.id, f.owner.id} {
			if bytes.Contains(r.Raw, []byte(id)) {
				t.Errorf("guest GET %s shows a user it shares nothing with: %.300s", p, r.Raw)
			}
		}
	}
	users := g.guest.mustOK("GET", "/api/v1/users?limit=100", nil, 200).Raw
	for _, id := range []string{g.guest.id, f.c.id, f.admin.id} {
		if !bytes.Contains(users, []byte(id)) {
			t.Errorf("guest does not see %s, who shares its channel: %s", id, users)
		}
	}
	g.guest.mustOK("GET", "/api/v1/users/"+f.c.id, nil, 200)

	for name, m := range privateMutations {
		for _, tg := range g.allTgts {
			var body any
			if m.body != nil {
				body = m.body(tg, f)
			}
			p := m.path(tg, f)
			r := g.guest.do(m.method, p, body)
			if !denied(r.Status) {
				t.Errorf("guest %s %s (%s): status %d, want 403/404: %.300s", name, p, tg.kind, r.Status, r.Raw)
			}
			g.assertNoLeakAll(t, name, r, false)
		}
	}
	// nothing changed: the guest is in none of them
	for _, tg := range g.allTgts {
		mem := f.a.mustOK("GET", "/api/v1/conversations/"+tg.conv+"/members", nil, 200)
		if bytes.Contains(mem.Raw, []byte(g.guest.id)) {
			t.Errorf("guest got into %s: %s", tg.kind, mem.Raw)
		}
	}
}

func TestGuestWebSocket(t *testing.T) {
	g := newGuestFixture(t)
	f := g.privFixture
	// a public channel the guest is added to (by an admin) and later removed from
	open := str(f.admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("joint"), "user_ids": []string{g.guest.id, f.a.id}}, 201).Body, "conversation", "id")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, g.guest.bearer().token)
	defer func() { _ = conn.CloseNow() }()
	readFrame(t, ctx, conn) // hello
	var convIDs, threadIDs []string
	for _, tg := range g.allTgts {
		convIDs = append(convIDs, tg.conv)
		threadIDs = append(threadIDs, tg.msg)
	}
	sub, _ := json.Marshal(map[string]any{"type": "subscribe", "id": "s1", "data": map[string]any{"conversation_ids": append(convIDs, open),
		"thread_ids": threadIDs, "presence_user_ids": []string{f.a.id, f.b.id, f.c.id}}})
	_ = conn.Write(ctx, websocket.MessageText, sub)
	var ack map[string]any
	for ack == nil {
		if fr := readFrame(t, ctx, conn); fr["type"] == "ack" {
			ack = fr
		}
	}
	d := ack["data"].(map[string]any)
	subs := d["subscribed"].(map[string]any)
	if got := list(subs, "conversation_ids"); len(got) != 1 || got[0] != open {
		t.Fatalf("guest subscriptions: %v", ack)
	}
	if n := len(list(subs, "thread_ids")); n != 0 {
		t.Fatalf("guest subscribed to threads it cannot read: %v", ack)
	}
	if got := list(subs, "presence_user_ids"); len(got) != 2 { // a (shares "open") and c (shares the vendor channel), not b
		t.Fatalf("guest presence subscriptions: %v", ack)
	}
	for _, tg := range g.allTgts {
		tf, _ := json.Marshal(map[string]any{"type": "typing", "data": map[string]any{"conversation_id": tg.conv}})
		_ = conn.Write(ctx, websocket.MessageText, tf)
	}

	// removed from "open": the old subscription must stop delivering
	f.admin.mustOK("DELETE", "/api/v1/conversations/"+open+"/members/"+g.guest.id, nil, 204)
	if r := g.guest.do("GET", "/api/v1/conversations/"+open+"/messages", nil); r.Status != 404 {
		t.Fatalf("removed guest still reads the public channel: %d", r.Status)
	}
	for _, tg := range g.allTgts {
		f.a.send(tg.conv, f.secret+" live")
		f.b.mustOK("POST", "/api/v1/threads/"+tg.msg+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": f.secret + " live reply"}, 201)
	}
	f.a.send(open, f.secret+" after removal")
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"end","data":{}}`))
	for {
		fr := readFrame(t, ctx, conn)
		raw, _ := json.Marshal(fr)
		if bytes.Contains(raw, []byte(f.secret)) {
			t.Errorf("guest received content over WebSocket: %s", raw)
		}
		if fr["type"] == "pong" && fr["id"] == "end" {
			break
		}
	}
}

func TestGuestRules(t *testing.T) {
	owner := enableGuests(t)
	admin, a, outsider := mkUser(t, "admin"), mkUser(t, "member"), mkUser(t, "member")
	guest := mkUser(t, "guest")
	ch := str(admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("ext"), "user_ids": []string{guest.id, a.id}}, 201).Body, "conversation", "id")
	pubWith := str(admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("extpub"), "user_ids": []string{guest.id, a.id}}, 201).Body, "conversation", "id")
	otherPub := str(a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("inside")}, 201).Body, "conversation", "id")

	// what a guest may do in its own channels
	m := guest.send(ch, "hi from outside").Body["message"].(map[string]any)
	guest.mustOK("PUT", "/api/v1/messages/"+str(m, "id")+"/reactions/%F0%9F%91%8D", nil, 204)
	guest.mustOK("POST", "/api/v1/threads/"+str(m, "id")+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "reply"}, 201)
	guest.mustOK("PATCH", "/api/v1/messages/"+str(m, "id"), map[string]any{"body": "edited"}, 200)
	guest.mustOK("GET", "/api/v1/conversations/"+pubWith+"/messages", nil, 200)
	guest.mustOK("POST", "/api/v1/messages/"+str(m, "id")+"/forward", map[string]any{"conversation_id": pubWith, "client_msg_no": uniq("f"), "confirm_private": true}, 201)
	// and it marks its channels read and unread like anyone
	unreadOf := func() int64 {
		return num(guest.mustOK("GET", "/api/v1/conversations/"+ch, nil, 200).Body, "membership", "unread_count")
	}
	last := num(a.send(ch, "unread for the guest").Body, "message", "seq")
	if unreadOf() == 0 {
		t.Fatal("guest has nothing unread")
	}
	guest.mustOK("POST", "/api/v1/conversations/"+ch+"/read", map[string]any{"last_read_seq": last}, 200)
	if n := unreadOf(); n != 0 {
		t.Fatalf("guest marked read, still unread: %d", n)
	}
	guest.mustOK("POST", "/api/v1/conversations/"+ch+"/unread", map[string]any{"from_seq": last}, 200)

	// what it may not
	am := a.send(ch, "from a").Body["message"].(map[string]any)
	for _, c := range []struct {
		method, path string
		body         any
		code         string
	}{
		{"PATCH", "/api/v1/conversations/" + ch, map[string]any{"topic": "x"}, "GUEST_FORBIDDEN"},
		{"POST", "/api/v1/conversations/" + ch + "/members", map[string]any{"user_ids": []string{outsider.id}}, "GUEST_FORBIDDEN"},
		{"PUT", "/api/v1/conversations/" + ch + "/pins/" + str(am, "id"), nil, "GUEST_FORBIDDEN"},
		{"POST", "/api/v1/conversations/" + ch + "/archive", nil, "FORBIDDEN"},
		{"DELETE", "/api/v1/conversations/" + ch + "/members/" + a.id, nil, "FORBIDDEN"},
		{"POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("g")}, "GUEST_FORBIDDEN"},
		{"POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("g")}, "GUEST_FORBIDDEN"},
		{"POST", "/api/v1/conversations", map[string]any{"type": "group_dm", "user_ids": []string{a.id, admin.id}}, "GUEST_FORBIDDEN"},
		{"POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": outsider.id}, "VALIDATION_FAILED"},
		{"POST", "/api/v1/conversations/" + otherPub + "/join", nil, "NOT_FOUND"},
		{"POST", "/api/v1/conversations/" + ch + "/messages", map[string]any{"client_msg_no": uniq("c"), "body": "[@channel](mention:channel)"}, "MENTION_ALL_FORBIDDEN"},
		{"POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "spy"}, "GUEST_FORBIDDEN"},
		{"POST", "/api/v1/admin/invites", map[string]any{"role": "member"}, "FORBIDDEN"},
		{"GET", "/api/v1/users/" + outsider.id, nil, "NOT_FOUND"},
	} {
		r := guest.do(c.method, c.path, c.body)
		if r.Status < 400 || errCode(r) != c.code {
			t.Errorf("guest %s %s: %d %s, want %s", c.method, c.path, r.Status, r.Raw, c.code)
		}
	}
	if r := guest.mustOK("GET", "/api/v1/conversations/browse", nil, 200); len(list(r.Body, "items")) != 0 {
		t.Errorf("guest browses channels: %s", r.Raw)
	}
	// a DM with someone it shares a channel with is fine
	guest.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": a.id}, 201)

	// members: no guests in their channels or groups, no DM before sharing a conversation
	if r := a.do("POST", "/api/v1/conversations/"+otherPub+"/members", map[string]any{"user_ids": []string{guest.id}}); errCode(r) != "GUEST_ADD_FORBIDDEN" {
		t.Errorf("member adds a guest: %d %s", r.Status, r.Raw)
	}
	if r := a.do("POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("m"), "user_ids": []string{guest.id}}); errCode(r) != "GUEST_ADD_FORBIDDEN" {
		t.Errorf("member creates a channel with a guest: %d %s", r.Status, r.Raw)
	}
	if r := a.do("POST", "/api/v1/conversations", map[string]any{"type": "group_dm", "user_ids": []string{guest.id, outsider.id}}); r.Status != 400 {
		t.Errorf("group with a guest: %d %s", r.Status, r.Raw)
	}
	if r := outsider.do("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": guest.id}); errCode(r) != "GUEST_DM_FORBIDDEN" {
		t.Errorf("outsider DMs a guest: %d %s", r.Status, r.Raw)
	}
	admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": guest.id}, 201)
	// a channel manager cannot make the guest a manager
	if r := admin.do("PATCH", "/api/v1/conversations/"+ch+"/members/"+guest.id, map[string]any{"role": "manager"}); errCode(r) != "GUEST_FORBIDDEN" {
		t.Errorf("guest made manager: %d %s", r.Status, r.Raw)
	}
	// members see the guest, marked as such
	if u := a.mustOK("GET", "/api/v1/users/"+guest.id, nil, 200); str(u.Body, "role") != "guest" {
		t.Errorf("guest role not shown: %s", u.Raw)
	}

	// removed from a public channel: its draft and its messages are gone for the guest
	guest.mustOK("PUT", "/api/v1/me/drafts/"+pubWith, map[string]any{"body": "half written"}, 200)
	admin.mustOK("DELETE", "/api/v1/conversations/"+pubWith+"/members/"+guest.id, nil, 204)
	if r := guest.mustOK("GET", "/api/v1/me/drafts", nil, 200); strings.Contains(string(r.Raw), pubWith) {
		t.Errorf("removed guest still lists a draft of the public channel: %s", r.Raw)
	}
	if r := guest.do("GET", "/api/v1/conversations/"+pubWith+"/messages", nil); r.Status != 404 {
		t.Errorf("removed guest reads the public channel: %d", r.Status)
	}

	// roles: nobody becomes a guest; a guest can be promoted
	if r := owner.do("PATCH", "/api/v1/admin/members/"+outsider.id, map[string]any{"role": "guest"}); r.Status != 400 {
		t.Errorf("member turned into a guest: %d %s", r.Status, r.Raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"guest_accounts": false}); errCode(r) != "OWNER_REQUIRED" {
		t.Errorf("admin switches guest accounts: %d %s", r.Status, r.Raw)
	}

	// the switch: off locks every guest out at once, on lets them back
	gb := guest.bearer()
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"guest_accounts": false}, 200)
	if r := guest.do("GET", "/api/v1/me", nil); errCode(r) != "GUESTS_DISABLED" {
		t.Errorf("guest session after switch-off: %d %s", r.Status, r.Raw)
	}
	if r := gb.do("GET", "/api/v1/conversations/"+ch+"/messages", nil); errCode(r) != "GUESTS_DISABLED" {
		t.Errorf("guest bearer after switch-off: %d %s", r.Status, r.Raw)
	}
	if r := newClient(t).login(guest.email, testPassword); errCode(r) != "GUESTS_DISABLED" {
		t.Errorf("guest login after switch-off: %d %s", r.Status, r.Raw)
	}
	if r := admin.do("POST", "/api/v1/admin/invites", map[string]any{"role": "guest", "email": uniq("g") + "@example.com", "channel_ids": []string{ch}}); errCode(r) != "GUESTS_DISABLED" {
		t.Errorf("guest invite while off: %d %s", r.Status, r.Raw)
	}
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"guest_accounts": true}, 200)
	guest.mustOK("GET", "/api/v1/me", nil, 200)

	owner.mustOK("PATCH", "/api/v1/admin/members/"+guest.id, map[string]any{"role": "member"}, 200)
	if r := guest.mustOK("GET", "/api/v1/conversations/browse", nil, 200); len(list(r.Body, "items")) == 0 {
		t.Errorf("promoted guest still cannot browse: %s", r.Raw)
	}
}

func TestGuestInvites(t *testing.T) {
	enableGuests(t)
	admin, a := mkUser(t, "admin"), mkUser(t, "member")
	ch := str(admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("deal")}, 201).Body, "conversation", "id")
	notMine := str(a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("theirs")}, 201).Body, "conversation", "id")
	dm := str(a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": admin.id}, 201).Body, "conversation", "id")
	adminDM := str(a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": mkUser(t, "member").id}, 201).Body, "conversation", "id")
	var general string
	if err := testPool.QueryRow(context.Background(), `SELECT id::text FROM conversations WHERE is_default AND type='public_channel' LIMIT 1`).Scan(&general); err != nil {
		general = str(admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("general")}, 201).Body, "conversation", "id")
		admin.mustOK("PATCH", "/api/v1/admin/conversations/"+general, map[string]any{"is_default": true}, 200)
	}

	email := uniq("guest") + "@example.com"
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"role": "guest", "email": email}, "VALIDATION_FAILED"},                                   // no channel
		{map[string]any{"role": "guest", "channel_ids": []string{ch}, "max_uses": 5}, "VALIDATION_FAILED"},       // not bound to an email
		{map[string]any{"role": "guest", "email": email, "channel_ids": []string{dm}}, "VALIDATION_FAILED"},      // a DM
		{map[string]any{"role": "guest", "email": email, "channel_ids": []string{notMine}}, "VALIDATION_FAILED"}, // private, not a member
		{map[string]any{"role": "member", "channel_ids": []string{adminDM}}, "VALIDATION_FAILED"},                // any invite: never someone's DM
		{map[string]any{"role": "member", "email": uniq("m") + "@example.com", "channel_ids": []string{notMine}}, "VALIDATION_FAILED"},
	} {
		if r := admin.do("POST", "/api/v1/admin/invites", c.body); errCode(r) != c.code {
			t.Errorf("invite %v: %d %s, want %s", c.body, r.Status, r.Raw, c.code)
		}
	}
	inv := admin.mustOK("POST", "/api/v1/admin/invites", map[string]any{"role": "guest", "email": email, "channel_ids": []string{ch}}, 201)
	tok := str(inv.Body, "url")
	tok = tok[strings.LastIndex(tok, "/")+1:]
	nu := newClient(t)
	acc := nu.do("POST", "/api/v1/invites/"+tok+"/accept", map[string]any{"display_name": "Visitor", "password": testPassword})
	if acc.Status != 201 || str(acc.Body, "user", "role") != "guest" {
		t.Fatalf("accept: %d %s", acc.Status, acc.Raw)
	}
	gid := str(acc.Body, "user", "id")
	var convs []string
	rows, err := testPool.Query(context.Background(), `SELECT conversation_id::text FROM conversation_members WHERE user_id=$1 AND left_at IS NULL`, gid)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		convs = append(convs, c)
	}
	rows.Close()
	if len(convs) != 1 || convs[0] != ch {
		t.Fatalf("guest joined %v, want only %s (not the default channel %s)", convs, ch, general)
	}
}
