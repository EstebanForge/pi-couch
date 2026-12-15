package dialog

import (
	"regexp"
	"strings"
)

// Open reports whether a pane's recent text carries dialog chrome. A
// cue, not a gate: a rare prose false positive only costs a harmless
// pill.
func Open(text string) bool {
	if text == "" {
		return false
	}
	plain := ansiRe.ReplaceAllString(text, "")
	if followUpPanelRe.MatchString(plain) {
		return false
	}
	// A hint bar is pane furniture: pi always paints it at the bottom,
	// just above the status footer. Matching it anywhere would flag
	// transcript text that merely quotes one.
	var tail []string
	for _, l := range strings.Split(plain, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		tail = append(tail, l)
		if len(tail) > 4 {
			tail = tail[1:]
		}
	}
	return hintBarRe.MatchString(strings.Join(tail, "\n")) ||
		hintAtEnd(plain) ||
		externalEditorRe.MatchString(plain) ||
		selectCounterRe.MatchString(plain)
}

// hintAtEnd matches pi's hint discipline (their hintAtEnd): the hint
// must sit at the END of the pane text, with at most a few lines of
// pi's own footer (folder, context meter) below it. A dialog already
// answered leaves its hint far above later content, which is what an
// unanchored match would wrongly keep offering.
func hintAtEnd(plain string) bool {
	lines := strings.Split(plain, "\n")
	// Trim trailing empties first, so blank padding cannot push the hint
	// out of the window.
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	lines = lines[:end]
	// The hint may sit a few rows above the bottom (pi paints its footer
	// under every dialog), and a phone-width pane can wrap it, so test
	// growing joins of the trailing lines.
	const window = 6
	start := end - window
	if start < 0 {
		start = 0
	}
	for i := start; i < end; i++ {
		joined := strings.Join(lines[i:], " ")
		if menuHintRe.MatchString(joined) || inputHintRe.MatchString(joined) ||
			piAskHintRe.MatchString(joined) || piAskInputHintRe.MatchString(joined) {
			return true
		}
	}
	return false
}

var (
	// Hint bars pair two key hints on one line, joined by a middle dot
	// or bullet: "Enter to select · Ctrl+S to set as default ·
	// Escape/Ctrl+C to cancel".
	hintBarRe = regexp.MustCompile(`(?i)(enter|esc(ape)?|ctrl\+[a-z])[^.·•\n]{0,40}[·•][^.·\n]{0,60}(enter|esc(ape)?|ctrl\+[a-z])`)
	// pi's follow-up queue panel carries its own hint bar ("alt+enter
	// add follow-up · enter send next …") while pi keeps working - it
	// is a queue, not a parked dialog, so it must never read as
	// waiting.
	followUpPanelRe = regexp.MustCompile(`(?i)add follow-up|follow-ups \(\d+\)`)
	// The extension editor paints a lone "ctrl+g external editor" hint.
	externalEditorRe = regexp.MustCompile(`(?i)external editor`)
	// SelectList renders its position as a standalone "(n/m)" line.
	selectCounterRe = regexp.MustCompile(`(?m)^\s{2,}\(\d+/\d+\)\s*$`)
)
