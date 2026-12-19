package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"server/internal/realtime"
)

// Notification rules end to end. Messages go through the real send endpoint; the test watches what
// reaches each user's (fake) WebSocket connection. DMs, group DMs, mentions and
// "all messages" notify; do not disturb, mute and the sender are excluded; offline users get nothing.

type wsFrame struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

// online registers a connection for u and returns a function that drains it.
func online(t *testing.T, u *client) func() []wsFrame {
	t.Helper()
	c := realtime.NewConn(u.id, func(int, string) {})
	testSrv.hub.Add(c, false)
	t.Cleanup(func() { testSrv.hub.Remove(c) })
	return func() (out []wsFrame) {
		for {
			select {
			case b := <-c.Send:
				var f wsFrame
				if json.Unmarshal(b, &f) == nil {
					out = append(out, f)
				}
			default:
				return out
			}
		}
	}
}

func notifies(fs []wsFrame) (n []map[string]any) {
	for _, f := range fs {
		if f.Type == "notify" {
			n = append(n, f.Data)
		}
	}
	return n
}

func created(fs []wsFrame, conv string) (n int) {
	for _, f := range fs {
		if f.Type == "message.created" {
			if m, ok := f.Data["message"].(map[string]any); ok && m["conversation_id"] == conv {
				n++
			}
		}
	}
	return n
}

func mention(u *client) string { return "[@x](mention:user:" + u.id + ")" }

func mkDM(t *testing.T, a, b *client) string {
	t.Helper()
	r := a.do("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": b.id})
	if r.Status != 200 && r.Status != 201 {
		t.Fatalf("dm: %d %s", r.Status, r.Raw)
	}
	return str(r.Body, "conversation", "id")
}

func setLevel(t *testing.T, u *client, conv string, patch map[string]any) {
	t.Helper()
	u.mustOK("PATCH", "/api/v1/conversations/"+conv+"/membership", patch, 200)
}

func TestNotifyRulesEndToEnd(t *testing.T) {
	needDB(t)

	type tc struct {
		name   string
		run    func(t *testing.T) []wsFrame // returns what the recipient's connection received
		want   string                       // expected notify reason, "" = no notify
		noBody bool                         // the notify must carry no preview
	}
	cases := []tc{
		{name: "DM, default level", want: "dm", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			dm := mkDM(t, a, b)
			rx := online(t, b)
			a.send(dm, "hello there")
			return rx()
		}},
		{name: "group DM, default level", want: "group_dm", run: func(t *testing.T) []wsFrame {
			a, b, c := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
			g := a.mkChannel("group_dm", b, c)
			rx := online(t, b)
			a.send(g, "hi both")
			return rx()
		}},
		{name: "channel, default level (mentions), no mention", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			rx := online(t, b)
			a.send(ch, "just chatting")
			return rx()
		}},
		{name: "channel, mentioned", want: "mention", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			rx := online(t, b)
			a.send(ch, "look "+mention(b))
			return rx()
		}},
		{name: "channel, @channel", want: "mention", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			rx := online(t, b)
			a.send(ch, "[@channel](mention:channel) heads up")
			return rx()
		}},
		{name: "channel set to all messages", want: "all", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			setLevel(t, b, ch, map[string]any{"notify_level": "all"})
			rx := online(t, b)
			a.send(ch, "anything")
			return rx()
		}},
		{name: "channel set to nothing, even when mentioned", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			setLevel(t, b, ch, map[string]any{"notify_level": "none"})
			rx := online(t, b)
			a.send(ch, "look "+mention(b))
			return rx()
		}},
		{name: "DM set to nothing", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			dm := mkDM(t, a, b)
			setLevel(t, b, dm, map[string]any{"notify_level": "none"})
			rx := online(t, b)
			a.send(dm, "hello")
			return rx()
		}},
		{name: "muted channel, even when mentioned", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			setLevel(t, b, ch, map[string]any{"muted": true})
			rx := online(t, b)
			a.send(ch, "look "+mention(b))
			return rx()
		}},
		{name: "do not disturb for 30 minutes, DM", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			dm := mkDM(t, a, b)
			b.mustOK("PUT", "/api/v1/me/dnd", map[string]any{"minutes": 30}, 200)
			rx := online(t, b)
			a.send(dm, "urgent?")
			return rx()
		}},
		{name: "do not disturb ended, DM notifies again", want: "dm", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			dm := mkDM(t, a, b)
			b.mustOK("PUT", "/api/v1/me/dnd", map[string]any{"minutes": 30}, 200)
			b.mustOK("DELETE", "/api/v1/me/dnd", nil, 204)
			rx := online(t, b)
			a.send(dm, "now?")
			return rx()
		}},
		{name: "daily do-not-disturb hours, mentioned", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			now := time.Now().In(time.UTC)
			sched := map[string]any{"enabled": true, "days": []int{}, "start": now.Add(-time.Hour).Format("15:04"), "end": now.Add(time.Hour).Format("15:04")}
			b.mustOK("PATCH", "/api/v1/me/prefs", map[string]any{"dnd_schedule": sched}, 200)
			if _, err := testPool.Exec(t.Context(), `UPDATE users SET timezone='UTC' WHERE id=$1`, b.id); err != nil {
				t.Fatal(err)
			}
			rx := online(t, b)
			a.send(ch, "look "+mention(b))
			return rx()
		}},
		{name: "the sender is never notified of their own message", want: "", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			dm := mkDM(t, a, b)
			setLevel(t, a, dm, map[string]any{"notify_level": "all"})
			rx := online(t, a)
			a.send(dm, "talking to myself "+mention(a))
			return rx()
		}},
		{name: "thread reply notifies a follower", want: "all", run: func(t *testing.T) []wsFrame {
			a, b := mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b)
			root := str(a.send(ch, "root").Body, "message", "id")
			b.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "I follow now"}, 201)
			rx := online(t, b)
			a.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "reply"}, 201)
			return rx()
		}},
		{name: "thread reply does not notify a channel member who does not follow", want: "", run: func(t *testing.T) []wsFrame {
			a, b, c := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
			ch := a.mkChannel("public_channel", b, c)
			root := str(a.send(ch, "root").Body, "message", "id")
			b.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "b follows"}, 201)
			setLevel(t, c, ch, map[string]any{"notify_level": "all"}) // even "all" on the channel does not cover threads
			rx := online(t, c)
			a.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "reply"}, 201)
			return rx()
		}},
		{name: "workspace hides previews: notify carries no message text", want: "dm", noBody: true, run: func(t *testing.T) []wsFrame {
			owner := mkUser(t, "owner")
			owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"notification_preview": "hidden"}, 200)
			t.Cleanup(func() {
				owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"notification_preview": "allow"})
				testSrv.invalidateWorkspace()
			})
			testSrv.invalidateWorkspace()
			a, b := mkUser(t, "member"), mkUser(t, "member")
			dm := mkDM(t, a, b)
			rx := online(t, b)
			a.send(dm, "salary numbers attached")
			return rx()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := notifies(c.run(t))
			if c.want == "" {
				if len(got) != 0 {
					t.Fatalf("want no notify, got %v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("want one notify (%s), got %v", c.want, got)
			}
			if got[0]["reason"] != c.want {
				t.Fatalf("reason = %v, want %s", got[0]["reason"], c.want)
			}
			if p, _ := got[0]["preview"].(string); c.noBody && p != "" {
				t.Fatalf("preview must be empty, got %q", p)
			} else if !c.noBody && p == "" {
				t.Fatalf("preview missing")
			}
		})
	}
}

