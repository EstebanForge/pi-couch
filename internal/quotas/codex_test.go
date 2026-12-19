package quotas

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setCodexAuth(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".codex", "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// codexUsageResp captures the request for assertions and answers a
// shaped usage payload.
func codexStubTransport(headers map[string]string, body string) roundTripFunc {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		for k := range headers {
			headers[k] = r.Header.Get(k)
		}
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})
}

// The usage endpoint scopes the answer to the ChatGPT workspace via
// chatgpt-account-id; without it the API answers the free-tier context
// (observed live 2026-11-28: plan "free", a 30-day window, no 5h).
func TestCodexFetchSendsAccountID(t *testing.T) {
	setCodexAuth(t, `{"tokens":{"access_token":"tok-1","account_id":"acct-9"}}`)
	headers := map[string]string{"Chatgpt-Account-Id": ""}
	body := `{"plan_type":"plus","rate_limit":{"primary_window":{"limit_window_seconds":18000,"used_percent":12,"reset_after_seconds":3600},"secondary_window":{"limit_window_seconds":604800,"used_percent":40,"reset_after_seconds":86000}}}`
	q := fetchCodexQuota(&http.Client{Transport: codexStubTransport(headers, body)})

	if headers["Chatgpt-Account-Id"] != "acct-9" {
		t.Fatalf("chatgpt-account-id header = %q, want acct-9", headers["Chatgpt-Account-Id"])
	}
	if q.Plan != "plus" {
		t.Fatalf("plan = %q, want plus", q.Plan)
	}
	if len(q.Windows) != 2 {
		t.Fatalf("windows = %d, want 2", len(q.Windows))
	}
	if q.Windows[0].Label != "Session" || q.Windows[1].Label != "Weekly" {
		t.Fatalf("labels = %q, %q; want Session, Weekly", q.Windows[0].Label, q.Windows[1].Label)
	}
	if q.Windows[0].PeriodSeconds != 18000 || q.Windows[1].PeriodSeconds != 604800 {
		t.Fatalf("periods = %d, %d; want the API window lengths", q.Windows[0].PeriodSeconds, q.Windows[1].PeriodSeconds)
	}
}

// A free-plan account answers a single 30-day primary window
// (observed live 2026-11-28); labeling it "Weekly" lies about the
// reset cadence. Long primary windows must read Monthly.
func TestCodexFetchLabelsMonthlyWindow(t *testing.T) {
	setCodexAuth(t, `{"tokens":{"access_token":"tok-1","account_id":"acct-9"}}`)
	body := `{"plan_type":"free","rate_limit":{"primary_window":{"limit_window_seconds":2592000,"used_percent":7,"reset_after_seconds":2086646},"secondary_window":null}}`
	q := fetchCodexQuota(&http.Client{Transport: codexStubTransport(map[string]string{}, body)})

	if q.Plan != "free" {
		t.Fatalf("plan = %q, want free", q.Plan)
	}
	if len(q.Windows) != 1 {
		t.Fatalf("windows = %d, want 1", len(q.Windows))
	}
	if q.Windows[0].Label != "Monthly" {
		t.Fatalf("label = %q, want Monthly for a 30-day window", q.Windows[0].Label)
	}
}
