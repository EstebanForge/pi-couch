package doctor

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EstebanForge/pi-couch/internal/server"
)

func fakeHC(t *testing.T) string {
	return fakeHCTerminals(t, `[]`)
}

func fakeHCTerminals(t *testing.T, terminals string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hc.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 4096)
				n, err := c.Read(buf)
				if err != nil {
					return
				}
				var req struct {
					ID any `json:"id"`
				}
				_ = json.Unmarshal(buf[:n], &req)
				resp, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  json.RawMessage(`{"terminals":` + terminals + `}`),
				})
				_, _ = c.Write(append(resp, '\n'))
			}(conn)
		}
	}()
	return path
}

func setupEnv(t *testing.T, version string) (home string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "home")
	configDir := filepath.Join(root, "config")
	stateBase := filepath.Join(root, "state")
	runtimeDir := filepath.Join(root, "run")
	for _, d := range []string{home, configDir, stateBase, runtimeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"version": version})
		case "/healthz":
			_, _ = w.Write([]byte("ok\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")

	if err := os.MkdirAll(filepath.Join(configDir, "pi-couch"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "addr = \"" + addr + "\"\ndriver = \"hc\"\n"
	if err := os.WriteFile(filepath.Join(configDir, "pi-couch", "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	bridgeTarget := filepath.Join(root, "pi-couch-bridge.ts")
	if err := os.WriteFile(bridgeTarget, []byte("const BRIDGE_REV = \"20261223\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".pi", "agent", "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bridgeTarget, filepath.Join(home, ".pi", "agent", "extensions", "pi-couch-bridge.ts")); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(stateBase, "pi-couch")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "comments.json"), []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configDir)
	t.Setenv("XDG_STATE_HOME", stateBase)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("PICOUCH_ACCESS_TOKEN", "tok")
	t.Setenv("HC_SOCKET", fakeHC(t))
	return home
}

func TestDoctorHealthy(t *testing.T) {
	setupEnv(t, server.Version)
	var out, errOut strings.Builder
	code := Run([]string{"--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, want 0: %s\n%s", code, out.String(), errOut.String())
	}
	var rep Report
	if err := json.Unmarshal([]byte(out.String()), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if !rep.OK {
		t.Fatalf("report not ok: %+v", rep)
	}
	if len(rep.Checks) < 5 {
		t.Fatalf("too few checks: %+v", rep.Checks)
	}
}

func TestDoctorCorruptStateFails(t *testing.T) {
	setupEnv(t, server.Version)
	stateDir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "pi-couch")
	if err := os.WriteFile(filepath.Join(stateDir, "bad.json"), []byte(`[{"ts":`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	if code := Run(nil, &out, &errOut); code != 1 {
		t.Fatalf("code = %d, want 1: %s", code, out.String())
	}
	if !strings.Contains(out.String(), "bad.json") {
		t.Fatalf("output missing bad.json: %s", out.String())
	}
}

func TestDoctorVersionMismatchFails(t *testing.T) {
	setupEnv(t, "19990101")
	var out, errOut strings.Builder
	if code := Run(nil, &out, &errOut); code != 1 {
		t.Fatalf("code = %d, want 1: %s", code, out.String())
	}
	if !strings.Contains(out.String(), "19990101") {
		t.Fatalf("output missing running version: %s", out.String())
	}
}

func TestDoctorDanglingBridgeFails(t *testing.T) {
	home := setupEnv(t, server.Version)
	target := filepath.Join(home, ".pi", "agent", "extensions", "pi-couch-bridge.ts")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing.ts"), target); err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	if code := Run(nil, &out, &errOut); code != 1 {
		t.Fatalf("code = %d, want 1: %s", code, out.String())
	}
	if !strings.Contains(out.String(), "bridge") {
		t.Fatalf("output missing bridge: %s", out.String())
	}
}

func TestDoctorStaleBridgeWarns(t *testing.T) {
	setupEnv(t, server.Version)
	t.Setenv("HC_SOCKET", fakeHCTerminals(t, `[{"address":"t1","labels":{"pi.session":"/s/a.jsonl","pi.bridge":"old"}}]`))
	var out, errOut strings.Builder
	code := Run([]string{"--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, want 0 (warn only): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "old bridge") {
		t.Fatalf("output missing stale bridge warning: %s", out.String())
	}
}
