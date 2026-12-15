package dialog

// HasControls reports whether s carries control bytes: anything below
// 0x20 except the paste-safe newline and tab, or DEL. Anything else
// would drive pi's TUI rather than fill a buffer.
func HasControls(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' {
			return true
		}
		if r == 0x7f {
			return true
		}
	}
	return false
}
