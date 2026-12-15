package dialog

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDriver is the five-method driver port with a stateful pane: the
// test paints screens and repains on key presses or pastes via the
// callbacks, so the verify-then-fire loops see pi's reactions.
type fakeDriver struct {
	mu     sync.Mutex
	screen string
	keys   [][]string
	types  []string
	writes []string
	err    map[string]int // "keys"|"type"|"write" -> next N calls fail

	onKeys  func(keys []string)
	onType  func(text string)
	onWrite func(text string)
}

func (f *fakeDriver) TargetForPath(ctx context.Context, path string) (string, error) {
	return "addr-1", nil
}

func (f *fakeDriver) ReadScreen(ctx context.Context, addr string, lines int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.screen, nil
}

func (f *fakeDriver) fail(kind string) bool {
	if f.err[kind] > 0 {
		f.err[kind]--
		return true
	}
	return false
}

func (f *fakeDriver) PressKeys(ctx context.Context, addr string, keys []string) error {
	f.mu.Lock()
	if f.fail("keys") {
		f.mu.Unlock()
		return errors.New("send failed")
	}
	f.keys = append(f.keys, keys)
	cb := f.onKeys
	f.mu.Unlock()
	if cb != nil {
		cb(keys)
	}
	return nil
}

func (f *fakeDriver) TypeText(ctx context.Context, addr, text string) error {
	f.mu.Lock()
	if f.fail("type") {
		f.mu.Unlock()
		return errors.New("send failed")
	}
	f.types = append(f.types, text)
	cb := f.onType
	f.mu.Unlock()
	if cb != nil {
		cb(text)
	}
	return nil
}

func (f *fakeDriver) Write(ctx context.Context, addr string, b []byte) error {
	f.mu.Lock()
	if f.fail("write") {
		f.mu.Unlock()
		return errors.New("send failed")
	}
	f.writes = append(f.writes, string(b))
	cb := f.onWrite
	f.mu.Unlock()
	if cb != nil {
		cb(string(b))
	}
	return nil
}

func (f *fakeDriver) keyLog() []string {
	var out []string
	for _, k := range f.keys {
		out = append(out, strings.Join(k, ","))
	}
	return out
}

func confirmTitled(title string) string {
	return " " + title + "\n\n❯ Yes\n  No\n↑↓ navigate  enter select  escape/ctrl+c cancel\n~/proj\n55.5k/1.0M tokens"
}

const toggleScreen = " Colors\n Choose colors\n❯ 1. [ ] Red\n  Include red.\n  2. [ ] Green\n  Include green.\n  3. [ ] Type something.\n  Submit\n" +
	" Enter to select · ↑/↓ to navigate · space to toggle · Esc to cancel"

const onTypeScreen = " Color\n Which flavor?\n  1. Red\n     Pick red.\n  2. Blue\n     Pick blue.\n❯ 3.\n" +
	" Enter to select · ↑/↓ to navigate · Esc to cancel · Ctrl+] to collapse · Shift+Enter for newline · Ctrl+U to clear"

const reviewScreen = " ←  □ Slice  ■ Named  ✓ Submit →\n Ready to submit your answers?\n❯ Submit answers\n  Review answers\n" +
	" Enter to select · ↑/↓ to navigate · Esc to cancel"

func answerModule(f *fakeDriver, reg *fakeRegistry, parses *fakeParses) *Module {
	if reg == nil {
		reg = &fakeRegistry{e: map[string]Registered{}}
	}
	if parses == nil {
		parses = &fakeParses{p: map[string]*PiDialog{}}
	}
	return New(f, parses, reg, &fakeDrafts{d: map[string]string{}}, NewMemos(time.Now), nil, time.Now)
}

