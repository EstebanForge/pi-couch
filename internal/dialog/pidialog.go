package dialog

import (
	"regexp"
	"strconv"
	"strings"
)

// rpiv paints the appended free-text row as its bare number ("3.")
// instead of "Type something." on some versions. Both mean custom input.
func piOwnAnswerLabel(label string) bool {
	label = piCheckboxPrefixRe.ReplaceAllString(strings.TrimSpace(label), "")
	return piOwnAnswerRe.MatchString(label) || piNumericOwnAnswerRe.MatchString(label)
}

// Parse reads one blocking pi dialog off a pane screen: the
// hint bar at the end (above pi's own footer) names the widget kind,
// the rows above it are what its arrows move through, and the lines
// above the blank are what the dialog asks. This is herdr-web-ui's
// Parse discipline (server/prompt.ts), narrowed to pi's hint
// family: the rpiv ask-user questionnaire, the extension editor, the
// plain select/confirm menu and the input line. pi's /model picker
// draws rows too but its hint names Ctrl+S to save a default, so it
// must never parse - answering that from a card would switch pi's
// default model.

type PiDialogOption struct {
	Label       string
	Description string
	Number      int
	Checkbox    bool
	Checked     bool
	Next        bool
}

type PiDialog struct {
	Kind    string // "select", "editor" or "input"
	Title   string
	Body    string
	Options []PiDialogOption
	Cursor  int
	// InputMode marks the questionnaire's free-text state: the cursor
	// sits on the "Type something." row and its label is now the live
	// draft. The answer flow keys its phase transition on this.
	InputMode bool
	// MultiQuestion carries the multi-question tab bar's answered
	// markers: a questionnaire holding one dialog id across questions
	// ends on a ✓ Submit tab, so the answer flow submits when every
	// tab reads answered.
	MultiQuestion bool
	TabsAnswered  int
	TabsTotal     int
	// Scrolled marks an editor whose buffer outgrew its viewport: pi
	// paints the visible tail plus a rule carrying "↑ N more", so the
	// body is the tail only. HiddenAbove is that N. HiddenBelow is the
	// mirror: a "↓ N more" rule at the window's bottom edge marks the
	// head-only view the reveal scanner pages from.
	Scrolled    bool
	HiddenAbove int
	HiddenBelow int
}

var (
	// The rpiv ask-user questionnaire: "Enter to select · ↑/↓ to
	// navigate · n to add notes · Esc to cancel · Ctrl+] to collapse".
	piAskHintRe = regexp.MustCompile(`(?i)enter to select\s*[·•]\s*↑/↓ to navigate(\s*[·•]\s*(space to toggle|n to add (?:a )?notes?|tab to switch questions))*\s*[·•]\s*esc to cancel`)
	// The extension editor: "enter submit  shift+enter/ctrl+j newline
	// escape/ctrl+c cancel  ctrl+g external editor".
	piEditorHintRe = regexp.MustCompile(`(?i)enter\s+submit\s+shift\+enter/ctrl\+j\s+newline\s+escape/ctrl\+c\s+cancel`)
	piTabBarRe     = regexp.MustCompile(`(?m)^\s*←.*✓ Submit.*→\s*$\n?`)
	// The questionnaire's free-text row: selecting it opens pi's input
	// widget, so the card renders a text field in its place.
	piOwnAnswerRe        = regexp.MustCompile(`(?i)^type something`)
	piNumericOwnAnswerRe = regexp.MustCompile(`^\d+[.)]$`)
	piCheckboxPrefixRe   = regexp.MustCompile(`^\[[ xX]\]\s*`)

	// The same questionnaire once the cursor reaches that row: the row
	// label is replaced by the live draft and the hint gains the
	// newline/clear segments. Captured live 2026-10-17.
	piAskInputHintRe = regexp.MustCompile(`(?i)enter to select\s*[·•]\s*↑/↓ to navigate(\s*[·•]\s*space to toggle)?\s*[·•]\s*esc to cancel.*shift\+enter for newline`)
	// pi's plain menu and input hints, the second and third hint
	// families piHintKind recognizes; the menu hint also backs
	// ConfirmOnScreen below.
	// piRowCursorRe marks the row pi's cursor sits on.
	piRowCursorRe  = regexp.MustCompile(`^[→❯›➜]\s*\S`)
	piCursorMarkRe = regexp.MustCompile(`^[→❯›➜]\s*`)
	piNumberedRe   = regexp.MustCompile(`^(\d+)[.)]\s+(.*)$`)
	piDividerRe    = regexp.MustCompile(`^\s*[-─━═_]{4,}\s*$`)
	// The editor viewport's scroll rules: the tail window's top edge
	// "──── ↑ 4 more ────" and the head window's bottom edge
	// "──── ↓ 5 more ────".
	piScrollMoreRe = regexp.MustCompile(`^[-─━═_]{2,}\s*([↑↓])\s*(\d+) more\s*[-─━═_]{2,}$`)
	piRuleLineRe   = regexp.MustCompile(`^[-─━═_\s]{2,}$`)
)

