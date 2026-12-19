package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"server/internal/storage"
)

// fakeSMTP is a minimal SMTP server for tests: it accepts AUTH PLAIN and records messages.
type fakeSMTP struct {
	ln       net.Listener
	mu       sync.Mutex
	rcpts    []string
	auths    []string // decoded "user\x00pass"
	rejectAU bool
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	say("220 fake ESMTP")
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if inData {
			if line == "." {
				inData = false
				say("250 queued")
			}
			continue
		}
		up := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(up, "EHLO"):
			say("250-fake")
			say("250 AUTH PLAIN")
		case strings.HasPrefix(up, "AUTH PLAIN"):
			b, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN"):]))
			f.mu.Lock()
			f.auths = append(f.auths, strings.TrimPrefix(string(b), "\x00"))
			reject := f.rejectAU
			f.mu.Unlock()
			if reject {
				say("535 authentication failed")
			} else {
				say("235 ok")
			}
		case strings.HasPrefix(up, "MAIL FROM"):
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			f.mu.Lock()
			f.rcpts = append(f.rcpts, strings.Trim(line[len("RCPT TO:"):], "<> "))
			f.mu.Unlock()
			say("250 ok")
		case up == "DATA":
			inData = true
			say("354 go ahead")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fakeSMTP) last() (rcpt, auth string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.rcpts) > 0 {
		rcpt = f.rcpts[len(f.rcpts)-1]
	}
	if len(f.auths) > 0 {
		auth = f.auths[len(f.auths)-1]
	}
	return
}

func TestServicesOwnerOnly(t *testing.T) {
	admin, member := mkUser(t, "admin"), mkUser(t, "member")
	for _, path := range []string{"/api/v1/admin/services/smtp", "/api/v1/admin/storage/backends"} {
		if r := admin.do("GET", path, nil); r.Status != 403 || errCode(r) != "OWNER_REQUIRED" {
			t.Fatalf("admin %s: %d %s", path, r.Status, r.Raw)
		}
		if r := member.do("GET", path, nil); r.Status != 403 {
			t.Fatalf("member %s: %d", path, r.Status)
		}
	}
	if r := admin.do("PUT", "/api/v1/admin/services/smtp", map[string]any{"host": "x", "port": 25, "from": "a@b.c", "tls": "none"}); r.Status != 403 {
		t.Fatalf("admin put smtp: %d", r.Status)
	}
}

