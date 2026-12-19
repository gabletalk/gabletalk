package api

import "testing"

func TestPlainPreviewDropsEscapes(t *testing.T) {
	if p := plainPreview(`2 \* 3 and \[WIP] by [@Bob](mention:user:1)`); p != "2 3 and [WIP] by @Bob" {
		t.Fatalf("got %q", p)
	}
}
