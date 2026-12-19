package api

import (
	"sort"
	"strings"
	"testing"
)

// TestBotScopesDocumented keeps the x-bot-scope of every operation in openapi.yaml equal to the
// bot route allowlist: the API reference for buyers shows which routes a bot token may call.
// It needs no database.
func TestBotScopesDocumented(t *testing.T) {
	doc, err := loadSpec()
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]string{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if v, ok := op.Extensions["x-bot-scope"]; ok {
				s, _ := v.(string)
				if s == "any" {
					s = ""
				}
				documented[method+" "+path] = s
			}
		}
	}
	want := map[string]string{"GET /ws": strings.Join(botWSScopes, ", ")} // checked in hWS, not by the route allowlist
	for k, v := range botRoutes {
		want[k] = v
	}
	var bad []string
	for k, want := range want {
		if got, ok := documented[k]; !ok {
			bad = append(bad, k+": allowed for bots but has no x-bot-scope")
		} else if got != want {
			bad = append(bad, k+": x-bot-scope "+got+", allowlist "+want)
		}
	}
	for k := range documented {
		if _, ok := want[k]; !ok {
			bad = append(bad, k+": has x-bot-scope but bots may not call it")
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("openapi.yaml x-bot-scope differs from botRoutes:\n%s", strings.Join(bad, "\n"))
	}
}
