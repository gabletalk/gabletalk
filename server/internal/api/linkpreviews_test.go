package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"server/internal/linkpreview"
)

// linkTestSetup points the preview fetcher at a local page server (standing in
// for a public site; every other local address stays blocked) and returns a
// function that waits until the worker has processed a message.
func linkTestSetup(t *testing.T, h http.Handler) (*httptest.Server, func(msgID string)) {
	t.Helper()
	srv := httptest.NewServer(h)
	allowed := netip.MustParseAddrPort(srv.Listener.Addr().String())
	old, oldDone := testSrv.links.fetcher, testSrv.links.done
	processed := make(chan uuid.UUID, 64)
	testSrv.links.fetcher = linkpreview.New(linkpreview.Options{AllowAddr: func(ap netip.AddrPort) bool { return ap == allowed }})
	testSrv.links.done = func(id uuid.UUID) { processed <- id }
	t.Cleanup(func() {
		testSrv.links.fetcher, testSrv.links.done = old, oldDone
		srv.Close()
	})
	wait := func(msgID string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case id := <-processed:
				if id.String() == msgID {
					return
				}
			case <-deadline:
				t.Fatalf("message %s was not processed", msgID)
			}
		}
	}
	return srv, wait
}

func previewsOf(m map[string]any) []any {
	meta, _ := m["meta"].(map[string]any)
	lp, _ := meta["link_previews"].([]any)
	return lp
}

func TestLinkPreviews(t *testing.T) {
	needDB(t)
	var hits atomic.Int32
	srv, wait := linkTestSetup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/a":
			_, _ = fmt.Fprint(w, `<html><head><title>Page A</title><meta property="og:description" content="About A"><meta property="og:site_name" content="Site"></head></html>`)
		case "/b":
			_, _ = fmt.Fprint(w, `<html><head><title>Page B</title></head></html>`)
		case "/internal-redirect":
			http.Redirect(w, r, "http://127.0.0.1:1/admin", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	a, b := mkUser(t, "member"), mkUser(t, "member")
	conv := a.mkChannel("private_channel", b)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, b.bearer().token)
	defer func() { _ = conn.CloseNow() }()
	readFrame(t, ctx, conn) // hello

	// send: the preview arrives as message.updated and is stored on the message
	m := a.send(conv, "look "+srv.URL+"/a and `"+srv.URL+"/b`").Body["message"].(map[string]any)
	id := str(m, "id")
	if len(previewsOf(m)) != 0 {
		t.Fatalf("preview in the send response: %v", m)
	}
	wait(id)
	got := a.mustOK("GET", "/api/v1/messages/"+id, nil, 200).Body["message"].(map[string]any)
	lp := previewsOf(got)
	if len(lp) != 1 || str(lp[0], "url") != srv.URL+"/a" || str(lp[0], "title") != "Page A" || str(lp[0], "description") != "About A" || str(lp[0], "site_name") != "Site" {
		t.Fatalf("previews: %v", got["meta"])
	}
	var updated map[string]any
	for updated == nil {
		f := readFrame(t, ctx, conn)
		if f["type"] == "message.updated" {
			updated = f["data"].(map[string]any)["message"].(map[string]any)
		}
	}
	if str(updated, "id") != id || len(previewsOf(updated)) != 1 {
		t.Fatalf("message.updated: %v", updated)
	}
	ev := b.mustOK("GET", "/api/v1/conversations/"+conv+"/events?after_version=0", nil, 200).Body
	if !strings.Contains(fmt.Sprint(ev), "link_previews") {
		t.Fatalf("events do not report link_previews: %v", ev)
	}

	// the same link again comes from the cache
	before := hits.Load()
	id2 := str(a.send(conv, srv.URL+"/a").Body, "message", "id")
	wait(id2)
	if hits.Load() != before || len(previewsOf(a.mustOK("GET", "/api/v1/messages/"+id2, nil, 200).Body["message"].(map[string]any))) != 1 {
		t.Fatalf("cache not used: hits %d -> %d", before, hits.Load())
	}

	// edit: a removed link loses its preview at once, a new one is fetched
	r := a.mustOK("PATCH", "/api/v1/messages/"+id, map[string]any{"body": "now " + srv.URL + "/b"}, 200)
	if len(previewsOf(r.Body["message"].(map[string]any))) != 0 {
		t.Fatalf("stale preview kept after edit: %v", r.Body)
	}
	wait(id)
	lp = previewsOf(a.mustOK("GET", "/api/v1/messages/"+id, nil, 200).Body["message"].(map[string]any))
	if len(lp) != 1 || str(lp[0], "title") != "Page B" {
		t.Fatalf("after edit: %v", lp)
	}

	// SSRF: a redirect to an internal address, and internal links, get no preview
	for _, body := range []string{srv.URL + "/internal-redirect", "http://127.0.0.1:" + fmt.Sprint(testHTTPPort()) + "/api/v1/me", "http://169.254.169.254/latest/meta-data/", srv.URL + "/missing"} {
		mid := str(a.send(conv, body).Body, "message", "id")
		wait(mid)
		if lp := previewsOf(a.mustOK("GET", "/api/v1/messages/"+mid, nil, 200).Body["message"].(map[string]any)); len(lp) != 0 {
			t.Fatalf("%s got a preview: %v", body, lp)
		}
	}

	// delete: the preview goes with the text
	a.mustOK("DELETE", "/api/v1/messages/"+id2, nil, 204)
	if lp := previewsOf(b.mustOK("GET", "/api/v1/messages/"+id2, nil, 200).Body["message"].(map[string]any)); len(lp) != 0 {
		t.Fatalf("deleted message keeps preview: %v", lp)
	}

	// turned off by an admin: new messages get none
	admin := mkUser(t, "admin")
	admin.mustOK("PATCH", "/api/v1/admin/settings", map[string]any{"link_previews": false}, 200)
	defer admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"link_previews": true})
	if st := admin.mustOK("GET", "/api/v1/admin/settings", nil, 200).Body; st["link_previews"] != false {
		t.Fatalf("setting: %v", st)
	}
	testSrv.invalidateWorkspace()
	before = hits.Load()
	mid := str(a.send(conv, srv.URL+"/b?off").Body, "message", "id")
	time.Sleep(300 * time.Millisecond)
	if hits.Load() != before || len(previewsOf(a.mustOK("GET", "/api/v1/messages/"+mid, nil, 200).Body["message"].(map[string]any))) != 0 {
		t.Fatalf("fetched while turned off")
	}
}

func testHTTPPort() int {
	ap := netip.MustParseAddrPort(testHTTP.Listener.Addr().String())
	return int(ap.Port())
}
