package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func init() {
	feedGETs["/api/v1/admin/event-subscriptions"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/admin/event-subscriptions"} }, memberFeed: true}
	otherGETs["/api/v1/admin/event-subscriptions/{id}/deliveries"] = "delivery records hold ids and status only: TestOutboundEvents"
	for _, r := range []string{"POST /api/v1/admin/event-subscriptions", "PATCH /api/v1/admin/event-subscriptions/{id}",
		"DELETE /api/v1/admin/event-subscriptions/{id}", "POST /api/v1/admin/event-subscriptions/{id}/rotate-secret",
		"POST /api/v1/admin/event-subscriptions/{id}/ping"} {
		otherMutations[r] = "event subscriptions (admins only), no conversation content: TestOutboundEvents"
	}
}

type gotEvent struct {
	Header http.Header
	Body   []byte
	Event  map[string]any
}

// receiver records signed events; status answers each request (200 when it returns 0).
type receiver struct {
	mu     sync.Mutex
	got    []gotEvent
	status func(n int) int
	srv    *httptest.Server
}

func newReceiver(t *testing.T) *receiver {
	rc := &receiver{status: func(int) int { return 200 }}
	rc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var ev map[string]any
		_ = json.Unmarshal(b, &ev)
		rc.mu.Lock()
		rc.got = append(rc.got, gotEvent{Header: r.Header.Clone(), Body: b, Event: ev})
		n := len(rc.got)
		rc.mu.Unlock()
		w.WriteHeader(rc.status(n))
	}))
	t.Cleanup(rc.srv.Close)
	return rc
}

func (rc *receiver) events(typ string) []gotEvent {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	var out []gotEvent
	for _, g := range rc.got {
		if typ == "" || g.Event["type"] == typ {
			out = append(out, g)
		}
	}
	return out
}

// verify checks a request the way examples/bot does: v1=HMAC-SHA256(secret, "v1:<ts>:<body>").
func verifySig(secret string, g gotEvent) bool {
	ts := g.Header.Get("X-Signature-Timestamp")
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || time.Since(time.Unix(t, 0)).Abs() > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v1:" + ts + ":"))
	mac.Write(g.Body)
	want := "v1=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(g.Header.Get("X-Signature")))
}

func runJobs() {
	for testSrv.jobs.RunOne(context.Background()) {
	}
}

