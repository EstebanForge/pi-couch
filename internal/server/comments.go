package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/EstebanForge/pi-couch/internal/driver"
	"github.com/EstebanForge/pi-couch/internal/store"
)

const maxBatchComments = 50

// stripControls removes C0 control bytes (keeping tab and newline) so
// file content quoted into the prompt cannot carry terminal escape
// sequences to the pty.
func stripControls(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' {
			return -1
		}
		if r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// sendAllInput is the island's Send All payload.
type sendAllInput struct {
	Comments []struct {
		File    string `json:"file"`
		Line    int    `json:"line"`
		Text    string `json:"text"`
		Side    string `json:"side"`
		Snippet string `json:"snippet"`
	} `json:"comments"`
}

// sendAll formats the tray into one review prompt, submits it as a
// prompt, and only then records it as sent. A failed or undriven
// send persists nothing, so the device tray stays the source of truth.
func (a *app) apiSendAll(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var in sendAllInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if len(in.Comments) == 0 || len(in.Comments) > maxBatchComments {
		http.Error(w, "empty or oversized batch", http.StatusBadRequest)
		return
	}
	batch := make([]reviewComment, 0, len(in.Comments))
	for _, c := range in.Comments {
		body := strings.TrimSpace(c.Text)
		file := strings.TrimSpace(c.File)
		if body == "" || file == "" {
			http.Error(w, "comment missing file or text", http.StatusBadRequest)
			return
		}
		side := reviewSide(c.Side)
		if side == "" {
			side = sideNew
		}
		if side != sideNew && side != sideOld {
			http.Error(w, "comment side must be old or new", http.StatusBadRequest)
			return
		}
		snippet := strings.TrimRight(stripControls(c.Snippet), " \t\r\n")
		if len([]rune(snippet)) > maxSnippetRunes {
			http.Error(w, "comment snippet too long", http.StatusBadRequest)
			return
		}
		batch = append(batch, reviewComment{File: file, Line: c.Line, Text: stripControls(body), Side: side, Snippet: snippet})
	}
	prompt := buildReviewMessage(batch)

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if a.drv == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "notdriven"})
		return
	}
	target, err := a.drv.TargetForPath(ctx, meta.Path)
	if err != nil {
		if errors.Is(err, driver.ErrNotDriven) || errors.Is(err, driver.ErrUnsynced) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "notdriven"})
		} else {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "target"})
		}
		return
	}
	if err := a.drv.Prompt(ctx, target, prompt); err != nil {
		slog.Error("send comments prompt", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "prompt"})
		return
	}
	sent := make([]store.Comment, len(batch))
	for i, c := range batch {
		sent[i] = store.Comment{File: c.File, Line: c.Line, Body: c.Text, Side: string(c.Side), Snippet: c.Snippet}
	}
	if err := a.st.Append(meta.Key, sent); err != nil {
		// The agent got the prompt; record the failure but report success
		// so the tray clears and the user does not double-send.
		slog.Error("persist sent comments", "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
