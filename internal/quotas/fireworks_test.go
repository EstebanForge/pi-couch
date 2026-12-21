package quotas

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testFireworksKey = "fw_test_key_0123456789"

func fireworksTestCreds() fireworksCredentials {
	return fireworksCredentials{Key: testFireworksKey, AccountID: "acme", UserID: "ana"}
}

func TestFireworksCurrentPlan(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantPlan   string
		wantEnter  bool
		wantErrSub string
	}{
		{
			name:     "active pro",
			body:     `{"nexusPlans":[{"tier":"PRO","state":"ACTIVE"}]}`,
			wantPlan: "Nexus Pro",
		},
		{
			name:     "canceling team",
			body:     `{"nexusPlans":[{"tier":"TEAMS","state":"CANCELING"}]}`,
			wantPlan: "Nexus Team",
		},
		{
			name:      "enterprise",
			body:      `{"nexusPlans":[{"tier":"ENTERPRISE","state":"ACTIVE"}]}`,
			wantPlan:  "Nexus Enterprise",
			wantEnter: true,
		},
		{
			name:     "in-force plan wins over newer pending one",
			body:     `{"nexusPlans":[{"tier":"TEAMS","state":"PENDING"},{"tier":"PRO","state":"ACTIVE"}]}`,
			wantPlan: "Nexus Pro",
		},
		{
			name:     "missing state counts as non-ended",
			body:     `{"nexusPlans":[{"tier":"PRO"}]}`,
			wantPlan: "Nexus Pro",
		},
		{
			name:     "unknown tier keeps the wire name",
			body:     `{"nexusPlans":[{"tier":"STARTER","state":"ACTIVE"}]}`,
			wantPlan: "STARTER",
		},
		{
			name:       "all ended",
			body:       `{"nexusPlans":[{"tier":"PRO","state":"ENDED"}]}`,
			wantErrSub: "no active Fireworks Nexus plan",
		},
		{
			name:       "missing array",
			body:       `{}`,
			wantErrSub: "invalid response",
		},
		{
			name:       "junk",
			body:       `not json`,
			wantErrSub: "invalid response",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, enterprise, err := fireworksCurrentPlan([]byte(tc.body))
			if tc.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if plan != tc.wantPlan || enterprise != tc.wantEnter {
				t.Fatalf("got (%q, %v), want (%q, %v)", plan, enterprise, tc.wantPlan, tc.wantEnter)
			}
		})
	}
}

func TestFireworksMapUsage(t *testing.T) {
	body := `{
		"monthly":{"usedPercent":12.5,"startTime":"2026-12-01T00:00:00Z","endTime":"2026-12-31T00:00:00Z"},
		"rollingWindow":{"usedPercent":40,"startTime":"2026-12-21T17:00:00Z","endTime":"2026-12-21T22:00:00Z"}
	}`
	windows, err := fireworksMapUsage([]byte(body))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(windows) != 2 {
		t.Fatalf("windows = %d, want 2", len(windows))
	}
	session := windows[0]
	if session.Label != "Session (5h)" || session.Percent != 40 || session.PeriodSeconds != 5*3600 {
		t.Fatalf("session = %+v", session)
	}
	wantReset := time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)
	if !session.ResetsAt.Equal(wantReset) {
		t.Fatalf("session reset = %v, want %v", session.ResetsAt, wantReset)
	}
	monthly := windows[1]
	if monthly.Label != "Monthly" || monthly.Percent != 12.5 || monthly.PeriodSeconds != 30*24*3600 {
		t.Fatalf("monthly = %+v", monthly)
	}
	wantMonthlyReset := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	if !monthly.ResetsAt.Equal(wantMonthlyReset) {
		t.Fatalf("monthly reset = %v, want %v", monthly.ResetsAt, wantMonthlyReset)
	}
}