func TestSMTPConfiguredInConsole(t *testing.T) {
	owner, other := mkUser(t, "owner"), mkUser(t, "member")
	f := startFakeSMTP(t)
	t.Cleanup(func() { owner.do("DELETE", "/api/v1/admin/services/smtp", nil) })
	const secret = "smtp-very-secret-password-9z"

	g := owner.mustOK("GET", "/api/v1/admin/services/smtp", nil, 200)
	if g.Body["source"] != "none" || g.Body["editable"] != true {
		t.Fatalf("initial: %s", g.Raw)
	}
	// A failing test is not saved.
	bad := map[string]any{"host": "127.0.0.1", "port": 1, "username": "mailer", "password": secret, "from": "no-reply@example.com", "tls": "none"}
	if r := owner.do("PUT", "/api/v1/admin/services/smtp", bad); r.Status != 422 || errCode(r) != "SERVICE_TEST_FAILED" {
		t.Fatalf("bad smtp saved? %d %s", r.Status, r.Raw)
	}
	if r := owner.mustOK("GET", "/api/v1/admin/services/smtp", nil, 200); r.Body["source"] != "none" {
		t.Fatalf("failed test persisted: %s", r.Raw)
	}
	good := map[string]any{"host": "127.0.0.1", "port": f.port(), "username": "mailer", "password": secret, "from": "no-reply@example.com", "tls": "none"}
	r := owner.mustOK("PUT", "/api/v1/admin/services/smtp", good, 200)
	if bytes.Contains(r.Raw, []byte(secret)) {
		t.Fatal("response leaks the password")
	}
	if str(r.Body, "secrets", "password", "hint") != "••••d-9z" {
		t.Fatalf("hint: %s", r.Raw)
	}
	if rcpt, auth := f.last(); rcpt != owner.email || auth != "mailer\x00"+secret {
		t.Fatalf("test mail went to %q with auth %q", rcpt, auth)
	}
	// Live without a restart.
	if d := owner.mustOK("GET", "/api/v1/admin/dashboard", nil, 200); d.Body["email"].(map[string]any)["configured"] != true {
		t.Fatalf("email not configured after save: %s", d.Raw)
	}
	if r := newClient(t).do("POST", "/api/v1/auth/password/forgot", map[string]any{"email": other.email}); r.Status >= 400 {
		t.Fatalf("forgot after save: %d %s", r.Status, r.Raw)
	}
	// Stored sealed; audit has field names only.
	var sealed []byte
	if err := testPool.QueryRow(context.Background(), `SELECT secrets FROM service_configs WHERE kind='smtp'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if len(sealed) == 0 || bytes.Contains(sealed, []byte(secret)) {
		t.Fatal("password stored in plaintext")
	}
	var leaks int
	_ = testPool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE details::text LIKE '%'||$1||'%'`, secret).Scan(&leaks)
	if leaks != 0 {
		t.Fatal("audit log contains the password")
	}
	var details string
	_ = testPool.QueryRow(context.Background(), `SELECT details::text FROM audit_log WHERE action='service.update' AND target_id='smtp' ORDER BY at DESC LIMIT 1`).Scan(&details)
	if !strings.Contains(details, `"secret_changed": true`) || !strings.Contains(details, "host") {
		t.Fatalf("audit details: %s", details)
	}
	// Omitting the password keeps it.
	delete(good, "password")
	good["from"] = "noreply2@example.com"
	owner.mustOK("PUT", "/api/v1/admin/services/smtp", good, 200)
	if _, auth := f.last(); auth != "mailer\x00"+secret {
		t.Fatalf("password not kept: %q", auth)
	}
	// Remove: email switched off again.
	owner.mustOK("DELETE", "/api/v1/admin/services/smtp", nil, 204)
	if d := owner.mustOK("GET", "/api/v1/admin/dashboard", nil, 200); d.Body["email"].(map[string]any)["configured"] != false {
		t.Fatal("email still configured after delete")
	}
}

func TestStorageBackendsBasics(t *testing.T) {
	owner := mkUser(t, "owner")
	l := owner.mustOK("GET", "/api/v1/admin/storage/backends", nil, 200)
	items := list(l.Body, "items")
	if l.Body["editable"] != true || len(items) == 0 {
		t.Fatalf("list: %s", l.Raw)
	}
	first := items[0].(map[string]any)
	if first["id"] != storage.BuiltinLocalID.String() || first["driver"] != "local" || first["source"] != "builtin" {
		t.Fatalf("builtin local not first: %v", first)
	}
	if r := owner.do("DELETE", "/api/v1/admin/storage/backends/"+storage.BuiltinLocalID.String(), nil); r.Status != 409 || errCode(r) != "BACKEND_READ_ONLY" {
		t.Fatalf("delete builtin: %d %s", r.Status, r.Raw)
	}
	// Unreachable endpoint: rejected, nothing saved.
	in := map[string]any{"name": "Broken", "endpoint": "http://127.0.0.1:1", "region": "us-east-1", "bucket": "b",
		"access_key_id": "AKIDEXAMPLE", "secret_access_key": "storage-very-secret-key-77", "force_path_style": true}
	if r := owner.do("POST", "/api/v1/admin/storage/backends", in); r.Status != 422 || errCode(r) != "SERVICE_TEST_FAILED" {
		t.Fatalf("unreachable storage saved? %d %s", r.Status, r.Raw)
	}
	if r := owner.do("POST", "/api/v1/admin/storage/backends", map[string]any{"name": "x", "region": "r", "bucket": "b", "access_key_id": "a"}); r.Status != 400 {
		t.Fatalf("missing secret: %d %s", r.Status, r.Raw)
	}
	if n := len(list(owner.mustOK("GET", "/api/v1/admin/storage/backends", nil, 200).Body, "items")); n != len(items) {
		t.Fatalf("failed create added a row: %d", n)
	}
}

