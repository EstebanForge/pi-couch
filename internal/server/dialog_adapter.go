package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/EstebanForge/pi-couch/internal/dialog"
	"github.com/EstebanForge/pi-couch/internal/driver"
)

var errNoDriver = errors.New("no driver")

// driver.Driver satisfies the module's narrow port implicitly; the
// compile assert keeps that true when either side grows.
var _ dialog.Driver = (driver.Driver)(nil)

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

// dialogDriver defers to the app's driver at call time: the hc
// fixtures wire a.drv after the app exists, and a restart swaps it.
// A nil driver refuses like the module's own nil check: nothing can
// be verified or sent.
type dialogDriver struct{ a *app }

func (d dialogDriver) drv() (driver.Driver, error) {
	if d.a.drv == nil {
		return nil, errNoDriver
	}
	return d.a.drv, nil
}

func (d dialogDriver) TargetForPath(ctx context.Context, path string) (string, error) {
	drv, err := d.drv()
	if err != nil {
		return "", err
	}
	return drv.TargetForPath(ctx, path)
}

func (d dialogDriver) ReadScreen(ctx context.Context, addr string, lines int) (string, error) {
	drv, err := d.drv()
	if err != nil {
		return "", err
	}
	return drv.ReadScreen(ctx, addr, lines)
}

func (d dialogDriver) PressKeys(ctx context.Context, addr string, keys []string) error {
	drv, err := d.drv()
	if err != nil {
		return err
	}
	return drv.PressKeys(ctx, addr, keys)
}

func (d dialogDriver) TypeText(ctx context.Context, addr, text string) error {
	drv, err := d.drv()
	if err != nil {
		return err
	}
	return drv.TypeText(ctx, addr, text)
}

func (d dialogDriver) Write(ctx context.Context, addr string, b []byte) error {
	drv, err := d.drv()
	if err != nil {
		return err
	}
	return drv.Write(ctx, addr, b)
}

// attachDialogModule wires the module onto a finished app: the
// adapters close over a, so construction must come first.
func (a *app) attachDialogModule(log *slog.Logger) {
	a.dialogMod = dialog.New(dialogDriver{a}, dialogParses{a}, dialogRegistry{a}, dialogDrafts{a}, a.answered, log, time.Now)
}