func TestFireworksMapUsageEdgeCases(t *testing.T) {
	monthlyOnly, err := fireworksMapUsage([]byte(`{"monthly":{"usedPercent":3,"endTime":"2027-01-01T00:00:00Z"},"rollingWindow":null}`))
	if err != nil {
		t.Fatalf("monthly-only error: %v", err)
	}
	if len(monthlyOnly) != 1 || monthlyOnly[0].Label != "Monthly" {
		t.Fatalf("monthly-only windows = %+v", monthlyOnly)
	}
	if monthlyOnly[0].PeriodSeconds != fireworksMonthlyPeriod {
		t.Fatalf("monthly fallback period = %d, want %d", monthlyOnly[0].PeriodSeconds, fireworksMonthlyPeriod)
	}

	clamped, err := fireworksMapUsage([]byte(`{"monthly":{"usedPercent":140,"startTime":"bad","endTime":"bad"},"rollingWindow":{"usedPercent":-5}}`))
	if err != nil {
		t.Fatalf("clamped error: %v", err)
	}
	if clamped[0].Percent != 0 || clamped[1].Percent != 100 {
		t.Fatalf("clamped percentages = %v, %v", clamped[0].Percent, clamped[1].Percent)
	}
	if !clamped[0].ResetsAt.IsZero() || !clamped[1].ResetsAt.IsZero() {
		t.Fatal("invalid timestamps should leave resets zero")
	}

	if _, err := fireworksMapUsage([]byte(`{}`)); err == nil || !strings.Contains(err.Error(), "no usage windows") {
		t.Fatalf("empty usage error = %v, want no usage windows", err)
	}
	if _, err := fireworksMapUsage([]byte(`{"monthly":{}}`)); err == nil || !strings.Contains(err.Error(), "invalid usage") {
		t.Fatalf("missing usedPercent error = %v, want invalid usage", err)
	}
}

