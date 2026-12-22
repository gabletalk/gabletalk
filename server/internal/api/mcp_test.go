package api

// MCP service: the OAuth authorization server, the tools, and the privacy
// boundary. AI apps act as the employee, so everything the REST privacy tests forbid must
// stay forbidden through /mcp.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"server/internal/auth"
)

const mcpRedirect = "http://127.0.0.1:47123/callback"

// enableMCP sets the MCP settings for one test and turns the service off again afterwards.
func enableMCP(t *testing.T, owner *client, set map[string]any) {
	t.Helper()
	owner.mustOK("PATCH", "/api/v1/admin/settings", set, 200)
	t.Cleanup(func() {
		owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_access": "off", "mcp_conversation_scope": "all",
			"mcp_client_registration": "open", "mcp_personal_tokens": false})
	})
}

// registerApp adds an AI app by hand (owner) and returns its client_id.
func registerApp(t *testing.T, owner *client, name string) (clientID, id string) {
	t.Helper()
	r := owner.mustOK("POST", "/api/v1/admin/ai-apps", map[string]any{"name": name, "redirect_uris": []string{mcpRedirect}}, 201)
	return str(r.Body, "client", "client_id"), str(r.Body, "client", "id")
}

func pkce() (verifier, challenge string) {
	verifier = auth.NewToken() + auth.NewToken()
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorize starts the flow in the employee's browser and returns where it was sent.
func authorize(t *testing.T, c *client, clientID, scope, challenge string, extra url.Values) *url.URL {
	t.Helper()
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {mcpRedirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {scope}, "state": {"st-1"},
		"resource": {"http://localhost:5173/mcp"}}
	for k, v := range extra {
		q[k] = v
	}
	r := c.do("GET", "/oauth/authorize?"+q.Encode(), nil)
	if r.Status != http.StatusFound {
		t.Fatalf("authorize: status %d: %s", r.Status, r.Raw)
	}
	u, err := url.Parse(r.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// approve consents to a pending request and returns the code.
func approve(t *testing.T, c *client, loc *url.URL) string {
	t.Helper()
	if loc.Path != "/connect/authorize" || loc.Query().Get("request") == "" {
		t.Fatalf("authorize went to %s", loc)
	}
	r := c.mustOK("POST", "/api/v1/oauth/requests/"+loc.Query().Get("request")+"/approve", nil, 200)
	back, _ := url.Parse(str(r.Body, "redirect_to"))
	q := back.Query()
	if !strings.HasPrefix(back.String(), mcpRedirect) || q.Get("state") != "st-1" || q.Get("iss") != "http://localhost:5173" || q.Get("code") == "" {
		t.Fatalf("approve redirect: %s", back)
	}
	return q.Get("code")
}

func tokenReq(t *testing.T, form url.Values) resp {
	t.Helper()
	return newClient(t).doReader("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil)
}

func exchange(t *testing.T, clientID, code, verifier string) resp {
	t.Helper()
	return tokenReq(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {mcpRedirect},
		"code_verifier": {verifier}, "client_id": {clientID}, "resource": {"http://localhost:5173/mcp"}})
}

// connectApp runs the whole flow for c and returns the access and refresh tokens.
func connectApp(t *testing.T, c *client, clientID, scope string) (access, refresh string) {
	t.Helper()
	v, ch := pkce()
	code := approve(t, c, authorize(t, c, clientID, scope, ch, nil))
	r := exchange(t, clientID, code, v)
	if r.Status != 200 {
		t.Fatalf("token: %d %s", r.Status, r.Raw)
	}
	return str(r.Body, "access_token"), str(r.Body, "refresh_token")
}

type bearerRT struct{ token string }

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// mcpSession connects the SDK's own client to /mcp.
func mcpSession(t *testing.T, token string) (*mcp.ClientSession, error) {
	t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "test-app", Version: "1"}, nil)
	sess, err := cl.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: testHTTP.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerRT{token}}, MaxRetries: -1}, nil)
	if err == nil {
		t.Cleanup(func() { _ = sess.Close() })
	}
	return sess, err
}

func mustSession(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	sess, err := mcpSession(t, token)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return sess
}

func toolNames(t *testing.T, sess *mcp.ClientSession) []string {
	t.Helper()
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, tl := range res.Tools {
		out = append(out, tl.Name)
	}
	slices.Sort(out)
	return out
}

// callTool returns the decoded result, or the error text when the tool failed.
func callTool(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, "protocol: " + err.Error()
	}
	text := ""
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			text = tc.Text
		}
	}
	if res.IsError {
		return nil, text
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("%s: result is not JSON: %s", name, text)
	}
	return m, ""
}

func mustTool(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	m, e := callTool(t, sess, name, args)
	if e != "" {
		t.Fatalf("%s: %s", name, e)
	}
	return m
}

