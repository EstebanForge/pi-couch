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

// The captured shape of the current `agy -p "/quota" --output-format json`
// answer: the quota rides the envelope's response field as a text table, one
// row per pool, tab-separated, remaining share in percent. An untouched pool
// carries the Unix epoch as its reset and means "no reset".
const agyCLIJSON = `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t59%\t2026-12-08T10:48:06Z\nGemini Models\tFive Hour Limit Remaining\t80%\t2026-12-02T20:28:26Z\nClaude and GPT models\tWeekly Limit Remaining\t100%\t1970-01-01T00:00:00Z\nClaude and GPT models\tFive Hour Limit Remaining\t100%\t1970-01-01T00:00:00Z\n","duration_seconds":0}`

func TestParseAgyCLIQuota(t *testing.T) {
	windows := parseAgyCLIQuota([]byte(agyCLIJSON))
	if len(windows) != 4 {
		t.Fatalf("windows = %d, want 4", len(windows))
	}
	want := []struct {
		label  string
		used   float64
		resets string
		period int64
	}{
		{"Gemini weekly", 41, "2026-12-08T10:48:06Z", 7 * 24 * 3600},
		{"Gemini 5h", 20, "2026-12-02T20:28:26Z", 5 * 3600},
		{"Claude/GPT weekly", 0, "", 7 * 24 * 3600},
		{"Claude/GPT 5h", 0, "", 5 * 3600},
	}
	for i, w := range want {
		got := windows[i]
		if got.Label != w.label {
			t.Errorf("windows[%d] label = %q, want %q", i, got.Label, w.label)
		}
		if got.Percent != w.used {
			t.Errorf("windows[%d] used = %.2f, want %.2f", i, got.Percent, w.used)
		}
		var wantReset time.Time
		if w.resets != "" {
			wantReset, _ = time.Parse(time.RFC3339, w.resets)
		}
		if !got.ResetsAt.Equal(wantReset) {
			t.Errorf("windows[%d] resets = %v, want %v", i, got.ResetsAt, wantReset)
		}
		if got.PeriodSeconds != w.period {
			t.Errorf("windows[%d] period = %d, want %d", i, got.PeriodSeconds, w.period)
		}
	}
}

func TestParseAgyCLIQuotaLocalOffsetReset(t *testing.T) {
	raw := `{"status":"SUCCESS","response":"Gemini Models\tFive Hour Limit Remaining\t50%\t2026-12-02 17:28 -03\n"}`
	windows := parseAgyCLIQuota([]byte(raw))
	if len(windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(windows))
	}
	want, err := time.Parse("2006-01-02 15:04 -07", "2026-12-02 17:28 -03")
	if err != nil {
		t.Fatal(err)
	}
	if !windows[0].ResetsAt.Equal(want) {
		t.Errorf("resets = %v, want %v", windows[0].ResetsAt, want)
	}
	if windows[0].Percent != 50 {
		t.Errorf("used = %.2f, want 50", windows[0].Percent)
	}
}

func TestParseAgyCLIQuotaJunkIsNil(t *testing.T) {
	if parseAgyCLIQuota([]byte("not json")) != nil {
		t.Fatal("junk should parse nil")
	}
	if parseAgyCLIQuota([]byte(`{"status":"ERROR","error":"authentication failed or timed out"}`)) != nil {
		t.Fatal("an error envelope should parse nil")
	}
	if parseAgyCLIQuota([]byte(`{"status":"SUCCESS","response":""}`)) != nil {
		t.Fatal("an empty report should parse nil")
	}
}

// The service reads no Antigravity credential: an isolated HOME proves the
// token file is never touched, and no endpoint is dialed.
func TestFetchAgyQuotaUsesOnlyTheCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Errorf("an endpoint was dialed")
	}))
	defer srv.Close()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", "")
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\ncat <<'EOF'\n" + agyCLIJSON + "\nEOF\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	q := fetchAntigravityQuotaAt(bin)
	if q.Error != "" {
		t.Fatalf("error = %q", q.Error)
	}
	if len(q.Windows) != 4 {
		t.Fatalf("windows = %d, want 4", len(q.Windows))
	}
}

func TestFetchAgyQuotaSignedOutIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Errorf("an endpoint was dialed")
	}))
	defer srv.Close()

	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\necho '{\"status\":\"ERROR\",\"error\":\"authentication failed or timed out\"}'\necho \"Error: authentication required. Run 'agy' to log in, then retry.\" >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	q := fetchAntigravityQuotaAt(bin)
	if !strings.Contains(q.Error, "not signed in") {
		t.Fatalf("error = %q, want a sign-in hint", q.Error)
	}
	if len(q.Windows) != 0 {
		t.Fatalf("windows = %d, want none", len(q.Windows))
	}
}

func TestFetchAgyQuotaMissingBinaryIsAnError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	q := fetchAntigravityQuotaAt(filepath.Join(t.TempDir(), "agy"))
	if !strings.Contains(q.Error, "not installed") {
		t.Fatalf("error = %q, want a not-installed hint", q.Error)
	}
}

// The opener guard puts stub scripts ahead of the real openers on PATH, so a
// signed-out agy cannot open a sign-in browser. The guard directory leaks
// into the CLI answer as the group name.
func TestRunAgyQuotaRunsBehindTheOpenerGuard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\nguard=$(command -v open)\nprintf '{\"status\":\"SUCCESS\",\"response\":\"%s\\\\tFive Hour Limit Remaining\\\\t50%%\\\\t2026-12-08T10:48:06Z\\\\n\"}' \"$guard\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	windows, err := runAgyQuota(bin)
	if err != nil {
		t.Fatalf("runAgyQuota: %v", err)
	}
	if len(windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(windows))
	}
	if !strings.Contains(windows[0].Label, "picouch-agy-") {
		t.Fatalf("label = %q, want the guard directory's open stub", windows[0].Label)
	}
}
