package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/EstebanForge/pi-couch/internal/dialog"
)

// apiDialogAnswer answers a pi dialog from the phone: decode, meta
// lookup, one verify-then-fire attempt inside internal/dialog (id
// gate, claim lifecycle, pane re-reads), then the Outcome encoded
// back onto the wire.
func (a *app) apiDialogAnswer(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	var req struct {
		ID     string `json:"id"`
		Answer string `json:"answer"`
		Text   string `json:"text"`
		Was    string `json:"was"`
	}
	start := time.Now()
	status, cause := http.StatusOK, ""
	defer func() {
		// The refusal gates log causes, but this wide event is the one
		// line that proves a request was received at all and what came
		// of it - without it an empty journal cannot separate a silent
		// refusal from a request that never arrived.
		a.logger.Info("dialog answer", "status", status, "cause", cause,
			"dur_ms", time.Since(start).Milliseconds(),
			"req_id", req.ID, "answer", req.Answer, "session", key)
	}()
	// 64KB, the repo-wide reader cap: an editor-kind dialog serves
	// pi's whole draft as the card body and a plain confirm echoes it
	// back as text, so the old 4KB cap rejected big commit messages
	// before the answer pipeline ever ran.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || req.Answer == "" {
		status = http.StatusBadRequest
		if errors.As(err, new(*http.MaxBytesError)) {
			cause = "body too large"
		}
		writeJSON(w, status, map[string]string{"error": "bad request"})
		return
	}
	meta, ok := a.idx.Meta(key)
	if !ok {
		status = http.StatusNotFound
		writeJSON(w, status, map[string]string{"error": "notfound"})
		return
	}
	out := a.dialogMod.Answer(r.Context(), meta.Path, dialog.Request{ID: req.ID, Answer: req.Answer, Text: req.Text, Was: req.Was})
	cause = out.Cause
	status = encodeDialogOutcome(w, out)
}

// encodeDialogOutcome maps the module's outcome vocabulary back onto
// the wire: one kind, one status, one JSON body, byte-identical to
// the pre-module responses (the SPA's DialogActions has distinct copy
// per failure mode).
func encodeDialogOutcome(w http.ResponseWriter, out dialog.Outcome) int {
	switch out.Kind {
	case dialog.KindOK:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return http.StatusOK
	case dialog.KindSendFailed:
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "send failed"})
		return http.StatusBadGateway
	case dialog.KindBadRequest:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return http.StatusBadRequest
	case dialog.KindControlChars:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "control characters are not supported"})
		return http.StatusBadRequest
	case dialog.KindEditorTooLong:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "editor too long"})
		return http.StatusConflict
	case dialog.KindRewriteMismatch:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "rewrite mismatch"})
		return http.StatusConflict
	case dialog.KindRewriteAbandoned:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "rewrite abandoned"})
		return http.StatusConflict
	}
	writeJSON(w, http.StatusConflict, map[string]string{"error": "changed"})
	return http.StatusConflict
}
