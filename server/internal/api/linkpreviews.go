package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/linkpreview"
)

// Link previews. After a text message is sent or edited,
// its links are queued for an in-process worker that fetches each page (or
// takes it from the link_previews cache), writes the result to
// messages.meta.link_previews and pushes message.updated. Previews are best
// effort: a full queue or a restart drops pending work, and the message is
// simply shown without them.

const (
	linkWorkers   = 4
	linkQueueSize = 1000
	linkOKTTL     = 24 * time.Hour
	linkFailTTL   = time.Hour
)

type linkPreviews struct {
	fetcher *linkpreview.Fetcher
	queue   chan uuid.UUID
	once    sync.Once
	// done, when set (tests), is called after each message has been processed.
	done func(uuid.UUID)
}

func newLinkPreviews() *linkPreviews {
	return &linkPreviews{fetcher: linkpreview.New(linkpreview.Options{}), queue: make(chan uuid.UUID, linkQueueSize)}
}

func (s *Server) startLinkWorkers() {
	s.links.once.Do(func() {
		for range linkWorkers {
			go func() {
				for id := range s.links.queue {
					s.buildLinkPreviews(context.Background(), id)
					if s.links.done != nil {
						s.links.done(id)
					}
				}
			}()
		}
	})
}

// queueLinkPreviews schedules a message for previews when the workspace allows
// them and its text has links, or when it already shows previews that may now
// be stale (after an edit).
func (s *Server) queueLinkPreviews(ctx context.Context, m *msgRow) {
	if m == nil || m.Kind != "text" || m.DeletedAt != nil || !s.Settings(ctx).LinkPreviews {
		return
	}
	if len(linkpreview.ExtractURLs(m.Body)) == 0 && !hasLinkPreviews(m.Meta) {
		return
	}
	s.startLinkWorkers()
	select {
	case s.links.queue <- m.ID:
	default:
		slog.Warn("link preview queue full; skipping message")
	}
}

func hasLinkPreviews(meta []byte) bool {
	var v struct {
		LP []json.RawMessage `json:"link_previews"`
	}
	return json.Unmarshal(meta, &v) == nil && len(v.LP) > 0
}

// buildLinkPreviews fetches the previews of one message and stores them.
func (s *Server) buildLinkPreviews(ctx context.Context, id uuid.UUID) {
	m, err := s.getMessage(ctx, s.pool, id)
	if err != nil || m.DeletedAt != nil {
		return
	}
	urls := linkpreview.ExtractURLs(m.Body)
	got := make([]*linkpreview.Preview, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Go(func() { got[i] = s.linkPreview(ctx, u) })
	}
	wg.Wait()
	byURL := map[string]*linkpreview.Preview{}
	for _, p := range got {
		if p != nil {
			byURL[p.URL] = p
		}
	}

	var changed *msgRow
	var ver int64
	err = s.tx(ctx, func(tx pgx.Tx) error {
		// re-read under lock: the message may have been edited or deleted while fetching
		cur, err := s.getMessageForUpdate(ctx, tx, id)
		if err != nil || cur.DeletedAt != nil {
			return err
		}
		var meta struct {
			LP []linkpreview.Preview `json:"link_previews"`
		}
		_ = json.Unmarshal(cur.Meta, &meta)
		// a link this run did not fetch (another run, for a newer edit, may have) keeps what is stored
		stored := map[string]linkpreview.Preview{}
		for _, p := range meta.LP {
			stored[p.URL] = p
		}
		want := []linkpreview.Preview{}
		for _, u := range linkpreview.ExtractURLs(cur.Body) {
			if p := byURL[u]; p != nil {
				want = append(want, *p)
			} else if p, ok := stored[u]; ok {
				want = append(want, p)
			}
		}
		if len(meta.LP) == len(want) && (len(want) == 0 || reflect.DeepEqual(meta.LP, want)) {
			return nil
		}
		if len(want) == 0 {
			_, err = tx.Exec(ctx, `UPDATE messages SET meta = meta - 'link_previews' WHERE id=$1`, id)
		} else {
			b, _ := json.Marshal(want)
			_, err = tx.Exec(ctx, `UPDATE messages SET meta = jsonb_set(meta, '{link_previews}', $2::jsonb) WHERE id=$1`, id, b)
		}
		if err != nil {
			return err
		}
		if ver, err = bumpMsgEvent(ctx, tx, cur, "link_previews"); err != nil {
			return err
		}
		changed = cur
		return nil
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("link previews: store failed", "err", err)
		}
		return
	}
	if changed == nil {
		return
	}
	if m, err = s.getMessage(ctx, s.pool, id); err != nil {
		return
	}
	if bj, err := s.hydrateOne(ctx, uuid.Nil, m); err == nil {
		s.pushStreamEvent(ctx, m, "message.updated", map[string]any{"message": bj, "stream_id": m.StreamID, "event_version": ver})
	}
}

