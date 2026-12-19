package ratelimit

import (
	"testing"
	"time"
)

func TestAllowLimitsPerKey(t *testing.T) {
	l := New()
	for i := 0; i < 3; i++ {
		if !l.Allow("k", 3, time.Minute).Allowed {
			t.Fatalf("hit %d should pass", i)
		}
	}
	if l.Allow("k", 3, time.Minute).Allowed {
		t.Fatal("4th hit must be blocked")
	}
	if !l.Allow("other", 3, time.Minute).Allowed {
		t.Fatal("other key unaffected")
	}
	l.Reset("k")
	if !l.Allow("k", 3, time.Minute).Allowed {
		t.Fatal("reset failed")
	}
}
