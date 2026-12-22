//go:build !commercial

package api

import (
	"io/fs"
	"regexp"
	"testing"

	"server/migrations"
)

var reCoreTable = regexp.MustCompile(`(?i)\bCREATE TABLE (?:IF NOT EXISTS )?([a-z_][a-z0-9_]*)`)

// The community edition has no optional modules and no trace of them. The
// check names no module: whatever is not core is a trace.
//   - no module compiled in, and an empty workspace.modules;
//   - the workspace object has only the fields of the core OpenAPI schema;
//   - the database has only the tables the core migrations create (a development database
//     may still hold tables of a module or of a feature that became one);
//   - routes: TestOpenAPIRoutes fails on any route the core spec does not list;
//   - MCP: the tools are exactly the core ones.
func TestCommunityEditionHasNoModules(t *testing.T) {
	if n := ModuleNames(); len(n) != 0 {
		t.Fatalf("modules compiled in: %v", n)
	}
	tools := (&Server{}).mcpTools()
	if len(tools) != len(coreMCPTools) {
		t.Fatalf("MCP tools: %d, core: %d", len(tools), len(coreMCPTools))
	}
	for _, c := range coreMCPTools {
		if tools[c.Name] != c {
			t.Fatalf("MCP tool %s is not the core one", c.Name)
		}
	}
	u := mkUser(t, "member")
	w := u.mustOK("GET", "/api/v1/workspace", nil, 200)
	if mods, ok := w.Body["modules"].([]any); !ok || len(mods) != 0 {
		t.Fatalf("workspace.modules: %s", w.Raw)
	}
	doc, err := loadSpec()
	if err != nil {
		t.Fatal(err)
	}
	core := doc.Components.Schemas["Workspace"].Value.Properties
	for k := range w.Body {
		if _, ok := core[k]; !ok {
			t.Errorf("workspace field %q is not in the core schema", k)
		}
	}

	tables := map[string]bool{"schema_migrations": true}
	files, err := fs.Glob(migrations.FS, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := fs.ReadFile(migrations.FS, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range reCoreTable.FindAllStringSubmatch(string(b), -1) {
			tables[m[1]] = true
		}
	}
	rows, err := testPool.Query(t.Context(), `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if !tables[name] {
			t.Errorf("table %s is not created by the core migrations", name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