// piHintKind scans the trailing lines for one of pi's hint bars, the
// way piHintAtEnd does but returning which family matched and where
// its block starts. A phone-width pane wraps the hint, and pi paints
// its footer (folder, context meter) under every dialog, so joins of
// the trailing lines carry the match.
func piHintKind(plain string) (kind string, hintIndex int) {
	lines := strings.Split(plain, "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	// pi's footer can carry a notification line next to the folder and
	// context meter, pushing the hint past six trailing lines.
	const window = 10
	start := end - window
	if start < 0 {
		start = 0
	}
	// Highest window first: its first line is the hint itself. A lower
	// window would swallow the dialog's rows and prose into the join.
	for i := end - 1; i >= start; i-- {
		joined := strings.Join(lines[i:end], " ")
		switch {
		case piEditorHintRe.MatchString(joined):
			return "editor", i
		case menuHintRe.MatchString(joined):
			return "select", i
		case piAskInputHintRe.MatchString(joined):
			return "askinput", i
		case piAskHintRe.MatchString(joined):
			return "select", i
		case inputHintRe.MatchString(joined):
			return "input", i
		}
	}
	return "", -1
}

// Parse extracts the dialog a pane shows, or nil when no pi
// dialog hint anchors the screen. The multi-question tab bar's
// answered markers ride along on whatever dialog the paint holds.
func Parse(text string) *PiDialog {
	d := parseInner(text)
	if d == nil {
		return nil
	}
	plain := ansiRe.ReplaceAllString(text, "")
	for _, l := range strings.Split(plain, "\n") {
		if piTabBarRe.MatchString(l) {
			d.MultiQuestion = true
			d.TabsAnswered = strings.Count(l, "■")
			d.TabsTotal = d.TabsAnswered + strings.Count(l, "□")
			break
		}
	}
	return d
}

func parseInner(text string) *PiDialog {
	if text == "" {
		return nil
	}
	plain := ansiRe.ReplaceAllString(text, "")
	// The multi-question tab bar ('← □ Q1 ■ Q2 ✓ Submit →') is chrome,
	// not content - without the strip it masquerades as the title.
	plain = piTabBarRe.ReplaceAllString(plain, "")
	kind, hint := piHintKind(plain)
	if hint < 0 {
		return nil
	}
	lines := strings.Split(plain, "\n")
	if kind == "editor" {
		return parsePiEditorBlock(lines[:hint])
	}
	if kind == "input" {
		return parsePiInputBlock(lines[:hint])
	}
	if kind == "askinput" {
		d := parsePiRowsBlock(lines[:hint], "select")
		if d != nil {
			d.InputMode = true
		}
		return d
	}
	return parsePiRowsBlock(lines[:hint], kind)
}

// parsePiInputBlock reads pi's free-text widget: a question head above
// the hint and optionally a >-led line holding the current draft. No
// rows and no cursor - that is what separates it from a menu whose
// text merely sits over an input hint.
func parsePiInputBlock(lines []string) *PiDialog {
	var head []string
	for i := len(lines); i > 0 && len(head) < 8; i-- {
		line := strings.TrimSpace(lines[i-1])
		if line == "" {
			if len(head) > 0 {
				break
			}
			continue
		}
		if piDividerRe.MatchString(line) {
			break
		}
		if strings.HasPrefix(line, ">") {
			continue
		}
		head = append([]string{line}, head...)
	}
	d := &PiDialog{Kind: "input"}
	if len(head) > 0 {
		d.Title = head[0]
		d.Body = strings.Join(head[1:], "\n")
	}
	return d
}

// parsePiEditorBlock reads the editor overlay: a rule-bounded title,
// then the draft buffer between the next pair of rules. Only rules
// bound the buffer - a blank line inside it is content (a commit
// message's subject/body separator) - and the viewport may have
// scrolled its top off the pane, so Body is whatever is painted.
func parsePiEditorBlock(lines []string) *PiDialog {
	i := len(lines)
	for i > 0 && strings.TrimSpace(lines[i-1]) == "" {
		i--
	}
	if i == 0 || !piDividerRe.MatchString(strings.TrimSpace(lines[i-1])) {
		return nil
	}
	i--
	var buf []string
	scrolled := false
	hiddenAbove := 0
	hiddenBelow := 0
	for i > 0 {
		line := strings.TrimSpace(lines[i-1])
		if piDividerRe.MatchString(line) {
			i--
			break
		}
		// pi's viewport rules: "──── ↑ 4 more ────" is the tail
		// window's top edge - the walk stops there. "──── ↓ 5 more
		// ────" is the head window's bottom edge - the buffer lives
		// above it, so the walk continues past it.
		if m := piScrollMoreRe.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[2])
			scrolled = true
			if m[1] == "↑" {
				hiddenAbove = n
				break
			}
			hiddenBelow = n
			i--
			continue
		}
		buf = append([]string{line}, buf...)
		i--
	}
	for len(buf) > 0 && buf[0] == "" {
		buf = buf[1:]
	}
	for len(buf) > 0 && buf[len(buf)-1] == "" {
		buf = buf[:len(buf)-1]
	}
	if len(buf) == 0 {
		return nil
	}
	d := &PiDialog{Kind: "editor", Body: strings.Join(buf, "\n"), Scrolled: scrolled, HiddenAbove: hiddenAbove, HiddenBelow: hiddenBelow}
	// The scroll rule replaced the buffer's top edge, so the unscrolled
	// title walk below would wear the scroll line as the title; recover
	// the overlay's title from above the indicator instead.
	if hiddenAbove > 0 {
		// pi's overlay pads a Spacer blank between the title and the
		// viewport, and the ↑ indicator rides the viewport's top border;
		// older paints sat a closing rule directly on the indicator.
		// Skip the pad blanks, step over an optional closing rule, then
		// collect the title run. A run still fenced by prose above it is
		// the transcript, not a title - leave the title empty.
		j := i - 1
		hadRule := false
		for pad := 0; j > 0 && pad < 2 && strings.TrimSpace(lines[j-1]) == ""; pad++ {
			j--
		}
		if j > 0 && piDividerRe.MatchString(strings.TrimSpace(lines[j-1])) {
			hadRule = true
			j--
		}
		var title []string
		for j > 0 && len(title) < 4 {
			line := strings.TrimSpace(lines[j-1])
			if line == "" || piDividerRe.MatchString(line) {
				break
			}
			title = append([]string{line}, title...)
			j--
		}
		if len(title) > 0 {
			// Without a closing rule anchoring the run, prose continuing to
			// the screen top is the transcript, not a title.
			bounded := func() bool {
				if j == 0 {
					return false
				}
				above := strings.TrimSpace(lines[j-1])
				return above == "" || piDividerRe.MatchString(above)
			}
			if !hadRule && !bounded() {
				title = nil
			}
		}
		if len(title) > 0 {
			d.Title = strings.Join(title, " ")
		}
		return d
	}
	var title []string
	pad := 0
	for i > 0 && len(title) < 4 {
		line := strings.TrimSpace(lines[i-1])
		if piDividerRe.MatchString(line) {
			break
		}
		if line == "" {
			// Pi pads a blank between the title and the buffer's rule;
			// more than a couple of blanks means there is no title.
			pad++
			if len(title) > 0 || pad > 2 {
				break
			}
			i--
			continue
		}
		title = append([]string{line}, title...)
		i--
	}
	if len(title) > 0 {
		d.Title = strings.Join(title, " ")
	}
	return d
}

