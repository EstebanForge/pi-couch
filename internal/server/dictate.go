package server

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"time"
)

// Sidecar clip ceiling: ~10 minutes of 16 kHz mono s16. Dictation clips
// are long-form sized; anything larger is a client bug.
const dictateMaxBytes = 20 << 20

// Batch Parakeet on CPU can transcribe slower than realtime near the
// clip ceiling, so the relay must outwait the worst 10-minute case.
var dictateClient = &http.Client{Timeout: 900 * time.Second}

// apiDictateGet is the composer's probe: 200 means the mic may render,
// 404 (disabled) means it must not.
func (a *app) apiDictateGet(w http.ResponseWriter, r *http.Request) {
	if a.dictateAddr == "" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true})
}

// apiDictatePost relays a 16 kHz mono WAV body to the sidecar and passes
// its status and body through untouched, so the client sees the same
// contract the sidecar defines.
func (a *app) apiDictatePost(w http.ResponseWriter, r *http.Request) {
	if a.dictateAddr == "" {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, dictateMaxBytes))
	if err != nil {
		http.Error(w, "clip too large", http.StatusRequestEntityTooLarge)
		return
	}
	// config carries a bare host:port (it matches the systemd unit's
	// -addr); NewRequest needs a scheme, so add the loopback default.
	addr := a.dictateAddr
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, addr+"/transcribe", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "bad sidecar address", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "audio/wav")
	resp, err := dictateClient.Do(req)
	if err != nil {
		http.Error(w, "dictation backend unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		http.Error(w, "dictation backend error", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(out)
}
