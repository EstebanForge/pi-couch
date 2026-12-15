package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// geminiCall records one generateContent request the enhancer sent.
type geminiCall struct {
	path     string
	key      string
	role     string
	sysText  string
	userText string
	think    string
	temp     float64
}

// fakeGemini answers generateContent and records what the enhancer sent.
func fakeGemini(t *testing.T, status int, body string, calls *[]geminiCall) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			SystemInstruction struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"systemInstruction"`
			Contents []struct {
				Role  string `json:"role"`
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"contents"`
			GenerationConfig struct {
				Temperature    float64 `json:"temperature"`
				ThinkingConfig struct {
					ThinkingLevel string `json:"thinkingLevel"`
				} `json:"thinkingConfig"`
			} `json:"generationConfig"`
		}
		_ = json.Unmarshal(raw, &req)
		call := geminiCall{path: r.URL.Path, key: r.Header.Get("x-goog-api-key")}
		if len(req.SystemInstruction.Parts) > 0 {
			call.sysText = req.SystemInstruction.Parts[0].Text
		}
		if len(req.Contents) > 0 {
			call.role = req.Contents[0].Role
			if len(req.Contents[0].Parts) > 0 {
				call.userText = req.Contents[0].Parts[0].Text
			}
		}
		call.think = req.GenerationConfig.ThinkingConfig.ThinkingLevel
		call.temp = req.GenerationConfig.Temperature
		if calls != nil {
			*calls = append(*calls, call)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func geminiResponse(text string) string {
	return `{"candidates":[{"content":{"parts":[{"text":` + jsonQuote(text) + `}]}}]}`
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func testEnhancer(base string) *dictateEnhancer {
	return &dictateEnhancer{
		client: &http.Client{Timeout: 5 * time.Second},
		base:   base,
		model:  "gemini-3.5-flash-lite",
		prompt: "CLEAN THE TEXT",
		key:    "test-key",
	}
}

func TestDictateEnhancerPolish(t *testing.T) {
	var calls []geminiCall
	gs := fakeGemini(t, http.StatusOK, geminiResponse("hello there"), &calls)
	defer gs.Close()
	e := testEnhancer(gs.URL)
	got, err := e.polish(context.Background(), "uh hello   there")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello there" {
		t.Fatalf("polished %q", got)
	}
	if len(calls) != 1 {
		t.Fatalf("calls %d, want 1", len(calls))
	}
	c := calls[0]
	if !strings.HasSuffix(c.path, "/models/gemini-3.5-flash-lite:generateContent") {
		t.Fatalf("path %q", c.path)
	}
	if c.key != "test-key" {
		t.Fatalf("api key header %q", c.key)
	}
	if c.sysText != "CLEAN THE TEXT" {
		t.Fatalf("systemInstruction %q", c.sysText)
	}
	if c.role != "user" || c.userText != "uh hello   there" {
		t.Fatalf("contents %q %q", c.role, c.userText)
	}
	if c.think != "MINIMAL" {
		t.Fatalf("thinkingLevel %q", c.think)
	}
	if c.temp != 0 {
		t.Fatalf("temperature %v", c.temp)
	}
}

func TestDictateEnhancerServerErrorFallsBack(t *testing.T) {
	gs := fakeGemini(t, http.StatusInternalServerError, `{"error":{"message":"boom"}}`, nil)
	defer gs.Close()
	e := testEnhancer(gs.URL)
	got, err := e.polish(context.Background(), "raw text")
	if err == nil {
		t.Fatal("want error")
	}
	if got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestDictateEnhancerEmptyCandidatesFallsBack(t *testing.T) {
	gs := fakeGemini(t, http.StatusOK, `{"candidates":[]}`, nil)
	defer gs.Close()
	e := testEnhancer(gs.URL)
	if _, err := e.polish(context.Background(), "raw text"); err == nil {
		t.Fatal("want error for empty candidates")
	}
}

func TestDictateEnhancerJoinsTextParts(t *testing.T) {
	gs := fakeGemini(t, http.StatusOK, `{"candidates":[{"content":{"parts":[{"text":"a"},{"text":"b"}]}}]}`, nil)
	defer gs.Close()
	e := testEnhancer(gs.URL)
	got, err := e.polish(context.Background(), "raw text")
	if err != nil {
		t.Fatal(err)
	}
	if got != "ab" {
		t.Fatalf("got %q", got)
	}
}

func TestDictatePromptFileAutoCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dictate-prompt.md")
	e, err := newDictateEnhancer("gemini-3.5-flash-lite", path, "k")
	if err != nil {
		t.Fatal(err)
	}
	if e.prompt != string(dictatePromptTemplate) {
		t.Fatal("prompt not the template")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(dictatePromptTemplate) {
		t.Fatal("file not the template")
	}
}

func TestDictatePromptFileUntouchedWhenPresent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dictate-prompt.md")
	if err := os.WriteFile(path, []byte("user prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := newDictateEnhancer("gemini-3.5-flash-lite", path, "k")
	if err != nil {
		t.Fatal(err)
	}
	if e.prompt != "user prompt" {
		t.Fatalf("prompt %q", e.prompt)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "user prompt" {
		t.Fatal("user file was overwritten")
	}
}

func TestDictateEnhancerGuards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dictate-prompt.md")
	if e, err := newDictateEnhancer("m", path, ""); err == nil || e != nil {
		t.Fatal("empty key must disable the enhancer")
	}
	if e, err := newDictateEnhancer("", path, "k"); err == nil || e != nil {
		t.Fatal("empty model must fail loud")
	}
	if err := os.WriteFile(path, []byte("   "), 0o644); err != nil {
		t.Fatal(err)
	}
	if e, err := newDictateEnhancer("m", path, "k"); err == nil || e != nil {
		t.Fatal("blank prompt file must fail loud")
	}
}

// enhanceApp is dictateApp plus an enhancer pointed at the fake Gemini.
func enhanceApp(t *testing.T, sidecar, gemini string) (*app, http.Handler) {
	t.Helper()
	a, _, h := streamTestApp(t)
	a.accessToken = "tok"
	a.dictateAddr = sidecar
	a.dictateEnhance = testEnhancer(gemini)
	return a, h
}

func TestDictateRelayEnhancesText(t *testing.T) {
	var calls []geminiCall
	gs := fakeGemini(t, http.StatusOK, geminiResponse("hello there"), &calls)
	defer gs.Close()
	ss := fakeSidecar(t, http.StatusOK, `{"text":"uh hello   there"}`, nil)
	defer ss.Close()
	a, h := enhanceApp(t, ss.URL, gs.URL)
	rec := dictateReq(t, a, h, http.MethodPost, wav16k(100))
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != `{"text":"hello there"}` {
		t.Fatalf("body %s", rec.Body.String())
	}
	if len(calls) != 1 {
		t.Fatalf("gemini calls %d", len(calls))
	}
}

func TestDictateRelayEnhanceFallsBack(t *testing.T) {
	gs := fakeGemini(t, http.StatusInternalServerError, `{"error":"boom"}`, nil)
	defer gs.Close()
	ss := fakeSidecar(t, http.StatusOK, `{"text":"raw text"}`, nil)
	defer ss.Close()
	a, h := enhanceApp(t, ss.URL, gs.URL)
	rec := dictateReq(t, a, h, http.MethodPost, wav16k(100))
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != `{"text":"raw text"}` {
		t.Fatalf("body %s", rec.Body.String())
	}
}

func TestDictateRelayEnhanceSkipsBlank(t *testing.T) {
	var calls []geminiCall
	gs := fakeGemini(t, http.StatusOK, geminiResponse("x"), &calls)
	defer gs.Close()
	ss := fakeSidecar(t, http.StatusOK, `{"text":"   "}`, nil)
	defer ss.Close()
	a, h := enhanceApp(t, ss.URL, gs.URL)
	rec := dictateReq(t, a, h, http.MethodPost, wav16k(100))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"text":"   "}` {
		t.Fatalf("code %d body %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 0 {
		t.Fatalf("gemini called %d times for blank text", len(calls))
	}
}

func TestDictateRelayEnhanceOnlyOnSidecarOK(t *testing.T) {
	var calls []geminiCall
	gs := fakeGemini(t, http.StatusOK, geminiResponse("x"), &calls)
	defer gs.Close()
	ss := fakeSidecar(t, http.StatusUnsupportedMediaType, "want 16kHz mono s16", nil)
	defer ss.Close()
	a, h := enhanceApp(t, ss.URL, gs.URL)
	rec := dictateReq(t, a, h, http.MethodPost, []byte("junk"))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code %d", rec.Code)
	}
	if len(calls) != 0 {
		t.Fatalf("gemini called on sidecar error: %d", len(calls))
	}
}
