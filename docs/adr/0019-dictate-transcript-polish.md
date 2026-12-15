# ADR-0019: Dictate transcript polish via Gemini text cleanup

Date: 2026-12-15
Status: Accepted (Esteban, 2026-12-15: "lets try with B" — send the Parakeet text, not the audio; model `gemini-3.5-flash-lite`, lowest thinking)
Related: 0001 (boundaries unchanged)

## Context

Server-side dictation (Parakeet v3 sidecar, POST /api/dictate) returns raw transcripts: filler words, misheard names, no punctuation. A post-pass can clean them. Three shapes were on the table: send the audio to a cloud model, send audio plus the draft, or send only the transcript text. Audio was the sticking point: dictation audio is the user's voice recorded at home, and the sidecar boundary was deliberately loopback-only. Text cleanup also costs a fraction of audio understanding at the same model tier and adds no multimodal dependency.

## Decisions

1. **Text-only egress.** The relay takes the sidecar's `{"text"}` and sends that string to Gemini; WAV bytes never leave the machine. The client contract is unchanged — the phone still POSTs audio and reads `{"text"}` back.

2. **Opt-in and fail-open.** `enhance = false` by default. Any enhancer failure (missing key, network error, non-200, empty reply) logs and returns the raw transcript with the sidecar's status. Dictation never breaks because the enhancer is down; sidecar error statuses and bodies pass through untouched.

3. **The prompt is a file.** `dictate-prompt.md` sits next to config.toml (custom `enhance_prompt` path supported); its whole content is the `systemInstruction`. Missing on first enable → written from the template embedded in the binary, so users edit a real file. An existing file is never rewritten: it may be user-customized. Read once at boot, like every config key — edits need a restart.

4. **The key lives in the env file only.** `GEMINI_API_KEY` in `~/.config/pi-couch/env` (the unit's EnvironmentFile), never in config.toml. `enhance = true` without a key logs "dictate enhance disabled" at boot and dictation returns raw text.

5. **Cheapest tier, minimal thinking.** Default model `gemini-3.5-flash-lite` (config override). The request carries `thinkingConfig.thinkingLevel: "MINIMAL"` — the floor on 3.x models: `thinkingBudget: 0` is rejected with 400 by gemini-3.5-flash-lite and no OFF level exists (googleapis/python-genai#2936), while the default level is MEDIUM, so setting it explicitly is the latency and cost win.

6. **One call, no retries.** A single generateContent per polish inside a ~20s budget; no retries in v1. Legacy browser/native dictation never hits the server, so polish covers the Parakeet path only.

## Consequences

- With enhance on, transcript text is third-party data: turning the flag on is the user's explicit consent. Off by default keeps the base deployment egress-free.
- Cost is negligible — a dictation is a few hundred tokens at flash-lite rates.
- Model drift is a config bump, not code: the default name may need updating if Google retires the model.
- The relay's "untouched passthrough" property (hc contract) held for error statuses only in v1; the amendment below restores it unconditionally.

## Amendment 1 (2026-12-15: client-orchestrated polish)

Esteban asked for visible phases: a running indicator, a quick success, an error that keeps the text. A single swallowed call inside the transcribing wait cannot show phases, so the polish moved out of the relay into its own endpoint the client calls on purpose.

The relay `POST /api/dictate` is again a pure passthrough of the sidecar's status and body. The polish surface is `POST /api/dictate/polish`: `{"text"}` in, `{"text"}` out, 404 when enhancement is off, 400 on blank or unparseable text, 502 when Gemini fails. The `GET /api/dictate` probe carries an `enhance` flag so the client shows no polish UI when the feature is off.

The client orchestrates: the raw transcript lands in the composer as soon as the sidecar answers (first text is faster than v1), an "Improving transcript…" chip runs during the polish call, then a 1.5-second success or error flash. On failure the raw transcript stays in place; the swap is skipped when the user edited the tail during the polish window, so user text wins.

Consequences: the wire has two dictate surfaces instead of one; sending is blocked for the polish window so the user never sends text that is about to be swapped; the other prompt boxes (new-session sheet, agent launcher) swap through the same shared helper and surface failures through their existing error lines.
