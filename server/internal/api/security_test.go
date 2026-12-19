package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"server/internal/auth"
)

// Security tests. Privacy boundaries for admins are in privacy_test.go.

// Cross-user ownership: nobody can act on another user's resources.
func TestCrossUserOwnership(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	m := a.send(ch, "original text")
	mid := str(m.Body, "message", "id")

	t.Run("edit and delete someone else's message", func(t *testing.T) {
		if r := b.do("PATCH", "/api/v1/messages/"+mid, map[string]any{"body": "hijacked"}); r.Status != 403 {
			t.Errorf("edit: %d %s", r.Status, r.Raw)
		}
		if r := b.do("DELETE", "/api/v1/messages/"+mid, nil); r.Status != 403 {
			t.Errorf("delete: %d %s", r.Status, r.Raw)
		}
		if got := str(a.mustOK("GET", "/api/v1/messages/"+mid, nil, 200).Body, "message", "body"); got != "original text" {
			t.Errorf("body changed to %q", got)
		}
	})

	t.Run("reactions are always the caller's own", func(t *testing.T) {
		a.mustOK("PUT", "/api/v1/messages/"+mid+"/reactions/%F0%9F%8E%89", nil, 204)
		// b removing the same emoji only removes b's (absent) reaction
		if r := b.do("DELETE", "/api/v1/messages/"+mid+"/reactions/%F0%9F%8E%89", nil); r.Status >= 300 && r.Status != 404 {
			t.Errorf("remove: %d %s", r.Status, r.Raw)
		}
		rs := a.mustOK("GET", "/api/v1/messages/"+mid+"/reactions", nil, 200)
		if !bytes.Contains(rs.Raw, []byte(a.id)) {
			t.Errorf("a's reaction was removed by b: %s", rs.Raw)
		}
		// there is no way to name another user when reacting: unknown fields are rejected
		if r := b.do("PUT", "/api/v1/messages/"+mid+"/reactions/%F0%9F%8E%89", map[string]any{"user_id": a.id}); r.Status == 204 {
			rs := a.mustOK("GET", "/api/v1/messages/"+mid+"/reactions", nil, 200)
			if bytes.Count(rs.Raw, []byte(a.id)) > 1 {
				t.Errorf("reaction attributed to someone else: %s", rs.Raw)
			}
		}
	})

	t.Run("files: someone else's upload cannot be attached or used", func(t *testing.T) {
		up := upload(t, a, "mine.txt", "", []byte("a's file"))
		fid := str(up.Body, "id")
		if r := b.do("GET", "/api/v1/files/"+fid, nil); r.Status != 404 {
			t.Errorf("pending file visible to another user: %d", r.Status)
		}
		if r := b.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x", "file_ids": []string{fid}}); r.Status != 400 {
			t.Errorf("attach someone else's file: %d %s", r.Status, r.Raw)
		}
		if r := b.do("POST", "/api/v1/threads/"+mid+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x", "file_ids": []string{fid}}); r.Status != 400 {
			t.Errorf("attach someone else's file in a thread: %d %s", r.Status, r.Raw)
		}
		av := upload(t, a, "face.png", "avatar", pngBytes())
		if r := b.do("PATCH", "/api/v1/me", map[string]any{"avatar_file_id": str(av.Body, "id")}); r.Status != 400 {
			t.Errorf("someone else's avatar: %d %s", r.Status, r.Raw)
		}
		if r := b.do("PATCH", "/api/v1/me", map[string]any{"avatar_file_id": fid}); r.Status != 400 {
			t.Errorf("attachment as avatar: %d %s", r.Status, r.Raw)
		}
	})

	t.Run("webhook avatar must be the caller's own avatar upload", func(t *testing.T) {
		admin := mkUser(t, "admin")
		wh := admin.mustOK("POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "ci"}, 201)
		wid := str(wh.Body, "webhook", "id")
		// a private attachment of someone else
		priv := a.mkChannel("private_channel")
		up := upload(t, a, "secret.png", "", pngBytes())
		a.mustOK("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x", "file_ids": []string{str(up.Body, "id")}}, 201)
		if r := admin.do("PATCH", "/api/v1/webhooks/"+wid, map[string]any{"avatar_file_id": str(up.Body, "id")}); r.Status != 400 {
			t.Errorf("webhook avatar from someone else's attachment: %d %s", r.Status, r.Raw)
		}
		if r := admin.do("POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "ci2", "avatar_file_id": str(up.Body, "id")}); r.Status != 400 {
			t.Errorf("create webhook with someone else's file: %d %s", r.Status, r.Raw)
		}
		own := upload(t, admin, "bot.png", "avatar", pngBytes())
		admin.mustOK("PATCH", "/api/v1/webhooks/"+wid, map[string]any{"avatar_file_id": str(own.Body, "id")}, 200)
		// webhooks belong to their creator (or an admin)
		for _, p := range []struct{ m, path string }{{"PATCH", "/api/v1/webhooks/" + wid}, {"POST", "/api/v1/webhooks/" + wid + "/rotate"}, {"POST", "/api/v1/webhooks/" + wid + "/revoke"}} {
			var body any
			if p.m == "PATCH" {
				body = map[string]any{"name": "mine now"}
			}
			if r := b.do(p.m, p.path, body); r.Status != 404 {
				t.Errorf("member %s %s: %d", p.m, p.path, r.Status)
			}
		}
		if r := b.do("GET", "/api/v1/admin/webhooks/"+wid+"/calls", nil); r.Status != 403 {
			t.Errorf("member reads webhook calls: %d", r.Status)
		}
	})

	t.Run("preferences and sessions are per user", func(t *testing.T) {
		a.mustOK("PATCH", "/api/v1/me/prefs", map[string]any{"theme": "a-only-theme"}, 200)
		if r := b.mustOK("GET", "/api/v1/me/prefs", nil, 200); bytes.Contains(r.Raw, []byte("a-only-theme")) {
			t.Errorf("b sees a's prefs: %s", r.Raw)
		}
		sess := a.mustOK("GET", "/api/v1/auth/sessions", nil, 200)
		if len(list(sess.Body, "items")) == 0 {
			t.Fatal("no sessions")
		}
		sid := str(list(sess.Body, "items")[0], "id")
		if r := b.do("DELETE", "/api/v1/auth/sessions/"+sid, nil); r.Status != 404 {
			t.Errorf("revoke another user's session: %d", r.Status)
		}
		if r := b.mustOK("GET", "/api/v1/auth/sessions", nil, 200); bytes.Contains(r.Raw, []byte(sid)) {
			t.Error("sessions list shows another user's session")
		}
		a.mustOK("GET", "/api/v1/me", nil, 200)
		// the email of another user is hidden from members
		if r := b.mustOK("GET", "/api/v1/users/"+a.id, nil, 200); r.Body["email"] != nil {
			t.Errorf("member sees another member's email: %s", r.Raw)
		}
	})

	t.Run("pins and thread roots are bound to their conversation", func(t *testing.T) {
		other := mkUser(t, "member")
		priv := other.mkChannel("private_channel")
		pm := other.send(priv, "private pin target")
		// b is a member of ch but not of priv: a pin path mixing the two must fail
		if r := b.do("PUT", "/api/v1/conversations/"+ch+"/pins/"+str(pm.Body, "message", "id"), nil); r.Status != 404 && r.Status != 400 {
			t.Errorf("pin a foreign message: %d %s", r.Status, r.Raw)
		}
		if r := b.do("POST", "/api/v1/threads/"+str(pm.Body, "message", "id")+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x"}); r.Status != 404 {
			t.Errorf("reply into a foreign thread: %d", r.Status)
		}
	})
}

