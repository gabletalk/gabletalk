package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decoder for uploaded WebP images

	"server/internal/auth"
	"server/internal/httpx"
	"server/internal/storage"
)

const (
	urlTTL      = 5 * time.Minute
	thumbMaxDim = 512
)

func (s *Server) sign(id uuid.UUID, variant, disposition string, exp int64) string {
	return base64.RawURLEncoding.EncodeToString(auth.Sign(s.fileKey, id.String()+"|"+variant+"|"+strconv.FormatInt(exp, 10)+"|"+disposition))
}

// signedURL builds a short-lived content URL (relative, same origin).
func (s *Server) signedURL(id uuid.UUID, variant, disposition string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	path := "/files/" + id.String() + "/content"
	if variant == "thumb" {
		path = "/files/" + id.String() + "/thumb"
	}
	return path + "?exp=" + strconv.FormatInt(exp, 10) + "&disposition=" + disposition + "&sig=" + s.sign(id, variant, disposition, exp)
}

func (s *Server) logoURL(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	u := s.signedURL(*id, "content", "inline", time.Hour)
	return &u
}

type fileRow struct {
	ID         uuid.UUID
	Uploader   *uuid.UUID
	Key        string
	ThumbKey   *string
	Name, Mime string
	Size       int64
	W, H       *int
	Status     string
	Purpose    string
	ConvID     *uuid.UUID
	BackendID  uuid.UUID
}

const fileCols = `id, uploader_id, storage_key, thumb_key, name, mime, size_bytes, width, height, status, purpose, conversation_id, backend_id`

func (f *fileRow) dest() []any {
	return []any{&f.ID, &f.Uploader, &f.Key, &f.ThumbKey, &f.Name, &f.Mime, &f.Size, &f.W, &f.H, &f.Status, &f.Purpose, &f.ConvID, &f.BackendID}
}

func (s *Server) getFile(ctx context.Context, id uuid.UUID) (*fileRow, error) {
	f := &fileRow{}
	err := s.pool.QueryRow(ctx, `SELECT `+fileCols+` FROM files WHERE id=$1 AND status <> 'deleted'`, id).Scan(f.dest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	return f, err
}

func safeInline(m string) bool {
	switch {
	case m == "image/png", m == "image/jpeg", m == "image/gif", m == "image/webp", m == "application/pdf", m == "text/plain":
		return true
	case strings.HasPrefix(m, "video/"), strings.HasPrefix(m, "audio/"):
		return true
	}
	return false
}

func detectMime(peek []byte, name string) string {
	m := http.DetectContentType(peek)
	if i := strings.Index(m, ";"); i >= 0 {
		m = m[:i]
	}
	if m == "application/octet-stream" || m == "text/plain" {
		if byExt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); byExt != "" {
			if i := strings.Index(byExt, ";"); i >= 0 {
				byExt = byExt[:i]
			}
			// extension may refine a generic type but must not turn text into an image
			if m != "text/plain" || !strings.HasPrefix(byExt, "image/") {
				return byExt
			}
		}
	}
	return m
}

func cleanFilename(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, n)
	if n == "." || n == "/" || n == "" {
		n = "file"
	}
	if len(n) > 255 {
		n = n[len(n)-255:]
	}
	return n
}