// rawMCP posts one JSON-RPC request without the SDK, to look at the HTTP layer.
func rawMCP(t *testing.T, token string, hdr map[string]string, body string) resp {
	t.Helper()
	h := map[string]string{"Accept": "application/json, text/event-stream", "Mcp-Protocol-Version": "2025-11-25"}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	for k, v := range hdr {
		h[k] = v
	}
	return newClient(t).doReader("POST", "/mcp", strings.NewReader(body), "application/json", h)
}

const listToolsBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

func TestMCPOffByDefault(t *testing.T) {
	m := mkUser(t, "member")
	if r := m.mustOK("GET", "/api/v1/workspace", nil, 200); str(r.Body, "mcp", "access") != "off" {
		t.Fatalf("workspace.mcp: %s", r.Raw)
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server"} {
		if r := m.do("GET", p, nil); r.Status != 404 {
			t.Errorf("%s: %d while off", p, r.Status)
		}
	}
	if r := rawMCP(t, "", nil, listToolsBody); r.Status != 404 {
		t.Fatalf("/mcp while off: %d", r.Status)
	}
	if r := m.do("GET", "/api/v1/me/ai-apps", nil); r.Status != 404 {
		t.Fatalf("me/ai-apps while off: %d", r.Status)
	}
	// Only the owner turns it on.
	admin := mkUser(t, "admin")
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_access": "read"}); errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin enabling MCP: %d %s", r.Status, r.Raw)
	}
}

