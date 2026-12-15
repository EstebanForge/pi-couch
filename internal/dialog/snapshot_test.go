package dialog

import (
	"encoding/json"
	"testing"
)

type fakeParses struct{ p map[string]*PiDialog }

func (f *fakeParses) Parsed(path string) *PiDialog { return f.p[path] }

type fakeRegistry struct{ e map[string]Registered }

func (f *fakeRegistry) Entry(path string) (Registered, bool) {
	e, ok := f.e[path]
	return e, ok
}

type fakeDrafts struct{ d map[string]string }

func (f *fakeDrafts) DraftForPath(path string) string { return f.d[path] }

func snapModule(p *fakeParses, r *fakeRegistry, d *fakeDrafts) *Module {
	if p == nil {
		p = &fakeParses{p: map[string]*PiDialog{}}
	}
	if r == nil {
		r = &fakeRegistry{e: map[string]Registered{}}
	}
	if d == nil {
		d = &fakeDrafts{d: map[string]string{}}
	}
	return New(nil, p, r, d, nil, nil, nil)
}

const snapPane = askUserScreen

// The registry entry wins while herdr reports blocked; without the
// badge the pane parse is the durable source and mints a pane- id.
func TestSnapshotEntryPreference(t *testing.T) {
	m := snapModule(&fakeParses{p: map[string]*PiDialog{"/s/a.jsonl": Parse(snapPane)}}, &fakeRegistry{e: map[string]Registered{
		"/s/a.jsonl": {ID: "d1", Kind: "confirm", Title: "Allow?"},
	}}, nil)

	w, ok := m.Snapshot("/s/a.jsonl", "blocked")
	if !ok || w.ID != "d1" || w.Kind != "confirm" || w.Title != "Allow?" {
		t.Fatalf("blocked: ok=%v wire=%+v", ok, w)
	}
	if w.Body == "" || len(w.Options) != 3 || w.Options[0].Label != "Red" {
		t.Fatalf("entry identity must ride the parse content: %+v", w)
	}

	w, ok = m.Snapshot("/s/a.jsonl", "working")
	if !ok || w.ID == "d1" || w.Kind != "select" || w.Title != "Color" {
		t.Fatalf("unbadged: ok=%v wire=%+v, want the pane identity", ok, w)
	}
	if w.ID == "" || w.ID == "d1" {
		t.Fatalf("unbadged id=%q, want a synthesized one", w.ID)
	}
}

// An ask is answered from its questions: the rpiv overlay parses into
// garbage rows, so the parse must not leak into the card, and the ask
// shows even without the blocked badge.
func TestSnapshotAskExemption(t *testing.T) {
	m := snapModule(&fakeParses{p: map[string]*PiDialog{"/s/a.jsonl": Parse("Deploy?\n[ ] GitHub Release\n[ ] Manual install")}}, &fakeRegistry{e: map[string]Registered{
		"/s/a.jsonl": {ID: "ask1", Kind: "ask", Questions: []AskQuestion{
			{Question: "q1", Header: "Deploy", Options: []AskOption{{Label: "a"}, {Label: "b"}}},
			{Question: "q2", Options: []AskOption{{Label: "c"}}},
		}},
	}}, nil)

	for _, badge := range []string{"blocked", "working", ""} {
		w, ok := m.Snapshot("/s/a.jsonl", badge)
		if !ok || w.Kind != "ask" || w.ID != "ask1" {
			t.Fatalf("badge %q: ok=%v wire=%+v", badge, ok, w)
		}
		if len(w.Questions) != 2 || w.Title != "Deploy" {
			t.Fatalf("badge %q: questions=%d title=%q", badge, len(w.Questions), w.Title)
		}
		if w.Body != "" || len(w.Options) != 0 || w.Cursor != 0 {
			t.Fatalf("badge %q: pane parse leaked into the ask wire: %+v", badge, w)
		}
	}
}

