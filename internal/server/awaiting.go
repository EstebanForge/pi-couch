package server

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EstebanForge/pi-couch/internal/dialog"
	"github.com/EstebanForge/pi-couch/internal/driver"
)

// The awareness slice: while pi sits in a blocking extension dialog
// (write review, questionnaire, settings menu, /model picker) the core
// still reports the terminal as working or done, so the SPA cannot
// tell "generating" from "waiting for you". The wire exposes no
// dialog-open state (the screen is a read surface, not an event), and
// pi never reports blocked for a picker, so this detector polls
// agents' panes at a slow cadence and matches the chrome pi-tui
// paints around every blocking widget.
//
// pi shows one dialog at a time, so a single pattern hit is enough.

type paneSource interface {
	Agents(ctx context.Context) ([]driver.Agent, error)
	PaneRead(ctx context.Context, paneID, source string, lines int) (driver.PaneRead, error)
}

var (
	// ANSI styling around the chrome; strip before matching.
	ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]|\x1b\\][^\x07]*\x07")
)

// paneState is one agent's dialog awareness: the pill cue, the
// follow-up queue pi paints while working, and, when the chrome parses
// as a pi dialog, its rows, cursor and title.
type paneState struct {
	awaiting bool
	queue    []string
	dialog   *dialog.PiDialog
}

// parseMenu's job moved to dialog.Parse (internal/dialog), which reads
// every pi hint family - the plain select menu, the rpiv questionnaire,
// the editor overlay and the input line - off the same screen.

// awaitingDetector keeps a path-keyed map of agents whose pane shows
// dialog chrome. Every agent with a pane is read: the model picker and
// some extension dialogs park pi while the core reports plain done or
// working, so the status is no filter at all - the chrome decides.
// 30 lines per pane per tick keeps the pane.read load trivial.
type awaitingDetector struct {
	hc   paneSource
	poll time.Duration
	// onChange, when set, fires when any pane's cue or parsed dialog
	// changed - the stream loops use it to push dialog frames instead
	// of waiting for a session-file tick.
	onChange func()

	mu        sync.Mutex
	pane      map[string]paneState
	paneIDs   map[string]string
	emptySeen map[string]int
}

func newAwaitingDetector(hc paneSource, poll time.Duration) *awaitingDetector {
	return &awaitingDetector{hc: hc, poll: poll, pane: map[string]paneState{}, paneIDs: map[string]string{}, emptySeen: map[string]int{}}
}

// run drives the detector until ctx is done.
func (d *awaitingDetector) run(ctx context.Context) {
	t := time.NewTicker(d.poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.tick(ctx)
		}
	}
}

// tick re-reads every working agent's pane and swaps the map whole, so
// readers never see a half-updated state and vanished paths prune.
func (d *awaitingDetector) tick(ctx context.Context) {
	agents, err := d.hc.Agents(ctx)
	if err != nil {
		return // dead socket: keep the last state, retry next tick
	}
	next := map[string]paneState{}
	nextIDs := map[string]string{}
	changed := false
	for _, a := range agents {
		if a.Session == nil || a.PaneID == "" {
			continue
		}
		// source detection is the visible-screen read (live-
		// verified 2026-10-15): the tail of what pi paints now, never
		// scrollback, so an answered dialog buried above cannot match.
		// 30 lines: the questionnaire's rows plus its question, or an
		// editor's draft, must fit above the hint.
		pr, err := d.hc.PaneRead(ctx, a.PaneID, "detection", 30)
		if err != nil {
			continue
		}
		var st paneState
		if pr.Text != "" {
			plain := ansiRe.ReplaceAllString(pr.Text, "")
			// One cue set, shared with dialog.Open: the follow-up queue
			// panel and the trailing-window anchoring live there, and a
			// forked copy here already regressed once (the detector read a
			// queued session as waiting for input).
			st.awaiting = dialog.Open(plain)
			st.queue = parseFollowUpQueue(plain)
			st.dialog = dialog.Parse(pr.Text)
			if st.dialog != nil {
				delete(d.emptySeen, a.Session.Value)
			} else if e := dialog.EmptyEditorDialog(plain); e != nil {
				// One paint proves nothing: a just-submitted dialog's
				// repaint can transiently read as an emptied editor and
				// would flash an empty card. A real stuck editor survives
				// ticks, so require two consecutive ones.
				d.emptySeen[a.Session.Value]++
				if d.emptySeen[a.Session.Value] >= 2 {
					st.dialog = e
				}
			} else {
				delete(d.emptySeen, a.Session.Value)
			}
		}
		if st.awaiting || st.dialog != nil || len(st.queue) > 0 {
			next[a.Session.Value] = st
			nextIDs[a.Session.Value] = a.PaneID
		}
		prev, ok := d.pane[a.Session.Value]
		if !ok || prev.awaiting != st.awaiting || !dialog.Equal(prev.dialog, st.dialog) || !slices.Equal(prev.queue, st.queue) {
			changed = true
		}
	}
	d.mu.Lock()
	d.pane = next
	d.paneIDs = nextIDs
	d.mu.Unlock()
	if changed && d.onChange != nil {
		d.onChange()
	}
}

func (d *awaitingDetector) isAwaiting(path string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pane[path].awaiting
}

// queued returns the session's painted follow-up queue, never nil so
// the wire's non-omitempty queue field always marshals a real array.
func (d *awaitingDetector) queued(path string) []string {
	if d == nil {
		return []string{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if st, ok := d.pane[path]; ok && st.queue != nil {
		return st.queue
	}
	return []string{}
}

// parseFollowUpQueue reads pi's follow-ups panel out of the pane
// paint: a "follow-ups (N) · after this run" header, then ○/● rows
// until the panel's own hint bar or the footer. The queue exists only
// in the paint, never in the session file.
func parseFollowUpQueue(plain string) []string {
	lines := strings.Split(plain, "\n")
	start := -1
	for i, l := range lines {
		if strings.Contains(l, "follow-ups (") && strings.Contains(l, "after this run") {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	var rows []string
	for _, l := range lines[start+1:] {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "○") || strings.HasPrefix(t, "●") {
			rows = append(rows, strings.TrimSpace(strings.TrimLeft(t, "○● \t")))
			continue
		}
		break
	}
	return rows
}

// parsed returns the parsed pi dialog for a session path, or nil.
func (d *awaitingDetector) parsed(path string) *dialog.PiDialog {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.pane[path]
	if !ok {
		return nil
	}
	return st.dialog
}

// paneFor returns the pane id last seen carrying this session's
// dialog, for keyed follow-up work like the editor reveal scan.
func (d *awaitingDetector) paneFor(path string) string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.paneIDs[path]
}

// snapshot copies the awaiting flags for the sessions wire; always
// non-nil.
func (d *awaitingDetector) snapshot() map[string]bool {
	out := map[string]bool{}
	if d == nil {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, v := range d.pane {
		out[k] = v.awaiting
	}
	return out
}
