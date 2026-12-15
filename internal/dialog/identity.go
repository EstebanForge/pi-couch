package dialog

import (
	"hash/fnv"
	"strconv"
)

// PaneID derives a stable synthetic id from the parsed screen so
// answers can target a dialog the registry never registered (or whose
// entry expired). Title and option labels only: the cursor moving
// must not mint a new identity mid-answer. The same hash over a fresh
// parse must match the id the request targeted, or the pane shows a
// different dialog now. Nil parse means no pane dialog: empty id.
func PaneID(sessionPath string, p *PiDialog) string {
	if p == nil {
		return ""
	}
	h := fnv.New64a()
	h.Write([]byte(sessionPath))
	h.Write([]byte{0x1f})
	h.Write([]byte(p.Title))
	for _, o := range p.Options {
		h.Write([]byte{0x1f})
		h.Write([]byte(o.Label))
	}
	return "pane-" + strconv.FormatUint(h.Sum64(), 36)
}
