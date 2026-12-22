package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
)

// Privacy boundary.
//
// Admins and owners who are not members must not read anything from a DM,
// a group DM or a private channel. The test walks the real router,
// so every route must be classified below; adding a route without
// classifying it fails TestPrivacyRoutesAreClassified.

// privTarget is one private conversation with content in every place a
// reader could look: a message, a thread reply, a reaction, a pin, a file
// and a topic.
type privTarget struct {
	kind                        string
	conv, msg, reply, file, cmn string
}

type privFixture struct {
	secret         string
	a, b, c        *client
	admin, owner   *client
	targets        []privTarget
	privName       string
	forbiddenIDs   []string // conversation ids that must not show up in member-scoped feeds
	adminCanSeeIDs []string // private channel ids the admin metadata list may show
	pub            string   // a public channel the admin and owner can post in (forward target)
}

func newPrivFixture(t *testing.T) *privFixture {
	t.Helper()
	f := &privFixture{secret: uniq("qx7privsecret")}
	f.a, f.b, f.c = mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	f.admin, f.owner = mkUser(t, "admin"), mkUser(t, "owner")

	f.pub = str(f.admin.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "public_channel", "name": uniq("open"), "user_ids": []string{f.owner.id}}, 201).Body, "conversation", "id")
	priv := f.a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "private_channel", "name": uniq("hush"), "user_ids": []string{f.b.id}}, 201)
	f.privName = str(priv.Body, "conversation", "name")
	dm := f.a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": f.b.id}, 201)
	grp := f.a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "group_dm", "user_ids": []string{f.b.id, f.c.id}}, 201)
	for _, x := range []struct{ kind, id string }{
		{"private_channel", str(priv.Body, "conversation", "id")},
		{"dm", str(dm.Body, "conversation", "id")},
		{"group_dm", str(grp.Body, "conversation", "id")},
	} {
		tg := privTarget{kind: x.kind, conv: x.id}
		if x.kind != "dm" {
			f.a.mustOK("PATCH", "/api/v1/conversations/"+x.id, map[string]any{"topic": f.secret + " topic"}, 200)
		}
		up := upload(t, f.a, f.secret+"-"+x.kind+".txt", "", []byte(f.secret+" file body"))
		if up.Status != 201 {
			t.Fatalf("upload: %d %s", up.Status, up.Raw)
		}
		tg.file = str(up.Body, "id")
		tg.cmn = uniq("cmn")
		m := f.a.mustOK("POST", "/api/v1/conversations/"+x.id+"/messages", map[string]any{"client_msg_no": tg.cmn,
			"body": "the " + f.secret + " in " + x.kind, "file_ids": []string{tg.file}}, 201)
		tg.msg = str(m.Body, "message", "id")
		rep := f.b.mustOK("POST", "/api/v1/threads/"+tg.msg+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": f.secret + " reply"}, 201)
		tg.reply = str(rep.Body, "message", "id")
		f.b.mustOK("PUT", "/api/v1/messages/"+tg.msg+"/reactions/%F0%9F%91%8D", nil, 204)
		f.a.mustOK("PUT", "/api/v1/conversations/"+x.id+"/pins/"+tg.msg, nil, 204)
		// a mention of the admin is not stored: the admin is not a member
		f.a.send(x.id, f.secret+" hey [@admin](mention:user:"+f.admin.id+") [@owner](mention:user:"+f.owner.id+")")
		f.targets = append(f.targets, tg)
		f.forbiddenIDs = append(f.forbiddenIDs, x.id)
		if x.kind == "private_channel" {
			f.adminCanSeeIDs = append(f.adminCanSeeIDs, x.id)
		}
	}
	for testSrv.jobs.RunOne(context.Background()) {
	}
	// sanity: members do see the content, so the "no leak" checks below are meaningful
	for _, tg := range f.targets {
		r := f.b.mustOK("GET", "/api/v1/conversations/"+tg.conv+"/messages", nil, 200)
		if !bytes.Contains(r.Raw, []byte(f.secret)) {
			t.Fatalf("fixture: member cannot see %s content: %s", tg.kind, r.Raw)
		}
	}
	return f
}

// idRoute builds request paths for a route that takes an id of private content.
type idRoute func(tg privTarget, f *privFixture) []string

var (
	exp1  = "?exp=" + "9999999999" + "&disposition=attachment&sig=AAAA"
	after = "?after_version=0"
)