func TestOAuthFlow(t *testing.T) {
	owner, m := mkUser(t, "owner"), mkUser(t, "member")
	enableMCP(t, owner, map[string]any{"mcp_access": "read_write"})

	// Discovery.
	r := m.mustOK("GET", "/.well-known/oauth-protected-resource/mcp", nil, 200)
	if str(r.Body, "resource") != "http://localhost:5173/mcp" || list(r.Body, "authorization_servers")[0] != "http://localhost:5173" {
		t.Fatalf("protected resource metadata: %s", r.Raw)
	}
	r = m.mustOK("GET", "/.well-known/oauth-authorization-server", nil, 200)
	if str(r.Body, "registration_endpoint") == "" || !slices.Contains(list(r.Body, "code_challenge_methods_supported"), any("S256")) {
		t.Fatalf("server metadata: %s", r.Raw)
	}
	if ws := m.mustOK("GET", "/api/v1/workspace", nil, 200); str(ws.Body, "mcp", "url") != "http://localhost:5173/mcp" || str(ws.Body, "mcp", "enabled_at") == "" {
		t.Fatalf("workspace.mcp: %s", ws.Raw)
	}
	// No token: 401 with the challenge.
	r = rawMCP(t, "", nil, listToolsBody)
	if r.Status != 401 || !strings.Contains(r.Header.Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("no token: %d %q", r.Status, r.Header.Get("WWW-Authenticate"))
	}
	if r = rawMCP(t, "oat_nonsense", nil, listToolsBody); r.Status != 401 || !strings.Contains(r.Header.Get("WWW-Authenticate"), "invalid_token") {
		t.Fatalf("bad token: %d", r.Status)
	}
	// A session token does not work on /mcp.
	if r = rawMCP(t, m.bearer().token, nil, listToolsBody); r.Status != 401 {
		t.Fatalf("session token on /mcp: %d", r.Status)
	}

	// Dynamic registration (older clients).
	r = newClient(t).do("POST", "/oauth/register", map[string]any{"client_name": "Desk App", "redirect_uris": []string{mcpRedirect}})
	if r.Status != 201 || !strings.HasPrefix(str(r.Body, "client_id"), "dyn_") {
		t.Fatalf("register: %d %s", r.Status, r.Raw)
	}
	clientID := str(r.Body, "client_id")
	if r = newClient(t).do("POST", "/oauth/register", map[string]any{"client_name": "Bad", "redirect_uris": []string{"http://evil.example/cb"}}); r.Status != 400 {
		t.Fatalf("http redirect accepted: %d", r.Status)
	}

	// Problems with the client or redirect stay on our page.
	_, ch := pkce()
	if u := authorize(t, m, clientID, "mcp:read", ch, url.Values{"redirect_uri": {"https://evil.example/cb"}}); u.Path != "/connect/authorize" || u.Query().Get("error") != "invalid_redirect_uri" {
		t.Fatalf("bad redirect went to %s", u)
	}
	if u := authorize(t, m, "dyn_unknown", "mcp:read", ch, nil); u.Query().Get("error") != "invalid_client" {
		t.Fatalf("unknown client went to %s", u)
	}
	// Other problems go back to the client.
	if u := authorize(t, m, clientID, "mcp:read", ch, url.Values{"resource": {"https://other.example/mcp"}}); !strings.HasPrefix(u.String(), mcpRedirect) || u.Query().Get("error") != "invalid_target" {
		t.Fatalf("wrong resource went to %s", u)
	}
	if u := authorize(t, m, clientID, "mcp:read", ch, url.Values{"code_challenge_method": {"plain"}}); u.Query().Get("error") != "invalid_request" {
		t.Fatalf("plain PKCE went to %s", u)
	}

	// Consent page data.
	loc := authorize(t, m, clientID, "mcp:read mcp:write", ch, nil)
	r = m.mustOK("GET", "/api/v1/oauth/requests/"+loc.Query().Get("request"), nil, 200)
	if str(r.Body, "request", "client", "name") != "Desk App" || len(list(r.Body["request"], "scopes_granted")) != 2 || r.Body["request"].(map[string]any)["localhost_only"] != true {
		t.Fatalf("consent request: %s", r.Raw)
	}
	// Deny.
	r = m.mustOK("POST", "/api/v1/oauth/requests/"+loc.Query().Get("request")+"/deny", nil, 200)
	if !strings.Contains(str(r.Body, "redirect_to"), "error=access_denied") {
		t.Fatalf("deny: %s", r.Raw)
	}
	if r = m.do("GET", "/api/v1/oauth/requests/"+loc.Query().Get("request"), nil); errCode(r) != "OAUTH_REQUEST_EXPIRED" {
		t.Fatalf("denied request still there: %d", r.Status)
	}

	// Wrong verifier.
	v, ch := pkce()
	code := approve(t, m, authorize(t, m, clientID, "mcp:read", ch, nil))
	if r = exchange(t, clientID, code, v+"x"); r.Status != 400 || str(r.Body, "error") != "invalid_grant" {
		t.Fatalf("wrong verifier: %d %s", r.Status, r.Raw)
	}

	// The happy path, then a replayed code revokes the grant.
	v, ch = pkce()
	code = approve(t, m, authorize(t, m, clientID, "mcp:read", ch, nil))
	r = exchange(t, clientID, code, v)
	if r.Status != 200 || !strings.HasPrefix(str(r.Body, "access_token"), "oat_") || !strings.HasPrefix(str(r.Body, "refresh_token"), "ort_") || str(r.Body, "scope") != "mcp:read" {
		t.Fatalf("token: %d %s", r.Status, r.Raw)
	}
	access := str(r.Body, "access_token")
	if r = rawMCP(t, access, nil, listToolsBody); r.Status != 200 {
		t.Fatalf("tools/list: %d %s", r.Status, r.Raw)
	}
	if r = exchange(t, clientID, code, v); r.Status != 400 {
		t.Fatalf("replayed code: %d", r.Status)
	}
	if r = rawMCP(t, access, nil, listToolsBody); r.Status != 401 {
		t.Fatalf("token survived a replayed code: %d", r.Status)
	}

	// Refresh rotation; reusing an old refresh token revokes the grant.
	access, refresh := connectApp(t, m, clientID, "mcp:read")
	r = tokenReq(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}})
	if r.Status != 200 || str(r.Body, "refresh_token") == refresh {
		t.Fatalf("refresh: %d %s", r.Status, r.Raw)
	}
	access2 := str(r.Body, "access_token")
	if rawMCP(t, access, nil, listToolsBody).Status != 200 || rawMCP(t, access2, nil, listToolsBody).Status != 200 {
		t.Fatal("tokens after refresh")
	}
	if r = tokenReq(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}}); r.Status != 400 {
		t.Fatalf("reused refresh token: %d", r.Status)
	}
	if rawMCP(t, access2, nil, listToolsBody).Status != 401 {
		t.Fatal("grant survived a reused refresh token")
	}
	// Another client cannot use the refresh token.
	_, refresh = connectApp(t, m, clientID, "mcp:read")
	if r = tokenReq(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {"dyn_other"}}); r.Status < 400 {
		t.Fatalf("refresh by another client: %d", r.Status)
	}

	// Revocation endpoint.
	access, _ = connectApp(t, m, clientID, "mcp:read")
	if r = newClient(t).doReader("POST", "/oauth/revoke", strings.NewReader(url.Values{"token": {access}}.Encode()), "application/x-www-form-urlencoded", nil); r.Status != 200 {
		t.Fatalf("revoke: %d", r.Status)
	}
	if rawMCP(t, access, nil, listToolsBody).Status != 401 {
		t.Fatal("revoked token still works")
	}

	// The employee's list, and disconnecting.
	access, _ = connectApp(t, m, clientID, "mcp:read")
	r = m.mustOK("GET", "/api/v1/me/ai-apps", nil, 200)
	apps := list(r.Body, "apps")
	if len(apps) != 1 || str(apps[0], "client", "name") != "Desk App" {
		t.Fatalf("my apps: %s", r.Raw)
	}
	m.mustOK("DELETE", "/api/v1/me/ai-apps/"+str(apps[0], "id"), nil, 204)
	if rawMCP(t, access, nil, listToolsBody).Status != 401 {
		t.Fatal("disconnected app still works")
	}
	if r = owner.do("DELETE", "/api/v1/me/ai-apps/"+str(apps[0], "id"), nil); r.Status != 404 {
		t.Fatalf("someone else's grant: %d", r.Status)
	}

	// Changing the password ends every AI app's access.
	access, _ = connectApp(t, m, clientID, "mcp:read")
	m.mustOK("POST", "/api/v1/auth/password/change", map[string]any{"current_password": testPassword, "new_password": "Another-Horse-77"}, 204)
	if rawMCP(t, access, nil, listToolsBody).Status != 401 {
		t.Fatal("token survived a password change")
	}

	// Deactivation too.
	m2 := mkUser(t, "member")
	access, _ = connectApp(t, m2, clientID, "mcp:read")
	owner.mustOK("POST", "/api/v1/admin/members/"+m2.id+"/deactivate", nil, 204)
	if rawMCP(t, access, nil, listToolsBody).Status != 401 {
		t.Fatal("token survived deactivation")
	}

	// Turning the service off refuses everything at once.
	m3 := mkUser(t, "member")
	access, _ = connectApp(t, m3, clientID, "mcp:read")
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_access": "off"}, 200)
	if rawMCP(t, access, nil, listToolsBody).Status != 404 {
		t.Fatal("token works while the service is off")
	}
}

