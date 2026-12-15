package dialog

import (
	"context"
	"strings"
	"time"
)

// Request is one phone answer attempt against the dialog on a
// session's pane.
type Request struct {
	ID     string
	Answer string // yes, no, toggle, type, escape - any other word is an option label
	Text   string
	// Was is the body the card answered against; the editor type verb
	// uses it as content proof before rewriting pi's buffer.
	Was string
}

// Kind is the outcome vocabulary; the HTTP adapter maps each kind to
// one status code and JSON body, byte-identical to the pre-module
// wire (the SPA's DialogActions copy per failure mode).
type Kind int

const (
	KindOK Kind = iota
	KindChanged
	KindSendFailed
	KindBadRequest
	KindControlChars
	KindEditorTooLong
	KindRewriteMismatch
	KindRewriteAbandoned
)

// Outcome reports one answer attempt. Cause names the refusal for the
// adapter's wide event; the module also logs the structured refusal
// diagnostics itself.
type Outcome struct {
	Kind    Kind
	Cause   string
	Sent    bool // keys went out
	OneShot bool // confirm, escape, editor submit: one answer per id
}

// Answer runs one answer attempt: id gate, claim, verify-then-fire
// dispatch, release-on-failure. Escape keeps its stale-id bypass: esc
// dismisses whatever is open, so a stale id must not strand a cancel.
// Claim before any key goes out: a double-tap racing the pane
// re-reads would send a second Enter, which answers whatever pi shows
// next. Any outcome that did not complete a send releases the claim
// so a corrected retry can proceed; option and free-text answers
// release on success too, because a multi-question rpiv dialog keeps
// one id across its questions - only confirms, escapes and editor
// submits are one-shot per id.
func (m *Module) Answer(ctx context.Context, path string, req Request) Outcome {
	entry, has := m.reg.Entry(path)
	if !has || entry.ID == "" || entry.ID != req.ID {
		// The bridge entry is the usual id source, but a dialog the
		// pane still shows is answerable through the synthesized pane
		// id even after the entry expired; the dispatch re-reads and
		// re-parses the pane before any key goes out.
		paneID := PaneID(path, m.parses.Parsed(path))
		if req.ID == "" || req.ID != paneID {
			if !(req.Answer == "escape" && m.parses.Parsed(path) != nil) {
				m.warn("dialog answer refused", "cause", "id gate",
					"session", path, "req_id", req.ID, "bridge_id", entry.ID, "has_bridge", has,
					"pane_id_computed", paneID, "pane_parsed", m.parses.Parsed(path) != nil)
				return Outcome{Kind: KindChanged, Cause: "id gate"}
			}
		}
	}
	// Identity target for the dispatch's re-read: a matched bridge
	// entry anchors on its title (the pane parse cannot mint bridge
	// uuids); a synthesized pane id anchors on itself.
	expectID, expectTitle := req.ID, ""
	if has && entry.ID != "" && entry.ID == req.ID {
		expectTitle = entry.Title
	}
	if !m.claims.Claim(req.ID) {
		m.warn("dialog answer refused", "cause", "memo claimed", "session", path, "req_id", req.ID)
		return Outcome{Kind: KindChanged, Cause: "memo claimed"}
	}
	out := m.dispatch(ctx, path, req, expectID, expectTitle)
	if !out.Sent || !out.OneShot {
		m.claims.Release(req.ID)
	}
	return out
}

