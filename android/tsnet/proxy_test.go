package tsbridge

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTokenInjection(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(200)
	}))
	defer up.Close()
	u, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	var tok atomic.Value
	tok.Store("sekrit")
	rp := newReverseProxy(u, http.DefaultTransport, &tok)
	rec := httptest.NewRecorder()
	rp.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if got != "Bearer sekrit" {
		t.Fatalf("upstream Authorization = %q, want Bearer sekrit", got)
	}
}

func TestNoTokenNoHeader(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(200)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	var tok atomic.Value // never stored: identity-only mode, no header
	rp := newReverseProxy(u, http.DefaultTransport, &tok)
	rec := httptest.NewRecorder()
	rp.ServeHTTP(rec, httptest.NewRequest("GET", "/api/sessions", nil))
	if got != "" {
		t.Fatalf("upstream saw Authorization %q with no token set", got)
	}
}

func TestEncodingPassthrough(t *testing.T) {
	var gotAE string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAE = r.Header.Get("Accept-Encoding")
		w.WriteHeader(200)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableCompression = true
	rp := newReverseProxy(u, tr, &atomic.Value{})
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	rp.ServeHTTP(rec, req)
	if gotAE != "gzip" {
		t.Fatalf("upstream Accept-Encoding = %q, want untouched gzip", gotAE)
	}
}

func TestFlushImmediate(t *testing.T) {
	u, _ := url.Parse("https://upstream.example")
	rp := newReverseProxy(u, http.DefaultTransport, &atomic.Value{})
	if rp.FlushInterval != -1 {
		t.Fatalf("FlushInterval = %v, want -1 (unbuffered for SSE)", rp.FlushInterval)
	}
}

func TestStartRejectsBadUpstream(t *testing.T) {
	dir := t.TempDir()
	for _, up := range []string{"http://insecure.example", "not a url", "https://"} {
		if _, err := Start(dir, "h", up, 7831); err == nil {
			t.Fatalf("Start(%q) succeeded, want upstream error", up)
		} else if !strings.Contains(err.Error(), "upstream") {
			t.Fatalf("Start(%q) error %q, want upstream wording", up, err)
		}
	}
}

func TestStartPortTaken(t *testing.T) {
	dir := t.TempDir()
	held := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer held.Close()
	_, port, ok := strings.Cut(held.URL, "http://127.0.0.1:")
	if !ok {
		t.Fatalf("cannot parse port from %s", held.URL)
	}
	var p int
	for _, c := range port {
		if c < '0' || c > '9' {
			break
		}
		p = p*10 + int(c-'0')
	}
	if _, err := Start(dir, "h", "https://up.example:1", p); err == nil {
		t.Fatal("Start on taken port succeeded")
	} else if !strings.Contains(err.Error(), "proxy port") {
		t.Fatalf("error %q, want proxy-port wording", err)
	}
}

func TestSetTokenAndProxyURLBeforeStart(t *testing.T) {
	SetToken("x")
	if State() != "NotStarted" {
		t.Fatalf("State before Start = %q", State())
	}
	if LoginURL() != "" {
		t.Fatal("LoginURL before Start must be empty")
	}
	if ProxyURL() != "" {
		t.Fatal("ProxyURL before Start must be empty")
	}
	Stop() // must not panic when nothing is running
}

func TestErrorBodyNamesTunnel(t *testing.T) {
	// Upstream that refuses: the 502 body must say it is a tunnel error
	// so the SPA's error card can tell tunnel-down from serve-down.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	up.Close() // dead upstream
	u, _ := url.Parse(up.URL)
	rp := newReverseProxy(u, http.DefaultTransport, &atomic.Value{})
	rec := httptest.NewRecorder()
	rp.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", rec.Code)
	}
	b, _ := io.ReadAll(rec.Body)
	if !strings.Contains(string(b), "tunnel error") {
		t.Fatalf("body %q, want tunnel-error wording", b)
	}
}
