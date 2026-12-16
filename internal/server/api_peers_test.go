package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EstebanForge/pi-couch/internal/driver"
	"github.com/EstebanForge/pi-couch/internal/pi"
	"github.com/EstebanForge/pi-couch/internal/store"
)

// peersApp builds three sessions: s1 (self, cwd repo, edits selfPath),
// s2 (peer, cwd repo, edits peerPath), s3 (cwd repo, no edits, file
// pushed outside the lease window).
func peersApp(t *testing.T, repo, selfPath, peerPath string) http.Handler {
	t.Helper()
	root := t.TempDir()
	sub := filepath.Join(root, "sess")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	edit := func(id, parent, path string) string {
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-` + id + `","name":"edit","arguments":{"path":"` + path + `","edits":[]}}]}}` + "\n"
	}
	write := func(name, cwd, edits string) {
		t.Helper()
		header := fmt.Sprintf(`{"type":"session","version":3,"id":"11111111-2222-3333-4444-555555555555","timestamp":"2026-10-10T12:00:00.000Z","cwd":%q}`, cwd)
		writeLines(t, filepath.Join(sub, name), header, userLine("a", "", "first"))
		if edits != "" {
			writeLines(t, filepath.Join(sub, name), edits)
		}
	}
	write("s1.jsonl", repo, edit("e1", "a", selfPath))
	write("s2.jsonl", repo, edit("e1", "a", peerPath))
	write("s3.jsonl", repo, "")
	stale := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(sub, "s3.jsonl"), stale, stale); err != nil {
		t.Fatal(err)
	}
	w, err := pi.StartWatcher(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	_ = w
	st, serr := store.NewDir(t.TempDir())
	if serr != nil {
		t.Fatal(serr)
	}
	a := &app{
		logger: slog.New(slog.NewTextHandler(testDiscard{}, nil)),
		idx:    pi.NewIndex(root),
		st:     st,
	}
	return a.guard(a.routes())
}

// writeSession writes one session file with a header, a user line and
// optional extra lines.
func writeSession(t *testing.T, dir, name, cwd, extra string) {
	t.Helper()
	header := fmt.Sprintf(`{"type":"session","version":3,"id":"11111111-2222-3333-4444-555555555555","timestamp":"2026-10-10T12:00:00.000Z","cwd":%q}`, cwd)
	writeLines(t, filepath.Join(dir, name), header, userLine("a", "", "first"))
	if extra != "" {
		writeLines(t, filepath.Join(dir, name), extra)
	}
}

func TestAPIPeers(t *testing.T) {
	repo := makeRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "other.txt"), []byte("peer work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := peersApp(t, repo, "hello.txt", "other.txt")

	code, body := getJSON(t, h, "/api/sessions/s1/peers")
	if code != http.StatusOK {
		t.Fatalf("peers: %d %v", code, body)
	}
	peers := body["peers"].([]any)
	if len(peers) != 1 {
		t.Fatalf("peers %v, want only s2 (s3 sits outside the lease window)", peers)
	}
	peer := peers[0].(map[string]any)
	if peer["key"] != "s2" {
		t.Fatalf("peer key %v, want s2", peer["key"])
	}
	files := peer["files"].([]any)
	if len(files) != 1 || files[0] != "other.txt" {
		t.Fatalf("peer files %v, want other.txt", files)
	}
	if shared := peer["shared"].([]any); len(shared) != 0 {
		t.Fatalf("shared %v, want none", shared)
	}
}

// A peer touching the same file the session touched surfaces in
// "shared", the also-touching signal.
func TestAPIPeersShared(t *testing.T) {
	repo := makeRepo(t)
	h := peersApp(t, repo, "hello.txt", "hello.txt")
	code, body := getJSON(t, h, "/api/sessions/s1/peers")
	if code != http.StatusOK {
		t.Fatalf("peers: %d %v", code, body)
	}
	peers := body["peers"].([]any)
	if len(peers) != 1 {
		t.Fatalf("peers %v, want s2", peers)
	}
	shared := peers[0].(map[string]any)["shared"].([]any)
	if len(shared) != 1 || shared[0] != "hello.txt" {
		t.Fatalf("shared %v, want hello.txt", shared)
	}
}

func TestAPICommits(t *testing.T) {
	_, sub, h := streamTestApp(t)
	result := `{"type":"message","id":"r1","parentId":"a","message":{"role":"toolResult","toolName":"bash","toolCallId":"c-r1","content":[{"type":"text","text":"[main abc1234] init\n"}]}}` + "\n"
	writeLines(t, filepath.Join(sub, "s1.jsonl"), result)
	code, body := getJSON(t, h, "/api/sessions/s1/commits")
	if code != http.StatusOK {
		t.Fatalf("commits: %d %v", code, body)
	}
	commits := body["commits"].([]any)
	if len(commits) != 1 {
		t.Fatalf("commits %v, want 1", commits)
	}
	c := commits[0].(map[string]any)
	if c["hash"] != "abc1234" || c["subject"] != "init" {
		t.Fatalf("commit %v", c)
	}
	// Unknown key: 404.
	if code, _ := getJSON(t, h, "/api/sessions/nope/commits"); code != http.StatusNotFound {
		t.Fatalf("unknown key: want 404")
	}
}

