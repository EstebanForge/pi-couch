package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EstebanForge/couch-pi/internal/driver"
)

// ErrUnsynced marks a temporary rex control resync; callers must retry,
// not treat live sessions as gone.
var ErrUnsynced = driver.ErrUnsynced

// ErrNotDriven means no live rex block currently runs that session file.
var ErrNotDriven = driver.ErrNotDriven

// Status is rex's OSC 7501 program_status record.
type Status struct {
	State    string `json:"state"`
	Kind     string `json:"kind,omitempty"`
	Progress *int   `json:"progress,omitempty"`
	App      string `json:"app,omitempty"`
	Title    string `json:"title,omitempty"`
	Msg      string `json:"msg,omitempty"`
}

// Terminal is one live terminal block tracked by the driver. Address
// encodes "<session_id>/<block_id>" so every verb has both IDs.
type Terminal struct {
	Address  string            `json:"address"`
	Labels   map[string]string `json:"labels"`
	State    string            `json:"state"`
	Status   *Status           `json:"status"`
	Reported bool              `json:"reported"`
	Title    string            `json:"title"`
}

// Agent is the driver-neutral shape the awaiting detector and create
// flow consume.
type Agent = driver.Agent

// AgentSessionRef carries the pi session file path.
type AgentSessionRef = driver.AgentSessionRef

// DrivenInfo is what the phone shows about the agent driving a session.
type DrivenInfo = driver.DrivenInfo

// PaneRead is one pane text read.
type PaneRead = driver.PaneRead

// Driver keeps the label-driven session map over one persistent rex
// control connection (ADR-0014). Holding the connection also keeps the
// rex personal server alive while Couch Pi runs.
type Driver struct {
	socketPath string
	version    string

	// OnStatus receives stable status transitions (done, blocked, error)
	// for push notifications. Invoked outside the driver lock.
	OnStatus func(path, name, status string)

	// Logger receives dial, seed, and disconnect errors when set.
	Logger *slog.Logger

	// SessionsRoot overrides ~/.pi/agent/sessions when resolving
	// compact pi.file=<basename> labels.
	SessionsRoot string

	retry          time.Duration
	reportWait     time.Duration
	sendRetry      time.Duration
	finishWait     time.Duration
	spawnReadyWait time.Duration

	mu           sync.RWMutex
	conn         *Conn
	synced       bool
	attached     map[string]bool
	exited       map[string]bool
	byAddr       map[string]Terminal
	byPath       map[string]string        // pi.session path -> addr
	byFile       map[string]string        // pi.file basename -> addr
	resolvedFile map[string]string        // pi.file basename -> full path
	byBlock      map[string]string        // block_id -> session_id
	blockClosed  map[string]chan struct{} // addr -> closed on block_closed/exit
	adoptedAddrs map[string]bool          // blocks spawned into an existing session
}

// NewDriver constructs a rex driver targeting socketPath. Run drives it.
func NewDriver(socketPath, version string) *Driver {
	if socketPath == "" {
		socketPath = SocketPath()
	}
	return &Driver{
		socketPath:     socketPath,
		version:        version,
		retry:          time.Second,
		reportWait:     3 * time.Second,
		sendRetry:      time.Second,
		finishWait:     3 * time.Second,
		spawnReadyWait: 15 * time.Second,
		attached:       map[string]bool{},
		exited:         map[string]bool{},
		byAddr:         map[string]Terminal{},
		byPath:         map[string]string{},
		byFile:         map[string]string{},
		resolvedFile:   map[string]string{},
		byBlock:        map[string]string{},
		blockClosed:    map[string]chan struct{}{},
		adoptedAddrs:   map[string]bool{},
	}
}

// SetRetryForTest shrinks the reconnect backoff and wait budgets for tests.
func (d *Driver) SetRetryForTest(retry time.Duration) {
	d.retry = retry
	d.reportWait = 50 * time.Millisecond
	d.sendRetry = 50 * time.Millisecond
	d.finishWait = 200 * time.Millisecond
	d.spawnReadyWait = 2 * time.Second
}

// Run maintains the control connection until ctx ends, re-seeding the
// session map on every reconnect.
func (d *Driver) Run(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := Dial(ctx, d.socketPath, d.version)
		if err == nil {
			if err := d.seed(ctx, conn); err != nil {
				d.logWarn("rex seed failed", "error", err)
			} else {
				d.consume(ctx, conn)
				if cause := conn.Cause(); cause != nil && ctx.Err() == nil {
					d.logWarn("rex control disconnected", "error", cause)
				}
			}
			conn.Close()
			d.mu.Lock()
			d.conn = nil
			d.synced = false
			d.attached = map[string]bool{}
			d.mu.Unlock()
		} else if ctx.Err() != nil {
			return
		} else {
			d.logWarn("rex dial failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.retry):
		}
	}
}

