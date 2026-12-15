package server

import (
	"log/slog"
	"time"

	"github.com/EstebanForge/pi-couch/internal/dialog"
)

// The dialog module's in-process ports close over the app: the parse
// cache rides the awaiting detector, the registry is the bridge map,
// and drafts are the index's tool-call buffer.

type dialogParses struct{ a *app }

func (p dialogParses) Parsed(path string) *dialog.PiDialog { return p.a.awaiting.parsed(path) }

type dialogRegistry struct{ a *app }

func (r dialogRegistry) Entry(path string) (dialog.Registered, bool) {
	d, ok := r.a.bridgeDialog(path)
	if !ok {
		return dialog.Registered{}, false
	}
	reg := dialog.Registered{ID: d.ID, Kind: d.Kind, Title: d.Title}
	for _, q := range d.Questions {
		rq := dialog.AskQuestion{Question: q.Question, Header: q.Header, MultiSelect: q.MultiSelect}
		for _, o := range q.Options {
			rq.Options = append(rq.Options, dialog.AskOption{Label: o.Label, Description: o.Description})
		}
		reg.Questions = append(reg.Questions, rq)
	}
	return reg, true
}

type dialogDrafts struct{ a *app }

func (d dialogDrafts) DraftForPath(path string) string {
	m, ok := d.a.idx.ByPath(path)
	if !ok {
		return ""
	}
	return d.a.idx.ToolCallDraft(m.Key)
}

// attachDialogModule wires the module onto a finished app: the
// adapters close over a, so construction must come first.
func (a *app) attachDialogModule(log *slog.Logger) {
	a.dialogMod = dialog.New(a.drv, dialogParses{a}, dialogRegistry{a}, dialogDrafts{a}, a.answered, log, time.Now)
}
