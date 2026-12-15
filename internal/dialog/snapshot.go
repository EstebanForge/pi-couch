package dialog

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// editorTitle is the card title for an untitled editor overlay: pi
// paints no title row and the extension reports the kind only.
const editorTitle = "Commit message"

// Driver is the narrow consumer interface over driver.Driver: the
// five calls the module makes. driver.Driver satisfies it implicitly
// (compile-asserted in the server's tests).
type Driver interface {
	TargetForPath(ctx context.Context, path string) (string, error)
	ReadScreen(ctx context.Context, addr string, lines int) (string, error)
	PressKeys(ctx context.Context, addr string, keys []string) error
	TypeText(ctx context.Context, addr, text string) error
	Write(ctx context.Context, addr string, b []byte) error
}

// Parses supplies the detector's latest pane parse for a session path.
type Parses interface{ Parsed(path string) *PiDialog }

// Registry supplies the bridge entry a session path currently holds.
type Registry interface {
	Entry(path string) (Registered, bool)
}

// Drafts supplies the whole editor draft for a session path
// (scrolled-editor prefill), or "" when none is in reach.
type Drafts interface{ DraftForPath(path string) string }

// Registered is the registry's view of one bridge entry: the
// extension-reported identity, plus an ask relay's questions.
type Registered struct {
	ID        string
	Kind      string
	Title     string
	Questions []AskQuestion
}

// Module owns the pane-dialog pipeline: what the phone shows for a
// session (Snapshot) and what may answer it (Answer).
type Module struct {
	drv    Driver
	parses Parses
	reg    Registry
	drafts Drafts
	claims *Memos
	log    *slog.Logger
	now    func() time.Time

	mu    sync.Mutex
	latch map[string]*View // last good composition per session; a flaked tick must not drop the card's body
}

// New builds the module. The adapters close over the caller's own
// state, so construct them before calling New.
func New(d Driver, p Parses, r Registry, dr Drafts, claims *Memos, log *slog.Logger, now func() time.Time) *Module {
	return &Module{drv: d, parses: p, reg: r, drafts: dr, claims: claims, log: log, now: now, latch: map[string]*View{}}
}

// Snapshot composes what the phone should show for this session: the
// registry entry wins while herdr reports blocked, an ask is answered
// from its questions (the rpiv overlay parses into garbage rows, so
// its parse is skipped and never latched), and the pane parse is the
// durable source otherwise - the parser reads every pi hint family,
// so the card gets its question, body and rows whatever kind the
// entry reported. A single tick's pane read can flake (mid-repaint, a
// wrapping rule); dropping the body then closes the phone card
// mid-answer, so the last good composition for THIS dialog id is
// served until the parse recovers.
func (m *Module) Snapshot(path, badge string) (View, bool) {
	entry, hasEntry := m.reg.Entry(path)
	entryWon := hasEntry && (entry.Kind == "ask" || badge == "blocked")
	if entryWon && entry.Kind == "ask" {
		w := View{ID: entry.ID, Kind: entry.Kind, Title: entry.Title, Questions: entry.Questions}
		if len(w.Questions) > 0 && w.Title == "" {
			w.Title = w.Questions[0].Header
		}
		return w, true
	}
	p := m.parses.Parsed(path)
	if p == nil {
		if !entryWon {
			// Nothing on screen: the latch must not outlive its dialog,
			// or a later dialog on this path would inherit a stale body.
			m.forget(path)
			return View{}, false
		}
		// A single tick's pane read can flake; serve the last good
		// composition while the id still matches.
		if l := m.latched(path); l != nil && l.ID == entry.ID {
			return *l, true
		}
		w := View{ID: entry.ID, Kind: entry.Kind, Title: entry.Title}
		if w.Kind == "editor" && w.Title == "" {
			w.Title = editorTitle
		}
		return w, true
	}
	base := View{ID: PaneID(path, p), Kind: paneKind(p), Title: p.Title}
	if entryWon {
		base = View{ID: entry.ID, Kind: entry.Kind, Title: entry.Title}
	}
	w := base
	if w.Title == "" {
		w.Title = p.Title
	}
	w.Body = p.Body
	w.Cursor = p.Cursor
	w.InputMode = p.InputMode
	w.Scrolled = p.Scrolled
	if p.Scrolled && p.Kind == "editor" {
		// The pane only paints a window of the buffer, but the tool
		// call behind the dialog carries the whole draft - prefill
		// from it; walking the pane's cursor risks pi's history.
		if draft := m.drafts.DraftForPath(path); draft != "" {
			w.Body = draft
			w.Scrolled = false
		} else {
			// No draft in reach: show the painted tail without
			// pi's divider and scroll chrome around it.
			w.Body = StripEditorChrome(w.Body)
		}
	}
	for _, o := range p.Options {
		w.Options = append(w.Options, Option{Label: o.Label, Description: o.Description, Checkbox: o.Checkbox, Checked: o.Checked, Next: o.Next})
	}
	if w.Kind == "editor" && w.Title == "" {
		w.Title = editorTitle
	}
	m.remember(path, &w)
	return w, true
}

// paneKind maps the parse's widget kind onto the card's kind family.
// The askinput parse (the questionnaire's free-text row) reports as a
// select: its rows are the aim targets.
func paneKind(p *PiDialog) string {
	switch p.Kind {
	case "editor":
		return "editor"
	case "input":
		return "input"
	}
	return "select"
}

func (m *Module) remember(path string, w *View) {
	m.mu.Lock()
	m.latch[path] = w
	m.mu.Unlock()
}

func (m *Module) latched(path string) *View {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.latch[path]
}

func (m *Module) forget(path string) {
	m.mu.Lock()
	delete(m.latch, path)
	m.mu.Unlock()
}