func (d *Driver) logWarn(msg string, args ...any) {
	if d.Logger != nil {
		d.Logger.Warn(msg, args...)
	}
}

func (d *Driver) seed(ctx context.Context, conn *Conn) error {
	if err := conn.AttachAll(ctx, "all"); err != nil {
		return err
	}
	res, err := conn.Call(ctx, "session.list", map[string]any{})
	if err != nil {
		return err
	}
	var list struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return err
	}

	d.mu.Lock()
	d.conn = conn
	d.attached = map[string]bool{}
	d.exited = map[string]bool{}
	d.byAddr = map[string]Terminal{}
	d.byPath = map[string]string{}
	d.byFile = map[string]string{}
	d.resolvedFile = map[string]string{}
	d.byBlock = map[string]string{}
	d.mu.Unlock()

	for _, s := range list.Sessions {
		if err := d.attachSession(ctx, conn, s.SessionID); err != nil {
			return err
		}
	}

	d.mu.Lock()
	d.synced = true
	d.mu.Unlock()
	return nil
}

func (d *Driver) attachSession(ctx context.Context, conn *Conn, sessionID string) error {
	view, err := conn.Attach(ctx, sessionID)
	if err != nil {
		return err
	}
	d.mu.Lock()
	if d.conn == conn {
		d.attached[sessionID] = true
	}
	d.applyViewLocked(view)
	d.mu.Unlock()

	for _, w := range view.Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				if !isTerminalBlock(b) {
					continue
				}
				d.seedBlockStatus(ctx, conn, sessionID, b.BlockID)
			}
		}
	}
	return nil
}

func (d *Driver) seedBlockStatus(ctx context.Context, conn *Conn, sessionID, blockID string) {
	addr := makeAddr(sessionID, blockID)
	raw, err := conn.Call(ctx, "block.method", map[string]any{
		"session_id": sessionID,
		"block_id":   blockID,
		"method":     "program_status",
		"args":       map[string]any{},
	})
	if err == nil {
		var out struct {
			Records []Status `json:"records"`
		}
		if json.Unmarshal(raw, &out) == nil && len(out.Records) > 0 {
			st := out.Records[0]
			d.mu.Lock()
			if t, ok := d.byAddr[addr]; ok {
				t.Status = &st
				t.Reported = true
				d.byAddr[addr] = t
			}
			d.mu.Unlock()
		}
	}
	raw, err = conn.Call(ctx, "block.method", map[string]any{
		"session_id": sessionID,
		"block_id":   blockID,
		"method":     "title",
		"args":       map[string]any{},
	})
	if err == nil {
		var out struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(raw, &out) == nil && out.Title != "" {
			d.mu.Lock()
			if t, ok := d.byAddr[addr]; ok {
				t.Title = out.Title
				d.byAddr[addr] = t
			}
			d.mu.Unlock()
		}
	}
}

func (d *Driver) applyViewLocked(view View) {
	// Drop any blocks for this session that disappeared from the view.
	present := map[string]bool{}
	for _, w := range view.Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				if !isTerminalBlock(b) {
					continue
				}
				addr := makeAddr(view.SessionID, b.BlockID)
				present[addr] = true
				t, ok := d.byAddr[addr]
				if !ok {
					t = Terminal{Address: addr, State: "live"}
				}
				t.Labels = parseBlockLabel(b.Label)
				d.unkeyLocked(addr)
				d.byAddr[addr] = t
				d.byBlock[b.BlockID] = view.SessionID
				if path := t.Labels["pi.session"]; path != "" {
					d.byPath[path] = addr
				}
				if file := t.Labels["pi.file"]; file != "" {
					d.byFile[file] = addr
				}
			}
		}
	}
	prefix := view.SessionID + "/"
	for addr := range d.byAddr {
		if strings.HasPrefix(addr, prefix) && !present[addr] {
			d.dropLocked(addr)
		}
	}
}

func (d *Driver) consume(ctx context.Context, conn *Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-conn.Done():
			return
		case ev, ok := <-conn.Events():
			if !ok {
				return
			}
			d.apply(ctx, conn, ev)
		}
	}
}

