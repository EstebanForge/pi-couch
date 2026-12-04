// Package rex talks to the Rex personal server: JSON control messages
// over one WebSocket (rex.control.v1) and binary terminal frames over
// per-view data WebSockets (rex.data.terminal.v1), all on the unix
// socket the server binds for the owning user. Peer credentials make
// the socket same-user-only, the same trust model as hc, but the API
// is far wider than Couch Pi needs, so this client only exposes what
// the server calls and never forwards raw params from the web.
package rex
