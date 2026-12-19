package api

// Contract scenarios: runs packages/protocol/scenarios/*.json against the real
// server and database. The format is described in packages/protocol/scenarios/README.md.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const wsSchemaPath = "../../../packages/protocol/ws-events.schema.json"

var (
	serverFrameOnce   sync.Once
	serverFrameSchema *jsonschema.Schema
	serverFrameErr    error
)

// serverFrame compiles $defs/ServerFrame of ws-events.schema.json (with format checks).
func serverFrame() (*jsonschema.Schema, error) {
	serverFrameOnce.Do(func() {
		c := jsonschema.NewCompiler()
		c.AssertFormat()
		abs, err := filepath.Abs(wsSchemaPath)
		if err != nil {
			serverFrameErr = err
			return
		}
		serverFrameSchema, serverFrameErr = c.Compile(abs + "#/$defs/ServerFrame")
	})
	return serverFrameSchema, serverFrameErr
}

type scenario struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Actors      []string          `json:"actors"`
	Devices     map[string]string `json:"devices"`
	Steps       []map[string]any  `json:"steps"`
}

type wsDevice struct {
	conn   *websocket.Conn
	cancel context.CancelFunc
	mu     sync.Mutex
	frames []map[string]any
	bad    []string // frames that do not match ws-events.schema.json
}

type scenarioRun struct {
	t       *testing.T
	users   map[string]*client
	devices map[string]*client
	ws      map[string]*wsDevice
	saved   map[string]any
}

func TestContractScenarios(t *testing.T) {
	needDB(t)
	files, err := filepath.Glob("../../../packages/protocol/scenarios/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no scenarios found: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var sc scenario
		if err := json.Unmarshal(raw, &sc); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		t.Run(sc.Name, func(t *testing.T) { runScenario(t, &sc) })
	}
}

func runScenario(t *testing.T, sc *scenario) {
	r := &scenarioRun{t: t, users: map[string]*client{}, devices: map[string]*client{}, ws: map[string]*wsDevice{}, saved: map[string]any{}}
	defer func() {
		for name, d := range r.ws {
			d.close()
			checkFrames(t, name, d)
		}
	}()
	for _, a := range sc.Actors {
		u := mkUser(t, "member")
		r.users[a] = u
		r.saved[a] = u.id
	}
	names := make([]string, 0, len(sc.Devices))
	for d := range sc.Devices {
		names = append(names, d)
	}
	sort.Strings(names)
	for _, d := range names {
		u, ok := r.users[sc.Devices[d]]
		if !ok {
			t.Fatalf("device %s: unknown actor %q", d, sc.Devices[d])
		}
		r.devices[d] = u.bearer() // every device is its own session
	}
	for i, st := range sc.Steps {
		op, _ := st["op"].(string)
		if !t.Run(fmt.Sprintf("%02d-%s", i+1, op), func(t *testing.T) { r.t = t; r.step(op, st) }) {
			t.FailNow()
		}
	}
}

func (r *scenarioRun) dev(st map[string]any) *client {
	name, _ := st["device"].(string)
	if name == "" {
		name, _ = st["by"].(string)
	}
	c, ok := r.devices[name]
	if !ok {
		r.t.Fatalf("unknown device %q", name)
	}
	c.t = r.t
	return c
}