// Someone removed from a private channel gets nothing from it any more: no message, no notify, not even when
// mentioned or @channel is used.
func TestRemovedFromPrivateChannelGetsNothing(t *testing.T) {
	needDB(t)
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("private_channel", b)
	setLevel(t, b, ch, map[string]any{"notify_level": "all"})
	rx := online(t, b)
	a.send(ch, "before")
	if fs := rx(); created(fs, ch) != 1 || len(notifies(fs)) != 1 {
		t.Fatalf("a member gets the message and a notify: %+v", fs)
	}
	a.mustOK("DELETE", "/api/v1/conversations/"+ch+"/members/"+b.id, nil, 204)
	rx()
	a.send(ch, "secret after removal "+mention(b))
	a.send(ch, "[@channel](mention:channel) secret too")
	fs := rx()
	if created(fs, ch) != 0 || len(notifies(fs)) != 0 {
		t.Fatalf("removed member still receives: %+v", fs)
	}
	for _, f := range fs {
		if b, _ := json.Marshal(f); len(b) > 0 && (strings.Contains(string(b), "secret after removal") || strings.Contains(string(b), "secret too")) {
			t.Fatalf("content leaked in %s", b)
		}
	}
}

// A user who was deactivated gets no notify, even with a connection still registered.
func TestDeactivatedUserGetsNoNotify(t *testing.T) {
	needDB(t)
	admin, a, b := mkUser(t, "admin"), mkUser(t, "member"), mkUser(t, "member")
	dm := mkDM(t, a, b)
	admin.mustOK("POST", "/api/v1/admin/members/"+b.id+"/deactivate", map[string]any{}, 204)
	rx := online(t, b)
	r := a.do("POST", "/api/v1/conversations/"+dm+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "hello?"})
	_ = r // sending to a deactivated user may be refused or accepted; either way nothing is delivered to b
	if n := notifies(rx()); len(n) != 0 {
		t.Fatalf("deactivated user notified: %v", n)
	}
}
