# Review server and forward

The eforge-artifacts mod reads the store through the CLI on the artifacts
machine, but the Review live button opens a browser page served by the
`herdr-artifact serve` command on that machine. This directory holds the
two halves that make that page work from the window machine:

- `herdr-artifact-serve.service`: the systemd --user unit on the artifacts
  machine (attd-zenless). Install with a symlink into
  `~/.config/systemd/user/`, then `systemctl --user daemon-reload &&
  systemctl --user enable --now herdr-artifact-serve`.
- `xyz.actitud.herdr-artifact-forward.plist`: the launchd agent on the
  window machine (ATTD-ZenX) that forwards the pinned ports over ssh
  (`tunneless` alias). Install by hand:
  `cp <plist> ~/Library/LaunchAgents/ && launchctl bootstrap gui/$(id -u)
  ~/Library/LaunchAgents/xyz.actitud.herdr-artifact-forward.plist`.

## The port contract

Upstream `herdr-artifact serve` binds the review API on a given port but
picks the artifact-content port at random, and its host guard pins the
browser's Host header port to whatever it got — so no static forward can
carry the content frames, and every url artifact gets its own ephemeral
proxy port. `patches/herdr-artifact-ports` (this repo, herdr/patches) pins them:

| Port(s)    | Serves                                            |
|------------|---------------------------------------------------|
| 7501       | review API and pages                              |
| 7502       | artifact content (file/html/image frames)         |
| 7600-7615  | per-upstream proxies for `--url` artifacts, hash-assigned |

The unit runs `serve --port 7501 --content-port 7502
--proxy-base-port 7600`; the plist forwards all three groups. The mod
pings both 7501 and 7502 before opening the browser and names the broken
leg in its error. The same patch adds the `prune` command (see the
retention note in herdr/README.md). After a CLI update, re-run the
patch's apply.sh and restart the unit.
