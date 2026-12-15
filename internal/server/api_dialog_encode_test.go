package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/EstebanForge/pi-couch/internal/dialog"
)

// The SPA's DialogActions has distinct copy per failure mode, so one
// kind must keep mapping to exactly one status and body.
func TestEncodeDialogOutcome(t *testing.T) {
	tests := []struct {
		kind   dialog.Kind
		status int
		body   string
	}{
		{dialog.KindOK, 200, `{"ok":true}`},
		{dialog.KindSendFailed, 502, `{"error":"send failed"}`},
		{dialog.KindBadRequest, 400, `{"error":"bad request"}`},
		{dialog.KindControlChars, 400, `{"error":"control characters are not supported"}`},
		{dialog.KindEditorTooLong, 409, `{"error":"editor too long"}`},
		{dialog.KindRewriteMismatch, 409, `{"error":"rewrite mismatch"}`},
		{dialog.KindRewriteAbandoned, 409, `{"error":"rewrite abandoned"}`},
		{dialog.KindChanged, 409, `{"error":"changed"}`},
		// Anything unmapped is a refusal, never a 200.
		{dialog.Kind(99), 409, `{"error":"changed"}`},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		got := encodeDialogOutcome(rec, dialog.Outcome{Kind: tt.kind})
		if got != tt.status || rec.Code != tt.status {
			t.Fatalf("kind %d: status %d/%d, want %d", tt.kind, got, rec.Code, tt.status)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("kind %d: content-type %q", tt.kind, got)
		}
		if rec.Body.String() != tt.body+"\n" {
			t.Fatalf("kind %d: body %q, want %q", tt.kind, rec.Body.String(), tt.body+"\n")
		}
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("kind %d: body not JSON: %v", tt.kind, err)
		}
	}
}