func (d *Driver) apply(ctx context.Context, conn *Conn, ev Event) {
	var env struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(ev.Payload, &env) != nil {
		return
	}
	switch env.Type {
	case "server_event":
		var se struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(env.Payload, &se) != nil {
			return
		}
		var sid struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(se.Payload, &sid) != nil || sid.SessionID == "" {
			return
		}
		switch se.Type {
		case "session_created":
			_ = d.attachSession(ctx, conn, sid.SessionID)
		case "session_destroyed":
			d.dropSession(sid.SessionID)
		}
	case "session_event":
		var se struct {
			SessionID string `json:"session_id"`
			Event     struct {
				Type    string          `json:"type"`
				Payload json.RawMessage `json:"payload"`
			} `json:"event"`
		}
		if json.Unmarshal(env.Payload, &se) != nil || se.SessionID == "" {
			return
		}
		switch se.Event.Type {
		case "session_view_changed":
			_ = d.attachSession(ctx, conn, se.SessionID)
		case "block_closed":
			var p struct {
				BlockID string `json:"block_id"`
			}
			if json.Unmarshal(se.Event.Payload, &p) == nil && p.BlockID != "" {
				addr := makeAddr(se.SessionID, p.BlockID)
				d.mu.Lock()
				d.exited[addr] = true
				d.dropLocked(addr)
				d.mu.Unlock()
			}
		case "block_event":
			d.applyBlockEvent(se.SessionID, se.Event.Payload)
		}
	}
}

