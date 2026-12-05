package rex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func startDriverTest(t *testing.T, handler func(string, json.RawMessage) (any, *Error)) (*fakeRex, *Driver) {
	t.Helper()
	f := startFakeRex(t, handler)
	d := NewDriver(f.socket(), "test")
	d.SetRetryForTest(10 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go d.Run(ctx)

	waitFor(t, func() bool {
		_, err := d.TargetForPath(context.Background(), "/nonexistent")
		return !errors.Is(err, ErrUnsynced)
	}, func(b bool) bool { return b })

	return f, d
}

func TestDriverSeedAndEvents(t *testing.T) {
	var mu sync.Mutex
	screen := "line1\nline2\n"
	statusState := "idle"

	f, d := startDriverTest(t, func(method string, payload json.RawMessage) (any, *Error) {
		switch method {
		case "session.attach_all":
			return map[string]any{}, nil
		case "session.list":
			return map[string]any{
				"sessions": []map[string]any{{"session_id": "session:1", "label": "main"}},
			}, nil
		case "session.attach":
			return map[string]any{
				"client_id": "client:fake",
				"view": map[string]any{
					"revision":   1,
					"session_id": "session:1",
					"label":      "main",
					"windows": []map[string]any{{
						"window_id": "win:1",
						"layers": []map[string]any{{
							"layer_id": "lay:1",
							"blocks": []map[string]any{{
								"block_id":     "block:1",
								"label":        "pi.session=/s/one.jsonl",
								"creator_name": "com.superlogical.terminal",
								"flavor":       "com.superlogical.terminal.shell",
							}},
						}},
					}},
				},
			}, nil
		case "block.method":
			var req struct {
				Method string          `json:"method"`
				Args   json.RawMessage `json:"args"`
			}
			_ = json.Unmarshal(payload, &req)
			switch req.Method {
			case "program_status":
				mu.Lock()
				st := statusState
				mu.Unlock()
				return map[string]any{"records": []map[string]any{{"state": st, "title": "pi"}}}, nil
			case "title":
				return map[string]any{"title": "pi - one"}, nil
			case "format":
				mu.Lock()
				txt := screen
				mu.Unlock()
				return map[string]any{"content": txt}, nil
			case "write":
				return map[string]any{"bytes_written": 1}, nil
			}
		}
		return map[string]any{}, nil
	})

	addr, err := d.TargetForPath(context.Background(), "/s/one.jsonl")
	if err != nil || addr != "session:1/block:1" {
		t.Fatalf("target: %q err=%v", addr, err)
	}
	if _, err := d.TargetForPath(context.Background(), "/s/missing.jsonl"); !errors.Is(err, ErrNotDriven) {
		t.Fatalf("want ErrNotDriven, got %v", err)
	}

	badges, driven := d.DriveStatus(context.Background())
	if badges["/s/one.jsonl"] != "idle" || driven["/s/one.jsonl"].Title != "pi - one" {
		t.Fatalf("drive status: badges=%v driven=%v", badges, driven)
	}

	agents, err := d.Agents(context.Background())
	if err != nil || len(agents) != 1 || agents[0].PaneID != "session:1/block:1" || agents[0].AgentStatus != "idle" {
		t.Fatalf("agents: %+v err=%v", agents, err)
	}

	// Live status + title events update the in-memory view.
	f.pushEvent(t, `{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":"block:1","name":"program_status_changed","payload":{"state":"working"}}}}}`)
	f.pushEvent(t, `{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":"block:1","name":"title_changed","payload":{"title":"pi - working"}}}}}`)

	waitFor(t, func() string {
		return d.Badges(context.Background())["/s/one.jsonl"]
	}, func(s string) bool { return s == "working" })

	if got := d.Driven(context.Background())["/s/one.jsonl"].Title; got != "pi - working" {
		t.Fatalf("title after event: %q", got)
	}

	// Block close drops the session from driven.
	f.pushEvent(t, `{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_closed","payload":{"block_id":"block:1"}}}}`)
	waitFor(t, func() error {
		_, err := d.TargetForPath(context.Background(), "/s/one.jsonl")
		return err
	}, func(err error) bool { return errors.Is(err, ErrNotDriven) })
}

func TestDriverVerbsAndPromptNudge(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	screen := "hello world\n"

	_, d := startDriverTest(t, func(method string, payload json.RawMessage) (any, *Error) {
		switch method {
		case "session.attach_all":
			return map[string]any{}, nil
		case "session.list":
			return map[string]any{"sessions": []map[string]any{{"session_id": "session:1"}}}, nil
		case "session.attach":
			return map[string]any{
				"client_id": "client:fake",
				"view": map[string]any{
					"session_id": "session:1",
					"windows": []map[string]any{{
						"window_id": "win:1",
						"layers": []map[string]any{{
							"layer_id": "lay:1",
							"blocks": []map[string]any{{
								"block_id":     "block:1",
								"label":        "pi.session=/s/p.jsonl",
								"creator_name": "com.superlogical.terminal",
							}},
						}},
					}},
				},
			}, nil
		case "block.method":
			var req struct {
				Method string `json:"method"`
				Args   struct {
					Data string `json:"data"`
				} `json:"args"`
			}
			_ = json.Unmarshal(payload, &req)
			switch req.Method {
			case "program_status":
				return map[string]any{"records": []map[string]any{{"state": "idle"}}}, nil
			case "title":
				return map[string]any{"title": "pi"}, nil
			case "format":
				mu.Lock()
				txt := screen
				mu.Unlock()
				return map[string]any{"content": txt}, nil
			case "write":
				mu.Lock()
				writes = append(writes, req.Args.Data)
				mu.Unlock()
				return map[string]any{"bytes_written": len(req.Args.Data)}, nil
			}
		}
		return map[string]any{}, nil
	})

	ctx := context.Background()
	addr := "session:1/block:1"

	pr, err := d.PaneRead(ctx, addr, "detection", 30)
	if err != nil || !strings.Contains(pr.Text, "hello world") {
		t.Fatalf("pane read: %+v err=%v", pr, err)
	}
	vt, err := d.FormatVT(ctx, addr)
	if err != nil || vt != "hello world\n" {
		t.Fatalf("format vt: %q err=%v", vt, err)
	}
	if err := d.Stop(ctx, addr); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := d.PressKeys(ctx, addr, []string{"bogus"}); err == nil {
		t.Fatal("expected error for unsupported key")
	}

	// Simulate draft still visible on screen so Prompt nudges Enter.
	mu.Lock()
	screen = "> fix the bug\n"
	writes = nil
	mu.Unlock()

	if err := d.Prompt(ctx, addr, "fix the bug"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	mu.Lock()
	gotWrites := append([]string(nil), writes...)
	mu.Unlock()
	if len(gotWrites) != 2 || gotWrites[0] != "fix the bug\r" || gotWrites[1] != "\r" {
		t.Fatalf("expected prompt + enter nudge, got %q", gotWrites)
	}
}

func TestDriverSpawnAndClose(t *testing.T) {
	var mu sync.Mutex
	var closedBlocks []string
	var destroyed []string
	var setLabels []string

	var f *fakeRex
	f, d := startDriverTest(t, func(method string, payload json.RawMessage) (any, *Error) {
		switch method {
		case "session.attach_all", "session.list":
			return map[string]any{"sessions": []any{}}, nil
		case "session.create":
			return map[string]any{
				"session_id": "session:new",
				"initial_windows": []map[string]any{{
					"window_id": "win:new",
					"block_ids": []string{"block:new"},
				}},
			}, nil
		case "session.attach":
			return map[string]any{
				"client_id": "client:fake",
				"view": map[string]any{
					"session_id": "session:new",
					"windows": []map[string]any{{
						"window_id": "win:new",
						"layers": []map[string]any{{
							"layer_id": "lay:new",
							"blocks": []map[string]any{{
								"block_id":     "block:new",
								"creator_name": "com.superlogical.terminal",
							}},
						}},
					}},
				},
			}, nil
		case "session.set_block_label":
			var p struct {
				Label string `json:"label"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			setLabels = append(setLabels, p.Label)
			mu.Unlock()
			return map[string]any{"revision": 2}, nil
		case "block.close":
			var p struct {
				BlockID string `json:"block_id"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			closedBlocks = append(closedBlocks, p.BlockID)
			mu.Unlock()
			return map[string]any{}, nil
		case "session.destroy":
			var p struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			destroyed = append(destroyed, p.SessionID)
			mu.Unlock()
			return map[string]any{}, nil
		case "block.method":
			var req struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(payload, &req)
			if req.Method == "program_status" {
				return map[string]any{"records": []any{}}, nil
			}
			return map[string]any{}, nil
		}
		return map[string]any{}, nil
	})

	// Push reported status shortly after Spawn starts.
	go func() {
		time.Sleep(50 * time.Millisecond)
		f.pushEvent(t, `{"type":"session_event","payload":{"session_id":"session:new","event":{"type":"block_event","payload":{"block_id":"block:new","name":"program_status_changed","payload":{"state":"idle"}}}}}`)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	term, err := d.Spawn(ctx, "/tmp", "test-agent", []string{"--continue"}, map[string]string{"pi.session": "/s/new.jsonl"})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if term.Address != "session:new/block:new" {
		t.Fatalf("spawn addr: %q", term.Address)
	}
	if p, ok := d.SessionLabel(term.Address); !ok || p != "/s/new.jsonl" {
		t.Fatalf("session label: %q ok=%v", p, ok)
	}
	mu.Lock()
	lbls := append([]string(nil), setLabels...)
	mu.Unlock()
	if len(lbls) != 1 || lbls[0] != "pi.session=/s/new.jsonl" {
		t.Fatalf("set_block_label calls: %v", lbls)
	}

	// Close sends ctrl+d then escalates to block.close since fake never drops.
	if err := d.Close(ctx, term.Address); err != nil {
		t.Fatalf("close: %v", err)
	}
	mu.Lock()
	cb := append([]string(nil), closedBlocks...)
	mu.Unlock()
	if len(cb) != 1 || cb[0] != "block:new" {
		t.Fatalf("expected block.close escalation, got %v", cb)
	}
	_ = destroyed
}

func TestDriverLongSessionPathUsesFileLabel(t *testing.T) {
	sessionsRoot := t.TempDir()
	projDir := filepath.Join(sessionsRoot, "--home-esteban-Dev-EstebanForge-pi-couch-very-long-workspace-name--")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := "2026-12-04T21-06-24-507Z_01a242e1-327a-7605-afdf-407a119bebf3.jsonl"
	fullPath := filepath.Join(projDir, base)
	if err := os.WriteFile(fullPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if len("pi.session="+fullPath) <= 128 {
		t.Fatalf("test path not > 128 chars: %d", len("pi.session="+fullPath))
	}

	var mu sync.Mutex
	var setLabels []string
	f, d := startDriverTest(t, func(method string, payload json.RawMessage) (any, *Error) {
		switch method {
		case "session.list":
			return map[string]any{"sessions": []any{map[string]any{"session_id": "session:1", "label": "work"}}}, nil
		case "session.attach":
			var p struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(payload, &p)
			if p.SessionID == "session:new" {
				return map[string]any{"client_id": "c1", "view": map[string]any{
					"revision": 1, "session_id": "session:new", "label": "new",
					"windows": []any{map[string]any{
						"window_id": "wnew", "layers": []any{map[string]any{
							"layer_id": "lnew", "blocks": []any{map[string]any{
								"block_id": "block:new", "label": "shell", "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell",
							}},
						}},
					}},
				}}, nil
			}
			return map[string]any{"client_id": "c1", "view": map[string]any{
				"revision": 1, "session_id": "session:1", "label": "work",
				"windows": []any{map[string]any{
					"window_id": "w1", "layers": []any{map[string]any{
						"layer_id": "l1", "blocks": []any{map[string]any{
							"block_id": "block:1", "label": "pi.file=" + base, "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell",
						}},
					}},
				}},
			}}, nil
		case "session.create":
			return map[string]any{
				"session_id":      "session:new",
				"initial_windows": []any{map[string]any{"window_id": "wnew", "block_ids": []string{"block:new"}, "revision": 1}},
			}, nil
		case "session.set_block_label":
			var p struct {
				Label string `json:"label"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			setLabels = append(setLabels, p.Label)
			mu.Unlock()
			return map[string]any{"revision": 2}, nil
		case "block.method":
			var p struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(payload, &p)
			if p.Method == "program_status" {
				return map[string]any{"records": []any{map[string]any{"state": "working"}}}, nil
			}
			if p.Method == "title" {
				return map[string]any{"title": "Pi Agent"}, nil
			}
		}
		return map[string]any{}, nil
	})
	d.SessionsRoot = sessionsRoot

	addr, err := d.TargetForPath(context.Background(), fullPath)
	if err != nil {
		t.Fatalf("TargetForPath via pi.file: %v", err)
	}
	if addr != "session:1/block:1" {
		t.Fatalf("addr: got %q, want session:1/block:1", addr)
	}
	if p, ok := d.SessionLabel(addr); !ok || p != fullPath {
		t.Fatalf("SessionLabel: got (%q, %v), want (%q, true)", p, ok, fullPath)
	}
	_, driven := d.DriveStatus(context.Background())
	if got, ok := driven[fullPath]; !ok || got.Status != "working" {
		t.Fatalf("DriveStatus missing %q: %+v", fullPath, driven)
	}

	pushed := make(chan struct{})
	go func() {
		defer close(pushed)
		time.Sleep(20 * time.Millisecond)
		f.pushEvent(t, `{"type":"session_event","payload":{"session_id":"session:new","event":{"type":"block_event","payload":{"block_id":"block:new","name":"program_status_changed","payload":{"state":"idle"}}}}}`)
	}()
	t.Cleanup(func() { <-pushed })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := d.Spawn(ctx, "/tmp", "long-path", nil, map[string]string{"pi.session": fullPath}); err != nil {
		t.Fatalf("spawn with long path: %v", err)
	}
	mu.Lock()
	lbls := append([]string(nil), setLabels...)
	mu.Unlock()
	if len(lbls) != 1 || lbls[0] != "pi.file="+base {
		t.Fatalf("expected compacted pi.file label, got %v", lbls)
	}
}

func TestSpacesListsRexSessionsAndPwd(t *testing.T) {
	_, d := startDriverTest(t, func(method string, payload json.RawMessage) (any, *Error) {
		switch method {
		case "session.list":
			return map[string]any{
				"sessions": []map[string]any{
					{"session_id": "session:s1", "label": "proj-one"},
					{"session_id": "session:s2", "label": "proj-two"},
					{"session_id": "session:empty", "label": "empty-sess"},
				},
			}, nil
		case "session.attach", "session.view":
			var p struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(payload, &p)
			wrap := func(v map[string]any) any {
				if method == "session.attach" {
					return map[string]any{"client_id": "c1", "view": v}
				}
				return v
			}
			switch p.SessionID {
			case "session:s1":
				return wrap(map[string]any{
					"revision": 1, "session_id": "session:s1", "label": "proj-one",
					"active_window_id": "w2",
					"windows": []any{
						map[string]any{
							"window_id": "w1", "focused_block_id": "b1",
							"layers": []any{map[string]any{"layer_id": "l1", "blocks": []any{
								map[string]any{"block_id": "b1", "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell"},
							}}},
						},
						map[string]any{
							"window_id": "w2", "focused_block_id": "b2",
							"layers": []any{map[string]any{"layer_id": "l2", "blocks": []any{
								map[string]any{"block_id": "b2", "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell"},
							}}},
						},
					},
				}), nil
			case "session:s2":
				return wrap(map[string]any{
					"revision": 1, "session_id": "session:s2", "label": "proj-two",
					"windows": []any{map[string]any{
						"window_id": "w3",
						"layers": []any{map[string]any{"layer_id": "l3", "blocks": []any{
							map[string]any{"block_id": "b3", "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell"},
						}}},
					}},
				}), nil
			default:
				return wrap(map[string]any{
					"revision": 1, "session_id": "session:empty", "label": "empty-sess",
					"windows": []any{},
				}), nil
			}
		case "block.method":
			var p struct {
				SessionID string `json:"session_id"`
				BlockID   string `json:"block_id"`
				Method    string `json:"method"`
			}
			_ = json.Unmarshal(payload, &p)
			if p.Method == "pwd" {
				switch p.BlockID {
				case "b2":
					return map[string]any{"pwd": "file://host/home/esteban/Dev/proj%20one/"}, nil
				case "b3":
					return map[string]any{"pwd": "/home/esteban/Dev/proj-two"}, nil
				}
			}
		}
		return map[string]any{}, nil
	})

	spaces, err := d.Spaces(context.Background())
	if err != nil {
		t.Fatalf("Spaces: %v", err)
	}
	if len(spaces) != 3 {
		t.Fatalf("Spaces len = %d, want 3: %+v", len(spaces), spaces)
	}
	if spaces[0].ID != "session:s1" || spaces[0].Name != "proj-one" || spaces[0].Folder != "/home/esteban/Dev/proj one" {
		t.Fatalf("spaces[0] = %+v", spaces[0])
	}
	if spaces[1].ID != "session:s2" || spaces[1].Name != "proj-two" || spaces[1].Folder != "/home/esteban/Dev/proj-two" {
		t.Fatalf("spaces[1] = %+v", spaces[1])
	}
	if spaces[2].ID != "session:empty" || spaces[2].Name != "empty-sess" || spaces[2].Folder != "" {
		t.Fatalf("spaces[2] = %+v", spaces[2])
	}
}

func TestSpawnIntoExistingSessionUsesNewWindow(t *testing.T) {
	var mu sync.Mutex
	var createdSession, hasW2 bool
	var newWinSession, newWinLabel string
	var closedBlocks, destroyed []string

	f, d := startDriverTest(t, func(method string, payload json.RawMessage) (any, *Error) {
		switch method {
		case "session.list":
			return map[string]any{"sessions": []map[string]any{{"session_id": "session:s1", "label": "work"}}}, nil
		case "session.attach":
			mu.Lock()
			w2 := hasW2
			mu.Unlock()
			windows := []any{map[string]any{
				"window_id": "w1",
				"layers": []any{map[string]any{"layer_id": "l1", "blocks": []any{
					map[string]any{"block_id": "b1", "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell"},
				}}},
			}}
			if w2 {
				windows = append(windows, map[string]any{
					"window_id": "w2",
					"layers": []any{map[string]any{"layer_id": "l2", "blocks": []any{
						map[string]any{"block_id": "block:w2", "creator_name": "com.superlogical.terminal", "flavor": "com.superlogical.terminal.shell"},
					}}},
				})
			}
			return map[string]any{"client_id": "c1", "view": map[string]any{
				"revision": 1, "session_id": "session:s1", "label": "work",
				"windows": windows,
			}}, nil
		case "session.create":
			mu.Lock()
			createdSession = true
			mu.Unlock()
			return map[string]any{}, nil
		case "session.new_window":
			var p struct {
				SessionID   string `json:"session_id"`
				WindowLabel string `json:"window_label"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			hasW2 = true
			newWinSession = p.SessionID
			newWinLabel = p.WindowLabel
			mu.Unlock()
			return map[string]any{"window_id": "w2", "block_ids": []string{"block:w2"}, "revision": 2}, nil
		case "block.close":
			var p struct {
				BlockID string `json:"block_id"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			closedBlocks = append(closedBlocks, p.BlockID)
			mu.Unlock()
			return map[string]any{}, nil
		case "session.destroy":
			var p struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(payload, &p)
			mu.Lock()
			destroyed = append(destroyed, p.SessionID)
			mu.Unlock()
			return map[string]any{}, nil
		}
		return map[string]any{}, nil
	})

	go func() {
		time.Sleep(30 * time.Millisecond)
		f.pushEvent(t, `{"type":"session_event","payload":{"session_id":"session:s1","event":{"type":"block_event","payload":{"block_id":"block:w2","name":"program_status_changed","payload":{"state":"idle"}}}}}`)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	term, err := d.Spawn(ctx, "/tmp", "proj", nil, map[string]string{"rex.session": "session:s1"})
	if err != nil {
		t.Fatalf("Spawn into session: %v", err)
	}
	if term.Address != "session:s1/block:w2" {
		t.Fatalf("addr = %q, want session:s1/block:w2", term.Address)
	}
	mu.Lock()
	cs, nws, nwl := createdSession, newWinSession, newWinLabel
	mu.Unlock()
	if cs {
		t.Fatal("Spawn into rex.session called session.create")
	}
	if nws != "session:s1" || nwl != "proj" {
		t.Fatalf("session.new_window = (%q, %q)", nws, nwl)
	}

	if err := d.Discard(context.Background(), term.Address); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	mu.Lock()
	cb := append([]string(nil), closedBlocks...)
	ds := append([]string(nil), destroyed...)
	mu.Unlock()
	if len(ds) != 0 {
		t.Fatalf("Discard on adopted block destroyed session: %v", ds)
	}
	if len(cb) != 1 || cb[0] != "block:w2" {
		t.Fatalf("Discard closed blocks = %v, want [block:w2]", cb)
	}
}