// parsePiRowsBlock reads a menu-shaped dialog reading upward from the
// hint: rows are cursor-marked lines, numbered lines (the rpiv
// questionnaire) or pi-tui's two-space plain rows; a deeper-indented
// non-row is the row below it's description (pi paints it under its
// row, so reading upward it arrives first and buffers); anything else
// ends the block, and the run above it is the title and body.
func parsePiRowsBlock(lines []string, kind string) *PiDialog {
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	var opts []PiDialogOption
	var rest []string // painted lines met before the row they belong to
	belowAtMark := -1
	numberedSeen := false
	boundary := end
	for i := end; i > 0 && len(opts) < 32; i-- {
		raw := lines[i-1]
		line := strings.TrimSpace(raw)
		if line == "" || piDividerRe.MatchString(line) {
			if len(opts) > 0 {
				boundary = i
				goto done
			}
			end = i - 1
			continue
		}
		label, numbered, isRow := piRowLabel(raw)
		if isRow && !numbered && numberedSeen {
			// Multi-select descriptions use the same two-space indent
			// as Submit. Once a numbered row sits below, plain text
			// above it belongs to that row, not to the cursor list.
			isRow = false
		}
		if !isRow {
			if len(opts) > 0 || len(rest) > 0 {
				// Painted between rows and hint: it belongs to whichever
				// row the next (lower) one turns out to be.
				rest = append(rest, line)
				continue
			}
			end = i - 1
			continue
		}
		if numbered {
			clean, checkbox, checked := piCheckboxState(label)
			opts = append([]PiDialogOption{{Label: clean, Description: strings.Join(rest, " "), Number: piRowNumber(raw), Checkbox: checkbox, Checked: checked}}, opts...)
			numberedSeen = true
		} else if len(rest) > 0 {
			// A plain menu's wrapped option rest continues the label.
			opts = append([]PiDialogOption{{Label: strings.Join(append([]string{label}, rest...), " ")}}, opts...)
			rest = nil
		} else {
			opts = append([]PiDialogOption{{Label: label, Next: strings.EqualFold(label, "submit") || strings.EqualFold(label, "next")}}, opts...)
		}
		rest = nil
		if piRowCursorRe.MatchString(strings.TrimLeft(raw, " ")) {
			// Rows below the marked one are already collected; its final
			// index is the list's end minus them.
			belowAtMark = len(opts) - 1
		}
		boundary = i - 1
	}
done:
	if len(opts) < 2 || belowAtMark < 0 {
		// A menu is at least two rows and pi always paints its cursor;
		// anything else is prose that happens to sit over a hint.
		return nil
	}
	d := &PiDialog{Kind: kind, Options: opts, Cursor: len(opts) - 1 - belowAtMark}
	// Title and body: the non-blank run above the rows, first line the
	// title, bounded by a blank or pi's divider.
	var head []string
	for i := boundary; i > 0 && len(head) < 8; i-- {
		line := strings.TrimSpace(lines[i-1])
		if line == "" {
			if len(head) > 0 {
				break
			}
			continue
		}
		if piDividerRe.MatchString(line) {
			break
		}
		head = append([]string{line}, head...)
	}
	if len(head) > 0 {
		d.Title = head[0]
		d.Body = strings.Join(head[1:], "\n")
	}
	return d
}

