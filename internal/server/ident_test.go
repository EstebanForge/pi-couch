package server

import (
	"mime"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The two ADR-0016 listener chains, composed exactly as Run wires them.
func tcpChain(a *app) http.Handler  { return stripTailscaleHeaders(a.auth(a.routes())) }
func sockChain(a *app) http.Handler { return a.auth(a.routes()) }

func capsHeader(t *testing.T, caps string) string {
	t.Helper()
	return mime.QEncoding.Encode("utf-8", caps)
}

func identApp(t *testing.T) *app {
	t.Helper()
	a, _, _ := streamTestApp(t)
	a.accessToken = "tok"
	return a
}

func getAPI(h http.Handler, hdr, val string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	req.Host = "attd-zenless.chimera-locrian.ts.net:48443"
	if hdr != "" {
		req.Header.Set(hdr, val)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestIdentityAdmitsOnSocketChain(t *testing.T) {
	a := identApp(t)
	h := sockChain(a)
	rec := getAPI(h, "Tailscale-User-Login", "estebancuevas@gmail.com")
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("identity-admitted request denied: %d", rec.Code)
	}
}

func TestForgedIdentityStrippedOnTCPChain(t *testing.T) {
	a := identApp(t)
	h := tcpChain(a)
	rec := getAPI(h, "Tailscale-User-Login", "estebancuevas@gmail.com")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("forged identity on TCP = %d, want 401", rec.Code)
	}
}

func TestEmptyIdentityFailsClosed(t *testing.T) {
	a := identApp(t)
	h := sockChain(a)
	rec := getAPI(h, "Tailscale-User-Login", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty identity header = %d, want 401", rec.Code)
	}
}

func TestCapsHeaderAloneDoesNotAdmit(t *testing.T) {
	a := identApp(t)
	h := sockChain(a)
	// The app-caps header is not an admission signal in the identity
	// design; only the injected login header admits.
	rec := getAPI(h, "Tailscale-App-Capabilities", capsHeader(t, `{"estebanforge.com/cap/couch-pi":[{}]}`))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("app-caps without identity = %d, want 401", rec.Code)
	}
}

func TestTokenStillWorksThroughBothChains(t *testing.T) {
	a := identApp(t)
	for name, h := range map[string]http.Handler{"tcp": tcpChain(a), "socket": sockChain(a)} {
		req := httptest.NewRequest(http.MethodGet, "/api/version", nil)
		req.Host = "attd-zenless.chimera-locrian.ts.net:48443"
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusUnauthorized {
			t.Fatalf("%s: tokened request denied: %d", name, rec.Code)
		}
	}
}

func TestTailscaleVariantHeadersStripped(t *testing.T) {
	a := identApp(t)
	h := tcpChain(a)
	// Separator variant survives Go's canonicalization as its own key;
	// the strip loop must still kill it (Get never sees it, but the
	// header must not ride into handlers).
	req := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	req.Header.Set("Tailscale_User_Login", "attacker@evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if _, ok := req.Header["Tailscale_User_Login"]; ok {
		t.Fatal("underscore-variant Tailscale header survived the strip")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("variant header on TCP = %d, want 401", rec.Code)
	}
}