// TestS3Backend needs an S3-compatible server; `make ci` starts SeaweedFS and sets TEST_S3_ENDPOINT.
func TestS3Backend(t *testing.T) {
	ep := os.Getenv("TEST_S3_ENDPOINT")
	if ep == "" {
		t.Skip("TEST_S3_ENDPOINT is not set")
	}
	owner, m := mkUser(t, "owner"), mkUser(t, "member")
	conv := owner.mkChannel("private_channel", m)
	const secret = "storage-very-secret-key-77"
	bucket := "tl-test-" + strconv.FormatInt(seq.Add(1), 10)
	if err := createBucket(ep, bucket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		owner.do("POST", "/api/v1/admin/storage/backends/"+storage.BuiltinLocalID.String()+"/activate", nil)
	})

	attach := func(data []byte, name string) string {
		up := upload(t, owner, name, "", data)
		if up.Status != 201 {
			t.Fatalf("upload: %d %s", up.Status, up.Raw)
		}
		fid := str(up.Body, "id")
		owner.mustOK("POST", "/api/v1/conversations/"+conv+"/messages", map[string]any{"client_msg_no": uniq("f"), "body": "f", "file_ids": []string{fid}}, 201)
		return fid
	}
	fetch := func(c *client, fid string) (int, []byte, string) {
		info := c.mustOK("GET", "/api/v1/files/"+fid, nil, 200)
		r := c.doReader("GET", str(info.Body, "download_url"), nil, "", nil)
		if r.Status == 302 {
			loc := r.Header.Get("Location")
			res, err := http.Get(loc)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			b, _ := io.ReadAll(res.Body)
			return res.StatusCode, b, loc
		}
		return r.Status, r.Raw, ""
	}

	oldData := []byte("stored on local disk before the switch")
	oldFile := attach(oldData, "old.txt")

	in := map[string]any{"name": "Seaweed", "endpoint": ep, "region": "us-east-1", "bucket": bucket, "prefix": "tl",
		"access_key_id": "any", "secret_access_key": secret, "force_path_style": true, "download_mode": "redirect"}
	cr := owner.mustOK("POST", "/api/v1/admin/storage/backends", in, 201)
	if bytes.Contains(cr.Raw, []byte(secret)) || cr.Body["active"] != false {
		t.Fatalf("create: %s", cr.Raw)
	}
	id := str(cr.Body, "id")
	var sealed []byte
	_ = testPool.QueryRow(context.Background(), `SELECT secrets FROM storage_backends WHERE id=$1`, id).Scan(&sealed)
	if len(sealed) == 0 || bytes.Contains(sealed, []byte(secret)) {
		t.Fatal("storage secret stored in plaintext")
	}
	owner.mustOK("POST", "/api/v1/admin/storage/backends/"+id+"/activate", nil, 200)

	newData := []byte("stored in the bucket after the switch")
	newFile := attach(newData, "new.txt")
	var backend string
	_ = testPool.QueryRow(context.Background(), `SELECT backend_id::text FROM files WHERE id=$1`, newFile).Scan(&backend)
	if backend != id {
		t.Fatalf("new file went to %s, want %s", backend, id)
	}
	// Old file still served from local disk; new file redirected to a presigned URL.
	if st, b, loc := fetch(m, oldFile); st != 200 || !bytes.Equal(b, oldData) || loc != "" {
		t.Fatalf("old file: %d %q %s", st, b, loc)
	}
	st, b, loc := fetch(m, newFile)
	if st != 200 || !bytes.Equal(b, newData) || !strings.HasPrefix(loc, ep) {
		t.Fatalf("new file: %d %q %s", st, b, loc)
	}
	// Stable URLs: an original still redirects, cacheable only while the presigned URL
	// lives; a thumbnail is streamed so the browser can keep it for a year.
	if r := m.do("GET", "/api/v1/files/"+newFile+"/inline", nil); r.Status != 302 || !strings.HasPrefix(r.Header.Get("Location"), ep) || r.Header.Get("Cache-Control") != "private, max-age=240" {
		t.Fatalf("stable inline on a redirecting store: %d %q %q", r.Status, r.Header.Get("Location"), r.Header.Get("Cache-Control"))
	}
	pic := attach(pngBytes(), "pic.png")
	for testSrv.jobs.RunOne(context.Background()) {
	}
	if r := m.do("GET", "/api/v1/files/"+pic+"/thumb", nil); r.Status != 200 || len(r.Raw) == 0 || r.Header.Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Fatalf("stable thumb on a redirecting store: %d %q", r.Status, r.Header.Get("Cache-Control"))
	}
	if csp := m.do("GET", "/api/v1/me", nil).Header.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' data: blob: "+ep) {
		t.Fatalf("CSP lacks bucket origin: %s", csp)
	}
	// The bucket location cannot move under stored files.
	in2 := map[string]any{"name": "Seaweed", "endpoint": ep, "region": "us-east-1", "bucket": bucket + "x", "prefix": "tl",
		"access_key_id": "any", "force_path_style": true}
	if r := owner.do("PATCH", "/api/v1/admin/storage/backends/"+id, in2); r.Status != 409 || errCode(r) != "BACKEND_IN_USE" {
		t.Fatalf("bucket change: %d %s", r.Status, r.Raw)
	}
	// Proxy mode streams through the app (secret omitted = kept).
	in2["bucket"], in2["download_mode"] = bucket, "proxy"
	owner.mustOK("PATCH", "/api/v1/admin/storage/backends/"+id, in2, 200)
	if st, b, loc := fetch(m, newFile); st != 200 || !bytes.Equal(b, newData) || loc != "" {
		t.Fatalf("proxy: %d %q %s", st, b, loc)
	}
	// Cannot delete while active or holding files.
	if r := owner.do("DELETE", "/api/v1/admin/storage/backends/"+id, nil); r.Status != 409 || errCode(r) != "BACKEND_IN_USE" {
		t.Fatalf("delete active: %d %s", r.Status, r.Raw)
	}
	owner.mustOK("POST", "/api/v1/admin/storage/backends/"+storage.BuiltinLocalID.String()+"/activate", nil, 200)
	if r := owner.do("DELETE", "/api/v1/admin/storage/backends/"+id, nil); r.Status != 409 {
		t.Fatalf("delete with files: %d %s", r.Status, r.Raw)
	}
	if st, b, _ := fetch(m, newFile); st != 200 || !bytes.Equal(b, newData) {
		t.Fatalf("bucket file after switching back: %d %q", st, b)
	}
}