func (s *Server) hUpload(w http.ResponseWriter, r *http.Request, p *Principal) error {
	if err := s.limitHit(w, "upload:"+p.UserID.String(), 120, time.Minute); err != nil {
		return err
	}
	return s.idempotent(w, r, p, nil, func() (int, any, error) {
		out, err := s.upload(w, r, p)
		return 201, out, err
	})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, p *Principal) (map[string]any, error) {
	st := s.Settings(r.Context())
	max := s.maxUpload(st)
	r.Body = http.MaxBytesReader(w, r.Body, max+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, httpx.Invalid("file", "multipart/form-data with a file field is required")
	}
	purpose := "attachment"
	// Uploads go to the active backend; there is no silent fallback to local disk.
	be := s.stores.Active()
	store := be.Store
	var rec struct {
		id, name, mime, key string
		size                int64
		sum                 []byte
		w, h                *int
	}
	got := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return nil, httpx.E(413, "FILE_TOO_LARGE", "file is too large")
			}
			return nil, httpx.Invalid("file", "malformed multipart body")
		}
		switch part.FormName() {
		case "purpose":
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			purpose = strings.TrimSpace(string(b))
		case "file":
			if got {
				return nil, httpx.Invalid("file", "only one file per upload")
			}
			got = true
			id := newID()
			rec.id, rec.name = id.String(), cleanFilename(part.FileName())
			rec.key = rec.id[:2] + "/" + rec.id
			br := bufio.NewReaderSize(part, 4096)
			peek, _ := br.Peek(512)
			rec.mime = detectMime(peek, rec.name)
			h := sha256.New()
			lr := io.LimitReader(io.TeeReader(br, h), max+1)
			n, err := store.Put(r.Context(), rec.key, lr)
			if err != nil {
				_ = store.Delete(r.Context(), rec.key)
				var mbe *http.MaxBytesError
				if errors.As(err, &mbe) {
					return nil, httpx.E(413, "FILE_TOO_LARGE", "file is too large")
				}
				slog.Error("storage put failed", "backend", be.ID, "err", err)
				return nil, httpx.E(503, "STORAGE_UNAVAILABLE", "file storage is unavailable")
			}
			if n > max {
				_ = store.Delete(r.Context(), rec.key)
				return nil, httpx.E(413, "FILE_TOO_LARGE", "file is too large")
			}
			rec.size, rec.sum = n, h.Sum(nil)
		}
	}
	if !got {
		return nil, httpx.Invalid("file", "file is required")
	}
	fail := func(e error) (map[string]any, error) {
		_ = store.Delete(r.Context(), rec.key)
		return nil, e
	}
	if purpose != "attachment" && purpose != "avatar" && purpose != "logo" {
		return fail(httpx.Invalid("purpose", "purpose must be attachment, avatar or logo"))
	}
	if purpose == "logo" && !p.IsAdmin() {
		return fail(httpx.ErrForbidden)
	}
	isImage := strings.HasPrefix(rec.mime, "image/") && rec.mime != "image/svg+xml"
	if purpose != "attachment" && !isImage {
		return fail(httpx.Invalid("file", "avatars and logos must be images"))
	}
	if isImage {
		if o, err := store.Open(r.Context(), rec.key); err == nil {
			if cfg, _, err := image.DecodeConfig(o); err == nil {
				rec.w, rec.h = &cfg.Width, &cfg.Height
			}
			_ = o.Close()
		}
	}
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO files (id, uploader_id, driver, storage_key, name, mime, size_bytes, sha256, width, height, status, purpose, backend_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',$11,$12)`, rec.id, p.UserID, store.Driver(), rec.key, rec.name, rec.mime, rec.size, rec.sum, rec.w, rec.h, purpose, be.ID); err != nil {
		return fail(err)
	}
	if isImage && rec.w != nil {
		if err := s.jobs.Enqueue(r.Context(), "thumbnail", map[string]string{"file_id": rec.id}); err != nil {
			slog.Warn("enqueue thumbnail failed", "err", err)
		}
	}
	return map[string]any{"id": rec.id, "name": rec.name, "mime": rec.mime, "size_bytes": rec.size, "purpose": purpose, "status": "pending"}, nil
}

