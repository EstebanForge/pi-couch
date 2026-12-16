# Pi Couch

A phone-first web client for the pi coding agents on this server. This glossary fixes the words the plan, code, and UI use.

## Language

**Session**:
One pi session: a single jsonl file (a tree of entries) under `~/.pi/agent/sessions/`, whatever process started it.
_Avoid_: conversation, chat, thread

**Workdir**:
The folder a Session's pi process runs in. Stored in the session file's `cwd`.
_Avoid_: workspace, project, cwd, repo

**Repo**:
A git repository at a Session's Workdir or at a direct subfolder of it.
_Avoid_: repository, workspace

**Changes**:
The working-tree git diff of one Repo.
_Avoid_: diff, dirty files

**Comment**:
A note bound to one Repo, file, and line, deliverable to a Session as input. A Comment has state: pending or sent.
_Avoid_: note, review, remark

**Steering**:
Submitting input to a Session while its agent is running. Pi queues it by its own steering rules.
_Avoid_: interrupt, injection

**Artifact**:
A visual deliverable the agent declares through the `artifact` tool: a markdown page, a self-contained html page, a set of images, or a link. The declaration lives in the Session file; the bytes live in the artifacts dir, one folder per session (link artifacts carry no bytes). The panel and the transcript chips are views over the same records; links open in the device browser, and a retention sweep prunes stale artifacts folders.
_Avoid_: attachment, output, deliverable, file

**Driver**:
The one live process allowed to submit input to a Session.
_Avoid_: owner, backend, controller

**Status**:
A live agent's detected state: working, idle, blocked, done, unknown. Same values the core reports.
_Avoid_: state, health

**Peek**:
The Terminal tab's read-only pane view: look without taking the interactive attach.
_Avoid_: preview, attach

**Preview**:
The home card's hold-to-preview: a long-press opens a centered glance card with the Session's recent conversation tail and current Status, one frozen fetch. Nothing live behind it.
_Avoid_: peek (that is the Terminal pane view), snippet

**Reply pills**:
Tap-to-fill suggestions the composer offers when the last assistant text ends in a question that lists options. A pill fills the composer, it never sends.
_Avoid_: chip, quick reply, suggestion

**Peers**:
Other Sessions whose Workdir sits in the same Repo and that moved inside the lease window (30 minutes) or still run a live driver. Shown read-only on the Session screen with the files their edit and write calls named; never a lock, never a message.
_Avoid_: other agents, neighbors, conflicts

**Stop**:
End a Session's live driver. The Session file survives on disk.
_Avoid_: kill, close, terminate

**Resume**:
Start a pi process on an existing Session file.
_Avoid_: continue, reopen, adopt

**Close**:
Hide a Session from the list in the UI. Never deletes.
_Avoid_: remove, delete

## Scope statements

pi sessions only. Android first. No guests. Pi Couch is the working name.

## External terms (read-only, at the integration boundary)

herdr's own words (its space, tab, pane, agent) mean what herdr means; they appear only where Pi Couch calls the core or the app document, and never enter this glossary.
