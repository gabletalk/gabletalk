package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func init() {
	feedGETs["/api/v1/commands"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/commands"} }, memberFeed: true, want: 200}
	feedGETs["/api/v1/admin/slash-commands"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/admin/slash-commands"} }, memberFeed: true}
	privateMutations["POST /api/v1/conversations/{id}/commands"] = mutRoute{"POST", cpath("/commands"), fixed(map[string]any{"command": "mute"})}
	for _, r := range []string{"POST /api/v1/admin/slash-commands", "PATCH /api/v1/admin/slash-commands/{id}",
		"DELETE /api/v1/admin/slash-commands/{id}", "POST /api/v1/admin/slash-commands/{id}/rotate-secret"} {
		otherMutations[r] = "slash commands (admins only), no conversation content: TestSlashCommands"
	}
}

func runCmd(c *client, conv, command, text string) resp {
	return c.do("POST", "/api/v1/conversations/"+conv+"/commands", map[string]any{"command": command, "text": text})
}

func TestBuiltinCommands(t *testing.T) {
	needDB(t)
	owner := mkUser(t, "member")
	member := mkUser(t, "member")
	newbie := mkUser(t, "member")
	ch := owner.mkChannel("public_channel", member)

	l := member.mustOK("GET", "/api/v1/commands", nil, 200)
	if !strings.Contains(string(l.Raw), `"invite"`) || !strings.Contains(string(l.Raw), `"unmute"`) {
		t.Fatalf("commands: %s", l.Raw)
	}
	// /invite follows "add members": only the channel's managers in a public channel
	mention := "[@new](mention:user:" + newbie.id + ")"
	if r := runCmd(member, ch, "/invite", mention); r.Status != 403 {
		t.Fatalf("member /invite: %d %s", r.Status, r.Raw)
	}
	r := owner.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": "/invite", "text": mention}, 200)
	if str(r.Body, "builtin", "command") != "invite" || len(r.Body["builtin"].(map[string]any)["added"].([]any)) != 1 {
		t.Fatalf("invite: %s", r.Raw)
	}
	if r := runCmd(owner, ch, "invite", "nobody"); r.Status != 400 {
		t.Fatalf("invite without mention: %d", r.Status)
	}
	// /topic
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": "topic", "text": "Release week"}, 200)
	if c := member.mustOK("GET", "/api/v1/conversations/"+ch, nil, 200); str(c.Body, "conversation", "topic") != "Release week" {
		t.Fatalf("topic: %s", c.Raw)
	}
	dm := member.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": owner.id}, 201)
	if r := runCmd(member, str(dm.Body, "conversation", "id"), "topic", "x"); r.Status != 400 {
		t.Fatalf("topic in a DM: %d", r.Status)
	}
	// /mute and /unmute change only my own membership
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": "mute"}, 200)
	var muted bool
	_ = testPool.QueryRow(t.Context(), `SELECT muted FROM conversation_members WHERE conversation_id=$1 AND user_id=$2`, ch, member.id).Scan(&muted)
	if !muted {
		t.Fatal("not muted")
	}
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": "unmute"}, 200)
	_ = testPool.QueryRow(t.Context(), `SELECT muted FROM conversation_members WHERE conversation_id=$1 AND user_id=$2`, ch, member.id).Scan(&muted)
	if muted {
		t.Fatal("still muted")
	}
	// not a member, unknown command, bad name
	other := owner.mkChannel("private_channel")
	if r := runCmd(member, other, "mute", ""); !denied(r.Status) {
		t.Fatalf("non-member: %d", r.Status)
	}
	if r := runCmd(member, ch, "nope", ""); r.Status != 404 || errCode(r) != "COMMAND_NOT_FOUND" {
		t.Fatalf("unknown: %d %s", r.Status, r.Raw)
	}
	if r := runCmd(member, ch, "Bad Name!", ""); r.Status != 400 {
		t.Fatalf("bad name: %d", r.Status)
	}
}

func TestSlashCommands(t *testing.T) {
	needDB(t)
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	rc := newReceiver(t)
	var answer struct {
		status int
		body   string
		delay  time.Duration
	}
	answer.status, answer.body = 200, `{"text":"Deploying main","response_type":"ephemeral"}`
	rc.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 0, 512)
		buf := make([]byte, 512)
		for {
			n, err := r.Body.Read(buf)
			b = append(b, buf[:n]...)
			if err != nil {
				break
			}
		}
		var ev map[string]any
		_ = json.Unmarshal(b, &ev)
		rc.mu.Lock()
		rc.got = append(rc.got, gotEvent{Header: r.Header.Clone(), Body: b, Event: ev})
		rc.mu.Unlock()
		time.Sleep(answer.delay)
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	})
	bot := mkBot(t, admin, "messages:read")

	// admin: create, reserved and duplicate names, member forbidden
	if r := member.do("POST", "/api/v1/admin/slash-commands", map[string]any{"bot_id": bot.id, "name": "deploy", "url": rc.srv.URL}); r.Status != 403 {
		t.Fatalf("member: %d", r.Status)
	}
	if r := admin.do("POST", "/api/v1/admin/slash-commands", map[string]any{"bot_id": bot.id, "name": "invite", "url": rc.srv.URL}); errCode(r) != "COMMAND_NAME_TAKEN" {
		t.Fatalf("built-in name: %d %s", r.Status, r.Raw)
	}
	name := strings.ToLower(uniq("deploy"))
	cr := admin.mustOK("POST", "/api/v1/admin/slash-commands", map[string]any{"bot_id": bot.id, "name": "/" + name, "description": "Deploy a branch",
		"usage_hint": "[branch]", "url": rc.srv.URL + "/cmd"}, 201)
	secret, cmdID := str(cr.Body, "secret"), str(cr.Body, "command", "id")
	if str(cr.Body, "command", "name") != name || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("create: %s", cr.Raw)
	}
	if r := admin.do("POST", "/api/v1/admin/slash-commands", map[string]any{"bot_id": bot.id, "name": name, "url": rc.srv.URL}); errCode(r) != "COMMAND_NAME_TAKEN" {
		t.Fatalf("duplicate: %d", r.Status)
	}
	if l := member.mustOK("GET", "/api/v1/commands", nil, 200); !strings.Contains(string(l.Raw), "Deploy a branch") || strings.Contains(string(l.Raw), rc.srv.URL) {
		t.Fatalf("member list: %s", l.Raw)
	}

	ch := member.mkChannel("public_channel")
	secretMsg := member.send(ch, "secret plans")
	_ = secretMsg

	// ephemeral answer; the service gets only the typed text and ids, signed
	r := member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": name, "text": "  main  "}, 200)
	if str(r.Body, "response_type") != "ephemeral" || str(r.Body, "text") != "Deploying main" || r.Body["message"] != nil {
		t.Fatalf("ephemeral: %s", r.Raw)
	}
	g := rc.events("slash_command")
	if len(g) != 1 || !verifySig(secret, g[0]) || str(g[0].Event, "text") != "main" || str(g[0].Event, "command") != "/"+name ||
		str(g[0].Event, "user", "id") != member.id || str(g[0].Event, "conversation", "id") != ch || g[0].Header.Get("X-Event-Id") != str(g[0].Event, "invocation_id") {
		t.Fatalf("invocation: %s", g[0].Body)
	}
	if strings.Contains(string(g[0].Body), "secret plans") {
		t.Fatal("conversation content sent to the command")
	}

	// in_channel: the bot is not a member, so the answer stays with the caller
	answer.body = `{"text":"Deploy started","response_type":"in_channel"}`
	r = member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": name, "text": "main"}, 200)
	if str(r.Body, "response_type") != "ephemeral" || str(r.Body, "notice") != "BOT_NOT_IN_CONVERSATION" || str(r.Body, "text") != "Deploy started" {
		t.Fatalf("in_channel without the bot: %s", r.Raw)
	}
	// once added, it posts as the bot, in a thread when asked
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/members", map[string]any{"user_ids": []string{bot.id}}, 200)
	answer.body = `{"text":"Deploy started [@all](mention:channel)","response_type":"in_channel"}`
	r = member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": name, "text": "main", "thread_root_id": str(secretMsg.Body, "message", "id")}, 200)
	if str(r.Body, "response_type") != "in_channel" || str(r.Body, "message", "sender_id") != bot.id {
		t.Fatalf("in_channel: %s", r.Raw)
	}
	if m := r.Body["message"].(map[string]any); m["mentions"].(map[string]any)["channel"] != false {
		t.Fatalf("mentions parsed in a command answer: %v", m["mentions"])
	}
	th := member.mustOK("GET", "/api/v1/threads/"+str(secretMsg.Body, "message", "id")+"/messages", nil, 200)
	if !strings.Contains(string(th.Raw), "Deploy started") {
		t.Fatalf("thread: %s", th.Raw)
	}

	// failures: HTTP error, invalid answer, timeout
	answer.status = 500
	if r := runCmd(member, ch, name, ""); r.Status != 502 || str(r.Body, "error", "details", "reason") != "HTTP_500" {
		t.Fatalf("500: %d %s", r.Status, r.Raw)
	}
	answer.status, answer.body = 200, `{"response_type":"shout"}`
	if r := runCmd(member, ch, name, ""); str(r.Body, "error", "details", "reason") != "INVALID_RESPONSE" {
		t.Fatalf("invalid: %s", r.Raw)
	}
	answer.body, answer.delay = `{}`, commandTimeout+500*time.Millisecond
	if r := runCmd(member, ch, name, ""); str(r.Body, "error", "details", "reason") != "TIMEOUT" {
		t.Fatalf("timeout: %s", r.Raw)
	}
	answer.delay = 0
	// an empty 2xx answer is fine
	answer.body = ""
	if r := member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": name}, 200); r.Body["text"] != nil {
		t.Fatalf("empty answer: %s", r.Raw)
	}

	// rotate, disable, bot deactivation
	rot := admin.mustOK("POST", "/api/v1/admin/slash-commands/"+cmdID+"/rotate-secret", nil, 200)
	runCmd(member, ch, name, "x")
	all := rc.events("slash_command")
	if !verifySig(str(rot.Body, "secret"), all[len(all)-1]) {
		t.Fatal("rotated secret not used")
	}
	admin.mustOK("PATCH", "/api/v1/admin/slash-commands/"+cmdID, map[string]any{"enabled": false}, 200)
	if r := runCmd(member, ch, name, ""); r.Status != 404 {
		t.Fatalf("disabled command ran: %d", r.Status)
	}
	admin.mustOK("PATCH", "/api/v1/admin/slash-commands/"+cmdID, map[string]any{"enabled": true, "description": "Deploy"}, 200)
	admin.mustOK("DELETE", "/api/v1/admin/bots/"+bot.id, nil, 204)
	if r := runCmd(member, ch, name, ""); r.Status != 404 {
		t.Fatalf("command of a deactivated bot ran: %d", r.Status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/slash-commands/"+cmdID, map[string]any{"enabled": true}); errCode(r) != "BOT_DEACTIVATED" {
		t.Fatalf("enable for deactivated bot: %s", r.Raw)
	}
	l := admin.mustOK("GET", "/api/v1/admin/slash-commands", nil, 200)
	if strings.Contains(string(l.Raw), secret) {
		t.Fatal("secret listed")
	}
	a := admin.mustOK("GET", "/api/v1/admin/audit?limit=100", nil, 200)
	for _, act := range []string{"slash_command.create", "slash_command.update", "slash_command.rotate_secret"} {
		if !strings.Contains(string(a.Raw), act) {
			t.Errorf("audit lacks %s", act)
		}
	}
	admin.mustOK("DELETE", "/api/v1/admin/slash-commands/"+cmdID, nil, 204)
}