// A member removed from a private channel stops receiving its events, even
// over subscriptions and thread follows made while still a member.
func TestFormerMemberGetsNoEvents(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	priv := a.mkChannel("private_channel", b)
	root := a.send(priv, "root")
	rootID := str(root.Body, "message", "id")
	b.mustOK("POST", "/api/v1/threads/"+rootID+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "b follows"}, 201)

	bb := b.bearer()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, bb.token)
	defer func() { _ = conn.CloseNow() }()
	readFrame(t, ctx, conn)
	sub, _ := json.Marshal(map[string]any{"type": "subscribe", "id": "s", "data": map[string]any{"conversation_ids": []string{priv}, "thread_ids": []string{rootID}}})
	_ = conn.Write(ctx, websocket.MessageText, sub)
	for fr := readFrame(t, ctx, conn); fr["type"] != "ack"; fr = readFrame(t, ctx, conn) {
	}

	a.mustOK("DELETE", "/api/v1/conversations/"+priv+"/members/"+b.id, nil, 204)
	const secret = "after-removal-secret"
	a.send(priv, secret+" message")
	a.mustOK("POST", "/api/v1/threads/"+rootID+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": secret + " reply"}, 201)
	a.mustOK("PATCH", "/api/v1/conversations/"+priv, map[string]any{"topic": secret + " topic"}, 200)
	a.mustOK("PATCH", "/api/v1/messages/"+rootID, map[string]any{"body": secret + " edit"}, 200)

	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","id":"end","data":{}}`))
	for {
		fr := readFrame(t, ctx, conn)
		raw, _ := json.Marshal(fr)
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("removed member received: %s", raw)
		}
		if fr["type"] == "pong" {
			break
		}
	}
	for _, p := range []string{"/api/v1/me/threads", "/api/v1/sync/threads?cursor=0", "/api/v1/threads/" + rootID + "/messages"} {
		if r := b.do("GET", p, nil); bytes.Contains(r.Raw, []byte(secret)) {
			t.Errorf("%s: %s", p, r.Raw)
		}
	}
}

