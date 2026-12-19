package api

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func fwdOf(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	meta, _ := m["meta"].(map[string]any)
	f, _ := meta["forward"].(map[string]any)
	if f == nil {
		t.Fatalf("no meta.forward: %v", m)
	}
	return f
}

func TestForward(t *testing.T) {
	a, b, c := mkUser(t, "member"), mkUser(t, "member"), mkUser(t, "member")
	pub := a.mkChannel("public_channel", b, c)
	priv := a.mkChannel("private_channel", b)
	secretFile := []byte("forwarded file body")
	up := upload(t, a, "plan.txt", "", secretFile)
	if up.Status != 201 {
		t.Fatalf("upload: %d %s", up.Status, up.Raw)
	}
	fid := str(up.Body, "id")
	orig := a.mustOK("POST", "/api/v1/conversations/"+priv+"/messages", map[string]any{"client_msg_no": uniq("c"),
		"body": "the plan for **Q3**", "file_ids": []string{fid}}, 201).Body["message"].(map[string]any)
	mid := str(orig, "id")
	fwd := func(who *client, msg, conv string, extra map[string]any) resp {
		body := map[string]any{"conversation_id": conv, "client_msg_no": uniq("fw")}
		for k, v := range extra {
			body[k] = v
		}
		return who.do("POST", "/api/v1/messages/"+msg+"/forward", body)
	}

	// private source: the forwarder confirms that the target's members will see it
	if r := fwd(a, mid, pub, nil); r.Status != 409 || errCode(r) != "FORWARD_CONFIRM_REQUIRED" {
		t.Fatalf("no confirm: %d %s", r.Status, r.Raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, c.bearer().token)
	defer func() { _ = conn.CloseNow() }()
	readFrame(t, ctx, conn) // hello

	r := fwd(a, mid, pub, map[string]any{"confirm_private": true, "comment": "fyi [@c](mention:user:" + c.id + ")"})
	if r.Status != 201 {
		t.Fatalf("forward: %d %s", r.Status, r.Raw)
	}
	fm := r.Body["message"].(map[string]any)
	f := fwdOf(t, fm)
	if f["message_id"] != mid || f["body"] != "the plan for **Q3**" || f["conversation_id"] != priv || f["conversation_type"] != "private_channel" ||
		f["conversation_name"] != nil || f["sender_id"] != a.id || f["deleted"] != false || str(fm, "body") != "fyi [@c](mention:user:"+c.id+")" {
		t.Fatalf("snapshot: %v", fm)
	}
	files := list(fm, "files")
	if len(files) != 1 || str(files[0], "id") == fid || str(files[0], "name") != "plan.txt" {
		t.Fatalf("copied files: %v", files)
	}
	copyID := str(files[0], "id")
	got := frameTypes(framesUntilPong(t, ctx, conn))
	if got["message.created"] == nil || got["notify:mention"] == nil {
		t.Fatalf("c was not told: %v", got)
	}

	// c is not in the private channel: sees the forward and its attachment, not the original
	if r := c.do("GET", "/api/v1/messages/"+mid, nil); r.Status != 404 {
		t.Fatalf("original readable by outsider: %d", r.Status)
	}
	if r := c.do("GET", "/api/v1/files/"+fid, nil); r.Status != 404 {
		t.Fatalf("original file readable by outsider: %d", r.Status)
	}
	info := c.mustOK("GET", "/api/v1/files/"+copyID, nil, 200)
	if dl := newClient(t).do("GET", str(info.Body, "download_url"), nil); dl.Status != 200 || !bytes.Equal(dl.Raw, secretFile) {
		t.Fatalf("copy download: %d", dl.Status)
	}
	// ... and cannot forward what it cannot read, nor post where it is not a member
	if r := fwd(c, mid, pub, map[string]any{"confirm_private": true}); r.Status != 404 {
		t.Fatalf("outsider forwarded: %d", r.Status)
	}
	other := b.mkChannel("public_channel")
	if r := fwd(c, str(fm, "id"), other, map[string]any{"confirm_private": true}); r.Status != 403 || errCode(r) != "NOT_A_MEMBER" {
		t.Fatalf("target not a member: %d %s", r.Status, r.Raw)
	}
	hidden := b.mkChannel("private_channel")
	if r := fwd(c, str(fm, "id"), hidden, map[string]any{"confirm_private": true}); r.Status != 404 {
		t.Fatalf("hidden target: %d", r.Status)
	}

	// within the same conversation no confirmation is needed; an empty comment is fine
	if r := fwd(b, mid, priv, nil); r.Status != 201 {
		t.Fatalf("same conversation: %d %s", r.Status, r.Raw)
	}
	// the snapshot does not follow edits
	a.mustOK("PATCH", "/api/v1/messages/"+mid, map[string]any{"body": "changed"}, 200)
	if again := c.mustOK("GET", "/api/v1/messages/"+str(fm, "id"), nil, 200).Body["message"].(map[string]any); fwdOf(t, again)["body"] != "the plan for **Q3**" {
		t.Fatalf("snapshot followed the edit: %v", again)
	}
	// the forwarder may empty the comment
	a.mustOK("PATCH", "/api/v1/messages/"+str(fm, "id"), map[string]any{"body": ""}, 200)

	// forwarding a forward passes on the original; still private content, so confirm
	dm := str(c.mustOK("POST", "/api/v1/conversations", map[string]any{"type": "dm", "user_id": b.id}, 201).Body, "conversation", "id")
	if r := fwd(c, str(fm, "id"), dm, nil); r.Status != 409 || errCode(r) != "FORWARD_CONFIRM_REQUIRED" {
		t.Fatalf("re-forward without confirm: %d %s", r.Status, r.Raw)
	}
	re := fwd(c, str(fm, "id"), dm, map[string]any{"confirm_private": true})
	if re.Status != 201 {
		t.Fatalf("re-forward: %d %s", re.Status, re.Raw)
	}
	rm := re.Body["message"].(map[string]any)
	if fwdOf(t, rm)["message_id"] != mid || len(list(rm, "files")) != 1 {
		t.Fatalf("re-forward snapshot: %v", rm)
	}

	// a public source needs no confirmation and carries the channel name
	pm := str(a.send(pub, "public news").Body, "message", "id")
	pr := fwd(b, pm, dm, nil)
	if pr.Status != 201 {
		t.Fatalf("public forward: %d %s", pr.Status, pr.Raw)
	}
	if fwdOf(t, pr.Body["message"].(map[string]any))["conversation_name"] == nil {
		t.Fatalf("public channel name missing: %s", pr.Raw)
	}

	// deleting the original clears every forward of it, and their attachments
	a.mustOK("DELETE", "/api/v1/messages/"+mid, nil, 204)
	updated := map[string]bool{}
	for _, fr := range framesUntilPong(t, ctx, conn) {
		if fr["type"] == "message.updated" {
			updated[str(fr, "data", "message", "id")] = true
		}
	}
	if !updated[str(fm, "id")] || !updated[str(rm, "id")] {
		t.Fatalf("forwards not updated live: %v", updated)
	}
	for _, id := range []string{str(fm, "id"), str(rm, "id")} {
		m := c.mustOK("GET", "/api/v1/messages/"+id, nil, 200).Body["message"].(map[string]any)
		ff := fwdOf(t, m)
		if ff["deleted"] != true || ff["body"] != nil || len(list(m, "files")) != 0 {
			t.Fatalf("forward after delete: %v", m)
		}
	}
	if r := fwd(c, str(fm, "id"), pub, map[string]any{"confirm_private": true}); r.Status != 409 || errCode(r) != "MESSAGE_DELETED" {
		t.Fatalf("forward of a deleted original: %d %s", r.Status, r.Raw)
	}

	// the workspace can turn forwarding off
	admin := mkUser(t, "admin")
	admin.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"allow_forwarding": false}, 200)
	defer admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"allow_forwarding": true})
	testSrv.invalidateWorkspace()
	if r := fwd(b, pm, dm, nil); r.Status != 403 || errCode(r) != "FORWARDING_DISABLED" {
		t.Fatalf("disabled: %d %s", r.Status, r.Raw)
	}
	if ws := b.mustOK("GET", "/api/v1/workspace", nil, 200).Body; ws["policies"].(map[string]any)["allow_forwarding"] != false {
		t.Fatalf("policy not exposed: %v", ws["policies"])
	}
}

