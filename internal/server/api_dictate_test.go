package server

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// wav16k builds a minimal 16 kHz mono s16le WAV carrying n samples.
func wav16k(n int) []byte {
	dataLen := n * 2
	b := make([]byte, 44+dataLen)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], uint32(36+dataLen))
	copy(b[8:12], "WAVE")
	copy(b[12:16], "fmt ")
	binary.LittleEndian.PutUint32(b[16:20], 16)
	binary.LittleEndian.PutUint16(b[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(b[22:24], 1) // mono
	binary.LittleEndian.PutUint32(b[24:28], 16000)
	binary.LittleEndian.PutUint32(b[28:32], 32000)
	binary.LittleEndian.PutUint16(b[32:34], 2)
	binary.LittleEndian.PutUint16(b[34:36], 16)
	copy(b[36:40], "data")
	binary.LittleEndian.PutUint32(b[40:44], uint32(dataLen))
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint16(b[44+i*2:], uint16(i%3000))
	}
	return b
}

// fakeSidecar answers /transcribe with a fixed transcript and records what
// the proxy actually sent.
func fakeSidecar(t *testing.T, status int, body string, gotLen *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transcribe" {
			http.Error(w, "no such route", http.StatusNotFound)
			return
		}
		b := make([]byte, 1<<20)
		n, _ := r.Body.Read(b)
		if gotLen != nil {
			*gotLen = n
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func dictateApp(t *testing.T, sidecar string) (*app, http.Handler) {
	t.Helper()
	a, _, h := streamTestApp(t)
	a.accessToken = "tok"
	a.dictateAddr = sidecar
	return a, h
}

func dictateReq(t *testing.T, a *app, h http.Handler, method string, body []byte) *httptest.ResponseRecorder {
	return dictateReqAt(t, a, h, method, "/api/dictate", body)
}

func dictateReqAt(t *testing.T, a *app, h http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	req.Host = "127.0.0.1:8090"
	if a.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.accessToken)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDictateProbeDisabled(t *testing.T) {
	a, _, h := streamTestApp(t)
	rec := dictateReq(t, a, h, http.MethodGet, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code %d, want 404", rec.Code)
	}
}

func TestDictateProbeEnabled(t *testing.T) {
	a, h := dictateApp(t, "http://127.0.0.1:1")
	rec := dictateReq(t, a, h, http.MethodGet, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d, want 200", rec.Code)
	}
	var probe struct {
		Enabled bool `json:"enabled"`
		Enhance bool `json:"enhance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
		t.Fatalf("probe %s: %v", rec.Body.String(), err)
	}
	if !probe.Enabled || probe.Enhance {
		t.Fatalf("probe %+v, want enabled true enhance false", probe)
	}
}

func TestDictateRelay(t *testing.T) {
	var got int
	srv := fakeSidecar(t, http.StatusOK, `{"text":"hello there"}`, &got)
	defer srv.Close()
	a, h := dictateApp(t, srv.URL)
	rec := dictateReq(t, a, h, http.MethodPost, wav16k(100))
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != `{"text":"hello there"}` {
		t.Fatalf("body %s", rec.Body.String())
	}
	if got != 100*2+44 {
		t.Fatalf("sidecar got %d bytes, want full wav", got)
	}
}

func TestDictateBadWavRelayed(t *testing.T) {
	srv := fakeSidecar(t, http.StatusUnsupportedMediaType, "want 16kHz mono s16", nil)
	defer srv.Close()
	a, h := dictateApp(t, srv.URL)
	rec := dictateReq(t, a, h, http.MethodPost, []byte("junk"))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code %d, want 415", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "16kHz") {
		t.Fatalf("body %s", rec.Body.String())
	}
}

func TestDictateBackendDown(t *testing.T) {
	a, h := dictateApp(t, "http://127.0.0.1:1")
	rec := dictateReq(t, a, h, http.MethodPost, wav16k(10))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code %d, want 502", rec.Code)
	}
}
