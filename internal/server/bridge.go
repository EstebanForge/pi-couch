package server

import (
	"encoding/json"
	"net/http"
	"time"
)

// The pi-couch bridge extension (extensions/pi-couch-bridge.ts) posts
// pi's ui_prompt_start / ui_prompt_end events here so the phone can
// show which dialog pi is waiting on - herdr carries the blocked
// status but drops the label. Fire-and-forget on the extension side:
// dialogs expire by TTL when an end event is lost.

const bridgeTTL = 10 * time.Minute

// bridgeClosedTTL stops a heartbeat that was in flight when a dialog
// ended or was replaced from bringing the old entry back.
const bridgeClosedTTL = 2 * time.Minute

// BridgeDialog is one open blocking pi dialog, by session path.
type BridgeDialog struct {
	// ID is the per-dialog id the extension generates at start; the
	// answer endpoint refuses keys unless it still matches. For kind
	// "ask" it is the rpiv tool-call id instead.
	ID    string `json:"id,omitempty"`
	Kind  string `json:"kind"`  // select, confirm, input, editor, custom, ask
	Title string `json:"title"` // dialog title, or the kind when untitled
	// Questions is the rpiv ask_user_question payload (ADR-0009); an
	// ask entry outranks the pane parse, which cannot read the
	// questionnaire.
	Questions []AskQuestion `json:"questions,omitempty"`
}

// AskQuestion is one question of a relayed ask_user_question call.
type AskQuestion struct {
	Question    string      `json:"question"`
	Header      string      `json:"header,omitempty"`
	MultiSelect bool        `json:"multi_select,omitempty"`
	Options     []AskOption `json:"options"`
}

type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type bridgeEntry struct {
	dialog  BridgeDialog
	expires time.Time
}

func bridgeDialogEqual(a, b BridgeDialog) bool {
	if a.ID != b.ID || a.Kind != b.Kind || a.Title != b.Title || len(a.Questions) != len(b.Questions) {
		return false
	}
	for i := range a.Questions {
		qa, qb := a.Questions[i], b.Questions[i]
		if qa.Question != qb.Question || qa.Header != qb.Header || qa.MultiSelect != qb.MultiSelect || len(qa.Options) != len(qb.Options) {
			return false
		}
		for j := range qa.Options {
			if qa.Options[j] != qb.Options[j] {
				return false
			}
		}
	}
	return true
}

// bridgeClosedKey and the tombstone helpers run under bridgeMu.
func bridgeClosedKey(sessionPath, id string) string {
	return sessionPath + "\x00" + id
}

func (a *app) bridgeTombstoneLocked(sessionPath, id string) {
	if id == "" {
		return
	}
	if a.bridgeClosed == nil {
		a.bridgeClosed = map[string]time.Time{}
	}
	now := time.Now()
	if len(a.bridgeClosed) >= 256 {
		for k, exp := range a.bridgeClosed {
			if now.After(exp) {
				delete(a.bridgeClosed, k)
			}
		}
	}
	a.bridgeClosed[bridgeClosedKey(sessionPath, id)] = now.Add(bridgeClosedTTL)
}

func (a *app) bridgeClosedLocked(sessionPath, id string) bool {
	if id == "" {
		return false
	}
	key := bridgeClosedKey(sessionPath, id)
	exp, ok := a.bridgeClosed[key]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(a.bridgeClosed, key)
		return false
	}
	return true
}

// apiBridgeDialog records or clears a dialog. Answers 204; the body is
// tiny and the extension retries nothing.
func (a *app) apiBridgeDialog(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Phase       string `json:"phase"`
		Kind        string `json:"kind"`
		Title       string `json:"title"`
		ID          string `json:"id"`
		SessionPath string `json:"session_path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil || req.SessionPath == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}

	a.bridgeMu.Lock()
	if a.bridge == nil {
		a.bridge = map[string]bridgeEntry{}
	}
	now := time.Now()
	changed := false
	if req.Phase == "start" {
		// Entries key on session path and die by TTL, but paths of dead
		// sessions linger forever; sweep expired ones once the map grows.
		if len(a.bridge) >= 256 {
			for p, e := range a.bridge {
				if now.After(e.expires) {
					delete(a.bridge, p)
				}
			}
		}
		// The rpiv questionnaire mounts through ctx.ui.custom, so its own
		// ui_prompt_start lands just after the ask entry (ADR-0009): a
		// custom start must not downgrade a live ask. Any other kind is a
		// different dialog family and replaces it.
		skip := false
		if e, ok := a.bridge[req.SessionPath]; ok && e.dialog.Kind == "ask" && req.Kind == "custom" && now.Before(e.expires) {
			skip = true
		}
		if !skip && !a.bridgeClosedLocked(req.SessionPath, req.ID) {
			next := BridgeDialog{ID: req.ID, Kind: req.Kind, Title: req.Title}
			old, exists := a.bridge[req.SessionPath]
			if exists && old.dialog.ID != req.ID {
				a.bridgeTombstoneLocked(req.SessionPath, old.dialog.ID)
			}
			switch {
			case !exists || old.dialog.ID != req.ID || !bridgeDialogEqual(old.dialog, next):
				a.bridge[req.SessionPath] = bridgeEntry{dialog: next, expires: now.Add(bridgeTTL)}
				changed = true
			default:
				wasExpired := now.After(old.expires)
				old.expires = now.Add(bridgeTTL)
				a.bridge[req.SessionPath] = old
				changed = wasExpired
			}
		}
	} else {
		if e, ok := a.bridge[req.SessionPath]; ok && (req.ID == "" || e.dialog.ID == req.ID) {
			a.bridgeTombstoneLocked(req.SessionPath, e.dialog.ID)
			delete(a.bridge, req.SessionPath)
			changed = true
		}
	}
	a.bridgeMu.Unlock()
	if changed {
		a.wakeDialog()
	}
	w.WriteHeader(http.StatusNoContent)
}

// bridgeDialog returns the open dialog for a session path, if any.
func (a *app) bridgeDialog(sessionPath string) (BridgeDialog, bool) {
	a.bridgeMu.Lock()
	defer a.bridgeMu.Unlock()
	e, ok := a.bridge[sessionPath]
	if !ok {
		return BridgeDialog{}, false
	}
	if time.Now().After(e.expires) {
		delete(a.bridge, sessionPath)
		return BridgeDialog{}, false
	}
	return e.dialog, true
}