// CSRF: cookie-authenticated writes need the session-bound token and an
// allowed Origin; bearer clients need neither.
func TestCSRFMatrix(t *testing.T) {
	u := mkUser(t, "member")
	other := mkUser(t, "member")
	ch := u.mkChannel("public_channel")
	writes := []struct{ method, path string }{
		{"PATCH", "/api/v1/me"},
		{"POST", "/api/v1/conversations/" + ch + "/messages"},
		{"POST", "/api/v1/auth/logout"},
		{"POST", "/api/v1/conversations"},
		{"DELETE", "/api/v1/me/dnd"},
		{"PATCH", "/api/v1/me/prefs"},
	}
	cases := []struct {
		name   string
		header map[string]string
		code   string
	}{
		{"no token", map[string]string{"X-CSRF-Token": ""}, "CSRF_INVALID"},
		{"wrong token", map[string]string{"X-CSRF-Token": "forged"}, "CSRF_INVALID"},
		{"another session's token", map[string]string{"X-CSRF-Token": other.csrf}, "CSRF_INVALID"},
		{"foreign origin", map[string]string{"Origin": "https://evil.example"}, "CSRF_INVALID"},
		{"null origin", map[string]string{"Origin": "null"}, "CSRF_INVALID"},
	}
	for _, w := range writes {
		for _, c := range cases {
			hdr := map[string]string{}
			for k, v := range c.header {
				hdr[k] = v
			}
			req := u.csrf
			if v, ok := hdr["X-CSRF-Token"]; ok {
				req = v
				delete(hdr, "X-CSRF-Token")
			}
			saved := u.csrf
			u.csrf = req
			r := u.doReader(w.method, w.path, strings.NewReader(`{}`), "application/json", hdr)
			u.csrf = saved
			if r.Status != 403 || errCode(r) != c.code {
				t.Errorf("%s %s with %s: %d %s", w.method, w.path, c.name, r.Status, r.Raw)
			}
		}
	}
	// the session survived every rejected logout
	u.mustOK("GET", "/api/v1/me", nil, 200)
	// the allowed origin with a valid token passes
	if r := u.doReader("PATCH", "/api/v1/me", strings.NewReader(`{"title":"ok"}`), "application/json", map[string]string{"Origin": testSrv.cfg.AllowedOrigins()[0]}); r.Status != 200 {
		t.Errorf("same origin: %d %s", r.Status, r.Raw)
	}
	// bearer clients do not use cookies, so no CSRF token is needed
	ub := u.bearer()
	if r := ub.do("PATCH", "/api/v1/me", map[string]any{"title": "bearer"}); r.Status != 200 {
		t.Errorf("bearer without csrf: %d %s", r.Status, r.Raw)
	}
	// a bearer token next to a session cookie does not make the cookie usable without CSRF
	both := newClient(t)
	both.login(u.email, testPassword)
	both.csrf = ""
	if r := both.doReader("PATCH", "/api/v1/me", strings.NewReader(`{"title":"x"}`), "application/json", map[string]string{"Authorization": "Bearer not-a-token"}); r.Status != 401 {
		t.Errorf("invalid bearer must not fall back to the cookie: %d %s", r.Status, r.Raw)
	}
	// login itself refuses a foreign Origin (login CSRF)
	if r := newClient(t).doReader("POST", "/api/v1/auth/login", strings.NewReader(`{"email":"`+u.email+`","password":"`+testPassword+`","client":"web"}`), "application/json",
		map[string]string{"Origin": "https://evil.example"}); r.Status != 403 {
		t.Errorf("login with foreign origin: %d", r.Status)
	}
	// cookies are HttpOnly (session) and SameSite
	res := newClient(t).doReader("POST", "/api/v1/auth/login", strings.NewReader(`{"email":"`+u.email+`","password":"`+testPassword+`","client":"web"}`), "application/json", nil)
	for _, c := range (&http.Response{Header: res.Header}).Cookies() {
		if c.SameSite != http.SameSiteLaxMode && c.SameSite != http.SameSiteStrictMode {
			t.Errorf("cookie %s without SameSite", c.Name)
		}
		if c.Name == "session" && !c.HttpOnly {
			t.Error("session cookie must be HttpOnly")
		}
	}
	// mobile logins get no cookies
	mb := newClient(t).doReader("POST", "/api/v1/auth/login", strings.NewReader(`{"email":"`+u.email+`","password":"`+testPassword+`","client":"mobile"}`), "application/json", nil)
	if len(mb.Header.Values("Set-Cookie")) != 0 {
		t.Errorf("mobile login sets cookies: %v", mb.Header.Values("Set-Cookie"))
	}
}

// Login is rate limited per account and per IP; a locked account rejects
// even the right password until the window passes.
func TestLoginRateLimits(t *testing.T) {
	u := mkUser(t, "member")
	login := func(email, pw, ip string) resp {
		body, _ := json.Marshal(map[string]any{"email": email, "password": pw, "client": "web"})
		return newClient(t).doReader("POST", "/api/v1/auth/login", bytes.NewReader(body), "application/json", map[string]string{"X-Forwarded-For": ip})
	}
	limit := testSrv.cfg.LoginFailLimit
	for i := 0; i < limit; i++ {
		if r := login(u.email, "wrong-password", "203.0.113."+strconv.Itoa(i+1)); r.Status != 401 {
			t.Fatalf("attempt %d: %d %s", i, r.Status, r.Raw)
		}
	}
	r := login(u.email, testPassword, "203.0.113.200")
	if r.Status != 429 || errCode(r) != "RATE_LIMITED" || r.Header.Get("Retry-After") == "" {
		t.Fatalf("account limit: %d %s", r.Status, r.Raw)
	}
	// per-IP limit across many accounts
	ip := "198.51.100.7"
	var got429 bool
	for i := 0; i < ipFailLimit+1; i++ {
		r := login(uniq("nobody")+"@example.com", "x", ip)
		if r.Status == 429 {
			got429 = true
			if i < ipFailLimit {
				t.Fatalf("IP limited too early at %d", i)
			}
			break
		}
	}
	if !got429 {
		t.Fatal("no per-IP limit")
	}
	// other IPs and accounts are unaffected
	v := mkUser(t, "member")
	if r := login(v.email, testPassword, "192.0.2.9"); r.Status != 200 {
		t.Fatalf("unrelated login: %d %s", r.Status, r.Raw)
	}
	// 2FA code guessing is rate limited per user
	v.mustOK("POST", "/api/v1/auth/2fa/setup", nil, 200)
	var limited bool
	for i := 0; i < 12; i++ {
		if r := v.do("POST", "/api/v1/auth/2fa/enable", map[string]any{"code": "000000"}); r.Status == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("2FA code guessing is not rate limited")
	}
}

