package svcconfig

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpenBoundToScope(t *testing.T) {
	master := bytes.Repeat([]byte{9}, 32)
	sealed, err := Seal(master, "smtp", map[string]string{"password": "hunter2-long-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatal("plaintext visible in ciphertext")
	}
	got, err := Open(master, "smtp", sealed)
	if err != nil || got["password"] != "hunter2-long-secret" {
		t.Fatalf("round trip: %v %v", got, err)
	}
	if _, err := Open(master, "storage:x", sealed); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("ciphertext moved to another scope must not open, got %v", err)
	}
	if _, err := Open(bytes.Repeat([]byte{8}, 32), "smtp", sealed); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("other master key must not open, got %v", err)
	}
}

func TestHint(t *testing.T) {
	if h := Hint(""); h["set"] != false {
		t.Fatal(h)
	}
	if h := Hint("short"); h["hint"] != "••••" {
		t.Fatalf("short secrets must not reveal characters: %v", h)
	}
	if h := Hint("abcdefgh1234WXYZ"); h["hint"] != "••••WXYZ" {
		t.Fatal(h)
	}
}