var piCheckboxRe = regexp.MustCompile(`^\[([ xX✔])\]\s*`)

func piCheckboxState(label string) (string, bool, bool) {
	m := piCheckboxRe.FindStringSubmatch(label)
	if m == nil {
		return label, false, false
	}
	return strings.TrimSpace(piCheckboxRe.ReplaceAllString(label, "")), true, m[1] != " "
}

func piRowNumber(raw string) int {
	line := strings.TrimSpace(raw)
	line = strings.TrimSpace(piCursorMarkRe.ReplaceAllString(line, ""))
	m := piNumberedRe.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// piRowLabel strips pi's row chrome and says whether the line is a
// row at all: cursor-marked lines and numbered lines are rows at any
// indent; a plain label is a row only at pi-tui's two-space indent
// (the questionnaire's question lines sit at one, its descriptions
// deeper). A two-column line (the slash palette) is not a row.
func piRowLabel(raw string) (label string, numbered bool, isRow bool) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return "", false, false
	}
	indent := indentOf(raw)
	cursor := piCursorMarkRe.MatchString(line)
	if cursor {
		line = strings.TrimSpace(piCursorMarkRe.ReplaceAllString(line, ""))
	}
	if m := piNumberedRe.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[2]), true, true
	}
	if cursor {
		return line, false, true
	}
	// pi 1.5.2 insets dialog panes by one column: titles and prose paint
	// at one space, unselected rows at three (outer pad + the old
	// two-space gutter). Cursor rows parse at any indent; plain rows
	// take the old two and the inset three.
	if indent != 2 && indent != 3 || line == "" || strings.Contains(line, "  ") {
		return "", false, false
	}
	return line, false, true
}

// indentOf counts a line's leading spaces.
func indentOf(raw string) int {
	return len(raw) - len(strings.TrimLeft(raw, " "))
}

