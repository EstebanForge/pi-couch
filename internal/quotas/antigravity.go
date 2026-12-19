package quotas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	// agyBin is a test seam; fetchAntigravityQuotaAt takes the binary as a
	// parameter so tests never mutate the var.
	agyBin = "agy"
)

func fetchAntigravityQuota(_ *http.Client) ProviderQuota {
	return fetchAntigravityQuotaAt(agyBin)
}

// fetchAntigravityQuotaAt reads the agy CLI's own quota report. The CLI is
// the only source: the Google Antigravity terms (section 6) forbid service
// credentials inside third-party software and direct service calls, so the
// former acp_token exchange and cloudcode summary are gone for good.
func fetchAntigravityQuotaAt(bin string) ProviderQuota {
	q := ProviderQuota{
		ID:        "antigravity",
		Name:      "Antigravity",
		Plan:      "Pro",
		UpdatedAt: time.Now(),
	}
	windows, err := runAgyQuota(bin)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	q.Windows = windows
	return q
}

func runAgyQuota(bin string) ([]WindowQuota, error) {
	if _, err := exec.LookPath(bin); err != nil {
		return nil, errors.New("agy is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "/quota", "--output-format", "json")
	if guard := newOpenerGuard(); guard != "" {
		defer os.RemoveAll(guard)
		cmd.Env = envWithGuardPath(guard)
	}
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			combined := string(out) + "\n" + string(exitErr.Stderr)
			if isSignOutText(combined) {
				return nil, errors.New("agy is not signed in; run agy to sign in")
			}
			return nil, fmt.Errorf("agy quota failed: %s", firstLine(combined))
		}
		return nil, fmt.Errorf("agy quota failed: %v", err)
	}
	windows := parseAgyCLIQuota(out)
	if windows == nil {
		return nil, errors.New("agy returned no quota report")
	}
	return windows, nil
}

// newOpenerGuard writes exit-1 stubs for the openers into a temp directory
// and returns its path, or "" when it cannot. A signed-out agy tries to open
// a sign-in browser; from the service there is nobody to approve it and the
// spawn is pure noise.
func newOpenerGuard() string {
	dir, err := os.MkdirTemp("", "picouch-agy-")
	if err != nil {
		return ""
	}
	stub := "#!/bin/sh\nexit 1\n"
	for _, name := range []string{"open", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0o700); err != nil {
			os.RemoveAll(dir)
			return ""
		}
	}
	return dir
}

func envWithGuardPath(dir string) []string {
	env := os.Environ()
	for i, kv := range env {
		if rest, ok := strings.CutPrefix(kv, "PATH="); ok {
			env[i] = "PATH=" + dir + string(os.PathListSeparator) + rest
			return env
		}
	}
	return append(env, "PATH="+dir)
}

type agyEnvelope struct {
	Status   string `json:"status"`
	Response string `json:"response"`
}

// parseAgyCLIQuota reads the CLI's table report. Each row is
// "<group>\t<window label>\t<remaining%>\t<reset>"; an untouched pool
// carries the Unix epoch as its reset and means "no reset".
func parseAgyCLIQuota(raw []byte) []WindowQuota {
	var env agyEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil
	}
	var windows []WindowQuota
	for _, row := range strings.Split(env.Response, "\n") {
		fields := strings.Split(strings.TrimSpace(row), "\t")
		if len(fields) < 4 {
			continue
		}
		remaining, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(fields[2]), "%"), 64)
		if err != nil {
			continue
		}
		windows = append(windows, WindowQuota{
			Label:         agyLabel(fields[0], fields[1]),
			Percent:       100.0 - remaining,
			Unit:          "%",
			ResetsAt:      agyResetTime(fields[3]),
			PeriodSeconds: agyPeriod(fields[1]),
		})
	}
	return windows
}

// agyLabel keeps the labels the old structured report produced
// ("Gemini weekly", "Claude/GPT 5h", ...).
func agyLabel(group, window string) string {
	name := agyShortName(group)
	switch {
	case strings.Contains(window, "Weekly"):
		return name + " weekly"
	case strings.Contains(window, "Five Hour"):
		return name + " 5h"
	default:
		return name + " " + window
	}
}

func agyResetTime(raw string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04 -07:00", "2006-01-02 15:04 -07"} {
		ts, err := time.Parse(layout, raw)
		if err != nil {
			continue
		}
		if ts.Year() <= 1970 {
			return time.Time{}
		}
		return ts
	}
	return time.Time{}
}

// agyPeriod reads the window length off the row's window name, so the
// client can project consumption pace against the window start.
func agyPeriod(window string) int64 {
	switch {
	case strings.Contains(window, "Weekly"):
		return 7 * 24 * 3600
	case strings.Contains(window, "Five Hour"):
		return 5 * 3600
	default:
		return 0
	}
}

func agyShortName(name string) string {
	switch name {
	case "Gemini Models":
		return "Gemini"
	case "Claude and GPT models":
		return "Claude/GPT"
	}
	return name
}

func isSignOutText(text string) bool {
	for _, phrase := range []string{"authentication required", "authentication failed", "not signed in", "please log in"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

func firstLine(text string) string {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return "no output"
}