// canAccessFile decides whether p may read file f.
func (s *Server) canAccessFile(ctx context.Context, f *fileRow, p *Principal) bool {
	if f.Status == "pending" {
		return f.Uploader != nil && *f.Uploader == p.UserID
	}
	if f.Purpose != "attachment" {
		return true
	}
	if f.ConvID == nil {
		return false
	}
	if _, _, ok := s.canReadConv(ctx, *f.ConvID, p.UserID); !ok {
		return false
	}
	// only while a message still shows it: deleting the message hides the file at once,
	// not when the cleanup job gets to it
	var shown bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM message_files mf JOIN messages m ON m.id=mf.message_id
		WHERE mf.file_id=$1 AND m.deleted_at IS NULL)`, f.ID).Scan(&shown)
	return err == nil && shown
}

func (s *Server) hGetFile(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	f, err := s.getFile(r.Context(), id)
	if err != nil {
		return err
	}
	if !s.canAccessFile(r.Context(), f, p) {
		return httpx.ErrNotFound
	}
	out := map[string]any{"id": f.ID, "name": f.Name, "mime": f.Mime, "size_bytes": f.Size, "width": f.W, "height": f.H,
		"download_url": s.signedURL(f.ID, "content", "attachment", urlTTL), "thumb_url": nil, "url_expires_at": ts(time.Now().Add(urlTTL))}
	if f.ThumbKey != nil {
		out["thumb_url"] = s.signedURL(f.ID, "thumb", "inline", urlTTL)
	}
	httpx.WriteJSON(w, 200, out)
	return nil
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, thumb bool) {
	fail := func(e *httpx.Error) { httpx.WriteError(w, e, requestID(r)) }
	id, err := uuid.Parse(urlParam(r, "id"))
	if err != nil {
		fail(httpx.ErrNotFound)
		return
	}
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	disp := q.Get("disposition")
	if disp == "" {
		disp = "attachment"
	}
	variant := "content"
	if thumb {
		variant = "thumb"
	}
	want := s.sign(id, variant, disp, exp)
	if err != nil || (disp != "inline" && disp != "attachment") || !auth.SafeEqual([]byte(want), []byte(q.Get("sig"))) || time.Now().Unix() > exp {
		fail(httpx.E(403, "FORBIDDEN", "invalid or expired link"))
		return
	}
	f, err := s.getFile(r.Context(), id)
	if err != nil {
		fail(httpx.ErrNotFound)
		return
	}
	s.sendFile(w, r, f, thumb, disp, false)
}

// sendFile writes a file's bytes (or its thumbnail) once access has been checked. stable: the
// URL is the same on every request (the /api/v1 routes checked against the session), so the
// response may be cached privately for a year, since a file's bytes never change. A thumbnail is
// then always streamed, even from an object store that would redirect, because a redirect to a
// short-lived presigned URL cannot be cached that long; an original still redirects.
func (s *Server) sendFile(w http.ResponseWriter, r *http.Request, f *fileRow, thumb bool, disp string, stable bool) {
	fail := func(e *httpx.Error) { httpx.WriteError(w, e, requestID(r)) }
	key, ctype := f.Key, f.Mime
	if thumb {
		if f.ThumbKey == nil {
			fail(httpx.ErrNotFound)
			return
		}
		key, ctype = *f.ThumbKey, "image/jpeg"
		if strings.HasSuffix(key, ".png") {
			ctype = "image/png"
		}
	}
	if disp == "inline" && !safeInline(ctype) {
		disp = "attachment"
	}
	cd := mime.FormatMediaType(disp, map[string]string{"filename": f.Name})
	be := s.stores.Get(f.BackendID)
	if p, ok := be.Store.(storage.Presigner); ok && be.Redirect && (!stable || !thumb) {
		// The signature above already proved access; hand the browser a short-lived bucket URL.
		u, err := p.PresignGet(r.Context(), key, ctype, cd, urlTTL)
		if err != nil {
			fail(httpx.E(503, "STORAGE_UNAVAILABLE", "file storage is unavailable"))
			return
		}
		if stable {
			// the presigned URL expires: the redirect may be reused only well before that
			w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(int((urlTTL-time.Minute)/time.Second)))
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("Location", u)
		w.WriteHeader(http.StatusFound)
		return
	}
	o, err := be.Store.Open(r.Context(), key)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			fail(httpx.ErrNotFound)
		} else {
			fail(httpx.E(503, "STORAGE_UNAVAILABLE", "file storage is unavailable"))
		}
		return
	}
	defer func() { _ = o.Close() }()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	if stable {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
		variant := "content"
		if thumb {
			variant = "thumb"
		}
		h.Set("ETag", `"`+f.ID.String()+"-"+variant+`"`) // lets a reload answer 304
	} else {
		h.Set("Cache-Control", "private, max-age=300")
	}
	h.Set("Content-Disposition", cd)
	http.ServeContent(w, r, "", f.createdAtOrZero(), o) // handles Range, If-Range and If-None-Match
}

// GET /api/v1/files/{id}/thumb and /api/v1/files/{id}/inline: the bytes behind the signed URLs,
// checked against the caller's session or token instead, at a URL that never changes so clients
// can cache them. inline: shown in the page (images, PDF, text); anything else is sent
// as an attachment.
func (s *Server) hFileThumbStable(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.serveStable(w, r, p, true)
}

func (s *Server) hFileInlineStable(w http.ResponseWriter, r *http.Request, p *Principal) error {
	return s.serveStable(w, r, p, false)
}

func (s *Server) serveStable(w http.ResponseWriter, r *http.Request, p *Principal, thumb bool) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	f, err := s.getFile(r.Context(), id)
	if err != nil {
		return err
	}
	if !s.canAccessFile(r.Context(), f, p) {
		return httpx.ErrNotFound
	}
	s.sendFile(w, r, f, thumb, "inline", true)
	return nil
}

func (f *fileRow) createdAtOrZero() time.Time { return time.Time{} }

func (s *Server) hFileContent(w http.ResponseWriter, r *http.Request) { s.serveFile(w, r, false) }
func (s *Server) hFileThumb(w http.ResponseWriter, r *http.Request)   { s.serveFile(w, r, true) }

func (s *Server) hConvFiles(w http.ResponseWriter, r *http.Request, p *Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.access(r.Context(), s.pool, id, p); err != nil {
		return err
	}
	limit, err := queryLimit(r, 50, 100)
	if err != nil {
		return err
	}
	args := []any{id}
	add := func(v any) string { args = append(args, v); return "$" + itoa(len(args)) }
	where := `f.conversation_id=$1 AND f.status='attached' AND f.purpose='attachment'`
	if mp := r.URL.Query().Get("mime_prefix"); mp != "" {
		where += ` AND f.mime LIKE ` + add(likeEscape(mp)+"%")
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		var cc struct {
			T time.Time `json:"t"`
			I string    `json:"i"`
		}
		if err := decCursor(c, &cc); err != nil {
			return err
		}
		where += ` AND (f.created_at, f.id::text) < (` + add(cc.T) + `,` + add(cc.I) + `)`
	}
	rows, err := s.pool.Query(r.Context(), `SELECT f.id, f.name, f.mime, f.size_bytes, f.width, f.height, (f.thumb_key IS NOT NULL), mf.message_id, f.created_at
		FROM files f JOIN message_files mf ON mf.file_id=f.id JOIN messages m ON m.id=mf.message_id AND m.deleted_at IS NULL
		WHERE `+where+` ORDER BY f.created_at DESC, f.id::text DESC LIMIT `+add(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []map[string]any
	var times []time.Time
	var ids []string
	for rows.Next() {
		var fid, mid uuid.UUID
		var name, mm string
		var size int64
		var wd, ht *int
		var thumb bool
		var at time.Time
		if err := rows.Scan(&fid, &name, &mm, &size, &wd, &ht, &thumb, &mid, &at); err != nil {
			return err
		}
		items = append(items, map[string]any{"id": fid, "name": name, "mime": mm, "size_bytes": size, "width": wd, "height": ht, "has_thumb": thumb, "message_id": mid})
		times, ids = append(times, at), append(ids, fid.String())
	}
	if items == nil {
		items = []map[string]any{}
	}
	more := len(items) > limit
	var next *string
	if more {
		items = items[:limit]
		c := encCursor(map[string]any{"t": times[limit-1], "i": ids[limit-1]})
		next = &c
	}
	httpx.WriteJSON(w, 200, page(items, next, more))
	return nil
}

// ---- jobs: thumbnails and cleanup

func (s *Server) thumbnailJob(ctx context.Context, payload json.RawMessage) error {
	var in struct {
		FileID uuid.UUID `json:"file_id"`
	}
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil // malformed payloads can never succeed
	}
	f := &fileRow{}
	if err := s.pool.QueryRow(ctx, `SELECT `+fileCols+` FROM files WHERE id=$1 AND status<>'deleted'`, in.FileID).Scan(f.dest()...); err != nil {
		return nil
	}
	store := s.stores.Get(f.BackendID).Store
	o, err := store.Open(ctx, f.Key)
	if err != nil {
		return err
	}
	defer func() { _ = o.Close() }()
	src, _, err := image.Decode(o)
	if err != nil {
		return nil // not decodable: no thumbnail, not an error
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > thumbMaxDim || h > thumbMaxDim {
		if w >= h {
			h, w = max(h*thumbMaxDim/w, 1), thumbMaxDim
		} else {
			w, h = max(w*thumbMaxDim/h, 1), thumbMaxDim
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var buf bytes.Buffer
	key := f.Key + "_thumb.jpg"
	if f.Mime == "image/png" || f.Mime == "image/gif" {
		key = f.Key + "_thumb.png"
		err = png.Encode(&buf, dst)
	} else {
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82})
	}
	if err != nil {
		return nil
	}
	if _, err := store.Put(ctx, key, &buf); err != nil {
		return err
	}
	// forwarded copies made before the thumbnail existed share the same object
	_, err = s.pool.Exec(ctx, `UPDATE files SET thumb_key=$2 WHERE id=$1 OR (backend_id=$3 AND storage_key=$4 AND thumb_key IS NULL)`, f.ID, key, f.BackendID, f.Key)
	return err
}

var _ = gif.Decode

// cleanup removes expired temporary rows and unreferenced files (hourly).
func (s *Server) cleanup(ctx context.Context) {
	run := func(q string) {
		if _, err := s.pool.Exec(ctx, q); err != nil && ctx.Err() == nil {
			slog.Warn("cleanup failed", "err", err)
		}
	}
	run(`DELETE FROM idempotency_keys WHERE created_at < now() - interval '24 hours'`)
	run(`DELETE FROM login_challenges WHERE expires_at < now()`)
	run(`DELETE FROM webhook_calls WHERE at < now() - interval '30 days'`)
	run(`DELETE FROM event_deliveries WHERE created_at < now() - interval '14 days'`)
	run(`DELETE FROM jobs WHERE state='done' AND created_at < now() - interval '2 days'`)
	run(`DELETE FROM password_resets WHERE expires_at < now() - interval '7 days'`)
	run(`DELETE FROM link_previews WHERE fetched_at < now() - interval '7 days'`)
	s.mcpCleanup(run)
	rows, err := s.pool.Query(ctx, `UPDATE files SET status='deleted' WHERE id IN (
		SELECT f.id FROM files f WHERE (f.status='pending' AND f.created_at < now() - interval '24 hours')
		   OR (f.status='attached' AND f.purpose='attachment' AND f.attached_at < now() - interval '1 hour'
		       AND NOT EXISTS (SELECT 1 FROM message_files mf WHERE mf.file_id=f.id)) LIMIT 500)
		RETURNING backend_id, storage_key, thumb_key`)
	if err != nil {
		return
	}
	s.deleteObjects(ctx, scanObjects(rows))
}

// storedObject is one object in a storage backend: a file or its thumbnail.
type storedObject struct {
	backend uuid.UUID
	key     string
	main    string // the file's storage key: a thumbnail goes with its file
}

// scanObjects reads (backend_id, storage_key, thumb_key) rows of files just marked deleted.
func scanObjects(rows pgx.Rows) []storedObject {
	defer rows.Close()
	var objs []storedObject
	for rows.Next() {
		var b uuid.UUID
		var k string
		var t *string
		if rows.Scan(&b, &k, &t) == nil {
			objs = append(objs, storedObject{b, k, k})
			if t != nil {
				objs = append(objs, storedObject{b, *t, k})
			}
		}
	}
	return objs
}

// deleteObjects removes stored objects of deleted files rows.
func (s *Server) deleteObjects(ctx context.Context, objs []storedObject) {
	for _, o := range objs {
		// forwarded attachments share the stored object with the original's row: keep it while any row uses it
		var used bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM files WHERE backend_id=$1 AND storage_key=$2 AND status<>'deleted')`,
			o.backend, o.main).Scan(&used); err != nil || used {
			continue
		}
		_ = s.stores.Get(o.backend).Store.Delete(ctx, o.key)
	}
}
