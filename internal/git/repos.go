package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// RepoHit is one repository found under a scan root (plan R1-R3).
type RepoHit struct {
	Path   string `json:"path"`
	Rel    string `json:"rel"`
	Name   string `json:"name"`
	Branch string `json:"branch"`
}

// The plan's R2 scan bounds: shallowest repos win, dependencies and
// build output are never entered, and a pathological tree cannot spin
// the walk.
const (
	repoDepth   = 4
	maxRepos    = 100
	maxWalkDirs = 20000
)

// childReposPrune is the R2 denylist minus hidden dirs, which the walk
// skips by name prefix.
var childReposPrune = map[string]bool{
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"vendor":       true,
	".venv":        true,
	"caches":       true,
}

// ChildRepos lists the git repositories under root, shallowest first,
// then by name. A .git of either kind (dir, or a worktree's file)
// marks its parent; hidden and denylisted dirs are never entered;
// WalkDir's lstat semantics mean symlinked dirs are invisible; rel is
// capped at repoDepth components.
func ChildRepos(ctx context.Context, root string) ([]RepoHit, error) {
	var hits []RepoHit
	visited := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			return nil // unreadable entry: skip it, keep scanning
		}
		if p == root {
			return nil
		}
		if d.Name() == ".git" {
			if rel, rerr := filepath.Rel(root, filepath.Dir(p)); rerr == nil &&
				strings.Count(rel, "/")+1 <= repoDepth && len(hits) < maxRepos {
				hits = append(hits, repoHitAt(ctx, root, rel))
			}
			return filepath.SkipDir
		}
		if !d.IsDir() {
			return nil
		}
		visited++
		if visited > maxWalkDirs {
			return fs.SkipAll
		}
		if strings.HasPrefix(d.Name(), ".") || childReposPrune[d.Name()] {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.SkipAll) && !errors.Is(err, context.Canceled) {
		return hits, err
	}
	slices.SortFunc(hits, func(a, b RepoHit) int {
		da, db := strings.Count(a.Rel, "/"), strings.Count(b.Rel, "/")
		if da != db {
			return da - db
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return hits, nil
}

func repoHitAt(ctx context.Context, root, rel string) RepoHit {
	path := filepath.Join(root, rel)
	return RepoHit{Path: path, Rel: rel, Name: filepath.Base(rel), Branch: Branch(ctx, path)}
}