func TestOutboundEvents(t *testing.T) {
	needDB(t)
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	rc := newReceiver(t)
	bot := mkBot(t, admin, "messages:write", "messages:read")
	other := mkBot(t, admin, "messages:write")

	// only admins manage subscriptions; validation
	if r := member.do("POST", "/api/v1/admin/event-subscriptions", map[string]any{"bot_id": bot.id, "url": rc.srv.URL, "event_types": []string{"message.created"}}); r.Status != 403 {
		t.Fatalf("member: %d", r.Status)
	}
	for _, bad := range []map[string]any{
		{"bot_id": bot.id, "url": "ftp://x/y", "event_types": []string{"message.created"}},
		{"bot_id": bot.id, "url": "http://user:pw@x/", "event_types": []string{"message.created"}},
		{"bot_id": bot.id, "url": rc.srv.URL, "event_types": []string{}},
		{"bot_id": bot.id, "url": rc.srv.URL, "event_types": []string{"everything"}},
		{"bot_id": member.id, "url": rc.srv.URL, "event_types": []string{"message.created"}},
	} {
		if r := admin.do("POST", "/api/v1/admin/event-subscriptions", bad); r.Status != 400 {
			t.Errorf("bad subscription %v: %d %s", bad, r.Status, r.Raw)
		}
	}
	all := append([]string{}, eventTypes...)
	cr := admin.mustOK("POST", "/api/v1/admin/event-subscriptions", map[string]any{"bot_id": bot.id, "url": rc.srv.URL + "/events", "event_types": all}, 201)
	secret, subID := str(cr.Body, "secret"), str(cr.Body, "subscription", "id")
	if !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("secret: %s", cr.Raw)
	}
	l := admin.mustOK("GET", "/api/v1/admin/event-subscriptions?bot_id="+bot.id, nil, 200)
	if strings.Contains(string(l.Raw), secret) || len(list(l.Body, "items")) != 1 {
		t.Fatalf("list: %s", l.Raw)
	}

	ch := member.mkChannel("public_channel")
	elsewhere := member.mkChannel("public_channel")
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/members", map[string]any{"user_ids": []string{bot.id, other.id}}, 200)
	runJobs()
	if j := rc.events("member.joined"); len(j) == 0 {
		t.Fatal("no member.joined for the bot itself")
	}

	// a message mentioning the bot: message.created and mention, signed, with the content
	body := "deploy please [@bot](mention:user:" + bot.id + ")"
	sent := member.send(ch, body)
	mid := str(sent.Body, "message", "id")
	member.send(elsewhere, "not for the bot")
	runJobs()
	created := rc.events("message.created")
	var got *gotEvent
	for i := range created {
		if str(created[i].Event, "data", "message", "id") == mid {
			got = &created[i]
		}
	}
	if got == nil {
		t.Fatalf("no message.created: %d events", len(rc.events("")))
	}
	if !verifySig(secret, *got) || got.Header.Get("X-Event-Id") != str(got.Event, "id") || got.Header.Get("X-Event-Type") != "message.created" {
		t.Fatalf("signature or headers: %v", got.Header)
	}
	if str(got.Event, "data", "message", "body") != body || str(got.Event, "data", "conversation", "id") != ch ||
		str(got.Event, "data", "conversation", "type") != "public_channel" || str(got.Event, "bot_id") != bot.id {
		t.Fatalf("event: %s", got.Body)
	}
	if m := rc.events("mention"); len(m) != 1 || str(m[0].Event, "data", "message", "id") != mid {
		t.Fatalf("mention: %d", len(m))
	}
	for _, g := range rc.events("") {
		if strings.Contains(string(g.Body), "not for the bot") || str(g.Event, "data", "conversation", "id") == elsewhere {
			t.Fatalf("event from a conversation the bot is not in: %s", g.Body)
		}
	}
	// a tampered body fails verification
	bad := *got
	bad.Body = []byte(strings.Replace(string(got.Body), "deploy", "delete", 1))
	if verifySig(secret, bad) {
		t.Fatal("tampered body verified")
	}

	// reactions, edits, deletes
	member.mustOK("PUT", "/api/v1/messages/"+mid+"/reactions/%F0%9F%91%8D", nil, 204)
	member.mustOK("DELETE", "/api/v1/messages/"+mid+"/reactions/%F0%9F%91%8D", nil, 204)
	member.mustOK("PATCH", "/api/v1/messages/"+mid, map[string]any{"body": "edited"}, 200)
	member.mustOK("DELETE", "/api/v1/messages/"+mid, nil, 204)
	runJobs()
	for _, typ := range []string{"reaction.added", "reaction.removed", "message.updated", "message.deleted"} {
		if len(rc.events(typ)) != 1 {
			t.Errorf("%s: %d events", typ, len(rc.events(typ)))
		}
	}
	if ra := rc.events("reaction.added"); len(ra) == 1 && (str(ra[0].Event, "data", "emoji") != "👍" || str(ra[0].Event, "data", "user_id") != member.id) {
		t.Errorf("reaction: %s", ra[0].Body)
	}

	// what the bot itself does is not sent back to it; another bot's message is
	before := len(rc.events("message.created"))
	bot.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "my own"}, 201)
	other.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "from another bot"}, 201)
	runJobs()
	after := rc.events("message.created")[before:]
	if len(after) != 1 || str(after[0].Event, "data", "message", "body") != "from another bot" {
		t.Fatalf("own or other bot messages: %d", len(after))
	}

	// removed from the conversation before delivery: nothing is sent from it
	n := len(rc.events(""))
	member.send(ch, "queued while member")
	member.mustOK("DELETE", "/api/v1/conversations/"+ch+"/members/"+bot.id, nil, 204)
	runJobs()
	for _, g := range rc.events("")[n:] {
		if strings.Contains(string(g.Body), "queued while member") {
			t.Fatal("delivered after the bot left")
		}
	}
	d := admin.mustOK("GET", "/api/v1/admin/event-subscriptions/"+subID+"/deliveries?state=failed", nil, 200)
	if !strings.Contains(string(d.Raw), "NOT_A_MEMBER") {
		t.Fatalf("deliveries: %s", d.Raw)
	}
	if strings.Contains(string(d.Raw), "queued while member") {
		t.Fatal("delivery records hold content")
	}

	// ping, rotate (old secret stops verifying), disable
	p := admin.mustOK("POST", "/api/v1/admin/event-subscriptions/"+subID+"/ping", nil, 200)
	if p.Body["delivered"] != true || num(p.Body, "status_code") != 200 {
		t.Fatalf("ping: %s", p.Raw)
	}
	rot := admin.mustOK("POST", "/api/v1/admin/event-subscriptions/"+subID+"/rotate-secret", nil, 200)
	secret2 := str(rot.Body, "secret")
	admin.mustOK("POST", "/api/v1/admin/event-subscriptions/"+subID+"/ping", nil, 200)
	pings := rc.events("ping")
	if len(pings) != 2 || !verifySig(secret, pings[0]) || verifySig(secret, pings[1]) || !verifySig(secret2, pings[1]) {
		t.Fatal("rotation")
	}
	admin.mustOK("PATCH", "/api/v1/admin/event-subscriptions/"+subID, map[string]any{"enabled": false}, 200)
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/members", map[string]any{"user_ids": []string{bot.id}}, 200)
	n = len(rc.events(""))
	member.send(ch, "while disabled")
	runJobs()
	if len(rc.events("")) != n {
		t.Fatal("delivered while disabled")
	}

	a := admin.mustOK("GET", "/api/v1/admin/audit?limit=100", nil, 200)
	for _, act := range []string{"event_subscription.create", "event_subscription.update", "event_subscription.rotate_secret"} {
		if !strings.Contains(string(a.Raw), act) {
			t.Errorf("audit lacks %s", act)
		}
	}
	if strings.Contains(string(a.Raw), rc.srv.URL) {
		t.Error("subscription URL in the audit log")
	}
	admin.mustOK("DELETE", "/api/v1/admin/event-subscriptions/"+subID, nil, 204)
}