// mcpWorld is a small workspace: a public channel a and b share, a private channel and a
// DM a is not in.
type mcpWorld struct {
	owner, a, b               *client
	pub, priv, dm             string
	pubMsg, privMsg, dmMsg    string
	clientID, appName, secret string
}

func newMCPWorld(t *testing.T, set map[string]any) *mcpWorld {
	w := &mcpWorld{owner: mkUser(t, "owner"), a: mkUser(t, "member"), b: mkUser(t, "member"), secret: uniq("zebracrossing")}
	enableMCP(t, w.owner, set)
	w.pub = w.a.mkChannel("public_channel", w.b)
	w.priv = w.b.mkChannel("private_channel", w.owner)
	w.dm = str(w.b.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": w.owner.id}, 201).Body, "conversation", "id")
	w.pubMsg = str(w.a.send(w.pub, "launch checklist "+uniq("kiwi")).Body, "message", "id")
	w.privMsg = str(w.b.send(w.priv, "private "+w.secret).Body, "message", "id")
	w.dmMsg = str(w.b.send(w.dm, "direct "+w.secret).Body, "message", "id")
	w.appName = uniq("Notes App ")
	w.clientID, _ = registerApp(t, w.owner, w.appName)
	return w
}

func TestMCPTools(t *testing.T) {
	w := newMCPWorld(t, map[string]any{"mcp_access": "read_write"})
	w.b.mustOK("POST", "/api/v1/threads/"+w.pubMsg+"/messages", map[string]any{"client_msg_no": uniq("cmn"), "body": "thread reply"}, 201)
	access, _ := connectApp(t, w.a, w.clientID, "mcp:read mcp:write")
	sess := mustSession(t, access)

	names := toolNames(t, sess)
	if len(names) != len(testSrv.mcpTools()) {
		t.Fatalf("tools: %v", names)
	}
	for _, c := range coreMCPTools {
		if !slices.Contains(names, c.Name) {
			t.Fatalf("missing tool %s in %v", c.Name, names)
		}
	}

	res := mustTool(t, sess, "search_messages", map[string]any{"query": "launch checklist"})
	hits := list(res, "results")
	if len(hits) != 1 || str(hits[0], "id") != w.pubMsg || !strings.Contains(str(hits[0], "link"), "/c/"+w.pub) {
		t.Fatalf("search: %v", res)
	}
	res = mustTool(t, sess, "list_conversations", nil)
	found := false
	for _, c := range list(res, "conversations") {
		found = found || str(c, "id") == w.pub
		if str(c, "id") == w.priv || str(c, "id") == w.dm {
			t.Fatalf("list_conversations shows a conversation a is not in: %v", c)
		}
	}
	if !found {
		t.Fatalf("list_conversations: %v", res)
	}
	data := pngBytes()
	fid := str(upload(t, w.a, "pic.png", "", data).Body, "id")
	w.a.mustOK("POST", "/api/v1/conversations/"+w.pub+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "see", "file_ids": []string{fid}}, 201)
	res = mustTool(t, sess, "get_messages", map[string]any{"conversation_id": w.pub})
	msgs := list(res, "messages")
	if len(msgs) == 0 || str(res, "conversation", "id") != w.pub {
		t.Fatalf("get_messages: %v", res)
	}
	files := list(msgs[len(msgs)-1], "files")
	if len(files) != 1 || str(files[0], "name") != "pic.png" || num(files[0], "size") != int64(len(data)) {
		t.Fatalf("get_messages files: %v", msgs[len(msgs)-1])
	}
	res = mustTool(t, sess, "get_thread", map[string]any{"message_id": w.pubMsg})
	if len(list(res, "replies")) != 1 {
		t.Fatalf("get_thread: %v", res)
	}
	res = mustTool(t, sess, "find_users", map[string]any{"query": "User " + w.b.email[:4]})
	if len(list(res, "users")) == 0 {
		t.Fatalf("find_users: %v", res)
	}
	if _, e := callTool(t, sess, "get_messages", map[string]any{"conversation_id": "not-a-uuid"}); e == "" {
		t.Fatal("bad id accepted")
	}

	// Writes carry the AI app's name.
	res = mustTool(t, sess, "send_message", map[string]any{"conversation_id": w.pub, "text": "summary posted by AI"})
	sent := str(res, "message", "id")
	var via string
	if err := testPool.QueryRow(context.Background(), `SELECT meta->'via'->>'name' FROM messages WHERE id=$1`, sent).Scan(&via); err != nil || via != w.appName {
		t.Fatalf("via label: %q %v", via, err)
	}
	if str(res, "message", "sent_via") != w.appName {
		t.Fatalf("sent_via: %v", res)
	}
	r := w.b.mustOK("GET", "/api/v1/conversations/"+w.pub+"/messages?limit=5", nil, 200)
	if !strings.Contains(string(r.Raw), `"via"`) {
		t.Fatalf("REST does not show the via label: %s", r.Raw)
	}
	mustTool(t, sess, "send_message", map[string]any{"thread_root_id": w.pubMsg, "text": "reply by AI"})
	res = mustTool(t, sess, "send_message", map[string]any{"user_id": w.b.id, "text": "hi from my AI"})
	if str(res, "message", "conversation_id") == "" {
		t.Fatalf("dm: %v", res)
	}
	if _, e := callTool(t, sess, "send_message", map[string]any{"conversation_id": w.pub, "user_id": w.b.id, "text": "x"}); e == "" {
		t.Fatal("two targets accepted")
	}
	mustTool(t, sess, "add_reaction", map[string]any{"message_id": w.pubMsg, "emoji": "👍"})
	mustTool(t, sess, "save_message", map[string]any{"message_id": w.pubMsg})
	res = mustTool(t, sess, "list_saved", nil)
	if len(list(res, "items")) != 1 {
		t.Fatalf("list_saved: %v", res)
	}
	mustTool(t, sess, "mark_read", map[string]any{"conversation_id": w.pub})

	// The call log: the employee sees conversations, admins do not.
	r = w.a.mustOK("GET", "/api/v1/me/ai-apps/calls?limit=50", nil, 200)
	items := list(r.Body, "items")
	if len(items) < 10 {
		t.Fatalf("my calls: %s", r.Raw)
	}
	sawConv := false
	for _, it := range items {
		if str(it, "app") != w.appName {
			t.Fatalf("call app: %v", it)
		}
		sawConv = sawConv || str(it, "conversation", "id") == w.pub
	}
	if !sawConv {
		t.Fatalf("my calls show no conversation: %s", r.Raw)
	}
	r = w.owner.mustOK("GET", "/api/v1/admin/ai-apps/calls?user_id="+w.a.id, nil, 200)
	if len(list(r.Body, "items")) != len(items) || strings.Contains(string(r.Raw), w.pub) || strings.Contains(string(r.Raw), `"conversation":`) {
		t.Fatalf("admin calls (%d, mine %d): %s", len(list(r.Body, "items")), len(items), r.Raw)
	}
	if r = w.a.do("GET", "/api/v1/admin/ai-apps/calls", nil); r.Status != 403 {
		t.Fatalf("member reads admin calls: %d", r.Status)
	}

	// Daily cap on reads.
	if _, err := testPool.Exec(context.Background(), `INSERT INTO mcp_calls (user_id, tool, result_count) VALUES ($1,'search_messages',$2)`, w.a.id, mcpDailyReads); err != nil {
		t.Fatal(err)
	}
	if _, e := callTool(t, sess, "list_conversations", nil); !strings.HasPrefix(e, "DAILY_LIMIT") {
		t.Fatalf("daily cap: %q", e)
	}
	mustTool(t, sess, "mark_read", map[string]any{"conversation_id": w.pub}) // writes are not reads
}