func (s *Server) getMessageForUpdate(ctx context.Context, q querier, id uuid.UUID) (*msgRow, error) {
	m := &msgRow{}
	if err := q.QueryRow(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.id=$1 FOR UPDATE`, id).Scan(m.scanDest()...); err != nil {
		return nil, err
	}
	return m, nil
}

// linkPreview returns the preview of one URL from the cache, or fetches and
// caches it. Nil means the link gets no preview.
func (s *Server) linkPreview(ctx context.Context, u string) *linkpreview.Preview {
	h := sha256.Sum256([]byte(u))
	var ok bool
	var p linkpreview.Preview
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT ok, title, description, site_name, fetched_at FROM link_previews WHERE url_hash=$1`, h[:]).
		Scan(&ok, &p.Title, &p.Description, &p.SiteName, &at)
	if err == nil && ((ok && time.Since(at) < linkOKTTL) || (!ok && time.Since(at) < linkFailTTL)) {
		if !ok {
			return nil
		}
		p.URL = u
		return &p
	}
	got, ferr := s.links.fetcher.Fetch(ctx, u)
	if ferr != nil {
		got = nil
	}
	rec := linkpreview.Preview{}
	if got != nil {
		rec = *got
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO link_previews (url_hash, url, ok, title, description, site_name, fetched_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (url_hash) DO UPDATE SET ok=EXCLUDED.ok, title=EXCLUDED.title, description=EXCLUDED.description,
		  site_name=EXCLUDED.site_name, fetched_at=EXCLUDED.fetched_at`,
		h[:], u, got != nil, rec.Title, rec.Description, rec.SiteName); err != nil {
		slog.Warn("link previews: cache write failed", "err", err)
	}
	return got
}

// dropStaleLinkPreviews keeps only the previews whose links are still in the
// new body; called inside an edit's transaction so removed links disappear at
// once, while new links are added later by the worker.
func dropStaleLinkPreviews(ctx context.Context, tx pgx.Tx, id uuid.UUID, meta []byte, body string) error {
	var cur struct {
		LP []linkpreview.Preview `json:"link_previews"`
	}
	if json.Unmarshal(meta, &cur) != nil || len(cur.LP) == 0 {
		return nil
	}
	keep := map[string]bool{}
	for _, u := range linkpreview.ExtractURLs(body) {
		keep[u] = true
	}
	out := []linkpreview.Preview{}
	for _, p := range cur.LP {
		if keep[p.URL] {
			out = append(out, p)
		}
	}
	if len(out) == len(cur.LP) {
		return nil
	}
	var err error
	if len(out) == 0 {
		_, err = tx.Exec(ctx, `UPDATE messages SET meta = meta - 'link_previews' WHERE id=$1`, id)
	} else {
		b, _ := json.Marshal(out)
		_, err = tx.Exec(ctx, `UPDATE messages SET meta = jsonb_set(meta, '{link_previews}', $2::jsonb) WHERE id=$1`, id, b)
	}
	return err
}
