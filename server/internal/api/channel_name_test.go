package api

import (
	"strings"
	"testing"
)

func TestNormChannelName(t *testing.T) {
	ok := map[string]string{
		"design-team":   "design-team",
		"#General":      "general",
		" Design Team ": "design-team",
		"客户反馈":          "客户反馈",
		"客户 反馈_2026":    "客户-反馈_2026",
		"Café":          "café",
	}
	ok[strings.Repeat("频", 80)] = strings.Repeat("频", 80)
	for in, want := range ok {
		if got, err := normChannelName(in); err != nil || got != want {
			t.Errorf("normChannelName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "#", "-lead", "a/b", "emoji🎉", "x.y", strings.Repeat("a", 81), strings.Repeat("频", 81)} {
		if got, err := normChannelName(in); err == nil {
			t.Errorf("normChannelName(%q) = %q, want an error", in, got)
		}
	}
}