// privateGETs: GET routes that take a conversation, message, thread or file
// id. Non-members (admins and owners included) must get 403 or 404 and no
// content.
var privateGETs = map[string]idRoute{
	"/files/{id}/content": func(tg privTarget, _ *privFixture) []string {
		return []string{"/files/" + tg.file + "/content", "/files/" + tg.file + "/content" + exp1}
	},
	"/files/{id}/thumb": func(tg privTarget, _ *privFixture) []string {
		return []string{"/files/" + tg.file + "/thumb", "/files/" + tg.file + "/thumb" + exp1}
	},
	"/api/v1/conversations/{id}": func(tg privTarget, _ *privFixture) []string { return []string{"/api/v1/conversations/" + tg.conv} },
	"/api/v1/conversations/{id}/members": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/conversations/" + tg.conv + "/members"}
	},
	"/api/v1/conversations/{id}/files": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/conversations/" + tg.conv + "/files"}
	},
	"/api/v1/conversations/{id}/pins": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/conversations/" + tg.conv + "/pins"}
	},
	"/api/v1/conversations/{id}/messages": func(tg privTarget, _ *privFixture) []string {
		p := "/api/v1/conversations/" + tg.conv + "/messages"
		return []string{p, p + "?around_seq=1", p + "?after_seq=0", p + "?before_seq=100"}
	},
	"/api/v1/conversations/{id}/events": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/conversations/" + tg.conv + "/events" + after}
	},
	"/api/v1/messages/{id}": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/messages/" + tg.msg, "/api/v1/messages/" + tg.reply}
	},
	"/api/v1/messages/{id}/reactions": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/messages/" + tg.msg + "/reactions", "/api/v1/messages/" + tg.reply + "/reactions"}
	},
	"/api/v1/threads/{root_message_id}": func(tg privTarget, _ *privFixture) []string { return []string{"/api/v1/threads/" + tg.msg} },
	"/api/v1/threads/{root_message_id}/messages": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/threads/" + tg.msg + "/messages"}
	},
	"/api/v1/threads/{root_message_id}/events": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/threads/" + tg.msg + "/events" + after}
	},
	"/api/v1/files/{id}": func(tg privTarget, _ *privFixture) []string { return []string{"/api/v1/files/" + tg.file} },
	"/api/v1/files/{id}/thumb": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/files/" + tg.file + "/thumb"}
	},
	"/api/v1/files/{id}/inline": func(tg privTarget, _ *privFixture) []string {
		return []string{"/api/v1/files/" + tg.file + "/inline"}
	},
}

// feedGETs: GET routes without a private id in the path. They must return
// no private content; "member feeds" must not even name the conversation.
type feedRoute struct {
	paths      func(f *privFixture) []string
	memberFeed bool // the response must not contain the private conversation ids
	want       int  // expected status (0 = any status below 500)
}

