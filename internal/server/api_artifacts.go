package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/EstebanForge/pi-couch/internal/pi"
)

// apiArtifacts lists the session's artifacts: the transcript-declared
// ones first, then the workdir _artifacts folder (ADR-0017 amendment
// 2026-12-15). Derived on every call: nothing cached can go stale.
// Rows hidden by a phone delete (archived marker or workdir archive
// move) stay out.
func (a *app) apiArtifacts(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	arts, err := a.idx.Artifacts(key)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	uuid := pi.SessionUUID(meta)
	kept := make([]pi.Artifact, 0, len(arts))
	for _, art := range arts {
		if art.ID != "" {
			if _, err := os.Lstat(filepath.Join(a.artifactsDir, uuid, archivedDirName, art.ID)); err == nil {
				continue
			}
		}
		kept = append(kept, art)
	}
	kept = append(kept, a.fsArtifacts(meta.Cwd)...)
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": kept})
}

// archivedDirName parks a hidden declared artifact: its stored refs
// move here beside a zero-byte marker named for the declaration's id,
// so ref-less kinds (markdown, url) hide the same way. The retention
// sweep owns the whole session folder and ages it out as before.
const archivedDirName = "archived"

// apiArtifactHide archives one artifact: a declared one parks its
// stored bytes under the session's archived/ folder, a workdir file
// moves into _artifacts/archive/ — the folder the herdr-limon
// artifacts mod's CLI skips too, so one move hides the row on both
// surfaces. Nothing is unlinked; the marker or the move is the whole
// tombstone.
func (a *app) apiArtifactHide(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "badrequest"})
		return
	}
	if strings.HasPrefix(req.ID, "fs:") {
		if err := a.archiveFsArtifact(meta.Cwd, strings.TrimPrefix(req.ID, "fs:")); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	arts, err := a.idx.Artifacts(key)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	var art *pi.Artifact
	for i := range arts {
		if arts[i].ID == req.ID {
			art = &arts[i]
			break
		}
	}
	if art == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	if err := a.archiveDeclaredArtifact(meta, art); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "archive"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// imageMime allowlist: only real images serve from kind=images, so an
// html payload misnamed .png can never ride an img ref as text/html.
var imageMime = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"image/bmp":  true,
}

// apiArtifactFile serves one stored artifact file. The ref rides the
// URL, so the immutable cache keys on the stored name (write-once)
// instead of a seq that a rewind can renumber. Every response carries
// CSP sandbox: an html artifact opened as a top-level page gets an
// opaque origin and cannot touch the couch token or /api.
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
	ref := r.PathValue("ref")
	if !pi.ArtifactRefSafe(ref) {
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
	if art == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	known := false
	for _, name := range art.Refs {
		if name == ref {
			known = true
			break
		}
	}
	if !known {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var mime string
	switch art.Kind {
	case "html":
		// typed by the declaration, not sniffed: pages starting with
		// <svg or <?xml sniff to text/plain and render as source
		mime = "text/html; charset=utf-8"
	case "images":
		f, err := os.Open(filepath.Join(a.artifactsDir, pi.SessionUUID(meta), ref))
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer f.Close()
		head := make([]byte, 512)
		n, _ := f.Read(head)
		f.Seek(0, 0)
		sniffed := http.DetectContentType(head[:n])
		if !imageMime[sniffed] {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		serveArtifact(w, r, ref, f, sniffed, true)
		return
	default:
		// markdown and url have no stored bytes
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	f, err := os.Open(filepath.Join(a.artifactsDir, pi.SessionUUID(meta), ref))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	serveArtifact(w, r, ref, f, mime, true)
}

func serveArtifact(w http.ResponseWriter, r *http.Request, ref string, f *os.File, mime string, immutable bool) {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts")
	w.Header().Set("Content-Type", mime)
	if immutable {
		// Artifact files are write-once under uuid names; the phone can cache forever.
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		// Workdir files are the skill's to edit: revalidate before reuse.
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(w, r, ref, st.ModTime(), f)
}
