// Package tsbridge is the ADR-0015 seam: one Go process owning the
// embedded tsnet node and the reverse proxy the WebView talks to.
//
// The proxy binds a fixed loopback port so the WebView origin stays
// stable across launches, injects the configured bearer token when one
// is set (ADR-0016: empty by default, admission rides tailnet
// identity), flushes every chunk (SSE), and dials only the pinned
// upstream through the tailnet. Kotlin only starts and stops it.
package tsbridge

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	_ "tailscale.com/net/netmon/androidbind" // SELinux-safe getifaddrs (tailscale #17311 patch)
	"tailscale.com/tsnet"
)

var (
	mu        sync.Mutex
	srv       *tsnet.Server
	px        *http.Server
	pxAddr    string
	token     atomic.Value // string
	startOnce sync.Once
)

// Start boots the node and the proxy. stateDir holds tailscaled state
// (app-private); port is the settings-configured fixed loopback port;
// hostname is the tailnet device name; upstream is the pinned
// https://…ts.net:PORT base URL. Re-calling Start while running is a
// no-op that returns the live proxy address.
func Start(stateDir, hostname, upstream string, port int) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if srv != nil {
		return pxAddr, nil
	}
	startOnce.Do(func() {
		// logpolicy.LogsDir panics on android: no GOOS case matches,
		// UserCacheDir errors, Getwd is "/", TMPDIR is unset. This build
		// carries ts_omit_logtail, which compiles that path out; the
		// env var covers any other LogsDir caller. Android discards Go
		// stderr, so a panic would die as a bare runtime.raise SIGABRT:
		// trap fd 2 (truncated each boot) to keep panics diagnosable.
		f, err := os.Create(stateDir + "/stderr.log")
		if err == nil {
			unix.Dup3(int(f.Fd()), 2, 0)
		}
		os.Setenv("TS_LOGS_DIR", stateDir)
	})
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return "", fmt.Errorf("state dir: %w", err)
	}
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("upstream must be an absolute https URL, got %q", upstream)
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", fmt.Errorf("proxy port %d: %w (pick another in settings)", port, err)
	}

	s := &tsnet.Server{
		Dir:      stateDir,
		Hostname: hostname,
		// Default Logf (stderr) is kept: the fd-2 trap captures tsnet's
		// own lines, and silencing them here cost a diagnosis session.
	}
	if err := s.Start(); err != nil {
		ln.Close()
		return "", fmt.Errorf("tsnet: %w", err)
	}

	var tr http.RoundTripper = http.DefaultTransport.(*http.Transport).Clone()
	if hc := s.HTTPClient(); hc != nil && hc.Transport != nil {
		tr = hc.Transport
	}
	if tt, ok := tr.(*http.Transport); ok {
		c := tt.Clone()
		c.DisableCompression = true // pass Accept-Encoding/Content-Encoding untouched
		tr = c
	}

	rp := newReverseProxy(u, tr, &token)
	pxAddr = "http://" + ln.Addr().String()
	px = &http.Server{Handler: rp, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		// Serve returns when Stop closes the listener; nothing to do.
		_ = px.Serve(ln)
	}()
	srv = s
	return pxAddr, nil
}

// newReverseProxy builds the pinned upstream proxy. Transport is
// injected so tests can run it on the desktop without a tailnet.
func newReverseProxy(upstream *url.URL, tr http.RoundTripper, tok *atomic.Value) *httputil.ReverseProxy {
	rp := &httputil.ReverseProxy{
		Transport: tr,
		// SSE frames must reach the WebView as they arrive.
		FlushInterval: -1,
	}
	rp.Rewrite = func(pr *httputil.ProxyRequest) {
		pr.SetURL(upstream)
		if t, ok := tok.Load().(string); ok && t != "" {
			pr.Out.Header.Set("Authorization", "Bearer "+t)
		}
	}
	// Decision 8: surface upstream failure as a visible 502, never a
	// silent empty page the SPA could mistake for its own state.
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprintf(w, "couch-pi tunnel error: %v\n", err)
	}
	return rp
}

// SetToken stores an optional bearer token the proxy injects upstream.
// ADR-0016: embedded mode authenticates by tailnet identity and leaves
// it empty; the injection path survives for rollback and manual setups.
func SetToken(t string) { token.Store(t) }

// State returns the tsnet backend state string.
func State() string {
	mu.Lock()
	defer mu.Unlock()
	if srv == nil {
		return "NotStarted"
	}
	lc, err := srv.LocalClient()
	if err != nil {
		return "StatusError:" + err.Error()
	}
	st, err := lc.Status(context.Background())
	if err != nil {
		return "StatusError:" + err.Error()
	}
	return st.BackendState
}

// LoginURL returns the pending auth URL, or "" when not needed.
// AuthURL appears seconds after Start, so poll this.
func LoginURL() string {
	mu.Lock()
	defer mu.Unlock()
	if srv == nil {
		return ""
	}
	lc, err := srv.LocalClient()
	if err != nil {
		return ""
	}
	st, err := lc.Status(context.Background())
	if err != nil {
		return ""
	}
	if st.BackendState == "NeedsLogin" {
		return st.AuthURL
	}
	return ""
}

// ProxyURL returns the loopback base URL the WebView should load.
func ProxyURL() string {
	mu.Lock()
	defer mu.Unlock()
	return pxAddr
}

// Stop tears the proxy and the node down, keeping the state dir so
// the next Start reconnects without a browser step.
func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if px != nil {
		px.Close()
		px = nil
	}
	if srv != nil {
		srv.Close()
		srv = nil
	}
	pxAddr = ""
}

// SignOut stops everything and wipes the node identity from disk.
func SignOut(stateDir string) {
	Stop()
	mu.Lock()
	defer mu.Unlock()
	os.RemoveAll(stateDir)
}