// The id gate: without a registry entry only the synthesized pane id
// answers, and escape still goes out with a stale id as long as some
// dialog is on screen.
func TestAnswerIdGate(t *testing.T) {
	f := &fakeDriver{screen: confirmTitled("Allow edit?")}
	parses := &fakeParses{p: map[string]*PiDialog{"/s/a.jsonl": Parse(confirmTitled("Allow edit?"))}}
	m := answerModule(f, nil, parses)

	out := m.Answer(t.Context(), "/s/a.jsonl", Request{ID: "unknown", Answer: "yes"})
	if out.Kind != KindChanged || out.Cause != "id gate" {
		t.Fatalf("outcome=%+v, want changed by the id gate", out)
	}
	if len(f.keys) != 0 {
		t.Fatalf("keys=%v, want none", f.keyLog())
	}

	// The synthesized pane id passes the gate; esc dismisses.
	paneID := PaneID("/s/a.jsonl", parses.p["/s/a.jsonl"])
	out = m.Answer(t.Context(), "/s/a.jsonl", Request{ID: paneID, Answer: "escape"})
	if out.Kind != KindOK || !out.Sent || !out.OneShot {
		t.Fatalf("escape outcome=%+v, want a one-shot send", out)
	}
	if got := f.keyLog(); len(got) != 1 || got[0] != "esc" {
		t.Fatalf("keys=%v, want one esc", got)
	}
}

// A yes/no (and escape) answer must land on the dialog it was asked
// for: the dispatch re-read verifies the pane still shows that exact
// title, not just any confirm hint.
func TestAnswerTitleAnchor(t *testing.T) {
	f := &fakeDriver{screen: confirmTitled("Allow push?")}
	reg := &fakeRegistry{e: map[string]Registered{"/s/a.jsonl": {ID: "old", Kind: "confirm", Title: "Allow edit?"}}}
	m := answerModule(f, reg, nil)

	out := m.Answer(t.Context(), "/s/a.jsonl", Request{ID: "old", Answer: "yes"})
	if out.Kind != KindChanged || out.Cause != "dialog off screen" {
		t.Fatalf("outcome=%+v, want changed off screen", out)
	}
	if len(f.keys) != 0 {
		t.Fatalf("yes sent %d key calls into the wrong dialog", len(f.keys))
	}
}

// The claim is one-shot per id for confirms: a double tap 409s on the
// memo, and a provably failed send releases the claim so a retry can
// proceed.
func TestAnswerClaimLifecycle(t *testing.T) {
	f := &fakeDriver{screen: confirmTitled("Allow edit?"), err: map[string]int{}}
	reg := &fakeRegistry{e: map[string]Registered{"/s/a.jsonl": {ID: "real", Kind: "confirm", Title: "Allow edit?"}}}
	m := answerModule(f, reg, nil)

	if out := m.Answer(t.Context(), "/s/a.jsonl", Request{ID: "real", Answer: "yes"}); out.Kind != KindOK {
		t.Fatalf("first=%+v, want ok", out)
	}
	out := m.Answer(t.Context(), "/s/a.jsonl", Request{ID: "real", Answer: "yes"})
	if out.Kind != KindChanged || out.Cause != "memo claimed" {
		t.Fatalf("double tap=%+v, want changed memo claimed", out)
	}
	if n := len(f.keys); n != 1 {
		t.Fatalf("enters after dup=%d, want still 1", n)
	}

	// A send that provably failed releases the claim.
	m2 := answerModule(&fakeDriver{screen: confirmTitled("Allow edit?"), err: map[string]int{"keys": 1}}, reg, nil)
	out = m2.Answer(t.Context(), "/s/a.jsonl", Request{ID: "real", Answer: "yes"})
	if out.Kind != KindSendFailed {
		t.Fatalf("failing send=%+v, want 502 kind", out)
	}
	out = m2.Answer(t.Context(), "/s/a.jsonl", Request{ID: "real", Answer: "yes"})
	if out.Kind != KindOK {
		t.Fatalf("retry after failure=%+v, want ok", out)
	}
}

// pi's editor accepts as-is: yes is one enter, gated on the card's
// copy still matching the painted buffer.
func TestAnswerEditorYes(t *testing.T) {
	body := editorPaint("feat: one line\n")
	f := &fakeDriver{screen: body}
	reg := &fakeRegistry{e: map[string]Registered{"/s/e.jsonl": {ID: "ed", Kind: "editor", Title: "Commit staged changes with this message?"}}}
	m := answerModule(f, reg, nil)

	out := m.Answer(t.Context(), "/s/e.jsonl", Request{ID: "ed", Answer: "yes", Text: "feat: one line\n"})
	if out.Kind != KindOK || !out.OneShot {
		t.Fatalf("outcome=%+v, want a one-shot ok", out)
	}
	if got := f.keyLog(); len(got) != 1 || got[0] != "enter" {
		t.Fatalf("keys=%v, want one enter", got)
	}

	// A same-title successor holding different text refuses instead of
	// committing a buffer the user never saw.
	f2 := &fakeDriver{screen: editorPaint("feat: moved on\n")}
	m2 := answerModule(f2, reg, nil)
	out = m2.Answer(t.Context(), "/s/e.jsonl", Request{ID: "ed", Answer: "yes", Text: "feat: one line\n"})
	if out.Kind != KindChanged || out.Cause != "editor buffer moved on" {
		t.Fatalf("moved buffer=%+v, want changed", out)
	}
	if len(f2.keys) != 0 {
		t.Fatalf("keys=%v, want none", f2.keyLog())
	}
}

