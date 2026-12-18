package pi

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Artifact is one agent-declared artifact: the record lives in the
// transcript's artifact tool call, bytes live in the extension-owned
// artifacts dir (design doc D1-D5). Refs are plain file names inside
// the session's artifacts folder; anything with path syntax was never
// stored there and is dropped.
type Artifact struct {
	Seq     int      `json:"seq"`
	ID      string   `json:"id"`   // the declaration's toolCall block id: stable across rewind renumbering, the key the hide endpoint archives by
	Kind    string   `json:"kind"` // markdown, html, images, url
	Title   string   `json:"title"`
	Time    int64    `json:"time,omitempty"`
	Content string   `json:"content,omitempty"` // markdown body, inline
	Refs    []string `json:"refs,omitempty"`    // file names in the artifacts dir
	URL     string   `json:"url,omitempty"`     // absolute address, kind=url only
	// Src marks non-transcript sources: "fs" for files served in place
	// from the session workdir's _artifacts folder, empty for declared
	// artifacts. Fs seqs are negative placeholders so they can never
	// collide with transcript item numbers.
	Src string `json:"src,omitempty"`
}

// artifactKinds gates which tool calls count as artifacts; anything
// else in the transcript is not our contract.
var artifactKinds = map[string]bool{"markdown": true, "html": true, "images": true, "url": true}

// maxArtifactURL mirrors common link-length ceilings; a longer string
// was never a real address the panel could open.
const maxArtifactURL = 2048

// artifactURLValid: kind=url opens on the viewing device, so only
// absolute http(s) addresses with a host count.
func artifactURLValid(u string) bool {
	if u == "" || len(u) > maxArtifactURL {
		return false
	}
	parsed, err := url.Parse(u)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

// ArtifactRefSafe: extension-generated names are [A-Za-z0-9._-] only;
// a ref outside that set (slash, ..) never came from the extension.
// Exported: the file endpoint re-checks before touching disk.
func ArtifactRefSafe(ref string) bool {
	if ref == "" || len(ref) > 200 {
		return false
	}
	if strings.Contains(ref, "..") {
		return false
	}
	for _, r := range ref {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// SessionUUID is the pi session id a jsonl path carries: the stem
// after the last underscore, or the whole stem for bare names.
func SessionUUID(meta SessionMeta) string {
	stem := strings.TrimSuffix(filepath.Base(meta.Path), ".jsonl")
	if i := strings.LastIndex(stem, "_"); i >= 0 {
		stem = stem[i+1:]
	}
	return stem
}

// artifactResult is the JSON the extension writes as its tool result:
// the stored file names live only there, never in the call args.
type artifactResult struct {
	Ok   bool     `json:"ok"`
	Refs []string `json:"refs"`
}

// Artifacts derives the session's declared artifacts from its active
// branch. The extension pairs each call with its result, where it
// records the stored file names; calls without a result yet list with
// no refs.
func (ix *Index) Artifacts(key string) ([]Artifact, error) {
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
	path := ActivePath(entries)

	var arts []Artifact
	var callIDs []string
	verdicts := map[string]artifactResult{}
	pos := 0
	for _, e := range path {
		if e.Message == nil {
			switch e.Type {
			case "custom":
				pos += len(nativeEventItems(e))
			case "compaction", "model_change", "branch_summary", "custom_message":
				pos++
			}
			continue
		}
		m := e.Message
		start := pos
		pos += len(messageItems(e, 0))
		switch m.Role {
		case "assistant":
			offset := 0
			for _, b := range m.Blocks() {
				// mirror messageItems: one item per thinking, per
				// non-empty text, per toolCall block.
				switch b.Type {
				case "thinking":
					offset++
				case "text":
					if b.Text != "" {
						offset++
					}
				case "toolCall":
					seq := start + offset
					offset++
					if b.Name != "artifact" {
						continue
					}
					var args struct {
						Title   string `json:"title"`
						Kind    string `json:"kind"`
						Content string `json:"content"`
						URL     string `json:"url"`
					}
					if json.Unmarshal(b.Arguments, &args) != nil || !artifactKinds[args.Kind] || args.Title == "" {
						continue
					}
					if args.Kind == "url" && !artifactURLValid(args.URL) {
						continue
					}
					art := Artifact{
						Seq:   seq,
						Kind:  args.Kind,
						Title: args.Title,
						Time:  m.Timestamp,
					}
					if args.Kind == "markdown" {
						art.Content = args.Content
					}
					if args.Kind == "url" {
						art.URL = args.URL
					}
					arts = append(arts, art)
					callIDs = append(callIDs, b.ID)
				}
			}
		case "toolResult":
			if m.ToolCallID == "" {
				continue
			}
			if _, seen := verdicts[m.ToolCallID]; seen {
				continue
			}
			for _, b := range m.Blocks() {
				if b.Type != "text" {
					continue
				}
				var res artifactResult
				if json.Unmarshal([]byte(b.Text), &res) == nil {
					refs := make([]string, 0, len(res.Refs))
					for _, ref := range res.Refs {
						if ArtifactRefSafe(ref) {
							refs = append(refs, ref)
						}
					}
					res.Refs = refs
					verdicts[m.ToolCallID] = res
				}
				break
			}
		}
	}
	kept := make([]Artifact, 0, len(arts))
	for i, art := range arts {
		v, done := verdicts[callIDs[i]]
		if done && !v.Ok {
			// the declaration failed on the agent machine; an empty panel
			// entry would only confuse
			continue
		}
		if done {
			art.Refs = v.Refs
		}
		art.ID = callIDs[i]
		kept = append(kept, art)
	}
	return kept, nil
}
