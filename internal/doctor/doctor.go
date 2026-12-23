// Package doctor runs read-only checks on a Pi Couch install: config,
// the running server's version, bridge wiring, state files, the
// multiplexer socket, the serve socket and tailscale. It never calls
// update.RecoverBoot and never writes state.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/EstebanForge/pi-couch/internal/bridge"
	"github.com/EstebanForge/pi-couch/internal/config"
	"github.com/EstebanForge/pi-couch/internal/hc"
	"github.com/EstebanForge/pi-couch/internal/rex"
	"github.com/EstebanForge/pi-couch/internal/server"
	"github.com/EstebanForge/pi-couch/internal/store"
)

// Check is one diagnostic line.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail,omitempty"`
}

// Report is the whole doctor output.
type Report struct {
	Checks []Check `json:"checks"`
	OK     bool    `json:"ok"`
}

// Run parses doctor's flags, collects the checks and prints them.
// Exit 0 when no check failed, 1 on a failure, 2 on bad flags.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rep := Collect()
	rep.OK = true
	for _, c := range rep.Checks {
		if c.Status == "fail" {
			rep.OK = false
		}
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Fprintln(stdout, string(b))
	} else {
		for _, c := range rep.Checks {
			fmt.Fprintf(stdout, "%-4s %-12s %s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
		}
	}
	if !rep.OK {
		return 1
	}
	return 0
}

// Collect runs every check against the current environment.
func Collect() Report {
	cfg, cfgErr := config.Load()
	rep := Report{}
	add := func(c Check) { rep.Checks = append(rep.Checks, c) }

	if cfgErr != nil {
		add(Check{"config", "fail", cfgErr.Error()})
		cfg = config.Defaults()
	} else if path, err := config.Path(); err == nil {
		add(Check{"config", "ok", path})
	} else {
		add(Check{"config", "ok", "loaded"})
	}

	if cfg.EnforceToken && cfg.AccessToken == "" {
		add(Check{"token", "fail", "access token missing (PICOUCH_ACCESS_TOKEN or access_token)"})
	} else if cfg.EnforceToken {
		add(Check{"token", "ok", "set"})
	} else {
		add(Check{"token", "ok", "enforcement off"})
	}

	add(checkVersion(cfg))
	add(checkState())
	add(checkBridge())
	add(checkBridgeRev(cfg))
	add(checkDriver(cfg))
	add(checkServeSocket(cfg.IdentitySocket))
	add(checkTailscale(cfg.Origin))
	add(checkHCPath())
	return rep
}

func checkVersion(cfg config.Config) Check {
	base := serverURL(cfg.Addr)
	req, err := http.NewRequest(http.MethodGet, base+"/api/version", nil)
	if err != nil {
		return Check{"version", "fail", err.Error()}
	}
	if cfg.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.AccessToken)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Check{"version", "warn", fmt.Sprintf("server not reachable at %s (stopped?)", base)}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Check{"version", "fail", fmt.Sprintf("GET /api/version: HTTP %d (token mismatch?)", resp.StatusCode)}
	}
	var got struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&got); err != nil {
		return Check{"version", "fail", "decode /api/version: " + err.Error()}
	}
	if got.Version != server.Version {
		return Check{"version", "fail", fmt.Sprintf("server runs %s, binary is %s", got.Version, server.Version)}
	}
	return Check{"version", "ok", got.Version}
}

func serverURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func checkState() Check {
	dir, err := store.Dir()
	if err != nil {
		return Check{"state", "fail", err.Error()}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return Check{"state", "ok", "no state dir yet"}
	}
	if err != nil {
		return Check{"state", "fail", err.Error()}
	}
	var bad []string
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		count++
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil || !json.Valid(b) {
			bad = append(bad, e.Name())
		}
	}
	if len(bad) > 0 {
		return Check{"state", "fail", "corrupt: " + strings.Join(bad, ", ")}
	}
	return Check{"state", "ok", fmt.Sprintf("%d json file(s) parse", count)}
}

func checkBridge() Check {
	home, err := os.UserHomeDir()
	if err != nil {
		return Check{"bridge", "fail", err.Error()}
	}
	path := filepath.Join(home, ".pi", "agent", "extensions", "pi-couch-bridge.ts")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Check{"bridge", "warn", "not installed (ln -sf <repo>/extensions/pi-couch-bridge.ts " + path + ")"}
	}
	if err != nil {
		return Check{"bridge", "fail", err.Error()}
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return Check{"bridge", "ok", path + " (regular file)"}
	}
	target, err := os.Readlink(path)
	if err != nil {
		return Check{"bridge", "fail", err.Error()}
	}
	if _, err := os.Stat(path); err != nil {
		return Check{"bridge", "fail", "symlink target missing: " + target}
	}
	return Check{"bridge", "ok", "-> " + target}
}

