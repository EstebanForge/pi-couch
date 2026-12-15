package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeArtifactFixture writes one markdown + one html artifact call
// (with result refs) into the test session and stores the html bytes
// under the app's artifacts dir for the session uuid "s1".
func writeArtifactFixture(t *testing.T, a *app, sub string) (htmlBytes []byte) {
	t.Helper()
	call := `{"type":"message","id":"c","parentId":"a","timestamp":"2026-10-10T12:00:02.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc1","name":"artifact","arguments":{"title":"Dashboard","kind":"html","file":"/proj/dashboard.html"}}],"timestamp":1760000002000}}`
	res := `{"type":"message","id":"d","parentId":"c","timestamp":"2026-10-10T12:00:03.000Z","message":{"role":"toolResult","toolName":"artifact","toolCallId":"tc1","content":[{"type":"text","text":"{\"ok\":true,\"refs\":[\"dashboard-ab12.html\"]}"}],"timestamp":1760000003000}}`
	mdCall := `{"type":"message","id":"e","parentId":"d","timestamp":"2026-10-10T12:00:04.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc2","name":"artifact","arguments":{"title":"Plan","kind":"markdown","content":"# Plan"}}],"timestamp":1760000004000}}`
	writeLines(t, filepath.Join(sub, "s1.jsonl"), call, res, mdCall)

	htmlBytes = []byte("<!doctype html><html><body>hi</body></html>")
	dir := filepath.Join(a.artifactsDir, "s1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dashboard-ab12.html"), htmlBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	return htmlBytes
}

func TestAPIArtifactsList(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	writeArtifactFixture(t, a, sub)

	code, body := getJSON(t, h, "/api/sessions/s1/artifacts")
	if code != http.StatusOK {
		t.Fatalf("code = %d, body %v", code, body)
	}
	arts, ok := body["artifacts"].([]any)
	if !ok || len(arts) != 2 {
		t.Fatalf("artifacts = %v", body["artifacts"])
	}
	first, _ := arts[0].(map[string]any)
	if first["kind"] != "html" || first["title"] != "Dashboard" {
		t.Fatalf("first artifact = %v", first)
	}
	if first["seq"].(float64) != 1 {
		t.Fatalf("html seq = %v, want 1", first["seq"])
	}
	refs, _ := first["refs"].([]any)
	if len(refs) != 1 || refs[0] != "dashboard-ab12.html" {
		t.Fatalf("refs = %v", refs)
	}
	second, _ := arts[1].(map[string]any)
	if second["kind"] != "markdown" || second["content"] != "# Plan" {
		t.Fatalf("markdown artifact = %v", second)
	}

	code, _ = getJSON(t, h, "/api/sessions/nope/artifacts")
	if code != http.StatusNotFound {
		t.Fatalf("unknown key code = %d", code)
	}
}

func TestAPIArtifactFile(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	want := writeArtifactFixture(t, a, sub)

	req := httptest.NewRequest(http.MethodGet, "/api/sessions/s1/artifacts/1/file/dashboard-ab12.html", nil)
	req.Host = "127.0.0.1:8090"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body %q", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(want) {
		t.Fatal("html bytes mismatch")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("cache-control = %q", cc)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp == "" {
		t.Fatal("CSP sandbox missing")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing")
	}

	// unknown ref, unknown seq, unknown key, bad seq, markdown with no
	// stored bytes, ref not belonging to the artifact
	for _, path := range []string{
		"/api/sessions/s1/artifacts/1/file/nope.html",
		"/api/sessions/s1/artifacts/999/file/dashboard-ab12.html",
		"/api/sessions/s1/artifacts/xx/file/dashboard-ab12.html",
		"/api/sessions/nope/artifacts/1/file/dashboard-ab12.html",
		"/api/sessions/s1/artifacts/2/file/plan.md",
		"/api/sessions/s1/artifacts/2/file/dashboard-ab12.html",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8090"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s code = %d, want 404", path, rec.Code)
		}
	}
}

