# Dialog module: design and migration plan

Status: migration complete 2026-12-15 (commits efaeab7, e6a1cd2, a30ff8d9, d8830eac; step-5 board check green). Outcome of the architecture review candidate 1 (`architecture-review-20261215-0126.html`).

## Problem

"What dialog is on pi's screen, and what may answer it" is smeared across five files in `internal/server` (~1,800 lines): `api_dialog.go` (622, answer dispatch), `pidialog.go` (600, pane parser), `awaiting.go` (336, detector), `bridge.go` (183, registry), `dialog_memos.go` (62, claims), plus the serving latch in `api_stream.go:136-260`. Five mutexes on the `app` struct guard one flow (`bridgeMu`, `askMu`, `rewindMu`, `dialogMu`, `wakeMu`). The dialog id has three sources (bridge uuid, pane hash, title anchor) with different still-up gates. The double-tap invariant lives in a comment on the caller. Tests build `&app{}` and populate `a.bridge` under `a.bridgeMu` by hand, so the interface is not the test surface.

## Decision

- One module owns the pane-dialog pipeline: parse, registry preference, identity, claim, dispatch. The ask relay (`bridge_ask.go`) and the rewind relay (`rewind.go`) stay separate modules; they do not use the claim primitive today (verified: `dialogMemos` has no callers outside `api_dialog.go`), so nothing merges.
- The interface is `Snapshot(path, badge)` plus `Answer(ctx, path, req)`. `Snapshot` absorbs `dialogFor`'s preference policy, the parse latch, and the scrolled-editor prefill. `Answer` absorbs the id gate, the claim lifecycle (claim before any key, release when not sent or not one-shot), and the verify-then-fire dispatch. Serving and answering share one identity source.
- The module returns a typed `Outcome` (Kind + Cause). It never threads `http.ResponseWriter`. All existing responses are single JSON writes, so no streaming abstraction is needed.
- The driver enters as a narrow consumer interface of the five calls the dispatch makes (`TargetForPath`, `ReadScreen`, `PressKeys`, `TypeText`, `Write`); `driver.Driver` satisfies it implicitly (compile-asserted in tests). The awaiting detector's parse cache and the tool-call draft source enter as two more narrow consumer interfaces.
- Implementation lives in a new package `internal/dialog` (compiler-enforced seam). `internal/server` keeps thin HTTP/SSE adapters: request decode, `Outcome` encode, the wide event log, `statusWriter`.
- The HTTP surface stays byte-identical: same routes, same status codes (400/409/502), same JSON bodies (`changed`, `send failed`, `bad request`, `editor too long`, `rewrite mismatch`, `ok:true`). The SPA's DialogActions copy per failure mode and the dialog tests pin the shapes.
- Migration is incremental: one concern per step, each step ports its tests to the new surface, deletes the old `app` methods in the same commit, and leaves `just ci` green. No compat layers (project rule). Test thinning is deferred to a later test-audit pass; a scenario never disappears in a migration step, but old-surface wrappers that an interface test already covers are deleted as part of the port.
- No ADR: no seam the existing ADRs own changes. This note plus the package doc is the record.

## Interface

```go
package dialog

// Driver is the narrow consumer interface over driver.Driver.
type Driver interface {
    TargetForPath(ctx context.Context, path string) (string, error)
    ReadScreen(ctx context.Context, addr string, lines int) (string, error)
    PressKeys(ctx context.Context, addr string, keys []string) error
    TypeText(ctx context.Context, addr, text string) error
    Write(ctx context.Context, addr string, b []byte) error
}

// Parses supplies the detector's latest pane parse for a session path.
type Parses interface{ Parsed(path string) *PiDialog }

// Registry supplies the bridge entry a session path currently holds.
type Registry interface{ Entry(path string) (Registered, bool) }

// Drafts supplies the whole editor draft for a session path (scrolled-editor prefill).
type Drafts interface{ DraftForPath(path string) string }

func New(d Driver, p Parses, r Registry, dr Drafts, claims *Memos, log *slog.Logger, now func() time.Time) *Module

// Snapshot composes what the phone should show for this session:
// registry preference, badge gating, ask exemption, pane parse,
// latch, scrolled-editor prefill. Zero value + false = no dialog.
func (m *Module) Snapshot(path, badge string) (View, bool)

// Answer runs one answer attempt: id gate, claim, verify-then-fire
// dispatch, release-on-failure. Escape keeps its stale-id bypass.
func (m *Module) Answer(ctx context.Context, path string, req Request) Outcome

type Request struct{ ID, Answer, Text, Was string }

type Kind int // OK, Changed, SendFailed, BadRequest, EditorTooLong, RewriteMismatch

type Outcome struct {
    Kind    Kind
    Cause   string // refusal cause for the wide event's log
    Sent    bool   // keys went out
    OneShot bool   // confirm, escape, editor submit: one answer per id
}
```

