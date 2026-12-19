package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func draftList(c *client) []map[string]any {
	c.t.Helper()
	var out []map[string]any
	for _, it := range list(c.mustOK("GET", "/api/v1/me/drafts", nil, 200).Body, "items") {
		out = append(out, it.(map[string]any))
	}
	return out
}

// TestDrafts: save, list, replace, remove; conversation and thread composers; access.
func TestDrafts(t *testing.T) {
	a, b, c := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	priv := a.mkChannel("private_channel", b)
	pub := a.mkChannel("public_channel")
	root := str(a.send(priv, "root").Body, "message", "id")
	reply := str(b.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "reply"}, 201).Body, "message", "id")

	if got := draftList(a); len(got) != 0 {
		t.Fatalf("empty list: %v", got)
	}
	d := a.mustOK("PUT", "/api/v1/me/drafts/"+priv, map[string]any{"body": "half a **thought**"}, 200).Body["draft"].(map[string]any)
	if d["stream_id"] != priv || d["conversation_id"] != priv || d["root_message_id"] != nil || d["body"] != "half a **thought**" {
		t.Fatalf("conversation draft: %v", d)
	}
	time.Sleep(5 * time.Millisecond)
	d = a.mustOK("PUT", "/api/v1/me/drafts/"+root, map[string]any{"body": "in the thread"}, 200).Body["draft"].(map[string]any)
	if d["stream_id"] != root || d["conversation_id"] != priv || d["root_message_id"] != root {
		t.Fatalf("thread draft: %v", d)
	}
	time.Sleep(5 * time.Millisecond)
	// a public channel I have not joined: readable, so a draft is fine
	b.mustOK("PUT", "/api/v1/me/drafts/"+pub, map[string]any{"body": "hello all"}, 200)

	got := draftList(a)
	if len(got) != 2 || got[0]["stream_id"] != root || got[1]["stream_id"] != priv {
		t.Fatalf("newest first: %v", got)
	}
	// replace: moves to the top
	time.Sleep(5 * time.Millisecond)
	a.mustOK("PUT", "/api/v1/me/drafts/"+priv, map[string]any{"body": "a whole thought"}, 200)
	if got := draftList(a); got[0]["stream_id"] != priv || got[0]["body"] != "a whole thought" {
		t.Fatalf("after replace: %v", got)
	}
	// drafts are personal
	if got := draftList(b); len(got) != 1 || got[0]["stream_id"] != pub {
		t.Fatalf("b's list: %v", got)
	}

	// not readable, not a stream, too long
	for name, id := range map[string]string{"someone else's private channel": priv, "a thread there": root, "a reply": reply, "unknown": newID().String()} {
		who := c
		if name == "a reply" {
			who = a
		}
		if r := who.do("PUT", "/api/v1/me/drafts/"+id, map[string]any{"body": "x"}); r.Status != 404 {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	if r := a.do("PUT", "/api/v1/me/drafts/"+priv, map[string]any{"body": strings.Repeat("x", maxBodyRunes+1)}); r.Status != 413 {
		t.Fatalf("too long: %d", r.Status)
	}

	// empty body and DELETE both remove; DELETE of nothing is fine
	a.mustOK("PUT", "/api/v1/me/drafts/"+root, map[string]any{"body": ""}, 204)
	a.mustOK("DELETE", "/api/v1/me/drafts/"+root, nil, 204)
	if got := draftList(a); len(got) != 1 || got[0]["stream_id"] != priv {
		t.Fatalf("after removing the thread draft: %v", got)
	}

	// losing access hides the draft; it can still be deleted
	b.mustOK("PUT", "/api/v1/me/drafts/"+priv, map[string]any{"body": "b was here"}, 200)
	a.mustOK("DELETE", "/api/v1/conversations/"+priv+"/members/"+b.id, nil, 204)
	if got := draftList(b); len(got) != 1 || got[0]["stream_id"] != pub {
		t.Fatalf("removed member still lists the draft: %v", got)
	}
	if r := b.do("PUT", "/api/v1/me/drafts/"+priv, map[string]any{"body": "again"}); r.Status != 404 {
		t.Fatalf("removed member saved a draft: %d", r.Status)
	}
	b.mustOK("DELETE", "/api/v1/me/drafts/"+priv, nil, 204)
	var n int
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM drafts WHERE user_id=$1 AND stream_id=$2`, b.id, priv).Scan(&n); err != nil || n != 0 {
		t.Fatalf("row left: %d %v", n, err)
	}

	// anonymizing removes every draft
	admin := mkUser(t, "admin")
	admin.mustOK("POST", "/api/v1/admin/members/"+a.id+"/anonymize", map[string]any{"confirm": true}, 204)
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM drafts WHERE user_id=$1`, a.id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("drafts kept after anonymize: %d %v", n, err)
	}
}

// TestDraftEvent: my other devices get draft.updated (valid against ws-events.schema.json); nobody else does.
func TestDraftEvent(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	sch, err := serverFrame()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	other := dialWS(t, ctx, a.bearer().token)
	defer func() { _ = other.CloseNow() }()
	spy := dialWS(t, ctx, b.bearer().token)
	defer func() { _ = spy.CloseNow() }()
	readFrame(t, ctx, other)
	readFrame(t, ctx, spy)

	a.mustOK("PUT", "/api/v1/me/drafts/"+ch, map[string]any{"body": "typing on the laptop"}, 200)
	a.mustOK("DELETE", "/api/v1/me/drafts/"+ch, nil, 204)
	var bodies []string
	for len(bodies) < 2 {
		_, data, err := other.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var fr map[string]any
		_ = json.Unmarshal(data, &fr)
		if fr["type"] != "draft.updated" {
			continue
		}
		inst, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(data)))
		if err := sch.Validate(inst); err != nil {
			t.Fatalf("frame does not match the schema: %v\n%s", err, data)
		}
		if str(fr, "data", "stream_id") != ch || str(fr, "data", "conversation_id") != ch {
			t.Fatalf("frame: %s", data)
		}
		bodies = append(bodies, str(fr, "data", "body"))
	}
	if bodies[0] != "typing on the laptop" || bodies[1] != "" {
		t.Fatalf("bodies: %q", bodies)
	}
	if err := spy.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"end","data":{}}`)); err != nil {
		t.Fatal(err)
	}
	for {
		fr := readFrame(t, ctx, spy)
		if fr["type"] == "draft.updated" {
			t.Fatalf("another user received a draft: %v", fr)
		}
		if fr["type"] == "pong" {
			break
		}
	}
}