var feedGETs = map[string]feedRoute{
	"/healthz":                 {paths: func(*privFixture) []string { return []string{"/healthz"} }},
	"/readyz":                  {paths: func(*privFixture) []string { return []string{"/readyz"} }},
	"/api/v1/workspace/public": {paths: func(*privFixture) []string { return []string{"/api/v1/workspace/public"} }, want: 200},
	"/api/v1/invites/{token}":  {paths: func(*privFixture) []string { return []string{"/api/v1/invites/nope"} }},
	"/api/v1/auth/sessions":    {paths: func(*privFixture) []string { return []string{"/api/v1/auth/sessions"} }, want: 200},
	"/api/v1/auth/2fa":         {paths: func(*privFixture) []string { return []string{"/api/v1/auth/2fa"} }, want: 200},
	"/api/v1/me":               {paths: func(*privFixture) []string { return []string{"/api/v1/me"} }, want: 200},
	"/api/v1/me/prefs":         {paths: func(*privFixture) []string { return []string{"/api/v1/me/prefs"} }, want: 200},
	"/api/v1/me/threads": {paths: func(*privFixture) []string {
		return []string{"/api/v1/me/threads", "/api/v1/me/threads?unread_only=true"}
	}, memberFeed: true, want: 200},
	"/api/v1/me/mentions": {paths: func(*privFixture) []string { return []string{"/api/v1/me/mentions"} }, memberFeed: true, want: 200},
	"/api/v1/me/saved": {paths: func(*privFixture) []string {
		return []string{"/api/v1/me/saved", "/api/v1/me/saved?state=done"}
	}, memberFeed: true, want: 200},
	"/api/v1/me/saved/ids":        {paths: func(*privFixture) []string { return []string{"/api/v1/me/saved/ids"} }, memberFeed: true, want: 200},
	"/api/v1/me/drafts":           {paths: func(*privFixture) []string { return []string{"/api/v1/me/drafts"} }, memberFeed: true, want: 200},
	"/api/v1/me/sidebar/sections": {paths: func(*privFixture) []string { return []string{"/api/v1/me/sidebar/sections"} }, memberFeed: true, want: 200},
	"/api/v1/users": {paths: func(*privFixture) []string {
		return []string{"/api/v1/users", "/api/v1/users?include_deactivated=true"}
	}, want: 200},
	"/api/v1/users/{id}": {paths: func(f *privFixture) []string { return []string{"/api/v1/users/" + f.a.id} }, want: 200},
	"/api/v1/workspace":  {paths: func(*privFixture) []string { return []string{"/api/v1/workspace"} }, want: 200},
	"/api/v1/presence":   {paths: func(f *privFixture) []string { return []string{"/api/v1/presence?user_ids=" + f.a.id} }},
	"/api/v1/conversations/browse": {paths: func(f *privFixture) []string {
		return []string{"/api/v1/conversations/browse", "/api/v1/conversations/browse?q=" + f.privName}
	}, memberFeed: true, want: 200},
	"/api/v1/sync/conversations": {paths: func(*privFixture) []string { return []string{"/api/v1/sync/conversations?cursor=0&limit=200"} }, memberFeed: true, want: 200},
	"/api/v1/sync/threads":       {paths: func(*privFixture) []string { return []string{"/api/v1/sync/threads?cursor=0&limit=200"} }, memberFeed: true, want: 200},
	"/api/v1/webhooks":           {paths: func(*privFixture) []string { return []string{"/api/v1/webhooks"} }, memberFeed: true, want: 200},
	"/api/v1/admin/dashboard": {paths: func(*privFixture) []string {
		return []string{"/api/v1/admin/dashboard", "/api/v1/admin/dashboard?range=30d"}
	}, want: 200},
	"/api/v1/admin/dashboard/export": {paths: func(*privFixture) []string {
		return []string{"/api/v1/admin/dashboard/export", "/api/v1/admin/dashboard/export?range=30d&tz=UTC"}
	}, want: 200},
	"/api/v1/admin/jobs":             {paths: func(*privFixture) []string { return []string{"/api/v1/admin/jobs", "/api/v1/admin/jobs?state=dead"} }, want: 200},
	"/api/v1/admin/members":          {paths: func(*privFixture) []string { return []string{"/api/v1/admin/members"} }, want: 200},
	"/api/v1/admin/invites":          {paths: func(*privFixture) []string { return []string{"/api/v1/admin/invites"} }, want: 200},
	"/api/v1/admin/settings":         {paths: func(*privFixture) []string { return []string{"/api/v1/admin/settings"} }, want: 200},
	"/api/v1/admin/security":         {paths: func(*privFixture) []string { return []string{"/api/v1/admin/security"} }},
	"/api/v1/admin/services/smtp":    {paths: func(*privFixture) []string { return []string{"/api/v1/admin/services/smtp"} }},
	"/api/v1/admin/storage/backends": {paths: func(*privFixture) []string { return []string{"/api/v1/admin/storage/backends"} }},
	"/api/v1/admin/webhooks": {paths: func(f *privFixture) []string {
		return []string{"/api/v1/admin/webhooks", "/api/v1/admin/webhooks?conversation_id=" + f.targets[0].conv}
	}, want: 200},
	"/api/v1/admin/webhooks/{id}/calls": {paths: func(f *privFixture) []string {
		return []string{"/api/v1/admin/webhooks/" + f.targets[0].conv + "/calls"}
	}},
	"/api/v1/admin/audit": {paths: func(*privFixture) []string { return []string{"/api/v1/admin/audit?limit=100"} }, want: 200},
	"/api/v1/admin/audit/export": {paths: func(*privFixture) []string {
		now := time.Now().UTC()
		return []string{"/api/v1/admin/audit/export?from=" + url.QueryEscape(now.Add(-time.Hour).Format(time.RFC3339)) + "&to=" + url.QueryEscape(now.Add(time.Hour).Format(time.RFC3339))}
	}, want: 200},
	// admins may see a private channel's name, member count and creator (checked in TestAdminCannotReadPrivate), never content
	"/api/v1/admin/conversations": {paths: func(f *privFixture) []string {
		return []string{"/api/v1/admin/conversations", "/api/v1/admin/conversations?type=private_channel&q=" + f.privName}
	}, want: 200},
	"/api/v1/search/messages": {paths: func(f *privFixture) []string {
		s := "/api/v1/search/messages?q=" + f.secret
		var out = []string{s, s + "&has_file=true", "/api/v1/search/messages?q=reply"}
		for _, tg := range f.targets {
			out = append(out, s+"&in="+tg.conv, s+"&from="+f.a.id+"&in="+tg.conv)
		}
		return out
	}, memberFeed: true, want: 200},
	"/api/v1/search/files":        {paths: func(f *privFixture) []string { return []string{"/api/v1/search/files?q=" + f.secret} }, memberFeed: true, want: 200},
	"/api/v1/me/ai-apps":          {paths: func(*privFixture) []string { return []string{"/api/v1/me/ai-apps"} }, memberFeed: true},
	"/api/v1/me/ai-apps/calls":    {paths: func(*privFixture) []string { return []string{"/api/v1/me/ai-apps/calls"} }, memberFeed: true},
	"/api/v1/admin/ai-apps":       {paths: func(*privFixture) []string { return []string{"/api/v1/admin/ai-apps"} }, memberFeed: true},
	"/api/v1/admin/ai-apps/calls": {paths: func(*privFixture) []string { return []string{"/api/v1/admin/ai-apps/calls"} }, memberFeed: true},
	"/api/v1/search/quick": {paths: func(f *privFixture) []string {
		return []string{"/api/v1/search/quick?q=" + f.privName, "/api/v1/search/quick?q=" + f.secret}
	}, memberFeed: true, want: 200},
}