// checkBridgeRev flags live hc sessions whose bridge reported an older
// BRIDGE_REV than the installed file: pi loads the bridge at agent
// start, so those sessions keep old behavior until restarted.
func checkBridgeRev(cfg config.Config) Check {
	if cfg.Driver == "rex" {
		return Check{"bridge-rev", "ok", "rex has no bridge label"}
	}
	want, err := bridge.Rev()
	if err != nil {
		return Check{"bridge-rev", "warn", err.Error()}
	}
	client := hc.New()
	if cfg.HCSocket != "" {
		client = hc.NewAt(cfg.HCSocket)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	terms, err := client.List(ctx, hc.ListParams{})
	if err != nil {
		return Check{"bridge-rev", "warn", "cannot list hc terminals: " + err.Error()}
	}
	stale := 0
	for _, t := range terms {
		if t.Labels["pi.session"] == "" {
			continue
		}
		if t.Labels["pi.bridge"] != want {
			stale++
		}
	}
	if stale > 0 {
		return Check{"bridge-rev", "warn", fmt.Sprintf("%d session(s) run an old bridge; restart them (want %s)", stale, want)}
	}
	return Check{"bridge-rev", "ok", want}
}

func checkDriver(cfg config.Config) Check {
	if cfg.Driver == "rex" {
		path := cfg.RexSocket
		if path == "" {
			path = rex.SocketPath()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		conn, err := rex.Dial(ctx, path, server.Version)
		if err != nil {
			return Check{"driver", "fail", "rex " + path + ": " + err.Error()}
		}
		conn.Close()
		return Check{"driver", "ok", "rex " + path}
	}
	client := hc.New()
	if cfg.HCSocket != "" {
		client = hc.NewAt(cfg.HCSocket)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.List(ctx, hc.ListParams{}); err != nil {
		return Check{"driver", "fail", "hc " + client.SocketPath() + ": " + err.Error()}
	}
	return Check{"driver", "ok", "hc " + client.SocketPath()}
}

func checkServeSocket(path string) Check {
	if path == "" {
		return Check{"serve.sock", "ok", "not configured"}
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Check{"serve.sock", "warn", "missing (server down?)"}
	}
	if err != nil {
		return Check{"serve.sock", "fail", err.Error()}
	}
	if info.Mode()&os.ModeSocket == 0 {
		return Check{"serve.sock", "fail", "not a socket"}
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		return Check{"serve.sock", "fail", fmt.Sprintf("mode %o, want 600", perm)}
	}
	return Check{"serve.sock", "ok", path}
}

func checkTailscale(origin string) Check {
	if origin == "" {
		return Check{"tailscale", "ok", "no public origin configured"}
	}
	bin, err := exec.LookPath("tailscale")
	if err != nil {
		return Check{"tailscale", "warn", "tailscale CLI not found"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "serve", "status").CombinedOutput()
	if err != nil {
		return Check{"tailscale", "warn", "tailscale serve status: " + err.Error()}
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return Check{"tailscale", "warn", "tailscale serve has no rules"}
	}
	host := originHost(origin)
	if host != "" && !strings.Contains(text, host) {
		return Check{"tailscale", "warn", "serve status does not mention " + host}
	}
	first, _, _ := strings.Cut(text, "\n")
	return Check{"tailscale", "ok", first}
}

func originHost(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// checkHCPath is advisory: hc snapshots the systemd user manager PATH
// when its units start. A stale capture breaks phone spawns even when
// show-environment looks right, so inspect each capture's PATH only and
// never print the rest of the environment.
func checkHCPath() Check {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	captures, _ := filepath.Glob(filepath.Join(base, "hc-serve-*", "environment"))
	if len(captures) == 0 {
		return Check{"hc-path", "ok", "no hc-serve capture found"}
	}
	for _, p := range captures {
		raw, err := os.ReadFile(p)
		if err != nil {
			return Check{"hc-path", "warn", filepath.Base(filepath.Dir(p)) + ": cannot read capture"}
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(line, "PATH=") {
				continue
			}
			path := strings.TrimPrefix(line, "PATH=")
			var hasNode, hasPi bool
			for _, dir := range strings.Split(path, ":") {
				if dir == "" {
					continue
				}
				if !hasNode && executable(filepath.Join(dir, "node")) {
					hasNode = true
				}
				if !hasPi && executable(filepath.Join(dir, "pi")) {
					hasPi = true
				}
			}
			if !hasNode || !hasPi {
				return Check{"hc-path", "warn", filepath.Base(filepath.Dir(p)) + ": captured PATH lacks node or pi"}
			}
		}
	}
	return Check{"hc-path", "ok", fmt.Sprintf("%d capture(s) find node and pi", len(captures))}
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}
