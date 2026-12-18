package hc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EstebanForge/pi-couch/internal/driver"
)

// ErrUnsynced marks a temporary core resync; callers must retry,
// not treat the session as gone.
var ErrUnsynced = driver.ErrUnsynced

var _ driver.Driver = (*Driver)(nil)

type Driver struct {
	c *Client

	// SpawnShell picks the shell that wraps the spawn line:
	// ""/"auto" uses $SHELL (fallback /bin/bash), "none" sends the
	// bare line, any other value is a shell path. Config:
	// spawn_shell.
	SpawnShell string

	// retry is the reconnect backoff after a lost events stream.
	// reportWait caps the wait for a terminal's first status report
	// before a Prompt (the first-paint race: an early send loses its
	// Enter); sendRetry is the gap before the started:false resend;
	// finishWait caps the graceful wait in Close; spawnReadyWait caps
	// the wait for pi's first report in Spawn. Tests shrink all of
	// them.
	retry          time.Duration
	reportWait     time.Duration
	sendRetry      time.Duration
	finishWait     time.Duration
	spawnReadyWait time.Duration

	mu     sync.RWMutex
	synced bool
	exited map[string]bool // finished terminals: lets Spawn fail before its timeout
	byAddr map[string]Terminal
	byPath map[string]string // pi.session path -> live terminal address

	spaceIDs  map[string]string // herdr.space id -> space name, from the app document
	spaceRead time.Time         // last app-document read; gates the refresh
}

// NewDriver wraps a client with the session map. Run drives it.
func NewDriver(c *Client) *Driver {
	return &Driver{c: c, retry: time.Second, reportWait: 3 * time.Second, sendRetry: time.Second, finishWait: 3 * time.Second, spawnReadyWait: 15 * time.Second, exited: map[string]bool{}, byAddr: map[string]Terminal{}, byPath: map[string]string{}}
}

// Run subscribes until the context ends, re-subscribing with backoff
// whenever the stream drops.
func (d *Driver) Run(ctx context.Context) {
	for ctx.Err() == nil {
		stream, err := d.c.Subscribe(ctx)
		if err == nil {
			d.reseed(stream.Terminals)
			d.consume(ctx, stream)
			// The stream is gone: readers must say resyncing, not
			// answer stale or mistake live sessions for gone ones.
			d.mu.Lock()
			d.synced = false
			d.mu.Unlock()
		} else if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.retry):
		}
	}
}

func (d *Driver) reseed(terminals []Terminal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reseedLocked(terminals)
}

func (d *Driver) reseedLocked(terminals []Terminal) {
	d.exited = map[string]bool{}
	d.byAddr = map[string]Terminal{}
	d.byPath = map[string]string{}
	d.synced = true
	for _, t := range terminals {
		d.add(t)
	}
}

// unkey drops every path pointing at the address; multiple paths can
// claim one terminal across a /new or /resume before the label event.
func (d *Driver) unkey(addr string) {
	for path, a := range d.byPath {
		if a == addr {
			delete(d.byPath, path)
		}
	}
}

// add installs one live terminal; finished records never drive a
// session, so they stay out of both maps. A lost terminal stays out
// even when a snapshot still shows it live.
func (d *Driver) add(t Terminal) {
	if t.State != "live" || strings.Contains(t.Address, "/") {
		// Remote machine terminals are not local panes and cannot be
		// read through this socket's terminal.* methods.
		return
	}
	if t.Reason != nil && t.Pid == nil {
		// A lost terminal stays live in snapshots, with a reason and
		// no pid. Do not resurrect it on a resync; a real restart
		// clears both fields.
		return
	}
	d.byAddr[t.Address] = t
	if path := t.Labels["pi.session"]; path != "" {
		d.byPath[path] = t.Address
	}
}

