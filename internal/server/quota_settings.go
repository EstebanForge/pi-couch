package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/EstebanForge/pi-couch/internal/quotas"
	"github.com/EstebanForge/pi-couch/internal/store"
)

const quotaSettingsFile = "quota-providers.json"

type quotaSettings struct {
	Enabled []string `json:"enabled"`
}

type quotaSettingsResponse struct {
	Providers []quotas.ProviderInfo `json:"providers"`
	Enabled   []string              `json:"enabled"`
}

func (a *app) quotaSettingsPath() (string, error) {
	if a.st == nil {
		return "", errors.New("store unavailable")
	}
	return filepath.Join(a.st.Dir(), quotaSettingsFile), nil
}

// readQuotaSettings returns the enabled provider ids in supported
// order. A missing file is the all-off default; unknown ids from an
// older build are dropped so the UI never offers a dead toggle.
func (a *app) readQuotaSettings() ([]string, error) {
	path, err := a.quotaSettingsPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var doc quotaSettings
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(doc.Enabled))
	for _, id := range doc.Enabled {
		want[id] = true
	}
	out := []string{}
	for _, p := range quotas.SupportedProviders() {
		if want[p.ID] {
			out = append(out, p.ID)
		}
	}
	return out, nil
}

func (a *app) writeQuotaSettings(ids []string) ([]string, error) {
	known := make(map[string]bool)
	for _, p := range quotas.SupportedProviders() {
		known[p.ID] = true
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !known[id] {
			return nil, errors.New("unknown provider: " + id)
		}
		want[id] = true
	}
	out := []string{}
	for _, p := range quotas.SupportedProviders() {
		if want[p.ID] {
			out = append(out, p.ID)
		}
	}
	path, err := a.quotaSettingsPath()
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(quotaSettings{Enabled: out})
	if err != nil {
		return nil, err
	}
	if err := store.WriteFileAtomic(path, b, 0o600); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *app) quotaSettingsPayload() (quotaSettingsResponse, error) {
	enabled, err := a.readQuotaSettings()
	if err != nil {
		return quotaSettingsResponse{}, err
	}
	return quotaSettingsResponse{Providers: quotas.SupportedProviders(), Enabled: enabled}, nil
}

func (a *app) apiQuotaSettings(w http.ResponseWriter, _ *http.Request) {
	payload, err := a.quotaSettingsPayload()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "quota settings unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (a *app) apiQuotaSettingsSave(w http.ResponseWriter, r *http.Request) {
	var in quotaSettings
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad body"})
		return
	}
	enabled, err := a.writeQuotaSettings(in.Enabled)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, quotaSettingsResponse{Providers: quotas.SupportedProviders(), Enabled: enabled})
}
