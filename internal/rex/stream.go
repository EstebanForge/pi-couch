package rex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
)

// rex.data.terminal.v1 is all-binary after the HTTP upgrade: a 17-byte
// HELLO, a 32-byte WELCOME or 2-byte REJECT, then raw PTY frames. The
// framing below was verified live (docs/rex-findings.md) and matches
// the public rex-client crate.
const (
	frameTagHello   = 0x01
	frameTagResume  = 0x02
	frameTagWelcome = 0x81
	frameTagReject  = 0x82

	welcomeFrameLen = 32
)

var rejectReason = map[byte]string{
	0x01: "invalid or expired ticket",
	0x02: "duplicate stream",
	0x03: "stream unavailable or resume count too low",
	0x04: "limit exceeded",
	0x05: "malformed hello or resume count too high",
	0x06: "server error",
	0x07: "subprotocol mismatch",
}

// rex1Prefix marks an in-band control sequence: ESC _ rex1;<nonce>;{json} ESC \.
var rex1Prefix = []byte("\x1b_rex1;")

// IsRex1Control reports whether a data frame is an in-band rex1
// control sequence rather than terminal output. xterm.js ignores APC
// frames silently, but Couch Pi filters them before the pane anyway.
func IsRex1Control(frame []byte) bool {
	return bytes.HasPrefix(frame, rex1Prefix)
}

// DataStream is one open terminal stream: raw VT frames flowing, a
// resume token for reconnects, and a running byte count.
type DataStream struct {
	ws        *websocket.Conn
	frames    chan []byte
	closeOnce sync.Once
	failOnce  sync.Once
	done      chan struct{}
	causeMu   sync.Mutex
	cause     error

	mu            sync.Mutex
	token         [16]byte
	ttlMs         uint32
	bytesReceived atomic.Int64
}

// Frames yields raw terminal data frames (VT output, the GHOSTSNP
// snapshot on first connect, in-band rex1 control frames). The channel
// never closes on its own; Done does.
func (s *DataStream) Frames() <-chan []byte { return s.frames }

// Done closes when the stream is dead (socket loss or read error).
func (s *DataStream) Done() <-chan struct{} { return s.done }

// Cause returns the error that ended the stream, if any.
func (s *DataStream) Cause() error {
	s.causeMu.Lock()
	defer s.causeMu.Unlock()
	return s.cause
}

// BytesReceived is the running total of delivered bytes, the resume
// offset for a reconnect.
func (s *DataStream) BytesReceived() int64 { return s.bytesReceived.Load() }

// ResumeToken copies the server-issued resume token.
func (s *DataStream) ResumeToken() [16]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

// ResumeTTL is how long the server holds the backlog after a drop.
func (s *DataStream) ResumeTTL() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ttlMs
}

// Close ends the stream with a normal close.
func (s *DataStream) Close() {
	s.closeOnce.Do(func() {
		s.fail(nil)
		_ = s.ws.Close(websocket.StatusNormalClosure, "")
	})
}

func (s *DataStream) fail(cause error) {
	s.failOnce.Do(func() {
		s.causeMu.Lock()
		s.cause = cause
		s.causeMu.Unlock()
		close(s.done)
	})
}

