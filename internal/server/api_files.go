package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/EstebanForge/pi-couch/internal/browse"
	"github.com/EstebanForge/pi-couch/internal/git"
)

// changeFile is the wire shape of one git.FileChange row.
type changeFile struct {
	Path    string `json:"path"`
	Staged  string `json:"staged"`
	Work    string `json:"work"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary"`
	Label   string `json:"label"`
}

func wireFiles(files []git.FileChange) []changeFile {
	out := make([]changeFile, len(files))
	for i, f := range files {
		out[i] = changeFile{
			Path: f.Path, Staged: f.Staged, Work: f.Work,
			Added: f.Added, Deleted: f.Deleted, Binary: f.Binary,
			Label: f.Label(),
		}
	}
	return out
}

// apiChanges is the JSON twin of the templ changes page: no file query
// lists the working tree, ?file= returns that file's diff text. A
// picked repo rides ?repo= (plan R3); without it the cwd's toplevel
// rules. ?scope=session filters the list to the files the session's
// edit and write tool calls named; shell-made changes are invisible
// to that filter.
func (a *app) apiChanges(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	repo, ok := a.sessionRepo(w, r, key)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	branch := git.Branch(ctx, repo)
	if sel := r.URL.Query().Get("file"); sel != "" {
		files, err := git.Status(ctx, repo)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "gitfail"})
			return
		}
		known := false
		stagedOnly := false
		for _, f := range files {
			if f.Path == sel {
				known = f.Label() != "new" && !f.Binary
				stagedOnly = f.Work == " " || f.Work == ""
				break
			}
		}
		if !known {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
			return
		}
		diff, truncated, err := git.Diff(ctx, repo, sel, stagedOnly)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "gitfail"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"file": sel, "diff": diff, "truncated": truncated})
		return
	}
	files, err := git.Status(ctx, repo)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "gitfail"})
		return
	}
	scope := ""
	if r.URL.Query().Get("scope") == "session" {
		scope = "session"
		files = sessionTouched(a, key, repo, files)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": true, "branch": branch, "repoPath": repo, "scope": scope, "files": wireFiles(files)})
}

// sessionTouched keeps the status entries the session's edit and write
// tool calls named. Tool paths are relative to the session workdir or
// absolute: each resolves against the workdir, must land inside the
// repo, and then compares exactly with the repo-relative status path.
func sessionTouched(a *app, key, repo string, files []git.FileChange) []git.FileChange {
	meta, ok := a.idx.Meta(key)
	if !ok {
		return nil
	}
	touched, err := a.idx.TouchedPaths(key)
	if err != nil {
		return nil
	}
	base, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return nil
	}
	cwd, err := filepath.EvalSymlinks(meta.Cwd)
	if err != nil {
		cwd = meta.Cwd
	}
	rels := make(map[string]bool, len(touched))
	for _, p := range touched {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		rel, err := filepath.Rel(base, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		rels[rel] = true
	}
	out := make([]git.FileChange, 0, len(files))
	for _, f := range files {
		if rels[f.Path] {
			out = append(out, f)
		}
	}
	return out
}

// apiStreamChanges pushes hash-gated reset events with the file list
// on the same 3 s poll as the datastar stream, plus pings. The client
// refetches its open diff when the list moves. A pinned repo rides
// ?repo=; a bad pin is refused before the stream starts.
func (a *app) apiStreamChanges(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	var pinned string
	if want := r.URL.Query().Get("repo"); want != "" {
		p, ok := pickedRepo(meta.Cwd, want)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "badrepo"})
			return
		}
		pinned = p
	}
	lastHash := ""
	lastSend := time.Now()
	for {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		var files []git.FileChange
		repo := pinned
		if repo == "" {
			repo, _ = git.Toplevel(ctx, meta.Cwd)
		}
		if repo != "" {
			if fs, err := git.Status(ctx, repo); err == nil {
				files = fs
			}
		}
		cancel()
		sum := sha256.Sum256([]byte(fmt.Sprintf("%v", files)))
		hash := hex.EncodeToString(sum[:8])
		if hash != lastHash {
			lastHash = hash
			lastSend = time.Now()
			payload, _ := json.Marshal(map[string]any{"files": wireFiles(files)})
			if !writeSSE(w, "reset", string(payload)) {
				return
			}
		} else if time.Since(lastSend) >= keepaliveEvery {
			lastSend = time.Now()
			if !writeSSE(w, "ping", "{}") {
				return
			}
		}
		select {
		case <-time.After(changesPoll):
		case <-r.Context().Done():
			return
		}
	}
}

// browseEntry is the wire shape of one browse.Entry row.
type browseEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
}

// browseRoot anchors file browsing at the session's repo when the cwd
// sits in one, else at the cwd itself: every session cwd is browseable.
func browseRoot(ctx context.Context, cwd string) string {
	if repo, err := git.Toplevel(ctx, cwd); err == nil {
		return repo
	}
	return cwd
}

// apiFiles lists one directory of the session's repo, or of the cwd
// outside a repo.
func (a *app) apiFiles(w http.ResponseWriter, r *http.Request) {
	meta, ok := a.idx.Meta(r.PathValue("key"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	root := meta.Cwd
	inRepo := false
	if repo, err := git.Toplevel(ctx, meta.Cwd); err == nil {
		root = repo
		inRepo = true
	}
	rel := path.Clean(r.URL.Query().Get("dir"))
	if rel == "." || rel == "/" {
		rel = ""
	}
	entries, err := browse.List(root, rel)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "baddir"})
		return
	}
	out := make([]browseEntry, len(entries))
	for i, e := range entries {
		out[i] = browseEntry{Name: e.Name, Dir: e.Dir, Size: e.Size}
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": inRepo, "dir": rel, "entries": out})
}

// apiFilesView previews one file as {file, kind, content}.
func (a *app) apiFilesView(w http.ResponseWriter, r *http.Request) {
	meta, ok := a.idx.Meta(r.PathValue("key"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "notfound"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	file := path.Clean(r.URL.Query().Get("file"))
	content, kind, err := browse.Preview(browseRoot(ctx, meta.Cwd), file)
	if err != nil {
		if errors.Is(err, browse.ErrEscape) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "escape"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "badfile"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": file, "kind": kind, "content": content})
}
