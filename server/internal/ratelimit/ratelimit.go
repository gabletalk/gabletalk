// Package ratelimit provides an in-process fixed-window limiter. V1.0 runs as a
// single instance, so no shared store is needed.
package ratelimit

import (
	"sync"
	"time"
)

// Result describes the state of a window after a call.
type Result struct {
	Allowed   bool
	Limit     int
	Remaining int
	ResetIn   time.Duration
}

type bucket struct {
	count int
	start time.Time
}

// Limiter counts events per key in fixed windows.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	now     func() time.Time
	last    time.Time
}

// New returns an empty limiter.
func New() *Limiter { return &Limiter{buckets: map[string]*bucket{}, now: time.Now} }

// Allow records one event for key and reports whether it is within limit per window.
func (l *Limiter) Allow(key string, limit int, window time.Duration) Result {
	return l.hit(key, limit, window, 1, true)
}

// Peek reports the state without counting.
func (l *Limiter) Peek(key string, limit int, window time.Duration) Result {
	return l.hit(key, limit, window, 0, false)
}

// Add counts one event regardless of the limit (used for failure counters).
func (l *Limiter) Add(key string, limit int, window time.Duration) Result {
	return l.hit(key, limit, window, 1, false)
}

// Reset clears a key.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.buckets, key)
	l.mu.Unlock()
}

func (l *Limiter) hit(key string, limit int, window time.Duration, n int, gate bool) Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.last) > time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.start) > 2*time.Hour {
				delete(l.buckets, k)
			}
		}
		l.last = now
	}
	b := l.buckets[key]
	if b == nil || now.Sub(b.start) >= window {
		b = &bucket{start: now}
		l.buckets[key] = b
	}
	reset := window - now.Sub(b.start)
	if gate && n > 0 && b.count >= limit {
		return Result{Allowed: false, Limit: limit, Remaining: 0, ResetIn: reset}
	}
	b.count += n
	rem := limit - b.count
	if rem < 0 {
		rem = 0
	}
	return Result{Allowed: b.count <= limit || !gate, Limit: limit, Remaining: rem, ResetIn: reset}
}
