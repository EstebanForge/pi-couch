package server

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"
)

// Sidecar clip ceiling: ~10 minutes of 16 kHz mono s16. Dictation clips
// are long-form sized; anything larger is a client bug.
const dictateMaxBytes = 20 << 20

// Batch Parakeet on CPU can transcribe slower than realtime near the
// clip ceiling, so the relay must outwait the worst 10-minute case.
var dictateClient = &http.Client{Timeout: 900 * time.Second}

// Gemini text cleanup is a single small request; 20s outwaits any
// flash-tier response and keeps the phone's transcribing wait bounded.
var dictateEnhanceClient = &http.Client{Timeout: 20 * time.Second}

//go:embed dictate-prompt-template.md
var dictatePromptTemplate []byte

// dictateEnhancer polishes Parakeet transcripts through one Gemini text
// call (ADR-0019): only transcript text leaves the machine, never
// audio. Any failure falls back to the raw transcript upstream.
type dictateEnhancer struct {
	client *http.Client
	base   string
	model  string
	prompt string
	key    string
}

// newDictateEnhancer loads (and on first use writes) the prompt file.
// An existing file is never touched: it may be user-customized. Errors
// disable enhancement at boot, they never break dictation.
func newDictateEnhancer(model, promptPath, key string) (*dictateEnhancer, error) {
	if key == "" {
		return nil, errors.New("GEMINI_API_KEY not set")
	}
	if model == "" {
		return nil, errors.New("enhance_model empty")
	}
	raw, err := os.ReadFile(promptPath)
	if errors.Is(err, fs.ErrNotExist) {
		raw = dictatePromptTemplate
		// Disk write is best effort: an unwritable dir still leaves the
		// template active in memory.
		_ = os.WriteFile(promptPath, dictatePromptTemplate, 0o644)
	} else if err != nil {
		return nil, fmt.Errorf("read %s: %w", promptPath, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, errors.New("prompt file blank")
	}
	return &dictateEnhancer{
		client: dictateEnhanceClient,
		base:   "https://generativelanguage.googleapis.com/v1beta",
		model:  model,
		prompt: string(raw),
		key:    key,
	}, nil
}

// polish sends one text cleanup call. thinkingLevel MINIMAL is the
// floor on 3.x models: thinkingBudget 0 is rejected with 400 by
// gemini-3.5-flash-lite and no OFF level exists.
func (e *dictateEnhancer) polish(ctx context.Context, text string) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": e.prompt}}},
		"contents":          []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": text}}}},
		"generationConfig": map[string]any{
			"temperature":    0,
			"thinkingConfig": map[string]any{"thinkingLevel": "MINIMAL"},
		},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.base+"/models/"+e.model+":generateContent", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", e.key)
	resp, err := e.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gemini status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if len(out.Candidates) == 0 {
		return "", errors.New("gemini returned no candidates")
	}
	var b strings.Builder
	for _, part := range out.Candidates[0].Content.Parts {
		b.WriteString(part.Text)
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", errors.New("gemini returned empty text")
	}
	return b.String(), nil
}

// apiDictateGet is the composer's probe: 200 means the mic may render,
// 404 (disabled) means it must not. The enhance flag tells the client
// whether a polish pass exists after transcription.
func (a *app) apiDictateGet(w http.ResponseWriter, r *http.Request) {
	if a.dictateAddr == "" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "enhance": a.dictateEnhance != nil})
}

// apiDictatePost relays a 16 kHz mono WAV body to the sidecar and
// passes its status and body through untouched, so the client sees the
// same contract the sidecar defines. Polish is a separate endpoint.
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

// apiDictatePolish runs the enhancer over a finished transcript. The
// client calls it after the raw text has landed, so the phases are
// visible and a failure keeps the raw text (ADR-0019 amendment).
// 404 means enhancement is off: the client must skip the polish UI.
func (a *app) apiDictatePolish(w http.ResponseWriter, r *http.Request) {
	if a.dictateEnhance == nil {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "transcript too large"})
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(body, &in) != nil || strings.TrimSpace(in.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty transcript"})
		return
	}
	text, err := a.dictateEnhance.polish(r.Context(), in.Text)
	if err != nil {
		a.logger.Warn("dictate enhance failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "polish failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}
