package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func init() {
	feedGETs["/api/v1/admin/bots"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/admin/bots"} }, memberFeed: true}
	for _, r := range []string{"POST /api/v1/admin/bots", "PATCH /api/v1/admin/bots/{id}", "DELETE /api/v1/admin/bots/{id}",
		"POST /api/v1/admin/bots/{id}/reactivate", "POST /api/v1/admin/bots/{id}/tokens", "DELETE /api/v1/admin/bots/{id}/tokens/{token_id}"} {
		otherMutations[r] = "bot accounts (admins only), no conversation content: TestBotAccountsAndScopes"
	}
}

// mkBot creates a bot as admin and returns a client that calls the API with a fresh token.
func mkBot(t *testing.T, admin *client, scopes ...string) *client {
	t.Helper()
	b := admin.mustOK("POST", "/api/v1/admin/bots", map[string]any{"display_name": uniq("Bot "), "description": "test bot"}, 201)
	id := str(b.Body, "bot", "user", "id")
	return botToken(t, admin, id, scopes...)
}

func botToken(t *testing.T, admin *client, botID string, scopes ...string) *client {
	t.Helper()
	tk := admin.mustOK("POST", "/api/v1/admin/bots/"+botID+"/tokens", map[string]any{"name": "ci", "scopes": scopes}, 201)
	c := newClient(t)
	c.id, c.role, c.token = botID, "bot", str(tk.Body, "secret")
	if !strings.HasPrefix(c.token, "bot_") {
		t.Fatalf("secret: %s", tk.Raw)
	}
	return c
}

func TestBotAccountsAndScopes(t *testing.T) {
	needDB(t)
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	ch := member.mkChannel("public_channel")
	other := member.mkChannel("public_channel")

	// only admins manage bots
	if r := member.do("POST", "/api/v1/admin/bots", map[string]any{"display_name": "x"}); r.Status != 403 {
		t.Fatalf("member created a bot: %d", r.Status)
	}
	reader := mkBot(t, admin, "messages:read", "conversations:read")
	writer := botToken(t, admin, reader.id, "messages:write", "messages:read", "conversations:read")

	me := reader.mustOK("GET", "/api/v1/me", nil, 200)
	if str(me.Body, "user", "kind") != "bot" || str(me.Body, "user", "id") != reader.id {
		t.Fatalf("me: %s", me.Raw)
	}
	reader.mustOK("GET", "/api/v1/workspace", nil, 200)

	// a member adds the bot to a channel
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/members", map[string]any{"user_ids": []string{reader.id}}, 200)
	m := member.send(ch, "hello bot")
	reader.mustOK("GET", "/api/v1/conversations/"+ch+"/messages", nil, 200)

	// scope missing
	r := reader.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "hi"})
	if r.Status != 403 || errCode(r) != "SCOPE_REQUIRED" || str(r.Body, "error", "details", "scope") != "messages:write" {
		t.Fatalf("send without scope: %d %s", r.Status, r.Raw)
	}
	sent := writer.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "hi from bot"}, 201)
	if str(sent.Body, "message", "sender_id") != reader.id {
		t.Fatalf("sender: %s", sent.Raw)
	}
	writer.mustOK("POST", "/api/v1/threads/"+str(m.Body, "message", "id")+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "reply"}, 201)
	// still only its own conversations
	if r := writer.do("POST", "/api/v1/conversations/"+other+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x"}); !denied(r.Status) {
		t.Fatalf("bot posted outside its conversations: %d", r.Status)
	}
	// nor reads a public channel it is not in: not the channel, its history, a
	// message, a thread or an attachment
	fid := str(upload(t, member, "a.txt", "", []byte("secret")).Body, "id")
	om := member.mustOK("POST", "/api/v1/conversations/"+other+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "not for bots", "file_ids": []string{fid}}, 201)
	omID := str(om.Body, "message", "id")
	files := botToken(t, admin, reader.id, "files:read")
	for _, c := range []struct {
		who  *client
		path string
	}{
		{writer, "/api/v1/conversations/" + other},
		{writer, "/api/v1/conversations/" + other + "/members"},
		{writer, "/api/v1/conversations/" + other + "/messages"},
		{writer, "/api/v1/conversations/" + other + "/events?after_version=0"},
		{writer, "/api/v1/messages/" + omID},
		{writer, "/api/v1/threads/" + omID},
		{files, "/api/v1/files/" + fid},
	} {
		if r := c.who.do("GET", c.path, nil); r.Status != 404 {
			t.Errorf("bot read %s outside its conversations: %d %s", c.path, r.Status, r.Raw)
		}
	}
	// conversations:join is needed to join a public channel itself
	if r := writer.do("POST", "/api/v1/conversations/"+other+"/join", nil); errCode(r) != "SCOPE_REQUIRED" {
		t.Fatalf("join without scope: %d %s", r.Status, r.Raw)
	}
	joiner := botToken(t, admin, reader.id, "conversations:join")
	joiner.mustOK("POST", "/api/v1/conversations/"+other+"/join", nil, 200)
	// once in, it reads the channel like any member
	writer.mustOK("GET", "/api/v1/messages/"+omID, nil, 200)
	files.mustOK("GET", "/api/v1/files/"+fid, nil, 200)
	// a bot still cannot join a private channel, and a missing one stays missing
	priv := member.mkChannel("private_channel")
	if r := joiner.do("POST", "/api/v1/conversations/"+priv+"/join", nil); r.Status != 404 {
		t.Fatalf("bot joined a private channel: %d %s", r.Status, r.Raw)
	}

	// users see the bot with kind=bot and never its placeholder address, admins neither
	u := admin.mustOK("GET", "/api/v1/users/"+reader.id, nil, 200)
	if str(u.Body, "kind") != "bot" || strings.Contains(string(u.Raw), "bots.invalid") {
		t.Fatalf("user view: %s", u.Raw)
	}
	// not a member in the admin member list or the member endpoints
	ml := admin.mustOK("GET", "/api/v1/admin/members?q=Bot", nil, 200)
	if strings.Contains(string(ml.Raw), reader.id) {
		t.Fatalf("bot listed as member: %s", ml.Raw)
	}
	for _, p := range []string{"/deactivate", "/reactivate", "/2fa/reset", "/sessions/revoke", "/password/reset-link", "/anonymize"} {
		if r := admin.do("POST", "/api/v1/admin/members/"+reader.id+p, map[string]any{}); r.Status != 404 {
			t.Errorf("member endpoint %s on a bot: %d %s", p, r.Status, r.Raw)
		}
	}
	if r := admin.do("PATCH", "/api/v1/admin/members/"+reader.id, map[string]any{"role": "admin"}); r.Status != 404 {
		t.Fatalf("role change on a bot: %d", r.Status)
	}

	// the WebSocket needs conversations:read and messages:read (TestBotWebSocket)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	narrow := mkBot(t, admin, "messages:read")
	_, res, err := websocket.Dial(ctx, strings.Replace(testHTTP.URL, "http", "ws", 1)+"/ws",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + narrow.token}}})
	if err == nil || res == nil || res.StatusCode != 403 {
		t.Fatalf("bot without conversations:read opened the WebSocket: %v %v", err, res)
	}

	// a bot token in the session cookie is not accepted
	ck := newClient(t)
	req, _ := http.NewRequest("GET", testHTTP.URL+"/api/v1/me", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: reader.token})
	if res, err := ck.http.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("bot token as cookie: %v %v", err, res)
	} else {
		_ = res.Body.Close()
	}

	// list, rename, revoke, deactivate, reactivate
	l := admin.mustOK("GET", "/api/v1/admin/bots", nil, 200)
	var found map[string]any
	for _, it := range list(l.Body, "items") {
		if str(it, "user", "id") == reader.id {
			found = it.(map[string]any)
		}
	}
	if found == nil || len(found["tokens"].([]any)) != 4 || strings.Contains(string(l.Raw), reader.token) {
		t.Fatalf("list: %s", l.Raw)
	}
	admin.mustOK("PATCH", "/api/v1/admin/bots/"+reader.id, map[string]any{"display_name": "Renamed bot"}, 200)
	tokID := ""
	for _, tk := range found["tokens"].([]any) {
		if strings.Contains(strings.Join(toStrings(tk.(map[string]any)["scopes"]), ","), "conversations:join") {
			tokID = str(tk, "id")
		}
	}
	admin.mustOK("DELETE", "/api/v1/admin/bots/"+reader.id+"/tokens/"+tokID, nil, 204)
	if r := joiner.do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("revoked token still works: %d", r.Status)
	}
	admin.mustOK("DELETE", "/api/v1/admin/bots/"+reader.id, nil, 204)
	if r := writer.do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("token of a deactivated bot still works: %d", r.Status)
	}
	if r := admin.do("POST", "/api/v1/admin/bots/"+reader.id+"/tokens", map[string]any{"name": "x", "scopes": []string{"users:read"}}); errCode(r) != "BOT_DEACTIVATED" {
		t.Fatalf("token for deactivated bot: %d %s", r.Status, r.Raw)
	}
	admin.mustOK("POST", "/api/v1/admin/bots/"+reader.id+"/reactivate", nil, 200)
	again := botToken(t, admin, reader.id, "users:read")
	again.mustOK("GET", "/api/v1/users", nil, 200)

	// validation
	if r := admin.do("POST", "/api/v1/admin/bots/"+reader.id+"/tokens", map[string]any{"name": "x", "scopes": []string{"admin"}}); r.Status != 400 {
		t.Fatalf("unknown scope: %d", r.Status)
	}
	if r := admin.do("POST", "/api/v1/admin/bots/"+reader.id+"/tokens", map[string]any{"name": "x", "scopes": []string{}}); r.Status != 400 {
		t.Fatalf("no scope: %d", r.Status)
	}
	if r := admin.do("POST", "/api/v1/admin/bots", map[string]any{"display_name": "  "}); r.Status != 400 {
		t.Fatalf("empty name: %d", r.Status)
	}

	// audited
	a := admin.mustOK("GET", "/api/v1/admin/audit?limit=100", nil, 200)
	for _, act := range []string{"bot.create", "bot.update", "bot.token_create", "bot.token_revoke", "bot.deactivate", "bot.reactivate"} {
		if !strings.Contains(string(a.Raw), `"`+act+`"`) {
			t.Errorf("audit lacks %s", act)
		}
	}
	if strings.Contains(string(a.Raw), "bot_") && strings.Contains(string(a.Raw), again.token) {
		t.Fatal("token secret in the audit log")
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

var publicRoutes = map[string]bool{
	"GET /api/v1/workspace/public": true, "POST /api/v1/auth/login": true, "POST /api/v1/auth/login/totp": true,
	"POST /api/v1/auth/password/forgot": true, "POST /api/v1/auth/password/reset": true, "POST /api/v1/auth/join-request": true,
	"GET /api/v1/invites/{token}": true, "POST /api/v1/invites/{token}/accept": true,
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Every signed-in route outside the allowlist refuses a token holding every scope, and
// every allowlisted route exists (a stale entry would hide a renamed route).
func TestBotRouteAllowlist(t *testing.T) {
	needDB(t)
	admin := mkUser(t, "admin")
	bot := mkBot(t, admin, botScopes...)
	routes := walkRoutes(t)
	for k := range botRoutes {
		if !routes[k] {
			t.Errorf("botRoutes lists unknown route %q", k)
		}
	}
	n := 0
	for k := range routes {
		method, path, _ := strings.Cut(k, " ")
		if method == "HEAD" || method == "OPTIONS" || !strings.HasPrefix(path, "/api/v1/") || publicRoutes[k] {
			continue
		}
		if _, ok := botRoutes[k]; ok {
			continue
		}
		p := pathParam.ReplaceAllString(path, newID().String())
		r := bot.do(method, p, map[string]any{})
		if r.Status != 403 || errCode(r) != "BOT_FORBIDDEN" {
			t.Errorf("%s %s: status %d %s, want 403 BOT_FORBIDDEN", method, path, r.Status, errCode(r))
		}
		n++
	}
	if n < 100 {
		t.Fatalf("checked only %d routes", n)
	}
}

// A bot with every scope that is not a member reads nothing private and changes nothing.
func TestBotPrivacyBoundary(t *testing.T) {
	needDB(t)
	f := newPrivFixture(t)
	bot := mkBot(t, f.admin, botScopes...)
	for pattern, build := range privateGETs {
		if _, ok := botRoutes["GET "+pattern]; !ok {
			continue // refused by the allowlist (TestBotRouteAllowlist)
		}
		for _, tg := range f.targets {
			for _, p := range build(tg, f) {
				r := bot.do("GET", p, nil)
				if !denied(r.Status) {
					t.Errorf("bot GET %s (%s): %d", p, tg.kind, r.Status)
				}
				f.assertNoLeak(t, bot, "GET "+p, r, false)
			}
		}
	}
	for _, p := range []string{"/api/v1/sync/conversations?cursor=0&limit=200", "/api/v1/sync/threads?cursor=0&limit=200", "/api/v1/users"} {
		r := bot.mustOK("GET", p, nil, 200)
		f.assertNoLeak(t, bot, "GET "+p, r, true)
	}
	for name, m := range privateMutations {
		if _, ok := botRoutes[name]; !ok {
			continue
		}
		for _, tg := range f.targets {
			var body any
			if m.body != nil {
				body = m.body(tg, f)
			}
			r := bot.do(m.method, m.path(tg, f), body)
			if !denied(r.Status) {
				t.Errorf("bot %s (%s): %d %s", name, tg.kind, r.Status, r.Raw)
			}
			f.assertNoLeak(t, bot, name, r, false)
		}
	}
}