// The card's content comes from the pane parse, whatever kind the
// entry reported: the questionnaire arrives as "custom" with an empty
// title, and only the pane knows what it asks. The wire round-trips.
func TestSnapshotCarriesParsedDialog(t *testing.T) {
	m := snapModule(&fakeParses{p: map[string]*PiDialog{"/s/a.jsonl": Parse(snapPane)}}, &fakeRegistry{e: map[string]Registered{
		"/s/a.jsonl": {ID: "d1", Kind: "custom"},
	}}, nil)

	w, ok := m.Snapshot("/s/a.jsonl", "blocked")
	if !ok || w.ID != "d1" || w.Kind != "custom" {
		t.Fatalf("wire=%+v ok=%v", w, ok)
	}
	if w.Title != "Color" {
		t.Errorf("title=%q, want the pane's Color", w.Title)
	}
	if w.Body != "Which color, Red or Blue?" {
		t.Errorf("body=%q", w.Body)
	}
	if len(w.Options) != 3 || w.Options[0].Label != "Red" || w.Options[0].Description != "Pick red." || w.Cursor != 0 {
		t.Fatalf("options=%+v cursor=%d", w.Options, w.Cursor)
	}

	if _, ok := m.Snapshot("/s/none.jsonl", "blocked"); ok {
		t.Fatal("unknown session must carry no dialog")
	}

	b, err := json.Marshal(&w)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, k := range []string{"id", "kind", "title", "body", "options", "cursor"} {
		if _, ok := back[k]; !ok {
			t.Errorf("wire json missing %s: %s", k, b)
		}
	}
}

// A scrolled editor prefills from the tool-call draft, not the painted
// tail; without a draft the tail sheds pi's chrome instead. An
// untitled editor card is the commit message.
func TestSnapshotEditorPrefill(t *testing.T) {
	scrolled := Parse(editorPaint("feat: old\n")) // not scrolled; build a real one below
	_ = scrolled
	screen := "────────────────────────────────────────────────────────────\n" +
		" Commit staged changes with this message?\n" +
		"────── ↑ 24 more ────────────────────────────────────────────\n" +
		"the visible tail\nlines two\n" +
		"────────────────────────────────────────────────────────────\n" +
		" enter submit  shift+enter/ctrl+j newline  escape/ctrl+c cancel  ctrl+g external editor"
	p := Parse(screen)
	if p == nil || !p.Scrolled || p.Kind != "editor" {
		t.Fatalf("fixture parse: %+v", p)
	}
	drafts := &fakeDrafts{d: map[string]string{"/s/e.jsonl": "feat: whole draft"}}
	parses := &fakeParses{p: map[string]*PiDialog{"/s/e.jsonl": p, "/s/f.jsonl": p}}
	reg := &fakeRegistry{e: map[string]Registered{
		"/s/e.jsonl": {ID: "e1", Kind: "editor"},
		"/s/f.jsonl": {ID: "f1", Kind: "editor"},
	}}
	m := snapModule(parses, reg, drafts)

	w, ok := m.Snapshot("/s/e.jsonl", "blocked")
	if !ok || w.Body != "feat: whole draft" || w.Scrolled {
		t.Fatalf("prefill: body=%q scrolled=%v", w.Body, w.Scrolled)
	}

	w, ok = m.Snapshot("/s/f.jsonl", "blocked")
	if !ok || w.Body != "the visible tail\nlines two" || !w.Scrolled {
		t.Fatalf("no draft: body=%q scrolled=%v, want the chrome-stripped tail", w.Body, w.Scrolled)
	}
	if w.Title != "Commit staged changes with this message?" {
		t.Errorf("titled editor title=%q", w.Title)
	}

	// A paint with no title row at all falls back to the commit-message
	// card title.
	titleless := Parse("────────────────────────────────────────────────────────────\n" +
		"feat: subject\n" +
		"────────────────────────────────────────────────────────────\n\n" +
		" enter submit  shift+enter/ctrl+j newline  escape/ctrl+c cancel  ctrl+g external editor")
	if titleless == nil || titleless.Title != "" || titleless.Kind != "editor" {
		t.Fatalf("fixture parse: %+v", titleless)
	}
	parses.p["/s/g.jsonl"] = titleless
	reg.e["/s/g.jsonl"] = Registered{ID: "g1", Kind: "editor"}
	w, ok = m.Snapshot("/s/g.jsonl", "blocked")
	if !ok || w.Title != "Commit message" {
		t.Fatalf("untitled editor title=%q ok=%v", w.Title, ok)
	}
}

