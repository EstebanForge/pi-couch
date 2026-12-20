// Package git reads working-tree state for the changes tab. Read-only:
// status, branch, and diffs only; Pi Couch never writes to a repo.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// DiffLimit caps a per-file diff at 2000 lines (R4 spec).
const DiffLimit = 2000

// ErrNotRepo means the path is not inside a git work tree.
var ErrNotRepo = errors.New("git: not a repository")

// FileChange is one working-tree entry from status plus numstat counts.
type FileChange struct {
	Path    string
	Staged  string // index letter (porcelain X)
	Work    string // worktree letter (porcelain Y)
	Added   int    // numstat +
	Deleted int    // numstat -
	Binary  bool
}

// Label collapses X and Y into one chip letter for the card list.
func (f FileChange) Label() string {
	x, y := f.Staged, f.Work
	switch {
	case x == "?" || y == "?":
		return "new"
	case x == "D" || y == "D":
		return "del"
	case x == "R" || y == "R":
		return "ren"
	case x == "M" || y == "M" || x == "A":
		return "mod"
	default:
		if x != " " && x != "" {
			return string(x)
		}
		return string(y)
	}
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	// Repo-local config can execute programs on our behalf: the fsmonitor
	// helper spawns a daemon on any index refresh. Pin it off; textconv
	// and external diff drivers are refused per-command (--no-textconv,
	// --no-ext-diff).
	argv := append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", argv...)
	// The agent in the workdir runs its own git commands; a status that
	// refreshes the index takes index.lock and can fail the agent's add or
	// commit. GIT_OPTIONAL_LOCKS=0 keeps our reads lock-free.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if strings.Contains(msg, "not a git repository") {
			return "", ErrNotRepo
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return out.String(), nil
}