func TestAPIArtifactFileImageRefs(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	dir := filepath.Join(a.artifactsDir, "s1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// refs land as bare names only; the derivation already dropped any
	// path-shaped ref, so the join cannot escape by construction.
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if err := os.WriteFile(filepath.Join(dir, "img-0.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	writeLines(t, filepath.Join(sub, "s1.jsonl"),
		`{"type":"message","id":"c","parentId":"a","timestamp":"2026-10-10T12:00:02.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc1","name":"artifact","arguments":{"title":"Shots","kind":"images"}}],"timestamp":1760000002000}}`,
		`{"type":"message","id":"d","parentId":"c","timestamp":"2026-10-10T12:00:03.000Z","message":{"role":"toolResult","toolName":"artifact","toolCallId":"tc1","content":[{"type":"text","text":"{\"ok\":true,\"refs\":[\"img-0.png\"]}"}],"timestamp":1760000003000}}`)

	req := httptest.NewRequest(http.MethodGet, "/api/sessions/s1/artifacts/1/file/img-0.png", nil)
	req.Host = "127.0.0.1:8090"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content-type = %q", ct)
	}

	// html bytes misnamed .png must never ride an image ref
	if err := os.WriteFile(filepath.Join(dir, "img-1-x.png"), []byte("<html><script>alert(1)</script></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeLines(t, filepath.Join(sub, "s1.jsonl"),
		`{"type":"message","id":"e","parentId":"d","timestamp":"2026-10-10T12:00:04.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc2","name":"artifact","arguments":{"title":"More shots","kind":"images"}}],"timestamp":1760000004000}}`,
		`{"type":"message","id":"f","parentId":"e","timestamp":"2026-10-10T12:00:05.000Z","message":{"role":"toolResult","toolName":"artifact","toolCallId":"tc2","content":[{"type":"text","text":"{\"ok\":true,\"refs\":[\"img-0.png\",\"img-1-x.png\"]}"}],"timestamp":1760000005000}}`)
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/artifacts/3/file/img-1-x.png", nil)
	req.Host = "127.0.0.1:8090"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("html-as-png code = %d, want 404", rec.Code)
	}
}

// fsFixtureDir builds a workdir with an _artifacts folder holding one
// file per panel kind plus traps: an outside symlink, a too-deep file.
func fsFixtureDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "_artifacts")
	for _, f := range []string{"report.html", "shots/a.png", "notes.md", "data.csv", ".DS_Store"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte("bytes "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Deterministic newest-first order: report.html wins.
	base := time.Now()
	for i, f := range []string{"data.csv", "notes.md", "shots/a.png", "report.html"} {
		stamp := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(dir, f), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "lvl1", "lvl2", "lvl3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lvl1", "lvl2", "lvl3", "deep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	return root
}

// fsSession writes s2 whose header cwd points at the fixture workdir;
// s1 stays the plain streamTestApp session without a workdir folder.
func fsSession(t *testing.T, sub, workdir string) {
	t.Helper()
	header := `{"type":"session","version":3,"id":"99999999-2222-3333-4444-555555555555","timestamp":"2026-10-10T12:00:00.000Z","cwd":"` + workdir + `"}`
	writeLines(t, filepath.Join(sub, "s2.jsonl"), header, userLine("a", "", "first"))
}

// getRes runs a GET through the guard and returns the full recorder,
// for the header assertions the JSON helpers drop.
func getRes(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "127.0.0.1:8090" // the guard host-gates /api reads
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAPIArtifactsIncludesWorkdirFolder(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	workdir := fsFixtureDir(t)
	fsSession(t, sub, workdir)

	code, body := getJSON(t, h, "/api/sessions/s2/artifacts")
	if code != http.StatusOK {
		t.Fatalf("code = %d, body %v", code, body)
	}
	arts, _ := body["artifacts"].([]any)
	if len(arts) != 4 {
		t.Fatalf("artifacts = %v, want 4 fs entries (deep + symlink skipped)", body["artifacts"])
	}
	first, _ := arts[0].(map[string]any)
	if first["src"] != "fs" || first["kind"] != "html" || first["title"] != "report.html" {
		t.Fatalf("first fs artifact = %v", first)
	}
	if first["seq"].(float64) >= 0 {
		t.Fatalf("fs seq must never collide with transcript item numbers: %v", first["seq"])
	}
	refs, _ := first["refs"].([]any)
	if len(refs) != 1 || refs[0] != "report.html" {
		t.Fatalf("refs = %v", refs)
	}
	second, _ := arts[1].(map[string]any)
	if second["kind"] != "images" || second["title"] != "shots/a.png" {
		t.Fatalf("second fs artifact = %v", second)
	}
	refs2, _ := second["refs"].([]any)
	if len(refs2) != 1 || refs2[0] != "shots/a.png" {
		t.Fatalf("nested refs = %v", refs2)
	}
	third, _ := arts[2].(map[string]any)
	if third["kind"] != "markdown" || third["title"] != "notes.md" {
		t.Fatalf("third fs artifact = %v", third)
	}
	fourth, _ := arts[3].(map[string]any)
	if fourth["kind"] != "file" || fourth["title"] != "data.csv" {
		t.Fatalf("fourth fs artifact = %v", fourth)
	}
}

func TestAPIArtifactFsFileServesInPlace(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	workdir := fsFixtureDir(t)
	fsSession(t, sub, workdir)

	res := getRes(t, h, "/api/sessions/s2/artifacts/fs/report.html")
	if res.Code != http.StatusOK {
		t.Fatalf("code = %d", res.Code)
	}
	got := res.Body.Bytes()
	if !strings.Contains(string(got), "bytes report.html") {
		t.Fatalf("body = %q", got)
	}
	if csp := res.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("CSP = %q", csp)
	}
	if cc := res.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") || strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control = %q, want revalidation", cc)
	}
	if ct := res.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q", ct)
	}

	// The declared-artifact file door keeps its immutable cache.
	writeArtifactFixture(t, a, sub)
	res2 := getRes(t, h, "/api/sessions/s1/artifacts/1/file/dashboard-ab12.html")
	if res2.Code != http.StatusOK {
		t.Fatalf("declared code = %d", res2.Code)
	}
	if cc := res2.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("declared Cache-Control = %q", cc)
	}
}

