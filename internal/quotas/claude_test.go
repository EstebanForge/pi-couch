package quotas

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The Claude fetcher must stay a read-only consumer of the CLI's
// credential file: rotating the refresh token without persisting the
// replacement invalidates the token Claude Code holds and logs the
// user out. These tests pin that no network call happens at all.

func setClaudeCreds(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", ".credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func formatMs(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func noNetworkClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network call made")
	})}
}

func TestClaudeTokenUsesUnexpiredAccessToken(t *testing.T) {
	setClaudeCreds(t, `{"claudeAiOauth":{"accessToken":"tok-1","refreshToken":"rt","expiresAt":`+
		formatMs(time.Now().Add(time.Hour))+"}}")
	tok, err := getClaudeToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if tok != "tok-1" {
		t.Fatalf("token = %q, want tok-1", tok)
	}
}

func TestClaudeTokenExpiredRefusesToRefresh(t *testing.T) {
	setClaudeCreds(t, `{"claudeAiOauth":{"accessToken":"old","refreshToken":"rt","expiresAt":`+
		formatMs(time.Now().Add(-time.Hour))+"}}")
	_, err := getClaudeToken()
	if err == nil {
		t.Fatal("want error for expired token")
	}
	if !strings.Contains(err.Error(), "expired") {
		t.Fatalf("err = %v, want expired notice", err)
	}
}

// The usage API returns five_hour with resets_at null whenever no 5h
// session is active (observed live 2026-11-28). The card must still
// show the window at 0% instead of dropping it, or the phone reads
// "only weekly left" while the 5h limit is simply idle.
func TestClaudeFetchKeepsInactiveSessionWindow(t *testing.T) {
	setClaudeCreds(t, `{"claudeAiOauth":{"accessToken":"tok-1","refreshToken":"rt","expiresAt":`+
		formatMs(time.Now().Add(time.Hour))+"}}")
	body := `{"five_hour":{"utilization":0.0,"resets_at":null,"limit_dollars":null},` +
		`"seven_day":{"utilization":4.0,"resets_at":"2026-12-04T08:00:00.093106+00:00"}}`
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}

	q := fetchClaudeQuota(client)
	if len(q.Windows) != 2 {
		t.Fatalf("windows = %d, want 2 (inactive session must stay visible)", len(q.Windows))
	}
	if q.Windows[0].Label != "Session (5h)" || !q.Windows[0].ResetsAt.IsZero() {
		t.Fatalf("session window = %+v, want Session (5h) with no reset time", q.Windows[0])
	}
	if q.Windows[0].PeriodSeconds != 5*3600 || q.Windows[1].PeriodSeconds != 7*24*3600 {
		t.Fatalf("periods = %d, %d; want 5h and 7d", q.Windows[0].PeriodSeconds, q.Windows[1].PeriodSeconds)
	}
	if q.Windows[1].Label != "Weekly" || q.Windows[1].Percent != 4.0 {
		t.Fatalf("weekly window = %+v, want Weekly at 4", q.Windows[1])
	}
}
