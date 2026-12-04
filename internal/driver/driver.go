// Package driver defines the multiplexer seam consumed by the server
// (ADR-0014). Implementations live in internal/hc and internal/rex.
package driver

import (
	"context"
	"errors"
)

// Sentinel errors mapped by both drivers so the server handles failure
// modes uniformly without importing driver-specific error types.
var (
	ErrNotDriven        = errors.New("driver: no agent runs this session")
	ErrUnsynced         = errors.New("driver: session map not synced yet")
	ErrNoAutomaticInput = errors.New("driver: automatic input not supported")
	ErrNameTaken        = errors.New("driver: terminal name already taken")
	ErrTerminalFinished = errors.New("driver: terminal finished")
)

// Agent is the driver-neutral shape consumed by the awaiting detector
// and create flow. Session carries the pi session file path once the
// bridge labels it.
type Agent struct {
	Name          string
	AgentStatus   string
	PaneID        string
	WorkspaceID   string
	TerminalTitle string
	Session       *AgentSessionRef
}

// AgentSessionRef carries the pi session file path.
type AgentSessionRef struct {
	Kind  string
	Value string
}

// DrivenInfo is what the phone shows about the agent driving a session.
type DrivenInfo struct {
	Status string `json:"status"`
	Title  string `json:"title,omitempty"`
	Label  string `json:"label,omitempty"`
}

// PaneRead is one pane text read: plain text plus the pane revision.
type PaneRead struct {
	PaneID    string `json:"pane_id"`
	Source    string `json:"source"`
	Format    string `json:"format"`
	Text      string `json:"text"`
	Revision  int64  `json:"revision"`
	Truncated bool   `json:"truncated"`
}

// Terminal identifies a spawned terminal by its driver-specific address.
type Terminal struct {
	Address string
}

// Space is one herdr-app workspace entry; empty under rex.
type Space struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Folder    string `json:"folder"`
	PinFolder string `json:"-"`
	FirstTab  string `json:"-"`
}

// Dir is the folder this space owns: the pin folder when present, else
// the folder field.
func (s Space) Dir() string {
	if s.PinFolder != "" {
		return s.PinFolder
	}
	return s.Folder
}

// TerminalStream is an open live terminal byte stream for SSE relay.
type TerminalStream interface {
	Cols() int
	Rows() int
	Frames() <-chan []byte
	Close() error
}

// Driver is the minimal multiplexer interface the server consumes.
type Driver interface {
	Run(ctx context.Context)
	Badges(ctx context.Context) map[string]string
	DriveStatus(ctx context.Context) (map[string]string, map[string]DrivenInfo)
	TargetForPath(ctx context.Context, path string) (string, error)
	Agents(ctx context.Context) ([]Agent, error)
	PaneRead(ctx context.Context, addr, source string, lines int) (PaneRead, error)
	ReadScreen(ctx context.Context, addr string, lines int) (string, error)
	PressKeys(ctx context.Context, addr string, keys []string) error
	TypeText(ctx context.Context, addr, text string) error
	Write(ctx context.Context, addr string, data []byte) error
	Prompt(ctx context.Context, addr, text string) error
	Stop(ctx context.Context, addr string) error
	Spawn(ctx context.Context, dir, name string, argv []string, labels map[string]string) (Terminal, error)
	SessionLabel(addr string) (string, bool)
	Spaces(ctx context.Context) ([]Space, error)
	Discard(ctx context.Context, addr string) error
	Close(ctx context.Context, addr string) error
	Attach(ctx context.Context, addr string, cols, rows int) (TerminalStream, error)
}
