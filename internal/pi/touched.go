package pi

import (
	"encoding/json"
	"fmt"
	"os"
)

// TouchedPaths lists the file paths the session's edit and write tool
// calls named, in first-touch order, deduplicated, across the
// session's whole entry tree: rewind moves the branch pointer, the
// disk keeps the work, so abandoned-branch edits still landed. Paths
// are as the tools carried them (relative to the session's workdir or
// absolute); matching them against a repo's status list is the
// caller's job. Shell-made changes are invisible by construction:
// only the edit and write tools carry a path.
func (ix *Index) TouchedPaths(key string) ([]string, error) {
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
	var out []string
	for _, e := range entries {
		if e.Message == nil {
			continue
		}
		for _, b := range e.Message.Blocks() {
			if b.Type != "toolCall" || (b.Name != "edit" && b.Name != "write") || len(b.Arguments) == 0 {
				continue
			}
			var args struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(b.Arguments, &args) != nil || args.Path == "" {
				continue
			}
			if !seen[args.Path] {
				seen[args.Path] = true
				out = append(out, args.Path)
			}
		}
	}
	return out, nil
}
