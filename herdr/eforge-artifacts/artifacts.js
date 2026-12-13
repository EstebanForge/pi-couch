// Everything the Artifacts mod does without UI: herdr-artifact command lines, shaping their JSON
// for the screens, naming authors and anchors, and the review page's address. The store is read
// and written only through the CLI.

// The store and the binary live on another machine; this mod runs in the window app and reaches
// them through the app's exec API pinned to the machine named in config.json. The review server
// is a systemd --user unit there, so nothing here ever spawns one. install renders config.json
// (machine, bin) into the app home; no machine detail lives in code.
import { appHome, exec, readTextFile } from "herdr";

export const BIN = "herdr-artifact";
export const ORIGIN = "http://127.0.0.1:7501";
export const MISSING = `${BIN} is not installed on the artifacts machine (~/.local/bin). Build it there: in ~/Apps/herdr-mods, run "cargo build --release" in artifacts/cli and copy target/release/herdr-artifact to ~/.local/bin.`;

let cfg = null;

// Written by install: { machine, bin }.
async function loadConfig() {
  if (cfg) return cfg;
  const text = await readTextFile(`${appHome()}/mods/eforge-artifacts/config.json`);
  if (!text) throw new CliError("eforge-artifacts isn't configured: run herdr-limon scripts/install.sh macos", true);
  cfg = JSON.parse(text);
  if (!cfg.machine || !cfg.bin) throw new CliError("eforge-artifacts config.json needs machine and bin", true);
  return cfg;
}

export const STATUSES = {
  working: { label: "Working", color: "working" },
  ready: { label: "Needs review", color: "done" },
  changes_requested: { label: "Changes requested", color: "blocked" },
  approved: { label: "Approved", color: "idle" },
};
export const FILTERS = [["ready", "Needs review"], ["working", "Working"], ["changes_requested", "Changes requested"], ["approved", "Approved"], ["all", "All"]];

/** An error carrying what the person should read; `missing` when the binary isn't there. */
export class CliError extends Error {
  constructor(message, missing = false) { super(message); this.missing = missing; }
}

// Milliseconds the remote exec may take, per command. `send` types into the agent's terminal and is
// not idempotent, so it gets the long end: a timeout fired after the typing would report an error
// for a comment that was in fact delivered.
const TIMEOUTS = { list: 15000, show: 15000, status: 15000, comment: 30000, reply: 30000, resolve: 15000, reopen: 15000, send: 120000 };

async function started(args) {
  const { machine, bin } = await loadConfig();
  let r;
  try { r = await exec(bin, ["--json", ...args], { on: machine, timeout: TIMEOUTS[args[0]] ?? 30000 }); }
  catch (e) {
    // The app exec API throws "program not found" instead of returning an exit code when the
    // binary is absent (the eforge-files precedent), so that throw means missing, not failed.
    if (String(e?.message ?? e).includes("program not found")) throw new CliError(MISSING, true);
    throw new CliError(`${BIN} on the artifacts machine: ${e.message ?? e}`);
  }
  // 127: the binary is not there (or the PATH capture has no ~/.local/bin).
  if (r.code === 127) throw new CliError(MISSING, true);
  return r;
}

/** Runs one command with --json and returns its result; throws a CliError with its error text. */
export async function cli(args) {
  const r = await started(args);
  let out = null;
  try { out = JSON.parse(r.stdout); } catch { /* not JSON: reported below */ }
  if (out && !Array.isArray(out) && typeof out.error === "string") throw new CliError(out.error);
  if (r.code !== 0 || out === null) throw new CliError((r.stderr || r.stdout || `${BIN} ${args[0]} failed`).trim());
  return out;
}

