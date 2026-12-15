package dialog

import (
	"strings"
	"testing"
)

// The chrome lines come from a live pi /model picker (2026-10-13 probe)
// plus herdr-web-ui's measured pi 1.2 signatures (prompt.ts PI_*_RE):
// the select/confirm menu and the input line paint space-separated
// hints with no middle dot, so the generic hint-bar regex never saw them.
//
//	Enter to select · Ctrl+S to set as default · Escape/Ctrl+C to cancel
func TestOpen(t *testing.T) {
	modelPicker := "\x1b[2m  Enter to select · Ctrl+S to set as default · Escape/Ctrl+C to cancel\x1b[0m"
	followUpPanel := "┌ follow-ups (2) · after this run ─────────────\n" +
		"│ ○ Do Desktop e2e flow coverage.\n│\n" +
		"│ ○ Then remove the blocked if the new flow solves it.\n" +
		"│ alt+enter add follow-up · enter send next · alt+shift+up follow-up edit\n│\n" +
		"└────────────────────────────\n" +
		"── ⚙ Working ────────────────────\n"
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"model picker hint bar", modelPicker, true},
		{"follow-up queue panel while working", followUpPanel, false},
		{"hint bar quoted mid-transcript", "earlier reply text\nenter to select · ctrl+s default · escape to cancel\n" + strings.Repeat("more transcript below\n", 6) + "~/Dev/x (main)\n↑55k ↓15 $0.008 (zai) glm-5.3-flash · high\n", false},
		{"extension editor external hint", "some draft\n  ctrl+g external editor\n", true},
		{"select counter", "  (3/25)", true},
		{"pi select menu hint", "\x1b[2m↑↓ navigate  enter select  escape/ctrl+c cancel\x1b[0m", true},
		{"pi input hint", "  enter submit  escape/ctrl+c cancel", true},
		{"pi hint with footer below", "↑↓ navigate  enter select  escape/ctrl+c cancel\n~/Dev/EstebanForge/pi-couch\n55.5k/1.0M tokens", true},
		{"buried answered hint", "↑↓ navigate  enter select  escape/ctrl+c cancel\n" + strings.Repeat("some later transcript line\n", 8), false},
		{"prose mentions enter and cancel", "you can press enter to select an option or escape to cancel at any time", false},
		{"plain transcript", "The user asks to reply with just ok.\n", false},
		{"token footer", "↑55k ↓15 $0.008 5.5%/1.0M (auto)   (zai) glm-5.3-flash · high\n", false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		if got := Open(tc.text); got != tc.want {
			t.Errorf("%s: Open=%v, want %v", tc.name, got, tc.want)
		}
	}
}