func TestMCPPrivacyBoundary(t *testing.T) {
	w := newMCPWorld(t, map[string]any{"mcp_access": "read_write"})
	// a is in neither the private channel nor the DM; the owner is in both but is not
	// a member of a's world beyond that. Admin rights give no reach through /mcp either.
	admin := mkUser(t, "admin")
	for _, who := range []*client{w.a, admin} {
		access, _ := connectApp(t, who, w.clientID, "mcp:read mcp:write")
		sess := mustSession(t, access)
		res := mustTool(t, sess, "search_messages", map[string]any{"query": w.secret})
		if len(list(res, "results")) != 0 {
			t.Fatalf("%s found a private message: %v", who.role, res)
		}
		for _, conv := range []string{w.priv, w.dm} {
			for _, c := range []struct {
				tool string
				args map[string]any
			}{
				{"get_messages", map[string]any{"conversation_id": conv}},
				{"search_messages", map[string]any{"query": w.secret, "conversation_id": conv}},
				{"send_message", map[string]any{"conversation_id": conv, "text": "x"}},
				{"mark_read", map[string]any{"conversation_id": conv}},
			} {
				// A search in a conversation one is not in finds nothing; the rest fail.
				if out, e := callTool(t, sess, c.tool, c.args); e == "" && (c.tool != "search_messages" || len(list(out, "results")) != 0) {
					t.Fatalf("%s %s on %s: %v", who.role, c.tool, conv, out)
				}
			}
		}
		for _, msg := range []string{w.privMsg, w.dmMsg} {
			for _, c := range []struct {
				tool string
				args map[string]any
			}{
				{"get_thread", map[string]any{"message_id": msg}},
				{"send_message", map[string]any{"thread_root_id": msg, "text": "x"}},
				{"add_reaction", map[string]any{"message_id": msg, "emoji": "👍"}},
				{"save_message", map[string]any{"message_id": msg}},
			} {
				if out, e := callTool(t, sess, c.tool, c.args); e == "" {
					t.Fatalf("%s %s on %s: %v", who.role, c.tool, msg, out)
				}
			}
		}
	}

	// public_only: even the owner's own DM and private channel are out of reach.
	access, _ := connectApp(t, w.owner, w.clientID, "mcp:read mcp:write")
	sess := mustSession(t, access)
	if res := mustTool(t, sess, "search_messages", map[string]any{"query": w.secret}); len(list(res, "results")) != 2 {
		t.Fatalf("owner search before public_only: %v", res)
	}
	w.owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_conversation_scope": "public_only"}, 200)
	if res := mustTool(t, sess, "search_messages", map[string]any{"query": w.secret}); len(list(res, "results")) != 0 {
		t.Fatalf("public_only search: %v", res)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"get_messages", map[string]any{"conversation_id": w.dm}},
		{"get_messages", map[string]any{"conversation_id": w.priv}},
		{"get_thread", map[string]any{"message_id": w.dmMsg}},
		{"send_message", map[string]any{"user_id": w.b.id, "text": "x"}},
		{"send_message", map[string]any{"conversation_id": w.priv, "text": "x"}},
		{"add_reaction", map[string]any{"message_id": w.privMsg, "emoji": "👍"}},
	} {
		if out, e := callTool(t, sess, c.tool, c.args); e == "" {
			t.Fatalf("public_only %s: %v", c.tool, out)
		}
	}
	res := mustTool(t, sess, "list_conversations", nil)
	for _, c := range list(res, "conversations") {
		if str(c, "id") == w.dm || str(c, "id") == w.priv {
			t.Fatalf("public_only list_conversations: %v", c)
		}
	}
	if r := w.a.mustOK("GET", "/api/v1/workspace", nil, 200); str(r.Body, "mcp", "conversation_scope") != "public_only" {
		t.Fatalf("workspace does not tell members: %s", r.Raw)
	}

	// Read-only: write tools disappear, and the HTTP layer asks for more scope.
	w.owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_access": "read"}, 200)
	if names := toolNames(t, sess); slices.Contains(names, "send_message") || !slices.Contains(names, "get_messages") {
		t.Fatalf("read-only tools: %v", names)
	}
	r := rawMCP(t, access, map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "send_message"},
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_message","arguments":{"conversation_id":"`+w.pub+`","text":"x"}}}`)
	if r.Status != 403 || !strings.Contains(r.Header.Get("WWW-Authenticate"), "insufficient_scope") {
		t.Fatalf("write on read-only: %d %q", r.Status, r.Header.Get("WWW-Authenticate"))
	}
	// Without the header (older clients) the tool is simply unknown.
	if _, e := callTool(t, sess, "send_message", map[string]any{"conversation_id": w.pub, "text": "x"}); e == "" {
		t.Fatal("write tool ran on a read-only workspace")
	}
	// A token granted only mcp:read cannot write even when the workspace allows it.
	w.owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_access": "read_write"}, 200)
	ro, _ := connectApp(t, w.a, w.clientID, "mcp:read")
	if names := toolNames(t, mustSession(t, ro)); slices.Contains(names, "add_reaction") {
		t.Fatalf("read-scope token lists write tools: %v", names)
	}
}

