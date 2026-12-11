# Tablet artifacts panel (grilled, settled 2026-12-11)

Tablet split view: transcript left, artifacts panel right, phone gets a sheet. Design settled through a grilling session; this file is the record. Pivot from the first draft: artifacts are **agent-declared through a custom pi tool**, not passively scraped from the transcript.

## Settled decisions

Amendments after implementation are recorded in ADR-0017: D5's door shape (ref-in-path, kind-typed mime, CSP sandbox) and D3's image handling (copied into the artifacts dir, not streamed from the session cwd) are superseded there.

- D1. Agent-declared. A pi extension (`extensions/couch-pi-artifacts.ts`, `defineTool`, same symlink install + restart caveat as the bridge) publishes an `artifact` tool. The model decides when to create and present an artifact. The tool call lands in the transcript; the server derives the artifact index from those calls.
- D2. Tool shape. One tool, atomic call = create + present: `title` (model names the artifact), `kind` (html / markdown / images), `content` for markdown (inline text), file references for html and images.
- D3. Storage. HTML artifacts are written by the extension as files under an extension-owned path, one folder per conversation: `~/.local/state/couch-pi/artifacts/<pi-session-uuid>/`. Transcript carries the declaration, bytes live on disk. Orphan folders whose session jsonl is gone get pruned by a later sweep, noted in the ADR.
- D4. Images. An `images` artifact carries multiple paths in one call; the panel renders them as a slideshow. The agent can present several screenshots as one named artifact.
- D5. Endpoints. `GET /api/sessions/{key}/artifacts` derives the index from transcript `artifact` calls (title, kind, seq, ts, refs). `GET /api/sessions/{key}/artifacts/{id}/file` streams stored bytes jailed to the artifacts root (browse escape-rejection). Image paths stream jailed to the session cwd. Markdown content rides the index payload inline.
- D6. Viewer. HTML renders in a `sandbox` iframe: `allow-scripts`, never `allow-same-origin`; origin stays opaque, couch token unreachable. Contract: self-contained HTML, inline CSS/JS, images as data URIs, diagrams as inline SVG, no network. Markdown renders through the markdown renderer with mermaid support.
- D7. Mermaid. One lazy-loaded mermaid chunk, shared component, rendered both in the panel markdown viewer and in the chat transcript (mermaid fences stop rendering as folded code).
- D8. Panel. Chronological list, newest first, segmented filter chips (All / Images / Pages / HTML). Tap opens viewer, back returns. Empty state: visible "No artifacts yet" placeholder (the placeholder rule is about the open panel: while open it never blanks or hides; the reader can still close the whole panel, and that choice is remembered per device). List + viewer only, no tabs.
- D9. Layout. Split at Tailwind `md` (768px+): transcript ~55%, panel ~45%. Phone keeps today's layout; artifacts open as a full-height sheet. Terminal screen untouched in v1.
- D10. Doors. Inline transcript chips on every artifact kind (thumbnail/filename for images and files, "Open in panel" for markdown). Chip opens the panel on tablet, the sheet on phone. Live arrival rides the existing transcript SSE (`append` carries full items), no second stream.
- D11. Scope. Declared artifacts only, full history (whole jsonl derived). Agents on machines without the extension produce none; placeholder covers it, no banner.
- D12. Records. Feature id **V13** in PLAN.md. `artifact` enters CONTEXT.md glossary: a visual deliverable the agent declares through the artifact tool, declared in the transcript, bytes in the extension-owned dir. ADR records the decision and why the first draft's passive derivation was replaced.

## Test-first

- Go: artifact index tests over fixture jsonl (all three kinds, multi-image), jail tests for both file surfaces, then handlers.
- Web: vitest for index mapping, filter reducer, slideshow; konsta-css entries for new Konsta imports.
- E2E: 1280x800 split render + open artifact + slideshow; 402px sheet; mermaid fence renders in transcript.

## Milestones (all shipped 2026-12-11)

- A1. Extension tool schema + server index endpoint + file endpoints + Go tests. Commit 6317213 + review pass 22633d1.
- A2. Tablet split + panel (list, viewer, back, placeholder, slideshow) + phone sheet. Commit d1a3cf7 + review pass 69a568f.
- A3. Transcript chips + live SSE arrival + mermaid renderer. Commit 52839f3 + review pass 3466794.
- A4. Filters + ADR-0017 + PLAN.md V13 + CONTEXT.md glossary.

## Out of scope (later slices)

Passive image blocks without declaration; terminal-in-panel; publishing artifacts outside the tailnet (against the boundary ADR); tabs / multi-open in the panel.