// dispatch runs the verify-then-fire attempt. expectID/expectTitle
// are the identity the pane must still show: yes/no and escape verify
// the fresh parse matches, not merely that some dialog is up. yes on
// an editor is the submit-as-is accept, content-checked against the
// card's copy; type on an editor rewrites the buffer through rewrite.
func (m *Module) dispatch(ctx context.Context, path string, req Request, expectID, expectTitle string) Outcome {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if m.drv == nil {
		// No driver: nothing can be verified or sent; refuse in-band.
		return Outcome{Kind: KindChanged, Cause: "no driver"}
	}
	addr, err := m.drv.TargetForPath(ctx, path)
	if err != nil {
		m.warn("dialog answer refused", "cause", "target unresolved", "session", path, "err", err.Error())
		return Outcome{Kind: KindChanged, Cause: "target unresolved"}
	}
	// stillUp reports whether the re-read shows the targeted dialog.
	stillUp := func(screen string) bool {
		p := Parse(screen)
		if p == nil {
			return false
		}
		if expectTitle != "" {
			return p.Title == expectTitle
		}
		if strings.HasPrefix(expectID, "pane-") {
			return PaneID(path, p) == expectID
		}
		// A bridge uuid has no pane-hash counterpart. Its registry
		// match above plus a live dialog here is the identity gate.
		return true
	}
	// offScreenArgs names why a read failed the identity gate, so a
	// refusal diagnoses from the journal alone: dead read vs nil parse
	// vs title drift.
	offScreenArgs := func(ok bool, screen string) []any {
		args := []any{"cause", "dialog off screen", "session", path, "read_ok", ok}
		if !ok {
			return args
		}
		if p := Parse(screen); p != nil {
			args = append(args, "parse_ok", true, "parsed_title", p.Title, "expect_title", expectTitle)
		} else {
			args = append(args, "parse_ok", false, "expect_title", expectTitle)
		}
		return args
	}
	offScreen := func(ok bool, screen string) Outcome {
		m.warn("dialog answer refused", offScreenArgs(ok, screen)...)
		return Outcome{Kind: KindChanged, Cause: "dialog off screen", OneShot: true}
	}
	read := func() (string, bool) {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err != nil {
			select {
			case <-ctx.Done():
				return "", false
			case <-time.After(300 * time.Millisecond):
			}
			screen, err = m.drv.ReadScreen(ctx, addr, 60)
			if err != nil {
				return "", false
			}
		}
		return screen, true
	}

	answer, text, was := req.Answer, req.Text, req.Was
	if answer == "option" || answer == "toggle" {
		if _, ok := toggleOption(m.parses.Parsed(path), text); ok {
			return m.option(ctx, addr, text, false)
		}
	}

	switch {
	case answer == "yes" || answer == "no":
		screen, ok := read()
		if !ok || !stillUp(screen) {
			return offScreen(ok, screen)
		}
		// pi's editor accepts as-is: the buffer lives in pi, so yes is
		// one enter on the targeted editor. The unscrolled buffer is
		// verifiable, so the card's served copy must still match what
		// pi paints - a same-title successor dialog then refuses
		// instead of committing a buffer the user never saw. A scrolled
		// editor paints only the tail, so it rests on the identity gate.
		// Rewriting a buffer is the type verb's job (rewrite).
		if p := Parse(screen); p != nil && p.Kind == "editor" {
			if answer != "yes" {
				m.warn("dialog answer refused", "cause", "editor has no no", "session", path)
				return Outcome{Kind: KindChanged, Cause: "editor has no no", OneShot: true}
			}
			if !p.Scrolled {
				served := strings.Join(strings.Fields(text), " ")
				painted := strings.Join(strings.Fields(p.Body), " ")
				if served == "" || served != painted {
					m.warn("dialog answer refused", "cause", "editor buffer moved on", "session", path)
					return Outcome{Kind: KindChanged, Cause: "editor buffer moved on", OneShot: true}
				}
			}
			return m.send(ctx, addr, "", []string{"enter"}, true)
		}
		if !ConfirmOnScreen(screen) {
			m.warn("dialog answer refused", "cause", "confirm off screen", "session", path)
			return Outcome{Kind: KindChanged, Cause: "confirm off screen", OneShot: true}
		}
		keys := []string{"enter"}
		if answer == "no" {
			keys = []string{"down", "enter"}
		}
		return m.send(ctx, addr, "", keys, true)

	case answer == "type":
		return m.freeText(ctx, addr, path, text, was)

	case answer == "toggle":
		return m.option(ctx, addr, text, false)

	case answer == "escape":
		screen, ok := read()
		// Esc dismisses whatever dialog is open; stranding the card on
		// an identity mismatch is worse than a redundant esc. Only a
		// dialog-less screen refuses, protecting pi's idle editor.
		if !ok || !Open(screen) {
			return offScreen(ok, screen)
		}
		return m.send(ctx, addr, "", []string{"esc"}, true)

	default:
		return m.option(ctx, addr, answer, true)
	}
}