func TestPersonalTokens(t *testing.T) {
	owner, m := mkUser(t, "owner"), mkUser(t, "member")
	enableMCP(t, owner, map[string]any{"mcp_access": "read"})
	body := map[string]any{"name": "CLI", "expires_in_days": 30, "scopes": []string{"mcp:read"}}
	if r := m.do("POST", "/api/v1/me/personal-tokens", body); errCode(r) != "PERSONAL_TOKENS_OFF" {
		t.Fatalf("tokens while off: %d %s", r.Status, r.Raw)
	}
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_personal_tokens": true}, 200)
	r := m.mustOK("POST", "/api/v1/me/personal-tokens", body, 201)
	secret, id := str(r.Body, "secret"), str(r.Body, "token", "id")
	if !strings.HasPrefix(secret, "pat_") {
		t.Fatalf("secret: %s", r.Raw)
	}
	if strings.Contains(string(m.mustOK("GET", "/api/v1/me/ai-apps", nil, 200).Raw), secret) {
		t.Fatal("secret listed again")
	}
	sess := mustSession(t, secret)
	if names := toolNames(t, sess); slices.Contains(names, "send_message") || len(names) == 0 {
		t.Fatalf("pat tools: %v", names)
	}
	mustTool(t, sess, "list_conversations", nil)
	// Not a session token.
	pc := newClient(t)
	pc.token = secret
	if r = pc.do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("personal token on the REST API: %d", r.Status)
	}
	if r = m.do("POST", "/api/v1/me/personal-tokens", map[string]any{"name": "W", "expires_in_days": 30, "scopes": []string{"mcp:read", "mcp:write"}}); errCode(r) != "WRITE_NOT_ALLOWED" {
		t.Fatalf("write scope on read-only: %d %s", r.Status, r.Raw)
	}
	for _, bad := range []map[string]any{{"name": "", "expires_in_days": 30}, {"name": "x", "expires_in_days": 91}, {"name": "x", "expires_in_days": 0}} {
		if r = m.do("POST", "/api/v1/me/personal-tokens", bad); r.Status != 400 {
			t.Fatalf("%v: %d", bad, r.Status)
		}
	}
	for i := 0; i < maxPersonalTokens-1; i++ {
		m.mustOK("POST", "/api/v1/me/personal-tokens", body, 201)
	}
	if r = m.do("POST", "/api/v1/me/personal-tokens", body); errCode(r) != "LIMIT_REACHED" {
		t.Fatalf("sixth token: %d %s", r.Status, r.Raw)
	}
	// Someone else cannot revoke it; the owner of the token can.
	if r = owner.do("DELETE", "/api/v1/me/personal-tokens/"+id, nil); r.Status != 404 {
		t.Fatalf("revoke someone else's token: %d", r.Status)
	}
	m.mustOK("DELETE", "/api/v1/me/personal-tokens/"+id, nil, 204)
	if rawMCP(t, secret, nil, listToolsBody).Status != 401 {
		t.Fatal("revoked personal token still works")
	}
	// Turning personal tokens off refuses the remaining ones.
	r = m.mustOK("GET", "/api/v1/me/ai-apps", nil, 200)
	if len(list(r.Body, "personal_tokens")) != maxPersonalTokens-1 {
		t.Fatalf("listed tokens: %s", r.Raw)
	}
	m.mustOK("DELETE", "/api/v1/me/personal-tokens/"+str(list(r.Body, "personal_tokens")[0], "id"), nil, 204)
	r = m.mustOK("POST", "/api/v1/me/personal-tokens", body, 201)
	secret = str(r.Body, "secret")
	if rawMCP(t, secret, nil, listToolsBody).Status != 200 {
		t.Fatal("new token")
	}
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"mcp_personal_tokens": false}, 200)
	if rawMCP(t, secret, nil, listToolsBody).Status != 401 {
		t.Fatal("personal token works while they are off")
	}
}