// otherGETs are checked by dedicated tests.
var otherGETs = map[string]string{
	"/ws": "WebSocket: TestPrivacyWebSocket",
	// MCP service: every tool is run by non-members in TestMCPPrivacyBoundary
	"/mcp":             "MCP endpoint: TestMCPPrivacyBoundary",
	"/oauth/authorize": "redirects only; TestOAuthFlow",
	"/.well-known/oauth-authorization-server":   "public metadata; TestOAuthFlow",
	"/.well-known/oauth-protected-resource":     "public metadata; TestOAuthFlow",
	"/.well-known/oauth-protected-resource/mcp": "public metadata; TestOAuthFlow",
	"/api/v1/oauth/requests/{id}":               "an authorization request, not content; TestOAuthFlow",
}

// privateMutations: non-GET routes that act on private content. Non-members
// (admins and owners included) must get 403 or 404 and no content.
type mutRoute struct {
	method string
	path   func(tg privTarget, f *privFixture) string
	body   func(tg privTarget, f *privFixture) any
}

func cpath(suffix string) func(privTarget, *privFixture) string {
	return func(tg privTarget, _ *privFixture) string { return "/api/v1/conversations/" + tg.conv + suffix }
}
func mpath(suffix string) func(privTarget, *privFixture) string {
	return func(tg privTarget, _ *privFixture) string { return "/api/v1/messages/" + tg.msg + suffix }
}
func tpath(suffix string) func(privTarget, *privFixture) string {
	return func(tg privTarget, _ *privFixture) string { return "/api/v1/threads/" + tg.msg + suffix }
}
func fixed(v any) func(privTarget, *privFixture) any {
	return func(privTarget, *privFixture) any { return v }
}