func TestSecurityHeaders(t *testing.T) {
	u := mkUser(t, "member")
	check := func(label string, h http.Header, wantHSTS bool) {
		t.Helper()
		for k, want := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "strict-origin-when-cross-origin"} {
			if got := h.Get(k); got != want {
				t.Errorf("%s: %s = %q want %q", label, k, got, want)
			}
		}
		csp := h.Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-ancestors 'none'") && !strings.Contains(csp, "sandbox") {
			t.Errorf("%s: CSP %q", label, csp)
		}
		if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
			t.Errorf("%s: weak CSP %q", label, csp)
		}
		if hs := h.Get("Strict-Transport-Security"); (hs != "") != wantHSTS {
			t.Errorf("%s: HSTS %q, want present=%v", label, hs, wantHSTS)
		}
	}
	for _, p := range []string{"/healthz", "/api/v1/me", "/api/v1/nope", "/some/spa/route", "/files/x/content"} {
		check(p, u.do("GET", p, nil).Header, false)
	}
	check("401", newClient(t).do("GET", "/api/v1/me", nil).Header, false)
	check("error 400", u.do("POST", "/api/v1/conversations", map[string]any{"bad": 1}).Header, false)
	if ct := u.do("GET", "/api/v1/me", nil).Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content type %q", ct)
	}

	// HSTS only when the public URL is https
	cfg := *testSrv.cfg
	cfg.PublicURL = "https://chat.example.com"
	hs := httptest.NewServer(New(Options{Config: &cfg, Pool: testPool, Store: testSrv.local, Version: "test"}).Handler())
	defer hs.Close()
	res, err := http.Get(hs.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	check("https server", res.Header, true)
	res, _ = http.Get(hs.URL + "/api/v1/me")
	_ = res.Body.Close()
	check("https server 401", res.Header, true)
}

// Signed file URLs: expiry, tampering, variant and id binding; dangerous
// types are never served inline (stored XSS through uploads).
func TestSignedFileURLs(t *testing.T) {
	a := mkUser(t, "member")
	ch := a.mkChannel("public_channel")
	up := upload(t, a, "pic.png", "", pngBytes())
	fid := str(up.Body, "id")
	a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "x", "file_ids": []string{fid}}, 201)
	for testSrv.jobs.RunOne(context.Background()) {
	}
	other := upload(t, a, "other.png", "", pngBytes())
	anon := newClient(t)
	id := uuidMust(fid)

	good := testSrv.signedURL(id, "content", "attachment", time.Minute)
	if r := anon.do("GET", good, nil); r.Status != 200 {
		t.Fatalf("valid link: %d", r.Status)
	}
	exp := time.Now().Add(-time.Second).Unix()
	expired := "/files/" + fid + "/content?exp=" + strconv.FormatInt(exp, 10) + "&disposition=attachment&sig=" + testSrv.sign(id, "content", "attachment", exp)
	future := time.Now().Add(time.Hour).Unix()
	cases := map[string]string{
		"expired":           expired,
		"extended expiry":   strings.Replace(good, "exp=", "exp=9", 1),
		"no signature":      "/files/" + fid + "/content?exp=" + strconv.FormatInt(future, 10) + "&disposition=attachment",
		"empty signature":   "/files/" + fid + "/content?exp=" + strconv.FormatInt(future, 10) + "&disposition=attachment&sig=",
		"bad signature":     good[:len(good)-4] + "AAAA",
		"other file":        strings.Replace(good, fid, str(other.Body, "id"), 1),
		"content sig thumb": strings.Replace(good, "/content?", "/thumb?", 1),
		"bad disposition":   "/files/" + fid + "/content?exp=" + strconv.FormatInt(future, 10) + "&disposition=evil&sig=" + testSrv.sign(id, "content", "evil", future),
		"not a number":      "/files/" + fid + "/content?exp=soon&disposition=attachment&sig=" + testSrv.sign(id, "content", "attachment", 0),
	}
	for name, p := range cases {
		if r := anon.do("GET", p, nil); r.Status != 403 {
			t.Errorf("%s: %d (%s)", name, r.Status, p)
		}
	}

	// HTML, SVG and unknown types are always downloads, sandboxed and never sniffed
	for _, f := range []struct{ name, body string }{
		{"../../evil.html", "<html><script>alert(1)</script></html>"},
		{"x.svg", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
		{"x.png", "<html><script>alert(1)</script></html>"}, // lies about its type
	} {
		up := upload(t, a, f.name, "", []byte(f.body))
		if up.Status != 201 {
			t.Fatalf("upload %s: %d", f.name, up.Status)
		}
		if n := str(up.Body, "name"); strings.Contains(n, "/") || strings.Contains(n, "..") {
			t.Errorf("file name not cleaned: %q", n)
		}
		if m := str(up.Body, "mime"); strings.HasPrefix(m, "image/") && f.name == "x.png" {
			t.Errorf("html stored as image: %s", m)
		}
		u := testSrv.signedURL(uuidMust(str(up.Body, "id")), "content", "inline", time.Minute)
		r := anon.do("GET", u, nil)
		if r.Status != 200 {
			t.Fatalf("%s: %d", f.name, r.Status)
		}
		// active content is a download; only inert types (plain text, raster images) may be inline
		ct := r.Header.Get("Content-Type")
		if cd := r.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") && !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("%s (%s) served inline: %q", f.name, ct, cd)
		}
		if strings.Contains(ct, "html") || strings.Contains(ct, "svg") || strings.Contains(ct, "xml") {
			if cd := r.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
				t.Errorf("%s: active type %s not forced to download", f.name, ct)
			}
		}
		if r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s without nosniff", f.name)
		}
		if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
			t.Errorf("%s CSP %q", f.name, csp)
		}
	}
	// an SVG is not an image for avatars and logos
	if r := upload(t, a, "x.svg", "avatar", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); r.Status != 400 {
		t.Errorf("svg avatar: %d", r.Status)
	}
	// a member cannot upload a logo
	if r := upload(t, a, "logo.png", "logo", pngBytes()); r.Status != 403 {
		t.Errorf("member logo: %d", r.Status)
	}
	// purpose must be known
	if r := upload(t, a, "p.png", "banner", pngBytes()); r.Status != 400 {
		t.Errorf("unknown purpose: %d", r.Status)
	}
}

