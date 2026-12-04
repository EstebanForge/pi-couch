# ADR-0014: rex as a second driver

Date: 2026-12-04
Status: Accepted (Esteban, 2026-12-04, on the probe findings in docs/rex-findings.md)
Amends: ADR-0011 (one driver). Related: ADR-0012 (paste verb), ADR-0007 (bridge), docs/rex-findings.md.

## Context

ADR-0011 locked hc as the only driver and deleted the seam, because herdr-classic was retiring and every dual path was debt. Rex is not herdr: it is Superlogical's terminal multiplexer, alive and installed on this machine (1.0.1, personal server, api revision 31), and the probe spike verified its whole protocol against the live server instead of docs.

The probes closed every gap the 2026-12-04 assessment called unknown. The control plane is a WebSocket (`/api/control`, subprotocol `rex.control.v1`) with a hello/welcome envelope, id-correlated requests, server-pushed events, and per-connection attachment. The terminal stream is an all-binary WebSocket (`rex.data.terminal.v1`): 17-byte HELLO with a 16-byte ticket, 32-byte WELCOME carrying a resume token and channel nonce, a GHOSTSNP snapshot frame, then raw PTY deltas that xterm.js renders directly. Sessions, labels, ownership, resize, write/format/close and the OSC 7501 status flow all mapped to Couch Pi's needs with no pi-side changes. The unofficial `rex-client` Rust crate documents the same framing and matched every probe.

What rex does not have: the herdr-app document (spaces), a writer-attach equivalent (the paste verb is `terminal.write` with no appended Enter), `REX_SESSION` in API-created blocks (`REX_BLOCK` + `TERM_PROGRAM=rex` are there), and any per-connection stream close on block death (`block_closed` rides the control events instead). The personal server self-stops about 10 seconds after its last session and connection unless started explicitly, so a persistent client connection is what keeps it up.

## Decision

1. **Two drivers, one at a time.** Rex is the second driver. `driver = "hc"` stays the default, `driver = "rex"` selects rex, and one process still speaks to exactly one multiplexer. The stale-`herdr` refusal keeps its migration hint unchanged.
2. **The seam is an interface at the server boundary.** The server consumes a driver interface; the shared wire vocabulary (`Terminal`, `Agent`, `DrivenInfo`, `PaneRead`, `Space` and friends) moves out of `internal/hc` into a neutral package both drivers speak. hc keeps its internals untouched; a rex build changes no hc behavior. The seam stays minimal: only what the server already calls, no speculative surface.
3. **Transport.** Rex runs over its personal server's unix socket (`$XDG_RUNTIME_DIR/rex/server.sock`, `rex_socket` config override mirrors `hc_socket`). One control WebSocket per process plus per-view data streams. WebSocket framing comes from `github.com/coder/websocket` (the maintained continuation of nhooyr, context-aware, custom net dialing for unix sockets) — the third dependency after fsnotify and webpush-go, justified because hand-rolling RFC 6455 client framing is permanent debt.
4. **Identity and labels.** `pi.session` rides rex block labels (`session.set_block_label`, 128-char cap, far above session-file-path length). The bridge extension gates on `REX_BLOCK` / `TERM_PROGRAM=rex` the way it gates on `HC_TERMINAL_ID` today.
5. **Status.** The quad maps from rex `program_status` records (pi's native OSC 7501, colon pairs, msg server-decoded): working/done/blocked/error as hc reports them, with the same first-paint gate — no first prompt until the first status report lands.
6. **Panes.** A pane view bootstraps from `terminal.format {"format":"vt"}` and then relays raw VT delta frames to the phone's xterm. The GHOSTSNP snapshot is ignored (never decoded). Dead-pane detection rides the `block_closed` control event, since the data stream carries no close.
7. **No spaces under rex.** `GET /api/spaces` returns an empty list, a rex create stays folder-only (ADR-0013 inference still applies for resumes), and the SPA hides the spaces sheet when the driver is rex. Rex clients list server sessions natively; Couch Pi does not recreate a tree it cannot write.
8. **Test surface.** Rex gets in-package integration tests against a fake rex server (control + data). The Chromium mobile E2E keeps running hc only — no doubled browser suite. hc's race tests are untouched.

## Consequences

- The paste verb (ADR-0012) has a rex twin with the same shape: `terminal.write` queues raw text and appends no Enter; hc's writer attach stays as the hc path. Keys (rewind's ctrl+c, escape dismissals) ride `terminal.write` escape sequences on rex and `terminal.keys` on hc, behind the same driver methods.
- A rex-driven Couch Pi keeps the personal server alive by holding its control connection; if rex stops anyway, the phone shows sessions gone rather than stale data (sessions are rex state, not files).
- Dialogs are unchanged: the couch-pi bridge and the ask relay talk HTTP to the server and never touch the driver; the pane regex fallback still exists for bridge-less machines.
- hc keeps full feature parity (rewind, ADR-0010) while rex starts at the same core surface minus spaces; rex-specific extras (resume protocol, ownership) are implemented only where Couch Pi needs them.