// Free text: blank and control bytes refuse before anything touches
// the pane; an inactive input row refuses rather than guessing; a
// live input row takes one forced send with no separate submit.
func TestAnswerFreeText(t *testing.T) {
	f := &fakeDriver{screen: onTypeScreen}
	reg := &fakeRegistry{e: map[string]Registered{"/s/t.jsonl": {ID: "dt", Kind: "custom", Title: "Color"}}}
	m := answerModule(f, reg, nil)

	if out := m.Answer(t.Context(), "/s/t.jsonl", Request{ID: "dt", Answer: "type", Text: "  "}); out.Kind != KindBadRequest {
		t.Fatalf("blank=%+v, want bad request", out)
	}
	if out := m.Answer(t.Context(), "/s/t.jsonl", Request{ID: "dt", Answer: "type", Text: "a\x02b"}); out.Kind != KindControlChars {
		t.Fatalf("controls=%+v, want control chars kind", out)
	}
	if out := m.Answer(t.Context(), "/s/t.jsonl", Request{ID: "dt", Answer: "type", Text: "pizza"}); out.Kind != KindOK || !out.Sent {
		t.Fatalf("send=%+v, want ok", out)
	}
	if len(f.types) != 1 || f.types[0] != "pizza" {
		t.Fatalf("types=%v, want one pizza", f.types)
	}
	if len(f.keys) != 0 {
		t.Fatalf("keys=%v, want none (hc appends the enter)", f.keyLog())
	}

	// A questionnaire row that needs selecting first: typing here
	// would answer the row selection, not fill the input.
	f2 := &fakeDriver{screen: askUserScreen}
	m2 := answerModule(f2, reg, nil)
	out := m2.Answer(t.Context(), "/s/t.jsonl", Request{ID: "dt", Answer: "type", Text: "pizza"})
	if out.Kind != KindChanged || out.Cause != "input not active" {
		t.Fatalf("inactive=%+v, want changed input not active", out)
	}
}

// The option walk aims downward, verifies the cursor on the target
// row, then fires; a multi-question questionnaire that parks on the
// review screen gets its Submit answers row pressed too.
func TestAnswerOptionWalkAndAutoSubmit(t *testing.T) {
	after := " Color\n Which color, Red or Blue?\n  1. Red\n     Pick red.\n❯ 2. Blue\n     Pick blue.\n  3. Type something.\n" +
		" Enter to select · ↑/↓ to navigate · n to add notes · Esc to cancel · Ctrl+] to collapse"
	f := &fakeDriver{screen: askUserScreen}
	f.onKeys = func(keys []string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(keys) == 1 && keys[0] == "down" {
			f.screen = after // pi repainted: the cursor now sits on Blue
		}
		if len(keys) == 1 && keys[0] == "enter" {
			f.screen = reviewScreen // the questionnaire parks on its review screen
		}
	}
	reg := &fakeRegistry{e: map[string]Registered{"/s/a.jsonl": {ID: "dq", Kind: "custom", Title: "Color"}}}
	m := answerModule(f, reg, nil)

	out := m.Answer(t.Context(), "/s/a.jsonl", Request{ID: "dq", Answer: "Blue"})
	if out.Kind != KindOK {
		t.Fatalf("outcome=%+v, want ok", out)
	}
	got := f.keyLog()
	if len(got) != 3 || got[0] != "down" || got[1] != "enter" || got[2] != "enter" {
		t.Fatalf("keys=%v, want down+enter+enter (auto-submit)", got)
	}
}