`View` carries the exact fields and JSON tags of today's `dialogWire` (`id`, `kind`, `title`, `body`, `cursor`, `input_mode`, `scrolled`, `options`, `questions`), so the SSE payload is unchanged; `dialogWire` and `dialogEqual` die (equality becomes `View.Equal`). `PiDialog` (the parse type) and `Registered` (the registry view) move into the package; `BridgeDialog` stays in `internal/server` as the extension's wire format and the bridge adapter converts. The adapter encodes `Outcome`: OK to 200 `{"ok":true}`, Changed to 409 `{"error":"changed"}`, SendFailed to 502, BadRequest to 400, EditorTooLong to 409 `{"error":"editor too long"}`, RewriteMismatch to 409 `{"error":"rewrite mismatch"}`.

## Dependency categories

- Pane reads and keystrokes: remote-but-owned (hc over the driver seam). Port = `Driver`; production adapter = `driver.Driver`; test adapter = the existing wire-level fakes' narrow slice, or a purpose-built fake screen (five methods, not seventeen).
- Parse cache: in-process, fed by the awaiting detector that stays in `internal/server`. Port = `Parses`.
- Bridge registry: in-process state fed by `POST /api/bridge/dialog`, which stays in `internal/server`. Port = `Registry`.
- Tool-call drafts: in-process (`internal/pi` Index). Port = `Drafts`.
- Time: injected (`dialogClaimTTL` and the settle loops need it for tests).
- The claim state (`Memos`, two-generation rotation, 60s TTL) is in-process and moves wholesale; it stays a concrete type, not a port: one implementation, and the injected clock already makes it testable.

## Migration steps

Each step is one commit, `just ci` green, no deprecated shims left behind.

1. **Claims.** Move `dialog_memos.go` + its test to `internal/dialog` as `Memos` (`New`, `Claim`, `Release`). Update the nine construction sites (`server.go` plus the six test files that inline `newDialogMemos`) and the two `a.answered` uses. Nothing else moves.
2. **Parser.** Move `pidialog.go` + `pidialog_test.go` to `internal/dialog` (`PiDialog`, `PiDialogOption`, `Parse`, `Equal`, `StripEditorChrome`, `EditorPaneEmpty`, `EchoHit`, `ConfirmOnScreen`). `awaiting.go`, `bridge.go`, `api_dialog.go`, `dialogWireFor` import the package. Parser tests move unchanged (same scenarios, new surface).
3. **Snapshot.** Add `View`, `Registered`, `Registry`, `Parses`, `Drafts`, `Snapshot` with the latch inside. Server: `dialogFor`, `paneDialog`, `paneDialogID`, `paneParseID`, `dialogWireFor`, the `dialogLatch`/`dialogMu` fields and the latch methods are deleted; `api_stream.go` calls `Snapshot` and marshals `View` directly. Port the serving-side tests (dialog card composition, latch-while-flaky, editor prefill, ask exemption).
4. **Answer.** Add `Driver`, `Request`, `Kind`, `Outcome`, `Answer` with the id gate, claim lifecycle, `stillUp` gates, `read`/settle loops, `editorRewrite`, option walk, auto-submit, and `aimSteps` (defined today in `awaiting.go:134`, used only by the option walk) moved inside. Server: `answerDispatch`, `answerSend`, `answerFreeText`, `editorRewrite`, `answerToggle`, `answerOption`, `maybeAutoSubmit`, `toggleOption` are deleted; `apiDialogAnswer` shrinks to decode, `Meta` lookup, wide event, encode. Port the dispatch tests through `Answer` with a fake `Driver`; the HTTP-level tests shrink to adapter checks (status codes, wide event, bad bodies).
5. **Board check.** Done 2026-12-15: `dialogMu` and the memos mutex left the app struct (`bridgeMu`, `askMu`, `rewindMu`, `wakeMu` remain; the relays stay separate by design), the moved-symbol sweep over `internal/server` non-test code is empty, and the driver/claims enter the module through lazy adapters so late-wired fixtures and restarts resolve at call time. Two wire bodies the vocabulary below missed turned out to be first-class kinds: `rewrite abandoned` and `control characters`. Run the test-audit pass as separate follow-up work.

## Test porting rules

- The interface is the test surface: module tests build `dialog.New` with fakes for `Driver`/`Parses`/`Registry`/`Drafts` and an injected clock; they never reach into unexported state.
- Fake screens are real pi paints (the AGENTS.md rule: fixtures derive from a live paint, not memory). Existing fixtures port as-is.
- Refusal causes (`parsed_title`/`expect_title` diagnostics) stay observable: `Outcome.Cause` carries them and the adapter logs them; the journal gotcha in AGENTS.md keeps working.
- Wire-shape tests (`api_dialog_card_test`, hc dialog tests) port as adapter-level tests: fake driver at the narrow interface, real handler, byte-identical JSON assertions.