var privateMutations = map[string]mutRoute{
	"PATCH /api/v1/conversations/{id}":      {method: "PATCH", path: cpath(""), body: fixed(map[string]any{"topic": "x"})},
	"POST /api/v1/conversations/{id}/join":  {method: "POST", path: cpath("/join")},
	"POST /api/v1/conversations/{id}/leave": {method: "POST", path: cpath("/leave")},
	"POST /api/v1/conversations/{id}/members": {method: "POST", path: cpath("/members"), body: func(_ privTarget, f *privFixture) any {
		return map[string]any{"user_ids": []string{f.admin.id, f.owner.id}}
	}},
	"DELETE /api/v1/conversations/{id}/members/{user_id}": {method: "DELETE", path: func(tg privTarget, f *privFixture) string {
		return "/api/v1/conversations/" + tg.conv + "/members/" + f.b.id
	}},
	"PATCH /api/v1/conversations/{id}/members/{user_id}": {method: "PATCH", path: func(tg privTarget, f *privFixture) string {
		return "/api/v1/conversations/" + tg.conv + "/members/" + f.b.id
	}, body: fixed(map[string]any{"role": "manager"})},
	"POST /api/v1/conversations/{id}/archive":     {method: "POST", path: cpath("/archive")},
	"POST /api/v1/conversations/{id}/unarchive":   {method: "POST", path: cpath("/unarchive")},
	"POST /api/v1/conversations/{id}/convert":     {method: "POST", path: cpath("/convert"), body: fixed(map[string]any{"name": "leaked"})},
	"PATCH /api/v1/conversations/{id}/membership": {method: "PATCH", path: cpath("/membership"), body: fixed(map[string]any{"muted": true})},
	"POST /api/v1/conversations/{id}/read":        {method: "POST", path: cpath("/read"), body: fixed(map[string]any{"last_read_seq": 1})},
	"POST /api/v1/conversations/{id}/unread":      {method: "POST", path: cpath("/unread"), body: fixed(map[string]any{"from_seq": 1})},
	"PUT /api/v1/conversations/{id}/pins/{message_id}": {method: "PUT", path: func(tg privTarget, _ *privFixture) string {
		return "/api/v1/conversations/" + tg.conv + "/pins/" + tg.msg
	}},
	"DELETE /api/v1/conversations/{id}/pins/{message_id}": {method: "DELETE", path: func(tg privTarget, _ *privFixture) string {
		return "/api/v1/conversations/" + tg.conv + "/pins/" + tg.msg
	}},
	"POST /api/v1/conversations/{id}/messages": {method: "POST", path: cpath("/messages"), body: func(tg privTarget, _ *privFixture) any { return map[string]any{"client_msg_no": tg.cmn, "body": "x"} }},
	"PATCH /api/v1/messages/{id}":              {method: "PATCH", path: mpath(""), body: fixed(map[string]any{"body": "x"})},
	"DELETE /api/v1/messages/{id}":             {method: "DELETE", path: mpath("")},
	"POST /api/v1/messages/{id}/forward": {method: "POST", path: mpath("/forward"), body: func(_ privTarget, f *privFixture) any {
		return map[string]any{"conversation_id": f.pub, "client_msg_no": uniq("fw"), "confirm_private": true}
	}},
	"PUT /api/v1/messages/{id}/reactions/{emoji}":     {method: "PUT", path: mpath("/reactions/%F0%9F%91%8D")},
	"DELETE /api/v1/messages/{id}/reactions/{emoji}":  {method: "DELETE", path: mpath("/reactions/%F0%9F%91%8D")},
	"POST /api/v1/threads/{root_message_id}/messages": {method: "POST", path: tpath("/messages"), body: fixed(map[string]any{"client_msg_no": "t-x", "body": "x"})},
	"PUT /api/v1/me/saved/{message_id}":               {method: "PUT", path: func(tg privTarget, _ *privFixture) string { return "/api/v1/me/saved/" + tg.msg }},
	"PATCH /api/v1/me/saved/{message_id}": {method: "PATCH", path: func(tg privTarget, _ *privFixture) string { return "/api/v1/me/saved/" + tg.msg },
		body: fixed(map[string]any{"done": true})},
	"DELETE /api/v1/me/saved/{message_id}": {method: "DELETE", path: func(tg privTarget, _ *privFixture) string { return "/api/v1/me/saved/" + tg.msg }},
	"PUT /api/v1/me/drafts/{stream_id}": {method: "PUT", path: func(tg privTarget, _ *privFixture) string { return "/api/v1/me/drafts/" + tg.conv },
		body: fixed(map[string]any{"body": "x"})},
	"PUT /api/v1/threads/{root_message_id}/follow": {method: "PUT", path: tpath("/follow"), body: fixed(map[string]any{"following": true})},
	"POST /api/v1/threads/{root_message_id}/read":  {method: "POST", path: tpath("/read"), body: fixed(map[string]any{"last_read_seq": 1})},
	"POST /api/v1/webhooks": {method: "POST", path: func(privTarget, *privFixture) string { return "/api/v1/webhooks" }, body: func(tg privTarget, _ *privFixture) any {
		return map[string]any{"conversation_id": tg.conv, "name": "spy"}
	}},
	"POST /api/v1/admin/conversations/{id}/archive": {method: "POST", path: func(tg privTarget, _ *privFixture) string {
		return "/api/v1/admin/conversations/" + tg.conv + "/archive"
	}, body: nil},
	"POST /api/v1/admin/conversations/{id}/unarchive": {method: "POST", path: func(tg privTarget, _ *privFixture) string {
		return "/api/v1/admin/conversations/" + tg.conv + "/unarchive"
	}},
	"POST /api/v1/admin/conversations/{id}/make-private": {method: "POST", path: func(tg privTarget, _ *privFixture) string {
		return "/api/v1/admin/conversations/" + tg.conv + "/make-private"
	}},
	"PATCH /api/v1/admin/conversations/{id}": {method: "PATCH", path: func(tg privTarget, _ *privFixture) string { return "/api/v1/admin/conversations/" + tg.conv }, body: fixed(map[string]any{"is_default": true})},
}

// adminChannelOps may succeed on a private channel (metadata only)
// but never on a DM or group DM, and never return content.
var adminChannelOps = map[string]bool{
	"POST /api/v1/admin/conversations/{id}/archive":      true,
	"POST /api/v1/admin/conversations/{id}/unarchive":    true,
	"POST /api/v1/admin/conversations/{id}/make-private": true,
	"PATCH /api/v1/admin/conversations/{id}":             true,
}