func (r *scenarioRun) step(op string, st map[string]any) {
	t := r.t
	switch op {
	case "create_conversation":
		ids := []string{}
		for _, m := range st["members"].([]any) {
			ids = append(ids, r.users[m.(string)].id)
		}
		res := r.dev(st).mustOK("POST", "/api/v1/conversations", map[string]any{"type": st["type"], "name": uniq("sc"), "user_ids": ids}, 201)
		r.save(st, str(res.Body, "conversation", "id"))
	case "connect":
		r.connect(st["device"].(string))
	case "disconnect":
		name := st["device"].(string)
		if d := r.ws[name]; d != nil {
			d.close()
			checkFrames(r.t, name, d)
			delete(r.ws, name)
		}
	case "send":
		body := map[string]any{"body": st["body"], "client_msg_no": st["client_msg_no"]}
		res := r.dev(st).do("POST", "/api/v1/conversations/"+r.str(st["conversation"])+"/messages", body)
		r.expectHTTP(res, st, 201)
		r.save(st, res.Body)
	case "forward":
		body := map[string]any{"conversation_id": r.str(st["conversation"]), "client_msg_no": st["client_msg_no"]}
		for _, k := range []string{"comment", "confirm_private"} {
			if v, ok := st[k]; ok {
				body[k] = v
			}
		}
		res := r.dev(st).do("POST", "/api/v1/messages/"+r.str(st["message"])+"/forward", body)
		r.expectHTTP(res, st, 201)
		r.save(st, res.Body)
	case "delete":
		res := r.dev(st).do("DELETE", "/api/v1/messages/"+r.str(st["message"]), nil)
		r.expectHTTP(res, st, 204)
	case "edit":
		res := r.dev(st).do("PATCH", "/api/v1/messages/"+r.str(st["message"]), map[string]any{"body": st["body"]})
		r.expectHTTP(res, st, 200)
	case "read":
		res := r.dev(st).do("POST", "/api/v1/conversations/"+r.str(st["conversation"])+"/read", map[string]any{"last_read_seq": st["last_read_seq"]})
		r.expectHTTP(res, st, 200)
	case "messages":
		q := url.Values{}
		if qm, ok := st["query"].(map[string]any); ok {
			for k, v := range qm {
				q.Set(k, r.str(v))
			}
		}
		res := r.dev(st).do("GET", "/api/v1/conversations/"+r.str(st["conversation"])+"/messages?"+q.Encode(), nil)
		r.expectHTTP(res, st, 200)
		exp, _ := st["expect"].(map[string]any)
		if want, ok := exp["seqs"]; ok {
			got := []any{}
			for _, it := range asList(res.Body["items"]) {
				got = append(got, lookup(it, "seq"))
			}
			if !jsonEq(got, want) {
				t.Fatalf("seqs: got %v, want %v", got, want)
			}
		}
		if want, ok := exp["has_more"]; ok && !jsonEq(res.Body["has_more"], want) {
			t.Fatalf("has_more: got %v, want %v", res.Body["has_more"], want)
		}
		r.save(st, res.Body)
	case "events":
		path := "/api/v1/conversations/" + r.str(st["conversation"]) + "/events?after_version=" + r.str(st["after_version"])
		res := r.dev(st).do("GET", path, nil)
		r.expectHTTP(res, st, 200)
		exp, _ := st["expect"].(map[string]any)
		if want, ok := exp["done"]; ok && !jsonEq(res.Body["done"], want) {
			t.Fatalf("done: got %v, want %v", res.Body["done"], want)
		}
		if m, ok := exp["match_any"].(map[string]any); ok {
			found := false
			for _, it := range asList(res.Body["items"]) {
				if r.matches(it, m) == "" {
					found = true
				}
			}
			if !found {
				t.Fatalf("no event item matches %v in %s", m, res.Raw)
			}
		}
	case "sync_conversations":
		r.syncConversations(st)
	case "expect_event":
		r.expectEvent(st, true)
	case "expect_no_event":
		r.expectEvent(st, false)
	case "age": // test-only: as if the messages had been sent `days` ago
		ids, _ := st["messages"].([]any)
		for _, id := range ids {
			if _, err := testPool.Exec(context.Background(), `UPDATE messages SET created_at = now() - make_interval(days => $2::int) WHERE id=$1`,
				r.str(id), int(st["days"].(float64))); err != nil {
				t.Fatal(err)
			}
		}
	case "retention_sweep": // the owner gives the conversation keep_days (effective at once), then the hourly sweep runs
		conv := r.str(st["conversation"])
		ctx := context.Background()
		if _, err := testPool.Exec(ctx, `INSERT INTO retention_policies (conversation_id, keep_days, effective_at) VALUES ($1,$2,now())
			ON CONFLICT (conversation_id) DO UPDATE SET keep_days=EXCLUDED.keep_days, inherit=false, effective_at=now()`, conv, int(st["keep_days"].(float64))); err != nil {
			t.Fatal(err)
		}
		if _, err := testSrv.RetentionSweep(ctx); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown op %q", op)
	}
}

func (r *scenarioRun) syncConversations(st map[string]any) {
	t := r.t
	cursor := r.str(st["cursor"])
	limit := "100"
	if l, ok := st["limit"]; ok {
		limit = r.str(l)
	}
	latest := map[string]any{} // conversation id → last item seen
	pages := 0
	var last map[string]any
	for {
		pages++
		if pages > 100 {
			t.Fatal("sync did not reach done=true in 100 pages")
		}
		res := r.dev(st).do("GET", "/api/v1/sync/conversations?cursor="+url.QueryEscape(cursor)+"&limit="+limit, nil)
		r.expectHTTP(res, st, 200)
		last = res.Body
		for _, it := range asList(res.Body["items"]) {
			latest[str(it, "conversation", "id")] = it
		}
		if res.Body["done"] == true {
			break
		}
		next := r.str(res.Body["next_cursor"])
		if next == cursor && len(asList(res.Body["items"])) > 0 {
			t.Fatalf("next_cursor did not advance (%s)", next)
		}
		cursor = next
	}
	exp, _ := st["expect"].(map[string]any)
	if inc, ok := exp["includes"].(map[string]any); ok {
		for k, m := range inc {
			it, ok := latest[r.str(k)]
			if !ok {
				t.Fatalf("sync did not return conversation %s", k)
			}
			if msg := r.matches(it, m.(map[string]any)); msg != "" {
				t.Fatalf("sync item %s: %s", k, msg)
			}
		}
	}
	for _, k := range asList(exp["excludes"]) {
		if _, ok := latest[r.str(k)]; ok {
			t.Fatalf("sync returned unchanged conversation %v", k)
		}
	}
	if mp, ok := exp["min_pages"].(float64); ok && float64(pages) < mp {
		t.Fatalf("got %d pages, want at least %v", pages, mp)
	}
	r.save(st, last)
}

