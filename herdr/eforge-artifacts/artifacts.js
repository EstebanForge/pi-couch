// Everything the Artifacts mod does without UI: herdr-artifact command lines, shaping their JSON
// for the screens, naming authors and anchors, and the review page's address. The store is read
// and written only through the CLI.

// The store and the binary live on another machine; this mod runs in the window app and reaches
// them through the app's exec API pinned to the machine named in config.json. The review server
// is a systemd --user unit there, so nothing here ever spawns one. install renders config.json
// (machine, bin) into the app home; no machine detail lives in code.
import { appHome, exec, home, readTextFile } from "herdr";
import { mkdir } from "fs/promises";

export const BIN = "herdr-artifact";
export const ORIGIN = "http://127.0.0.1:7501";
export const CONTENT = "http://127.0.0.1:7502";
export const FS_DIR = "_artifacts";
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
const TIMEOUTS = { list: 15000, show: 15000, status: 15000, comment: 30000, reply: 30000, resolve: 15000, reopen: 15000, send: 120000, fs: 15000 };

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
  // A workdir's _artifacts listing; the door on the content port serves the same files.
  fs: (cwd) => ["fs", "--", cwd],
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
/** The content-door URL for a workdir file: the door serves it in place, so relative siblings work. */
export function fsUrl(url, rel) {
  return `${CONTENT}/${url}/${rel.split("/").map(encodeURIComponent).join("/")}`;
}

/** A folder's `fs --json` as viewer rows, newest first. */
export function fsRows(shown, now = Date.now()) {
  return (shown.files ?? []).map((f) => ({
    path: f.path,
    kind: f.kind,
    when: ago(new Date((f.mtime ?? 0) * 1000).toISOString(), now),
  }));
}

/** The plain-text body of a workdir file, cut at a size the panel can hold. */
export async function fsText(group, rel, max = 400000) {
  const { machine } = await loadConfig();
  const abs = `${group.cwd}/${FS_DIR}/${rel}`;
  const r = await exec("sh", ["-c", 'if [ -f "$1" ]; then head -c "$2" "$1"; else exit 3; fi', "fs-cat", abs, String(max + 1)], { on: machine, timeout: 15000 });
  if (r.code === 3) throw new CliError("This file is gone.");
  if (r.code !== 0) throw new CliError((r.stderr || "could not read the file").trim());
  if (r.stdout.length > max) return `${r.stdout.slice(0, max)}\n… cut here. The rest is in the file on disk.`;
  return r.stdout;
}

/** Copies a workdir image to the local data dir and returns its asset path for the image element.
 *  dd rides the shell redirect straight into the file, so binary bytes never cross the text API.
 *  Each stage lands on a new path: GPUI reuses textures by path, so a changed file must not
 *  keep the old pixels; a prune keeps the dir from growing without end. */
export async function stageImage(group, rel) {
  const { machine } = await loadConfig();
  const abs = `${group.cwd}/${FS_DIR}/${rel}`;
  const dir = `${appHome()}/data/eforge-artifacts-fs`;
  await mkdir(dir, { recursive: true });
  exec("find", [dir, "-type", "f", "-mtime", "+1", "-delete"], { timeout: 5000 }).catch(() => {});
  const name = `${group.url.slice(3, 11)}_${rel.replace(/[^A-Za-z0-9._-]/g, "_")}_${Date.now()}`;
  const local = `${dir}/${name}`;
  const copy = machine
    ? ["-c", 'hc exec --on "$1" -- dd "if=$2" bs=1048576 > "$3" 2>/dev/null', "fs-copy", machine, abs, local]
    : ["-c", 'dd "if=$1" bs=1048576 > "$2" 2>/dev/null', "fs-copy", abs, local];
  const r = await exec("sh", copy, { timeout: 30000 });
  const got = r.code === 0 && Number((await exec("wc", ["-c", local], { timeout: 5000 })).stdout.trim().split(/\s/)[0]);
  if (!got) throw new CliError("Could not copy the image here.");
  return local.slice(appHome().length + 1);
}

