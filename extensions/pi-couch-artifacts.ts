// pi-couch artifacts: publish the `artifact` tool so the agent can
// declare visual deliverables for the Pi Couch side panel (design doc
// docs/designs/tablet-artifacts.md, decisions D1-D5). The tool call is
// the record: it lands in the transcript, and this extension stores
// html and image bytes under an extension-owned dir, one folder per
// pi session uuid. The stored file names ride back in the tool
// result, which Pi Couch pairs with the call to build the panel
// index. Markdown bodies ride inline in the call args; only bytes go
// to disk. Install: symlink this file into ~/.pi/agent/extensions/.

import {
	mkdirSync,
	readFileSync,
	realpathSync,
	statSync,
	writeFileSync,
} from "node:fs";
import { execFile } from "node:child_process";
import { basename, extname, join } from "node:path";
import { tmpdir } from "node:os";

declare const process: { env: Record<string, string | undefined> };
declare const crypto: { randomUUID?: () => string };

interface ToolReply {
	content: Array<{ type: "text"; text: string }>;
}

interface ToolContext {
	cwd?: string;
	sessionManager?: { getSessionFile?: () => string | undefined };
}

interface ExtensionAPI {
	registerTool(def: {
		name: string;
		label: string;
		description: string;
		promptSnippet?: string;
		promptGuidelines?: string[];
		parameters: unknown;
		execute(
			toolCallId: string,
			params: unknown,
			signal: unknown,
			onUpdate: unknown,
			ctx: ToolContext,
		): Promise<ToolReply>;
	}): void;
}

interface ArtifactParams {
	title: string;
	kind: "markdown" | "html" | "images" | "url";
	content?: string;
	file?: string;
	files?: string[];
	url?: string;
	publish?: boolean;
}

interface HerdrPublishResult {
	ok: boolean;
	ids?: string[];
	error?: string;
}

// Must match the server's artifacts_dir default (internal/config).
// PICOUCH_ARTIFACTS_DIR overrides BOTH sides; setting only one makes
// every file 404.
const HOME = process.env.HOME || "";
const ROOT =
	process.env.PICOUCH_ARTIFACTS_DIR ||
	join(HOME, ".local", "state", "pi-couch", "artifacts");

// Self-contained pages and screenshots stay far below this; the cap
// keeps a mis-declared path from piping gigabytes into the store.
const MAX_ARTIFACT_BYTES = 20 << 20;

// The server derives the same uuid from the session file name; the
// artifacts folder for a session is ROOT/<uuid>/.
function sessionUUID(sessionFile?: string): string | null {
	if (!sessionFile) return null;
	let stem = basename(sessionFile).replace(/\.jsonl$/, "");
	const i = stem.lastIndexOf("_");
	if (i >= 0) stem = stem.slice(i + 1);
	return stem || null;
}

function rand4(): string {
	const u = crypto.randomUUID?.() ?? String(Math.random()).slice(2);
	return u.replace(/-/g, "").slice(0, 4);
}

function slugify(title: string): string {
	const s = title
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "")
		.slice(0, 40)
		.replace(/-+$/g, "");
	return s || "artifact";
}

// ---- herdr-artifact publish (opt-in) ----
// The store and the review server live on this machine, so a plain execFile is
// the whole bridge. Publishing is best-effort: it must never fail the panel
// reply, and it rides only the CLI, never raw store files.

export function herdrPublishArgs(opts: {
	title: string;
	file?: string;
	url?: string;
	index?: number;
	count?: number;
}): string[] {
	const title =
		opts.count && opts.count > 1 && opts.index !== undefined
			? `${opts.title} ${opts.index + 1}/${opts.count}`
			: opts.title;
	// Joined --title=/--url= forms: clap would eat a value with a leading dash
	// as a flag in the separated form.
	return opts.url
		? ["publish", `--url=${opts.url}`, `--title=${title}`]
		: ["publish", opts.file ?? "", `--title=${title}`];
}

export function parsePublishOutput(out: string): { id: string; version: number } | null {
	const published = /published (\S+) v(\d+)/.exec(out);
	if (published) return { id: published[1], version: Number(published[2]) };
	// Republishing identical content is a no-op the CLI reports, not an error.
	const unchanged = /(\S+) is unchanged since v(\d+)/.exec(out);
	return unchanged ? { id: unchanged[1], version: Number(unchanged[2]) } : null;
}

function execFileP(bin: string, args: string[], timeoutMs: number): Promise<string> {
	return new Promise((resolve, reject) => {
		execFile(bin, args, { timeout: timeoutMs }, (err, stdout, stderr) => {
			if (!err) return resolve(String(stdout));
			if ((err as NodeJS.ErrnoException)?.code === "ENOENT") {
				reject(Object.assign(new Error("enoent"), { enoent: true }));
				return;
			}
			reject(new Error((stderr || err.message || "publish failed").trim()));
		});
	});
}

async function herdrExec(args: string[]): Promise<string> {
	// The core's PATH capture carries ~/.local/bin; the absolute path covers
	// a process whose PATH predates it.
	for (const bin of ["herdr-artifact", join(HOME, ".local", "bin", "herdr-artifact")]) {
		try {
			return await execFileP(bin, args, 30000);
		} catch (err) {
			if (!(err as { enoent?: boolean }).enoent) throw err;
		}
	}
	throw new Error("herdr-artifact_not_found");
}