// drop removes one terminal and lets a surviving live claimant take
// its paths over (a newer terminal may have shadowed an older one).
func (d *Driver) drop(addr string) {
	var paths []string
	for path, a := range d.byPath {
		if a == addr {
			paths = append(paths, path)
		}
	}
	d.unkey(addr)
	delete(d.byAddr, addr)
	for _, path := range paths {
		for _, t := range d.byAddr {
			if t.Labels["pi.session"] == path {
				d.byPath[path] = t.Address
				break
			}
		}
	}
}

func (d *Driver) consume(ctx context.Context, stream *EventStream) {
	defer stream.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stream.done:
			return
		case ev, ok := <-stream.Events():
			if !ok {
				return
			}
			d.apply(ev)
		}
	}
}

// apply folds one notification into the maps, mirroring hc's event
// data shapes (viewers.rs, runtime.rs, api.rs).
func (d *Driver) apply(ev Event) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch ev.Type {
	case "created", "restarted":
		var t Terminal
		b, err := json.Marshal(ev.Data)
		if err != nil || json.Unmarshal(b, &t) != nil {
			return
		}
		delete(d.exited, ev.Terminal)
		// A restarted keep-terminal may come back finished; add drops it.
		d.unkey(ev.Terminal)
		d.add(t)
	case "labels":
		t, ok := d.byAddr[ev.Terminal]
		if !ok {
			return
		}
		d.unkey(ev.Terminal)
		// The event carries the complete label map: replace, or a
		// removed pi.session would linger forever.
		t.Labels = map[string]string{}
		if raw, ok := ev.Data["labels"]; ok && raw != nil {
			b, err := json.Marshal(raw)
			if err == nil {
				_ = json.Unmarshal(b, &t.Labels)
			}
		}
		d.add(t)
	case "status":
		t, ok := d.byAddr[ev.Terminal]
		if !ok {
			return
		}
		raw, ok := ev.Data["status"]
		if !ok || raw == nil {
			t.Status = nil
		} else if b, err := json.Marshal(raw); err == nil {
			var s Status
			if json.Unmarshal(b, &s) == nil {
				t.Status = &s
			}
		}
		if rep, ok := ev.Data["reported"].(bool); ok {
			t.Reported = rep
		}
		d.byAddr[ev.Terminal] = t
	case "turn":
		t, ok := d.byAddr[ev.Terminal]
		if !ok {
			return
		}
		if turn, ok := ev.Data["turn"].(float64); ok {
			t.Turn = int64(turn)
		}
		if state, ok := ev.Data["state"].(string); ok && state != "" {
			if t.Status == nil {
				t.Status = &Status{}
			}
			t.Status.State = state
		}
		d.byAddr[ev.Terminal] = t
	case "missed":
		// The core's missed notification carries the replacement
		// snapshot: reseed in place, without a reconnect gap.
		raw, ok := ev.Data["terminals"]
		if !ok {
			return
		}
		b, err := json.Marshal(raw)
		if err != nil {
			return
		}
		var terms []Terminal
		if json.Unmarshal(b, &terms) == nil {
			d.reseedLocked(terms)
		}
	case "title":
		if t, ok := d.byAddr[ev.Terminal]; ok {
			if title, ok := ev.Data["title"].(string); ok {
				t.Title = title
				d.byAddr[ev.Terminal] = t
			}
		}
	case "lost", "finished", "removed":
		d.exited[ev.Terminal] = true
		d.drop(ev.Terminal)
	}
}

// Badges maps pi session file paths to status states. Degrades to an
// empty map when the core is resyncing.
func (d *Driver) Badges(_ context.Context) map[string]string {
	badges, _ := d.DriveStatus(context.Background())
	return badges
}

// Driven maps pi session file paths to the live terminal driving them.
func (d *Driver) Driven(_ context.Context) map[string]DrivenInfo {
	_, driven := d.DriveStatus(context.Background())
	return driven
}