// Message bodies are stored and returned as data: JSON-encoded, never HTML.
func TestMarkupIsReturnedAsData(t *testing.T) {
	a := mkUser(t, "member")
	ch := a.mkChannel("public_channel")
	payload := `<img src=x onerror=alert(1)> [x](javascript:alert(1)) </script>"'`
	m := a.send(ch, payload)
	r := a.mustOK("GET", "/api/v1/messages/"+str(m.Body, "message", "id"), nil, 200)
	if str(r.Body, "message", "body") != payload {
		t.Errorf("body was altered: %q", str(r.Body, "message", "body"))
	}
	if bytes.Contains(r.Raw, []byte("<img")) || bytes.Contains(r.Raw, []byte("</script>")) {
		t.Errorf("HTML is not escaped in JSON: %s", r.Raw)
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content type %q", ct)
	}
	// oversized and empty bodies are rejected
	if r := a.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": ""}); r.Status != 400 {
		t.Errorf("empty body: %d", r.Status)
	}
	if r := a.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": strings.Repeat("x", 300<<10)}); r.Status != 400 && r.Status != 413 {
		t.Errorf("huge body: %d", r.Status)
	}
}

// waitClose reads until the server closes the socket and returns the close code.
func waitClose(t *testing.T, conn *websocket.Conn) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return -1
			}
			return websocket.CloseStatus(err)
		}
	}
}

// Every way of ending a session closes its WebSocket with 4401 and stops
// the token from working.
func TestSessionRevocationClosesWebSocket(t *testing.T) {
	cases := []struct {
		name   string
		revoke func(u, mobile *client, mobileSession string)
		// whether the browser session (u) stays valid afterwards
		browserKept bool
	}{
		{"delete session", func(u, _ *client, sid string) { u.mustOK("DELETE", "/api/v1/auth/sessions/"+sid, nil, 204) }, true},
		{"logout", func(_, m *client, _ string) { m.mustOK("POST", "/api/v1/auth/logout", nil, 204) }, true},
		{"revoke others", func(u, _ *client, _ string) { u.mustOK("POST", "/api/v1/auth/sessions/revoke-others", nil, 200) }, true},
		{"password change", func(u, _ *client, _ string) {
			u.mustOK("POST", "/api/v1/auth/password/change", map[string]any{"current_password": testPassword, "new_password": testPassword + "x"}, 204)
		}, true},
		{"admin revokes sessions", func(u, _ *client, _ string) {
			mkUser(t, "admin").mustOK("POST", "/api/v1/admin/members/"+u.id+"/sessions/revoke", nil, 200)
		}, false},
		{"admin deactivates", func(u, _ *client, _ string) {
			mkUser(t, "admin").mustOK("POST", "/api/v1/admin/members/"+u.id+"/deactivate", nil, 204)
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := mkUser(t, "member")
			m := u.bearer()
			var sid string
			for _, it := range list(u.mustOK("GET", "/api/v1/auth/sessions", nil, 200).Body, "items") {
				if str(it, "client") == "mobile" {
					sid = str(it, "id")
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			conn := dialWS(t, ctx, m.token)
			defer func() { _ = conn.CloseNow() }()
			readFrame(t, ctx, conn)
			c.revoke(u, m, sid)
			if code := waitClose(t, conn); code != 4401 {
				t.Errorf("close code %d, want 4401", code)
			}
			if r := m.do("GET", "/api/v1/me", nil); r.Status != 401 && r.Status != 403 {
				t.Errorf("revoked token still works: %d", r.Status)
			}
			if _, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(testHTTP.URL, "http")+"/ws",
				&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + m.token}}}); err == nil || res == nil || (res.StatusCode != 401 && res.StatusCode != 403) {
				t.Errorf("reconnect with revoked token: %v", err)
			}
			if r := u.do("GET", "/api/v1/me", nil); (r.Status == 200) != c.browserKept {
				t.Errorf("browser session status %d, kept=%v", r.Status, c.browserKept)
			}
		})
	}
}

// A deactivated user loses every form of access at once.
func TestDeactivatedUserLosesAccess(t *testing.T) {
	admin, u := mkUser(t, "admin"), mkUser(t, "member")
	ub := u.bearer()
	ch := admin.mkChannel("public_channel", u)
	admin.mustOK("POST", "/api/v1/admin/members/"+u.id+"/deactivate", nil, 204)
	for _, c := range []*client{u, ub} {
		for _, p := range []string{"/api/v1/me", "/api/v1/conversations/" + ch + "/messages", "/api/v1/sync/conversations?cursor=0"} {
			if r := c.do("GET", p, nil); r.Status != 401 && r.Status != 403 {
				t.Errorf("GET %s after deactivation: %d", p, r.Status)
			}
		}
		if r := c.do("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x"}); r.Status != 401 && r.Status != 403 {
			t.Errorf("send after deactivation: %d", r.Status)
		}
	}
	if r := newClient(t).login(u.email, testPassword); r.Status != 403 || errCode(r) != "ACCOUNT_DEACTIVATED" {
		t.Errorf("login: %d %s", r.Status, r.Raw)
	}
	// a password reset link does not bring the account back
	if r := admin.do("POST", "/api/v1/admin/members/"+u.id+"/password/reset-link", nil); r.Status == 200 {
		tok := str(r.Body, "token")
		if tok == "" {
			if l := str(r.Body, "url"); strings.Contains(l, "token=") {
				tok = l[strings.Index(l, "token=")+6:]
			}
		}
		if tok != "" {
			newClient(t).do("POST", "/api/v1/auth/password/reset", map[string]any{"token": tok, "new_password": testPassword + "y"})
			if r := newClient(t).login(u.email, testPassword+"y"); r.Status == 200 {
				t.Error("deactivated user logged in after a password reset")
			}
		}
	}
	// reactivation restores login, not the old sessions
	admin.mustOK("POST", "/api/v1/admin/members/"+u.id+"/reactivate", nil, 204)
	if r := ub.do("GET", "/api/v1/me", nil); r.Status == 200 {
		t.Error("old session revived by reactivation")
	}
}

