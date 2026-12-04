package rex

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeRex is a minimal rex personal server: a unix http server with a
// /api/control WebSocket (rex.control.v1) and a /api/data WebSocket
// (rex.data.terminal.v1), recording every request.
type fakeRex struct {
	t   *testing.T
	ln  net.Listener
	srv *http.Server

	// strictSubprotocol mirrors the real server: when false the data
	// or control endpoint accepts with no subprotocol, so clients can
	// test their own rejection path.
	strictControl, strictData bool
	// rejectData makes /api/data answer the handshake with a REJECT.
	rejectData bool

	handler func(method string, payload json.RawMessage) (any, *Error)

	mu        sync.Mutex
	requests  []fakeRequest
	controlWS *websocket.Conn
	dataWS    *websocket.Conn
	dataHello []byte
}

type fakeRequest struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Method  string          `json:"method"`
	Payload json.RawMessage `json:"payload"`
}

func startFakeRex(t *testing.T, handler func(string, json.RawMessage) (any, *Error)) *fakeRex {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "rex.sock"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRex{t: t, ln: ln, handler: handler, strictControl: true, strictData: true}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/control", f.serveControl)
	mux.HandleFunc("/api/data", f.serveData)
	f.srv = &http.Server{Handler: mux}
	go func() { _ = f.srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = f.srv.Close()
		_ = ln.Close()
	})
	return f
}

func (f *fakeRex) socket() string { return f.ln.Addr().String() }

func (f *fakeRex) recorded() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

func (f *fakeRex) record(r fakeRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
}

func (f *fakeRex) pushEvent(t *testing.T, payload string) {
	t.Helper()
	f.mu.Lock()
	ws := f.controlWS
	f.mu.Unlock()
	if ws == nil {
		t.Fatal("no control connection to push to")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	msg, err := json.Marshal(map[string]any{
		"type":    "event",
		"seq":     time.Now().UnixNano(),
		"payload": json.RawMessage(payload),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Write(ctx, websocket.MessageText, msg); err != nil {
		t.Fatalf("push event: %v", err)
	}
}

func (f *fakeRex) pushFrame(t *testing.T, frame []byte) {
	t.Helper()
	f.mu.Lock()
	ws := f.dataWS
	f.mu.Unlock()
	if ws == nil {
		t.Fatal("no data connection to push to")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageBinary, frame); err != nil {
		t.Fatalf("push frame: %v", err)
	}
}

func (f *fakeRex) helloFrame() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dataHello
}

func (f *fakeRex) serveControl(w http.ResponseWriter, r *http.Request) {
	opts := &websocket.AcceptOptions{}
	if f.strictControl {
		opts.Subprotocols = []string{ControlSubprotocol}
	}
	ws, err := websocket.Accept(w, r, opts)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx := r.Context()

	_, data, err := ws.Read(ctx)
	if err != nil {
		return
	}
	var hello fakeRequest
	if json.Unmarshal(data, &hello) != nil || hello.Type != "hello" {
		return
	}
	welcome := map[string]any{
		"type":                "welcome",
		"protocol":            ControlSubprotocol,
		"limits":              map[string]any{"max_message_bytes": 1048576},
		"client":              map[string]any{"id": "client:fake", "reconnect_token": "tok"},
		"api_revision":        31,
		"api_server_revision": 31,
	}
	wel, _ := json.Marshal(welcome)
	if err := ws.Write(ctx, websocket.MessageText, wel); err != nil {
		return
	}
	f.mu.Lock()
	f.controlWS = ws
	f.mu.Unlock()

	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg fakeRequest
		if json.Unmarshal(data, &msg) != nil || msg.Type != "request" {
			continue
		}
		f.record(msg)
		var res any
		var rerr *Error
		if f.handler != nil {
			res, rerr = f.handler(msg.Method, msg.Payload)
		} else {
			res = map[string]any{}
		}
		resp := map[string]any{"type": "response", "id": msg.ID, "seq": 1}
		if rerr != nil {
			resp["error"] = rerr
		} else {
			resp["payload"] = res
		}
		out, _ := json.Marshal(resp)
		if err := ws.Write(ctx, websocket.MessageText, out); err != nil {
			return
		}
	}
}

func fakeTicket() string {
	return "MDEyMzQ1Njc4OWFiY2RlZg" // base64url("0123456789abcdef"), 16 bytes
}

func fakeWelcome() []byte {
	w := make([]byte, 32)
	w[0] = frameTagWelcome
	copy(w[1:17], []byte("0123456789abcdef"))
	binary.LittleEndian.PutUint32(w[20:24], 60000)
	binary.LittleEndian.PutUint64(w[24:32], 42)
	return w
}

func (f *fakeRex) serveData(w http.ResponseWriter, r *http.Request) {
	opts := &websocket.AcceptOptions{}
	if f.strictData {
		opts.Subprotocols = []string{DataSubprotocol}
	}
	ws, err := websocket.Accept(w, r, opts)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx := r.Context()

	typ, data, err := ws.Read(ctx)
	if err != nil {
		return
	}
	if typ != websocket.MessageBinary {
		return
	}
	f.mu.Lock()
	f.dataWS = ws
	f.dataHello = append([]byte(nil), data...)
	f.mu.Unlock()
	if f.rejectData || len(data) == 0 || (data[0] != frameTagHello && data[0] != frameTagResume) {
		reject := []byte{frameTagReject, 0x05}
		_ = ws.Write(ctx, websocket.MessageBinary, reject)
		return
	}
	if err := ws.Write(ctx, websocket.MessageBinary, fakeWelcome()); err != nil {
		return
	}
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			return
		}
	}
}

func dialFake(t *testing.T, f *fakeRex) *Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, f.socket(), "test")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

func waitFor[T any](t *testing.T, get func() T, ok func(T) bool) T {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := get()
		if ok(v) {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
	var zero T
	return zero
}
