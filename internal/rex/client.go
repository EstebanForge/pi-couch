package rex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Protocol identifiers rex requires on the wire, probed 2026-12-04
// against server 1.0.1 (docs/rex-findings.md).
const (
	ControlSubprotocol = "rex.control.v1"
	DataSubprotocol    = "rex.data.terminal.v1"
	// APIRevision is the highest control API revision this client
	// speaks; the server answers the overlap of its range and ours.
	APIRevision = 31
)

// dialTimeout bounds the WS handshake; calls carry their own budgets.
const dialTimeout = 10 * time.Second

// Error is a rex control error: {"code","message","status"}. Clients
// branch on Code, never on message text.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func (e *Error) Error() string { return "rex: " + e.Message }

// ClientInfo names this client in the control hello.
type ClientInfo struct {
	Kind     string `json:"kind"`
	Platform string `json:"platform"`
	Name     string `json:"name"`
	Version  string `json:"version"`
}

// Welcome is the server's hello reply.
type Welcome struct {
	Protocol          string `json:"protocol"`
	MaxMessageBytes   int    `json:"max_message_bytes"`
	ClientID          string `json:"client_id"`
	ReconnectToken    string `json:"reconnect_token"`
	APIRevision       int    `json:"api_revision"`
	APIServerRevision int    `json:"api_server_revision"`
}

// View is session.attach's answer: the session's window/block tree.
type View struct {
	Revision       int64    `json:"revision"`
	SessionID      string   `json:"session_id"`
	Label          string   `json:"label"`
	ActiveWindowID string   `json:"active_window_id"`
	Windows        []Window `json:"windows"`
}

// Window is one session window with its layered block tree.
type Window struct {
	WindowID       string  `json:"window_id"`
	Label          string  `json:"label"`
	FocusedBlockID string  `json:"focused_block_id"`
	Layers         []Layer `json:"layers"`
}

// Layer is a tiling layer inside a window.
type Layer struct {
	LayerID string    `json:"layer_id"`
	Kind    string    `json:"kind"`
	Bounds  []float64 `json:"bounds"`
	Blocks  []Block   `json:"blocks"`
}

// Block is one terminal block in the tree.
type Block struct {
	BlockID     string `json:"block_id"`
	Label       string `json:"label"`
	CreatorName string `json:"creator_name"`
	Flavor      string `json:"flavor"`
	HostID      string `json:"host_id"`
}

// Event is one server-pushed control event. Session and block events
// arrive wrapped (payload.type session_event|block_event|server_event);
// the driver decodes the wrappers, the client stays shape-agnostic.
type Event struct {
	Seq     int64           `json:"seq"`
	Payload json.RawMessage `json:"payload"`
}

// Conn is one persistent rex.control.v1 connection: the hello/welcome
// handshake done, requests correlated, events flowing. Safe for
// concurrent calls; the read loop owns everything inbound.
type Conn struct {
	socketPath string
	ws         *websocket.Conn
	writeMu    sync.Mutex

	mu      sync.Mutex
	pending map[string]chan pending
	nextID  atomic.Int64

	events chan Event

	doneOnce sync.Once
	done     chan struct{}
	cause    error

	Welcome Welcome
}

type pending struct {
	payload json.RawMessage
	err     *Error
}

// SocketPath resolves the rex personal-server socket: REX_SOCKET wins,
// then $XDG_RUNTIME_DIR (else /run/user/$UID), matching the probed
// listener unix:///$XDG_RUNTIME_DIR/rex/server.sock.
func SocketPath() string {
	if p := os.Getenv("REX_SOCKET"); p != "" {
		return p
	}
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(base, "rex", "server.sock")
}

