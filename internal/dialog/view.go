package dialog

// View is one open pi dialog as the phone sees it: the registry
// entry's identity, plus the option rows parsed off the pane when the
// dialog is a select. The cursor rides along so the card can
// highlight where pi's selection sits. The JSON tags are the wire
// contract with the SPA's DialogActions card; do not rename fields.
type View struct {
	ID        string   `json:"id,omitempty"`
	Kind      string   `json:"kind"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Options   []Option `json:"options,omitempty"`
	Cursor    int      `json:"cursor"`
	InputMode bool     `json:"input_mode,omitempty"`
	// Questions carries an rpiv ask_user_question relay (ADR-0009);
	// the phone card renders them instead of the pane-parsed rows.
	Questions []AskQuestion `json:"questions,omitempty"`
	// Scrolled marks an editor whose buffer outgrew pi's viewport: the
	// body is the painted tail only, so the card must not prefill from
	// it - the hidden head would be silently lost on a rewrite.
	Scrolled bool `json:"scrolled,omitempty"`
}

// Option is one select row as the wire carries it: the row Number
// stays parse-side, the phone aims by label.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Checkbox    bool   `json:"checkbox,omitempty"`
	Checked     bool   `json:"checked,omitempty"`
	Next        bool   `json:"next,omitempty"`
}

// AskQuestion is one question of a relayed ask_user_question call.
// The server keeps the extension's wire format and converts on
// ingestion; this is the module-side view (ADR-0009).
type AskQuestion struct {
	Question    string      `json:"question"`
	Header      string      `json:"header,omitempty"`
	MultiSelect bool        `json:"multi_select,omitempty"`
	Options     []AskOption `json:"options"`
}

type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Equal compares views so the status event fires when the body,
// options or cursor move, not only when the registry entry changes.
// Nil pointers mean "no dialog" and compare as equal.
func (a *View) Equal(b *View) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.ID != b.ID || a.Kind != b.Kind || a.Title != b.Title ||
		a.Body != b.Body || a.Cursor != b.Cursor || a.InputMode != b.InputMode || a.Scrolled != b.Scrolled || len(a.Options) != len(b.Options) ||
		len(a.Questions) != len(b.Questions) {
		return false
	}
	for i := range a.Options {
		if a.Options[i] != b.Options[i] {
			return false
		}
	}
	for i := range a.Questions {
		if !a.Questions[i].equal(b.Questions[i]) {
			return false
		}
	}
	return true
}

// equal compares by field: AskQuestion carries a slice, so it is not
// comparable with ==.
func (a AskQuestion) equal(b AskQuestion) bool {
	if a.Question != b.Question || a.Header != b.Header || a.MultiSelect != b.MultiSelect || len(a.Options) != len(b.Options) {
		return false
	}
	for i := range a.Options {
		if a.Options[i] != b.Options[i] {
			return false
		}
	}
	return true
}