// Screenshots may carry no extension; sniff the magic bytes first.
function imageExt(buf: Uint8Array, srcPath: string): string {
	if (
		buf.length >= 8 &&
		buf[0] === 0x89 &&
		buf[1] === 0x50 &&
		buf[2] === 0x4e &&
		buf[3] === 0x47
	) {
		return ".png";
	}
	if (buf.length >= 2 && buf[0] === 0xff && buf[1] === 0xd8) return ".jpg";
	if (buf.length >= 3 && buf[0] === 0x47 && buf[1] === 0x49 && buf[2] === 0x46)
		return ".gif";
	if (
		buf.length >= 12 &&
		buf[8] === 0x57 &&
		buf[9] === 0x45 &&
		buf[10] === 0x42 &&
		buf[11] === 0x50
	) {
		return ".webp";
	}
	const e = extname(srcPath).toLowerCase();
	if ([".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp"].includes(e)) return e;
	return ".png";
}

export default function piCouchArtifacts(pi: ExtensionAPI) {
	const reply = (
		ok: boolean,
		refs?: string[],
		error?: string,
		herdr?: HerdrPublishResult,
	): ToolReply => ({
		content: [
			{
				type: "text",
				text: JSON.stringify(
					error
						? { ok, error }
						: herdr
							? { ok, refs, herdr }
							: { ok, refs },
				),
			},
		],
	});

	// Publishes the panel-approved artifact to the herdr store through the CLI.
	// Sources are the ORIGINAL jail-approved paths (html file, images), so the
	// CLI's path-derived id stays stable across republishes and the review
	// loop's `publish <source> --resolves` instruction names a real file;
	// the panel store copies are random-named and would mint a new artifact
	// per call. Markdown has no source file, so it rides a fixed per-title
	// temp path the CLI copies before it returns. Never throws: a publish
	// problem lands in the reply's herdr field and the panel reply stays ok.
	async function publishToHerdr(p: ArtifactParams): Promise<HerdrPublishResult> {
		const ids: string[] = [];
		const failed: string[] = [];
		try {
			const items: { file?: string; url?: string; index?: number; count?: number }[] = [];
			if (p.kind === "url") items.push({ url: (p.url ?? "").trim() });
			else if (p.kind === "html" && p.file) items.push({ file: p.file });
			else if (p.kind === "images") {
				const srcs = (p.files ?? []).slice(0, 12);
				srcs.forEach((s, i) => items.push({ file: s, index: i, count: srcs.length }));
			} else if (p.kind === "markdown" && p.content) {
				// Fixed path: same title -> same artifact id, content change -> version bump.
				const dir = join(tmpdir(), "pi-couch-artifacts");
				mkdirSync(dir, { recursive: true, mode: 0o700 });
				const temp = join(dir, `${slugify(p.title)}.md`);
				writeFileSync(temp, p.content, { mode: 0o600 });
				items.push({ file: temp });
			}
			if (!items.length) return { ok: false, error: "nothing_to_publish" };
			for (const item of items) {
				try {
					const out = await herdrExec(herdrPublishArgs({ title: p.title, ...item }));
					const parsed = parsePublishOutput(out);
					if (parsed) ids.push(parsed.id);
					else failed.push(`unreadable output: ${out.trim().slice(0, 80)}`);
				} catch (e) {
					failed.push(e instanceof Error ? e.message : String(e));
				}
			}
		} catch (e) {
			failed.push(e instanceof Error ? e.message : String(e));
		}
		return failed.length ? { ok: false, ids, error: failed.join("; ") } : { ok: true, ids };
	}

	// Stored bytes may only come from the session workdir or the temp
	// dir (where browser screenshots land); anything else is a
	// prompt-injection exfil path into a served directory.
	function jailed(src: string, cwd?: string): string {
		const real = realpathSync(src);
		const bases = [cwd, process.env.TMPDIR || "/tmp"].filter(
			(b): b is string => !!b,
		);
		const okPath = bases.some((base) => {
			const rb = realpathSync(base);
			return real === rb || real.startsWith(`${rb}/`);
		});
		if (!okPath) throw new Error("path_outside_allowed_dirs");
		return real;
	}

	// Write-once names: the uuid suffix makes collisions vanishingly
	// rare, and the wx flag + bump covers the residual chance.
	function storeBytes(
		dir: string,
		base: string,
		ext: string,
		buf: Uint8Array,
	): string {
		let name = "";
		for (let attempt = 0; attempt < 3; attempt++) {
			name = attempt === 0 ? `${base}${ext}` : `${base}-${rand4()}${ext}`;
			try {
				writeFileSync(join(dir, name), buf, { mode: 0o644, flag: "wx" });
				return name;
			} catch (err) {
				if ((err as NodeJS.ErrnoException)?.code !== "EEXIST") throw err;
			}
		}
		throw new Error("store_collision");
	}

	function readDeclared(src: string, cwd?: string): Uint8Array {
		const real = jailed(src, cwd);
		const st = statSync(real);
		if (!st.isFile()) throw new Error("not_a_regular_file");
		if (st.size > MAX_ARTIFACT_BYTES) throw new Error("file_too_large");
		return readFileSync(real);
	}

	pi.registerTool({
		name: "artifact",
		label: "Artifact",
		description:
			"Present a visual deliverable to the Pi Couch side panel. Four kinds: " +
			'markdown (rich text page: pass the full markdown body as "content"), ' +
			'html (a self-contained page: write the file first with your file tools, then pass its path as "file"; ' +
			"inline every style and script, images as data URIs, diagrams as inline SVG, no network references), " +
			'images (pass one or more screenshot paths as "files"; they display as a slideshow), ' +
			'url (pass an https address as "url"; it opens in the viewer\'s own browser, so it must be reachable from ' +
			"the phone or tablet \u2014 a public or tailnet address, never a loopback-only URL).",
		promptSnippet:
			"Declare finished visual deliverables (pages, plans, dashboards, screenshots, links) with the artifact tool",
		promptGuidelines: [
			"Use the artifact tool when the user asks for a page, dashboard, plan, diagram, screenshots or a link to review, once the deliverable is ready: kind=markdown with the markdown body, kind=html with the path of a self-contained html file you wrote, kind=images with the screenshot file paths, or kind=url with an address reachable from the viewing device (public or tailnet; loopback URLs are unreachable from the phone).",
			"HTML artifacts must be self-contained: inline every style, script and image (data URIs), draw diagrams as inline SVG, and never reference network resources.",
			"Honesty: label invented or example data as Sample Data and estimates as Estimates in markdown and html artifacts; never present invented numbers as measured results.",
		],
		parameters: {
			type: "object",
			properties: {
				title: {
					type: "string",
					description: "Short human name shown in the panel list",
				},
				kind: { type: "string", enum: ["markdown", "html", "images", "url"] },
				content: {
					type: "string",
					description: "markdown body; required for kind=markdown",
				},
				file: {
					type: "string",
					description:
						"path of the self-contained html file; required for kind=html",
				},
				files: {
					type: "array",
					items: { type: "string" },
					description: "screenshot paths; required for kind=images",
				},
				url: {
					type: "string",
					description:
						"https URL reachable from the phone or tablet; required for kind=url",
					maxLength: 2048,
				},
				publish: {
					type: "boolean",
					description:
						"Also publish to the Herdr artifacts hub on this machine (herdr-artifact in ~/.local/bin). Opt in only when the user asks for the artifact in Herdr desktop review; the phone panel always gets it anyway.",
				},
			},
			required: ["title", "kind"],
		},
		async execute(_toolCallId, params, _signal, _onUpdate, ctx) {
			const p = params as ArtifactParams;
			const uuid = sessionUUID(ctx?.sessionManager?.getSessionFile?.());
			if (!uuid) return reply(false, undefined, "no_session_file");
			const dir = join(ROOT, uuid);
			// Publish is additive: it runs only after the panel side succeeded and
			// can never turn a good panel reply into a failure.
			const finish = (
				ok: boolean,
				refs?: string[],
				error?: string,
			): Promise<ToolReply> => {
				if (ok && !error && p.publish) {
					return publishToHerdr(p).then((herdr) => reply(ok, refs, undefined, herdr));
				}
				return Promise.resolve(reply(ok, refs, error));
			};
			try {
				switch (p.kind) {
					case "markdown": {
						if (!p.content) return finish(false, undefined, "missing_content");
						return finish(true);
					}
					case "url": {
						// the panel opens this on the viewing device, so only
						// absolute http(s) addresses qualify; no bytes are stored
						const u = (p.url ?? "").trim();
						if (u.length > 2048 || !/^https?:\/\/\S+$/.test(u)) {
							return finish(false, undefined, "bad_url");
						}
						return finish(true);
					}
					case "html": {
						if (!p.file) return finish(false, undefined, "missing_file");
						const buf = readDeclared(p.file, ctx?.cwd);
						mkdirSync(dir, { recursive: true });
						const ext =
							extname(p.file).toLowerCase() === ".htm" ? ".htm" : ".html";
						const name = storeBytes(
							dir,
							`${slugify(p.title)}-${rand4()}`,
							ext,
							buf,
						);
						return finish(true, [name]);
					}
					case "images": {
						const srcs = (p.files ?? []).slice(0, 12);
						if (srcs.length === 0)
							return finish(false, undefined, "missing_files");
						mkdirSync(dir, { recursive: true });
						const refs: string[] = [];
						for (let i = 0; i < srcs.length; i++) {
							const buf = readDeclared(srcs[i], ctx?.cwd);
							const name = storeBytes(
								dir,
								`img-${i}-${rand4()}`,
								imageExt(buf, srcs[i]),
								buf,
							);
							refs.push(name);
						}
						return finish(true, refs);
					}
					default:
						return finish(false, undefined, "bad_kind");
				}
			} catch (err) {
				return finish(
					false,
					undefined,
					err instanceof Error ? err.message : "store_failed",
				);
			}
		},
	});
}