// A TOTP code accepted once cannot be replayed on any endpoint.
func TestTOTPReplayAcrossEndpoints(t *testing.T) {
	u := mkUser(t, "member")
	secret, _ := b32decode(str(u.mustOK("POST", "/api/v1/auth/2fa/setup", nil, 200).Body, "secret"))
	step := auth.TOTPStep(time.Now())
	u.mustOK("POST", "/api/v1/auth/2fa/enable", map[string]any{"code": auth.TOTPCode(secret, step)}, 200)
	code := auth.TOTPCode(secret, step)
	for _, p := range []string{"/api/v1/auth/2fa/recovery-codes", "/api/v1/auth/2fa/disable"} {
		if r := u.do("POST", p, map[string]any{"password": testPassword, "code": code}); errCode(r) != "TOTP_INVALID" {
			t.Errorf("%s accepted a used code: %d %s", p, r.Status, r.Raw)
		}
	}
	next := auth.TOTPCode(secret, step+1)
	u.mustOK("POST", "/api/v1/auth/2fa/recovery-codes", map[string]any{"password": testPassword, "code": next}, 200)
	if r := u.do("POST", "/api/v1/auth/2fa/disable", map[string]any{"password": testPassword, "code": next}); errCode(r) != "TOTP_INVALID" {
		t.Errorf("disable with replayed code: %d %s", r.Status, r.Raw)
	}
	// a wrong password with a fresh code fails and does not burn the code
	if r := u.do("POST", "/api/v1/auth/2fa/disable", map[string]any{"password": "wrong", "code": auth.TOTPCode(secret, step-1)}); r.Status != 401 {
		t.Errorf("wrong password: %d", r.Status)
	}
	if !strings.Contains(string(u.mustOK("GET", "/api/v1/auth/2fa", nil, 200).Raw), "true") {
		t.Error("2FA was disabled")
	}
}

// Webhook tokens: unknown, revoked and rotated-away tokens post nothing.
func TestWebhookTokens(t *testing.T) {
	admin := mkUser(t, "admin")
	ch := admin.mkChannel("public_channel")
	wh := admin.mustOK("POST", "/api/v1/webhooks", map[string]any{"conversation_id": ch, "name": "ci"}, 201)
	wid, url1 := str(wh.Body, "webhook", "id"), str(wh.Body, "url")
	path1 := url1[strings.Index(url1, "/hooks/"):]
	post := func(p string) int {
		return newClient(t).doReader("POST", p, strings.NewReader(`{"text":"hello"}`), "application/json", nil).Status
	}
	if s := post(path1); s != 201 {
		t.Fatalf("valid token: %d", s)
	}
	rot := admin.mustOK("POST", "/api/v1/webhooks/"+wid+"/rotate", nil, 200)
	path2 := str(rot.Body, "url")[strings.Index(str(rot.Body, "url"), "/hooks/"):]
	if s := post(path1); s != 404 {
		t.Errorf("rotated-away token: %d", s)
	}
	if s := post(path2); s != 201 {
		t.Errorf("new token: %d", s)
	}
	admin.mustOK("POST", "/api/v1/webhooks/"+wid+"/revoke", nil, 204)
	if s := post(path2); s != 404 {
		t.Errorf("revoked token: %d", s)
	}
	if s := post("/hooks/" + strings.Repeat("A", 43)); s != 404 {
		t.Errorf("guessed token: %d", s)
	}
	// the token never appears in listings
	tok := path2[len("/hooks/"):]
	for _, p := range []string{"/api/v1/webhooks", "/api/v1/admin/webhooks", "/api/v1/admin/audit?limit=100"} {
		if r := admin.mustOK("GET", p, nil, 200); bytes.Contains(r.Raw, []byte(tok)) {
			t.Errorf("%s exposes a webhook token", p)
		}
	}
	// webhooks cannot target DMs or conversations the creator cannot see
	other := mkUser(t, "member")
	dm := other.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": mkUser(t, "member").id}, 201)
	if r := admin.do("POST", "/api/v1/webhooks", map[string]any{"conversation_id": str(dm.Body, "conversation", "id"), "name": "x"}); r.Status != 404 {
		t.Errorf("webhook into someone's DM: %d", r.Status)
	}
}

