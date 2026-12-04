package rex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDialHandshakeAndCall(t *testing.T) {
	f := startFakeRex(t, func(method string, payload json.RawMessage) (any, *Error) {
		if method == "session.list" {
			return map[string]any{"sessions": []map[string]string{
				{"session_id": "session:1", "label": "lagoon"},
			}}, nil
		}
		return nil, &Error{Code: "method_not_found", Message: "unknown method", Status: 404}
	})
	c := dialFake(t, f)

	if c.Welcome.Protocol != ControlSubprotocol || c.Welcome.ClientID != "client:fake" {
		t.Fatalf("welcome not decoded: %+v", c.Welcome)
	}
	res, err := c.Call(context.Background(), "session.list", map[string]any{})
	if err != nil {
		t.Fatalf("session.list: %v", err)
	}
	var out struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].SessionID != "session:1" {
		t.Fatalf("unexpected sessions: %+v", out.Sessions)
	}

	reqs := f.recorded()
	if len(reqs) != 1 || reqs[0].Method != "session.list" {
		t.Fatalf("requests recorded: %+v", reqs)
	}
}

func TestCallErrorCarriesCode(t *testing.T) {
	f := startFakeRex(t, func(_ string, _ json.RawMessage) (any, *Error) {
		return nil, &Error{Code: "conflict", Message: "stream is not attached to session x", Status: 409}
	})
	c := dialFake(t, f)
	_, err := c.Call(context.Background(), "session.attach", map[string]any{"session_id": "session:1"})
	var rexErr *Error
	if !errors.As(err, &rexErr) || rexErr.Code != "conflict" {
		t.Fatalf("want rex conflict error, got %v", err)
	}
	if !strings.Contains(err.Error(), "rex:") {
		t.Fatalf("error should carry the rex prefix: %v", err)
	}
}

