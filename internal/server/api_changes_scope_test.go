package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// scopeSessionTest extends a makeRepo repo with two more dirty files:
// the session edits hello.txt (relative tool path) and sub/abs.txt
// (absolute tool path); other.txt no tool call touches.
func TestAPIChangesSessionScope(t *testing.T) {
	repo := makeRepo(t)
	touch := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	touch("other.txt", "not the session\n")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	touch("sub/abs.txt", "touched absolutely\n")

	h, sessDir := repoTestApp(t, repo)
	writeLines(t, filepath.Join(sessDir, "s1.jsonl"),
		`{"type":"message","id":"e1","parentId":"u1","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-e1","name":"edit","arguments":{"path":"hello.txt","edits":[]}}]}}`+"\n",
		fmt.Sprintf(`{"type":"message","id":"e2","parentId":"e1","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-e2","name":"write","arguments":{"path":%q,"content":"x"}}]}}`+"\n", filepath.Join(repo, "sub", "abs.txt")),
	)

	// Default scope: the whole working tree.
	code, body := getJSON(t, h, "/api/sessions/s1/changes")
	if code != http.StatusOK {
		t.Fatalf("changes: %d %v", code, body)
	}
	if files := body["files"].([]any); len(files) != 3 {
		t.Fatalf("default files %v, want 3", files)
	}

	// Session scope: only the tool-touched files, matched by relative
	// and absolute path.
	code, body = getJSON(t, h, "/api/sessions/s1/changes?scope=session")
	if code != http.StatusOK {
		t.Fatalf("scoped changes: %d %v", code, body)
	}
	if body["scope"] != "session" {
		t.Fatalf("scope echo: %v", body["scope"])
	}
	names := map[string]bool{}
	for _, f := range body["files"].([]any) {
		names[f.(map[string]any)["path"].(string)] = true
	}
	if len(names) != 2 || !names["hello.txt"] || !names["sub/abs.txt"] {
		t.Fatalf("scoped files %v, want hello.txt and sub/abs.txt", names)
	}
}

// Same-name files in other directories must not follow the session's
// file into the scope: package.json at the root stays alone even when
// web/package.json is dirty, and a tool path pointing outside the repo
// matches nothing in it.
func TestAPIChangesSessionScopeExact(t *testing.T) {
	repo := makeRepo(t)
	touch := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	touch("package.json", "{}")
	touch("web/package.json", "{}")
	h, sessDir := repoTestApp(t, repo)
	outside := filepath.Join(t.TempDir(), "README.md")
	writeLines(t, filepath.Join(sessDir, "s1.jsonl"),
		`{"type":"message","id":"e1","parentId":"u1","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-e1","name":"write","arguments":{"path":"package.json","content":"{}"}}]}}`+"\n",
		fmt.Sprintf(`{"type":"message","id":"e2","parentId":"e1","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-e2","name":"write","arguments":{"path":%q,"content":"x"}}]}}`+"\n", outside),
	)
	code, body := getJSON(t, h, "/api/sessions/s1/changes?scope=session")
	if code != http.StatusOK {
		t.Fatalf("scoped changes: %d %v", code, body)
	}
	names := map[string]bool{}
	for _, f := range body["files"].([]any) {
		names[f.(map[string]any)["path"].(string)] = true
	}
	if len(names) != 1 || !names["package.json"] {
		t.Fatalf("scoped files %v, want only package.json", names)
	}
}

// A session with no edit or write calls yields an empty scoped list.
func TestAPIChangesSessionScopeEmpty(t *testing.T) {
	repo := makeRepo(t)
	h, _ := repoTestApp(t, repo)
	code, body := getJSON(t, h, "/api/sessions/s1/changes?scope=session")
	if code != http.StatusOK {
		t.Fatalf("scoped changes: %d %v", code, body)
	}
	if files := body["files"].([]any); len(files) != 0 {
		t.Fatalf("scoped files %v, want none", files)
	}
}
