package api

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func init() {
	feedGETs["/api/v1/admin/retention"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/admin/retention"} }, memberFeed: true}
	otherMutations["PUT /api/v1/admin/retention"] = "workspace retention policy (owner only), no content: TestRetentionPolicyAPI"
	otherMutations["PUT /api/v1/admin/retention/conversations/{id}"] = "channel retention policy (owner only, metadata): deletes but never reveals content: TestRetentionPolicyAPI"
	otherMutations["DELETE /api/v1/admin/retention/conversations/{id}"] = "channel back on the workspace policy (owner only): TestRetentionPolicyAPI"
}

// backdate moves messages (by id) into the past, as if sent `age` ago.
func backdate(t *testing.T, age time.Duration, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := testPool.Exec(context.Background(), `UPDATE messages SET created_at = now() - $2::interval WHERE id=$1`,
			id, age.String()); err != nil {
			t.Fatal(err)
		}
	}
}

// applyNow skips the grace period of every pending retention change.
func applyNow(t *testing.T) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(), `UPDATE retention_policies SET effective_at = now() - interval '1 second' WHERE effective_at > now()`); err != nil {
		t.Fatal(err)
	}
}

func resetRetention(t *testing.T) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(), `DELETE FROM retention_policies`); err != nil {
		t.Fatal(err)
	}
}

