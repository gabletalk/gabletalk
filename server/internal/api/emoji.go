package api

// Custom emoji.
//
// Rules:
//   - Only admins add or delete custom emoji; every signed-in user (guests too) can list them and
//     load their images. Adding and deleting are audited.
//   - Names are 1-32 characters of a-z, 0-9, "_" and "-", unique. In message text and reactions an
//     emoji is written ":name:".
//   - Uploads are PNG, JPEG, GIF or WebP, at most 1 MiB and 4096x4096 pixels. Nothing uploaded is
//     stored as is: static images are decoded, scaled down to fit 128x128 and encoded as PNG;
//     animated GIFs of at most 128x128 and 300 frames are decoded and encoded again frame by frame.
//     A larger animated GIF keeps only its first frame. SVG and anything else is refused. This drops metadata, trailing data and polyglot payloads.
//   - Images are served from PostgreSQL with a sandbox CSP and nosniff; the URL carries a hash of
//     the stored bytes, so clients can cache it for good.
//   - Deleting an emoji leaves reactions and message text that use it: clients show ":name:" as text.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/gif"
	_ "image/jpeg" // decoder for uploaded JPEG
	"image/png"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/image/draw"

	"server/internal/httpx"
	"server/internal/realtime"
)

const (
	emojiMaxUpload   = 1 << 20   // bytes accepted from the client
	emojiMaxStored   = 256 << 10 // bytes after re-encoding
	emojiMaxSourceWH = 4096      // decoded size limit (decompression bombs)
	emojiSize        = 128       // stored images fit in emojiSize x emojiSize
	emojiMaxFrames   = 300
	emojiMaxCount    = 1000 // per workspace (suggested value)
)

var emojiNameRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// customEmojiRef reports whether a reaction or text token has the ":name:" form, and returns the name.
func customEmojiRef(s string) (string, bool) {
	if len(s) < 3 || s[0] != ':' || s[len(s)-1] != ':' {
		return "", false
	}
	n := s[1 : len(s)-1]
	return n, emojiNameRe.MatchString(n)
}

func emojiURL(name, hash string) string {
	return "/api/v1/emoji/" + name + "/image?v=" + hash
}

// emojiExists is used by reactions: a custom emoji can be added only while it exists.
func (s *Server) emojiExists(r *http.Request, name string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM custom_emoji WHERE name=$1)`, name).Scan(&ok)
	return ok, err
}

// GET /emoji: everyone signed in.
func (s *Server) hListEmoji(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT name, hash FROM custom_emoji ORDER BY name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var name, hash string
		if err := rows.Scan(&name, &hash); err != nil {
			return err
		}
		items = append(items, map[string]any{"name": name, "url": emojiURL(name, hash)})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items})
	return nil
}

// GET /emoji/{name}/image: everyone signed in.
func (s *Server) hEmojiImage(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	name := urlParam(r, "name")
	if !emojiNameRe.MatchString(name) {
		return httpx.ErrNotFound
	}
	var ctype, hash string
	var data []byte
	if err := s.pool.QueryRow(r.Context(), `SELECT content_type, hash, data FROM custom_emoji WHERE name=$1`, name).Scan(&ctype, &hash, &data); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		return err
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Disposition", "inline")
	h.Set("ETag", `"`+hash+`"`)
	if r.URL.Query().Get("v") == hash {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	if r.Header.Get("If-None-Match") == `"`+hash+`"` {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	h.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(200)
	_, _ = w.Write(data)
	return nil
}

// GET /admin/emoji: the list with who added each one.
func (s *Server) hAdminListEmoji(w http.ResponseWriter, r *http.Request, _ *Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT e.name, e.hash, e.content_type, length(e.data), e.width, e.height, e.created_at, e.created_by, u.display_name
		FROM custom_emoji e LEFT JOIN users u ON u.id = e.created_by ORDER BY e.name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var name, hash, ctype string
		var size, wd, ht int
		var at time.Time
		var by, byName *string
		if err := rows.Scan(&name, &hash, &ctype, &size, &wd, &ht, &at, &by, &byName); err != nil {
			return err
		}
		var creator any
		if by != nil {
			creator = map[string]any{"id": *by, "display_name": byName}
		}
		items = append(items, map[string]any{"name": name, "url": emojiURL(name, hash), "content_type": ctype, "size_bytes": size,
			"width": wd, "height": ht, "created_at": at, "created_by": creator})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"items": items, "limit": emojiMaxCount})
	return nil
}

// POST /admin/emoji (multipart: name, file).
func (s *Server) hAdminCreateEmoji(w http.ResponseWriter, r *http.Request, p *Principal) error {
	r.Body = http.MaxBytesReader(w, r.Body, emojiMaxUpload+(64<<10))
	mr, err := r.MultipartReader()
	if err != nil {
		return httpx.Invalid("file", "multipart/form-data with name and file fields is required")
	}
	var name string
	var raw []byte
	gotFile := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return httpx.E(413, "FILE_TOO_LARGE", "emoji images can be at most 1 MiB")
			}
			return httpx.Invalid("file", "malformed multipart body")
		}
		switch part.FormName() {
		case "name":
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			name = strings.ToLower(strings.TrimSpace(string(b)))
		case "file":
			if gotFile {
				return httpx.Invalid("file", "only one file")
			}
			gotFile = true
			raw, err = io.ReadAll(io.LimitReader(part, emojiMaxUpload+1))
			if err != nil {
				var mbe *http.MaxBytesError
				if errors.As(err, &mbe) {
					return httpx.E(413, "FILE_TOO_LARGE", "emoji images can be at most 1 MiB")
				}
				return httpx.Invalid("file", "malformed multipart body")
			}
			if len(raw) > emojiMaxUpload {
				return httpx.E(413, "FILE_TOO_LARGE", "emoji images can be at most 1 MiB")
			}
		}
		_ = part.Close()
	}
	name = strings.Trim(name, ":")
	if !emojiNameRe.MatchString(name) {
		return httpx.Invalid("name", "name must be 1-32 characters: a-z, 0-9, _ and -")
	}
	if !gotFile || len(raw) == 0 {
		return httpx.Invalid("file", "an image file is required")
	}
	data, ctype, wd, ht, err := reencodeEmoji(raw)
	if err != nil {
		reason := "unreadable"
		var rej emojiReject
		if errors.As(err, &rej) {
			reason = rej.reason
		}
		s.auditReq(r, p, "emoji.create", "emoji", name, "denied", map[string]any{"reason": reason})
		return httpx.Invalid("file", err.Error()).With("reason", reason)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:8])
	err = s.tx(r.Context(), func(tx pgx.Tx) error {
		// serialize adds so the count check holds
		if _, err := tx.Exec(r.Context(), `LOCK TABLE custom_emoji IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM custom_emoji`).Scan(&n); err != nil {
			return err
		}
		if n >= emojiMaxCount {
			return httpx.E(409, "EMOJI_LIMIT_REACHED", "the workspace has reached the custom emoji limit")
		}
		_, err := tx.Exec(r.Context(), `INSERT INTO custom_emoji (name, content_type, data, hash, width, height, created_by) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			name, ctype, data, hash, wd, ht, p.UserID)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return httpx.E(409, "EMOJI_NAME_TAKEN", "an emoji with this name already exists")
		}
		return err
	})
	if err != nil {
		return err
	}
	s.auditReq(r, p, "emoji.create", "emoji", name, "ok", map[string]any{"content_type": ctype, "size_bytes": len(data)})
	url := emojiURL(name, hash)
	s.hub.SendAll(realtime.Encode("emoji.changed", map[string]any{"op": "add", "name": name, "url": url}))
	httpx.WriteJSON(w, 201, map[string]any{"emoji": map[string]any{"name": name, "url": url}})
	return nil
}

