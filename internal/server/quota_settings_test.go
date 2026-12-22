package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EstebanForge/pi-couch/internal/quotas"
	"github.com/EstebanForge/pi-couch/internal/store"
)

func quotasSupportedIDs() []string {
	var ids []string
	for _, p := range quotas.SupportedProviders() {
		ids = append(ids, p.ID)
	}
	return ids
}

func quotaSettingsTestApp(t *testing.T) *app {
	t.Helper()
	st, err := store.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &app{st: st}
}

func TestQuotaSettingsDefaultAllOff(t *testing.T) {
	a := quotaSettingsTestApp(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quotas/settings", nil)
	a.apiQuotaSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var out quotaSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Providers) != len(quotasSupportedIDs()) {
		t.Fatalf("providers %+v", out.Providers)
	}
	if len(out.Enabled) != 0 {
		t.Fatalf("default enabled must be empty, got %v", out.Enabled)
	}
	if strings.Join(out.Order, ",") != strings.Join(quotasSupportedIDs(), ",") {
		t.Fatalf("default order %v", out.Order)
	}
}

func TestQuotaSettingsSavePersistsAndOrders(t *testing.T) {
	a := quotaSettingsTestApp(t)
	body := `{"enabled":["zai","claude"],"order":["zai","claude","fireworks"]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/quotas/settings", strings.NewReader(body))
	a.apiQuotaSettingsSave(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	var saved quotaSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if strings.Join(saved.Enabled, ",") != "claude,zai" {
		t.Fatalf("enabled order %v", saved.Enabled)
	}
	if saved.Order[0] != "zai" || saved.Order[1] != "claude" || saved.Order[2] != "fireworks" {
		t.Fatalf("saved order %v", saved.Order)
	}

	// A fresh app over the same store must read the file back.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/quotas/settings", nil)
	a.apiQuotaSettings(rec, req)
	var out quotaSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.Enabled, ",") != "claude,zai" {
		t.Fatalf("persisted enabled %v", out.Enabled)
	}
	if out.Order[0] != "zai" || out.Order[1] != "claude" {
		t.Fatalf("persisted order %v", out.Order)
	}
}

func TestQuotaSettingsRejectsUnknownProvider(t *testing.T) {
	a := quotaSettingsTestApp(t)
	for _, body := range []string{`{"enabled":["nope"]}`, `{"enabled":[],"order":["nope"]}`} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/quotas/settings", strings.NewReader(body))
		a.apiQuotaSettingsSave(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status %d", body, rec.Code)
		}
	}
}
