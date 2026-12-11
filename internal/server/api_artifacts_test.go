package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