func TestFireworksFetchReadsPlansThenUsage(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		if got := r.Header.Get("Authorization"); got != "Bearer "+testFireworksKey {
			t.Errorf("Authorization = %q, want bearer test key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/accounts/acme/nexusPlans":
			_, _ = w.Write([]byte(`{"nexusPlans":[{"tier":"PRO","state":"ACTIVE"}]}`))
		case "/accounts/acme/users/ana/nexusPlanUsage":
			_, _ = w.Write([]byte(`{"monthly":{"usedPercent":12,"endTime":"2026-12-31T00:00:00Z"},"rollingWindow":{"usedPercent":40,"endTime":"2026-12-21T22:00:00Z"}}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	q := fetchFireworksQuotaWithCreds(srv.Client(), srv.URL, fireworksTestCreds())
	if q.Error != "" {
		t.Fatalf("unexpected error: %s", q.Error)
	}
	if q.ID != "fireworks" || q.Name != "Fireworks Nexus" || q.Plan != "Nexus Pro" {
		t.Fatalf("quota header = %+v", q)
	}
	if len(q.Windows) != 2 || q.Windows[0].Label != "Session (5h)" || q.Windows[1].Label != "Monthly" {
		t.Fatalf("windows = %+v", q.Windows)
	}
	wantPaths := []string{"/accounts/acme/nexusPlans?pageSize=10", "/accounts/acme/users/ana/nexusPlanUsage"}
	if len(paths) != len(wantPaths) {
		t.Fatalf("requests = %v, want %v", paths, wantPaths)
	}
	for i := range wantPaths {
		if paths[i] != wantPaths[i] {
			t.Fatalf("request[%d] = %q, want %q", i, paths[i], wantPaths[i])
		}
	}
}

func TestFireworksEnterpriseSkipsUsageRequest(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if strings.Contains(r.URL.Path, "nexusPlanUsage") {
			t.Errorf("enterprise plan should not request usage")
		}
		_, _ = w.Write([]byte(`{"nexusPlans":[{"tier":"ENTERPRISE","state":"ACTIVE"}]}`))
	}))
	defer srv.Close()

	q := fetchFireworksQuotaWithCreds(srv.Client(), srv.URL, fireworksTestCreds())
	if q.Error != "" {
		t.Fatalf("unexpected error: %s", q.Error)
	}
	if q.Plan != "Nexus Enterprise" || len(q.Windows) != 0 {
		t.Fatalf("quota = %+v", q)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
}

func TestFireworksHTTPFailures(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusUnauthorized, `{}`, "rejected the key"},
		{http.StatusForbidden, `{}`, "rejected the key"},
		{http.StatusTooManyRequests, `{}`, "rate limited"},
		{http.StatusInternalServerError, `{}`, "HTTP 500"},
		{http.StatusOK, `not json`, "invalid response"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status)+tc.want, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			q := fetchFireworksQuotaWithCreds(srv.Client(), srv.URL, fireworksTestCreds())
			if !strings.Contains(q.Error, tc.want) {
				t.Fatalf("error = %q, want substring %q", q.Error, tc.want)
			}
		})
	}
}

func TestParseNexusUserName(t *testing.T) {
	account, user, ok := parseNexusUserName("accounts/estebanforge/users/estebanforge")
	if !ok || account != "estebanforge" || user != "estebanforge" {
		t.Fatalf("parse = (%q, %q, %v)", account, user, ok)
	}
	for _, bad := range []string{
		"",
		"accounts/only",
		"orgs/acme/users/ana",
		"accounts/acme/teams/ana",
		"accounts/acme/users/ana/extra",
		"accounts/../users/ana",
		"accounts/acme/users/..",
		"accounts/ac me/users/ana",
	} {
		if _, _, ok := parseNexusUserName(bad); ok {
			t.Errorf("parseNexusUserName(%q) succeeded, want rejection", bad)
		}
	}
}

func TestReadNexusIdentity(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".nexus"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".nexus", "minted-key.json")
	body := `{"userName":"accounts/acme/users/ana","expiresAt":"2027-01-01T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	account, user, expires, err := readNexusIdentityAt(home)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if account != "acme" || user != "ana" {
		t.Fatalf("identity = (%q, %q)", account, user)
	}
	if want := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC); !expires.Equal(want) {
		t.Fatalf("expires = %v, want %v", expires, want)
	}

	if err := os.WriteFile(path, []byte(`{"userName":"accounts/../users/ana"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := readNexusIdentityAt(home); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("traversal identity error = %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := readNexusIdentityAt(home); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("missing identity error = %v", err)
	}
}

func TestFindNexusCommand(t *testing.T) {
	pathDir := t.TempDir()
	pathBin := filepath.Join(pathDir, "nexus")
	if err := os.WriteFile(pathBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := findNexusCommand(pathDir, t.TempDir())
	if err != nil || got != pathBin {
		t.Fatalf("path lookup = (%q, %v), want %q", got, err, pathBin)
	}

	home := t.TempDir()
	homeBin := filepath.Join(home, ".local", "bin", "nexus")
	if err := os.MkdirAll(filepath.Dir(homeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = findNexusCommand(t.TempDir(), home)
	if err != nil || got != homeBin {
		t.Fatalf("home lookup = (%q, %v), want %q", got, err, homeBin)
	}

	if _, err := findNexusCommand(t.TempDir(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "not found") {
		for _, system := range []string{"/opt/homebrew/bin/nexus", "/usr/local/bin/nexus", "/usr/bin/nexus"} {
			if isExecutable(system) {
				t.Skipf("system nexus exists at %s; skipping missing-command assertion", system)
			}
		}
		t.Fatalf("missing command error = %v", err)
	}
}

func TestExportNexusKey(t *testing.T) {
	cases := []struct {
		name       string
		script     string
		wantKey    string
		wantErrSub string
	}{
		{
			name:    "valid key",
			script:  "#!/bin/sh\nprintf 'fw_test_key_0123456789\\n'\n",
			wantKey: testFireworksKey,
		},
		{
			name:       "failing export",
			script:     "#!/bin/sh\necho 'not signed in' >&2\nexit 1\n",
			wantErrSub: "run nexus login",
		},
		{
			name:       "credential store denied",
			script:     "#!/bin/sh\necho 'Secret Service unavailable' >&2\nexit 1\n",
			wantErrSub: "credential store",
		},
		{
			name:       "multi-line key",
			script:     "#!/bin/sh\nprintf 'warning\\nfw_test_key_0123456789\\n'\n",
			wantErrSub: "invalid key",
		},
		{
			name:       "short key",
			script:     "#!/bin/sh\nprintf 'short\\n'\n",
			wantErrSub: "invalid key",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nexus")
			if err := os.WriteFile(path, []byte(tc.script), 0o755); err != nil {
				t.Fatal(err)
			}
			key, err := exportNexusKey(path)
			if tc.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErrSub)
				}
				return
			}
			if err != nil || key != tc.wantKey {
				t.Fatalf("key = (%q, %v), want %q", key, err, tc.wantKey)
			}
		})
	}
}

func TestExportNexusKeyTimeout(t *testing.T) {
	old := fireworksKeyExportTimeout
	fireworksKeyExportTimeout = 100 * time.Millisecond
	t.Cleanup(func() { fireworksKeyExportTimeout = old })

	path := filepath.Join(t.TempDir(), "nexus")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := exportNexusKey(path); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout error = %v, want timed out", err)
	}
}

func TestReadFireworksCredentialsAt(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".nexus"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(home, ".nexus", "minted-key.json"),
		[]byte(`{"userName":"accounts/acme/users/ana","expiresAt":"2099-01-01T00:00:00Z"}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin", "nexus")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'fw_test_key_0123456789\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	creds, err := readFireworksCredentialsAt(home, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if creds.Key != testFireworksKey || creds.AccountID != "acme" || creds.UserID != "ana" {
		t.Fatalf("creds = %+v", creds)
	}

	// An expired identity fails before the CLI runs.
	marker := filepath.Join(home, "ran")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch '"+marker+"'\nprintf 'fw_test_key_0123456789\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(home, ".nexus", "minted-key.json"),
		[]byte(`{"userName":"accounts/acme/users/ana","expiresAt":"2020-01-01T00:00:00Z"}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := readFireworksCredentialsAt(home, ""); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired error = %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("expired identity should not spawn the CLI")
	}
}