func TestAPIArtifactFsFileRejects(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	workdir := fsFixtureDir(t)
	fsSession(t, sub, workdir)

	// Encoded traversal reaches fsRefSafe intact: the mux cleans literal
	// dot-dot paths with a redirect before the handler ever runs.
	for _, path := range []string{
		"/api/sessions/s2/artifacts/fs/%2e%2e/secret.txt",
		"/api/sessions/s2/artifacts/fs/shots/%2e%2e%2f%2e%2e%2fsecret.txt",
		"/api/sessions/s2/artifacts/fs/missing.html",
		"/api/sessions/s2/artifacts/fs/.DS_Store",
		"/api/sessions/s2/artifacts/fs/outside.txt",
		"/api/sessions/s2/artifacts/fs/lvl1/lvl2/lvl3/deep.txt",
		"/api/sessions/nope/artifacts/fs/report.html",
	} {
		res := getRes(t, h, path)
		if res.Code != http.StatusNotFound {
			t.Fatalf("%s: code = %d, want 404", path, res.Code)
		}
	}
}

func TestAPIArtifactsWorkdirCaps(t *testing.T) {
	a, sub, h := streamTestApp(t)
	a.artifactsDir = t.TempDir()
	root := t.TempDir()
	dir := filepath.Join(root, "_artifacts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 205; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fsSession(t, sub, root)

	code, body := getJSON(t, h, "/api/sessions/s2/artifacts")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	arts, _ := body["artifacts"].([]any)
	if len(arts) != 200 {
		t.Fatalf("artifacts = %d, want the 200 cap", len(arts))
	}
}
