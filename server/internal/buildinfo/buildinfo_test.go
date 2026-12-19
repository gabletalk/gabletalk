package buildinfo

import "testing"

func TestString(t *testing.T) {
	if got := String(); got != "app dev" {
		t.Fatalf("String() = %q", got)
	}
}
