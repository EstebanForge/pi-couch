package pi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// artifactCallLine builds an assistant entry carrying one artifact
// tool call with the given raw arguments JSON.
func artifactCallLine(id, parent, callID, args string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","timestamp":"2026-10-10T12:00:02.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"` + callID + `","name":"artifact","arguments":` + args + `}],"timestamp":1760000002000}}`
}

// artifactResultLine builds the artifact tool's result entry. The refs
// JSON is what the extension writes as its result text.
func artifactResultLine(id, parent, callID, refsJSON string) string {
	textRaw, _ := json.Marshal(refsJSON)
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","timestamp":"2026-10-10T12:00:03.000Z","message":{"role":"toolResult","toolName":"artifact","toolCallId":"` + callID + `","content":[{"type":"text","text":` + string(textRaw) + `}],"timestamp":1760000003000}}`
}

func mustQuote(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// writeArtifactSession prepares the session dir then writes the lines.
func writeArtifactSession(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSession(t, path, lines...)
}

func firstArtifact(t *testing.T, arts []Artifact, kind string) Artifact {
	t.Helper()
	for _, a := range arts {
		if a.Kind == kind {
			return a
		}
	}
	t.Fatalf("no %s artifact in %d", kind, len(arts))
	return Artifact{}
}

func TestArtifactsMarkdownRoundtrip(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{
		"title":   "Migration plan",
		"kind":    "markdown",
		"content": "# Plan\n\nStep one.",
	})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true})))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(arts))
	}
	a := arts[0]
	if a.Kind != "markdown" || a.Title != "Migration plan" {
		t.Fatalf("kind=%q title=%q", a.Kind, a.Title)
	}
	if a.Content != "# Plan\n\nStep one." {
		t.Fatalf("content = %q", a.Content)
	}
	if len(a.Refs) != 0 {
		t.Fatalf("refs = %v, want none", a.Refs)
	}
	if a.Time != 1760000002000 {
		t.Fatalf("time = %d", a.Time)
	}
	if a.ID != "tc1" {
		t.Fatalf("id = %q, want the toolCall block id", a.ID)
	}
}

func TestArtifactsHTMLRefsFromResult(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{
		"title": "Dashboard",
		"kind":  "html",
		"file":  "/home/u/proj/dashboard.html",
	})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true, "refs": []string{"dashboard-ab12.html"}})))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	a := firstArtifact(t, arts, "html")
	if a.Title != "Dashboard" || a.Content != "" {
		t.Fatalf("title=%q content=%q", a.Title, a.Content)
	}
	if len(a.Refs) != 1 || a.Refs[0] != "dashboard-ab12.html" {
		t.Fatalf("refs = %v", a.Refs)
	}
}

func TestArtifactsURLKindCarriesAddress(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{
		"title": "Deploy preview",
		"kind":  "url",
		"url":   "https://preview.example.com/report",
	})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true})))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	a := firstArtifact(t, arts, "url")
	if a.Title != "Deploy preview" || a.URL != "https://preview.example.com/report" {
		t.Fatalf("title=%q url=%q", a.Title, a.URL)
	}
	if len(a.Refs) != 0 {
		t.Fatalf("refs = %v, want none", a.Refs)
	}
}

func TestArtifactsURLInvalidAddressSkipped(t *testing.T) {
	// The panel opens declared links on the viewing device, so only
	// absolute http(s) addresses derive an artifact: javascript:, other
	// schemes, hostless and oversized strings are not our contract.
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	bad := []string{
		"javascript:alert(1)",
		"ftp://example.com/x",
		"https://",
		"https://example.com/" + strings.Repeat("a", 2048),
		"",
	}
	lines := []string{headerLine, msgLine("b", "", "first")}
	for i, u := range bad {
		cid := fmt.Sprintf("tc%d", i)
		args := mustQuote(t, map[string]any{"title": "Link", "kind": "url", "url": u})
		lines = append(lines,
			artifactCallLine(fmt.Sprintf("c%d", i), "b", cid, args),
			artifactResultLine(fmt.Sprintf("d%d", i), fmt.Sprintf("c%d", i), cid, mustQuote(t, map[string]any{"ok": true})))
	}
	writeArtifactSession(t, path, lines...)

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 0 {
		t.Fatalf("arts = %d, want 0", len(arts))
	}
}

func TestArtifactsImagesMultipleRefs(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{
		"title": "Login flow shots",
		"kind":  "images",
		"files": []string{"/tmp/1.png", "/tmp/2.png", "/tmp/3.png"},
	})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true, "refs": []string{"img-0.png", "img-1.png", "img-2.png"}})))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	a := firstArtifact(t, arts, "images")
	if len(a.Refs) != 3 {
		t.Fatalf("refs = %v, want 3", a.Refs)
	}
}

func TestArtifactsUnpairedCall(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{"title": "Pending", "kind": "markdown", "content": "draft"})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(arts))
	}
	if len(arts[0].Refs) != 0 {
		t.Fatalf("refs = %v, want none", arts[0].Refs)
	}
}