func TestMCPClientsAdmin(t *testing.T) {
	owner, admin, m := mkUser(t, "owner"), mkUser(t, "admin"), mkUser(t, "member")
	enableMCP(t, owner, map[string]any{"mcp_access": "read", "mcp_client_registration": "allowlist"})

	// Only owners add, change or remove apps; admins only look.
	if r := admin.do("POST", "/api/v1/admin/ai-apps", map[string]any{"name": "X", "redirect_uris": []string{mcpRedirect}}); errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin adds an app: %d %s", r.Status, r.Raw)
	}
	admin.mustOK("GET", "/api/v1/admin/ai-apps", nil, 200)
	if r := m.do("GET", "/api/v1/admin/ai-apps", nil); r.Status != 403 {
		t.Fatalf("member lists apps: %d", r.Status)
	}
	if r := owner.do("POST", "/api/v1/admin/ai-apps", map[string]any{"name": "X", "redirect_uris": []string{"http://intranet.example/cb"}}); r.Status != 400 {
		t.Fatalf("plain http redirect: %d", r.Status)
	}

	// Allowlist: no dynamic registration, and it is not advertised.
	if r := owner.mustOK("GET", "/.well-known/oauth-authorization-server", nil, 200); str(r.Body, "registration_endpoint") != "" {
		t.Fatalf("registration advertised in allowlist mode: %s", r.Raw)
	}
	if r := newClient(t).do("POST", "/oauth/register", map[string]any{"client_name": "X", "redirect_uris": []string{mcpRedirect}}); r.Status != 403 {
		t.Fatalf("register in allowlist mode: %d", r.Status)
	}

	// A metadata-document client waits for the owner.
	docURL := "https://apps.example/" + uniq("client") + ".json"
	fetches := 0
	old := clientDocFetch
	clientDocFetch = func(_ context.Context, u string) ([]byte, http.Header, error) {
		if u != docURL {
			return nil, nil, errors.New("not found")
		}
		fetches++
		b, _ := json.Marshal(map[string]any{"client_id": docURL, "client_name": "Doc App", "redirect_uris": []string{mcpRedirect}})
		return b, http.Header{"Cache-Control": {"max-age=600"}}, nil
	}
	t.Cleanup(func() { clientDocFetch = old })
	_, ch := pkce()
	if u := authorize(t, m, docURL, "mcp:read", ch, nil); u.Query().Get("error") != "client_not_allowed" {
		t.Fatalf("unapproved client went to %s", u)
	}
	authorize(t, m, docURL, "mcp:read", ch, nil)
	if fetches != 1 {
		t.Fatalf("document fetched %d times; want cached", fetches)
	}
	var appID string
	for _, it := range list(owner.mustOK("GET", "/api/v1/admin/ai-apps", nil, 200).Body, "items") {
		if str(it, "client_id") == docURL {
			appID = str(it, "id")
			if str(it, "kind") != "metadata" || str(it, "host") != "apps.example" || it.(map[string]any)["allowed"] != false {
				t.Fatalf("listed client: %v", it)
			}
		}
	}
	if appID == "" {
		t.Fatal("tried client not listed")
	}
	if r := admin.do("PATCH", "/api/v1/admin/ai-apps/"+appID, map[string]any{"allowed": true}); errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin allows: %d", r.Status)
	}
	owner.mustOK("PATCH", "/api/v1/admin/ai-apps/"+appID, map[string]any{"allowed": true}, 204)
	access, _ := connectApp(t, m, docURL, "mcp:read")
	if rawMCP(t, access, nil, listToolsBody).Status != 200 {
		t.Fatal("allowed client")
	}
	r := owner.mustOK("GET", "/api/v1/admin/ai-apps", nil, 200)
	for _, it := range list(r.Body, "items") {
		if str(it, "id") == appID && num(it, "users") != 1 {
			t.Fatalf("users: %v", it)
		}
	}

	// Blocking ends every grant.
	owner.mustOK("PATCH", "/api/v1/admin/ai-apps/"+appID, map[string]any{"blocked": true}, 204)
	if s := rawMCP(t, access, nil, listToolsBody).Status; s != 401 && s != 403 {
		t.Fatalf("blocked client: %d", s)
	}
	if u := authorize(t, m, docURL, "mcp:read", ch, nil); u.Query().Get("error") != "client_not_allowed" {
		t.Fatalf("blocked client went to %s", u)
	}
	owner.mustOK("DELETE", "/api/v1/admin/ai-apps/"+appID, nil, 204)
	if r := owner.do("DELETE", "/api/v1/admin/ai-apps/"+appID, nil); r.Status != 404 {
		t.Fatalf("delete twice: %d", r.Status)
	}

	// An owner-added app works in allowlist mode right away.
	cid, _ := registerApp(t, owner, "Owner Added")
	if !strings.HasPrefix(cid, "reg_") {
		t.Fatalf("client id %s", cid)
	}
	access, _ = connectApp(t, m, cid, "mcp:read mcp:write")
	if names := toolNames(t, mustSession(t, access)); slices.Contains(names, "send_message") {
		t.Fatalf("write tools on a read workspace: %v", names)
	}
	var auditN int
	_ = testPool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE action IN ('mcp.client_register','mcp.grant') AND actor_id IN ($1,$2)`, owner.id, m.id).Scan(&auditN)
	if auditN < 3 {
		t.Fatalf("audit entries: %d", auditN)
	}
}

func TestClientDocFetchRefusesPrivateAddresses(t *testing.T) {
	for _, u := range []string{"https://127.0.0.1/c.json", "https://localhost/c.json", "https://10.0.0.1/c.json", "http://example.com/c.json", "https://example.com:8443/c.json"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if _, _, err := defaultClientDocFetch(ctx, u); err == nil {
			t.Errorf("%s fetched", u)
		}
		cancel()
	}
}

func TestMCPToolNamesUnique(t *testing.T) {
	call := func(context.Context, *Server, *MCPCall, json.RawMessage) (any, error) { return nil, nil }
	if err := checkMCPTools([]Module{{Name: "x", MCPTools: []*MCPTool{{Name: "search_messages", Input: schema(nil, nil), Call: call}}}}); err == nil {
		t.Fatal("a module redefining a core tool was accepted")
	}
	if err := checkMCPTools([]Module{{Name: "x", MCPTools: []*MCPTool{{Name: "x_a", Input: schema(nil, nil), Call: call}}},
		{Name: "y", MCPTools: []*MCPTool{{Name: "x_a", Input: schema(nil, nil), Call: call}}}}); err == nil {
		t.Fatal("two modules with one tool name were accepted")
	}
	if err := checkMCPTools([]Module{{Name: "x", MCPTools: []*MCPTool{{Name: "x_a"}}}}); err == nil {
		t.Fatal("a tool without a handler was accepted")
	}
	if err := checkMCPTools(Modules()); err != nil {
		t.Fatal(err)
	}
}
