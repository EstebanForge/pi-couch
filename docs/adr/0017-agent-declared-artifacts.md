# ADR-0017: Agent-declared artifacts, derived from the transcript

Date: 2026-12-11
Status: Accepted (Esteban, 2026-12-11, on the grilled design in docs/designs/tablet-artifacts.md)
Related: 0007 (bridge extension pattern), 0009 (ask relay), PLAN.md V13

## Context

Tablets give the session screen room for a second column, and the natural second column is what the agent produces: pages, plans, dashboards, screenshots. The first design pass scraped the transcript passively (image blocks, long markdown, html files parsed out of bash commands). Esteban rejected that during the design grill: the agent should decide what is a deliverable and name it. The same convergence shows in production assistant products, which moved from inline-tag artifact generation to a declared tool pair (write, then present; established by reading the public network traffic of a shipping product, Apr 2026).

Constraints: session files stay append-only and Pi Couch never writes into jsonl; the tailnet is the security boundary; no database; agents run on machines this server does not control, so anything the extension needs must degrade gracefully when absent.

## Decisions

1. **Artifacts are agent-declared through a custom `artifact` tool**, published by `extensions/pi-couch-artifacts.ts` (same symlink install and restart caveat as the bridge, ADR-0007). One atomic call (title, kind, content) is both creation and presentation. A two-tool write-then-present split survives only if "prepare, review, publish" semantics are ever wanted; the transcript entry is already atomic, so the second tool would add a turn for nothing.

2. **The declaration lives in the transcript; bytes live in an extension-owned dir.** The extension writes html and image bytes under `artifacts_dir` (default `~/.local/state/pi-couch/artifacts/<pi-session-uuid>/`) and records the stored file names in its tool result. The server derives the index by pairing the `artifact` tool call with its result: refs never ride the call args, so megabyte payloads never enter the jsonl. Markdown bodies ride inline in args (text is small). Amendment over the first design draft: images are copied into the artifacts dir too, not streamed from the session cwd (one jail, and screenshots often land outside cwd).

3. **One jailed file door.** `GET /api/sessions/{key}/artifacts/{seq}/file/{ref}` streams stored bytes; refs are bare `[A-Za-z0-9._-]` names vetted at derivation and re-checked at serve, so the join cannot escape the per-session folder. Every response carries `Content-Security-Policy: sandbox allow-scripts`: an html artifact opened as a top-level page gets an opaque origin and cannot reach the couch token or `/api`. Html is typed by declaration (not sniffed); image refs are allowlisted by sniffed mime, so misnamed html can never ride an img ref.

4. **The panel is a view, not a store.** The index re-derives from the transcript on every request; entries are append-only, so no cache can go stale. The client refetches on mount, on stream resets (reconnect gap, rewind renumbering) and on appends carrying an artifact declaration. Chip focus is consumed once; a reopen always lands on the list.

5. **Mermaid diagrams render in chat and the panel** through one lazy chunk (mermaid 11, `securityLevel: "strict"`, `suppressErrorRendering: true`), with the raw fence as the failure fallback. Known hardening option, deliberately deferred: rendering into an `img` data URI would neutralize scripts entirely at the cost of `foreignObject` labels; keep mermaid pinned and bumped instead.

## Amendment 2026-12-12: url kind, retention sweep, honesty guidance

Three borrows from the peer extensions survey (nicknisi artifacts, jakeryderv/pi-artifacts, nsanta/pi-artifact-forger, karlis-vagalis/flare, Petyok/omp-artifacts), each landing inside the existing contract:

6. **kind=url declares a link, not bytes.** The address rides the call args under the same small-text exception as markdown bodies (http/https only, host required, 2048-rune cap, validated at derivation and in the extension). The panel renders list rows and transcript chips as external anchors (`target="_blank"`, `rel="noopener noreferrer"`); the viewing device's browser owns the tab, sandbox and session, so no stored bytes and no viewer entry exist for this kind. Guidance tells the agent loopback URLs are unreachable from the phone (borrowed from omp-artifacts' URL kind).