func (d *Driver) applyBlockEvent(sessionID string, raw json.RawMessage) {
	var be struct {
		BlockID string          `json:"block_id"`
		Name    string          `json:"name"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(raw, &be) != nil || be.BlockID == "" {
		return
	}
	addr := makeAddr(sessionID, be.BlockID)
	var notify func()
	d.mu.Lock()
	t, ok := d.byAddr[addr]
	if !ok {
		d.mu.Unlock()
		return
	}
	switch be.Name {
	case "program_status_changed":
		var p struct {
			Record *Status `json:"record"`
			State  string  `json:"state"`
			Kind   string  `json:"kind"`
			Title  string  `json:"title"`
			Msg    string  `json:"msg"`
		}
		if json.Unmarshal(be.Payload, &p) != nil {
			d.mu.Unlock()
			return
		}
		prevState := ""
		if t.Status != nil {
			prevState = t.Status.State
		}
		if p.Record != nil {
			t.Status = p.Record
			t.Reported = true
		} else if p.State != "" {
			t.Status = &Status{State: p.State, Kind: p.Kind, Title: p.Title, Msg: p.Msg}
			t.Reported = true
		}
		d.byAddr[addr] = t
		if d.OnStatus != nil && t.Status != nil && t.Status.State != prevState {
			st := t.Status.State
			if st == "done" || st == "blocked" || st == "error" {
				if path := d.resolveSessionPathLocked(t); path != "" {
					title := t.Title
					cb := d.OnStatus
					notify = func() { cb(path, title, st) }
				} else if file := t.Labels["pi.file"]; file != "" {
					title := t.Title
					cb := d.OnStatus
					notify = func() {
						if p := d.resolveFile(file); p != "" {
							cb(p, title, st)
						}
					}
				}
			}
		}
	case "program_status_removed":
		t.Status = nil
		d.byAddr[addr] = t
	case "title_changed":
		var p struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(be.Payload, &p) == nil {
			t.Title = p.Title
			d.byAddr[addr] = t
		}
	case "child_exited":
		d.exited[addr] = true
		d.dropLocked(addr)
	}
	d.mu.Unlock()
	if notify != nil {
		go notify()
	}
}

func (d *Driver) dropSession(sessionID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.attached, sessionID)
	prefix := sessionID + "/"
	for addr := range d.byAddr {
		if strings.HasPrefix(addr, prefix) {
			d.exited[addr] = true
			d.dropLocked(addr)
		}
	}
}

func (d *Driver) unkeyLocked(addr string) {
	for path, a := range d.byPath {
		if a == addr {
			delete(d.byPath, path)
		}
	}
	for file, a := range d.byFile {
		if a == addr {
			delete(d.byFile, file)
		}
	}
}

func (d *Driver) dropLocked(addr string) {
	var paths []string
	for path, a := range d.byPath {
		if a == addr {
			paths = append(paths, path)
		}
	}
	var files []string
	for file, a := range d.byFile {
		if a == addr {
			files = append(files, file)
		}
	}
	d.unkeyLocked(addr)
	delete(d.byAddr, addr)
	delete(d.adoptedAddrs, addr)
	if ch, ok := d.blockClosed[addr]; ok {
		close(ch)
		delete(d.blockClosed, addr)
	}
	if _, bid, err := parseAddr(addr); err == nil {
		delete(d.byBlock, bid)
	}
	for _, path := range paths {
		for _, t := range d.byAddr {
			if t.Labels["pi.session"] == path {
				d.byPath[path] = t.Address
				break
			}
		}
	}
	for _, file := range files {
		for _, t := range d.byAddr {
			if t.Labels["pi.file"] == file {
				d.byFile[file] = t.Address
				break
			}
		}
	}
}

// Badges maps pi session file paths to status states.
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
	d.mu.RLock()
	if !d.synced {
		d.mu.RUnlock()
		return map[string]string{}, map[string]DrivenInfo{}
	}
	snapshot := make([]Terminal, 0, len(d.byAddr))
	for _, t := range d.byAddr {
		if t.Status != nil && t.Status.State != "" {
			snapshot = append(snapshot, t)
		}
	}
	d.mu.RUnlock()

	badges := map[string]string{}
	driven := map[string]DrivenInfo{}
	for _, t := range snapshot {
		path := d.resolveTerminalPath(t)
		if path == "" {
			continue
		}
		badges[path] = t.Status.State
		driven[path] = DrivenInfo{Status: t.Status.State, Title: t.Title}
	}
	return badges, driven
}

// TargetForPath returns the "<session_id>/<block_id>" address driving path.
func (d *Driver) TargetForPath(_ context.Context, path string) (string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if !d.synced {
		return "", ErrUnsynced
	}
	if addr, ok := d.byPath[path]; ok {
		return addr, nil
	}
	if addr, ok := d.byFile[filepath.Base(path)]; ok {
		return addr, nil
	}
	return "", ErrNotDriven
}

// Agents renders the labeled live blocks as agents for the awaiting detector.
func (d *Driver) Agents(_ context.Context) ([]Agent, error) {
	d.mu.RLock()
	if !d.synced {
		d.mu.RUnlock()
		return []Agent{}, nil
	}
	snapshot := make([]Terminal, 0, len(d.byAddr))
	for _, t := range d.byAddr {
		snapshot = append(snapshot, t)
	}
	d.mu.RUnlock()

	agents := make([]Agent, 0, len(snapshot))
	for _, t := range snapshot {
		path := d.resolveTerminalPath(t)
		if path == "" {
			continue
		}
		st := ""
		if t.Status != nil {
			st = t.Status.State
		}
		agents = append(agents, Agent{
			Name:          t.Title,
			AgentStatus:   st,
			PaneID:        t.Address,
			TerminalTitle: t.Title,
			Session:       &AgentSessionRef{Kind: "path", Value: path},
		})
	}
	return agents, nil
}

func (d *Driver) controlConn() (*Conn, error) {
	d.mu.RLock()
	c := d.conn
	d.mu.RUnlock()
	if c == nil {
		return nil, ErrUnsynced
	}
	return c, nil
}

func (d *Driver) ensureAttached(ctx context.Context, conn *Conn, sessionID string) error {
	d.mu.RLock()
	ok := d.attached[sessionID]
	d.mu.RUnlock()
	if ok {
		return nil
	}
	return d.attachSession(ctx, conn, sessionID)
}

func (d *Driver) callBlock(ctx context.Context, addr, method string, args any, out any) error {
	sessionID, blockID, err := parseAddr(addr)
	if err != nil {
		return err
	}
	conn, err := d.controlConn()
	if err != nil {
		return err
	}
	if err := d.ensureAttached(ctx, conn, sessionID); err != nil {
		return err
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := conn.Call(ctx, "block.method", map[string]any{
		"session_id": sessionID,
		"block_id":   blockID,
		"method":     method,
		"args":       args,
	})
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("rex: decode %s: %w", method, err)
		}
	}
	return nil
}

// PaneRead reads the block's screen and scrollback as plain text,
// returning the trailing lines window the detector consumes.
func (d *Driver) PaneRead(ctx context.Context, addr, _ string, lines int) (PaneRead, error) {
	if lines < 30 {
		lines = 30
	}
	text, err := d.ReadScreen(ctx, addr, lines*2)
	if err != nil {
		return PaneRead{}, err
	}
	return PaneRead{PaneID: addr, Text: text}, nil
}

// ReadScreen returns the trailing lines of the terminal as plain text.
func (d *Driver) ReadScreen(ctx context.Context, addr string, lines int) (string, error) {
	var out struct {
		Content string `json:"content"`
	}
	if err := d.callBlock(ctx, addr, "format", map[string]any{"format": "text", "trim": true}, &out); err != nil {
		return "", err
	}
	if lines <= 0 {
		return out.Content, nil
	}
	split := strings.Split(strings.TrimRight(out.Content, "\n"), "\n")
	if len(split) > lines {
		split = split[len(split)-lines:]
	}
	return strings.Join(split, "\n"), nil
}

// FormatVT returns the full VT-formatted screen and scrollback for
// xterm.js bootstrap before streaming deltas.
func (d *Driver) FormatVT(ctx context.Context, addr string) (string, error) {
	var out struct {
		Content string `json:"content"`
	}
	if err := d.callBlock(ctx, addr, "format", map[string]any{"format": "vt"}, &out); err != nil {
		return "", err
	}
	return out.Content, nil
}

// ConnectStream opens a rex.data.terminal.v1 stream for addr.
func (d *Driver) ConnectStream(ctx context.Context, addr string) (*DataStream, error) {
	sessionID, blockID, err := parseAddr(addr)
	if err != nil {
		return nil, err
	}
	conn, err := d.controlConn()
	if err != nil {
		return nil, err
	}
	if err := d.ensureAttached(ctx, conn, sessionID); err != nil {
		return nil, err
	}
	return ConnectTerminal(ctx, conn, sessionID, blockID)
}

// PressKeys encodes named keys as escape sequences and writes them to
// the terminal.
func (d *Driver) PressKeys(ctx context.Context, addr string, keys []string) error {
	var buf strings.Builder
	for _, k := range keys {
		seq, ok := encodeKey(k)
		if !ok {
			return fmt.Errorf("rex: unsupported key %q", k)
		}
		buf.WriteString(seq)
	}
	return d.Write(ctx, addr, []byte(buf.String()))
}

// TypeText writes text followed by Enter to the terminal.
func (d *Driver) TypeText(ctx context.Context, addr, text string) error {
	return d.Write(ctx, addr, []byte(text+"\r"))
}

// Write injects raw bytes into the pty without appending Enter.
func (d *Driver) Write(ctx context.Context, addr string, data []byte) error {
	return d.callBlock(ctx, addr, "write", map[string]any{"data": string(data)}, nil)
}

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

// Prompt submits one user prompt to the terminal, waiting for pi's
// first status report and nudging Enter if the draft stays visible.
func (d *Driver) Prompt(ctx context.Context, addr, text string) error {
	d.reported(addr)
	if err := d.TypeText(ctx, addr, text); err != nil {
		return err
	}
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
		return d.PressKeys(ctx, addr, []string{"enter"})
	}
	return nil
}

func (d *Driver) draftVisible(ctx context.Context, addr, text string) (bool, error) {
	screen, err := d.ReadScreen(ctx, addr, 60)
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
	norm := strings.Join(strings.Fields(screen), " ")
	return strings.Contains(norm, string(frag)), nil
}

// Stop aborts the terminal's current turn by sending Esc.
func (d *Driver) Stop(ctx context.Context, addr string) error {
	return d.PressKeys(ctx, addr, []string{"esc"})
}

// Spawn creates a rex session (or a new window in labels["rex.session"])
// running pi in dir and waits for its first OSC 7501 status report.
func (d *Driver) Spawn(ctx context.Context, dir, name string, argv []string, labels map[string]string) (driver.Terminal, error) {
	conn, err := d.controlConn()
	if err != nil {
		return driver.Terminal{}, err
	}
	cmd := make([]string, 0, len(argv)+1)
	cmd = append(cmd, "pi")
	cmd = append(cmd, argv...)
	layout := map[string]any{
		"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell",
			"options": map[string]any{
				"command": cmd,
				"cwd":     dir,
				"size":    map[string]any{"columns": 200, "rows": 120},
			},
		},
	}
	var sessionID, blockID string
	adopted := false
	if targetSID := labels["rex.session"]; targetSID != "" {
		if err := d.ensureAttached(ctx, conn, targetSID); err != nil {
			return driver.Terminal{}, err
		}
		raw, err := conn.Call(ctx, "session.new_window", map[string]any{
			"session_id":   targetSID,
			"window_label": name,
			"layout":       layout,
		})
		if err != nil {
			return driver.Terminal{}, err
		}
		var created struct {
			BlockIDs []string `json:"block_ids"`
		}
		if err := json.Unmarshal(raw, &created); err != nil {
			return driver.Terminal{}, fmt.Errorf("rex: decode session.new_window: %w", err)
		}
		if len(created.BlockIDs) == 0 || created.BlockIDs[0] == "" {
			return driver.Terminal{}, errors.New("rex: session.new_window returned no block")
		}
		sessionID = targetSID
		blockID = created.BlockIDs[0]
		adopted = true
	} else {
		raw, err := conn.Call(ctx, "session.create", map[string]any{
			"label": name,
			"initial_windows": []map[string]any{{
				"window_label": name,
				"layout":       layout,
			}},
		})
		if err != nil {
			return driver.Terminal{}, err
		}
		var created struct {
			SessionID      string `json:"session_id"`
			InitialWindows []struct {
				BlockIDs []string `json:"block_ids"`
			} `json:"initial_windows"`
		}
		if err := json.Unmarshal(raw, &created); err != nil {
			return driver.Terminal{}, fmt.Errorf("rex: decode session.create: %w", err)
		}
		if created.SessionID == "" || len(created.InitialWindows) == 0 || len(created.InitialWindows[0].BlockIDs) == 0 {
			return driver.Terminal{}, errors.New("rex: session.create returned no block")
		}
		sessionID = created.SessionID
		blockID = created.InitialWindows[0].BlockIDs[0]
	}
	addr := makeAddr(sessionID, blockID)
	if adopted {
		d.mu.Lock()
		d.adoptedAddrs[addr] = true
		d.mu.Unlock()
	}
	fail := func(err error) (driver.Terminal, error) {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Discard(cctx, addr)
		return driver.Terminal{}, err
	}
	if err := d.attachSession(ctx, conn, sessionID); err != nil {
		return fail(err)
	}
	if path := labels["pi.session"]; path != "" {
		lbl := formatBlockLabel(path)
		if _, err := conn.Call(ctx, "session.set_block_label", map[string]any{
			"session_id": sessionID,
			"block_id":   blockID,
			"label":      lbl,
		}); err != nil {
			return fail(err)
		}
		d.mu.Lock()
		if t, ok := d.byAddr[addr]; ok {
			if t.Labels == nil {
				t.Labels = map[string]string{}
			}
			for k, v := range parseBlockLabel(lbl) {
				t.Labels[k] = v
			}
			d.byAddr[addr] = t
			d.byPath[path] = addr
			if f := t.Labels["pi.file"]; f != "" {
				d.byFile[f] = addr
				d.resolvedFile[f] = path
			}
		}
		d.mu.Unlock()
	}

	deadline := time.Now().Add(d.spawnReadyWait)
	for {
		d.mu.RLock()
		rec, ok := d.byAddr[addr]
		reported := ok && rec.Reported
		exited := d.exited[addr]
		d.mu.RUnlock()
		if reported {
			return driver.Terminal{Address: rec.Address}, nil
		}
		if exited {
			return fail(errors.New("rex: pi exited before its first status report"))
		}
		if time.Now().After(deadline) {
			return fail(errors.New("rex: pi never filed its first status report"))
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// SessionLabel returns the terminal's pi.session label, if set.
func (d *Driver) SessionLabel(addr string) (string, bool) {
	d.mu.RLock()
	t, ok := d.byAddr[addr]
	d.mu.RUnlock()
	if !ok {
		return "", false
	}
	p := d.resolveTerminalPath(t)
	return p, p != ""
}

const maxBlockLabelLen = 128

func formatBlockLabel(path string) string {
	full := "pi.session=" + path
	if len(full) <= maxBlockLabelLen {
		return full
	}
	return "pi.file=" + filepath.Base(path)
}

func (d *Driver) sessionsDir() string {
	if d.SessionsRoot != "" {
		return d.SessionsRoot
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent", "sessions")
}

func (d *Driver) resolveSessionPathLocked(t Terminal) string {
	if p := t.Labels["pi.session"]; p != "" {
		return p
	}
	if file := t.Labels["pi.file"]; file != "" {
		return d.resolvedFile[file]
	}
	return ""
}

func (d *Driver) resolveTerminalPath(t Terminal) string {
	if p := t.Labels["pi.session"]; p != "" {
		return p
	}
	if file := t.Labels["pi.file"]; file != "" {
		return d.resolveFile(file)
	}
	return ""
}

func (d *Driver) resolveFile(file string) string {
	d.mu.RLock()
	p := d.resolvedFile[file]
	d.mu.RUnlock()
	if p != "" {
		return p
	}
	root := d.sessionsDir()
	if root == "" {
		return ""
	}
	matches, err := filepath.Glob(filepath.Join(root, "*", file))
	if err != nil || len(matches) == 0 {
		return ""
	}
	d.mu.Lock()
	d.resolvedFile[file] = matches[0]
	d.mu.Unlock()
	return matches[0]
}

// Discard tears down a failed spawn: closes only the block when
// spawned into an existing session, else destroys the new session.
func (d *Driver) Discard(ctx context.Context, addr string) error {
	sessionID, blockID, err := parseAddr(addr)
	if err != nil {
		return err
	}
	conn, err := d.controlConn()
	if err != nil {
		return err
	}
	d.mu.RLock()
	adopted := d.adoptedAddrs[addr]
	d.mu.RUnlock()
	if adopted {
		if err := d.ensureAttached(ctx, conn, sessionID); err != nil {
			return err
		}
		_, err = conn.Call(ctx, "block.close", map[string]any{
			"session_id": sessionID,
			"block_id":   blockID,
		})
		return err
	}
	_, err = conn.Call(ctx, "session.destroy", map[string]any{"session_id": sessionID})
	return err
}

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

// Close ends the session's pi: graceful ctrl+d first, block.close as
// escalation.
func (d *Driver) Close(ctx context.Context, addr string) error {
	sessionID, blockID, err := parseAddr(addr)
	if err != nil {
		return err
	}
	keyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	_ = d.PressKeys(keyCtx, addr, []string{"ctrl+d"})
	cancel()
	if !d.finished(addr) {
		conn, err := d.controlConn()
		if err != nil {
			return err
		}
		if err := d.ensureAttached(ctx, conn, sessionID); err != nil {
			return err
		}
		_, err = conn.Call(ctx, "block.close", map[string]any{
			"session_id": sessionID,
			"block_id":   blockID,
		})
		return err
	}
	return nil
}

func makeAddr(sessionID, blockID string) string {
	return sessionID + "/" + blockID
}

func parseAddr(addr string) (sessionID, blockID string, err error) {
	sessionID, blockID, ok := strings.Cut(addr, "/")
	if !ok || sessionID == "" || blockID == "" {
		return "", "", fmt.Errorf("rex: invalid block address %q", addr)
	}
	return sessionID, blockID, nil
}

func isTerminalBlock(b Block) bool {
	return b.CreatorName == "com.superlogical.terminal" || strings.HasPrefix(b.Flavor, "com.superlogical.terminal")
}

// parseBlockLabel extracts "key=value" pairs (or bare pi.session=<path>)
// from rex's single 128-char block label string.
func parseBlockLabel(label string) map[string]string {
	out := map[string]string{}
	if label == "" {
		return out
	}
	if k, v, ok := strings.Cut(label, "="); ok && k != "" {
		out[k] = v
	}
	return out
}

var keySeqs = map[string]string{
	"enter":     "\r",
	"esc":       "\x1b",
	"tab":       "\t",
	"shift+tab": "\x1b[Z",
	"backspace": "\x7f",
	"space":     " ",
	"up":        "\x1b[A",
	"down":      "\x1b[B",
	"right":     "\x1b[C",
	"left":      "\x1b[D",
	"home":      "\x1b[H",
	"end":       "\x1b[F",
	"pgup":      "\x1b[5~",
	"pgdn":      "\x1b[6~",
	"delete":    "\x1b[3~",
	"ctrl+a":    "\x01",
	"ctrl+c":    "\x03",
	"ctrl+d":    "\x04",
	"ctrl+k":    "\x0b",
}

var _ driver.Driver = (*Driver)(nil)

// Spaces lists rex sessions and resolves each session's working
// directory from its active/first terminal block's reported pwd.
func (d *Driver) Spaces(ctx context.Context) ([]driver.Space, error) {
	conn, err := d.controlConn()
	if err != nil {
		return nil, err
	}
	res, err := conn.Call(ctx, "session.list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var list struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return nil, fmt.Errorf("rex: decode session.list: %w", err)
	}
	out := make([]driver.Space, 0, len(list.Sessions))
	for _, s := range list.Sessions {
		if s.SessionID == "" {
			continue
		}
		out = append(out, driver.Space{
			ID:     s.SessionID,
			Name:   s.Label,
			Folder: d.sessionFolder(ctx, conn, s.SessionID),
		})
	}
	return out, nil
}

func (d *Driver) sessionFolder(ctx context.Context, conn *Conn, sessionID string) string {
	raw, err := conn.Call(ctx, "session.view", map[string]any{"session_id": sessionID})
	if err != nil {
		return ""
	}
	var view View
	if json.Unmarshal(raw, &view) != nil {
		return ""
	}
	blockID := pickSessionBlockID(view)
	if blockID == "" {
		return ""
	}
	pwdRaw, err := conn.Call(ctx, "block.method", map[string]any{
		"session_id": sessionID,
		"block_id":   blockID,
		"method":     "pwd",
		"args":       map[string]any{},
	})
	if err != nil {
		return ""
	}
	var out struct {
		Pwd string `json:"pwd"`
	}
	if json.Unmarshal(pwdRaw, &out) != nil || out.Pwd == "" {
		return ""
	}
	return normalizeRexPwd(out.Pwd)
}

func pickSessionBlockID(view View) string {
	for _, w := range view.Windows {
		if w.WindowID != view.ActiveWindowID {
			continue
		}
		if w.FocusedBlockID != "" && windowHasTerminalBlock(w, w.FocusedBlockID) {
			return w.FocusedBlockID
		}
		if id := firstTerminalBlockID(w); id != "" {
			return id
		}
	}
	for _, w := range view.Windows {
		if id := firstTerminalBlockID(w); id != "" {
			return id
		}
	}
	return ""
}

func windowHasTerminalBlock(w Window, blockID string) bool {
	for _, l := range w.Layers {
		for _, b := range l.Blocks {
			if b.BlockID == blockID && isTerminalBlock(b) {
				return true
			}
		}
	}
	return false
}

func firstTerminalBlockID(w Window) string {
	for _, l := range w.Layers {
		for _, b := range l.Blocks {
			if isTerminalBlock(b) && b.BlockID != "" {
				return b.BlockID
			}
		}
	}
	return ""
}

func normalizeRexPwd(raw string) string {
	if strings.HasPrefix(raw, "file://") {
		u, err := url.Parse(raw)
		if err != nil || u.Path == "" {
			return ""
		}
		return filepath.Clean(u.Path)
	}
	return filepath.Clean(raw)
}

// Attach bootstraps the pane with FormatVT and relays live PTY deltas
// from rex.data.terminal.v1, filtering GHOSTSNP and in-band rex1
// control frames. Dead-pane detection rides the blockClosed channel
// because rex does not push a WS close frame when a block ends.
func (d *Driver) Attach(ctx context.Context, addr string, cols, rows int) (driver.TerminalStream, error) {
	d.mu.Lock()
	exited := d.exited[addr]
	_, alive := d.byAddr[addr]
	synced := d.synced
	if exited || (synced && !alive) {
		d.mu.Unlock()
		return nil, driver.ErrTerminalFinished
	}
	blockDone, ok := d.blockClosed[addr]
	if !ok {
		blockDone = make(chan struct{})
		d.blockClosed[addr] = blockDone
	}
	d.mu.Unlock()

	ds, err := d.ConnectStream(ctx, addr)
	if err != nil {
		return nil, err
	}
	vt, err := d.FormatVT(ctx, addr)
	if err != nil {
		ds.Close()
		return nil, err
	}
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	return newRexStreamAdapter(ds, vt, cols, rows, blockDone), nil
}

type rexStreamAdapter struct {
	ds     *DataStream
	cols   int
	rows   int
	frames chan []byte
	closed chan struct{}
	once   sync.Once
}

func newRexStreamAdapter(ds *DataStream, vt string, cols, rows int, blockDone <-chan struct{}) *rexStreamAdapter {
	a := &rexStreamAdapter{
		ds:     ds,
		cols:   cols,
		rows:   rows,
		frames: make(chan []byte, 128),
		closed: make(chan struct{}),
	}
	go a.pump(vt, blockDone)
	return a
}

func (a *rexStreamAdapter) pump(vt string, blockDone <-chan struct{}) {
	defer close(a.frames)
	if vt != "" {
		select {
		case a.frames <- []byte(vt):
		case <-a.closed:
			return
		case <-blockDone:
			return
		}
	}
	for {
		select {
		case f := <-a.ds.Frames():
			if bytes.HasPrefix(f, []byte("GHOSTSNP")) || IsRex1Control(f) {
				continue
			}
			select {
			case a.frames <- f:
			case <-a.closed:
				return
			case <-blockDone:
				return
			}
		case <-a.ds.Done():
			return
		case <-blockDone:
			a.ds.Close()
			return
		case <-a.closed:
			return
		}
	}
}

func (a *rexStreamAdapter) Cols() int             { return a.cols }
func (a *rexStreamAdapter) Rows() int             { return a.rows }
func (a *rexStreamAdapter) Frames() <-chan []byte { return a.frames }
func (a *rexStreamAdapter) Close() error {
	a.once.Do(func() {
		close(a.closed)
		a.ds.Close()
	})
	return nil
}

func encodeKey(key string) (string, bool) {
	if seq, ok := keySeqs[strings.ToLower(key)]; ok {
		return seq, true
	}
	return "", false
}
