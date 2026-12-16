# ADR-0020: Session peers and commit attribution, derived read-only

Status: Accepted
Date: 2026-12-16

## Context

Several pi sessions share one repo on this machine. The Changes screen shows the whole working tree with no sense of who touched what, and nothing says which commits a session produced. pi-kit solves both with stored state: file leases in its database and a `base_commit` per thread with a folder watcher (its ADR-0020 and ADR-0028).

Pi Couch is a client: session files are read-only (ADR-0001), there is no second store, and nothing may message an agent behind the user's back (the prompt-injection half of pi-kit's coordination was rejected in review).

## Decision

- **Attribution is derived, never stored.** `CommitRefs` walks the session's jsonl for git's own `[branch hash] subject` lines in shell tool results (bash, exec_command, write_stdin); `TouchedPaths` collects edit/write tool paths. Both walk the whole entry tree, not the active branch: rewind (ADR-0010) moves the pointer, the disk keeps the work. No `base_commit`, no watcher, no schema; a force-push or rebase that rewrites a hash drops the badge, and that is acceptable.
- **Peers are information only.** `GET /api/sessions/{key}/peers` lists sessions sharing the repo toplevel (cwd inside it, or edits landing in it by absolute path) inside a 30-minute lease window, extended while a driver reports working or blocked. The Session screen shows a count, a panel with per-peer touched files, and highlights files both sessions touched. No locks, no system-prompt sections, no collision messages to agents.
- **Per-request derivation is memoized** by session-file stat stamp, so the 60-second poll does not re-parse multi-megabyte sessions or churn the index tail cache the live transcript shares.

## Consequences

- Shell-made changes (sed, formatters, `git commit -q`) are invisible to both features; the UI states the limitation.
- Quiet commits, merge commits, and sha256 repos produce no bracket line and are missed by attribution.
- The peers cache (`touchedBySession`) lives for the process lifetime; entries are stale-safe by stat stamp but never pruned, bounded by the number of sessions viewed as peers.