// DriveStatus joins the badge and driven maps from one map pass.
func (d *Driver) DriveStatus(_ context.Context) (map[string]string, map[string]DrivenInfo) {
	d.refreshSpaces()
	d.mu.RLock()
	defer d.mu.RUnlock()
	badges := map[string]string{}
	driven := map[string]DrivenInfo{}
	if !d.synced {
		return badges, driven
	}
	for path, addr := range d.byPath {
		t, ok := d.byAddr[addr]
		if !ok || t.Status == nil || t.Status.State == "" {
			continue
		}
		badges[path] = t.Status.State
		info := DrivenInfo{Status: t.Status.State, Title: t.Title}
		if sp := t.Labels["herdr.space"]; sp != "" {
			info.Label = d.spaceIDs[sp]
		}
		driven[path] = info
	}
	return badges, driven
}

// refreshSpaces reloads the id→name map from the app document at most
// once a minute; the read rides its own 3s budget and fails open, so a
// stalled document never costs the driven map its labels.
func (d *Driver) refreshSpaces() {
	d.mu.RLock()
	fresh := time.Since(d.spaceRead) < time.Minute
	d.mu.RUnlock()
	if fresh {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	list, err := d.c.Spaces(ctx)
	if err != nil {
		return
	}
	m := make(map[string]string, len(list))
	for _, s := range list {
		m[s.ID] = s.Name
	}
	d.mu.Lock()
	d.spaceIDs, d.spaceRead = m, time.Now()
	d.mu.Unlock()
}

// TargetForPath returns the terminal address driving the session file.
func (d *Driver) TargetForPath(_ context.Context, path string) (string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if !d.synced {
		return "", ErrUnsynced
	}
	addr, ok := d.byPath[path]
	if !ok {
		return "", ErrNotDriven
	}
	return addr, nil
}

// SetRetryForTest shrinks the reconnect backoff for tests.
func (d *Driver) SetRetryForTest(retry time.Duration) { d.retry = retry }

// Agents renders the labeled live terminals as agents, the shape the
// awaiting detector polls. Status rides the terminal's own OSC 7501
// report, so hc blocks surface here without any regex.
func (d *Driver) Agents(_ context.Context) ([]Agent, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	agents := make([]Agent, 0, len(d.byPath))
	if !d.synced {
		return agents, nil
	}
	for path, addr := range d.byPath {
		t := d.byAddr[addr]
		st := ""
		if t.Status != nil {
			st = t.Status.State
		}
		agents = append(agents, Agent{
			Name:          t.Title,
			AgentStatus:   st,
			PaneID:        addr,
			TerminalTitle: t.Title,
			Session:       &AgentSessionRef{Kind: "path", Value: path},
		})
	}
	return agents, nil
}

// PaneRead maps hc's screen read onto the read shape the detector
// and dialog parse consume. hc headless terminals run 200x120, double
// the line budget the detection source needs.
func (d *Driver) PaneRead(ctx context.Context, addr, _ string, lines int) (PaneRead, error) {
	if lines < 30 {
		lines = 30
	}
	res, err := d.c.Read(ctx, addr, lines*2)
	if err != nil {
		return PaneRead{}, err
	}
	return PaneRead{PaneID: addr, Text: res.Text}, nil
}

// ReadScreen returns the terminal's current screen text for the dialog
// answer path's verify re-reads.
func (d *Driver) ReadScreen(ctx context.Context, addr string, lines int) (string, error) {
	res, err := d.c.Read(ctx, addr, lines)
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// PressKeys presses named keys on the terminal (enter, esc, down, ...).
func (d *Driver) PressKeys(ctx context.Context, addr string, keys []string) error {
	return d.c.Keys(ctx, addr, keys)
}

// TypeText pastes text and Enter in one step, forcing through a
// blocked status: the answer path has already verified the dialog is
// the one the request targeted.
func (d *Driver) TypeText(ctx context.Context, addr, text string) error {
	_, err := d.c.Send(ctx, addr, text, SendParams{Force: true})
	return err
}

// Write injects raw bytes into the pty without appending Enter - the
// paste verb behind the Terminal tab's composer box. Each call rides
// its own writer attach; the client fails closed without
// automatic_input.
func (d *Driver) Write(ctx context.Context, addr string, data []byte) error {
	return d.c.Write(ctx, addr, data)
}

// reported waits until the terminal has filed its first status report
// (bounded), so a Prompt never lands in the first-paint composer.
func (d *Driver) reported(addr string) {
	deadline := time.Now().Add(d.reportWait)
	for {
		d.mu.RLock()
		t, ok := d.byAddr[addr]
		d.mu.RUnlock()
		if ok && t.Reported {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Prompt submits one user prompt to the terminal. hc still owns its
// quiet-and-settle pacing, so callers budget the context generously.
func (d *Driver) Prompt(ctx context.Context, addr, text string) error {
	d.reported(addr)
	res, err := d.c.Send(ctx, addr, text, SendParams{})
	if err != nil {
		return err
	}
	if res.Started == nil || !*res.Started {
		// started:false means the turn did not begin in the send
		// window; null means no report arrived at all. Only nudge
		// when the unsent draft is still visible: /model and
		// /thinking never start a turn, and a blind Enter could pick
		// the first row of pi's selector.
		select {
		case <-time.After(d.sendRetry):
		case <-ctx.Done():
			return ctx.Err()
		}
		visible, err := d.draftVisible(ctx, addr, text)
		if err != nil {
			return err
		}
		if visible {
			if err := d.c.Keys(ctx, addr, []string{"enter"}); err != nil {
				return err
			}
		}
	}
	return nil
}

// draftVisible reports whether the exact prompt still sits on screen
// as an unsent draft. The collapsed prefix matches the create flow's
// recovery probe.
func (d *Driver) draftVisible(ctx context.Context, addr, text string) (bool, error) {
	read, err := d.c.Read(ctx, addr, 60)
	if err != nil {
		return false, err
	}
	frag := []rune(strings.Join(strings.Fields(text), " "))
	if len(frag) > 40 {
		frag = frag[:40]
	}
	if len(frag) == 0 {
		return false, nil
	}
	screen := strings.Join(strings.Fields(read.Text), " ")
	return strings.Contains(screen, string(frag)), nil
}

// Stop aborts the terminal's current turn: hc presses esc for
// status-reporting programs, which is the correct pi interrupt.
func (d *Driver) Stop(ctx context.Context, addr string) error {
	_, err := d.c.Interrupt(ctx, addr, 8*time.Second)
	return err
}

// Spawn runs pi in a fresh terminal and waits for its first status
// report - the moment the TUI reads input. The line (never argv: a
// template named "pi" would hijack the spawn) is built by shell
// quoting each argument, then wrapped in the user's login shell so
// rc-file environment variables (bashrc/zshrc exports, sourced secret
// files) reach phone sessions the same way they reach terminal
// sessions. Labels land on the terminal at creation, which is how a
// spawn adopts into the app's space tree (herdr.space; Herdr creates
// the tab; ADR-0011).
func (d *Driver) Spawn(ctx context.Context, dir, name string, argv []string, labels map[string]string) (driver.Terminal, error) {
	parts := make([]string, 0, len(argv)+1)
	parts = append(parts, "pi")
	for _, a := range argv {
		parts = append(parts, shQuote(a))
	}
	line := strings.Join(parts, " ")
	if sh := d.userShell(); sh != "" {
		line = shellWrap(sh, line)
	}
	p := RunParams{Name: name, Cwd: dir, Line: line}
	if len(labels) > 0 {
		p.Labels = labels
	}
	var t driver.Terminal
	res, err := d.c.Run(ctx, p)
	if err != nil {
		var hcErr *Error
		if errors.As(err, &hcErr) && hcErr.Data.Kind == "name_taken" {
			return t, fmt.Errorf("%w: %w", driver.ErrNameTaken, err)
		}
		return t, err
	}
	deadline := time.Now().Add(d.spawnReadyWait)
	fail := func(err error) (driver.Terminal, error) {
		// A failed spawn must not leak a live pi for a name retry to
		// shadow. Clean up on a fresh context: the caller's may be done.
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		d.Discard(cctx, res.Address)
		return driver.Terminal{}, err
	}
	for {
		d.mu.RLock()
		rec, ok := d.byAddr[res.Address]
		reported := ok && rec.Reported
		exited := d.exited[res.Address]
		d.mu.RUnlock()
		if reported {
			return driver.Terminal{Address: res.Address}, nil
		}
		if exited || (ok && rec.State != "live") {
			return fail(errors.New("hc: pi exited before its first status report"))
		}
		if time.Now().After(deadline) {
			return fail(errors.New("hc: pi never filed its first status report (a shell rc file that prompts or prints can stall or delay the spawn; spawn_shell = \"none\" disables the login-shell wrap)"))
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// SessionLabel returns the terminal's pi.session label, if the bridge
// has filed one yet.
func (d *Driver) SessionLabel(addr string) (string, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	t, ok := d.byAddr[addr]
	if !ok {
		return "", false
	}
	p, ok := t.Labels["pi.session"]
	return p, ok && p != ""
}

// Spaces lists the app document's spaces (ADR-0011): the create
// sheet's targets. Delegates to the client's tolerant reader.
func (d *Driver) Spaces(ctx context.Context) ([]Space, error) {
	return d.c.Spaces(ctx)
}

// Discard tears down a spawn that failed before it became a session:
// kill (a no-op on a non-live terminal) then remove, best-effort.
func (d *Driver) Discard(ctx context.Context, addr string) error {
	if err := d.c.Kill(ctx, addr); err != nil {
		return err
	}
	_ = d.c.Remove(ctx, addr)
	return nil
}

// finished polls until the terminal leaves the live set (or up to
// finishWait), reporting whether it exited.
func (d *Driver) finished(addr string) bool {
	deadline := time.Now().Add(d.finishWait)
	for {
		d.mu.RLock()
		_, ok := d.byAddr[addr]
		d.mu.RUnlock()
		if !ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Close ends the session's pi: graceful ctrl+d first, kill as the
// escalation (herdr's close ran the same dance through the pane), then
// the record removal best-effort. The jsonl stays as an archive.
func (d *Driver) Close(ctx context.Context, addr string) error {
	keyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	err := d.c.Keys(keyCtx, addr, []string{"ctrl+d"})
	cancel()
	_ = err // an un-quiet screen only moves us to the escalation sooner
	if !d.finished(addr) {
		if err := d.c.Kill(ctx, addr); err != nil {
			return err
		}
	}
	_ = d.c.Remove(ctx, addr)
	return nil
}

// shQuote single-quotes one shell word, escaping embedded quotes.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// userShell resolves the spawn-wrap shell from SpawnShell: "none"
// disables the wrap, ""/"auto" takes $SHELL with a bash fallback, and
// any other value is the shell path itself (must be absolute; config
// validation rejects relative paths).
func (d *Driver) userShell() string {
	switch d.SpawnShell {
	case "none":
		return ""
	case "", "auto":
		if sh := os.Getenv("SHELL"); sh != "" {
			return sh
		}
		return "/bin/bash"
	default:
		return d.SpawnShell
	}
}

// shellWrap wraps one command line in an interactive shell so rc files
// load: bash and zsh skip everything after their interactivity guard
// without -i, which is exactly where users keep exports and sourced
// secret files. bash runs WITHOUT -l: a login bash reads the profile
// chain and only reaches .bashrc when a profile file sources it, so -l
// silently skips rc-only users; the capture already carries the
// /etc/profile.d vars. zsh keeps -l (it always reads .zshrc, and -l
// adds the .zprofile chain). fish reads config.fish always; -i covers
// interactive blocks, and fish lacks the exec builtin, so fish stays
// pi's parent. shQuote's escaping is valid fish syntax too.
func shellWrap(shell, line string) string {
	switch filepath.Base(shell) {
	case "bash":
		return shQuote(shell) + " -ic " + shQuote("exec "+line)
	case "zsh":
		return shQuote(shell) + " -lic " + shQuote("exec "+line)
	case "fish":
		return shQuote(shell) + " -lic " + shQuote(line)
	default:
		return line
	}
}
