package quotas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	fireworksAPIBase          = "https://api.fireworks.ai/v1"
	fireworksSessionPeriod    = 5 * 3600
	fireworksMonthlyPeriod    = 30 * 24 * 3600
	fireworksMaxIdentityBytes = 64 * 1024
	fireworksMinKeyLen        = 16
	fireworksMaxKeyLen        = 512
)

var fireworksKeyExportTimeout = 15 * time.Second

type fireworksCredentials struct {
	Key       string
	AccountID string
	UserID    string
}

type fireworksPlan struct {
	Tier  string `json:"tier"`
	State string `json:"state"`
}

type fireworksPlansResp struct {
	NexusPlans *[]fireworksPlan `json:"nexusPlans"`
}

type fireworksWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	StartTime   string   `json:"startTime"`
	EndTime     string   `json:"endTime"`
}

type fireworksUsageResp struct {
	Monthly       *fireworksWindow `json:"monthly"`
	RollingWindow *fireworksWindow `json:"rollingWindow"`
}

func fetchFireworksQuota(client *http.Client) ProviderQuota {
	creds, err := readFireworksCredentials()
	if err != nil {
		return ProviderQuota{
			ID:        "fireworks",
			Name:      "Fireworks Nexus",
			UpdatedAt: time.Now(),
			Error:     err.Error(),
		}
	}
	return fetchFireworksQuotaWithCreds(client, fireworksAPIBase, creds)
}

func fetchFireworksQuotaWithCreds(client *http.Client, baseURL string, creds fireworksCredentials) ProviderQuota {
	q := ProviderQuota{
		ID:        "fireworks",
		Name:      "Fireworks Nexus",
		UpdatedAt: time.Now(),
	}
	plansBody, err := fireworksGet(client, baseURL, creds, "/accounts/"+url.PathEscape(creds.AccountID)+"/nexusPlans?pageSize=10")
	if err != nil {
		q.Error = err.Error()
		return q
	}
	plan, enterprise, err := fireworksCurrentPlan(plansBody)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	q.Plan = plan
	if enterprise {
		return q
	}
	usagePath := "/accounts/" + url.PathEscape(creds.AccountID) + "/users/" + url.PathEscape(creds.UserID) + "/nexusPlanUsage"
	usageBody, err := fireworksGet(client, baseURL, creds, usagePath)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	windows, err := fireworksMapUsage(usageBody)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	q.Windows = windows
	return q
}

func fireworksGet(client *http.Client, baseURL string, creds fireworksCredentials, path string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(baseURL, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+creds.Key)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("Fireworks Nexus rejected the key; run nexus login")
	case http.StatusTooManyRequests:
		return nil, errors.New("Fireworks Nexus rate limited; try again shortly")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func fireworksCurrentPlan(body []byte) (string, bool, error) {
	var resp fireworksPlansResp
	if err := json.Unmarshal(body, &resp); err != nil || resp.NexusPlans == nil {
		return "", false, errors.New("Fireworks Nexus returned an invalid response")
	}
	plans := *resp.NexusPlans
	var chosen *fireworksPlan
	for i := range plans {
		if plans[i].State == "ACTIVE" || plans[i].State == "CANCELING" {
			chosen = &plans[i]
			break
		}
	}
	if chosen == nil {
		for i := range plans {
			if plans[i].State != "ENDED" {
				chosen = &plans[i]
				break
			}
		}
	}
	if chosen == nil {
		return "", false, errors.New("no active Fireworks Nexus plan")
	}
	tier := strings.TrimSpace(chosen.Tier)
	switch tier {
	case "PRO":
		return "Nexus Pro", false, nil
	case "TEAMS":
		return "Nexus Team", false, nil
	case "ENTERPRISE":
		return "Nexus Enterprise", true, nil
	case "":
		return "Fireworks Nexus", false, nil
	default:
		return tier, false, nil
	}
}

func fireworksMapUsage(body []byte) ([]WindowQuota, error) {
	var resp fireworksUsageResp
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("Fireworks Nexus returned an invalid usage response")
	}
	if resp.RollingWindow == nil && resp.Monthly == nil {
		return nil, errors.New("Fireworks Nexus returned no usage windows")
	}
	var windows []WindowQuota
	session, ok, err := fireworksWindowQuota(resp.RollingWindow, "Session (5h)", fireworksSessionPeriod)
	if err != nil {
		return nil, err
	}
	if ok {
		windows = append(windows, session)
	}
	monthly, ok, err := fireworksWindowQuota(resp.Monthly, "Monthly", fireworksMonthlyPeriod)
	if err != nil {
		return nil, err
	}
	if ok {
		windows = append(windows, monthly)
	}
	return windows, nil
}