// A webhook posts on its creator's behalf: removing the creator from a private channel
// or deactivating them stops it, the creator cannot undo an admin's revoke, and nobody
// gets a new URL for a private channel they are not in.
func TestWebhookCreatorBoundary(t *testing.T) {
	owner := mkUser(t, "owner")
	admin := mkUser(t, "admin")
	creator := mkUser(t, "member")
	owner.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"webhook_creators": "members"}, 200)
	defer owner.do("PATCH", "/api/v1/admin/settings", map[string]any{"webhook_creators": "admins"})
	priv := owner.mkChannel("private_channel", creator)
	owner.mustOK("PATCH", "/api/v1/conversations/"+priv+"/members/"+creator.id, map[string]any{"role": "manager"}, 200)
	wh := creator.mustOK("POST", "/api/v1/webhooks", map[string]any{"conversation_id": priv, "name": "ci"}, 201)
	wid, url := str(wh.Body, "webhook", "id"), str(wh.Body, "url")
	hook := url[strings.Index(url, "/hooks/"):]
	post := func() int {
		return newClient(t).doReader("POST", hook, strings.NewReader(`{"text":"hello"}`), "application/json", nil).Status
	}
	if s := post(); s != 201 {
		t.Fatalf("valid webhook: %d", s)
	}

	// an admin outside the private channel cannot mint a URL for it
	if r := admin.do("POST", "/api/v1/webhooks/"+wid+"/rotate", nil); errCode(r) != "NOT_A_MEMBER" {
		t.Fatalf("admin outside the channel rotated: %d %s", r.Status, r.Raw)
	}

	// the creator is removed from the channel: the webhook stops, and no new URL either
	owner.mustOK("DELETE", "/api/v1/conversations/"+priv+"/members/"+creator.id, nil, 204)
	if s := post(); s != 404 {
		t.Errorf("webhook of a removed creator posted: %d", s)
	}
	if r := creator.do("POST", "/api/v1/webhooks/"+wid+"/rotate", nil); errCode(r) != "NOT_A_MEMBER" {
		t.Errorf("removed creator rotated: %d %s", r.Status, r.Raw)
	}
	// added back: it works again
	owner.mustOK("POST", "/api/v1/conversations/"+priv+"/members", map[string]any{"user_ids": []string{creator.id}}, 200)
	if s := post(); s != 201 {
		t.Fatalf("webhook after re-adding the creator: %d", s)
	}

	// an admin revokes it: the creator cannot bring it back by rotating
	owner.mustOK("POST", "/api/v1/webhooks/"+wid+"/revoke", nil, 204)
	if r := creator.do("POST", "/api/v1/webhooks/"+wid+"/rotate", nil); errCode(r) != "WEBHOOK_REVOKED" {
		t.Fatalf("creator re-enabled a revoked webhook: %d %s", r.Status, r.Raw)
	}
	if s := post(); s != 404 {
		t.Errorf("revoked webhook posted: %d", s)
	}
	// an admin in the channel may re-enable it
	rot := owner.mustOK("POST", "/api/v1/webhooks/"+wid+"/rotate", nil, 200)
	hook = str(rot.Body, "url")[strings.Index(str(rot.Body, "url"), "/hooks/"):]
	if s := post(); s != 201 {
		t.Fatalf("re-enabled webhook: %d", s)
	}

	// the creator is deactivated: the webhook stops
	owner.mustOK("POST", "/api/v1/admin/members/"+creator.id+"/deactivate", nil, 204)
	if s := post(); s != 404 {
		t.Errorf("webhook of a deactivated creator posted: %d", s)
	}
}

// After leaving or being removed, sync reports the departure once and then nothing:
// a former member of a private channel does not keep learning its name, topic,
// size or activity.
func TestSyncAfterLeaving(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	priv := a.mkChannel("private_channel", b)
	cursorOf := func() int64 {
		var cur int64
		for i := 0; i < 100; i++ {
			r := b.mustOK("GET", "/api/v1/sync/conversations?cursor="+strconv.FormatInt(cur, 10), nil, 200)
			cur = num(r.Body, "next_cursor")
			if r.Body["done"] == true {
				return cur
			}
		}
		t.Fatal("sync did not finish")
		return 0
	}
	cur := cursorOf()
	a.mustOK("DELETE", "/api/v1/conversations/"+priv+"/members/"+b.id, nil, 204)
	r := b.mustOK("GET", "/api/v1/sync/conversations?cursor="+strconv.FormatInt(cur, 10), nil, 200)
	var gone map[string]any
	for _, it := range list(r.Body, "items") {
		if str(it, "conversation", "id") == priv {
			gone = it.(map[string]any)
		}
	}
	if gone == nil || str(gone, "membership", "left_at") == "" {
		t.Fatalf("removal not reported: %s", r.Raw)
	}
	if c := gone["conversation"].(map[string]any); c["name"] != nil || c["member_count"].(float64) != 0 || c["last_seq"].(float64) != 0 {
		t.Errorf("a former member sees the conversation's state: %v", c)
	}
	cur = num(r.Body, "next_cursor")

	// the channel moves on: renamed, a new topic, new messages
	a.mustOK("PATCH", "/api/v1/conversations/"+priv, map[string]any{"name": "acquisition-x", "topic": "secret"}, 200)
	a.send(priv, "after b left")
	r = b.mustOK("GET", "/api/v1/sync/conversations?cursor="+strconv.FormatInt(cur, 10), nil, 200)
	if bytes.Contains(r.Raw, []byte(priv)) || bytes.Contains(r.Raw, []byte("acquisition-x")) {
		t.Errorf("sync keeps reporting a conversation b left: %s", r.Raw)
	}
	// a full sync shows the departure, still without the new state
	r = b.mustOK("GET", "/api/v1/sync/conversations?cursor=0&limit=200", nil, 200)
	if bytes.Contains(r.Raw, []byte("acquisition-x")) || bytes.Contains(r.Raw, []byte("secret")) {
		t.Errorf("full sync leaks the state of a conversation b left: %s", r.Raw)
	}
	// added back: sync brings the full current state again
	a.mustOK("POST", "/api/v1/conversations/"+priv+"/members", map[string]any{"user_ids": []string{b.id}}, 200)
	r = b.mustOK("GET", "/api/v1/sync/conversations?cursor="+strconv.FormatInt(cur, 10), nil, 200)
	if !bytes.Contains(r.Raw, []byte("acquisition-x")) {
		t.Errorf("re-added member did not get the conversation back: %s", r.Raw)
	}
}

// Admin member actions never apply to the caller's own account: they skip the current
// password and re-authentication the personal endpoints ask for, so a stolen admin
// session could otherwise reset its own password or second factor.
func TestAdminActionsNotOnSelf(t *testing.T) {
	for _, role := range []string{"admin", "owner"} {
		me := mkUser(t, role)
		for _, p := range []string{"/password/reset-link", "/password/reset", "/2fa/reset", "/sessions/revoke", "/deactivate", "/anonymize"} {
			if r := me.do("POST", "/api/v1/admin/members/"+me.id+p, map[string]any{}); r.Status != 403 {
				t.Errorf("%s on itself via %s: %d %s", role, p, r.Status, r.Raw)
			}
		}
		me.mustOK("GET", "/api/v1/me", nil, 200) // still signed in, still active
	}
	// and still on others
	admin, m := mkUser(t, "admin"), mkUser(t, "member")
	admin.mustOK("POST", "/api/v1/admin/members/"+m.id+"/password/reset-link", nil, 201)
}

