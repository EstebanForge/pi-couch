package server

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makeRepoAt is makeRepo pointed at an exact path (created if needed),
// for fixtures where the repo must sit under a scan root.
func makeRepoAt(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("line one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("line one changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// folderOfRepos builds a non-repo cwd holding one named repo, the
// Baluard shape: a folder of checkouts.
func folderOfRepos(t *testing.T, name string) (root, repo string) {
	t.Helper()
	root = t.TempDir()
	repo = makeRepoAt(t, filepath.Join(root, name))
	return root, repo
}

func TestAPIRepos(t *testing.T) {
	root, repo := folderOfRepos(t, "alpha")
	h, _ := repoTestApp(t, root)
	code, body := getJSON(t, h, "/api/sessions/s1/repos")
	if code != http.StatusOK {
		t.Fatalf("repos: %d %v", code, body)
	}
	repos, ok := body["repos"].([]any)
	if !ok || len(repos) != 1 {
		t.Fatalf("repos: %v", body)
	}
	r := repos[0].(map[string]any)
	if r["path"] != repo || r["rel"] != "alpha" || r["name"] != "alpha" {
		t.Fatalf("hit: %v", r)
	}
	if r["branch"] != "main" {
		t.Fatalf("branch: %v", r)
	}
}

func TestAPIReposEmpty(t *testing.T) {
	h, _ := repoTestApp(t, t.TempDir())
	code, body := getJSON(t, h, "/api/sessions/s1/repos")
	if code != http.StatusOK {
		t.Fatalf("repos: %d %v", code, body)
	}
	if repos, ok := body["repos"].([]any); !ok || len(repos) != 0 {
		t.Fatalf("want empty repos: %v", body)
	}
}

func TestAPIChangesWithRepoParam(t *testing.T) {
	root, repo := folderOfRepos(t, "alpha")
	h, _ := repoTestApp(t, root)
	code, body := getJSON(t, h, "/api/sessions/s1/changes?repo="+url.QueryEscape(repo))
	if code != http.StatusOK || body["repo"] != true {
		t.Fatalf("picked changes: %d %v", code, body)
	}
	if body["repoPath"] != repo {
		t.Fatalf("repoPath: %v", body)
	}
	files, ok := body["files"].([]any)
	if !ok || len(files) == 0 {
		t.Fatalf("no files: %v", body)
	}
	// The diff follows the picked repo too.
	code, body = getJSON(t, h, "/api/sessions/s1/changes?repo="+url.QueryEscape(repo)+"&file=hello.txt")
	if code != http.StatusOK || body["file"] != "hello.txt" || !strings.Contains(body["diff"].(string), "hello.txt") {
		t.Fatalf("picked diff: %d %v", code, body)
	}
}

func TestAPIChangesRepoParamJail(t *testing.T) {
	root, _ := folderOfRepos(t, "alpha")
	h, _ := repoTestApp(t, root)
	// A repo outside the session cwd is refused, not silently ignored.
	outside := makeRepo(t)
	code, body := getJSON(t, h, "/api/sessions/s1/changes?repo="+url.QueryEscape(outside))
	if code != http.StatusBadRequest || body["error"] != "badrepo" {
		t.Fatalf("outside repo: %d %v", code, body)
	}
	// Under the cwd but not a repo: refused too.
	plain := filepath.Join(root, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	code, body = getJSON(t, h, "/api/sessions/s1/changes?repo="+url.QueryEscape(plain))
	if code != http.StatusBadRequest || body["error"] != "badrepo" {
		t.Fatalf("non-repo under cwd: %d %v", code, body)
	}
}

func TestAPILog(t *testing.T) {
	root, repo := folderOfRepos(t, "alpha")
	h, _ := repoTestApp(t, root)
	code, body := getJSON(t, h, "/api/sessions/s1/log?repo="+url.QueryEscape(repo))
	if code != http.StatusOK {
		t.Fatalf("log: %d %v", code, body)
	}
	commits, ok := body["commits"].([]any)
	if !ok || len(commits) != 1 {
		t.Fatalf("commits: %v", body)
	}
	c := commits[0].(map[string]any)
	if c["subject"] != "init" || c["author"] != "t" || c["hash"] == "" || c["short"] == "" {
		t.Fatalf("commit fields: %v", c)
	}
	// Jail holds here too.
	outside := makeRepo(t)
	code, body = getJSON(t, h, "/api/sessions/s1/log?repo="+url.QueryEscape(outside))
	if code != http.StatusBadRequest || body["error"] != "badrepo" {
		t.Fatalf("outside log: %d %v", code, body)
	}
}

func TestAPICommit(t *testing.T) {
	root, repo := folderOfRepos(t, "alpha")
	h, _ := repoTestApp(t, root)
	code, body := getJSON(t, h, "/api/sessions/s1/log?repo="+url.QueryEscape(repo))
	if code != http.StatusOK {
		t.Fatalf("log: %d %v", code, body)
	}
	hash := body["commits"].([]any)[0].(map[string]any)["hash"].(string)

	// Commit file list.
	code, body = getJSON(t, h, "/api/sessions/s1/commit?repo="+url.QueryEscape(repo)+"&hash="+hash)
	if code != http.StatusOK {
		t.Fatalf("commit files: %d %v", code, body)
	}
	files, ok := body["files"].([]any)
	if !ok || len(files) != 1 {
		t.Fatalf("files: %v", body)
	}
	f := files[0].(map[string]any)
	if f["path"] != "hello.txt" || f["label"] != "new" {
		t.Fatalf("file: %v", f)
	}

	// Commit file diff.
	code, body = getJSON(t, h, "/api/sessions/s1/commit?repo="+url.QueryEscape(repo)+"&hash="+hash+"&file=hello.txt")
	if code != http.StatusOK || body["file"] != "hello.txt" || !strings.Contains(body["diff"].(string), "+line one") {
		t.Fatalf("commit diff: %d %v", code, body)
	}

	// Unknown file is 404.
	code, _ = getJSON(t, h, "/api/sessions/s1/commit?repo="+url.QueryEscape(repo)+"&hash="+hash+"&file=missing.txt")
	if code != http.StatusNotFound {
		t.Fatalf("missing file: %d", code)
	}

	// Invalid hash is 400.
	code, body = getJSON(t, h, "/api/sessions/s1/commit?repo="+url.QueryEscape(repo)+"&hash=notahash")
	if code != http.StatusBadRequest || body["error"] != "badhash" {
		t.Fatalf("bad hash: %d %v", code, body)
	}

	// Jail holds here too.
	outside := makeRepo(t)
	code, body = getJSON(t, h, "/api/sessions/s1/commit?repo="+url.QueryEscape(outside)+"&hash="+hash)
	if code != http.StatusBadRequest || body["error"] != "badrepo" {
		t.Fatalf("outside commit: %d %v", code, body)
	}
}