// A toggle aims and presses space, no submit; the cached parse fast
// path skips straight to the walk.
func TestAnswerToggle(t *testing.T) {
	focused := " Colors\n Choose colors\n  1. [ ] Red\n  Include red.\n❯ 2. [ ] Green\n  Include green.\n  3. [ ] Type something.\n  Submit\n" +
		" Enter to select · ↑/↓ to navigate · space to toggle · Esc to cancel"
	f := &fakeDriver{screen: toggleScreen}
	f.onKeys = func(keys []string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(keys) == 1 && keys[0] == "down" {
			f.screen = focused // pi repainted: the cursor now sits on Green
		}
	}
	parses := &fakeParses{p: map[string]*PiDialog{"/s/m.jsonl": Parse(toggleScreen)}}
	reg := &fakeRegistry{e: map[string]Registered{"/s/m.jsonl": {ID: "dm", Kind: "custom", Title: "Colors"}}}
	m := answerModule(f, reg, parses)

	out := m.Answer(t.Context(), "/s/m.jsonl", Request{ID: "dm", Answer: "toggle", Text: "Green"})
	if out.Kind != KindOK {
		t.Fatalf("outcome=%+v, want ok", out)
	}
	got := f.keyLog()
	if len(got) != 2 || got[0] != "down" || got[1] != "space" {
		t.Fatalf("keys=%v, want down+space", got)
	}
}

// The rewrite clears per line, pastes, verifies the buffer on the
// fresh screen, then fires one enter; oversized buffers refuse up
// front and a mismatched paste refuses with the rewrite mismatch.
func TestAnswerEditorRewrite(t *testing.T) {
	reg := &fakeRegistry{e: map[string]Registered{"/s/e.jsonl": {ID: "ed", Kind: "editor", Title: "Commit staged changes with this message?"}}}

	f := &fakeDriver{screen: editorPaint("feat: old\n")}
	f.onWrite = func(text string) {
		f.mu.Lock()
		f.screen = editorPaint(text + "\n")
		f.mu.Unlock()
	}
	m := answerModule(f, reg, nil)
	out := m.Answer(t.Context(), "/s/e.jsonl", Request{ID: "ed", Answer: "type", Text: "feat: new", Was: "feat: old\n"})
	if out.Kind != KindOK || !out.OneShot {
		t.Fatalf("outcome=%+v, want a one-shot ok", out)
	}
	if len(f.writes) != 1 || f.writes[0] != "feat: new" {
		t.Fatalf("writes=%v, want one paste", f.writes)
	}
	if got := f.keyLog(); len(got) != 2 || got[0] != "ctrl+a,ctrl+k,backspace" || got[1] != "enter" {
		t.Fatalf("keys=%v, want clear+enter", got)
	}

	// Oversized: the clear loop would half-clear before refusing, so
	// the size gate refuses up front and pi is untouched.
	long := strings.Repeat("line\n", 65)
	f2 := &fakeDriver{screen: editorPaint(long)}
	m2 := answerModule(f2, reg, nil)
	out = m2.Answer(t.Context(), "/s/e.jsonl", Request{ID: "ed", Answer: "type", Text: "x", Was: long})
	if out.Kind != KindEditorTooLong {
		t.Fatalf("too long=%+v, want editor too long", out)
	}
	if len(f2.keys) != 0 || len(f2.writes) != 0 {
		t.Fatalf("keys=%v writes=%v, want none", f2.keyLog(), f2.writes)
	}

	// A paste that never shows up on the screen refuses with the
	// distinct mismatch body: pi holds the text unsubmitted.
	f3 := &fakeDriver{screen: editorPaint("feat: old\n")}
	f3.onWrite = func(text string) {
		f3.mu.Lock()
		f3.screen = editorPaint("something else entirely")
		f3.mu.Unlock()
	}
	m3 := answerModule(f3, reg, nil)
	out = m3.Answer(t.Context(), "/s/e.jsonl", Request{ID: "ed", Answer: "type", Text: "feat: new", Was: "feat: old\n"})
	if out.Kind != KindRewriteMismatch {
		t.Fatalf("mismatch=%+v, want rewrite mismatch", out)
	}
	if got := f3.keyLog(); len(got) != 1 {
		t.Fatalf("keys=%v, want no enter after mismatch", got)
	}
}

// The option walk always travels downward: pi's SelectList wraps and
// only downward travel is verified before the enter.
func TestAimSteps(t *testing.T) {
	if aimSteps(0, 2, 3) != 2 || aimSteps(2, 1, 3) != 2 || aimSteps(1, 1, 3) != 0 {
		t.Fatal("aimSteps wrong")
	}
	if aimSteps(0, 0, 0) != 0 {
		t.Fatal("empty option list must aim nowhere")
	}
}