// The command lines. The mod's comments and replies are the person's.
export const commands = {
  list: () => ["list"],
  show: (id) => ["show", id],
  // What a person types can start with a hyphen (a list item), so it goes after `--`, where nothing is read as an option.
  comment: (id, body) => ["comment", "--author", "person", "--", id, body],
  reply: (comment, body) => ["reply", "--author", "person", "--", comment, body],
  resolve: (comment) => ["resolve", comment],
  reopen: (comment) => ["reopen", comment],
  send: (comment) => ["send", comment],
  status: (id, status) => {
    if (!STATUSES[status]) throw new CliError(`not a status: ${status}`);
    return ["status", id, status];
  },
};

/**
 * Saves a reply. On a thread already sent to the agent, `send` then types the whole thread into the
 * agent's terminal; its refusal comes back as an error notice, with the reply saved. Throws only
 * when the reply itself fails.
 */
export async function reply(comment, body, sent, call = cli) {
  await call(commands.reply(comment, body));
  if (!sent) return { text: "Reply saved." };
  try { await call(commands.send(comment)); } catch (e) { return { error: true, text: `Reply saved, not sent: ${e.message}` }; }
  return { text: "Reply saved and sent to the agent." };
}

/** The browser review page for one artifact, or several side by side. */
/** Which artifact the person is looking at (null: the library). A slow answer for one they have left is dropped. */
export class Looking {
  constructor() { this.id = null; }
  at(id) { this.id = id ?? null; }
  stillAt(id) { return this.id === (id ?? null); }
}

/** Unsent comment text, kept per artifact, so what was written for one is never saved on another. */
export class Drafts {
  constructor() { this.kept = new Map(); }
  /** Keeps `text` for the artifact being left, and returns what was kept for the one being opened. */
  move(from, to, text) {
    if (from) { if (text.trim()) this.kept.set(from, text); else this.kept.delete(from); }
    return (to && this.kept.get(to)) || "";
  }
  /** Drops the kept text for an artifact once exactly that text has been saved. */
  forget(id, saved) { if (untouched(this.kept.get(id) ?? "", saved)) this.kept.delete(id); }
}

/** True when an editor still holds exactly what was submitted, so clearing it loses nothing. */
export const untouched = (now, submitted) => now.trim() === submitted;

export function reviewUrl(ids) {
  const list = (Array.isArray(ids) ? ids : [ids]).filter(Boolean);
  if (!list.length) throw new CliError("no artifact to review");
  return `${ORIGIN}/review/${list.map(encodeURIComponent).join(",")}`;
}

