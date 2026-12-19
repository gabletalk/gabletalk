package api

import (
	"encoding/json"
	"testing"
	"time"

	"server/internal/realtime"
)

// TestCustomStatus: set, read everywhere a user is shown, validate, expire, clear.
func TestCustomStatus(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")

	// b watches a's presence
	c := realtime.NewConn(b.id, func(int, string) {})
	testSrv.hub.Add(c, false)
	t.Cleanup(func() { testSrv.hub.Remove(c) })
	testSrv.hub.SubscribePresence(c, []string{a.id}, true)
	drain := func() (out []wsFrame) {
		for {
			select {
			case raw := <-c.Send:
				var f wsFrame
				if json.Unmarshal(raw, &f) == nil && f.Type == "presence" {
					out = append(out, f)
				}
			default:
				return out
			}
		}
	}

	if r := b.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); r.Body["custom_status"] != nil {
		t.Fatalf("no status yet: %s", r.Raw)
	}
	set := a.mustOK("PUT", "/api/v1/me/status", map[string]any{"emoji": "🌴", "text": "  On  holiday ", "expires_at": nil}, 200)
	if str(set.Body, "custom_status", "text") != "On holiday" || str(set.Body, "custom_status", "emoji") != "🌴" {
		t.Fatalf("set: %s", set.Raw)
	}
	fs := drain()
	if len(fs) != 1 || fs[0].Data["user_id"] != a.id || str(fs[0].Data, "custom_status", "text") != "On holiday" {
		t.Fatalf("presence frame: %v", fs)
	}
	// every place a user object appears carries it
	if r := b.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); str(r.Body, "custom_status", "emoji") != "🌴" {
		t.Fatalf("GET /users/{id}: %s", r.Raw)
	}
	if r := b.mustOK("GET", "/api/v1/users?ids="+a.id, nil, 200); str(list(r.Body, "items")[0], "custom_status", "text") != "On holiday" {
		t.Fatalf("GET /users: %s", r.Raw)
	}
	if r := a.mustOK("GET", "/api/v1/me", nil, 200); str(r.Body, "user", "custom_status", "text") != "On holiday" {
		t.Fatalf("GET /me: %s", r.Raw)
	}
	if r := b.mustOK("GET", "/api/v1/presence?user_ids="+a.id, nil, 200); str(list(r.Body, "items")[0], "custom_status", "emoji") != "🌴" {
		t.Fatalf("GET /presence: %s", r.Raw)
	}

	// text only and emoji only are both fine
	a.mustOK("PUT", "/api/v1/me/status", map[string]any{"text": "Heads down"}, 200)
	a.mustOK("PUT", "/api/v1/me/status", map[string]any{"emoji": "👍🏽"}, 200)
	a.mustOK("PUT", "/api/v1/me/status", map[string]any{"emoji": "🏳️‍🌈", "text": "x"}, 200)

	long := make([]rune, 101)
	for i := range long {
		long[i] = 'x'
	}
	for name, body := range map[string]map[string]any{
		"empty":            {"emoji": "", "text": "  "},
		"text as emoji":    {"emoji": "ab", "text": "x"},
		"emoji with space": {"emoji": "🌴 ", "text": "x"},
		"too long":         {"text": string(long)},
		"past expiry":      {"text": "x", "expires_at": time.Now().Add(-time.Hour).Format(time.RFC3339)},
		"far expiry":       {"text": "x", "expires_at": time.Now().Add(400 * 24 * time.Hour).Format(time.RFC3339)},
		"bad expiry":       {"text": "x", "expires_at": "tomorrow"},
	} {
		if r := a.do("PUT", "/api/v1/me/status", body); r.Status != 400 || errCode(r) != "VALIDATION_FAILED" {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}

	// an expired status reads as none, without anything having to clear it
	a.mustOK("PUT", "/api/v1/me/status", map[string]any{"text": "Back soon", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339)}, 200)
	if r := b.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); str(r.Body, "custom_status", "expires_at") == "" {
		t.Fatalf("expires_at: %s", r.Raw)
	}
	if _, err := testSrv.pool.Exec(t.Context(), `UPDATE users SET status_expires_at=now() - interval '1 second' WHERE id=$1`, uuidMust(a.id)); err != nil {
		t.Fatal(err)
	}
	if r := b.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); r.Body["custom_status"] != nil {
		t.Fatalf("expired status still shown: %s", r.Raw)
	}

	// clear
	a.mustOK("PUT", "/api/v1/me/status", map[string]any{"text": "again"}, 200)
	drain()
	a.mustOK("DELETE", "/api/v1/me/status", nil, 204)
	if fs := drain(); len(fs) != 1 || fs[0].Data["custom_status"] != nil {
		t.Fatalf("clear frame: %v", fs)
	}
	if r := b.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); r.Body["custom_status"] != nil {
		t.Fatalf("cleared status still shown: %s", r.Raw)
	}
}

// Anonymizing a member removes their status with the rest of their personal data.
func TestCustomStatusAnonymized(t *testing.T) {
	admin, a := mkUser(t, "admin"), mkUser(t, "member")
	a.mustOK("PUT", "/api/v1/me/status", map[string]any{"emoji": "🤒", "text": "Out sick"}, 200)
	admin.mustOK("POST", "/api/v1/admin/members/"+a.id+"/anonymize", map[string]any{"confirm": true}, 204)
	if r := admin.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); r.Body["custom_status"] != nil {
		t.Fatalf("status kept after anonymize: %s", r.Raw)
	}
}
