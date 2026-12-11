package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/EstebanForge/couch-pi/internal/pi"
)

// apiArtifacts lists the session's agent-declared artifacts. Derived
// from the transcript on every call: entries are append-only, so no
// cache can go stale and none is needed.
func (a *app) apiArtifacts(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if _, ok := a.idx.Meta(key); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	arts, err := a.idx.Artifacts(key)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": arts})
}

// apiArtifactFile serves one stored artifact file: html bytes or an
// image the extension copied into the session's artifacts dir. Refs
// are bare names vetted by the derivation, so the join stays inside
// the per-session folder by construction.
func (a *app) apiArtifactFile(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	seq, err := strconv.Atoi(r.PathValue("seq"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	arts, err := a.idx.Artifacts(key)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var art *pi.Artifact
	for i := range arts {
		if arts[i].Seq == seq {
			art = &arts[i]
			break
		}
	}
	if art == nil || len(art.Refs) == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	n := 0
	if r.URL.Query().Has("n") {
		if n, err = strconv.Atoi(r.URL.Query().Get("n")); err != nil || n < 0 || n >= len(art.Refs) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	ref := art.Refs[n]
	if ref != filepath.Base(ref) || strings.Contains(ref, "..") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	path := filepath.Join(a.artifactsDir, pi.SessionUUID(meta), ref)
	data, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	sniff := data
	if len(sniff) > 512 {
		sniff = sniff[:512]
	}
	mime := http.DetectContentType(sniff)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", mime)
	// Artifact files are write-once under generated names; the bytes
	// never change, so the phone can cache forever.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}