/** Renders a workdir html file the way file-editor previews one: the file is staged locally and the
 *  desktop's own chromium screenshots it through the vendored helper, so what the panel shows is the
 *  rendered page. The staged folder also carries the png, so the caller can clean it up by dir. */
export async function stageHtmlPage(group, rel) {
  const { machine } = await loadConfig();
  const abs = `${group.cwd}/${FS_DIR}/${rel}`;
  const dir = `${appHome()}/data/eforge-artifacts-fs/html_${Date.now()}`;
  await mkdir(dir, { recursive: true });
  const copy = machine
    ? ["-c", 'hc exec --on "$1" -- dd "if=$2" bs=1048576 > "$3" 2>/dev/null', "fs-copy", machine, abs, `${dir}/source.html`]
    : ["-c", 'dd "if=$1" bs=1048576 > "$2" 2>/dev/null', "fs-copy", abs, `${dir}/source.html`];
  const r = await exec("sh", copy, { timeout: 30000 });
  const got = r.code === 0 && Number((await exec("wc", ["-c", `${dir}/source.html`], { timeout: 5000 })).stdout.trim().split(/\s/)[0]);
  if (!got) throw new CliError("Could not copy the file here.");
  const helper = `${appHome()}/mods/eforge-artifacts/html-preview.py`;
  const shot = await exec("python3", [helper, "snapshot", group.cwd, machine ?? "", `${dir}/source.html`, dir, home()], { timeout: 35000 });
  if (shot.code !== 0) throw new CliError((shot.stderr || "could not render the page").trim());
  const { width, height } = JSON.parse(shot.stdout);
  return { asset: `${dir}/page.png`.slice(appHome().length + 1), width, height };
}

/** Opens a workdir html file in the browser through the content door. The review server answering
 *  on the review port is the check that the serve unit and the forward are up at all. */
export async function openFsPage(group, rel, deps = {}) {
  const url = fsUrl(group.url, rel);
  const { run = exec, get = fetch, platform = "macos" } = deps;
  if (!(await serving(get))) {
    throw new CliError(`The review server is not answering on ${ORIGIN}. Check the herdr-artifact-serve unit on the artifacts machine and the forward to this Mac (7501 review, 7502 content).`);
  }
  await run(platform === "macos" ? "open" : "xdg-open", [url]);
  return url;
}

/** The staged image's pixel size, so the panel can fit it. sips on the Mac, ImageMagick elsewhere,
 *  a guess neither answers (GPUI's image element has no size callback of its own). */
export async function imgSize(assetPath) {
  const abs = `${appHome()}/${assetPath}`;
  const sips = await exec("sips", ["-g", "pixelWidth", "-g", "pixelHeight", abs], { timeout: 5000 }).catch(() => null);
  const width = Number(/pixelWidth:\s*(\d+)/.exec(sips?.stdout ?? "")?.[1]);
  const height = Number(/pixelHeight:\s*(\d+)/.exec(sips?.stdout ?? "")?.[1]);
  if (width && height) return { width, height };
  const magick = await exec("magick", ["identify", "-ping", "-format", "%w %h", abs], { timeout: 5000 }).catch(() => null);
  const [mw, mh] = (magick?.stdout ?? "").trim().split(/\s+/).map(Number);
  return mw && mh ? { width: mw, height: mh } : { width: 800, height: 600 };
}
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

/**
 * Opens the review page for `ids` in the browser. The review server is a systemd --user unit on
 * the artifacts machine reaching this Mac through the review/content forward; when it does not
 * answer, naming both ends is the fastest diagnosis. `deps` stands in for exec and fetch in tests.
 */
export async function openReview(ids, deps) {
  const url = reviewUrl(ids);
  const { run = exec, get = fetch, platform = "macos" } = deps;
  if (!(await serving(get))) {
    throw new CliError(`The review server is not answering on ${ORIGIN}. Check the herdr-artifact-serve unit on the artifacts machine and the forward to this Mac (7501 review, 7502 content).`);
  }
  await run(platform === "macos" ? "open" : "xdg-open", [url]);
  return url;
}
