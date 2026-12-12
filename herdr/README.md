# Herdr integration

eforge-artifacts is the Herdr desktop mod for pi artifacts, forked from jchen0824/herdr-mods `artifacts` (commit ccb1f3bfaebb1bf927ecca9d43fb39d93bd6615c). This folder is the source of truth; herdr-limon vendors a copy for deployment and owns the layout and keys wiring.

The fork is tailored to our split-machine topology with four seams. The store and the herdr-artifact binary live on zenless, so every CLI call goes through the app exec API pinned to that machine, with per-command timeouts and a 30-second poll replacing the folder watch a remote filesystem cannot feed. The review server is a systemd --user unit on zenless, never a mod-side spawn: the Mac has no hc. The Mac reaches review pages through a launchd forward of 7501 (review API) and 7502 (artifact content) to 127.0.0.1. Publishing happens from the pi-extensions artifact extension through the herdr-artifact CLI only, never raw store writes.

Open the mod with `herdr-app do mod.open --name eforge-artifacts`, or as a tab, or from a layout panel entry. The publish side and its retention policy live in pi-extensions; the store probes and smoke tests are documented in docs/adr/.
