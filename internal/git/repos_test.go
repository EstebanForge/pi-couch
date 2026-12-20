package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// initRepoAt git-inits a repo at dir (created if needed) with one commit,
// so Branch resolves. Reuses tempRepo's identity env discipline.
func initRepoAt(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "t")
	run("config", "user.email", "t@t")
	write(dir, "a.txt", "one\n")
	run("add", ".")
	run("commit", "-qm", "init")
	return dir
}

func relsOf(hits []RepoHit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Rel
	}
	return out
}

func TestChildRepos(t *testing.T) {
	root := t.TempDir()
	initRepoAt(t, filepath.Join(root, "alpha"))
	initRepoAt(t, filepath.Join(root, "nest", "deep", "beta"))
	// A worktree's .git is a file, not a dir; it still marks a repo.
	wt := filepath.Join(root, "wt")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hits, err := ChildRepos(t.Context(), root)
	if err != nil {
		t.Fatalf("ChildRepos: %v", err)
	}
	got := relsOf(hits)
	for _, want := range []string{"alpha", "nest/deep/beta", "wt"} {
		if !slices.Contains(got, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	// Shallowest first, then by name.
	if got[0] != "alpha" && got[0] != "wt" {
		t.Fatalf("shallow-first sort broken: %v", got)
	}
	// Name and branch ride along for the picker rows.
	for _, h := range hits {
		if h.Rel == "alpha" {
			if h.Name != "alpha" || h.Branch != "main" || h.Path != filepath.Join(root, "alpha") {
				t.Fatalf("alpha hit: %+v", h)
			}
		}
	}
}

func TestChildReposPrunes(t *testing.T) {
	root := t.TempDir()
	initRepoAt(t, filepath.Join(root, "real"))
	initRepoAt(t, filepath.Join(root, "node_modules", "dep"))
	initRepoAt(t, filepath.Join(root, "vendor", "dep"))
	initRepoAt(t, filepath.Join(root, "dist", "dep"))
	initRepoAt(t, filepath.Join(root, ".hidden", "dep"))
	// Past the depth cap: rel would be five components.
	initRepoAt(t, filepath.Join(root, "a", "b", "c", "d", "too-deep"))
	// A symlinked repo stays invisible: the walk never follows links.
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	hits, err := ChildRepos(t.Context(), root)
	if err != nil {
		t.Fatalf("ChildRepos: %v", err)
	}
	got := relsOf(hits)
	if len(got) != 1 || got[0] != "real" {
		t.Fatalf("prune failed: %v", got)
	}
}

func TestChildReposEmpty(t *testing.T) {
	hits, err := ChildRepos(t.Context(), t.TempDir())
	if err != nil {
		t.Fatalf("ChildRepos: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("expected none: %v", hits)
	}
}

func TestLog(t *testing.T) {
	repo := tempRepo(t)
	write(repo, "a.txt", "one\ntwo\n")
	gitCmd := exec.Command("git", "-C", repo, "add", "a.txt")
	if err := gitCmd.Run(); err != nil {
		t.Fatal(err)
	}
	c := exec.Command("git", "-C", repo, "commit", "-qm", "second")
	c.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	commits, err := Log(t.Context(), repo, 10)
	if err != nil {
		t.Fatalf("Log: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("want 2 commits: %+v", commits)
	}
	if commits[0].Subject != "second" || commits[1].Subject != "init" {
		t.Fatalf("order: %+v", commits)
	}
	top := commits[0]
	if len(top.Hash) != 40 || len(top.Short) != 7 || top.Author != "t" || top.Time <= 0 {
		t.Fatalf("fields: %+v", top)
	}
	if one, err := Log(t.Context(), repo, 1); err != nil || len(one) != 1 {
		t.Fatalf("limit: %v %+v", err, one)
	}
	if _, err := Log(t.Context(), t.TempDir(), 10); err == nil {
		t.Fatal("non-repo Log must fail")
	}
}

func TestCommitFilesAndDiff(t *testing.T) {
	repo := tempRepo(t)
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", repo}, args...)...)
		c.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write(repo, "a.txt", "one\ntwo\n")
	run("add", "a.txt")
	run("commit", "-qm", "second")
	commits, err := Log(t.Context(), repo, 10)
	if err != nil || len(commits) != 2 {
		t.Fatalf("Log: %v %+v", err, commits)
	}
	// Root commit includes its added files via --root.
	rootFiles, err := CommitFiles(t.Context(), repo, commits[1].Hash)
	if err != nil || len(rootFiles) != 1 || rootFiles[0].Staged != "A" {
		t.Fatalf("root CommitFiles: %v %+v", err, rootFiles)
	}
	rootDiff, _, err := CommitDiff(t.Context(), repo, commits[1].Hash, rootFiles[0].Path)
	if err != nil || !strings.Contains(rootDiff, "+") {
		t.Fatalf("root CommitDiff: %v %q", err, rootDiff)
	}
	// Normal commit reports modified file counts and diff.
	files, err := CommitFiles(t.Context(), repo, commits[0].Hash)
	if err != nil || len(files) != 1 || files[0].Path != "a.txt" || files[0].Staged != "M" || files[0].Added != 1 || files[0].Deleted != 0 {
		t.Fatalf("CommitFiles: %v %+v", err, files)
	}
	diff, trunc, err := CommitDiff(t.Context(), repo, commits[0].Hash, "a.txt")
	if err != nil || trunc || !strings.Contains(diff, "+two") {
		t.Fatalf("CommitDiff: %v trunc=%v %q", err, trunc, diff)
	}
	// Invalid hashes are refused before invoking git.
	if _, err := CommitFiles(t.Context(), repo, "--all"); err == nil {
		t.Fatal("flag-like hash must fail")
	}
	if _, _, err := CommitDiff(t.Context(), repo, "HEAD", "a.txt"); err == nil {
		t.Fatal("non-hex hash must fail")
	}
}