// createBucket makes a bucket on the test S3 server with an unsigned request (SeaweedFS without identities allows it).
func createBucket(ep, bucket string) error {
	req, _ := http.NewRequest("PUT", ep+"/"+bucket, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode != 409 {
		return &net.AddrError{Err: "create bucket: " + res.Status, Addr: ep}
	}
	return nil
}

// When the active storage is down, uploads fail loudly instead of landing on local disk.
func TestUploadFailsWhenActiveStorageIsDown(t *testing.T) {
	u := mkUser(t, "member")
	id := newID()
	testSrv.stores.Put(storage.Backend{ID: id, Store: storage.Broken("s3", storage.ErrUnavailable)})
	testSrv.stores.SetActive(id)
	t.Cleanup(func() { testSrv.stores.SetActive(storage.BuiltinLocalID); testSrv.stores.Remove(id) })
	var before int
	_ = testPool.QueryRow(context.Background(), `SELECT count(*) FROM files`).Scan(&before)
	r := upload(t, u, "a.txt", "", []byte("hello"))
	if r.Status != 503 || errCode(r) != "STORAGE_UNAVAILABLE" {
		t.Fatalf("upload with storage down: %d %s", r.Status, r.Raw)
	}
	var after int
	_ = testPool.QueryRow(context.Background(), `SELECT count(*) FROM files`).Scan(&after)
	if after != before {
		t.Fatal("a file row was written although the storage is down")
	}
}