// Addresses hidden from a user cannot be guessed through search: only an admin matches
// by prefix, everyone else needs the whole address.
func TestEmailNotGuessableBySearch(t *testing.T) {
	target, m, admin := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "admin")
	target.mustOK("PATCH", "/api/v1/me", map[string]any{"display_name": "Hidden Person"}, 200)
	prefix := target.email[:len(target.email)-len("@example.com")]
	hit := func(c *client, path string) bool {
		return bytes.Contains(c.mustOK("GET", path, nil, 200).Raw, []byte(target.id))
	}
	for _, path := range []string{"/api/v1/users?q=", "/api/v1/search/quick?q="} {
		if hit(m, path+prefix) {
			t.Errorf("%s: a member found a user by an address prefix", path)
		}
		if !hit(m, path+target.email) {
			t.Errorf("%s: a member did not find a user by the whole address", path)
		}
		if !hit(admin, path+prefix) {
			t.Errorf("%s: an admin did not find a user by an address prefix", path)
		}
	}
}

// A typing frame names a thread of its own conversation: a member of one channel cannot
// send "typing" to the subscribers of a thread in another (here, private) channel.
func TestTypingThreadBelongsToConversation(t *testing.T) {
	x, y := mkUser(t, "member"), mkUser(t, "member")
	pub := x.mkChannel("public_channel")
	priv := y.mkChannel("private_channel")
	root := str(y.send(priv, "private root").Body, "message", "id")
	pubRoot := str(x.send(pub, "public root").Body, "message", "id")
	y.mustOK("POST", "/api/v1/conversations/"+pub+"/join", nil, 200)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	yc := dialWS(t, ctx, y.bearer().token)
	defer func() { _ = yc.CloseNow() }()
	yr := readAll(ctx, yc)
	sub, _ := json.Marshal(map[string]any{"type": "subscribe", "id": "s1", "data": map[string]any{"thread_ids": []string{root, pubRoot}}})
	_ = yc.Write(ctx, websocket.MessageText, sub)
	if yr.next(func(f map[string]any) bool { return f["id"] == "s1" }, 3*time.Second) == nil {
		t.Fatal("no subscribe ack")
	}
	xc := dialWS(t, ctx, x.bearer().token)
	defer func() { _ = xc.CloseNow() }()
	typing := func(thread string) {
		f, _ := json.Marshal(map[string]any{"type": "typing", "data": map[string]any{"conversation_id": pub, "thread_root_id": thread}})
		_ = xc.Write(ctx, websocket.MessageText, f)
	}
	isTyping := func(thread string) func(map[string]any) bool {
		return func(f map[string]any) bool {
			d, _ := f["data"].(map[string]any)
			return f["type"] == "typing" && d != nil && d["thread_root_id"] == thread
		}
	}
	typing(root) // a thread of the private channel, named with the public one
	typing(pubRoot)
	var leaked map[string]any // frames arrive in order: look at everything before the valid one
	if f := yr.next(func(f map[string]any) bool {
		if isTyping(root)(f) {
			leaked = f
		}
		return isTyping(pubRoot)(f)
	}, 3*time.Second); f == nil {
		t.Fatal("typing in a thread of the conversation was not delivered")
	}
	if leaked != nil {
		t.Fatalf("typing reached a thread of another conversation: %v", leaked)
	}
}

// A client_msg_no reused in another conversation is not a retry: it must not answer with
// (and so reveal) the message sent elsewhere, nor silently send nothing.
func TestClientMsgNoScopedToStream(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	priv := b.mkChannel("private_channel", a)
	pub := a.mkChannel("public_channel")
	no := uniq("c")
	a.mustOK("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": no, "body": "inside"}, 201)
	b.mustOK("DELETE", "/api/v1/conversations/"+priv+"/members/"+a.id, nil, 204)
	r := a.do("POST", "/api/v1/conversations/"+pub+"/messages", map[string]any{"client_msg_no": no, "body": "outside"})
	if errCode(r) != "IDEMPOTENCY_CONFLICT" || bytes.Contains(r.Raw, []byte("inside")) {
		t.Fatalf("reused client_msg_no elsewhere: %d %s", r.Status, r.Raw)
	}
	// a real retry in the same conversation still replays
	no2 := uniq("c")
	first := a.mustOK("POST", "/api/v1/conversations/"+pub+"/messages", map[string]any{"client_msg_no": no2, "body": "once"}, 201)
	again := a.mustOK("POST", "/api/v1/conversations/"+pub+"/messages", map[string]any{"client_msg_no": no2, "body": "once"}, 200)
	if str(first.Body, "message", "id") != str(again.Body, "message", "id") {
		t.Fatalf("retry was not a replay: %s / %s", first.Raw, again.Raw)
	}
}

// Deleting a message hides its attachments at once, not when the cleanup job runs.
func TestAttachmentGoneWithMessage(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	fid := str(upload(t, a, "secret.txt", "", []byte("secret")).Body, "id")
	m := a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "oops", "file_ids": []string{fid}}, 201)
	b.mustOK("GET", "/api/v1/files/"+fid, nil, 200)
	a.mustOK("DELETE", "/api/v1/messages/"+str(m.Body, "message", "id"), nil, 204)
	for _, c := range []*client{a, b} {
		if r := c.do("GET", "/api/v1/files/"+fid, nil); r.Status != 404 {
			t.Errorf("attachment of a deleted message: %d %s", r.Status, r.Raw)
		}
	}
}