// A flaked tick must not close the phone card mid-answer: the last
// good composition for the same id is served until the parse
// recovers. A different id gets the bare entry card, and a dialog
// that is gone gets nothing.
func TestSnapshotLatchWhileFlaky(t *testing.T) {
	reg := &fakeRegistry{e: map[string]Registered{
		"/s/a.jsonl": {ID: "d1", Kind: "confirm", Title: "Allow?"},
	}}
	parses := &fakeParses{p: map[string]*PiDialog{"/s/a.jsonl": Parse(snapPane)}}
	m := snapModule(parses, reg, nil)

	good, ok := m.Snapshot("/s/a.jsonl", "blocked")
	if !ok || good.Body == "" {
		t.Fatalf("first tick: %+v", good)
	}

	parses.p["/s/a.jsonl"] = nil // the read flakes
	w, ok := m.Snapshot("/s/a.jsonl", "blocked")
	if !ok || w.Body != good.Body || len(w.Options) != len(good.Options) {
		t.Fatalf("latched: ok=%v wire=%+v, want the last good composition", ok, w)
	}

	reg.e["/s/a.jsonl"] = Registered{ID: "d2", Kind: "confirm", Title: "Next?"}
	w, ok = m.Snapshot("/s/a.jsonl", "blocked")
	if !ok || w.ID != "d2" || w.Body != "" || len(w.Options) != 0 {
		t.Fatalf("new dialog: ok=%v wire=%+v, want a bare entry card", ok, w)
	}

	delete(reg.e, "/s/a.jsonl")
	if _, ok := m.Snapshot("/s/a.jsonl", "blocked"); ok {
		t.Fatal("dialog gone must carry no card")
	}
	// The latch must have been forgotten: a new dialog on this path
	// starts bare, not with the previous dialog's body.
	reg.e["/s/a.jsonl"] = Registered{ID: "d3", Kind: "confirm", Title: "Third?"}
	w, ok = m.Snapshot("/s/a.jsonl", "blocked")
	if !ok || w.Body != "" {
		t.Fatalf("stale latch: ok=%v body=%q", ok, w.Body)
	}
}

// The synthesized pane id is stable across ticks and insensitive to
// cursor moves; option labels are identity, not noise.
func TestPaneIDStable(t *testing.T) {
	p := Parse(snapPane)
	if PaneID("/s/a.jsonl", p) == "" {
		t.Fatal("parsed screen must mint an id")
	}
	first := PaneID("/s/a.jsonl", p)
	if again := PaneID("/s/a.jsonl", p); again != first {
		t.Error("synthesized id must be stable across ticks")
	}
	moved := *p
	moved.Cursor = 2
	if PaneID("/s/a.jsonl", &moved) != first {
		t.Error("cursor movement must not mint a new identity mid-answer")
	}
	relabeled := *p
	relabeled.Options[0].Label = "Crimson"
	if PaneID("/s/a.jsonl", &relabeled) == first {
		t.Error("relabeled rows are a different dialog")
	}
	if PaneID("/s/a.jsonl", nil) != "" {
		t.Error("nil parse must carry no id")
	}
	if PaneID("/s/other.jsonl", p) == first {
		t.Error("identity binds to the session path")
	}
}
