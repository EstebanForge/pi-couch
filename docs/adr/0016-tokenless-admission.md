# ADR-0016: Tokenless device admission via serve-injected identity on the serve socket

Date: 2026-12-05
Status: Accepted (Esteban, 2026-12-05: "go", on the peer consult and the live serve.go verification). Amended same day, before first release: the admission signal switched from ACL-granted `Tailscale-App-Capabilities` to plain identity presence (`Tailscale-User-Login`) after Esteban rejected the admin-console grant step — rex asks nothing beyond the browser login, and neither does this now. Decision 7's rollback is unchanged.
Amends: 0015 (decisions 3 and 6)
Related: 0001, 0011, rex-findings.md (rex's identity-based admission as the UX model)

## Context

ADR-0015 gave the Android app an embedded tsnet node so it joins the tailnet as its own device, but kept the ADR-0001-era bearer token as the credential: the user pastes `PICOUCH_ACCESS_TOKEN` into the phone once. rex, the multiplexer this machine already dogfoods, asks for nothing after its OAuth browser flow — admission rides tailnet identity. The token paste is the one piece of friction left in embedded mode, and a shared secret that never rotates is also the weaker security model: per-device revocation is impossible with one env-file token.

The premise that forced the token turns out to be wrong. `tailscale serve` is not identity-blind: in HTTP proxy mode it injects `Tailscale-User-Login`, `Tailscale-User-Name`, `Tailscale-Profile-Pic` and — when the serve mount carries `--accept-app-caps` — `Tailscale-App-Capabilities`, a Q-encoded JSON map of the ACL-granted capabilities of the connecting tailnet peer. Client-forged copies are stripped before injection (ipn/ipnlocal/serve.go:1169-1275 in the vendored v1.106.4 tree; the live daemon 1.104.7 documents both unix socket targets and `--accept-app-caps`). The tailnet control plane already knows which node is knocking; the server never needed the token to learn it.

Constraints that shape the answer: the P1 boundary stays — the server keeps loopback-only TCP and tailscale serve as the only doors, with no extra auth layer; desktop web users keep their origin (PWA, web push, localStorage live on the 48443 serve hostname); the token path must survive for rollback, the pi bridge, and local tools.

## Decisions

1. **Admission signal is the serve-injected `Tailscale-User-Login` header.** A request is identity-admitted when the header is present and non-empty. Serve injects it for every untagged tailnet peer on non-funnel traffic and strips client-forged copies before injection (ipn/ipnlocal/serve.go `addTailscaleIdentityHeaders`); funnel traffic, non-tailnet sources and tagged nodes get no header, so all of those fail closed into the token check. No ACL grant, no serve flag, no admin-console step — ever. The capability-scoped alternative (`Tailscale-App-Capabilities` + `--accept-app-caps` + an ACL `app` grant) remains the documented hardening path for a tailnet that outgrows personal devices; switching is a one-line change to `identityAdmitted`.

2. **The header is trusted only on a unix socket.** The server gains a second listener — `identity_socket` in config.toml — serving the same routes behind a 0600 unix socket in the store dir; `tailscale serve` targets it with `unix:`. Only that listener's chain consults the cap header. The loopback TCP listener **strips every `Tailscale-*` header** (any casing/separator) before auth, so a local process can never forge admission on it and the token remains its gate.

3. **The token path is untouched and composes.** auth becomes `tokenOK || identityAdmitted`: cookie/bearer clients (pi bridge, curl, manual-URL WebView, pre-0016 phones) keep working everywhere, through both listeners.

4. **Reachability is the ACL's job, admission is identity presence.** Who can open a connection to `attd-zenless:48443` at all is decided by the existing tailnet reachability rules — unchanged. Given reachability, an untagged member request is admitted by identity presence (decision 1). Revocation is the Tailscale admin console's disable-node or a reachability-rule change — WireGuard drops immediately, no secret to rotate. Desktop browsers coming through serve are tailnet members too and get admitted the same way; on a personal tailnet this matches the P1 "tailnet is the boundary" decision exactly.

5. **`/api/exec` stays token-gated.** A shell endpoint never opens via mere tailnet membership. If phone-side exec ever ships, it gets its own capability value (`{"exec": true}`) granted deliberately per device.

6. **Embedded mode drops the token.** The Android embedded flow removes the token field, the `SetToken` call and the proxy's blank-token gate (added 2026-12-05 for the missing-token 401 bug); a 401 from the server surfaces as the error card, which under a non-member or tagged-node source is the truthful message. Manual-URL mode keeps the token cookie path unchanged. ADR-0015 decision 3's "embedded mode REQUIRES a token" is superseded: embedded mode requires a tailnet-granted device instead.

7. **Rollback is one command.** `tailscale serve --bg --https=48443 http://127.0.0.1:8090` repoints serve at the TCP listener; the token path never went away, so any client keeps working.

## Consequences

- Trust root moves from an env-file secret to the tailnet account: node-key expiry, device approval and admin-console revocation become the security levers; 2FA on the tailnet account matters more than it did.
- Identity admission is presence-based: any untagged member that reachability rules let through is admitted. The capability-scoped path (decision 1's hardening note) is how per-device admission returns if that ever needs tightening.
- serve version coupling is now a compatibility contract: identity headers are emitted by tailscaled at serve time; a serve build without them silently falls back to token-only auth (fail closed, not fail open).
- Funnel traffic never carries the cap header (serve.go:1241) — a future funnel door would fall back to the token, which is the right failure.
- The unix socket is the trust boundary for admission: its 0600 mode is load-bearing, checked at open time; a stale socket file is removed before bind.
- The restart gap (serve 502s when the socket is absent, same as TCP today) is unchanged behavior.
- Config gains `identity_socket`; leaving it empty keeps the pre-0016 topology exactly.