func sweep(t *testing.T) RetentionStats {
	t.Helper()
	st, err := testSrv.RetentionSweep(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func dbCount(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func msgOf(r resp) map[string]any { return r.Body["message"].(map[string]any) }

func TestRetentionPolicyAPI(t *testing.T) {
	needDB(t)
	resetRetention(t)
	t.Cleanup(func() { resetRetention(t) })
	owner, admin, member := mkUser(t, "owner"), mkUser(t, "admin"), mkUser(t, "member")
	pub := member.mkChannel("public_channel")
	priv := member.mkChannel("private_channel")
	dm := str(member.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": admin.id}, 201).Body, "conversation", "id")

	// owner only
	if r := member.do("GET", "/api/v1/admin/retention", nil); r.Status != 403 {
		t.Fatalf("member get: %d", r.Status)
	}
	if r := admin.do("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 30, "confirm": true}); r.Status != 403 || errCode(r) != "OWNER_REQUIRED" {
		t.Fatalf("admin put: %d %s", r.Status, r.Raw)
	}
	g := owner.mustOK("GET", "/api/v1/admin/retention", nil, 200)
	if ws := g.Body["workspace"].(map[string]any); ws["keep_days"] != nil || num(g.Body, "grace_s") != 86400 {
		t.Fatalf("default: %s", g.Raw)
	}

	// validation
	for _, body := range []map[string]any{{}, {"keep_days": 0}, {"keep_days": 36501}, {"keep_days": 1.5}, {"keep_days": "30"}} {
		if r := owner.do("PUT", "/api/v1/admin/retention", body); r.Status != 400 {
			t.Errorf("%v: %d %s", body, r.Status, r.Raw)
		}
	}
	if r := owner.do("PUT", "/api/v1/admin/retention/conversations/"+dm, map[string]any{"keep_days": 30, "confirm": true}); r.Status != 400 || errCode(r) != "RETENTION_CHANNELS_ONLY" {
		t.Fatalf("dm override: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", "/api/v1/admin/retention/conversations/"+newID().String(), map[string]any{"keep_days": 30, "confirm": true}); r.Status != 404 {
		t.Fatalf("unknown conversation: %d", r.Status)
	}

	// shortening needs confirmation and says what it deletes; nothing changes without it
	old := member.send(pub, "an old one")
	backdate(t, 60*24*time.Hour, str(msgOf(old), "id"))
	r := owner.do("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 30})
	if r.Status != 409 || errCode(r) != "RETENTION_CONFIRM_REQUIRED" {
		t.Fatalf("no confirm: %d %s", r.Status, r.Raw)
	}
	det := r.Body["error"].(map[string]any)["details"].(map[string]any)
	if num(det, "messages") < 1 || num(det, "keep_days") != 30 || det["effective_at"] == nil {
		t.Fatalf("preview: %s", r.Raw)
	}
	if dbCount(t, `SELECT count(*) FROM retention_policies`) != 0 {
		t.Fatal("unconfirmed change was saved")
	}
	before := time.Now()
	pol := owner.mustOK("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 30, "confirm": true}, 200).Body["policy"].(map[string]any)
	eff, _ := time.Parse(time.RFC3339Nano, str(pol, "effective_at"))
	if pol["pending"] != true || num(pol, "keep_days") != 30 || eff.Before(before.Add(23*time.Hour)) || pol["previous"].(map[string]any)["keep_days"] != nil {
		t.Fatalf("pending policy: %v", pol)
	}
	// still forever until then; members are told what is coming
	if ws := member.mustOK("GET", "/api/v1/workspace", nil, 200); ws.Body["policies"].(map[string]any)["retention_days"] != nil {
		t.Fatalf("workspace before effective: %s", ws.Raw)
	}
	cr := member.mustOK("GET", "/api/v1/conversations/"+pub, nil, 200).Body["retention"].(map[string]any)
	if cr["keep_days"] != nil || cr["source"] != "workspace" || num(cr, "upcoming", "keep_days") != 30 {
		t.Fatalf("conversation retention: %v", cr)
	}
	// what applies now is still "forever", so 400 days also keeps less: it cannot skip the grace period
	if r := owner.do("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 400}); r.Status != 409 {
		t.Fatalf("change while pending: %d %s", r.Status, r.Raw)
	}
	owner.mustOK("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 400, "confirm": true}, 200)
	applyNow(t)
	// keeping longer applies at once
	pol = owner.mustOK("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 500}, 200).Body["policy"].(map[string]any)
	if pol["pending"] != false || num(pol, "keep_days") != 500 {
		t.Fatalf("lengthen: %v", pol)
	}
	if ws := member.mustOK("GET", "/api/v1/workspace", nil, 200); num(ws.Body, "policies", "retention_days") != 500 {
		t.Fatalf("workspace after: %s", ws.Raw)
	}

	// channel override: shorter needs confirm; the members' view says where it comes from
	if r := owner.do("PUT", "/api/v1/admin/retention/conversations/"+priv, map[string]any{"keep_days": 7}); r.Status != 409 {
		t.Fatalf("override without confirm: %d", r.Status)
	}
	pol = owner.mustOK("PUT", "/api/v1/admin/retention/conversations/"+priv, map[string]any{"keep_days": 7, "confirm": true}, 200).Body["policy"].(map[string]any)
	if pol["pending"] != true || pol["inherit"] != false || pol["previous"].(map[string]any)["inherit"] != true { // until then it follows the workspace
		t.Fatalf("override: %v", pol)
	}
	applyNow(t)
	cr = member.mustOK("GET", "/api/v1/conversations/"+priv, nil, 200).Body["retention"].(map[string]any)
	if num(cr, "keep_days") != 7 || cr["source"] != "conversation" || cr["upcoming"] != nil {
		t.Fatalf("override view: %v", cr)
	}
	// the owner sees the private channel's name only (metadata), never content
	g = owner.mustOK("GET", "/api/v1/admin/retention", nil, 200)
	if items := list(g.Body, "conversations"); len(items) != 1 || str(items[0], "conversation", "id") != priv {
		t.Fatalf("list: %s", g.Raw)
	}
	// back on the workspace policy (500 days keeps more than 7: no confirm, applies now)
	pol = owner.mustOK("DELETE", "/api/v1/admin/retention/conversations/"+priv, nil, 200).Body["policy"].(map[string]any)
	if pol["inherit"] != true || pol["pending"] != false {
		t.Fatalf("inherit: %v", pol)
	}
	if items := list(owner.mustOK("GET", "/api/v1/admin/retention", nil, 200).Body, "conversations"); len(items) != 0 {
		t.Fatalf("inherited channel still listed: %v", items)
	}
	// a channel that keeps forever, then goes back to a workspace policy that keeps less: confirm
	owner.mustOK("PUT", "/api/v1/admin/retention/conversations/"+pub, map[string]any{"keep_days": nil}, 200)
	if r := owner.do("DELETE", "/api/v1/admin/retention/conversations/"+pub, nil); r.Status != 409 {
		t.Fatalf("inherit shorter without confirm: %d %s", r.Status, r.Raw)
	}
	pol = owner.mustOK("DELETE", "/api/v1/admin/retention/conversations/"+pub+"?confirm=true", nil, 200).Body["policy"].(map[string]any)
	if pol["pending"] != true || pol["previous"].(map[string]any)["keep_days"] != nil || pol["previous"].(map[string]any)["inherit"] != false {
		t.Fatalf("inherit pending: %v", pol)
	}

	au := owner.mustOK("GET", "/api/v1/admin/audit?action=retention.update&limit=50", nil, 200)
	if n := len(list(au.Body, "items")); n < 6 {
		t.Fatalf("audit entries: %d", n)
	}
	if bytes.Contains(au.Raw, []byte("an old one")) {
		t.Fatal("audit contains message text")
	}
}

func TestRetentionSweep(t *testing.T) {
	needDB(t)
	resetRetention(t)
	t.Cleanup(func() { resetRetention(t) })
	owner, a, b := mkUser(t, "owner"), mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("private_channel", b)
	other := a.mkChannel("public_channel", b)
	const old = 40 * 24 * time.Hour
	secret := uniq("expiredsecret")

	// an old message with everything attached to it
	up := upload(t, a, "old.txt", "", []byte("old attachment"))
	fid := str(up.Body, "id")
	m1 := msgOf(a.mustOK("POST", "/api/v1/conversations/"+ch+"/messages", map[string]any{"client_msg_no": uniq("c"),
		"body": secret + " for [@b](mention:user:" + b.id + ")", "file_ids": []string{fid}}, 201))
	id1 := str(m1, "id")
	b.mustOK("PUT", "/api/v1/messages/"+id1+"/reactions/%F0%9F%91%8D", nil, 204)
	a.mustOK("PUT", "/api/v1/conversations/"+ch+"/pins/"+id1, nil, 204)
	b.mustOK("PUT", "/api/v1/me/saved/"+id1, nil, 200)
	fw := msgOf(b.mustOK("POST", "/api/v1/messages/"+id1+"/forward", map[string]any{"conversation_id": other, "client_msg_no": uniq("fw"),
		"confirm_private": true}, 201))
	// a thread whose replies are all old: goes completely
	root1 := str(msgOf(a.send(ch, secret+" root one")), "id")
	r1 := str(b.mustOK("POST", "/api/v1/threads/"+root1+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": secret + " reply"}, 201).Body["message"], "id")
	// a thread with a newer reply: its root is emptied, the old reply goes, the new one stays
	root2 := str(msgOf(a.send(ch, secret+" root two")), "id")
	r2old := str(b.mustOK("POST", "/api/v1/threads/"+root2+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": secret + " old reply"}, 201).Body["message"], "id")
	r2new := str(b.mustOK("POST", "/api/v1/threads/"+root2+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "recent reply"}, 201).Body["message"], "id")
	last := msgOf(a.send(ch, secret+" last old"))
	fresh := msgOf(a.send(ch, "fresh message"))
	otherOld := str(msgOf(a.send(other, "old but kept")), "id")
	backdate(t, old, id1, root1, r1, root2, r2old, str(last, "id"), otherOld)

	// only the channel has a policy; the workspace keeps forever
	owner.mustOK("PUT", "/api/v1/admin/retention/conversations/"+ch, map[string]any{"keep_days": 30, "confirm": true}, 200)
	if st := sweep(t); st.Messages != 0 {
		t.Fatalf("deleted during the grace period: %+v", st)
	}
	applyNow(t)
	st := sweep(t)
	if st.Messages != 5 || st.Emptied != 1 || st.Files != 2 || st.Conversations != 1 { // files: the attachment and the forward's copy
		t.Fatalf("stats: %+v", st)
	}

	// gone for good, with everything that pointed at them
	gone := []string{id1, root1, r1, r2old, str(last, "id")}
	if n := dbCount(t, `SELECT count(*) FROM messages WHERE id::text = ANY($1)`, gone); n != 0 {
		t.Fatalf("%d expired messages still stored", n)
	}
	for _, q := range []string{`SELECT count(*) FROM reactions WHERE message_id::text = ANY($1)`, `SELECT count(*) FROM mentions WHERE message_id::text = ANY($1)`,
		`SELECT count(*) FROM pins WHERE message_id::text = ANY($1)`, `SELECT count(*) FROM saved_messages WHERE message_id::text = ANY($1)`,
		`SELECT count(*) FROM message_files WHERE message_id::text = ANY($1)`, `SELECT count(*) FROM message_events WHERE message_id::text = ANY($1)`,
		`SELECT count(*) FROM threads WHERE root_message_id::text = ANY($1)`, `SELECT count(*) FROM thread_members WHERE root_message_id::text = ANY($1)`} {
		if n := dbCount(t, q, gone); n != 0 {
			t.Errorf("%s: %d left", q, n)
		}
	}
	if n := dbCount(t, `SELECT count(*) FROM files WHERE id=$1 AND status='deleted'`, fid); n != 1 {
		t.Error("attachment not deleted")
	}
	if r := a.do("GET", "/api/v1/files/"+fid, nil); r.Status != 404 {
		t.Errorf("attachment still served: %d", r.Status)
	}
	if n := dbCount(t, `SELECT count(*) FROM messages WHERE body LIKE '%' || $1 || '%'`, secret); n != 0 {
		t.Errorf("expired text still stored in %d rows", n)
	}

	// the floor: clients drop everything at or below it; the server returns nothing below it
	conv := a.mustOK("GET", "/api/v1/conversations/"+ch, nil, 200).Body["conversation"].(map[string]any)
	if num(conv, "retention_through_seq") != num(last, "seq") {
		t.Fatalf("floor %d, want %d", num(conv, "retention_through_seq"), num(last, "seq"))
	}
	h := a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages?limit=50", nil, 200)
	if items := list(h.Body, "items"); len(items) != 1 || str(items[0], "id") != str(fresh, "id") || num(h.Body, "stream", "retention_through_seq") != num(last, "seq") {
		t.Fatalf("history: %s", h.Raw)
	}
	if items := list(a.mustOK("GET", "/api/v1/conversations/"+ch+"/messages?around_seq=1&limit=50", nil, 200).Body, "items"); len(items) != 1 {
		t.Fatalf("around below the floor: %v", items)
	}
	ev := a.mustOK("GET", "/api/v1/conversations/"+ch+"/events?after_version=0", nil, 200)
	if bytes.Contains(ev.Raw, []byte(root2)) || bytes.Contains(ev.Raw, []byte(secret)) {
		t.Fatalf("events return messages below the floor: %s", ev.Raw)
	}
	if items := list(a.mustOK("GET", "/api/v1/search/messages?q="+secret, nil, 200).Body, "items"); len(items) != 0 {
		t.Fatalf("search finds expired messages: %v", items)
	}
	sync := b.mustOK("GET", "/api/v1/sync/conversations?cursor=0&limit=200", nil, 200)
	if bytes.Contains(sync.Raw, []byte(secret)) {
		t.Fatal("sync returns expired text")
	}

	// the emptied root keeps its thread reachable; the old reply is below the thread's floor
	rm := msgOf(a.mustOK("GET", "/api/v1/messages/"+root2, nil, 200))
	if rm["deleted_at"] == nil || str(rm, "body") != "" {
		t.Fatalf("root not emptied: %v", rm)
	}
	th := a.mustOK("GET", "/api/v1/threads/"+root2, nil, 200).Body["thread"].(map[string]any)
	if num(th, "reply_count") != 1 || num(th, "retention_through_seq") < 1 {
		t.Fatalf("thread state: %v", th)
	}
	if items := list(a.mustOK("GET", "/api/v1/threads/"+root2+"/messages", nil, 200).Body, "items"); len(items) != 1 || str(items[0], "id") != r2new {
		t.Fatalf("thread history: %v", items)
	}

	// the forward elsewhere lost its copy; the other channel (no policy) kept its old message
	f := msgOf(b.mustOK("GET", "/api/v1/messages/"+str(fw, "id"), nil, 200))
	if fwdOf(t, f)["deleted"] != true || strings.Contains(fmt.Sprint(f), secret) {
		t.Fatalf("forward snapshot: %v", f)
	}
	b.mustOK("GET", "/api/v1/messages/"+otherOld, nil, 200)

	// audited with counts only
	au := owner.mustOK("GET", "/api/v1/admin/audit?action=retention.purge&limit=50", nil, 200)
	found := false
	for _, it := range list(au.Body, "items") {
		if str(it, "target_id") == ch {
			found = true
		}
	}
	if !found || bytes.Contains(au.Raw, []byte(secret)) {
		t.Fatalf("purge audit: %s", au.Raw)
	}

	// idempotent
	if st := sweep(t); st.Messages+st.Emptied != 0 {
		t.Fatalf("second sweep: %+v", st)
	}
	// once the last reply expires, the emptied root and its thread go too
	backdate(t, old, r2new)
	if st := sweep(t); st.Messages != 2 {
		t.Fatalf("thread end: %+v", st)
	}
	if n := dbCount(t, `SELECT count(*) FROM messages WHERE id::text = ANY($1)`, []string{root2, r2new}); n != 0 {
		t.Fatal("emptied root or last reply left")
	}
	if n := dbCount(t, `SELECT count(*) FROM threads WHERE root_message_id=$1`, root2); n != 0 {
		t.Fatal("thread row left")
	}
	a.mustOK("GET", "/api/v1/messages/"+root2, nil, 404)
}

func TestRetentionWorkspacePolicy(t *testing.T) {
	needDB(t)
	resetRetention(t)
	t.Cleanup(func() { resetRetention(t) })
	owner, a, b := mkUser(t, "owner"), mkUser(t, "member"), mkUser(t, "member")
	dm := str(a.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": b.id}, 201).Body, "conversation", "id")
	keep := a.mkChannel("public_channel", b)
	dmOld := str(msgOf(a.send(dm, "old dm")), "id")
	keepOld := str(msgOf(a.send(keep, "old but this channel keeps forever")), "id")
	backdate(t, 3*24*time.Hour, dmOld, keepOld)

	owner.mustOK("PUT", "/api/v1/admin/retention", map[string]any{"keep_days": 2, "confirm": true}, 200)
	owner.mustOK("PUT", "/api/v1/admin/retention/conversations/"+keep, map[string]any{"keep_days": nil}, 200)
	applyNow(t)
	sweep(t)
	a.mustOK("GET", "/api/v1/messages/"+dmOld, nil, 404)
	a.mustOK("GET", "/api/v1/messages/"+keepOld, nil, 200)
	// unread counts never include removed messages
	if e := b.mustOK("GET", "/api/v1/conversations/"+dm, nil, 200); num(e.Body, "membership", "unread_count") != 0 {
		t.Fatalf("unread after purge: %s", e.Raw)
	}
}

// TestRetentionScale times one sweep over a channel with RETENTION_SCALE expired messages (with a
// reaction and a mention each), next to an equally large channel that keeps everything. It runs only
// when RETENTION_SCALE is set, e.g. RETENTION_SCALE=200000.
func TestRetentionScale(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("RETENTION_SCALE"))
	if n <= 0 {
		t.Skip("RETENTION_SCALE not set")
	}
	needDB(t)
	resetRetention(t)
	t.Cleanup(func() { resetRetention(t) })
	a, b := mkUser(t, "member"), mkUser(t, "member")
	expired, kept := a.mkChannel("public_channel", b), a.mkChannel("public_channel", b)
	ctx := context.Background()
	fill := func(conv string) {
		t.Helper()
		steps := []struct {
			q    string
			args []any
		}{
			{`INSERT INTO messages (id, conversation_id, stream_id, seq, sender_id, sender_kind, body, created_at)
			  SELECT gen_random_uuid(), $1, $1, g, $2, 'user', 'message number ' || g, now() - interval '400 days' + make_interval(secs => g)
			    FROM generate_series(1, $3::int) g`, []any{conv, a.id, n}},
			{`INSERT INTO reactions (message_id, user_id, emoji) SELECT id, $2, '👍' FROM messages WHERE stream_id=$1`, []any{conv, b.id}},
			{`INSERT INTO mentions (message_id, conversation_id, stream_id, seq, sender_id, user_id, kind)
			  SELECT id, $1, $1, seq, sender_id, $2, 'user' FROM messages WHERE stream_id=$1`, []any{conv, b.id}},
			{`UPDATE conversations SET last_seq=$2 WHERE id=$1`, []any{conv, n}},
		}
		for _, x := range steps {
			if _, err := testPool.Exec(ctx, x.q, x.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill(expired)
	fill(kept)
	if _, err := testPool.Exec(ctx, `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	if _, err := testPool.Exec(ctx, `INSERT INTO retention_policies (conversation_id, keep_days, effective_at) VALUES ($1, 30, now())`, expired); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	st := sweep(t)
	d := time.Since(t0)
	t.Logf("swept %d messages (+%d reactions, %d mentions) in %s: %.0f messages/s", st.Messages, n, n, d.Round(time.Millisecond), float64(st.Messages)/d.Seconds())
	if st.Messages != n {
		t.Fatalf("deleted %d, want %d", st.Messages, n)
	}
	if left := dbCount(t, `SELECT count(*) FROM messages WHERE stream_id=$1`, kept); left != n {
		t.Fatalf("the other channel lost messages: %d left", left)
	}
	t0 = time.Now()
	sweep(t)
	t.Logf("second sweep (nothing to do): %s", time.Since(t0).Round(time.Millisecond))
}
