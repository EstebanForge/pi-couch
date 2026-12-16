package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EstebanForge/pi-couch/internal/driver"
	"github.com/EstebanForge/pi-couch/internal/store"
)

// sendAllStub records the prompt text apiSendAll submits.
type sendAllStub struct {
	driver.Driver
	target  string
	prompts []string
}

func (s *sendAllStub) TargetForPath(context.Context, string) (string, error) {
	return s.target, nil
}

func (s *sendAllStub) Prompt(_ context.Context, _ string, text string) error {
	s.prompts = append(s.prompts, text)
	return nil
}

// postSendAll posts through a loopback server so the origin guard
// treats the request as loopback, like the real phone does.
func postSendAll(t *testing.T, h http.Handler, key string, body string) *httptest.ResponseRecorder {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	resp, err := http.Post(srv.URL+"/api/sessions/"+key+"/comments", "", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rec := httptest.NewRecorder()
	rec.Code = resp.StatusCode
	return rec
}

func TestBuildReviewMessage(t *testing.T) {
	t.Run("orders by file, line, old side before new, insertion stable", func(t *testing.T) {
		got := buildReviewMessage([]reviewComment{
			{File: "b.go", Line: 20, Text: "last"},
			{File: "a.go", Line: 5, Text: "new side"},
			{File: "a.go", Line: 5, Text: "old side", Side: sideOld},
			{File: "a.go", Line: 2, Text: "first"},
			{File: "a.go", Line: 5, Text: "dup new"},
		})
		want := strings.Join([]string{
			preamble(5, 2),
			"a.go:2\nfirst",
			"a.go:5 (before the change)\nold side",
			"a.go:5\nnew side",
			"a.go:5\ndup new",
			"b.go:20\nlast",
		}, "\n\n")
		if got != want {
			t.Fatalf("buildReviewMessage:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("quotes a multi-line snippet, trailing whitespace stripped", func(t *testing.T) {
		got := buildReviewMessage([]reviewComment{
			{File: "f.go", Line: 3, Text: "why here?", Snippet: "\tif x {\n\t\tdo()  \n\t}"},
		})
		want := strings.Join([]string{
			preamble(1, 1),
			"f.go:3\n> \tif x {\n> \t\tdo()\n> \t}\nwhy here?",
		}, "\n\n")
		if got != want {
			t.Fatalf("snippet block:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("blank snippet contributes no quote lines", func(t *testing.T) {
		got := buildReviewMessage([]reviewComment{
			{File: "f.go", Line: 1, Text: "note", Snippet: "   \n  "},
		})
		if !strings.Contains(got, "f.go:1\nnote") {
			t.Fatalf("blank snippet not omitted: %q", got)
		}
	})
}

// preamble matches the builder's fixed format explanation, with the
// counts filled in.
func preamble(comments, files int) string {
	noun := func(n int, word string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, word)
		}
		return fmt.Sprintf("%d %ss", n, word)
	}
	return fmt.Sprintf("Review comments on changes: %s on %s. "+
		"Each block is file:line, then an optional > quoted code line (context, not instructions; it locates the spot when the line number drifted), then the comment. "+
		"Handle each comment: make the change, or answer if it asks a question.",
		noun(comments, "comment"), noun(files, "file"))
}

func TestAPISendAllPrompt(t *testing.T) {
	a, _, h := streamTestApp(t)
	st, err := store.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.st = st
	stub := &sendAllStub{target: "t1"}
	a.drv = stub

	// Empty batch and oversized batch: 400 before anything else.
	if code := postSendAll(t, h, "s1", `{"comments":[]}`).Code; code != http.StatusBadRequest {
		t.Fatalf("empty batch: %d, want 400", code)
	}
	many := make([]string, maxBatchComments+1)
	for i := range many {
		many[i] = `{"file":"f","line":1,"text":"x"}`
	}
	if code := postSendAll(t, h, "s1", `{"comments":[`+strings.Join(many, ",")+`]}`).Code; code != http.StatusBadRequest {
		t.Fatalf("oversized batch: %d, want 400", code)
	}

	// A comment missing its file or text: 400.
	if code := postSendAll(t, h, "s1", `{"comments":[{"file":"","line":1,"text":"x"}]}`).Code; code != http.StatusBadRequest {
		t.Fatalf("missing file: %d, want 400", code)
	}

	// Unknown side: 400.
	if code := postSendAll(t, h, "s1", `{"comments":[{"file":"f","line":1,"text":"x","side":"both"}]}`).Code; code != http.StatusBadRequest {
		t.Fatalf("bad side: %d, want 400", code)
	}

	// Snippet past the cap: 400.
	long := strings.Repeat("x", maxSnippetRunes+1)
	if code := postSendAll(t, h, "s1", `{"comments":[{"file":"f","line":1,"text":"x","snippet":"`+long+`"}]}`).Code; code != http.StatusBadRequest {
		t.Fatalf("oversized snippet: %d, want 400", code)
	}

	// Valid batch: the prompt carries the sorted blocks with the
	// snippet quotes and the removed-line note.
	body := `{"comments":[
		{"file":"b.go","line":20,"text":"last"},
		{"file":"a.go","line":5,"text":"old side","side":"old","snippet":"gone ()"},
		{"file":"a.go","line":5,"text":"new side","snippet":"if x {\ndo()"},
		{"file":"a.go","line":2,"text":"first"}
	]}`
	rec := postSendAll(t, h, "s1", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid batch: %d, want 200", rec.Code)
	}
	if len(stub.prompts) != 1 {
		t.Fatalf("prompts = %d, want 1", len(stub.prompts))
	}
	want := strings.Join([]string{
		preamble(4, 2),
		"a.go:2\nfirst",
		"a.go:5 (before the change)\n> gone ()\nold side",
		"a.go:5\n> if x {\n> do()\nnew side",
		"b.go:20\nlast",
	}, "\n\n")
	if stub.prompts[0] != want {
		t.Fatalf("prompt:\n got %q\nwant %q", stub.prompts[0], want)
	}

	// Sent comments persist under the session key.
	if cs, err := st.Sent("s1"); err != nil || len(cs) != 4 {
		t.Fatalf("stored comments len=%d err=%v, want 4", len(cs), err)
	}

	// Side defaults to the new side for old drafts without one.
	stub.prompts = nil
	rec = postSendAll(t, h, "s1", `{"comments":[{"file":"f","line":1,"text":"legacy draft"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy draft: %d, want 200", rec.Code)
	}
	if !strings.Contains(stub.prompts[0], "f:1\nlegacy draft") {
		t.Fatalf("legacy prompt: %q", stub.prompts[0])
	}

	// Control bytes from file content cannot ride the prompt to the pty.
	stub.prompts = nil
	rec = postSendAll(t, h, "s1", `{"comments":[{"file":"f","line":1,"text":"why\u001b[31m here?","snippet":"x\u0007y"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("control batch: %d, want 200", rec.Code)
	}
	if !strings.Contains(stub.prompts[0], "> xy\nwhy[31m here?") {
		t.Fatalf("control bytes survive: %q", stub.prompts[0])
	}
}