// toggleOption finds a checkbox row by label on the cached parse: the
// fast path that skips the fresh read when the detector's parse
// already knows the row. Input mode means the free-text row is live,
// not a checkbox to toggle.
func toggleOption(p *PiDialog, want string) (PiDialogOption, bool) {
	if p == nil || p.InputMode {
		return PiDialogOption{}, false
	}
	for _, o := range p.Options {
		if o.Checkbox && o.Number > 0 && strings.TrimSpace(o.Label) == strings.TrimSpace(want) {
			return o, true
		}
	}
	return PiDialogOption{}, false
}

// send pushes one text-or-keys step. Key presses and forced sends
// keep the bar on failure (502), the one refusal the client retries.
func (m *Module) send(ctx context.Context, addr, text string, keys []string, oneShot bool) Outcome {
	var err error
	if text != "" {
		err = m.drv.TypeText(ctx, addr, text)
	} else {
		err = m.drv.PressKeys(ctx, addr, keys)
	}
	if err != nil {
		m.error("dialog answer", "err", err)
		return Outcome{Kind: KindSendFailed, OneShot: oneShot}
	}
	return Outcome{Kind: KindOK, Sent: true, OneShot: oneShot}
}

// freeText answers input widgets with one forced send (hc appends the
// Enter, which inputs take as submit); an editor goes to rewrite. The
// post-send echo check only logs - the answer already went out.
func (m *Module) freeText(ctx context.Context, addr, sessionPath, text, was string) Outcome {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Outcome{Kind: KindBadRequest, Cause: "blank text"}
	}
	if HasControls(trimmed) {
		// Same rule as the composer: control bytes would drive pi's
		// TUI, not fill the input.
		return Outcome{Kind: KindControlChars, Cause: "control characters"}
	}
	var p *PiDialog
	for settle := 0; settle < 4; settle++ {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err != nil {
			select {
			case <-ctx.Done():
				return Outcome{Kind: KindChanged, Cause: "read ctx done"}
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		p = Parse(screen)
		if p == nil && EditorPaneEmpty(screen) {
			// An emptied editor parses nil; it is unanswerable, and
			// typing into it would only paint the buffer.
			p = &PiDialog{Kind: "editor"}
		}
		if p != nil {
			break
		}
		select {
		case <-ctx.Done():
			return Outcome{Kind: KindChanged, Cause: "entry unparseable"}
		case <-time.After(250 * time.Millisecond):
		}
	}
	if p == nil {
		m.warn("dialog answer refused", "cause", "entry unparseable", "session", sessionPath)
		return Outcome{Kind: KindChanged, Cause: "entry unparseable"}
	}
	if p.Kind == "editor" {
		return m.rewrite(ctx, addr, sessionPath, p, trimmed, was)
	}
	if !p.InputMode && p.Kind != "input" {
		// A questionnaire row that needs selecting first: hc's send
		// carries its own Enter, so typing here would answer the row
		// selection, not fill the input. Refuse rather than guess.
		m.warn("dialog answer refused", "cause", "input not active", "session", sessionPath)
		return Outcome{Kind: KindChanged, Cause: "input not active"}
	}
	one := strings.Join(strings.Fields(trimmed), " ")
	out := m.send(ctx, addr, one, nil, false)
	if out.Sent {
		if screen, err := m.drv.ReadScreen(ctx, addr, 60); err == nil && !EchoHit(screen, one) {
			m.warn("typed answer echo missing", "session", sessionPath)
		}
	}
	return out
}

// rewrite replaces pi's editor buffer with the typed text: per line,
// one ctrl+a/ctrl+k/backspace keys call clears the buffer (pi drops
// burst key batches, so each iteration rides its own call), a raw
// paste writes the new text, and a content match on the fresh screen
// gates the single enter submit. Scrolled editors refuse: the painted
// body is a tail fragment, so the clear count is unknown. was is the
// served body the card answered against - proof the user saw this
// buffer; without it a same-title successor would be rewritten
// unseen. The dialog is re-read mid-loop and before the paste so a
// dialog dismissed mid-rewrite cannot leave its clears and paste in
// pi's main prompt editor.
func (m *Module) rewrite(ctx context.Context, addr, sessionPath string, p *PiDialog, text, was string) Outcome {
	if p.Scrolled {
		m.warn("dialog answer refused", "cause", "scrolled editor", "session", sessionPath)
		return Outcome{Kind: KindChanged, Cause: "scrolled editor"}
	}
	if was != "" && strings.Join(strings.Fields(was), " ") != strings.Join(strings.Fields(p.Body), " ") {
		m.warn("dialog answer refused", "cause", "editor buffer moved on", "session", sessionPath)
		return Outcome{Kind: KindChanged, Cause: "editor buffer moved on"}
	}
	lines := strings.Count(p.Body, "\n") + 1
	if lines > 64 {
		// The clear loop would leave the buffer half-cleared before the
		// verify loop refuses; refusing up front keeps pi untouched.
		m.warn("dialog answer refused", "cause", "editor too long", "session", sessionPath)
		return Outcome{Kind: KindEditorTooLong, Cause: "editor too long"}
	}
	// editorUp re-reads and reports whether the editor still holds the
	// buffer this rewrite started on (empty counts: the clears made it
	// so). Anything else up there means the dialog is gone or swapped
	// and the remaining keys would hit pi's idle editor.
	editorUp := func() bool {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err != nil {
			return true
		}
		q := Parse(screen)
		if q == nil {
			return EditorPaneEmpty(screen)
		}
		if q.Kind != "editor" {
			return false
		}
		return q.Scrolled || strings.Join(strings.Fields(q.Body), " ") == strings.Join(strings.Fields(p.Body), " ")
	}
	for i := 0; i < lines; i++ {
		if err := m.drv.PressKeys(ctx, addr, []string{"ctrl+a", "ctrl+k", "backspace"}); err != nil {
			m.warn("dialog answer refused", "cause", "editor clear failed", "session", sessionPath, "err", err.Error())
			return Outcome{Kind: KindChanged, Cause: "editor clear failed"}
		}
		if (i+1)%8 == 0 && !editorUp() {
			m.warn("dialog answer refused", "cause", "editor gone mid rewrite", "session", sessionPath)
			return Outcome{Kind: KindRewriteAbandoned, Cause: "editor gone mid rewrite"}
		}
		select {
		case <-ctx.Done():
			return Outcome{Kind: KindChanged, Cause: "rewrite ctx done"}
		case <-time.After(200 * time.Millisecond):
		}
	}
	if !editorUp() {
		// The paste must never land after the dialog left: the clears
		// would sit in pi's main editor with the new text on top.
		m.warn("dialog answer refused", "cause", "editor gone before paste", "session", sessionPath)
		return Outcome{Kind: KindRewriteAbandoned, Cause: "editor gone before paste"}
	}
	if err := m.drv.Write(ctx, addr, []byte(text)); err != nil {
		m.warn("dialog answer refused", "cause", "editor paste failed", "session", sessionPath, "err", err.Error())
		return Outcome{Kind: KindChanged, Cause: "editor paste failed"}
	}
	// The clear and the paste are blind; the screen is the only truth
	// before the one-shot enter. A mismatched buffer holds the new text
	// unsubmitted: escape on the card cancels, and pi re-raises the
	// dialog on the next commit.
	want := strings.Join(strings.Fields(text), " ")
	matched := false
loop:
	for settle := 0; settle < 4; settle++ {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err != nil {
			select {
			case <-ctx.Done():
				break loop
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		q := Parse(screen)
		if q == nil && EditorPaneEmpty(screen) {
			q = &PiDialog{Kind: "editor"}
		}
		if q != nil && q.Kind == "editor" && strings.Join(strings.Fields(q.Body), " ") == want {
			matched = true
			break
		}
		select {
		case <-ctx.Done():
			break loop
		case <-time.After(250 * time.Millisecond):
		}
	}
	if !matched {
		m.warn("dialog answer refused", "cause", "editor rewrite mismatch", "session", sessionPath)
		// Distinct from "changed": pi's buffer now holds the typed text
		// unsubmitted, so the card can tell the user the text is in pi.
		return Outcome{Kind: KindRewriteMismatch, Cause: "editor rewrite mismatch"}
	}
	return m.send(ctx, addr, "", []string{"enter"}, true)
}

// option walks pi's dialog cursor to the option and confirms it,
// settle-verified: re-read, aim, verify the cursor, then fire. With
// submit=false it is the toggle: aim, space, no auto-submit; the
// dispatch's identity gate bounds drift.
func (m *Module) option(ctx context.Context, addr, want string, submit bool) Outcome {
	var p *PiDialog
	target := -1
	for attempt := 0; attempt < 3; attempt++ {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err != nil {
			select {
			case <-ctx.Done():
				m.warn("dialog answer refused", "cause", "settle ctx done", "addr", addr)
				return Outcome{Kind: KindChanged, Cause: "settle ctx done"}
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		p = Parse(screen)
		if p == nil {
			// A mid-repaint screen parses nothing; settle and re-read
			// within the same attempt budget instead of refusing.
			select {
			case <-ctx.Done():
				return Outcome{Kind: KindChanged, Cause: "parse never settled"}
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		if len(p.Options) == 0 {
			return Outcome{Kind: KindChanged, Cause: "no options on screen"}
		}
		target = -1
		for i, o := range p.Options {
			if strings.TrimSpace(o.Label) == strings.TrimSpace(want) {
				target = i
				break
			}
		}
		if target < 0 {
			return Outcome{Kind: KindChanged, Cause: "option not on screen"}
		}
		if p.Cursor == target {
			break
		}
		steps := aimSteps(p.Cursor, target, len(p.Options))
		downs := make([]string, steps)
		for i := range downs {
			downs[i] = "down"
		}
		if err := m.drv.PressKeys(ctx, addr, downs); err != nil {
			m.error("dialog answer", "err", err)
			return Outcome{Kind: KindSendFailed, Cause: "aim send failed"}
		}
		select {
		case <-ctx.Done():
			return Outcome{Kind: KindChanged, Cause: "aim ctx done"}
		case <-time.After(250 * time.Millisecond):
		}
	}
	if p != nil && p.Cursor != target {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err == nil {
			p = Parse(screen)
		}
	}
	if p == nil || p.Cursor != target {
		m.warn("dialog answer refused", "cause", "cursor never settled", "option", want)
		return Outcome{Kind: KindChanged, Cause: "cursor never settled"}
	}
	key := "enter"
	if !submit {
		key = "space"
	}
	out := m.send(ctx, addr, "", []string{key}, false)
	if out.Sent && submit {
		m.maybeAutoSubmit(ctx, addr)
	}
	return out
}

// maybeAutoSubmit finishes a multi-question rpiv questionnaire: pi
// ends on a "Ready to submit your answers?" review screen whose first
// row is "Submit answers" - answering the last question only parks
// there, and an unsubmitted questionnaire records a decline.
func (m *Module) maybeAutoSubmit(ctx context.Context, addr string) {
	for attempt := 0; attempt < 4; attempt++ {
		screen, err := m.drv.ReadScreen(ctx, addr, 60)
		if err != nil {
			return
		}
		p := Parse(screen)
		if p == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		if !p.MultiQuestion {
			return
		}
		for _, o := range p.Options {
			if strings.EqualFold(o.Label, "submit answers") {
				_ = m.drv.PressKeys(ctx, addr, []string{"enter"})
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// aimSteps is the down-key count from the cursor row to the target.
// pi's SelectList wraps, and only downward travel is verified before
// the enter below, so the walk is always downward even when up would
// be shorter.
func aimSteps(cursor, target, n int) int {
	if n <= 0 {
		return 0
	}
	return (target - cursor + n) % n
}

func (m *Module) warn(msg string, args ...any) {
	if m.log != nil {
		m.log.Warn(msg, args...)
	}
}

func (m *Module) error(msg string, args ...any) {
	if m.log != nil {
		m.log.Error(msg, args...)
	}
}
