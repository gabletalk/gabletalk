package api

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestExampleBot runs examples/bot/bot.mjs (the example shipped to buyers) against this server:
// it must accept the server's signatures, answer a mention in its thread and answer a slash
// command. Skipped where Node.js or the example is not available.
func TestExampleBot(t *testing.T) {
	needDB(t)
	script, _ := filepath.Abs(filepath.FromSlash("../../../examples/bot/bot.mjs"))
	node, err := exec.LookPath("node")
	if _, serr := os.Stat(script); err != nil || serr != nil {
		t.Skip("node or examples/bot not available")
	}
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	name := uniq("Helper ")
	b := admin.mustOK("POST", "/api/v1/admin/bots", map[string]any{"display_name": name}, 201)
	botID := str(b.Body, "bot", "user", "id")
	bot := botToken(t, admin, botID, "messages:write")

	// the subscription and the command need the bot's address, and the bot needs their secrets:
	// create them with a placeholder address, start the bot, then point them at it
	sub := admin.mustOK("POST", "/api/v1/admin/event-subscriptions", map[string]any{"bot_id": botID, "url": "http://127.0.0.1:9/", "event_types": []string{"mention"}}, 201)
	cmdName := strings.ToLower(uniq("hello"))
	cmd := admin.mustOK("POST", "/api/v1/admin/slash-commands", map[string]any{"bot_id": botID, "name": cmdName, "url": "http://127.0.0.1:9/"}, 201)

	p := exec.Command(node, script)
	p.Env = append(os.Environ(), "API_URL="+testHTTP.URL, "BOT_TOKEN="+bot.token, "EVENT_SECRET="+str(sub.Body, "secret"),
		"COMMAND_SECRET="+str(cmd.Body, "secret"), "PORT=0")
	out, err := p.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.Stderr = os.Stderr
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Process.Kill(); _ = p.Wait() })
	port := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		re := regexp.MustCompile(`listening on port (\d+)`)
		for sc.Scan() {
			if m := re.FindStringSubmatch(sc.Text()); m != nil {
				port <- m[1]
			}
		}
	}()
	var base string
	select {
	case pt := <-port:
		base = "http://127.0.0.1:" + pt
	case <-time.After(10 * time.Second):
		t.Fatal("the example bot did not start")
	}
	admin.mustOK("PATCH", "/api/v1/admin/event-subscriptions/"+str(sub.Body, "subscription", "id"), map[string]any{"url": base + "/events"}, 200)
	admin.mustOK("PATCH", "/api/v1/admin/slash-commands/"+str(cmd.Body, "command", "id"), map[string]any{"url": base + "/commands"}, 200)

	ch := member.mkChannel("public_channel")
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/members", map[string]any{"user_ids": []string{botID}}, 200)
	m := member.send(ch, "["+"@"+name+"](mention:user:"+botID+") deploy now")
	root := str(m.Body, "message", "id")
	runJobs()
	th := member.mustOK("GET", "/api/v1/threads/"+root+"/messages", nil, 200)
	if !strings.Contains(string(th.Raw), "You said: @"+name+" deploy now") || !strings.Contains(string(th.Raw), botID) {
		t.Fatalf("no answer from the example bot in the thread: %s", th.Raw)
	}
	var state string
	_ = testPool.QueryRow(t.Context(), `SELECT state FROM event_deliveries WHERE subscription_id=$1`, str(sub.Body, "subscription", "id")).Scan(&state)
	if state != "delivered" {
		t.Fatalf("delivery: %s", state)
	}

	r := member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": cmdName, "text": "there"}, 200)
	if !strings.HasSuffix(str(r.Body, "text"), "you typed: there") {
		t.Fatalf("command: %s", r.Raw)
	}
	r = member.mustOK("POST", "/api/v1/conversations/"+ch+"/commands", map[string]any{"command": cmdName, "text": "public Shipped"}, 200)
	if str(r.Body, "message", "body") != "Shipped" || str(r.Body, "message", "sender_id") != botID {
		t.Fatalf("in_channel: %s", r.Raw)
	}
}

// TestExampleStreamBot runs examples/bot/stream.mjs (the WebSocket variant of the example) against
// this server: it must connect with its bot token, answer a mention in its thread, and stop
// for good when its token is revoked. Skipped where Node.js or the example is not available.
func TestExampleStreamBot(t *testing.T) {
	needDB(t)
	script, _ := filepath.Abs(filepath.FromSlash("../../../examples/bot/stream.mjs"))
	node, err := exec.LookPath("node")
	if _, serr := os.Stat(script); err != nil || serr != nil {
		t.Skip("node or examples/bot not available")
	}
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	name := uniq("Streamer ")
	b := admin.mustOK("POST", "/api/v1/admin/bots", map[string]any{"display_name": name}, 201)
	botID := str(b.Body, "bot", "user", "id")
	bot := botToken(t, admin, botID, "conversations:read", "messages:read", "messages:write")

	p := exec.Command(node, script)
	p.Env = append(os.Environ(), "API_URL="+testHTTP.URL, "BOT_TOKEN="+bot.token)
	out, err := p.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.Stderr = os.Stderr
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Process.Kill(); _ = p.Wait() })
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitLine := func(prefix string) {
		t.Helper()
		end := time.After(10 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatalf("the example exited before %q", prefix)
				}
				if strings.HasPrefix(l, prefix) {
					return
				}
			case <-end:
				t.Fatalf("no %q from the example", prefix)
			}
		}
	}
	waitLine("connected")

	ch := member.mkChannel("public_channel")
	member.mustOK("POST", "/api/v1/conversations/"+ch+"/members", map[string]any{"user_ids": []string{botID}}, 200)
	m := member.send(ch, "["+"@"+name+"](mention:user:"+botID+") status?")
	root := str(m.Body, "message", "id")
	deadline := time.Now().Add(10 * time.Second)
	for {
		th := member.mustOK("GET", "/api/v1/threads/"+root+"/messages", nil, 200)
		if strings.Contains(string(th.Raw), "You said: @"+name+" status?") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no answer from the stream bot: %s", th.Raw)
		}
		time.Sleep(100 * time.Millisecond)
	}

	admin.mustOK("DELETE", "/api/v1/admin/bots/"+botID+"/tokens/"+botTokenID(t, admin, botID), nil, 204)
	waitLine("closed for good (4401)")
}