func fireworksWindowQuota(w *fireworksWindow, label string, fallbackPeriod int64) (WindowQuota, bool, error) {
	if w == nil {
		return WindowQuota{}, false, nil
	}
	if w.UsedPercent == nil {
		return WindowQuota{}, false, errors.New("Fireworks Nexus returned an invalid usage response")
	}
	percent := *w.UsedPercent
	if math.IsNaN(percent) || math.IsInf(percent, 0) {
		return WindowQuota{}, false, errors.New("Fireworks Nexus returned an invalid usage response")
	}
	percent = math.Min(100, math.Max(0, percent))

	start, startOK := fireworksTime(w.StartTime)
	end, endOK := fireworksTime(w.EndTime)
	period := fallbackPeriod
	if startOK && endOK && end.After(start) {
		period = int64(end.Sub(start).Seconds())
		if period < 1 {
			period = 1
		}
	}
	window := WindowQuota{
		Label:         label,
		Percent:       percent,
		Unit:          "%",
		PeriodSeconds: period,
	}
	if endOK {
		window.ResetsAt = end
	}
	return window, true, nil
}

func fireworksTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func readFireworksCredentials() (fireworksCredentials, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return fireworksCredentials{}, errors.New("nexus sign-in data unreadable; run nexus login")
	}
	return readFireworksCredentialsAt(home, os.Getenv("PATH"))
}

func readFireworksCredentialsAt(home, pathEnv string) (fireworksCredentials, error) {
	path, err := findNexusCommand(pathEnv, home)
	if err != nil {
		return fireworksCredentials{}, err
	}
	accountID, userID, expiresAt, err := readNexusIdentityAt(home)
	if err != nil {
		return fireworksCredentials{}, err
	}
	if !expiresAt.IsZero() && time.Now().After(expiresAt) {
		return fireworksCredentials{}, errors.New("nexus sign-in expired; run nexus login")
	}
	key, err := exportNexusKey(path)
	if err != nil {
		return fireworksCredentials{}, err
	}
	return fireworksCredentials{Key: key, AccountID: accountID, UserID: userID}, nil
}

func findNexusCommand(pathEnv, home string) (string, error) {
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, "nexus")
		if isExecutable(candidate) {
			return candidate, nil
		}
	}
	if home != "" {
		candidates := []string{filepath.Join(home, ".local", "bin", "nexus")}
		if runtime.GOOS == "darwin" {
			candidates = append(candidates, "/opt/homebrew/bin/nexus")
		}
		candidates = append(candidates, "/usr/local/bin/nexus", "/usr/bin/nexus")
		for _, candidate := range candidates {
			if isExecutable(candidate) {
				return candidate, nil
			}
		}
	}
	return "", errors.New("nexus CLI not found; install it and run nexus login")
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode()&0o111 != 0
}

func readNexusIdentityAt(home string) (string, string, time.Time, error) {
	path := filepath.Join(home, ".nexus", "minted-key.json")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > fireworksMaxIdentityBytes {
		return "", "", time.Time{}, errors.New("nexus sign-in data unreadable; run nexus login")
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > fireworksMaxIdentityBytes {
		return "", "", time.Time{}, errors.New("nexus sign-in data unreadable; run nexus login")
	}
	var minted struct {
		UserName  string `json:"userName"`
		ExpiresAt string `json:"expiresAt"`
	}
	if err := json.Unmarshal(data, &minted); err != nil {
		return "", "", time.Time{}, errors.New("nexus sign-in data unreadable; run nexus login")
	}
	accountID, userID, ok := parseNexusUserName(minted.UserName)
	if !ok {
		return "", "", time.Time{}, errors.New("nexus sign-in data unreadable; run nexus login")
	}
	var expiresAt time.Time
	if raw := strings.TrimSpace(minted.ExpiresAt); raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			expiresAt = parsed
		}
	}
	return accountID, userID, expiresAt, nil
}

func parseNexusUserName(raw string) (string, string, bool) {
	parts := strings.Split(strings.TrimSpace(raw), "/")
	if len(parts) != 4 || parts[0] != "accounts" || parts[2] != "users" {
		return "", "", false
	}
	if !validNexusSegment(parts[1]) || !validNexusSegment(parts[3]) {
		return "", "", false
	}
	return parts[1], parts[3], true
}

func validNexusSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	for _, r := range segment {
		allowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '@'
		if !allowed {
			return false
		}
	}
	return true
}

func exportNexusKey(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fireworksKeyExportTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "key", "export", "--stored-only")
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("nexus key export timed out")
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr := strings.ToLower(string(exitErr.Stderr))
			if strings.Contains(stderr, "keychain") || strings.Contains(stderr, "keyring") || strings.Contains(stderr, "secret service") {
				return "", errors.New("nexus could not access its credential store; allow access and retry")
			}
			return "", errors.New("nexus key export failed; run nexus login")
		}
		return "", errors.New("nexus key export failed")
	}
	key := strings.TrimSpace(string(out))
	if len(key) < fireworksMinKeyLen || len(key) > fireworksMaxKeyLen {
		return "", errors.New("nexus key export returned an invalid key; update nexus and run nexus login")
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return "", errors.New("nexus key export returned an invalid key; update nexus and run nexus login")
		}
	}
	return key, nil
}
