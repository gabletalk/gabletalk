package api

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"server/internal/realtime"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"server/internal/auth"
	"server/internal/config"
	"server/internal/db"
	"server/internal/storage"
)

var (
	testSrv  *Server
	testHTTP *httptest.Server
	testPool *pgxpool.Pool
	seq      atomic.Int64
)

const testPassword = "Correct-Horse-9"

func TestMain(m *testing.M) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		fmt.Println("TEST_DATABASE_URL is not set: skipping integration tests (docker run -d -p 55432:5432 -e POSTGRES_PASSWORD=x postgres:16-alpine)")
		os.Exit(m.Run())
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url, 20)
	if err != nil {
		fmt.Println("cannot connect:", err)
		os.Exit(1)
	}
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	if err := db.Migrate(url); err != nil {
		fmt.Println("migrate:", err)
		os.Exit(1)
	}
	_ = EnsureWorkspace(ctx, pool, "Test Workspace")
	dir, _ := os.MkdirTemp("", "tl-files")
	store, _ := storage.NewLocal(dir)
	cfg := &config.Config{PublicURL: "http://localhost:5173", EncryptionKey: bytes.Repeat([]byte{7}, 32), SessionSecret: bytes.Repeat([]byte("s"), 32),
		CookieSecure: false, UploadMaxBytes: 5 << 20, LoginFailLimit: 10}
	testSrv = New(Options{Config: cfg, Pool: pool, Store: store, Version: "test"})
	if err := testSrv.LoadServices(ctx); err != nil {
		fmt.Println("load services:", err)
		os.Exit(1)
	}
	testPool = pool
	doc, err := loadSpec()
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	conf, err := newConformance(doc)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	testHTTP = httptest.NewServer(conf.wrap(testSrv.Handler()))
	code := m.Run()
	if conf.report() && code == 0 {
		code = 1
	}
	testHTTP.Close()
	pool.Close()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func needDB(t *testing.T) {
	t.Helper()
	if testSrv == nil {
		t.Skip("TEST_DATABASE_URL not set")
	}
}

type client struct {
	t     *testing.T
	http  *http.Client
	id    string
	email string
	role  string
	csrf  string
	token string // bearer token when logged in as mobile
}

func uniq(prefix string) string { return fmt.Sprintf("%s%d", prefix, seq.Add(1)) }

// mkUser creates a user directly in the database and logs in.
func mkUser(t *testing.T, role string) *client {
	t.Helper()
	needDB(t)
	email := uniq("u") + "@example.com"
	hash, _ := auth.HashPassword(testPassword)
	id := newID()
	err := pgx.BeginFunc(context.Background(), testPool, func(tx pgx.Tx) error {
		return createUserTx(context.Background(), tx, id, email, "User "+email, role, hash, false)
	})
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(t)
	c.id, c.email, c.role = id.String(), email, role
	c.login(email, testPassword)
	return c
}

func newClient(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type resp struct {
	Status int
	Body   map[string]any
	Header http.Header
	Raw    []byte
}

func (c *client) login(email, password string) resp {
	r := c.do("POST", "/api/v1/auth/login", map[string]any{"email": email, "password": password, "client": "web"})
	if r.Status == 200 {
		if tok, ok := r.Body["csrf_token"].(string); ok {
			c.csrf = tok
		}
	}
	return r
}

// bearer logs in as a mobile client (no cookies, no CSRF).
func (c *client) bearer() *client {
	r := c.do("POST", "/api/v1/auth/login", map[string]any{"email": c.email, "password": testPassword, "client": "mobile"})
	if r.Status != 200 {
		c.t.Fatalf("bearer login: %d %s", r.Status, r.Raw)
	}
	n := newClient(c.t)
	n.id, n.email, n.role = c.id, c.email, c.role
	n.token = r.Body["token"].(string)
	return n
}

func (c *client) do(method, path string, body any) resp {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	return c.doReader(method, path, rd, "application/json", nil)
}

func (c *client) doReader(method, path string, rd io.Reader, ctype string, hdr map[string]string) resp {
	req, _ := http.NewRequest(method, testHTTP.URL+path, rd)
	if rd != nil {
		req.Header.Set("Content-Type", ctype)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.csrf != "" && method != "GET" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Header: res.Header, Raw: raw}
	_ = json.Unmarshal(raw, &out.Body)
	return out
}

func (c *client) mustOK(method, path string, body any, want int) resp {
	c.t.Helper()
	r := c.do(method, path, body)
	if r.Status != want {
		c.t.Fatalf("%s %s: status %d want %d: %s", method, path, r.Status, want, r.Raw)
	}
	return r
}

func errCode(r resp) string {
	if e, ok := r.Body["error"].(map[string]any); ok {
		s, _ := e["code"].(string)
		return s
	}
	return ""
}

func str(m any, keys ...string) string {
	for _, k := range keys {
		mm, _ := m.(map[string]any)
		m = mm[k]
	}
	s, _ := m.(string)
	return s
}

func num(m any, keys ...string) int64 {
	for _, k := range keys {
		mm, _ := m.(map[string]any)
		m = mm[k]
	}
	f, _ := m.(float64)
	return int64(f)
}

func list(m any, key string) []any {
	mm, _ := m.(map[string]any)
	l, _ := mm[key].([]any)
	return l
}

// mkChannel creates a channel owned by c and adds the given users.
func (c *client) mkChannel(typ string, members ...*client) string {
	ids := []string{}
	for _, m := range members {
		ids = append(ids, m.id)
	}
	r := c.mustOK("POST", "/api/v1/conversations", map[string]any{"type": typ, "name": uniq("chan"), "user_ids": ids}, 201)
	return str(r.Body, "conversation", "id")
}

func (c *client) send(conv, body string) resp {
	c.t.Helper()
	return c.mustOK("POST", "/api/v1/conversations/"+conv+"/messages", map[string]any{"client_msg_no": uniq("cmn"), "body": body}, 201)
}

var b32Enc = base32.StdEncoding.WithPadding(base32.NoPadding)

func uuidMust(s string) uuid.UUID { return uuid.MustParse(s) }

func newTestConn(onClose func(code int)) *realtime.Conn {
	return realtime.NewConn("u", func(code int, _ string) { onClose(code) })
}
