# ADR-0018: Herdr desktop artifacts, forked and pinned to the artifacts machine

Date: 2026-12-12
Status: Accepted (Esteban, 2026-12-12, after Claude's adversarial reviews of the plan and the first build)
Related: 0007 (bridge extension pattern), 0011 (one driver, herdr app document), 0017 (agent-declared artifacts)

## Context

ADR-0017 gave agents a declared `artifact` tool whose output the phone and tablet read through the Pi Couch panel. Desktop review was the gap: the Mac runs the Herdr window while sessions, stores and repos live on the Linux box. jchen0824/herdr-mods ships an artifacts mod (a hub listing a store at `~/.herdr/artifacts` with versions, statuses, comment threads and a browser review page), and it almost fits, but its wiring assumes agent, store, CLI and review server share one machine: the mod execs the CLI locally, watches the store folder for changes, and spawns the review server with `hc run --bg`. On this topology none of that holds — `hc` does not even exist on the Mac (`hc machine ls` is empty on the core too; machine names live in the app's own state), and the review server's content port is random per start with the page's Host header pinned to it, so no static forward can carry its frames.

Esteban set the direction: keep jchen's mod as the baseline, adapt our side, and treat the result as a fork we own (no upstream requests).

## Decisions

1. **One store, on the artifacts machine, reached only through the CLI.** The store stays at the default `~/.herdr/artifacts` on zenless; nothing ever sets `HERDR_ARTIFACTS_HOME`. The store format is unreleased, so the CLI is the only stable contract: the publish shim in `extensions/pi-couch-artifacts.ts` shells out to `herdr-artifact publish` (execFile, args array, no shell, 30s timeout, best-effort — publish can never fail the panel reply) and never writes store files. Publishing is opt-in per artifact call; the panel always gets its own bytes.

2. **Stable ids come from stable paths.** The CLI derives artifact identity from the source path, so the shim publishes html and images from their panel store files and keeps markdown at `/tmp/pi-couch-artifacts/<slug>.md` (dir 0700, file rewritten 0600). Republishing unchanged content is a no-op (`unchanged since vN`); a change bumps the version, and `send`'s `publish --resolves` instruction names a path that still exists.

3. **The mod is a pi-couch-owned fork with the exec seam.** Source of truth: `herdr/eforge-artifacts/` (vendored from jchen0824/herdr-mods at ccb1f3bf, MIT, NOTICE'd). herdr-limon carries a byte-identical copy purely as the deploy vehicle. Every CLI call runs through the app exec API pinned to the machine named in the mod's `config.json`, rendered at install from `templates/eforge-artifacts.json` (`EFORGE_ARTIFACTS_MACHINE` and `EFORGE_ARTIFACTS_BIN` are required deploy facts; machine detail never lives in code). The local folder watch is dropped — the store is on another machine — and the 30s timer reloads; a timer blip keeps the open artifact on screen instead of ejecting the user. A binary that cannot start reports as missing, with the exit-127 fallback kept.

4. **The review server is a unit, not a spawn.** The Mac cannot spawn it (`hc run --bg` needs hc), so `herdr-artifact serve` runs as the `herdr-artifact-serve` systemd --user unit on the artifacts machine. The mod's Review live button pings the forwarded origin and opens the URL; it never spawns.

5. **The port contract is a patch.** `herdr/patches/herdr-artifact-ports` (this repo) pins what upstream leaves random: `serve --port 7501 --content-port 7502 --proxy-base-port 7600`. Review API on 7501, artifact content on 7502, and the per-upstream proxies that serve `--url` artifacts on 7600-7615 (hash of the upstream, `DefaultHasher`'s fixed keys, so ports survive restarts). The Mac half is a hand-installed launchd agent (`xyz.actitud.herdr-artifact-forward.plist`, KeepAlive ssh -N over `tunneless`) forwarding all three groups; it stays out of the `tunnel` function, which rebuilds its own forwards. The mod pings both 7501 and 7502 before opening the browser and names the broken leg in its error.

6. **The mod is a side panel, not a dialog.** It sits as the third panel child beside Files and Changes; `eforge-sheet-tabs` owns panel state and the `cmd-shift-a` binding through its command loop, since the artifacts mod only mounts inside its stack child. The always-offered union (`files`, `changes`, `artifacts` plus whatever a mod appended) survives machines whose `workspace.panels` shared list predates the third panel.

7. **Retention is a fork feature.** The same CLI patch adds `prune`: approved artifacts idle past the cutoff go, dry-run by default, ready and working survive however old. Policy in `herdr/README.md`; run by hand on the artifacts machine until the store earns a timer. No upstream request.

## Consequences

- The whole stack rides an unreleased prototype. The pin is ccb1f3bf plus the patch; a CLI update means re-running the patch's apply.sh, restarting the unit, and expecting format drift.
- An artifact's html frame runs in the 7502 origin and can read sibling artifacts same-origin (no iframe sandbox upstream). Accepted for v1 on loopback.
- The three surfaces (phone panel, Herdr side panel, browser review page) read one store. A later Pi Couch artifacts panel over the same store needs no new publishing path.
- Publishing stays best-effort: a dead CLI or busy machine costs the agent its Herdr copy, never its panel artifact or its transcript entry.
- The Mac forward is operator-installed and -bootstrapped; until it exists, the mod works fully (list, comments, send) except Review live, whose error names the missing half.
