package pi

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// CommitRef is one git commit a session's tool results reported, git's
// own "[branch hash] subject" line. Hash is as git printed it (short).
type CommitRef struct {
	Hash    string `json:"hash"`
	Branch  string `json:"branch,omitempty"`
	Subject string `json:"subject"`
}

// git's commit line: [branch 1a2b3c4] subject, optionally "[branch
// (root-commit) ...]" or another parenthetical like (amend), or the
// detached-HEAD form. The parenthetical has no digits or hex-only
// shape, so a subject is never swallowed; the hash is bounded to hex
// of 7-40 digits (git's short forms; sha256 repos print 64 and are
// missed). Never matched: `git commit -q` (no output), merge commits
// ("Merge made by..."), anything the session never ran a shell on.
// shellTool: the tool names whose results carry real shell output on
// this machine (134 commit lines across the live sessions: exec_command
// 60, bash 49, write_stdin 23; the strays under other names were
// quotations, not work).
var shellTool = map[string]bool{"bash": true, "exec_command": true, "write_stdin": true}

var commitLine = regexp.MustCompile(`^\[(detached HEAD|[^]\s]+)(?: \([a-z- ]+\))? ([0-9a-f]{7,40})\] (.+)$`)

// CommitRefs lists the commits the session's tool results reported, in
// first-seen order, deduplicated by hash, across the session's whole
// entry tree: rewind moves the branch pointer, the disk keeps the
// work, so abandoned-branch commits still exist. Only shell-family
// tool results count (bash, exec_command, write_stdin): a commit line
// quoted inside a read, a review reply or a web fetch is not this
// session's work. Truncation never hides these lines - the walker
// reads the stored entries, not the render tail.
func (ix *Index) CommitRefs(key string) ([]CommitRef, error) {
	meta, ok := ix.Meta(key)
	if !ok {
		return nil, fmt.Errorf("session %q not found", key)
	}
	st, err := os.Stat(meta.Path)
	if err != nil {
		return nil, err
	}
	entries, err := ix.tailEntries(key, meta.Path, st)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []CommitRef
	for _, e := range entries {
		m := e.Message
		if m == nil || m.Role != "toolResult" || !shellTool[m.ToolName] {
			continue
		}
		for _, b := range m.Blocks() {
			if b.Type != "text" {
				continue
			}
			for _, line := range strings.Split(b.Text, "\n") {
				match := commitLine.FindStringSubmatch(strings.TrimSpace(line))
				if match == nil || seen[match[2]] {
					continue
				}
				seen[match[2]] = true
				out = append(out, CommitRef{Branch: match[1], Hash: match[2], Subject: match[3]})
			}
		}
	}
	return out, nil
}