/** "5m ago" from an ISO time. */
export function ago(iso, now = Date.now()) {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return "";
  const s = Math.max(0, (now - t) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

/** Who published: the agent's name while its terminal runs one, else the address, else a person. */
export function publisherName(address, agents = []) {
  if (!address) return "a person";
  const agent = agents.find((a) => a.address === address);
  if (!agent) return address;
  const name = agent.pane_name || agent.program?.name || agent.app;
  return name ? `${name} (${address})` : address;
}

/** Who wrote a comment or reply. */
export function authorName(author, agents = []) {
  if (!author || author.kind === "person") return "You";
  if (author.kind === "terminal") return publisherName(author.address, agents);
  return "Someone";
}

const quoted = (text, max = 80) => {
  const flat = String(text).replace(/\s+/g, " ").trim();
  return `“${flat.length > max ? `${flat.slice(0, max - 1)}…` : flat}”`;
};

/** Where a comment points, in words. */
export function anchorWords(anchor) {
  if (!anchor) return "On the whole artifact";
  const page = anchor.page ? ` on ${anchor.page}` : "";
  if (anchor.kind === "pin") return anchor.label ? `Pinned on ${anchor.label}${page}` : `Pinned on the page${page}`;
  if (anchor.kind === "text") return `On the text ${quoted(anchor.quote)}${anchor.line ? `, line ${anchor.line}` : ""}`;
  if (anchor.kind === "element") {
    const what = [anchor.label || "an element", anchor.text ? quoted(anchor.text, 60) : null].filter(Boolean).join(" ");
    return `On ${what}${page}`;
  }
  return "On the artifact";
}

/** How many artifacts each filter shows. */
export function counts(list) {
  const out = { all: list.length };
  for (const key of Object.keys(STATUSES)) out[key] = list.filter((a) => a.status === key).length;
  return out;
}

/** `list --json` as library rows, newest change first. */
export function libraryRows(list, filter, agents = [], now = Date.now()) {
  return list
    .filter((a) => filter === "all" || a.status === filter)
    .slice()
    .sort((a, b) => String(b.updated).localeCompare(String(a.updated)))
    .map((a) => ({
      id: a.id,
      title: a.title,
      kind: a.kind,
      version: a.version,
      status: a.status,
      statusLabel: STATUSES[a.status]?.label ?? a.status,
      open: a.open_comments ?? 0,
      publisher: publisherName(a.first_publisher, agents),
      changed: ago(a.updated, now),
    }));
}

/** `show --json` as the artifact screen: header, versions newest first, and threads. */
export function artifactView(shown, agents = [], now = Date.now()) {
  const a = shown.artifact, versions = a.versions ?? [];
  const latest = versions[versions.length - 1] ?? null;
  const threads = (shown.comments ?? []).map((c) => ({
    id: c.id,
    anchor: anchorWords(c.anchor),
    author: authorName(c.author, agents),
    body: c.body,
    when: ago(c.at, now),
    version: c.version,
    open: c.open,
    state: c.open ? "Open" : c.resolved_in ? `Resolved in v${c.resolved_in}` : "Resolved",
    sent: Boolean(c.sent_to_agent),
    replies: (c.replies ?? []).map((r) => ({ author: authorName(r.author, agents), body: r.body, when: ago(r.at, now) })),
  }));
  return {
    id: a.id,
    title: a.title,
    kind: a.kind,
    source: a.source,
    status: a.status,
    statusLabel: STATUSES[a.status]?.label ?? a.status,
    publisher: publisherName(a.first_publisher, agents),
    canSend: Boolean(a.first_publisher),
    latest: latest ? { n: latest.n, note: latest.note ?? "", when: ago(latest.at, now) } : null,
    versions: versions.slice().reverse().map((v) => ({ n: v.n, note: v.note ?? "", when: ago(v.at, now), resolves: (v.resolves ?? []).length })),
    threads,
    openCount: threads.filter((t) => t.open).length,
  };
}

/** True when the review server answers. */
export async function serving(get = fetch) {
  try { return (await get(`${ORIGIN}/api/ping`)).status === 200; } catch { return false; }
}

// The artifact-content port is part of the port contract: the serve unit pins it and the
// Mac's launchd forward carries it. A green review ping does not prove this one answers,
// and only a failure here blanks every artifact frame on the page.
export const CONTENT_ORIGIN = "http://127.0.0.1:7502";

/** True when the content listener answers. An opaque response is enough; only a dead port rejects. */
export async function contentServing(get = fetch) {
  try { await get(`${CONTENT_ORIGIN}/`, { mode: "no-cors" }); return true; } catch { return false; }
}

/**
 * Opens the review page for `ids` in the browser. The review server is a systemd --user unit on
 * the artifacts machine reaching this Mac through the review/content forward; when it does not
 * answer, naming both ends is the fastest diagnosis. `deps` stands in for exec and fetch in tests.
 */
export async function openReview(ids, deps) {
  const url = reviewUrl(ids);
  const { run = exec, get = fetch, platform = "macos" } = deps;
  if (!(await serving(get))) {
    throw new CliError(`The review server is not answering on ${ORIGIN}. Check the herdr-artifact-serve unit on the artifacts machine and the review (7501) leg of the forward to this Mac.`);
  }
  if (!(await contentServing(get))) {
    throw new CliError(`The artifact content port is not answering on ${CONTENT_ORIGIN}. Check the herdr-artifact-serve unit on the artifacts machine and the content (7502) leg of the forward to this Mac.`);
  }
  await run(platform === "macos" ? "open" : "xdg-open", [url]);
  return url;
}
