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
	Order   []string `json:"order"`
}

type quotaSettingsResponse struct {
	Providers []quotas.ProviderInfo `json:"providers"`
	Enabled   []string              `json:"enabled"`
	Order     []string              `json:"order"`
}

func (a *app) quotaSettingsPath() (string, error) {
	if a.st == nil {
		return "", errors.New("store unavailable")
	}
	return filepath.Join(a.st.Dir(), quotaSettingsFile), nil
}

// readQuotaSettings returns enabled ids and the full display order.
// A missing file is the all-off default; unknown ids from an older
// build are dropped so the UI never offers a dead toggle.
func (a *app) readQuotaSettings() ([]string, []string, error) {
	path, err := a.quotaSettingsPath()
	if err != nil {
		return nil, nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, canonicalQuotaOrder(), nil
	}
	if err != nil {
		return nil, nil, err
	}
	var doc quotaSettings
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, nil, err
	}
	known := knownQuotaIDs()
	want := make(map[string]bool, len(doc.Enabled))
	for _, id := range doc.Enabled {
		if known[id] {
			want[id] = true
		}
	}
	enabled := []string{}
	for _, p := range quotas.SupportedProviders() {
		if want[p.ID] {
			enabled = append(enabled, p.ID)
		}
	}
	order := canonicalQuotaOrder()
	if doc.Order != nil {
		seen := make(map[string]bool, len(doc.Order))
		order = make([]string, 0, len(known))
		for _, id := range doc.Order {
			if known[id] && !seen[id] {
				seen[id] = true
				order = append(order, id)
			}
		}
		for _, id := range canonicalQuotaOrder() {
			if !seen[id] {
				order = append(order, id)
			}
		}
	}
	return enabled, order, nil
}

func (a *app) writeQuotaSettings(ids, order []string) ([]string, []string, error) {
	known := knownQuotaIDs()
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !known[id] {
			return nil, nil, errors.New("unknown provider: " + id)
		}
		want[id] = true
	}
	enabled := []string{}
	for _, p := range quotas.SupportedProviders() {
		if want[p.ID] {
			enabled = append(enabled, p.ID)
		}
	}
	if order == nil {
		_, order, err := a.readQuotaSettings()
		if err != nil {
			return nil, nil, err
		}
		return a.persistQuotaSettings(enabled, order)
	}
	seen := make(map[string]bool, len(order))
	clean := make([]string, 0, len(known))
	for _, id := range order {
		if !known[id] {
			return nil, nil, errors.New("unknown provider: " + id)
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	for _, id := range canonicalQuotaOrder() {
		if !seen[id] {
			clean = append(clean, id)
		}
	}
	return a.persistQuotaSettings(enabled, clean)
}

func (a *app) persistQuotaSettings(enabled, order []string) ([]string, []string, error) {
	path, err := a.quotaSettingsPath()
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(quotaSettings{Enabled: enabled, Order: order})
	if err != nil {
		return nil, nil, err
	}
	if err := store.WriteFileAtomic(path, b, 0o600); err != nil {
		return nil, nil, err
	}
	return enabled, order, nil
}

func canonicalQuotaOrder() []string {
	out := []string{}
	for _, p := range quotas.SupportedProviders() {
		out = append(out, p.ID)
	}
	return out
}

func knownQuotaIDs() map[string]bool {
	known := make(map[string]bool)
	for _, p := range quotas.SupportedProviders() {
		known[p.ID] = true
	}
	return known
}

func (a *app) quotaSettingsPayload() (quotaSettingsResponse, error) {
	enabled, order, err := a.readQuotaSettings()
	if err != nil {
		return quotaSettingsResponse{}, err
	}
	return quotaSettingsResponse{Providers: quotas.SupportedProviders(), Enabled: enabled, Order: order}, nil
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
	enabled, order, err := a.writeQuotaSettings(in.Enabled, in.Order)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, quotaSettingsResponse{Providers: quotas.SupportedProviders(), Enabled: enabled, Order: order})
}
