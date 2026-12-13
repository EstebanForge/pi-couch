package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/EstebanForge/couch-pi/internal/git"
)

// Repo discovery for non-repo session cwds (plan R1-R3): a folder of
// checkouts scans into a picker, the pick rides ?repo= on the changes
// and log reads, and every picked path is jailed under the session cwd.

// pickedRepo validates a client-chosen repo path: absolute, resolving
// (symlinks included) inside the session cwd, and actually a repo. It
// returns the path as given, so the client's pin stays stable.
func pickedRepo(cwd, want string) (string, bool) {
	if want == "" || !filepath.IsAbs(want) {
		return "", false
	}
	real, err := filepath.EvalSymlinks(want)
	if err != nil {
		return "", false
	}
	base, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", false
	}
	if real != base && !strings.HasPrefix(real, base+string(filepath.Separator)) {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(want, ".git")); err != nil {
		return "", false
	}
	return want, true
}

// sessionRepo resolves the repo a changes/log read should target: the
// picked ?repo= when present and legal, else the cwd's toplevel.
// Picked-but-invalid is a 400, not a silent fallback, so a stale pin
// surfaces instead of quietly reading the wrong tree.
func (a *app) sessionRepo(w http.ResponseWriter, r *http.Request, key string) (string, bool) {
	meta, ok := a.idx.Meta(key)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return "", false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if want := r.URL.Query().Get("repo"); want != "" {
		p, ok := pickedRepo(meta.Cwd, want)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "badrepo"})
			return "", false
		}
		return p, true
	}
	repo, err := git.Toplevel(ctx, meta.Cwd)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"repo": false, "branch": "", "files": []changeFile{}})
		return "", false
	}
	return repo, true
}

// apiRepos answers GET /api/sessions/{key}/repos with the repositories
// found under the session cwd. An empty list means nothing to pick.
func (a *app) apiRepos(w http.ResponseWriter, r *http.Request) {
	meta, ok := a.idx.Meta(r.PathValue("key"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	hits, err := git.ChildRepos(ctx, meta.Cwd)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "scanfail"})
		return
	}
	if hits == nil {
		hits = []git.RepoHit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": hits})
}

// apiLog answers GET /api/sessions/{key}/log?repo=&limit= with the
// picked repo's commit history (plan R10). The repo is required: the
// client always knows repoPath by the time history is reachable.
func (a *app) apiLog(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("repo") == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "badrepo"})
		return
	}
	repo, ok := a.sessionRepo(w, r, r.PathValue("key"))
	if !ok {
		return
	}
	limit := 30
	if n := r.URL.Query().Get("limit"); n != "" {
		if v, err := strconv.Atoi(n); err == nil {
			limit = v
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	commits, err := git.Log(ctx, repo, limit)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "gitfail"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commits": commits})
}
