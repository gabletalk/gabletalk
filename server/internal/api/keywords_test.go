package api

import (
	"encoding/json"
	"testing"
)

func TestKeywordHit(t *testing.T) {
	for _, c := range []struct {
		text string
		kws  []string
		want bool
	}{
		{"The API is down", []string{"api"}, true},
		{"rapid growth", []string{"api"}, false},
		{"api-gateway is down", []string{"api"}, true},
		{"(API)", []string{"api"}, true},
		{"APIs", []string{"api"}, false},
		{"release v2.1 today", []string{"v2.1"}, true},
		{"release v2.10 today", []string{"v2.1"}, false},
		{"Café menu", []string{"café"}, true},
		{"cafés", []string{"café"}, false},
		{"上线计划已经确认", []string{"上线"}, true},
		{"今天的发布推迟了", []string{"发布"}, true},
		{"deploy发布了", []string{"发布"}, true},
		{"deploy发布了", []string{"deploy"}, true},
		{"on-call rotation", []string{"on-call"}, true},
		{"nothing here", []string{"api", "上线"}, false},
		{"", []string{"api"}, false},
		{"api", []string{"  "}, false},
		{"rapid api", []string{"api"}, true}, // second occurrence is a whole word
	} {
		if got := keywordHit(c.text, c.kws); got != c.want {
			t.Errorf("keywordHit(%q, %q) = %v, want %v", c.text, c.kws, got, c.want)
		}
	}
}

func TestParseKeywords(t *testing.T) {
	got, err := parseKeywords(json.RawMessage(`["  API ", "api", "", "上线", "on  call"]`))
	if err != nil || len(got) != 3 || got[0] != "API" || got[1] != "上线" || got[2] != "on call" {
		t.Fatalf("got %q, %v", got, err)
	}
	long := make([]rune, 41)
	for i := range long {
		long[i] = 'x'
	}
	b, _ := json.Marshal([]string{string(long)})
	if _, err := parseKeywords(b); err == nil {
		t.Fatal("41 characters accepted")
	}
	many := make([]string, 31)
	for i := range many {
		many[i] = uniq("k")
	}
	b, _ = json.Marshal(many)
	if _, err := parseKeywords(b); err == nil {
		t.Fatal("31 keywords accepted")
	}
	if _, err := parseKeywords(json.RawMessage(`"api"`)); err == nil {
		t.Fatal("a string accepted")
	}
}

// Keyword alerts end to end: a match notifies like a mention, wherever the member
// would otherwise only hear about mentions; mute, "nothing" and do-not-disturb still win.
func TestKeywordAlerts(t *testing.T) {
	needDB(t)
	setKW := func(u *client, kws ...string) {
		u.t.Helper()
		if kws == nil {
			kws = []string{}
		}
		r := u.mustOK("PATCH", "/api/v1/me/prefs", map[string]any{"keywords": kws}, 200)
		if len(list(r.Body, "keywords")) != len(kws) {
			t.Fatalf("keywords not saved: %s", r.Raw)
		}
	}
	reasons := func(fs []wsFrame) (out []string) {
		for _, n := range notifies(fs) {
			out = append(out, n["reason"].(string))
		}
		return out
	}
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	if r := b.mustOK("GET", "/api/v1/me/prefs", nil, 200); r.Body["keywords"] == nil || len(list(r.Body, "keywords")) != 0 {
		t.Fatalf("keywords default to []: %s", r.Raw)
	}
	setKW(b, "Outage", "上线")
	rx := online(t, b)

	a.send(ch, "small **outage** in eu-west")
	if got := reasons(rx()); len(got) != 1 || got[0] != "keyword" {
		t.Fatalf("channel keyword: %v", got)
	}
	a.send(ch, "明天上线")
	if got := reasons(rx()); len(got) != 1 || got[0] != "keyword" {
		t.Fatalf("Chinese keyword: %v", got)
	}
	a.send(ch, "outages are rare") // not a whole word
	if got := reasons(rx()); len(got) != 0 {
		t.Fatalf("partial word notified: %v", got)
	}
	a.send(ch, "outage, and "+mention(b)) // a mention wins
	if got := reasons(rx()); len(got) != 1 || got[0] != "mention" {
		t.Fatalf("mention + keyword: %v", got)
	}

	// a thread b does not follow
	root := str(a.send(ch, "root").Body, "message", "id")
	rx()
	a.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "the outage is over"}, 201)
	if got := reasons(rx()); len(got) != 1 || got[0] != "keyword" {
		t.Fatalf("thread keyword: %v", got)
	}
	a.mustOK("POST", "/api/v1/threads/"+root+"/messages", map[string]any{"client_msg_no": uniq("r"), "body": "nothing to see"}, 201)
	if got := reasons(rx()); len(got) != 0 {
		t.Fatalf("thread without keyword: %v", got)
	}

	// a forward without a comment matches on the forwarded text
	other := a.mkChannel("public_channel", b)
	src := str(a.send(other, "planned outage tonight").Body, "message", "id")
	rx()
	a.mustOK("POST", "/api/v1/messages/"+src+"/forward", map[string]any{"conversation_id": ch, "client_msg_no": uniq("fw")}, 201)
	if got := reasons(rx()); len(got) != 1 || got[0] != "keyword" {
		t.Fatalf("forward keyword: %v", got)
	}

	// what silences a conversation silences keywords too
	setLevel(t, b, ch, map[string]any{"notify_level": "none"})
	a.send(ch, "outage again")
	if got := reasons(rx()); len(got) != 0 {
		t.Fatalf("level none: %v", got)
	}
	setLevel(t, b, ch, map[string]any{"notify_level": "default", "muted": true})
	a.send(ch, "outage again")
	if got := reasons(rx()); len(got) != 0 {
		t.Fatalf("muted: %v", got)
	}
	setLevel(t, b, ch, map[string]any{"muted": false})
	b.mustOK("PUT", "/api/v1/me/dnd", map[string]any{"minutes": 30}, 200)
	a.send(ch, "outage again")
	if got := reasons(rx()); len(got) != 0 {
		t.Fatalf("do not disturb: %v", got)
	}
	b.mustOK("DELETE", "/api/v1/me/dnd", nil, 204)

	// the sender's own keywords never fire
	setKW(a, "outage")
	rxA := online(t, a)
	a.send(ch, "outage by me")
	if got := reasons(rxA()); len(got) != 0 {
		t.Fatalf("own message: %v", got)
	}
	// clearing the list stops the alerts
	setKW(b)
	rx()
	a.send(ch, "outage once more")
	if got := reasons(rx()); len(got) != 0 {
		t.Fatalf("cleared list: %v", got)
	}
	if r := b.do("PATCH", "/api/v1/me/prefs", map[string]any{"keywords": "outage"}); r.Status != 400 {
		t.Fatalf("string accepted: %d", r.Status)
	}
}
