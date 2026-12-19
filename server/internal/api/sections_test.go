package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func sectionNames(c *client) []string {
	c.t.Helper()
	var out []string
	for _, it := range list(c.mustOK("GET", "/api/v1/me/sidebar/sections", nil, 200).Body, "items") {
		out = append(out, it.(map[string]any)["name"].(string))
	}
	return out
}

// syncedSection returns the section_id the conversation sync reports for conv.
func syncedSection(c *client, conv string) any {
	c.t.Helper()
	for _, it := range list(c.mustOK("GET", "/api/v1/sync/conversations?cursor=0&limit=200", nil, 200).Body, "items") {
		m := it.(map[string]any)
		if str(m, "conversation", "id") == conv {
			return m["membership"].(map[string]any)["section_id"]
		}
	}
	c.t.Fatalf("conversation %s not in sync", conv)
	return nil
}

// TestSidebarSections: create, rename, reorder, put conversations in, delete.
func TestSidebarSections(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	dm := mkDM(t, a, b)

	if got := sectionNames(a); len(got) != 0 {
		t.Fatalf("no sections yet: %v", got)
	}
	s1 := str(a.mustOK("POST", "/api/v1/me/sidebar/sections", map[string]any{"name": "  Projects  "}, 201).Body, "section", "id")
	s2 := str(a.mustOK("POST", "/api/v1/me/sidebar/sections", map[string]any{"name": "客户"}, 201).Body, "section", "id")
	s3 := str(a.mustOK("POST", "/api/v1/me/sidebar/sections", map[string]any{"name": "Later"}, 201).Body, "section", "id")
	if got := strings.Join(sectionNames(a), ","); got != "Projects,客户,Later" {
		t.Fatalf("order of creation: %s", got)
	}
	a.mustOK("PATCH", "/api/v1/me/sidebar/sections/"+s3, map[string]any{"name": "Someday"}, 200)
	r := a.mustOK("PUT", "/api/v1/me/sidebar/sections/order", map[string]any{"ids": []string{s3, s1, s2}}, 200)
	if got := strings.Join(sectionNames(a), ","); got != "Someday,Projects,客户" || len(list(r.Body, "items")) != 3 {
		t.Fatalf("after rename and order: %s", got)
	}
	// sections are personal
	if got := sectionNames(b); len(got) != 0 {
		t.Fatalf("b sees a's sections: %v", got)
	}

	// validation
	for name, req := range map[string]struct {
		method, path string
		body         any
		want         int
	}{
		"empty name":          {"POST", "/api/v1/me/sidebar/sections", map[string]any{"name": " "}, 400},
		"long name":           {"POST", "/api/v1/me/sidebar/sections", map[string]any{"name": strings.Repeat("x", 41)}, 400},
		"order missing one":   {"PUT", "/api/v1/me/sidebar/sections/order", map[string]any{"ids": []string{s1, s2}}, 400},
		"order with repeat":   {"PUT", "/api/v1/me/sidebar/sections/order", map[string]any{"ids": []string{s1, s2, s2}}, 400},
		"someone else's":      {"PATCH", "/api/v1/me/sidebar/sections/" + s1, map[string]any{"name": "mine now"}, 404},
		"delete someone's":    {"DELETE", "/api/v1/me/sidebar/sections/" + s1, nil, 404},
		"move into someone's": {"PATCH", "/api/v1/conversations/" + ch + "/membership", map[string]any{"section_id": s1}, 404},
		"not a uuid":          {"PATCH", "/api/v1/conversations/" + ch + "/membership", map[string]any{"section_id": "x"}, 400},
	} {
		who := a
		if strings.Contains(name, "someone") {
			who = b
		}
		if r := who.do(req.method, req.path, req.body); r.Status != req.want {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}

	// put conversations in sections; sync carries it
	m := a.mustOK("PATCH", "/api/v1/conversations/"+ch+"/membership", map[string]any{"section_id": s1}, 200)
	if str(m.Body, "membership", "section_id") != s1 {
		t.Fatalf("membership: %s", m.Raw)
	}
	a.mustOK("PATCH", "/api/v1/conversations/"+dm+"/membership", map[string]any{"section_id": s1, "starred": true}, 200)
	if syncedSection(a, ch) != s1 || syncedSection(a, dm) != s1 {
		t.Fatal("sync does not carry section_id")
	}
	// other fields leave it alone; null takes it out
	a.mustOK("PATCH", "/api/v1/conversations/"+ch+"/membership", map[string]any{"muted": true}, 200)
	if syncedSection(a, ch) != s1 {
		t.Fatal("muting moved the conversation out of its section")
	}
	a.mustOK("PATCH", "/api/v1/conversations/"+ch+"/membership", map[string]any{"section_id": nil}, 200)
	if syncedSection(a, ch) != nil {
		t.Fatal("null did not take it out")
	}

	// deleting a section moves its conversations back, and the sync sees that as a change
	a.mustOK("PATCH", "/api/v1/conversations/"+ch+"/membership", map[string]any{"section_id": s1}, 200)
	before := num(a.mustOK("GET", "/api/v1/sync/conversations?cursor=0&limit=200", nil, 200).Body, "next_cursor")
	a.mustOK("DELETE", "/api/v1/me/sidebar/sections/"+s1, nil, 204)
	after := a.mustOK("GET", "/api/v1/sync/conversations?cursor="+itoa(int(before))+"&limit=200", nil, 200)
	if n := len(list(after.Body, "items")); n != 2 {
		t.Fatalf("delete should resync both conversations, got %d: %s", n, after.Raw)
	}
	if syncedSection(a, ch) != nil || syncedSection(a, dm) != nil {
		t.Fatal("conversations still in a deleted section")
	}
	if got := strings.Join(sectionNames(a), ","); got != "Someday,客户" {
		t.Fatalf("after delete: %s", got)
	}

	// at most 50
	for i := len(sectionNames(a)); i < maxSections; i++ {
		a.mustOK("POST", "/api/v1/me/sidebar/sections", map[string]any{"name": uniq("s")}, 201)
	}
	if r := a.do("POST", "/api/v1/me/sidebar/sections", map[string]any{"name": "one too many"}); r.Status != 409 || errCode(r) != "TOO_MANY_SECTIONS" {
		t.Fatalf("51st section: %d %s", r.Status, r.Raw)
	}

	// anonymizing removes the sections (their names are the member's own words)
	a.mustOK("PATCH", "/api/v1/conversations/"+ch+"/membership", map[string]any{"section_id": a.mustOK("GET", "/api/v1/me/sidebar/sections", nil, 200).Body["items"].([]any)[0].(map[string]any)["id"]}, 200)
	mkUser(t, "admin").mustOK("POST", "/api/v1/admin/members/"+a.id+"/anonymize", map[string]any{"confirm": true}, 204)
	var n int
	if err := testPool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM sidebar_sections WHERE user_id=$1) + (SELECT count(*) FROM conversation_members WHERE user_id=$1 AND section_id IS NOT NULL)`, a.id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sections kept after anonymize: %d %v", n, err)
	}
}

// TestSidebarSectionEvents: my devices get sidebar.updated and membership.changed; others get nothing.
func TestSidebarSectionEvents(t *testing.T) {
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

	s1 := str(a.mustOK("POST", "/api/v1/me/sidebar/sections", map[string]any{"name": "Focus"}, 201).Body, "section", "id")
	a.mustOK("PATCH", "/api/v1/conversations/"+ch+"/membership", map[string]any{"section_id": s1}, 200)
	a.mustOK("DELETE", "/api/v1/me/sidebar/sections/"+s1, nil, 204)

	var got []string
	for _, fr := range framesUntilPong(t, ctx, other) {
		raw, _ := json.Marshal(fr)
		inst, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
		if err := sch.Validate(inst); err != nil {
			t.Fatalf("frame does not match the schema: %v\n%s", err, raw)
		}
		d, _ := fr["data"].(map[string]any)
		switch fr["type"] {
		case "sidebar.updated":
			got = append(got, "sections:"+itoa(len(list(d, "sections"))))
		case "membership.changed":
			got = append(got, "membership:"+boolStr(d["membership"].(map[string]any)["section_id"] != nil))
		}
	}
	if strings.Join(got, " ") != "sections:1 membership:true membership:false sections:0" {
		t.Fatalf("events: %v", got)
	}
	for _, fr := range framesUntilPong(t, ctx, spy) {
		if fr["type"] == "sidebar.updated" {
			t.Fatalf("another user got a sidebar event: %v", fr)
		}
	}
}
