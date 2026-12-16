package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/EstebanForge/pi-couch/internal/git"
)

// The soft lease window: a peer counts while its session file moved
// inside it, or while a live driver still runs it (a long silent tool
// call or a blocked session stops writing but still holds edits).
// Information only, never a lock.
const peerWindow = 30 * time.Minute

// Caps keep one request bounded: five peers rendered, five files each;
// the response carries the unrendered count.
const (
	maxPeers     = 5
	maxPeerFiles = 5
)

// touchedMemo caches one session's repo-relative touched files between
// polls, keyed by the session file's stat stamp: walking a session is
// an O(file) parse that would otherwise re-run every poll and churn
// the index's small tail cache the live transcript shares.
type touchedMemo struct {
	mu    sync.Mutex
	stamp map[string]string
	files map[string][]string
}

var touchedBySession = &touchedMemo{stamp: map[string]string{}, files: map[string][]string{}}

// touchedPathsMemoized: first-touch ordered repo-relative paths, or
// nil when the session cannot be read.
func (a *app) touchedPathsMemoized(key, cwd, base string) []string {
	meta, ok := a.idx.Meta(key)
	if !ok {
		return nil
	}
	st, err := os.Stat(meta.Path)
	if err != nil {
		return nil
	}
	stamp := st.ModTime().Format(time.RFC3339Nano) + "|" + fmtInt(st.Size())
	touchedBySession.mu.Lock()
	defer touchedBySession.mu.Unlock()
	if touchedBySession.stamp[key] == stamp {
		return touchedBySession.files[key]
	}
	raw, err := a.idx.TouchedPaths(key)
	if err != nil {
		return nil
	}
	files := repoRelOrdered(raw, cwd, base)
	touchedBySession.stamp[key] = stamp
	touchedBySession.files[key] = files
	return files
}

func fmtInt(n int64) string {
	return strconv.FormatInt(n, 10)
}

// apiPeers lists the other sessions working in this session's repo and
// still inside the lease window (or driven live), with the files their
// edit and write calls named and the files shared with this session -
// the also-touching signal. Read-only coordination: no locks, no
// messages, the UI only shows it. Known limits, stated in the UI's
// favor: a workspace-root session whose edits land in the repo by
// absolute path counts as a peer, and the touched set is the session's
// cumulative one, not a per-minute activity window.
func (a *app) apiPeers(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	repo, err := git.Toplevel(ctx, meta.Cwd)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"peers": []any{}, "total": 0})
		return
	}
	base, err := filepath.EvalSymlinks(repo)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "gitfail"})
		return
	}
	badges := map[string]string{}
	if a.drv != nil {
		badges, _ = a.drv.DriveStatus(ctx)
	}
	selfRaw := a.touchedPathsMemoized(key, meta.Cwd, base)
	self := relSet(selfRaw, meta.Cwd, base)

	list, err := a.idx.List()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"peers": []any{}, "total": 0})
		return
	}
	peers := make([]map[string]any, 0, maxPeers)
	total := 0
	for _, s := range list {
		if s.Path == meta.Path {
			continue
		}
		status := badges[s.Path]
		live := status == "working" || status == "blocked"
		if time.Since(s.Mtime) > peerWindow && !live {
			continue
		}
		cwd := s.Cwd
		if real, err := filepath.EvalSymlinks(s.Cwd); err == nil {
			cwd = real
		}
		files := a.touchedPathsMemoized(s.Key, cwd, base)
		inside := withinBase(cwd, base)
		if !inside && len(files) == 0 {
			// Works elsewhere: nothing of theirs lands in this repo.
			continue
		}
		total++
		if len(peers) >= maxPeers {
			continue
		}
		peers = append(peers, map[string]any{
			"key":    s.Key,
			"name":   s.Name,
			"status": status,
			"files":  cappedSharedFirst(files, self),
			"shared": sharedOf(files, self),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": peers, "total": total})
}

// cappedSharedFirst: the peer's touched files in first-touch order,
// files the session also touched moved to the front, capped.
func cappedSharedFirst(files []string, self map[string]bool) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		if self[f] {
			out = append(out, f)
		}
	}
	for _, f := range files {
		if !self[f] {
			out = append(out, f)
		}
	}
	if len(out) > maxPeerFiles {
		out = out[:maxPeerFiles]
	}
	return out
}

// sharedOf: the full-set intersection, computed before any cap so the
// also-touching signal survives a file-heavy peer.
func sharedOf(files []string, self map[string]bool) []string {
	shared := []string{}
	for _, f := range files {
		if self[f] {
			shared = append(shared, f)
		}
	}
	return shared
}

// repoRelOrdered resolves touched tool paths to repo-relative names in
// the given order, dropping anything outside the repo. Absolute and
// joined paths resolve through symlinks, so a symlinked workdir still
// matches the repo's real toplevel.
func repoRelOrdered(paths []string, cwd, base string) []string {
	out := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		rel, err := filepath.Rel(base, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	return out
}

func relSet(paths []string, cwd, base string) map[string]bool {
	out := map[string]bool{}
	for _, f := range repoRelOrdered(paths, cwd, base) {
		out[f] = true
	}
	return out
}

// withinBase: the path resolves inside base (symlinks already resolved
// by the caller).
func withinBase(path, base string) bool {
	return path == base || strings.HasPrefix(path, base+string(filepath.Separator))
}
