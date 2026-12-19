package api

import (
	"context"
	"crypto/md5"
	"net/url"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	"server/internal/db"
)

// TestSearchScale runs the message search against the 1M-message database built by
// tools/search-poc. It runs only when SEARCH_POC_DATABASE_URL is set.
// Each term runs 21 times on a single connection, so a cached generic plan would show up.
func TestSearchScale(t *testing.T) {
	dsn := os.Getenv("SEARCH_POC_DATABASE_URL")
	if dsn == "" {
		t.Skip("SEARCH_POC_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dsn, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &Server{pool: pool}
	sum := md5.Sum([]byte("poc-user-0"))
	p := &Principal{UserID: uuid.UUID(sum), Role: "member"}
	// Two-character CJK terms cannot use the trigram index (a known limit of trigram search), so they are not here.
	for _, c := range []struct {
		term  string
		hits  int
		maxMs float64
	}{
		{"deploy", 31, 100}, {"kubernetes", 31, 100}, {"zebrafish", 10, 100}, {"ploy", 31, 100},
		{"部署", 31, 100}, {"数据库迁移", 31, 100}, {"据库迁", 31, 100}, {"nohitword", 0, 100}, {"无此词语", 0, 100},
	} {
		var times []float64
		var n int
		for i := 0; i < 21; i++ {
			t0 := time.Now()
			ms, _, _, err := s.searchMessages(ctx, p, c.term, url.Values{}, 30)
			if err != nil {
				t.Fatal(err)
			}
			times = append(times, float64(time.Since(t0).Microseconds())/1000)
			n = len(ms)
		}
		sort.Float64s(times)
		med, p95 := times[10], times[19]
		t.Logf("%-12s median %7.1f ms  p95 %7.1f ms  hits %d", c.term, med, p95, n)
		if n != c.hits {
			t.Errorf("%s: %d hits, want %d", c.term, n, c.hits)
		}
		if p95 > c.maxMs {
			t.Errorf("%s: p95 %.1f ms, want under %.0f ms", c.term, p95, c.maxMs)
		}
	}
}
