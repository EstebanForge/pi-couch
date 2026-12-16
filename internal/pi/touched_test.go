package pi

import (
	"os"
	"path/filepath"
	"testing"
)

// A session's touched paths come from its edit and write tool calls
// across the session's whole entry tree: rewind moves the branch
// pointer, the disk keeps the work. Reads and bash do not count, and
// a path touched twice lists once, first-touch order.
func TestTouchedPaths(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "proj")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "2026-10-18T00-00-00-000Z_a.jsonl")
	header := `{"type":"session","version":3,"id":"11111111-2222-3333-4444-555555555555","timestamp":"2026-10-18T00:00:00.000Z","cwd":"` + sub + `"}` + "\n"
	tool := func(id, parent, name, args string) string {
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-` + id + `","name":"` + name + `","arguments":` + args + `}]}}` + "\n"
	}
	lines := header +
		`{"type":"message","id":"u1","message":{"role":"user","content":"work"}}` + "\n" +
		tool("n1", "u1", "edit", `{"path":"web/src/a.ts","edits":[]}`) +
		tool("n2", "n1", "write", `{"path":"b.go","content":"x"}`) +
		// abandoned branch: rewind moved the pointer, the disk kept the
		// edit, so it counts
		tool("x1", "n2", "edit", `{"path":"abandoned.ts","edits":[]}`) +
		tool("n3", "n2", "read", `{"path":"c.ts"}`) +
		tool("n4", "n3", "bash", `{"command":"sed -i s/a/b/ c.ts"}`) +
		// second touch of a.ts must not duplicate
		tool("n5", "n4", "edit", `{"path":"web/src/a.ts","edits":[]}`) +
		// an edit without a usable path is skipped
		tool("n6", "n5", "edit", `{"edits":[]}`)
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	ix := NewIndex(dir)
	got, err := ix.TouchedPaths("2026-10-18T00-00-00-000Z_a")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "web/src/a.ts" || got[1] != "b.go" || got[2] != "abandoned.ts" {
		t.Fatalf("touched %q, want first-touch order", got)
	}
}

func TestTouchedPathsMissing(t *testing.T) {
	ix := NewIndex(t.TempDir())
	if _, err := ix.TouchedPaths("nope"); err == nil {
		t.Fatal("unknown key: want an error")
	}
}