// otherMutations do not take an id of private content; the reason says why.
var otherMutations = map[string]string{
	"POST /mcp":                                           "bearer token of an AI app; every tool is covered by TestMCPPrivacyBoundary",
	"POST /oauth/token":                                   "OAuth; TestOAuthFlow",
	"POST /oauth/revoke":                                  "OAuth; TestOAuthFlow",
	"POST /oauth/register":                                "OAuth; TestOAuthFlow",
	"POST /api/v1/oauth/requests/{id}/approve":            "an authorization request, not content; TestOAuthFlow",
	"POST /api/v1/oauth/requests/{id}/deny":               "an authorization request, not content; TestOAuthFlow",
	"DELETE /api/v1/me/ai-apps/{id}":                      "own grant only; TestOAuthFlow",
	"POST /api/v1/me/personal-tokens":                     "no private id; TestPersonalTokens",
	"DELETE /api/v1/me/personal-tokens/{id}":              "own token only; TestPersonalTokens",
	"POST /api/v1/admin/ai-apps":                          "owner adds a client; TestMCPClientsAdmin",
	"PATCH /api/v1/admin/ai-apps/{id}":                    "a client, not content; TestMCPClientsAdmin",
	"DELETE /api/v1/admin/ai-apps/{id}":                   "a client, not content; TestMCPClientsAdmin",
	"POST /hooks/{token}":                                 "webhook token, not a user session; covered by TestWebhookIdempotencyAndPosting",
	"POST /api/v1/auth/login":                             "no private id",
	"POST /api/v1/auth/login/totp":                        "no private id",
	"POST /api/v1/auth/password/forgot":                   "no private id",
	"POST /api/v1/auth/password/reset":                    "no private id",
	"POST /api/v1/auth/join-request":                      "no private id",
	"POST /api/v1/invites/{token}/accept":                 "no private id",
	"POST /api/v1/auth/logout":                            "no private id",
	"DELETE /api/v1/auth/sessions/{id}":                   "own sessions only: TestCrossUserOwnership",
	"POST /api/v1/auth/sessions/revoke-others":            "no private id",
	"POST /api/v1/auth/password/change":                   "no private id",
	"POST /api/v1/auth/2fa/setup":                         "no private id",
	"POST /api/v1/auth/2fa/enable":                        "no private id",
	"POST /api/v1/auth/2fa/disable":                       "no private id",
	"POST /api/v1/auth/2fa/recovery-codes":                "no private id",
	"PATCH /api/v1/me":                                    "caller only; avatar ownership: TestCrossUserOwnership",
	"PATCH /api/v1/me/prefs":                              "caller only",
	"PUT /api/v1/me/dnd":                                  "caller only",
	"DELETE /api/v1/me/dnd":                               "caller only",
	"PUT /api/v1/me/presence":                             "caller only",
	"PUT /api/v1/me/status":                               "caller only",
	"DELETE /api/v1/me/status":                            "caller only",
	"DELETE /api/v1/me/drafts/{stream_id}":                "caller's own rows only, 204 either way, returns nothing: TestDrafts",
	"POST /api/v1/me/sidebar/sections":                    "caller's own sections only: TestSidebarSections",
	"PUT /api/v1/me/sidebar/sections/order":               "caller's own sections only: TestSidebarSections",
	"PATCH /api/v1/me/sidebar/sections/{id}":              "caller's own sections only (others' are 404): TestSidebarSections",
	"DELETE /api/v1/me/sidebar/sections/{id}":             "caller's own sections only (others' are 404): TestSidebarSections",
	"POST /api/v1/conversations":                          "creates a new conversation; group members fixed: TestDMsGroupsAndMembership",
	"POST /api/v1/files":                                  "upload; attach ownership: TestCrossUserOwnership",
	"PATCH /api/v1/webhooks/{id}":                         "webhook metadata; ownership: TestCrossUserOwnership",
	"POST /api/v1/webhooks/{id}/rotate":                   "webhook token; ownership: TestCrossUserOwnership",
	"POST /api/v1/webhooks/{id}/revoke":                   "webhook; ownership: TestCrossUserOwnership",
	"POST /api/v1/admin/jobs/{id}/retry":                  "job id, no content",
	"POST /api/v1/admin/jobs/retry-all":                   "no input, returns a count",
	"POST /api/v1/admin/members/invite":                   "member admin",
	"POST /api/v1/admin/invites":                          "member admin",
	"DELETE /api/v1/admin/invites/{id}":                   "member admin",
	"PATCH /api/v1/admin/members/{id}":                    "member admin",
	"POST /api/v1/admin/members/{id}/deactivate":          "member admin",
	"POST /api/v1/admin/members/{id}/reactivate":          "member admin",
	"POST /api/v1/admin/members/{id}/2fa/reset":           "member admin",
	"POST /api/v1/admin/members/{id}/sessions/revoke":     "member admin",
	"POST /api/v1/admin/members/{id}/password/reset":      "member admin",
	"POST /api/v1/admin/members/{id}/password/reset-link": "member admin; the admin never learns the new password",
	"POST /api/v1/admin/members/{id}/anonymize":           "member admin",
	"PATCH /api/v1/admin/settings":                        "workspace settings",
	"PATCH /api/v1/admin/security":                        "workspace settings",
	"POST /api/v1/admin/webhooks/{id}/revoke":             "revoke only, no content",
	"PUT /api/v1/admin/services/smtp":                     "third-party service settings (owner only), no content",
	"DELETE /api/v1/admin/services/smtp":                  "third-party service settings (owner only), no content",
	"POST /api/v1/admin/services/smtp/test":               "third-party service settings (owner only), no content",
	"POST /api/v1/admin/storage/backends":                 "third-party service settings (owner only), no content",
	"POST /api/v1/admin/storage/backends/test":            "third-party service settings (owner only), no content",
	"PATCH /api/v1/admin/storage/backends/{id}":           "third-party service settings (owner only), no content",
	"POST /api/v1/admin/storage/backends/{id}/activate":   "third-party service settings (owner only), no content",
	"DELETE /api/v1/admin/storage/backends/{id}":          "third-party service settings (owner only), no content",
}