func TestConcurrentCallsCorrelate(t *testing.T) {
	f := startFakeRex(t, func(method string, _ json.RawMessage) (any, *Error) {
		// Slow both answers slightly so replies can pass each other.
		time.Sleep(20 * time.Millisecond)
		return map[string]any{"method": method}, nil
	})
	c := dialFake(t, f)

	errs := make(chan error, 2)
	for _, method := range []string{"alpha", "beta"} {
		go func(m string) {
			res, err := c.Call(context.Background(), m, map[string]any{})
			if err != nil {
				errs <- err
				return
			}
			var out struct {
				Method string `json:"method"`
			}
			if json.Unmarshal(res, &out) != nil || out.Method != m {
				errs <- errors.New("answer crossed: got " + out.Method + " want " + m)
				return
			}
			errs <- nil
		}(method)
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestEventsFlow(t *testing.T) {
	f := startFakeRex(t, nil)
	c := dialFake(t, f)

	// The fake stores the control conn when the first request lands;
	// nudge it with one call first.
	if _, err := c.Call(context.Background(), "session.attach_all", map[string]any{"event_scope": "all"}); err != nil {
		t.Fatal(err)
	}
	f.pushEvent(t, `{"type":"server_event","payload":{"type":"session_created","payload":{"session_id":"session:9"}}}`)

	deadline := time.Now().Add(3 * time.Second)
	for {
		select {
		case ev := <-c.Events():
			var wrap struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(ev.Payload, &wrap) != nil {
				t.Fatalf("undecodable event: %s", ev.Payload)
			}
			if wrap.Type != "server_event" {
				t.Fatalf("unexpected event type %q", wrap.Type)
			}
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("event never arrived")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDialRejectsWrongSubprotocol(t *testing.T) {
	f := startFakeRex(t, nil)
	f.strictControl = false
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Dial(ctx, f.socket(), "test"); err == nil {
		t.Fatal("dial should fail when the server negotiates no subprotocol")
	}
}

func TestConnectTerminalAndFrames(t *testing.T) {
	f := startFakeRex(t, func(method string, _ json.RawMessage) (any, *Error) {
		if method == "data.connect" {
			return map[string]any{"ticket": fakeTicket(), "expires_in_ms": 60000}, nil
		}
		return map[string]any{}, nil
	})
	c := dialFake(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := ConnectTerminal(ctx, c, "session:1", "block:1")
	if err != nil {
		t.Fatalf("connect terminal: %v", err)
	}
	defer s.Close()

	// HELLO was the ticket bytes after the tag.
	wantTicket, _ := base64.RawURLEncoding.DecodeString(fakeTicket())
	hello := f.helloFrame()
	if len(hello) != 1+len(wantTicket) || hello[0] != frameTagHello {
		t.Fatalf("bad hello frame: %x", hello)
	}
	for i, b := range wantTicket {
		if hello[1+i] != b {
			t.Fatalf("hello ticket mismatch at %d: %x", i, hello)
		}
	}
	if s.ResumeTTL() != 60000 {
		t.Fatalf("resume ttl: %d", s.ResumeTTL())
	}

	f.pushFrame(t, []byte("STREAMTEST\r\n"))
	frame := waitFor(t, func() []byte {
		select {
		case f := <-s.Frames():
			return f
		default:
			return nil
		}
	}, func(f []byte) bool { return f != nil })
	if string(frame) != "STREAMTEST\r\n" {
		t.Fatalf("frame: %q", frame)
	}
	if s.BytesReceived() != int64(len(frame)) {
		t.Fatalf("bytes received: %d", s.BytesReceived())
	}

	if !IsRex1Control([]byte("\x1b_rex1;42;{}\x1b\\")) {
		t.Fatal("rex1 control frame not detected")
	}
	if IsRex1Control(frame) {
		t.Fatal("terminal output flagged as control")
	}
}

func TestConnectTerminalReject(t *testing.T) {
	f := startFakeRex(t, func(method string, _ json.RawMessage) (any, *Error) {
		return map[string]any{"ticket": fakeTicket(), "expires_in_ms": 60000}, nil
	})
	f.rejectData = true
	c := dialFake(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := ConnectTerminal(ctx, c, "session:1", "block:1")
	if err == nil || !strings.Contains(err.Error(), "malformed hello") {
		t.Fatalf("want reject reason 0x05 named, got %v", err)
	}
}

func TestResumeTerminal(t *testing.T) {
	f := startFakeRex(t, func(method string, _ json.RawMessage) (any, *Error) {
		return map[string]any{"ticket": fakeTicket(), "expires_in_ms": 60000}, nil
	})
	c := dialFake(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := ConnectTerminal(ctx, c, "session:1", "block:1")
	if err != nil {
		t.Fatal(err)
	}
	token := first.ResumeToken()
	first.Close()

	var resumedHello []byte
	f.mu.Lock()
	f.dataHello = nil
	f.mu.Unlock()

	s, err := ResumeTerminal(ctx, f.socket(), token, 4096)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer s.Close()

	if s.BytesReceived() != 4096 {
		t.Fatalf("resume count: %d", s.BytesReceived())
	}
	if s.ResumeToken() != token {
		t.Fatal("resume token changed")
	}
	_ = resumedHello
}

func TestSocketPath(t *testing.T) {
	t.Setenv("REX_SOCKET", "/tmp/custom.sock")
	if got := SocketPath(); got != "/tmp/custom.sock" {
		t.Fatalf("REX_SOCKET override: %q", got)
	}
	t.Setenv("REX_SOCKET", "")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if got := SocketPath(); got != "/run/user/1000/rex/server.sock" {
		t.Fatalf("default path: %q", got)
	}
}

func TestLargeControlAndDataFrames(t *testing.T) {
	bigText := strings.Repeat("x", 64*1024)
	f := startFakeRex(t, func(method string, _ json.RawMessage) (any, *Error) {
		if method == "data.connect" {
			return map[string]any{"ticket": fakeTicket(), "expires_in_ms": 60000}, nil
		}
		return map[string]any{"content": bigText}, nil
	})
	c := dialFake(t, f)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := c.Call(ctx, "block.method", map[string]any{"method": "format"})
	if err != nil {
		t.Fatalf("large control call: %v", err)
	}
	if !strings.Contains(string(raw), bigText) {
		t.Fatal("large control payload truncated")
	}

	s, err := ConnectTerminal(ctx, c, "session:1", "block:1")
	if err != nil {
		t.Fatalf("connect terminal: %v", err)
	}
	defer s.Close()

	bigFrame := []byte(strings.Repeat("y", 64*1024))
	f.pushFrame(t, bigFrame)
	got := waitFor(t, func() []byte {
		select {
		case frame := <-s.Frames():
			return frame
		default:
			return nil
		}
	}, func(b []byte) bool { return b != nil })
	if len(got) != len(bigFrame) {
		t.Fatalf("large data frame len: got %d, want %d", len(got), len(bigFrame))
	}
}