// A forward's attachments share the stored object with the original: cleaning up one row
// must not delete the object while another row still uses it.
func TestForwardSharedFileCleanup(t *testing.T) {
	a, b := mkUser(t, "member"), mkUser(t, "member")
	from := a.mkChannel("public_channel", b)
	to := a.mkChannel("public_channel", b)
	data := []byte("shared object")
	up := upload(t, a, "shared.txt", "", data)
	fid := str(up.Body, "id")
	mid := str(a.mustOK("POST", "/api/v1/conversations/"+from+"/messages", map[string]any{"client_msg_no": uniq("c"), "body": "x", "file_ids": []string{fid}}, 201).Body, "message", "id")
	fm := a.mustOK("POST", "/api/v1/messages/"+mid+"/forward", map[string]any{"conversation_id": to, "client_msg_no": uniq("fw")}, 201).Body["message"].(map[string]any)
	// the forward goes; its copy row becomes unreferenced and old enough for cleanup
	a.mustOK("DELETE", "/api/v1/messages/"+str(fm, "id"), nil, 204)
	copyID := str(list(fm, "files")[0], "id")
	if _, err := testPool.Exec(context.Background(), `UPDATE files SET attached_at=now()-interval '2 hours' WHERE id=$1`, copyID); err != nil {
		t.Fatal(err)
	}
	testSrv.cleanup(context.Background())
	var st string
	_ = testPool.QueryRow(context.Background(), `SELECT status FROM files WHERE id=$1`, copyID).Scan(&st)
	if st != "deleted" {
		t.Fatalf("copy row not cleaned: %s", st)
	}
	info := b.mustOK("GET", "/api/v1/files/"+fid, nil, 200)
	if dl := newClient(t).do("GET", str(info.Body, "download_url"), nil); dl.Status != 200 || !bytes.Equal(dl.Raw, data) {
		t.Fatalf("original lost its object: %d", dl.Status)
	}
}