func walkRoutes(t *testing.T) map[string]bool {
	t.Helper()
	routes := map[string]bool{}
	err := chi.Walk(testSrv.Handler().(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.ReplaceAll(route, "/*/", "/")
		routes[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

// Every route must be classified, so a new route cannot skip the privacy test.
func TestPrivacyRoutesAreClassified(t *testing.T) {
	needDB(t)
	routes := walkRoutes(t)
	var missing []string
	for r := range routes {
		method, path, _ := strings.Cut(r, " ")
		if method == "HEAD" || method == "OPTIONS" {
			continue
		}
		var ok bool
		if method == "GET" {
			_, a := privateGETs[path]
			_, b := feedGETs[path]
			_, c := otherGETs[path]
			ok = a || b || c
		} else {
			_, a := privateMutations[r]
			_, b := otherMutations[r]
			ok = a || b
		}
		if !ok {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("route %q is not classified in privacy_test.go: add it to privateGETs/feedGETs (GET) or privateMutations/otherMutations", m)
	}
	// stale entries would silently stop protecting anything
	for p := range privateGETs {
		if !routes["GET "+p] {
			t.Errorf("privateGETs lists unknown route %q", p)
		}
	}
	for p := range feedGETs {
		if !routes["GET "+p] {
			t.Errorf("feedGETs lists unknown route %q", p)
		}
	}
	for r := range privateMutations {
		if !routes[r] {
			t.Errorf("privateMutations lists unknown route %q", r)
		}
	}
	for r := range otherMutations {
		if !routes[r] {
			t.Errorf("otherMutations lists unknown route %q", r)
		}
	}
}

func (f *privFixture) assertNoLeak(t *testing.T, who *client, label string, r resp, memberFeed bool) {
	t.Helper()
	if bytes.Contains(r.Raw, []byte(f.secret)) {
		t.Errorf("%s %s leaks private content: %.400s", who.role, label, r.Raw)
	}
	for _, tg := range f.targets {
		for _, id := range []string{tg.msg, tg.reply, tg.file} {
			if bytes.Contains(r.Raw, []byte(id)) {
				t.Errorf("%s %s leaks a private message or file id: %.400s", who.role, label, r.Raw)
			}
		}
	}
	if memberFeed {
		for _, id := range f.forbiddenIDs {
			if bytes.Contains(r.Raw, []byte(id)) {
				t.Errorf("%s %s names a private conversation: %.400s", who.role, label, r.Raw)
			}
		}
	}
}

func denied(status int) bool { return status == 403 || status == 404 }

func TestPrivacyBoundaryAllRoutes(t *testing.T) {
	needDB(t)
	f := newPrivFixture(t)
	outsider := mkUser(t, "member")
	for _, who := range []*client{f.admin, f.owner, outsider, f.admin.bearer(), f.owner.bearer()} {
		// GET routes on private ids
		for pattern, build := range privateGETs {
			for _, tg := range f.targets {
				for _, p := range build(tg, f) {
					r := who.do("GET", p, nil)
					if !denied(r.Status) {
						t.Errorf("%s GET %s (%s, %s): status %d, want 403/404: %.300s", who.role, p, pattern, tg.kind, r.Status, r.Raw)
					}
					f.assertNoLeak(t, who, "GET "+p, r, false)
				}
			}
		}
		// feeds, search, sync, admin listings
		for pattern, fr := range feedGETs {
			for _, p := range fr.paths(f) {
				r := who.do("GET", p, nil)
				expect := fr.want
				if who.role == "member" && strings.HasPrefix(pattern, "/api/v1/admin/") {
					expect = 403
				}
				if r.Status >= 500 || (expect != 0 && r.Status != expect) {
					t.Errorf("%s GET %s: status %d want %d: %.300s", who.role, p, r.Status, expect, r.Raw)
				}
				f.assertNoLeak(t, who, "GET "+p, r, fr.memberFeed)
			}
		}
	}
	// mutations: run after the reads, as admin and owner
	for _, who := range []*client{f.admin, f.owner, outsider} {
		for name, m := range privateMutations {
			for _, tg := range f.targets {
				var body any
				if m.body != nil {
					body = m.body(tg, f)
				}
				p := m.path(tg, f)
				r := who.do(m.method, p, body)
				switch {
				case adminChannelOps[name] && who.role != "member" && tg.kind == "private_channel":
					if r.Status >= 500 {
						t.Errorf("%s %s: %d", who.role, name, r.Status)
					}
				case adminChannelOps[name] && who.role == "member":
					if r.Status != 403 {
						t.Errorf("member %s: %d", name, r.Status)
					}
				default:
					if !denied(r.Status) {
						t.Errorf("%s %s %s (%s): status %d, want 403/404: %.300s", who.role, m.method, p, tg.kind, r.Status, r.Raw)
					}
				}
				f.assertNoLeak(t, who, name, r, false)
			}
		}
	}
	// the attempts above did not change membership or content
	for _, tg := range f.targets {
		mem := f.a.mustOK("GET", "/api/v1/conversations/"+tg.conv+"/members", nil, 200)
		for _, it := range list(mem.Body, "items") {
			if id := str(it, "user", "id") + str(it, "user_id"); strings.Contains(id, f.admin.id) || strings.Contains(id, f.owner.id) || strings.Contains(id, outsider.id) {
				t.Errorf("%s gained a non-member: %s", tg.kind, mem.Raw)
			}
		}
		g := f.a.mustOK("GET", "/api/v1/messages/"+tg.msg, nil, 200)
		if !strings.Contains(str(g.Body, "message", "body"), f.secret) {
			t.Errorf("%s message was changed by a non-member: %s", tg.kind, g.Raw)
		}
		c := f.a.mustOK("GET", "/api/v1/conversations/"+tg.conv, nil, 200)
		if str(c.Body, "conversation", "type") != tg.kind {
			t.Errorf("%s type changed: %s", tg.kind, c.Raw)
		}
	}
}

// Private content must not reach non-members over the WebSocket, even if
// they ask for it by id.
func TestPrivacyWebSocket(t *testing.T) {
	needDB(t)
	f := newPrivFixture(t)
	for _, who := range []*client{f.admin.bearer(), f.owner.bearer()} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn := dialWS(t, ctx, who.token)
		readFrame(t, ctx, conn) // hello
		var convIDs, threadIDs []string
		for _, tg := range f.targets {
			convIDs = append(convIDs, tg.conv)
			threadIDs = append(threadIDs, tg.msg)
		}
		sub, _ := json.Marshal(map[string]any{"type": "subscribe", "id": "s1", "data": map[string]any{"conversation_ids": convIDs, "thread_ids": threadIDs}})
		_ = conn.Write(ctx, websocket.MessageText, sub)
		var ack map[string]any
		for ack == nil {
			if fr := readFrame(t, ctx, conn); fr["type"] == "ack" {
				ack = fr
			}
		}
		d, _ := ack["data"].(map[string]any)
		if n := len(list(d["subscribed"], "conversation_ids")) + len(list(d["subscribed"], "thread_ids")); n != 0 {
			t.Errorf("%s subscribed to private streams: %v", who.role, ack)
		}
		if n := len(list(d, "rejected")); n != len(convIDs)+len(threadIDs) {
			t.Errorf("%s: rejected %d of %d: %v", who.role, n, len(convIDs)+len(threadIDs), ack)
		}
		// typing into a private conversation is dropped as well
		for _, tg := range f.targets {
			tf, _ := json.Marshal(map[string]any{"type": "typing", "data": map[string]any{"conversation_id": tg.conv}})
			_ = conn.Write(ctx, websocket.MessageText, tf)
		}
		// members keep talking; nothing may arrive on the admin's socket
		for _, tg := range f.targets {
			f.a.send(tg.conv, f.secret+" live")
			f.b.mustOK("POST", "/api/v1/threads/"+tg.msg+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": f.secret + " live reply"}, 201)
			f.a.mustOK("PATCH", "/api/v1/messages/"+tg.msg, map[string]any{"body": f.secret + " edited"}, 200)
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"end","data":{}}`))
		for {
			fr := readFrame(t, ctx, conn)
			raw, _ := json.Marshal(fr)
			if bytes.Contains(raw, []byte(f.secret)) {
				t.Errorf("%s received private content over WebSocket: %s", who.role, raw)
			}
			for _, id := range f.forbiddenIDs {
				if bytes.Contains(raw, []byte(id)) {
					t.Errorf("%s received an event about a private conversation: %s", who.role, raw)
				}
			}
			if fr["type"] == "pong" && fr["id"] == "end" {
				break
			}
		}
		_ = conn.CloseNow()
		cancel()
	}
}

func dialWS(t *testing.T, ctx context.Context, token string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(testHTTP.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func readFrame(t *testing.T, ctx context.Context, conn *websocket.Conn) map[string]any {
	t.Helper()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var fr map[string]any
	_ = json.Unmarshal(data, &fr)
	return fr
}
