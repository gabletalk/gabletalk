package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func init() {
	feedGETs["/api/v1/emoji"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/emoji"} }, memberFeed: true, want: 200}
	feedGETs["/api/v1/admin/emoji"] = feedRoute{paths: func(*privFixture) []string { return []string{"/api/v1/admin/emoji"} }, memberFeed: true}
	otherGETs["/api/v1/emoji/{name}/image"] = "workspace-wide images, no conversation content: TestCustomEmojiPermissions"
	otherMutations["POST /api/v1/admin/emoji"] = "workspace-wide emoji (admins only), no conversation content: TestCustomEmojiPermissions"
	otherMutations["DELETE /api/v1/admin/emoji/{name}"] = "workspace-wide emoji (admins only), no conversation content: TestCustomEmojiPermissions"
}

func emojiName() string { return strings.ToLower(uniq("emo")) }

func addEmoji(c *client, name, filename string, data []byte) resp {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("name", name)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	h.Set("Content-Type", "application/octet-stream")
	pw, _ := mw.CreatePart(h)
	_, _ = pw.Write(data)
	_ = mw.Close()
	return c.doReader("POST", "/api/v1/admin/emoji", &buf, mw.FormDataContentType(), nil)
}

func solidImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	return img
}

func encPNG(img image.Image) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func animatedGIF(w, h, frames int) []byte {
	g := &gif.GIF{}
	pal := color.Palette{color.Black, color.White}
	for i := 0; i < frames; i++ {
		f := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		f.SetColorIndex(i%w, 0, 1)
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, 5)
	}
	var b bytes.Buffer
	_ = gif.EncodeAll(&b, g)
	return b.Bytes()
}

