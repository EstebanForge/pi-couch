package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Commits land in shell tool results as git's "[branch hash] subject"
// line; the walker collects them across the session's whole entry tree
// (rewind moves the branch pointer, the disk keeps the work), deduped
// by hash, so a session knows what it produced.
func TestCommitRefs(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "proj")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "2026-10-18T00-00-00-000Z_a.jsonl")
	header := `{"type":"session","version":3,"id":"11111111-2222-3333-4444-555555555555","timestamp":"2026-10-18T00:00:00.000Z","cwd":"` + sub + `"}` + "\n"
	tool := func(id, parent, name, text string) string {
		raw, _ := json.Marshal(text)
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"toolResult","toolName":"` + name + `","toolCallId":"c-` + id + `","content":[{"type":"text","text":` + string(raw) + `}]}}` + "\n"
	}
	result := func(id, parent, text string) string {
		raw, _ := json.Marshal(text)
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"toolResult","toolName":"bash","toolCallId":"c-` + id + `","content":[{"type":"text","text":` + string(raw) + `}]}}` + "\n"
	}
	user := `{"type":"message","id":"u1","message":{"role":"user","content":"ship it"}}` + "\n"
	lines := header + user +
		result("r1", "u1", "[main (root-commit) abc1234] init\n 1 file changed\n") +
		result("r2", "r1", "some noise\n[feature-x 9fceb02] feat: add the thing\n 2 files changed, 3 insertions(+)\ncreate mode 100644 x\n") +
		// same hash again (rebase rebroadcast or duplicate read): dedup
		result("r3", "r2", "[feature-x 9fceb02] feat: add the thing\n") +
		// a hash-looking line that is not git's commit line: skipped
		result("r4", "r3", "see [doc 12345] section for details\n") +
		// a commit quoted inside a non-shell tool result: skipped
		tool("r5", "r4", "AskClaude", "[main 1111111] quoted from a review\n") +
		// detached HEAD form
		result("r6", "r5", "[detached HEAD abc1235] during rebase\n") +
		// abandoned branch commit: rewind moved the pointer, the disk
		// kept the work, so it still counts
		`{"type":"message","id":"x1","parentId":"r2","message":{"role":"toolResult","toolName":"bash","toolCallId":"c-x1","content":[{"type":"text","text":"[dead-branch deadbeef] abandoned\n"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	ix := NewIndex(dir)
	got, err := ix.CommitRefs("2026-10-18T00-00-00-000Z_a")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("commits %v, want 4", got)
	}
	if got[0].Hash != "abc1234" || got[0].Branch != "main" || got[0].Subject != "init" {
		t.Fatalf("first commit %+v", got[0])
	}
	if got[1].Hash != "9fceb02" || got[1].Branch != "feature-x" || got[1].Subject != "feat: add the thing" {
		t.Fatalf("second commit %+v", got[1])
	}
	if got[2].Hash != "abc1235" || got[2].Branch != "detached HEAD" || got[2].Subject != "during rebase" {
		t.Fatalf("detached commit %+v", got[2])
	}
	if got[3].Hash != "deadbeef" || got[3].Subject != "abandoned" {
		t.Fatalf("abandoned commit %+v", got[3])
	}
}

func TestCommitRefsMissing(t *testing.T) {
	ix := NewIndex(t.TempDir())
	if _, err := ix.CommitRefs("nope"); err == nil {
		t.Fatal("unknown key: want an error")
	}
}