// A peer that touched more files than the cap keeps the shared one in
// the report, and first-touch order survives.
func TestAPIPeersSharedBeyondCap(t *testing.T) {
	repo := makeRepo(t)
	root := t.TempDir()
	sub := filepath.Join(root, "sess")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := func(id, parent, path string) string {
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-` + id + `","name":"edit","arguments":{"path":"` + path + `","edits":[]}}]}}` + "\n"
	}
	writeSession(t, sub, "s1.jsonl", repo, tool("e1", "a", "hello.txt"))
	var s2 string
	for i := 1; i <= 6; i++ {
		s2 += tool(fmt.Sprintf("e%d", i), "a", fmt.Sprintf("z%d.txt", i))
	}
	// The shared file, touched last: past the alphabetical cap it must
	// still lead the report.
	s2 += tool("e7", "a", "hello.txt")
	writeSession(t, sub, "s2.jsonl", repo, s2)
	w, err := pi.StartWatcher(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	_ = w
	st, serr := store.NewDir(t.TempDir())
	if serr != nil {
		t.Fatal(serr)
	}
	a := &app{
		logger: slog.New(slog.NewTextHandler(testDiscard{}, nil)),
		idx:    pi.NewIndex(root),
		st:     st,
	}
	h := a.guard(a.routes())

	code, body := getJSON(t, h, "/api/sessions/s1/peers")
	if code != http.StatusOK {
		t.Fatalf("peers: %d %v", code, body)
	}
	peers := body["peers"].([]any)
	if len(peers) != 1 {
		t.Fatalf("peers %v, want s2", peers)
	}
	peer := peers[0].(map[string]any)
	files := peer["files"].([]any)
	if len(files) != 5 {
		t.Fatalf("files %v, want the cap of 5", files)
	}
	if files[0] != "hello.txt" {
		t.Fatalf("shared file not first: %v", files)
	}
	shared := peer["shared"].([]any)
	if len(shared) != 1 || shared[0] != "hello.txt" {
		t.Fatalf("shared %v, want hello.txt despite the cap", shared)
	}
}

// A peer whose file went quiet past the lease window but whose driver
// still reports working stays visible.
func TestAPIPeersLivePeerPastWindow(t *testing.T) {
	repo := makeRepo(t)
	root := t.TempDir()
	sub := filepath.Join(root, "sess")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := func(id, parent, path string) string {
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-` + id + `","name":"edit","arguments":{"path":"` + path + `","edits":[]}}]}}` + "\n"
	}
	writeSession(t, sub, "s1.jsonl", repo, tool("e1", "a", "hello.txt"))
	writeSession(t, sub, "s2.jsonl", repo, tool("e1", "a", "other.txt"))
	stale := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(sub, "s2.jsonl"), stale, stale); err != nil {
		t.Fatal(err)
	}
	w, err := pi.StartWatcher(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	_ = w
	st, serr := store.NewDir(t.TempDir())
	if serr != nil {
		t.Fatal(serr)
	}
	s2path := filepath.Join(sub, "s2.jsonl")
	a := &app{
		logger: slog.New(slog.NewTextHandler(testDiscard{}, nil)),
		idx:    pi.NewIndex(root),
		st:     st,
		drv:    &driveStatusStub{badges: map[string]string{s2path: "working"}},
	}
	h := a.guard(a.routes())
	code, body := getJSON(t, h, "/api/sessions/s1/peers")
	if code != http.StatusOK {
		t.Fatalf("peers: %d %v", code, body)
	}
	peers := body["peers"].([]any)
	if len(peers) != 1 || peers[0].(map[string]any)["key"] != "s2" {
		t.Fatalf("peers %v, want the working s2 despite the stale file", peers)
	}
	if body["total"].(float64) != 1 {
		t.Fatalf("total %v, want 1", body["total"])
	}
}

// driveStatusStub answers DriveStatus only.
type driveStatusStub struct {
	driver.Driver
	badges map[string]string
}

func (s *driveStatusStub) DriveStatus(context.Context) (map[string]string, map[string]driver.DrivenInfo) {
	return s.badges, map[string]driver.DrivenInfo{}
}

// A peer whose workdir reaches the repo through a symlink still
// resolves its files against the repo's real toplevel.
func TestAPIPeersSymlinkedCwd(t *testing.T) {
	repo := makeRepo(t)
	link := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sub := filepath.Join(root, "sess")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := func(id, parent, path string) string {
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","content":[{"type":"toolCall","id":"c-` + id + `","name":"edit","arguments":{"path":"` + path + `","edits":[]}}]}}` + "\n"
	}
	writeSession(t, sub, "s1.jsonl", repo, tool("e1", "a", "hello.txt"))
	writeSession(t, sub, "s2.jsonl", link, tool("e1", "a", filepath.Join(link, "hello.txt")))
	w, err := pi.StartWatcher(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	_ = w
	st, serr := store.NewDir(t.TempDir())
	if serr != nil {
		t.Fatal(serr)
	}
	a := &app{
		logger: slog.New(slog.NewTextHandler(testDiscard{}, nil)),
		idx:    pi.NewIndex(root),
		st:     st,
	}
	h := a.guard(a.routes())
	code, body := getJSON(t, h, "/api/sessions/s1/peers")
	if code != http.StatusOK {
		t.Fatalf("peers: %d %v", code, body)
	}
	peers := body["peers"].([]any)
	if len(peers) != 1 {
		t.Fatalf("peers %v, want s2 through the symlink", peers)
	}
	files := peers[0].(map[string]any)["files"].([]any)
	if len(files) != 1 || files[0] != "hello.txt" {
		t.Fatalf("files %v, want hello.txt", files)
	}
}