// Toplevel returns the repo root for cwd, or ErrNotRepo.
func Toplevel(ctx context.Context, cwd string) (string, error) {
	out, err := run(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Branch returns the checked-out branch name; detached HEAD reads "HEAD".
func Branch(ctx context.Context, repo string) string {
	out, err := run(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Status lists worktree changes. Porcelain v1 -z entries are
// NUL-terminated: one "XY PATH" field per entry, renames add the old
// path as a second field.
func Status(ctx context.Context, repo string) ([]FileChange, error) {
	// --untracked-files=all lists new files individually instead of
	// collapsing a fresh directory to "dir/", so the per-file list and
	// the session scope filter see files in new directories. New files
	// still open nowhere (no diff exists yet). An untracked, unignored
	// tree (node_modules before .gitignore) grows this list per file.
	out, err := run(ctx, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	added, deleted, binary := numstat(ctx, repo, false)
	sadd, sdel, sbinary := numstat(ctx, repo, true)
	var files []FileChange
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		f := FileChange{Staged: string(entry[0]), Work: string(entry[1]), Path: entry[3:]}
		if f.Staged == "R" || f.Staged == "C" || f.Work == "R" || f.Work == "C" {
			if i+1 < len(fields) {
				i++ // consume the old path
			}
		}
		a, d, b := added[f.Path], deleted[f.Path], binary[f.Path] || sbinary[f.Path]
		// Sum staged and worktree counts, matching `git diff HEAD --numstat`;
		// precedence would let a staged rename's 0/0 hide real worktree edits.
		if sa, ok := sadd[f.Path]; ok {
			a += sa
			d += sdel[f.Path]
		}
		f.Added, f.Deleted, f.Binary = a, d, b
		files = append(files, f)
	}
	return files, nil
}

// numstat maps path -> added/deleted/binary from `diff --numstat -z`.
// Unquoted -z fields keep non-ASCII and special filenames intact; a rename
// record carries the counts, then old and new paths as their own NUL fields
// (verified: "0\t0\t\0old\0new\0"), and the counts belong to the new path.
func numstat(ctx context.Context, repo string, staged bool) (map[string]int, map[string]int, map[string]bool) {
	args := []string{"diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv"}
	if staged {
		args = append(args, "--cached")
	}
	out, err := run(ctx, repo, args...)
	if err != nil {
		return map[string]int{}, map[string]int{}, map[string]bool{}
	}
	return parseNumstatZ(out)
}

// Commit is one git log row for the history list.
type Commit struct {
	Hash    string `json:"hash"`
	Short   string `json:"short"`
	Author  string `json:"author"`
	Time    int64  `json:"time"` // unix seconds, author date
	Subject string `json:"subject"`
}

// ErrBadHash means a commit hash argument failed hex validation.
var ErrBadHash = errors.New("git: invalid commit hash")

// ValidCommitHash accepts 7..64 lowercase or uppercase hex characters so
// commit arguments cannot be parsed as flags or arbitrary rev expressions.
func ValidCommitHash(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// CommitFiles lists files changed in one commit with line counts. Root
// commits include all added files; merges compare against the first parent.
func CommitFiles(ctx context.Context, repo, hash string) ([]FileChange, error) {
	if !ValidCommitHash(hash) {
		return nil, ErrBadHash
	}
	nsOut, err := run(ctx, repo, "diff-tree", "--no-commit-id", "--name-status", "-r", "-z", "-M", "--root", "--first-parent", "-m", hash)
	if err != nil {
		return nil, err
	}
	numOut, err := run(ctx, repo, "diff-tree", "--no-commit-id", "--numstat", "-r", "-z", "-M", "--root", "--first-parent", "-m", hash)
	if err != nil {
		return nil, err
	}
	added, deleted, binary := parseNumstatZ(numOut)
	var files []FileChange
	fields := strings.Split(nsOut, "\x00")
	for i := 0; i+1 < len(fields); {
		status := fields[i]
		if status == "" {
			i++
			continue
		}
		letter := status[:1]
		path := fields[i+1]
		i += 2
		if (letter == "R" || letter == "C") && i < len(fields) {
			path = fields[i]
			i++
		}
		files = append(files, FileChange{
			Path:    path,
			Staged:  letter,
			Added:   added[path],
			Deleted: deleted[path],
			Binary:  binary[path],
		})
	}
	return files, nil
}

// CommitDiff returns the diff for one path inside a single commit.
func CommitDiff(ctx context.Context, repo, hash, path string) (text string, truncated bool, err error) {
	if !ValidCommitHash(hash) {
		return "", false, ErrBadHash
	}
	args := []string{"show", "--no-ext-diff", "--no-textconv", "--root", "--first-parent", "-m", "--pretty=format:", hash, "--", path}
	return runDiff(ctx, repo, args)
}

func parseNumstatZ(out string) (map[string]int, map[string]int, map[string]bool) {
	added := map[string]int{}
	deleted := map[string]int{}
	bin := map[string]bool{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		parts := strings.Split(fields[i], "\t")
		if len(parts) < 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(fields) {
			i += 2
			path = fields[i] // rename/copy: counts belong to the new path
		}
		if parts[0] == "-" {
			bin[path] = true
			continue
		}
		n, _ := strconv.Atoi(parts[0])
		added[path] = n
		d, _ := strconv.Atoi(parts[1])
		deleted[path] = d
	}
	return added, deleted, bin
}

// Log lists commits newest first. An unborn branch (fresh init, no
// commits yet) reads as an empty history, not an error.
func Log(ctx context.Context, repo string, limit int) ([]Commit, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	out, err := run(ctx, repo, "log", "-n", strconv.Itoa(limit),
		"--pretty=format:%H%x1f%h%x1f%an%x1f%at%x1f%s")
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits yet") {
			return []Commit{}, nil
		}
		return nil, err
	}
	var commits []Commit
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "\x1f", 5)
		if len(parts) != 5 {
			continue
		}
		ts, _ := strconv.ParseInt(parts[3], 10, 64)
		commits = append(commits, Commit{
			Hash: parts[0], Short: parts[1], Author: parts[2], Time: ts, Subject: parts[4],
		})
	}
	return commits, nil
}

// diffCapture bounds what git can hand us: a repo diff can be tens of
// megabytes and only the first DiffLimit lines survive anyway.
type diffCapture struct {
	buf        []byte
	max        int
	overstream bool
}

func (c *diffCapture) Write(p []byte) (int, error) {
	if room := c.max - len(c.buf); len(p) > room {
		c.buf = append(c.buf, p[:room]...)
		c.overstream = true
		return len(p), nil
	}
	c.buf = append(c.buf, p...)
	return len(p), nil
}

// Diff returns the diff for one path; staged selects --cached. Truncated
// reports hitting the line or byte cap; binary files return empty text.
func Diff(ctx context.Context, repo, path string, staged bool) (text string, truncated bool, err error) {
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--"}
	if staged {
		args = []string{"diff", "--cached", "--no-ext-diff", "--no-textconv", "--"}
	}
	args = append(args, path)
	return runDiff(ctx, repo, args)
}

func runDiff(ctx context.Context, repo string, args []string) (text string, truncated bool, err error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	cap1 := &diffCapture{max: 512 << 10}
	var errb bytes.Buffer
	cmd.Stdout = cap1
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if strings.Contains(msg, "not a git repository") {
			return "", false, ErrNotRepo
		}
		return "", false, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	lines := strings.Split(string(cap1.buf), "\n")
	if cap1.overstream || len(lines) > DiffLimit {
		return strings.Join(lines[:min(DiffLimit, len(lines))], "\n"), true, nil
	}
	return string(cap1.buf), false, nil
}
