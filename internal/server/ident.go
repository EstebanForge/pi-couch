package server

import (
	"net/http"
	"strings"
)

// ADR-0016: tailscale serve injects the connecting tailnet peer's
// identity on every proxied request (vendored serve.go addTailscaleIdentityHeaders),
// stripping any client-forged copy first and omitting the headers for
// funnel traffic, non-tailnet sources and tagged nodes. The unix socket
// behind serve is the only listener that trusts it; the loopback TCP
// listener strips every Tailscale-* header so admission cannot be
// forged locally and stays token-gated.
//
// Admission is identity presence, matching the P1 decision that the
// tailnet is the boundary. Capability-scoped admission via
// Tailscale-App-Capabilities (ACL "app" grant + serve --accept-app-caps)
// is the documented hardening path if the tailnet ever outgrows personal
// devices; switching is a one-line change to this function.
const identityHeader = "Tailscale-User-Login"

// identityAdmitted reports whether the request carries a serve-injected
// tailnet identity. Anything absent or forged-adjacent admits nothing:
// the request falls through to the token check.
func identityAdmitted(r *http.Request) bool {
	return r.Header.Get(identityHeader) != ""
}

// stripTailscaleHeaders kills every client-supplied Tailscale-* header,
// in any casing or separator form, before the auth chain sees them.
// Runs on the TCP listener only; on the serve socket the header is the
// injected, trusted admission signal.
func stripTailscaleHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name := range r.Header {
			if strings.HasPrefix(strings.ToLower(name), "tailscale") {
				r.Header.Del(name)
			}
		}
		next.ServeHTTP(w, r)
	})
}
