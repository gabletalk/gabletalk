package api

import (
	"context"
	"io"
	"strings"
	"testing"
)

// Module commands: checked on registration, found by name, listed in help.
// The modules here are never registered, so the community edition stays without modules.

func TestModuleCommands(t *testing.T) {
	run := func(context.Context, *Server, []string, io.Writer) error { return nil }
	a := Module{Name: "a", Commands: []Command{{Name: "thing", Usage: "thing list    list things\nthing add <x> add one", Run: run}}}
	b := Module{Name: "b", Commands: []Command{{Name: "other-2", Usage: "other-2       do it", Run: run}}}

	if err := checkCommands([]Module{a, b}); err != nil {
		t.Fatal(err)
	}
	if c, ok := findCommand([]Module{a, b}, "other-2"); !ok || c.Name != "other-2" {
		t.Fatalf("find: %v %v", c.Name, ok)
	}
	if _, ok := findCommand([]Module{a, b}, "serve"); ok {
		t.Fatal("found a command nobody registered")
	}
	if got, want := commandUsage([]Module{a, b}), "  thing list    list things\n  thing add <x> add one\n  other-2       do it\n"; got != want {
		t.Fatalf("usage:\n%q\nwant\n%q", got, want)
	}
	if commandUsage(nil) != "" {
		t.Fatal("usage without modules")
	}

	dup := Module{Name: "c", Commands: []Command{{Name: "thing", Usage: "thing", Run: run}}}
	if err := checkCommands([]Module{a, dup}); err == nil || !strings.Contains(err.Error(), "modules a and c") {
		t.Fatalf("duplicate: %v", err)
	}
	for _, bad := range []Command{
		{Name: "", Usage: "", Run: run},
		{Name: "Thing", Usage: "Thing", Run: run},
		{Name: "-x", Usage: "-x", Run: run},
		{Name: "x y", Usage: "x y", Run: run},
		{Name: "thing", Usage: "list things", Run: run}, // usage must start with the name
		{Name: "thing", Usage: "thing"},                 // no Run
	} {
		if err := checkCommands([]Module{{Name: "m", Commands: []Command{bad}}}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// RegisterModule panics on a bad command; nothing is registered then.
func TestRegisterModuleRejectsBadCommand(t *testing.T) {
	before := len(Modules())
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
		if len(Modules()) != before {
			t.Fatal("the module was registered")
		}
	}()
	RegisterModule(Module{Name: "test-bad-command", Commands: []Command{{Name: "BAD"}}})
}