// Dial opens a control connection over the unix socket at path and
// completes the hello/welcome handshake. The context bounds only the
// handshake; the connection lives until Close or socket loss.
func Dial(ctx context.Context, path, version string) (*Conn, error) {
	ws, _, err := dialWS(ctx, path, "/api/control", ControlSubprotocol)
	if err != nil {
		return nil, fmt.Errorf("rex: dial control: %w", err)
	}
	if ws.Subprotocol() != ControlSubprotocol {
		_ = ws.Close(websocket.StatusProtocolError, "wrong subprotocol")
		return nil, fmt.Errorf("rex: control subprotocol %q is required", ControlSubprotocol)
	}

	c := &Conn{
		socketPath: path,
		ws:         ws,
		pending:    make(map[string]chan pending),
		events:     make(chan Event, 128),
		done:       make(chan struct{}),
	}
	hello := map[string]any{
		"type":         "hello",
		"client":       ClientInfo{Kind: "app", Platform: runtime.GOOS, Name: "couch-pi", Version: version},
		"api_revision": APIRevision,
	}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	if err := c.writeText(dctx, hello); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "hello failed")
		return nil, fmt.Errorf("rex: control hello: %w", err)
	}
	_, data, err := c.readMessage(dctx)
	if err != nil {
		_ = ws.Close(websocket.StatusInternalError, "welcome failed")
		return nil, fmt.Errorf("rex: read welcome: %w", err)
	}
	var frame struct {
		Type     string `json:"type"`
		Protocol string `json:"protocol"`
		Limits   struct {
			MaxMessageBytes int `json:"max_message_bytes"`
		} `json:"limits"`
		Client struct {
			ID             string `json:"id"`
			ReconnectToken string `json:"reconnect_token"`
		} `json:"client"`
		APIRevision       int `json:"api_revision"`
		APIServerRevision int `json:"api_server_revision"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		_ = ws.Close(websocket.StatusInvalidFramePayloadData, "welcome decode")
		return nil, fmt.Errorf("rex: decode welcome: %w", err)
	}
	if frame.Type != "welcome" {
		_ = ws.Close(websocket.StatusInvalidFramePayloadData, "no welcome")
		return nil, fmt.Errorf("rex: expected welcome, got %q", frame.Type)
	}
	if frame.Limits.MaxMessageBytes > 16<<20 {
		ws.SetReadLimit(int64(frame.Limits.MaxMessageBytes))
	}
	c.Welcome = Welcome{
		Protocol:          frame.Protocol,
		MaxMessageBytes:   frame.Limits.MaxMessageBytes,
		ClientID:          frame.Client.ID,
		ReconnectToken:    frame.Client.ReconnectToken,
		APIRevision:       frame.APIRevision,
		APIServerRevision: frame.APIServerRevision,
	}
	go c.readLoop()
	return c, nil
}

// Events yields server-pushed events as they arrive. The channel never
// closes on its own; Done does.
func (c *Conn) Events() <-chan Event { return c.events }

// Done closes when the connection is dead (socket loss or read
// error). Cause names why, for the reconnect log.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Cause returns the error that ended the connection, if any.
func (c *Conn) Cause() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cause
}

// dialTarget exposes the dial target for data-stream connections.
func (c *Conn) dialTarget() string { return c.socketPath }

// Close ends the control connection with a normal close.
func (c *Conn) Close() {
	c.fail(nil)
	_ = c.ws.Close(websocket.StatusNormalClosure, "")
}

func (c *Conn) fail(cause error) {
	c.doneOnce.Do(func() {
		c.mu.Lock()
		c.cause = cause
		c.mu.Unlock()
		close(c.done)
	})
}

// Attach subscribes this connection to one session's events and
// unlocks its session-scoped calls (write, format, data.connect, ...).
func (c *Conn) Attach(ctx context.Context, sessionID string) (View, error) {
	var out struct {
		ClientID string `json:"client_id"`
		View     View   `json:"view"`
	}
	res, err := c.call(ctx, "session.attach", map[string]any{"session_id": sessionID})
	if err != nil {
		return out.View, err
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return out.View, fmt.Errorf("rex: decode session.attach: %w", err)
	}
	return out.View, nil
}

// AttachAll subscribes to events for every session at once. Session
// scoped CALLS still need Attach per session.
func (c *Conn) AttachAll(ctx context.Context, scope string) error {
	_, err := c.call(ctx, "session.attach_all", map[string]any{"event_scope": scope})
	return err
}

func (c *Conn) call(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	id := fmt.Sprintf("couch-pi-%d", c.nextID.Add(1))
	req := map[string]any{
		"type":    "request",
		"id":      id,
		"method":  method,
		"payload": payload,
	}
	ch := make(chan pending, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if err := c.writeText(ctx, req); err != nil {
		return nil, fmt.Errorf("rex: write %s: %w", method, err)
	}
	select {
	case p := <-ch:
		if p.err != nil {
			return nil, p.err
		}
		return p.payload, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("rex: %s: %w", method, ctx.Err())
	case <-c.done:
		if cause := c.Cause(); cause != nil {
			return nil, fmt.Errorf("rex: %s: connection lost: %w", method, cause)
		}
		return nil, fmt.Errorf("rex: %s: connection closed before reply", method)
	}
}

// Call issues one control request; tests and the driver both use it.
func (c *Conn) Call(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	return c.call(ctx, method, payload)
}

func (c *Conn) writeText(ctx context.Context, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.ws.Write(ctx, websocket.MessageText, data)
}

func (c *Conn) readMessage(ctx context.Context) (websocket.MessageType, []byte, error) {
	return c.ws.Read(ctx)
}

func (c *Conn) readLoop() {
	ctx := context.Background()
	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			c.fail(err)
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		c.handleText(data)
	}
}

func (c *Conn) handleText(data []byte) {
	var frame struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Seq     int64  `json:"seq"`
		Payload json.RawMessage
		Error   *Error `json:"error"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		return
	}
	switch frame.Type {
	case "response":
		c.mu.Lock()
		ch := c.pending[frame.ID]
		delete(c.pending, frame.ID)
		c.mu.Unlock()
		if ch == nil {
			return
		}
		ch <- pending{payload: frame.Payload, err: frame.Error}
	case "event":
		ev := Event{Seq: frame.Seq, Payload: frame.Payload}
		select {
		case c.events <- ev:
		case <-c.done:
		}
	case "client.perform":
		// The desktop apps answer these; Couch Pi performs no UI.
	case "welcome":
		// Handshake already consumed the first one.
	}
}

// dialWS opens one WebSocket over the unix socket with the requested
// subprotocol. The URL host is a placeholder; the transport dials unix.
func dialWS(ctx context.Context, socketPath, endpoint, subprotocol string) (*websocket.Conn, *http.Response, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	ws, resp, err := websocket.Dial(dctx, "http://rex"+endpoint, &websocket.DialOptions{
		HTTPClient:   &http.Client{Transport: transport},
		Subprotocols: []string{subprotocol},
	})
	if err != nil {
		return nil, resp, err
	}
	// Default 32 KiB truncates terminal format replies and GHOSTSNP frames.
	ws.SetReadLimit(16 << 20)
	return ws, resp, nil
}

// NotFound reports rex's method/resource miss so callers can treat
// vanished sessions like hc's not_found.
func NotFound(err error) bool {
	var re *Error
	return errors.As(err, &re) && (re.Code == "not_found" || strings.Contains(re.Message, "not found"))
}