// DELETE /admin/emoji/{name}.
func (s *Server) hAdminDeleteEmoji(w http.ResponseWriter, r *http.Request, p *Principal) error {
	name := urlParam(r, "name")
	if !emojiNameRe.MatchString(name) {
		return httpx.ErrNotFound
	}
	ct, err := s.pool.Exec(r.Context(), `DELETE FROM custom_emoji WHERE name=$1`, name)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return httpx.ErrNotFound
	}
	s.auditReq(r, p, "emoji.delete", "emoji", name, "ok", nil)
	s.hub.SendAll(realtime.Encode("emoji.changed", map[string]any{"op": "remove", "name": name, "url": nil}))
	w.WriteHeader(204)
	return nil
}

// emojiReject is a refused upload: reason is a stable code (details.reason) clients translate.
type emojiReject struct{ reason, msg string }

func (e emojiReject) Error() string { return e.msg }

// reencodeEmoji checks an upload and returns freshly encoded bytes, or an emojiReject.
func reencodeEmoji(raw []byte) (data []byte, ctype string, w, h int, err error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, emojiReject{"format", "the file is not a PNG, JPEG, GIF or WebP image"}
	}
	switch format {
	case "png", "jpeg", "gif", "webp":
	default:
		return nil, "", 0, 0, emojiReject{"format", "the file is not a PNG, JPEG, GIF or WebP image"}
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > emojiMaxSourceWH || cfg.Height > emojiMaxSourceWH {
		return nil, "", 0, 0, emojiReject{"pixels", "the image can be at most 4096x4096 pixels"}
	}
	// Only small GIFs are decoded whole (each frame is then at most 64 KiB); a larger GIF keeps its
	// first frame, decoded below like any static image.
	if format == "gif" && cfg.Width <= emojiSize && cfg.Height <= emojiSize {
		g, err := gif.DecodeAll(bytes.NewReader(raw))
		if err != nil || len(g.Image) == 0 {
			return nil, "", 0, 0, emojiReject{"unreadable", "the GIF could not be read"}
		}
		if len(g.Image) > emojiMaxFrames {
			return nil, "", 0, 0, emojiReject{"frames", "animated GIFs can have at most 300 frames"}
		}
		if len(g.Image) > 1 {
			var buf bytes.Buffer
			out := &gif.GIF{Image: g.Image, Delay: g.Delay, Disposal: g.Disposal, LoopCount: g.LoopCount, BackgroundIndex: g.BackgroundIndex,
				Config: image.Config{ColorModel: g.Config.ColorModel, Width: cfg.Width, Height: cfg.Height}}
			if err := gif.EncodeAll(&buf, out); err != nil {
				return nil, "", 0, 0, emojiReject{"unreadable", "the GIF could not be read"}
			}
			if buf.Len() > emojiMaxStored {
				return nil, "", 0, 0, emojiReject{"too_large", "the animated GIF is too large; make it shorter"}
			}
			return buf.Bytes(), "image/gif", cfg.Width, cfg.Height, nil
		}
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, emojiReject{"unreadable", "the image could not be read"}
	}
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	if w > emojiSize || h > emojiSize {
		if w >= h {
			h, w = max(h*emojiSize/w, 1), emojiSize
		} else {
			w, h = max(w*emojiSize/h, 1), emojiSize
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, "", 0, 0, emojiReject{"unreadable", "the image could not be read"}
	}
	if buf.Len() > emojiMaxStored {
		return nil, "", 0, 0, emojiReject{"too_large", "the image is too large"}
	}
	return buf.Bytes(), "image/png", w, h, nil
}
