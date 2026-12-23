package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(testDiscard{}, nil))
}

func TestBridgeDialogSetAndClear(t *testing.T) {
	a := &app{logger: testLogger()}
	req := httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(
		`{"phase":"start","kind":"editor","title":"Commit message","session_path":"/s/a.jsonl"}`))
	req.Host = "127.0.0.1:8090"
	rec := httptest.NewRecorder()
	a.apiBridgeDialog(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("start: code=%d, want 204", rec.Code)
	}

	d, ok := a.bridgeDialog("/s/a.jsonl")
	if !ok || d.Kind != "editor" || d.Title != "Commit message" {
		t.Fatalf("bridgeDialog = %+v ok=%v", d, ok)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(
		`{"phase":"end","session_path":"/s/a.jsonl"}`))
	req.Host = "127.0.0.1:8090"
	rec = httptest.NewRecorder()
	a.apiBridgeDialog(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("end: code=%d, want 204", rec.Code)
	}
	if _, ok := a.bridgeDialog("/s/a.jsonl"); ok {
		t.Error("dialog should be gone after phase=end")
	}
}

func TestBridgeDialogExpires(t *testing.T) {
	a := &app{logger: testLogger()}
	a.bridgeMu.Lock()
	if a.bridge == nil {
		a.bridge = map[string]bridgeEntry{}
	}
	a.bridge["/s/a.jsonl"] = bridgeEntry{dialog: BridgeDialog{Kind: "select", Title: "Pick"}, expires: time.Now().Add(-time.Second)}
	a.bridgeMu.Unlock()

	if _, ok := a.bridgeDialog("/s/a.jsonl"); ok {
		t.Error("expired dialog must not surface")
	}
}

func TestBridgeDialogBadBody(t *testing.T) {
	a := &app{logger: testLogger()}
	req := httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(`{`))
	req.Host = "127.0.0.1:8090"
	rec := httptest.NewRecorder()
	a.apiBridgeDialog(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d, want 400", rec.Code)
	}
}

// A heartbeat re-posts the same open dialog; the server extends its
// expiry instead of treating it as a new dialog.
func TestBridgeHeartbeatExtendsExpiry(t *testing.T) {
	a := &app{logger: testLogger()}
	start := func() {
		req := httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(
			`{"phase":"start","kind":"confirm","title":"Allow edit?","id":"d1","session_path":"/s/a.jsonl"}`))
		req.Host = "127.0.0.1:8090"
		rec := httptest.NewRecorder()
		a.apiBridgeDialog(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("start: code=%d, want 204", rec.Code)
		}
	}
	start()
	a.bridgeMu.Lock()
	short := time.Now().Add(time.Minute)
	a.bridge["/s/a.jsonl"] = bridgeEntry{dialog: a.bridge["/s/a.jsonl"].dialog, expires: short}
	a.bridgeMu.Unlock()

	start()
	a.bridgeMu.Lock()
	got := a.bridge["/s/a.jsonl"].expires
	a.bridgeMu.Unlock()
	if !got.After(short.Add(time.Minute)) {
		t.Fatalf("expires = %v, want refreshed past %v", got, short)
	}
}

// A heartbeat that was in flight when the dialog ended must not bring
// the closed dialog back.
func TestBridgeLateHeartbeatAfterEndDoesNotResurrect(t *testing.T) {
	a := &app{logger: testLogger()}
	post := func(body string) {
		req := httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(body))
		req.Host = "127.0.0.1:8090"
		rec := httptest.NewRecorder()
		a.apiBridgeDialog(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("post: code=%d, want 204", rec.Code)
		}
	}
	startBody := `{"phase":"start","kind":"confirm","title":"Allow edit?","id":"d1","session_path":"/s/a.jsonl"}`
	post(startBody)
	post(`{"phase":"end","id":"d1","session_path":"/s/a.jsonl"}`)
	post(startBody)
	if _, ok := a.bridgeDialog("/s/a.jsonl"); ok {
		t.Fatal("late heartbeat resurrected the closed dialog")
	}
}

// A replaced dialog's heartbeat must not overwrite the replacement.
func TestBridgeReplacedDialogHeartbeatIgnored(t *testing.T) {
	a := &app{logger: testLogger()}
	post := func(body string) {
		req := httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(body))
		req.Host = "127.0.0.1:8090"
		rec := httptest.NewRecorder()
		a.apiBridgeDialog(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("post: code=%d, want 204", rec.Code)
		}
	}
	post(`{"phase":"start","kind":"confirm","title":"One","id":"d1","session_path":"/s/a.jsonl"}`)
	post(`{"phase":"start","kind":"select","title":"Two","id":"d2","session_path":"/s/a.jsonl"}`)
	post(`{"phase":"start","kind":"confirm","title":"One","id":"d1","session_path":"/s/a.jsonl"}`)
	d, ok := a.bridgeDialog("/s/a.jsonl")
	if !ok || d.ID != "d2" {
		t.Fatalf("dialog = %+v ok=%v, want d2", d, ok)
	}
}

// A same-id heartbeat after the entry expired is a recovery, not a stale post.
func TestBridgeHeartbeatRecoversAfterExpiry(t *testing.T) {
	a := &app{logger: testLogger()}
	post := func() {
		req := httptest.NewRequest(http.MethodPost, "/api/bridge/dialog", strings.NewReader(
			`{"phase":"start","kind":"confirm","title":"Allow edit?","id":"d1","session_path":"/s/a.jsonl"}`))
		req.Host = "127.0.0.1:8090"
		rec := httptest.NewRecorder()
		a.apiBridgeDialog(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("start: code=%d, want 204", rec.Code)
		}
	}
	post()
	a.bridgeMu.Lock()
	a.bridge["/s/a.jsonl"] = bridgeEntry{dialog: a.bridge["/s/a.jsonl"].dialog, expires: time.Now().Add(-time.Second)}
	a.bridgeMu.Unlock()
	if _, ok := a.bridgeDialog("/s/a.jsonl"); ok {
		t.Fatal("setup: expired entry must be hidden")
	}
	post()
	if d, ok := a.bridgeDialog("/s/a.jsonl"); !ok || d.ID != "d1" {
		t.Fatalf("heartbeat did not recover expired dialog: %+v ok=%v", d, ok)
	}
}