// Equal reports whether two parses carry the same dialog
// content. Pointers always differ between parses, so the detector's
// change detection needs a value comparison; option order matters (it
// drives the answer walk).
func Equal(a, b *PiDialog) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.Title != b.Title || a.Body != b.Body ||
		a.Cursor != b.Cursor || a.InputMode != b.InputMode || len(a.Options) != len(b.Options) {
		return false
	}
	for i := range a.Options {
		if a.Options[i] != b.Options[i] {
			return false
		}
	}
	return true
}

// EditorPaneEmpty reports whether a pane reads as pi's editor dialog
// with an emptied buffer: the hint and the closing rule present, no
// content between the rules. pi paints its status footer below the
// hint, so the hint line is anchored first and the footer ignored.
// Parse cannot make that call - it returns nil for both an
// emptied editor and a gone dialog - and the answer flow's empty gate
// must never re-sweep a dialog that closed.
// StripEditorChrome drops pi's divider rules and the scroll
// indicator from a scrolled fragment served without a draft, so the
// card never prefills chrome junk above the visible message tail.
func StripEditorChrome(body string) string {
	kept := make([]string, 0, 8)
	sawContent := false
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || piScrollMoreRe.MatchString(t) || piRuleLineRe.MatchString(t) {
			// Interior blanks are commit-message content (subject and
			// body separate); leading ones are pi's padding.
			if t == "" && sawContent {
				kept = append(kept, line)
			}
			continue
		}
		sawContent = true
		kept = append(kept, line)
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	return strings.Join(kept, "\n")
}

func EditorPaneEmpty(text string) bool {
	lines := strings.Split(text, "\n")
	hint := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if piEditorHintRe.MatchString(strings.TrimSpace(lines[i])) {
			hint = i
			break
		}
	}
	if hint < 0 {
		return false
	}
	i := hint - 1
	for i >= 0 && strings.TrimSpace(lines[i]) == "" {
		i--
	}
	if i < 0 || !piDividerRe.MatchString(strings.TrimSpace(lines[i])) {
		return false
	}
	i--
	for i >= 0 {
		line := strings.TrimSpace(lines[i])
		if piDividerRe.MatchString(line) {
			return true
		}
		if line != "" {
			return false
		}
		i--
	}
	return false
}

// EmptyEditorDialog recognizes an editor overlay whose buffer the
// answer flow already emptied: Parse refuses an empty buffer,
// but the state is real and must stay answerable, or the wire loses
// the dialog and the card dead-ends mid-edit.
func EmptyEditorDialog(text string) *PiDialog {
	if !EditorPaneEmpty(text) {
		return nil
	}
	lines := strings.Split(text, "\n")
	title := ""
	for i, raw := range lines {
		if !piDividerRe.MatchString(strings.TrimSpace(raw)) {
			continue
		}
		// The overlay title sits just above the buffer's top rule,
		// padded by blanks.
		for j := i - 1; j >= 0; j-- {
			ln := strings.TrimSpace(lines[j])
			if ln == "" {
				continue
			}
			if !piDividerRe.MatchString(ln) {
				title = ln
			}
			break
		}
		break
	}
	return &PiDialog{Kind: "editor", Title: title}
}

// EchoHit reports whether the pane echoes the typed answer. The
// comparison ignores all whitespace (NBSP included): pi paints the
// cursor as an NBSP cell and a phone-width pane wraps long drafts
// across rows, so a raw Contains misses both.
func EchoHit(pane, want string) bool {
	flat := func(s string) string {
		s = ansiRe.ReplaceAllString(s, "")
		s = strings.Join(strings.Fields(s), "")
		return s
	}
	return strings.Contains(flat(pane), flat(want))
}

// ConfirmOnScreen reports whether pi's select/confirm menu hint is on
// the visible screen: the re-read discipline before answering. The
// screen read is the visible surface only, so a buried, answered
// dialog in scrollback cannot satisfy it.
func ConfirmOnScreen(text string) bool {
	plain := ansiRe.ReplaceAllString(text, "")
	return menuHintRe.MatchString(plain)
}

var (
	ansiRe     = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]|\x1b\\][^\x07]*\x07")
	menuHintRe = regexp.MustCompile(`(?i)\x{2191}\x{2193}\s+navigate\s+enter\s+select\s+escape/ctrl\+c\s+cancel`)
)

var (
	// pi's plain input-line hint, a second hint family piHintKind
	// recognizes; the menu hint lives with ConfirmOnScreen above.
	inputHintRe = regexp.MustCompile(`(?i)enter\s+submit\s+escape/ctrl\+c\s+cancel`)
)