// ConnectTerminal fetches a ticket over the control connection and
// completes the binary HELLO/WELCOME handshake for the block's
// terminal stream. The context bounds the whole handshake.
func ConnectTerminal(ctx context.Context, ctrl *Conn, sessionID, blockID string) (*DataStream, error) {
	res, err := ctrl.call(ctx, "data.connect", map[string]any{
		"session_id":  sessionID,
		"block_id":    blockID,
		"data_ref_id": "terminal",
		"subprotocol": DataSubprotocol,
	})
	if err != nil {
		return nil, fmt.Errorf("rex: data.connect: %w", err)
	}
	var grant struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(res, &grant); err != nil {
		return nil, fmt.Errorf("rex: decode data.connect: %w", err)
	}
	ticket, err := base64.RawURLEncoding.DecodeString(grant.Ticket)
	if err != nil || len(ticket) == 0 {
		return nil, errors.New("rex: invalid data ticket")
	}
	ws, _, err := dialWS(ctx, ctrl.dialTarget(), "/api/data", DataSubprotocol)
	if err != nil {
		return nil, fmt.Errorf("rex: dial data: %w", err)
	}
	if ws.Subprotocol() != DataSubprotocol {
		_ = ws.Close(websocket.StatusProtocolError, "wrong subprotocol")
		return nil, fmt.Errorf("rex: data subprotocol %q is required", DataSubprotocol)
	}
	hello := append([]byte{frameTagHello}, ticket...)
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	if err := ws.Write(dctx, websocket.MessageBinary, hello); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "hello failed")
		return nil, fmt.Errorf("rex: data hello: %w", err)
	}
	s := &DataStream{ws: ws, frames: make(chan []byte, 128), done: make(chan struct{})}
	if err := s.handshake(dctx); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "handshake failed")
		return nil, err
	}
	go s.readLoop()
	return s, nil
}

// ResumeTerminal reopens a stream from bytesReceived using the resume
// token a previous WELCOME carried; the server replays the backlog.
func ResumeTerminal(ctx context.Context, socketPath string, token [16]byte, bytesReceived int64) (*DataStream, error) {
	ws, _, err := dialWS(ctx, socketPath, "/api/data", DataSubprotocol)
	if err != nil {
		return nil, fmt.Errorf("rex: dial data: %w", err)
	}
	if ws.Subprotocol() != DataSubprotocol {
		_ = ws.Close(websocket.StatusProtocolError, "wrong subprotocol")
		return nil, fmt.Errorf("rex: data subprotocol %q is required", DataSubprotocol)
	}
	resume := make([]byte, 25)
	resume[0] = frameTagResume
	copy(resume[1:17], token[:])
	binary.LittleEndian.PutUint64(resume[17:25], uint64(bytesReceived))
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	if err := ws.Write(dctx, websocket.MessageBinary, resume); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "resume failed")
		return nil, fmt.Errorf("rex: data resume: %w", err)
	}
	s := &DataStream{ws: ws, frames: make(chan []byte, 128), done: make(chan struct{})}
	s.token = token
	s.bytesReceived.Store(bytesReceived)
	if err := s.handshake(dctx); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "handshake failed")
		return nil, err
	}
	go s.readLoop()
	return s, nil
}

// handshake reads the server's first message: a 32-byte WELCOME or a
// 2-byte REJECT.
func (s *DataStream) handshake(ctx context.Context) error {
	typ, data, err := s.ws.Read(ctx)
	if err != nil {
		return fmt.Errorf("rex: read stream welcome: %w", err)
	}
	if typ != websocket.MessageBinary {
		return fmt.Errorf("rex: text message in data handshake")
	}
	if len(data) >= 2 && data[0] == frameTagReject {
		reason, ok := rejectReason[data[1]]
		if !ok {
			reason = fmt.Sprintf("unknown reason 0x%02x", data[1])
		}
		return fmt.Errorf("rex: data handshake rejected: %s", reason)
	}
	if len(data) < welcomeFrameLen || data[0] != frameTagWelcome {
		return fmt.Errorf("rex: malformed stream welcome (%d bytes)", len(data))
	}
	copy(s.token[:], data[1:17])
	s.ttlMs = binary.LittleEndian.Uint32(data[20:24])
	return nil
}

func (s *DataStream) readLoop() {
	ctx := context.Background()
	for {
		typ, data, err := s.ws.Read(ctx)
		if err != nil {
			s.fail(err)
			return
		}
		if typ != websocket.MessageBinary {
			continue
		}
		s.bytesReceived.Add(int64(len(data)))
		select {
		case s.frames <- data:
		case <-s.done:
			return
		}
	}
}