7. **The artifacts dir gets a retention sweep.** The server deletes `artifacts_dir` entries older than `artifact_retention_days` (default 30, `0` keeps everything) once shortly after boot and then daily. Age is the entry's mtime: declarations are write-once, so mtime is the last-declaration time and nothing recent is ever touched. This replaces the "orphans left in place" consequence below; a swept artifact still derives from its transcript, so its file door 404s on a stale session rather than disappearing from the panel (borrowed from flare's TTL pattern).

8. **Honesty guidance rides the tool prompt.** The tool's guidelines instruct the agent to label invented data as `Sample Data` and estimates as `Estimates` (borrowed from artifact-forger's design contract). Convention, not enforcement: no validation, no UI.

## Amendment 2026-12-15: filesystem-sourced artifacts from `_artifacts/`

Skills already stash deliverables in a `_artifacts/` folder next to the session workdir (the folder is a machine-wide convention, globally gitignored in `~/.config/git/ignore`). Those files should be explorable on the phone without any agent action, so the panel gains a second source. Agreed in the 2026-12-15 design round (server scan, serve in place, recursive with guards, extension-mapped kinds):

9. **The session workdir's `_artifacts/` folder is a second artifact source.** `GET /api/sessions/{key}/artifacts` appends the folder's files to the derived list — title is the path relative to `_artifacts/`, time is the file mtime, newest first, no declaration and no transcript entry, no extension change. The same scan covers pi and herdr-hosted sessions alike, because both are pi sessions with a workdir. The kind follows the file extension (html, images, markdown, else a new `file` kind whose row opens in the browser tab like url rows). Fs seqs are negative placeholders so they can never collide with transcript item numbers in the chip map.

10. **Workdir files serve in place, never copied.** Bytes stay the skill's to edit: the file door (`GET .../artifacts/fs/<path>`) streams straight from the workdir with a revalidating cache (`private, no-cache`) instead of the declared door's write-once immutable one, and the retention sweep never touches them because nothing was stored. Guards fail closed: the folder itself must be a real directory (a symlink would escape the workdir), listed and served entries must be regular files, ref segments re-use the `[A-Za-z0-9._-]` charset, and depth and count are capped (3 levels, 200 files) with the serve door enforcing the same cap as the scan. Every response keeps the `sandbox allow-scripts` CSP; image extensions are still sniff-and-allowlist, html typed by extension, so the misnamed-payload rule of decision 3 carries over.

The route shape note: ServeMux cannot register `artifacts/fs/{path...}` beside `artifacts/{seq}/file/{ref}` — neither pattern is more specific and the mux panics on the overlap. The fs door therefore dispatches through a `{rest...}` catch-all that rewrites the path value; the seq door keeps its dedicated, more specific route.

## Consequences

- Agents on machines without the extension simply produce no artifacts; the panel shows its placeholder. No banner, no negotiation.
- A session whose workdir has no `_artifacts/` folder (or whose folder is a symlink) lists only declared artifacts; the scan is one readdir on a list call that already re-derives from the transcript.
- `_artifacts/` files are not write-once: the panel can show a file that later changes on disk, which is why the fs door must revalidate instead of caching forever.
- The immutable cache keys on the write-once stored name (uuid suffix + `wx` flag), not on seq: a rewind can renumber seqs but never rewrites bytes.
- Failed declarations (extension replied `ok:false`) drop out of the index entirely; pending ones (no result yet) list with no refs.
- Orphan artifact folders whose session jsonl is gone are pruned by the retention sweep (amendment 7) once they age past `artifact_retention_days`; no migration.
- Passive image blocks (attachments, undeclared screenshots) stay chat-only. If they turn out to be missed in the panel, an additive flag on the index endpoint is the seam.
- Chrome-only E2E covers the split, the sandboxed viewer, the slideshow, filters and the chip focus path; real tablet hardware is still an unverified surface (same class as the mobile suite's hardware caveats).
