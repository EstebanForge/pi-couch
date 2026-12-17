# 0021. Spawn phone sessions through the user's interactive shell

Date: 2026-12-17
Status: accepted

## Context

hc executes the spawn Line with `sh -c` on the environment captured at
hold start. Shell rc files never load, so anything a user exports in
`~/.bashrc` or `~/.zshrc` is invisible to phone-created sessions while
the same variables are present in every terminal session. The
2026-12-17 asana round proved the split (the token lived only in a
bashrc-sourced file; the boot-spawned hold never saw it). Re-homing
that one token into environment.d fixed this machine, but it is manual
work no other user should have to discover.

## Decision

`Driver.Spawn` wraps the pi line in the user's own interactive shell so
rc files load before pi starts:

- bash: `bash -ic 'exec <line>'`. Deliberately NOT `-l`: a login bash
  reads the profile chain and reaches `.bashrc` only when a profile
  file sources it, so `-l` silently skips rc-only users (probe-proven
  with a scratch HOME). `-ic` is exactly what a terminal emulator
  runs; `/etc/profile.d` vars are already in the capture.
- zsh: `zsh -lic 'exec <line>'`. zsh always reads `.zshrc`; `-l` adds
  the `.zprofile`/`.zlogin` chain.
- fish: `fish -lic '<line>'`, no `exec` (fish lacks the exec builtin,
  so fish stays pi's parent).
- Unknown shells: bare line, previous behavior.

The shell comes from `$SHELL` in the server env (systemd sets it from
passwd; fallback `/bin/bash`). `spawn_shell` config: `auto` (default),
`none` (escape hatch for rc files that stall or leak), or an absolute
shell path; relative paths fail loudly at load. `exec` (bash/zsh)
replaces the shell so pi owns the pty directly.

## Consequences

- Phone sessions match terminal sessions with zero user setup: the
  universal fix for the whole class (rc exports, sourced secret files,
  PATH additions behind the interactivity guard).
- rc code now runs in spawned sessions. Same trust level as the
  user's terminals (their machine, their rc), but secrets kept in rc
  files become visible to phone-spawned agents; `spawn_shell = "none"`
  opts out. Documented, not hidden.
- Noisy or prompting rc files (keychain, ssh-add, motd scripts) can
  delay or stall a spawn; the 15s first-report wait discards the
  terminal and the error points at the rc file and the escape hatch.
  Pre-pi rc output can land at the top of the pane (cosmetic; pi's
  transcript comes from the jsonl and the dialog parsers tolerate it).
- The rex driver (ADR-0014) passes an argv array in a JSON block, not
  a Line, and is NOT covered here: a known gap to address if rex ever
  leaves hc behind.