func (r *scenarioRun) connect(name string) {
	t := r.t
	c := r.devices[name]
	ctx, cancel := context.WithCancel(context.Background())
	wsURL := "ws" + strings.TrimPrefix(testHTTP.URL, "http") + "/ws"
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	conn, _, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.token}}})
	if err != nil {
		cancel()
		t.Fatalf("connect %s: %v", name, err)
	}
	sch, err := serverFrame()
	if err != nil {
		cancel()
		t.Fatalf("ws-events.schema.json: %v", err)
	}
	d := &wsDevice{conn: conn, cancel: cancel}
	hello := make(chan map[string]any, 1)
	go func() {
		first := true
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var f map[string]any
			if json.Unmarshal(data, &f) != nil {
				continue
			}
			if inst, err := jsonschema.UnmarshalJSON(strings.NewReader(string(data))); err == nil {
				if err := sch.Validate(inst); err != nil {
					d.mu.Lock()
					d.bad = append(d.bad, fmt.Sprintf("%v: %v\n    frame: %.300s", f["type"], err, data))
					d.mu.Unlock()
				}
			}
			if first {
				first = false
				hello <- f
				continue
			}
			d.mu.Lock()
			d.frames = append(d.frames, f)
			d.mu.Unlock()
		}
	}()
	select {
	case f := <-hello:
		if f["type"] != "hello" || str(f, "data", "user_id") != c.id {
			t.Fatalf("first frame is not hello for %s: %v", name, f)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no hello for %s", name)
	}
	r.ws[name] = d
}

func checkFrames(t *testing.T, name string, d *wsDevice) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, b := range d.bad {
		t.Errorf("%s received a frame that does not match ws-events.schema.json: %s", name, b)
	}
	d.bad = nil
}

func (d *wsDevice) close() {
	_ = d.conn.Close(websocket.StatusNormalClosure, "")
	d.cancel()
}

func (r *scenarioRun) expectEvent(st map[string]any, want bool) {
	t := r.t
	name := st["device"].(string)
	d := r.ws[name]
	if d == nil {
		t.Fatalf("%s is not connected", name)
	}
	typ := st["type"].(string)
	m, _ := st["match"].(map[string]any)
	wait := 3 * time.Second
	if ms, ok := st["within_ms"].(float64); ok {
		wait = time.Duration(ms) * time.Millisecond
	}
	find := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		for i, f := range d.frames {
			if f["type"] == typ && (m == nil || r.matches(f, m) == "") {
				return i
			}
		}
		return -1
	}
	end := time.Now().Add(wait)
	for {
		if i := find(); i >= 0 {
			if !want {
				t.Fatalf("%s got an unexpected %s: %v", name, typ, d.frames[i])
			}
			d.mu.Lock()
			d.frames = append(d.frames[:i], d.frames[i+1:]...) // consumed
			d.mu.Unlock()
			return
		}
		if time.Now().After(end) {
			if want {
				d.mu.Lock()
				defer d.mu.Unlock()
				t.Fatalf("%s did not get %s matching %v; frames: %v", name, typ, m, d.frames)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *scenarioRun) expectHTTP(res resp, st map[string]any, def int) {
	t := r.t
	exp, _ := st["expect"].(map[string]any)
	want := def
	if s, ok := exp["status"].(float64); ok {
		want = int(s)
	}
	if res.Status != want {
		t.Fatalf("status %d, want %d: %s", res.Status, want, res.Raw)
	}
	if h, ok := exp["header"].(map[string]any); ok {
		for k, v := range h {
			if res.Header.Get(k) != r.str(v) {
				t.Fatalf("header %s = %q, want %q", k, res.Header.Get(k), v)
			}
		}
	}
	if m, ok := exp["match"].(map[string]any); ok {
		if msg := r.matches(res.Body, m); msg != "" {
			t.Fatal(msg)
		}
	}
}

func (r *scenarioRun) save(st map[string]any, v any) {
	if name, ok := st["save"].(string); ok {
		r.saved[name] = v
	}
}

// resolve turns "$name.path" into a saved value; anything else is returned as is.
func (r *scenarioRun) resolve(v any) any {
	s, ok := v.(string)
	if !ok || !strings.HasPrefix(s, "$") {
		return v
	}
	name, path, _ := strings.Cut(s[1:], ".")
	base, ok := r.saved[name]
	if !ok {
		r.t.Fatalf("nothing saved as %q", name)
	}
	if path == "" {
		return base
	}
	return lookup(base, path)
}

func (r *scenarioRun) str(v any) string {
	switch x := r.resolve(v).(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%d", int64(x))
	default:
		return fmt.Sprint(x)
	}
}

// matches returns "" when every dotted path in m has the expected value.
func (r *scenarioRun) matches(obj any, m map[string]any) string {
	for path, want := range m {
		want = r.resolve(want)
		if got := lookup(obj, path); !jsonEq(got, want) {
			return fmt.Sprintf("%s = %v, want %v", path, got, want)
		}
	}
	return ""
}

func lookup(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func asList(v any) []any { l, _ := v.([]any); return l }

func jsonEq(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
