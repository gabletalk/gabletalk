package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// wsReader collects the frames of a connection in the background.
type wsReader struct {
	frames chan map[string]any
	closed chan websocket.StatusCode
}

func readAll(ctx context.Context, conn *websocket.Conn) *wsReader {
	r := &wsReader{frames: make(chan map[string]any, 256), closed: make(chan websocket.StatusCode, 1)}
	go func() {
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				r.closed <- websocket.CloseStatus(err)
				return
			}
			var f map[string]any
			_ = json.Unmarshal(data, &f)
			r.frames <- f
		}
	}()
	return r
}

// next returns the first frame matching ok within the timeout, or nil.
func (r *wsReader) next(ok func(map[string]any) bool, d time.Duration) map[string]any {
	end := time.After(d)
	for {
		select {
		case f := <-r.frames:
			if ok(f) {
				return f
			}
		case <-end:
			return nil
		}
	}
}

func frameOf(typ, conv string) func(map[string]any) bool {
	return func(f map[string]any) bool {
		if f["type"] != typ {
			return false
		}
		m, _ := f["data"].(map[string]any)["message"].(map[string]any)
		return conv == "" || (m != nil && m["conversation_id"] == conv)
	}
}

func TestBotWebSocket(t *testing.T) {
	needDB(t)
	admin := mkUser(t, "admin")
	member := mkUser(t, "member")
	bot := mkBot(t, admin, "conversations:read", "messages:read")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// a token without a needed scope is refused at the handshake
	for _, scopes := range [][]string{{"messages:read"}, {"conversations:read"}} {
		b := mkBot(t, admin, scopes...)
		_, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(testHTTP.URL, "http")+"/ws",
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + b.token}}})
		if err == nil || res == nil || res.StatusCode != 403 {
			t.Fatalf("%v: %v %v", scopes, err, res)
		}
	}

	joined := member.mkChannel("public_channel")
	member.mustOK("POST", "/api/v1/conversations/"+joined+"/members", map[string]any{"user_ids": []string{bot.id}}, 200)
	private := member.mkChannel("private_channel")
	member.mustOK("POST", "/api/v1/conversations/"+private+"/members", map[string]any{"user_ids": []string{bot.id}}, 200)
	other := member.mkChannel("public_channel") // the bot is not in it
	dm := member.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": admin.id}, 201)
	dmID := str(dm.Body, "conversation", "id")

	conn := dialWS(t, ctx, bot.token)
	defer func() { _ = conn.CloseNow() }()
	rd := readAll(ctx, conn)
	if h := rd.next(func(f map[string]any) bool { return f["type"] == "hello" }, 5*time.Second); h == nil || h["data"].(map[string]any)["user_id"] != bot.id {
		t.Fatalf("hello: %v", h)
	}
	send := func(f map[string]any) {
		b, _ := json.Marshal(f)
		if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}

	// subscriptions: member conversations only; presence needs users:read
	send(map[string]any{"type": "subscribe", "id": "s1", "data": map[string]any{"conversation_ids": []string{joined, other, dmID}, "presence_user_ids": []string{member.id}}})
	ack := rd.next(func(f map[string]any) bool { return f["type"] == "ack" && f["id"] == "s1" }, 5*time.Second)
	if ack == nil {
		t.Fatal("no ack")
	}
	ab, _ := json.Marshal(ack["data"])
	if !strings.Contains(string(ab), joined) || strings.Count(string(ab), `"NOT_FOUND"`) != 2 || !strings.Contains(string(ab), `"SCOPE_REQUIRED"`) ||
		!strings.Contains(string(ab), `"presence_user_ids":[]`) {
		t.Fatalf("ack: %s", ab)
	}
	// typing needs messages:write
	send(map[string]any{"type": "typing", "id": "t1", "data": map[string]any{"conversation_id": joined}})
	if e := rd.next(func(f map[string]any) bool { return f["type"] == "error" && f["id"] == "t1" }, 5*time.Second); e == nil || e["data"].(map[string]any)["code"] != "SCOPE_REQUIRED" {
		t.Fatalf("typing: %v", e)
	}

	// messages of member conversations arrive; others do not
	member.send(other, "not for the bot")
	member.send(dmID, "private talk")
	member.send(joined, "hello bot")
	member.send(private, "secret plans")
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		f := rd.next(frameOf("message.created", ""), 5*time.Second)
		if f == nil {
			t.Fatalf("missing message.created, got %v", got)
		}
		got[f["data"].(map[string]any)["message"].(map[string]any)["conversation_id"].(string)] = true
	}
	if !got[joined] || !got[private] {
		t.Fatalf("delivered: %v", got)
	}
	if f := rd.next(frameOf("message.created", ""), 500*time.Millisecond); f != nil {
		t.Fatalf("a message from a conversation the bot is not in: %v", f)
	}

	// removed from the public channel it subscribed to: nothing more from it
	member.mustOK("DELETE", "/api/v1/conversations/"+joined+"/members/"+bot.id, nil, 204)
	member.send(joined, "after removal")
	if f := rd.next(frameOf("message.created", joined), 500*time.Millisecond); f != nil {
		t.Fatalf("delivered after removal: %v", f)
	}

	// revoking the token closes its connections
	admin.mustOK("DELETE", "/api/v1/admin/bots/"+bot.id+"/tokens/"+botTokenID(t, admin, bot.id), nil, 204)
	select {
	case code := <-rd.closed:
		if code != 4401 {
			t.Fatalf("close code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("connection still open after the token was revoked")
	}

	// deactivating the bot closes every connection
	tok := botToken(t, admin, bot.id, "conversations:read", "messages:read")
	conn2 := dialWS(t, ctx, tok.token)
	defer func() { _ = conn2.CloseNow() }()
	rd2 := readAll(ctx, conn2)
	rd2.next(func(f map[string]any) bool { return f["type"] == "hello" }, 5*time.Second)
	admin.mustOK("DELETE", "/api/v1/admin/bots/"+bot.id, nil, 204)
	select {
	case code := <-rd2.closed:
		if code != 4401 {
			t.Fatalf("close code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("connection still open after the bot was deactivated")
	}
	if _, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(testHTTP.URL, "http")+"/ws",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + tok.token}}}); err == nil || res == nil || res.StatusCode != 401 {
		t.Fatalf("deactivated bot reconnected: %v", errors.Join(err))
	}
}

// botTokenID returns the id of the bot's newest unrevoked token.
func botTokenID(t *testing.T, admin *client, botID string) string {
	t.Helper()
	var id string
	if err := testPool.QueryRow(t.Context(), `SELECT id::text FROM bot_tokens WHERE bot_id=$1 AND revoked_at IS NULL ORDER BY created_at DESC LIMIT 1`, botID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