func TestArtifactsTolerant(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	goodArgs := mustQuote(t, map[string]any{"title": "Good", "kind": "markdown", "content": "x"})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		// unknown kind
		artifactCallLine("c", "b", "tc1", mustQuote(t, map[string]any{"title": "Bad", "kind": "video"})),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true})),
		// malformed arguments
		artifactCallLine("e", "d", "tc2", `{"title": 42, "kind": ]}`),
		artifactResultLine("f", "e", "tc2", mustQuote(t, map[string]any{"ok": true})),
		// non-artifact tool call must not surface
		`{"type":"message","id":"g","parentId":"f","timestamp":"2026-10-10T12:00:04.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc3","name":"read","arguments":{"path":"/x"}}],"timestamp":1760000004000}`,
		// result whose call never happened must not crash
		artifactResultLine("h", "g", "tc9", mustQuote(t, map[string]any{"ok": true, "refs": []string{"ghost.html"}})),
		// refs with path separators are dropped, clean ones kept
		artifactCallLine("i", "h", "tc4", goodArgs),
		artifactResultLine("j", "i", "tc4", mustQuote(t, map[string]any{"ok": true, "refs": []string{"../evil.html", "sub/dir.html", "clean.html"}})),
	)

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 1 {
		t.Fatalf("artifacts = %d, want 1 (only the clean markdown)", len(arts))
	}
	if len(arts[0].Refs) != 1 || arts[0].Refs[0] != "clean.html" {
		t.Fatalf("refs = %v", arts[0].Refs)
	}
}

func TestArtifactsSeqParity(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{"title": "P", "kind": "markdown", "content": "x"})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true})),
		msgLine("e", "d", "second"))

	ix := NewIndex(dir)
	_, items, err := ix.Transcript("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	var callSeq = -1
	for _, it := range items {
		if it.Kind == "tool_call" && it.ToolName == "artifact" {
			callSeq = it.Seq
		}
	}
	if callSeq < 0 {
		t.Fatal("no artifact tool_call in transcript")
	}
	if arts[0].Seq != callSeq {
		t.Fatalf("artifact seq = %d, transcript tool_call seq = %d", arts[0].Seq, callSeq)
	}
}

func TestSessionUUID(t *testing.T) {
	cases := map[string]string{
		"2026-12-11T02-17-54-689Z_01a262e4-8b00-75e9-a17c-7feacd3a7997.jsonl": "01a262e4-8b00-75e9-a17c-7feacd3a7997",
		"s1.jsonl": "s1",
	}
	for name, want := range cases {
		if got := SessionUUID(SessionMeta{Path: "/x/y/" + name}); got != want {
			t.Errorf("SessionUUID(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestArtifactsEmpty(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"))
	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 0 {
		t.Fatalf("artifacts = %d, want 0", len(arts))
	}
	if _, err := ix.Artifacts("nope"); err == nil {
		t.Fatal("unknown key must error")
	}
}

// A failed assistant turn appends an error item after the blocks; the
// error item must not shift later artifact seqs (parity with the
// transcript render).
func TestArtifactsSeqParityFailedTurn(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{"title": "P", "kind": "markdown", "content": "x"})
	errTurn := `{"type":"message","id":"c","parentId":"b","timestamp":"2026-10-10T12:00:02.000Z","message":{"role":"assistant","stopReason":"error","content":[{"type":"toolCall","id":"tc1","name":"artifact","arguments":` + args + `}],"errorMessage":"provider exploded","timestamp":1760000002000}}`
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"), errTurn,
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": true})),
		msgLine("e", "d", "second"))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(arts))
	}
	_, items, err := ix.Transcript("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	callSeq := -1
	for _, it := range items {
		if it.Kind == "tool_call" && it.ToolName == "artifact" {
			callSeq = it.Seq
		}
	}
	if arts[0].Seq != callSeq {
		t.Fatalf("artifact seq = %d, transcript tool_call seq = %d", arts[0].Seq, callSeq)
	}
}

// A failed declaration (extension replied ok:false) must not surface
// as an empty panel entry.
func TestArtifactsDropsFailedDeclarations(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sess")
	path := filepath.Join(sub, "s1.jsonl")
	args := mustQuote(t, map[string]any{"title": "Broken", "kind": "html", "file": "/x/y.html"})
	writeArtifactSession(t, path, headerLine, msgLine("b", "", "first"),
		artifactCallLine("c", "b", "tc1", args),
		artifactResultLine("d", "c", "tc1", mustQuote(t, map[string]any{"ok": false, "error": "store_failed"})),
		artifactCallLine("e", "d", "tc2", mustQuote(t, map[string]any{"title": "Good", "kind": "markdown", "content": "ok"})))

	ix := NewIndex(dir)
	arts, err := ix.Artifacts("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 1 || arts[0].Title != "Good" {
		t.Fatalf("artifacts = %+v, want only the good one", arts)
	}
}