// TestCustomEmojiMaliciousFiles: only real images get in, and what is stored is re-encoded.
func TestCustomEmojiMaliciousFiles(t *testing.T) {
	admin := mkUser(t, "admin")
	jpg := func() []byte {
		var b bytes.Buffer
		_ = jpeg.Encode(&b, solidImage(300, 200), nil)
		return b.Bytes()
	}()
	cases := []struct {
		name, file string
		data       []byte
		want       int
	}{
		{"svg with a script", "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script></svg>`), 400},
		{"html", "x.png", []byte("<!doctype html><html><script>alert(1)</script></html>"), 400},
		{"empty", "x.png", nil, 400},
		{"truncated png", "x.png", encPNG(solidImage(64, 64))[:60], 400},
		{"too many pixels", "x.png", encPNG(solidImage(5000, 1)), 400},
		{"too many frames", "x.gif", animatedGIF(4, 4, 301), 400},
		{"over 1 MiB", "x.png", append(encPNG(solidImage(8, 8)), make([]byte, 1<<20)...), 413},
		{"jpeg is fine", "x.jpg", jpg, 201},
	}
	for _, c := range cases {
		if r := addEmoji(admin, emojiName(), c.file, c.data); r.Status != c.want {
			t.Fatalf("%s: status %d want %d: %s", c.name, r.Status, c.want, r.Raw)
		}
	}
	reasons := map[string][]byte{"format": cases[0].data, "pixels": cases[4].data, "frames": cases[5].data}
	for want, data := range reasons {
		if r := addEmoji(admin, emojiName(), "x", data); str(r.Body, "error", "details", "reason") != want {
			t.Fatalf("reason %s: %s", want, r.Raw)
		}
	}

	// a PNG with a script appended: accepted, but the stored file is a fresh PNG without it
	poly := append(encPNG(solidImage(300, 150)), []byte("<script>alert(1)</script><?php system($_GET['c']); ?>")...)
	name := emojiName()
	r := addEmoji(admin, name, "poly.png", poly)
	if r.Status != 201 {
		t.Fatalf("polyglot: %d %s", r.Status, r.Raw)
	}
	img := admin.doReader("GET", str(r.Body, "emoji", "url"), nil, "", nil)
	if img.Status != 200 || img.Header.Get("Content-Type") != "image/png" || img.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(img.Header.Get("Content-Security-Policy"), "sandbox") || !strings.Contains(img.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("image response: %d %v", img.Status, img.Header)
	}
	if bytes.Contains(img.Raw, []byte("script")) || bytes.Contains(img.Raw, []byte("php")) || bytes.Equal(img.Raw, poly) {
		t.Fatal("the stored image still carries the appended payload")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Raw))
	if err != nil || format != "png" || cfg.Width != 128 || cfg.Height != 64 {
		t.Fatalf("stored image: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}

	// a small animated GIF stays animated (re-encoded frame by frame)
	name = emojiName()
	r = addEmoji(admin, name, "a.gif", animatedGIF(16, 16, 5))
	if r.Status != 201 {
		t.Fatalf("animated gif: %d %s", r.Status, r.Raw)
	}
	img = admin.doReader("GET", str(r.Body, "emoji", "url"), nil, "", nil)
	g, err := gif.DecodeAll(bytes.NewReader(img.Raw))
	if img.Header.Get("Content-Type") != "image/gif" || err != nil || len(g.Image) != 5 {
		t.Fatalf("animated gif stored as %s, err %v", img.Header.Get("Content-Type"), err)
	}
	// a large animated GIF keeps its first frame, as a PNG
	r = addEmoji(admin, emojiName(), "big.gif", animatedGIF(200, 200, 3))
	if r.Status != 201 || !strings.Contains(admin.doReader("GET", str(r.Body, "emoji", "url"), nil, "", nil).Header.Get("Content-Type"), "image/png") {
		t.Fatalf("large gif: %d %s", r.Status, r.Raw)
	}

	// names
	for _, bad := range []string{"", "Bad Name", "a:b", "emoji/../x", strings.Repeat("a", 33), "名字"} {
		if r := addEmoji(admin, bad, "x.png", encPNG(solidImage(8, 8))); r.Status != 400 {
			t.Fatalf("name %q: %d", bad, r.Status)
		}
	}
	if r := addEmoji(admin, ":"+name+":", "x.png", encPNG(solidImage(8, 8))); r.Status != 409 || str(r.Body, "error", "code") != "EMOJI_NAME_TAKEN" {
		t.Fatalf("duplicate (written as :name:): %d %s", r.Status, r.Raw)
	}
	var denied int
	_ = testPool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE action='emoji.create' AND result='denied'`).Scan(&denied)
	if denied < 5 {
		t.Fatalf("refused uploads are audited: %d", denied)
	}
}

// TestCustomEmojiPermissions: admins manage, everyone signed in (guests too) can use.
func TestCustomEmojiPermissions(t *testing.T) {
	owner := enableGuests(t)
	admin, member := mkUser(t, "admin"), mkUser(t, "member")
	guest := mkUser(t, "guest")
	name := emojiName()
	if r := addEmoji(member, name, "x.png", encPNG(solidImage(8, 8))); r.Status != 403 {
		t.Fatalf("member add: %d", r.Status)
	}
	if r := addEmoji(guest, name, "x.png", encPNG(solidImage(8, 8))); r.Status != 403 {
		t.Fatalf("guest add: %d", r.Status)
	}
	url := str(addEmoji(admin, name, "x.png", encPNG(solidImage(8, 8))).Body, "emoji", "url")
	for _, c := range []*client{member, guest, owner} {
		found := false
		for _, it := range list(c.mustOK("GET", "/api/v1/emoji", nil, 200).Body, "items") {
			if str(it, "name") == name && str(it, "url") == url {
				found = true
			}
		}
		if !found {
			t.Fatalf("emoji missing from the list")
		}
		if r := c.doReader("GET", url, nil, "", nil); r.Status != 200 {
			t.Fatalf("image: %d", r.Status)
		}
	}
	if r := (&client{t: t, http: &http.Client{}}).doReader("GET", url, nil, "", nil); r.Status != 401 {
		t.Fatalf("image without a session: %d", r.Status)
	}
	if r := member.do("GET", "/api/v1/admin/emoji", nil); r.Status != 403 {
		t.Fatalf("member admin list: %d", r.Status)
	}
	al := admin.mustOK("GET", "/api/v1/admin/emoji", nil, 200)
	for _, it := range list(al.Body, "items") {
		if str(it, "name") == name && str(it, "created_by", "id") != admin.id {
			t.Fatalf("admin list creator: %v", it)
		}
	}
	if r := member.do("DELETE", "/api/v1/admin/emoji/"+name, nil); r.Status != 403 {
		t.Fatalf("member delete: %d", r.Status)
	}
	admin.mustOK("DELETE", "/api/v1/admin/emoji/"+name, nil, 204)
	admin.mustOK("DELETE", "/api/v1/admin/emoji/"+name, nil, 404)
	if r := member.doReader("GET", url, nil, "", nil); r.Status != 404 {
		t.Fatalf("deleted image: %d", r.Status)
	}
	var n int
	_ = testPool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE action IN ('emoji.create','emoji.delete') AND target_id=$1 AND result='ok'`, name).Scan(&n)
	if n != 2 {
		t.Fatalf("audit entries: %d", n)
	}
}

// TestCustomEmojiReactions: :name: reactions work while the emoji exists; removing works after.
func TestCustomEmojiReactions(t *testing.T) {
	admin, a, b := mkUser(t, "admin"), mkUser(t, "member"), mkUser(t, "member")
	ch := a.mkChannel("public_channel", b)
	msg := str(a.send(ch, "ship it").Body, "message", "id")
	name := emojiName()
	ref := "%3A" + name + "%3A"
	if r := b.do("PUT", "/api/v1/messages/"+msg+"/reactions/"+ref, nil); r.Status != 400 {
		t.Fatalf("unknown custom emoji: %d", r.Status)
	}
	addEmoji(admin, name, "x.png", encPNG(solidImage(8, 8)))
	b.mustOK("PUT", "/api/v1/messages/"+msg+"/reactions/"+ref, nil, 204)
	got := a.mustOK("GET", "/api/v1/messages/"+msg, nil, 200)
	rx := list(got.Body["message"], "reactions")
	if len(rx) != 1 || str(rx[0], "emoji") != ":"+name+":" {
		t.Fatalf("reactions: %v", rx)
	}
	admin.mustOK("DELETE", "/api/v1/admin/emoji/"+name, nil, 204)
	if r := a.do("PUT", "/api/v1/messages/"+msg+"/reactions/"+ref, nil); r.Status != 400 {
		t.Fatalf("deleted custom emoji added: %d", r.Status)
	}
	if len(list(a.mustOK("GET", "/api/v1/messages/"+msg, nil, 200).Body["message"], "reactions")) != 1 {
		t.Fatal("existing reactions stay after the emoji is deleted")
	}
	b.mustOK("DELETE", "/api/v1/messages/"+msg+"/reactions/"+ref, nil, 204)
	for _, bad := range []string{"%3A%3A", "%3ABad%3A", "%3Aa%20b%3A"} {
		if r := b.do("PUT", "/api/v1/messages/"+msg+"/reactions/"+bad, nil); r.Status != 400 {
			t.Fatalf("reaction %s: %d", bad, r.Status)
		}
	}
}

// TestCustomEmojiEvents: every connection hears about added and deleted emoji.
func TestCustomEmojiEvents(t *testing.T) {
	admin, member := mkUser(t, "admin"), mkUser(t, "member")
	sch, err := serverFrame()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialWS(t, ctx, member.bearer().token)
	defer func() { _ = conn.CloseNow() }()
	readFrame(t, ctx, conn)
	name := emojiName()
	addEmoji(admin, name, "x.png", encPNG(solidImage(8, 8)))
	admin.mustOK("DELETE", "/api/v1/admin/emoji/"+name, nil, 204)
	var got []string
	for _, fr := range framesUntilPong(t, ctx, conn) {
		if fr["type"] != "emoji.changed" {
			continue
		}
		raw, _ := json.Marshal(fr)
		inst, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
		if err := sch.Validate(inst); err != nil {
			t.Fatalf("frame does not match the schema: %v\n%s", err, raw)
		}
		d, _ := fr["data"].(map[string]any)
		got = append(got, str(d, "op")+":"+str(d, "name")+":"+boolStr(d["url"] != nil))
	}
	if strings.Join(got, " ") != "add:"+name+":true remove:"+name+":false" {
		t.Fatalf("events: %v", got)
	}
}
