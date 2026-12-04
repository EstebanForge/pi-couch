package hc

import "github.com/EstebanForge/couch-pi/internal/driver"

// Agent is the driver-neutral shape the awaiting detector, the push
// watcher and the create flow consume (formerly herdr.Agent). Session
// carries the pi session file path once pi's bridge labels it.
type Agent = driver.Agent

// AgentSessionRef carries the pi session file path.
type AgentSessionRef = driver.AgentSessionRef

// DrivenInfo is what the phone shows about the agent driving a session.
type DrivenInfo = driver.DrivenInfo

// PaneRead is one pane text read: plain text plus the pane revision.
type PaneRead = driver.PaneRead

// ErrNotDriven means no live terminal currently runs that session file.
var ErrNotDriven = driver.ErrNotDriven