// The event id stays the same on every retry; a receiver that is down gets retried with
// backoff until the job lands in the dead-letter list.
func TestOutboundEventRetries(t *testing.T) {
	needDB(t)
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	rc := newReceiver(t)
	rc.status = func(n int) int {
		if n == 1 {
			return 503
		}
		return 200
	}
	bot := mkBot(t, admin, "messages:read")
	admin.mustOK("POST", "/api/v1/admin/event-subscriptions", map[string]any{"bot_id": bot.id, "url": rc.srv.URL, "event_types": []string{"message.created"}}, 201)
	down := mkBot(t, admin, "messages:read")
	dsub := admin.mustOK("POST", "/api/v1/admin/event-subscriptions", map[string]any{"bot_id": down.id, "url": "http://127.0.0.1:1/unreachable", "event_types": []string{"message.created"}}, 201)
	dsubID := str(dsub.Body, "subscription", "id")
	ch := member.mkChannel("public_channel", &client{id: bot.id}, &client{id: down.id})
	member.send(ch, "retry me")
	ctx := context.Background()
	for i := 0; i < deliveryMaxAttempts+2; i++ {
		runJobs()
		_, _ = testPool.Exec(ctx, `UPDATE jobs SET run_at = now() WHERE kind = 'event_delivery' AND state = 'queued'`)
	}
	got := rc.events("message.created")
	if len(got) != 2 || got[0].Header.Get("X-Event-Id") != got[1].Header.Get("X-Event-Id") {
		t.Fatalf("retry: %d deliveries", len(got))
	}
	var state string
	var attempts int
	if err := testPool.QueryRow(ctx, `SELECT state, attempts FROM event_deliveries WHERE subscription_id = $1`, dsubID).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || attempts != deliveryMaxAttempts {
		t.Fatalf("unreachable delivery: %s after %d attempts", state, attempts)
	}
	var dead int
	_ = testPool.QueryRow(ctx, `SELECT count(*) FROM jobs j JOIN event_deliveries d ON d.id::text = j.payload->>'delivery_id'
		WHERE j.kind = 'event_delivery' AND j.state = 'dead' AND d.subscription_id = $1`, dsubID).Scan(&dead)
	if dead != 1 {
		t.Fatalf("dead-letter jobs: %d", dead)
	}
	// backoff: a failed attempt is scheduled later, not run again at once
	member.send(ch, "again")
	runJobs()
	var runAt time.Time
	_ = testPool.QueryRow(ctx, `SELECT j.run_at FROM jobs j JOIN event_deliveries d ON d.id::text = j.payload->>'delivery_id'
		WHERE j.state = 'queued' AND d.subscription_id = $1`, dsubID).Scan(&runAt)
	if time.Until(runAt) < 5*time.Second {
		t.Fatalf("no backoff: next attempt at %v", runAt)
	}
	// deactivating the bot switches its subscriptions off
	admin.mustOK("DELETE", "/api/v1/admin/bots/"+down.id, nil, 204)
	l := admin.mustOK("GET", "/api/v1/admin/event-subscriptions?bot_id="+down.id, nil, 200)
	if list(l.Body, "items")[0].(map[string]any)["enabled"] != false {
		t.Fatalf("subscription still enabled: %s", l.Raw)
	}
}
