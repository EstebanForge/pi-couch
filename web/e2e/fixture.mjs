import { readFile, stat } from "node:fs/promises";
import { createServer } from "node:http";
import { dirname, extname, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const demoPath = "/tmp/demo/session.jsonl";
const demoSession = {
	key: "demo",
	path: demoPath,
	id: "demo-id",
	cwd: "/tmp/demo",
	name: "Fixture session",
	first_user: "First user line of the fixture",
	mtime: "2026-11-04T12:00:00Z",
	version: 3,
	entries: 5,
	total_tokens: 12345,
	total_cost: 0.02,
	model: "fixture/fake-model",
	thinking: "medium",
};

const json = (res, status, body) => {
	res.writeHead(status, { "Content-Type": "application/json", "Cache-Control": "no-store" });
	res.end(JSON.stringify(body));
};

const mime = {
	".css": "text/css",
	".gif": "image/gif",
	".html": "text/html",
	".ico": "image/x-icon",
	".jpg": "image/jpeg",
	".js": "text/javascript",
	".json": "application/json",
	".png": "image/png",
	".svg": "image/svg+xml",
	".webmanifest": "application/manifest+json",
	".webp": "image/webp",
};

async function readBody(req) {
	let body = "";
	for await (const chunk of req) body += chunk;
	return body ? JSON.parse(body) : {};
}

const sleep = (ms) => new Promise((resolveSleep) => setTimeout(resolveSleep, ms));

export async function startFixture() {
	const recorded = JSON.parse(await readFile(resolve(here, "../dev/fixture-session.json"), "utf8"));
	// A tall transcript for entry-placement tests: enough pairs to fill
	// several viewport heights on a phone, ending on a findable marker.
	const LONG_PAIRS = 60;
	const longItems = [];
	for (let i = 1; i <= LONG_PAIRS; i++) {
		longItems.push({ kind: "user", text: `Long fixture question ${i}: answer this one please.` });
		longItems.push({
			kind: "text",
			text:
				i === LONG_PAIRS
					? "Final fixture marker - the newest message in the thread."
					: `Long fixture answer ${i}. Padding paragraph so the block has real height on a 360px screen, wrapping across a few lines of rendered markdown text.`,
		});
	}
	const state = {
		dialog: null,
		todos: [],
		status: "working",
		model: "fixture/fake-model",
		thinking: "medium",
		askAnswers: [],
		prompts: [],
		agents: [],
		scripts: [],
		failCreates: 0,
		uploads: 0,
		activeUploads: 0,
		maxActiveUploads: 0,
		uploadDelay: 120,
		metricsRequests: 0,
		resetDelay: 0,
		rewinds: [],
	};
	const sessions = [structuredClone(demoSession)];

	// The artifacts index the route serves; reset() restores the
	// default. pushArtifactCall/Result append transcript entries as two
	// separate SSE appends, mirroring how pi lands the call and the
	// storing result in distinct entries.
	const defaultArtifacts = [
		{
			seq: 12,
			id: "tc-plan",
			kind: "markdown",
			title: "Fixture plan",
			content: "# Fixture plan\n\nBody text.",
		},
		{ seq: 13, id: "tc-page", kind: "html", title: "Fixture page", refs: ["fixture-page.html"] },
		{
			seq: 14,
			id: "tc-link",
			kind: "url",
			title: "Fixture link",
			url: "https://fixture.example/preview",
		},
		{
			seq: 16,
			id: "tc-shots",
			kind: "images",
			title: "Fixture shots",
			refs: ["img-0-aaaa.png", "img-1-bbbb.png"],
		},
	];
	let demoArtifacts = structuredClone(defaultArtifacts);
	const broadcastAppend = (item) => {
		for (const res of transcriptStreams) {
			writeEvent(res, "append", { items: [{ ...item, seq: recorded.length }] });
		}
	};

	// A browsable tree for the folder picker: every listed dir answers with
	// its own children, so a tap must change the listing.
	const dirsTree = {
		"/tmp": { path: "/tmp", dirs: [{ name: "demo", path: "/tmp/demo" }] },
		"/tmp/demo": {
			path: "/tmp/demo",
			parent: "/tmp",
			dirs: [{ name: "project", path: "/tmp/demo/project" }],
		},
		"/tmp/demo/project": {
			path: "/tmp/demo/project",
			parent: "/tmp/demo",
			dirs: [{ name: "nested", path: "/tmp/demo/project/nested" }],
		},
		"/tmp/demo/project/nested": {
			path: "/tmp/demo/project/nested",
			parent: "/tmp/demo/project",
			dirs: [],
		},
	};
	const dirsListing = (queryPath) => ({
		truncated: false,
		...(dirsTree[queryPath] ?? dirsTree["/tmp/demo"]),
	});
	const transcriptStreams = new Set();
	const sessionStreams = new Set();

	const sessionSnapshot = () => ({
		sessions,
		total: sessions.length,
		badges: Object.fromEntries(sessions.map((session) => [session.path, state.status])),
		driven: Object.fromEntries(
			sessions.map((session) => [
				session.path,
				{ status: state.status, title: session.name, label: "E2E" },
			]),
		),
		awaiting: Object.fromEntries(sessions.map((session) => [session.path, state.dialog !== null])),
	});

	const transcriptStatus = () => ({
		status: state.status,
		model: state.model,
		thinking: state.thinking,
		awaiting: state.dialog !== null,
		dialog: state.dialog,
		todos: state.todos,
		queue: [],
	});

	const writeEvent = (res, event, data) => {
		res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
	};
	const openSSE = (res, streams) => {
		res.writeHead(200, {
			"Content-Type": "text/event-stream",
			"Cache-Control": "no-cache",
			Connection: "keep-alive",
		});
		streams.add(res);
		res.on("close", () => streams.delete(res));
	};
	const broadcast = () => {
		for (const res of transcriptStreams) writeEvent(res, "status", transcriptStatus());
		for (const res of sessionStreams) writeEvent(res, "reset", sessionSnapshot());
	};
	const reset = () => {
		state.dialog = null;
		state.todos = [];
		state.status = "working";
		state.model = "fixture/fake-model";
		state.thinking = "medium";
		state.askAnswers.length = 0;
		state.prompts.length = 0;
		state.agents.length = 0;
		state.scripts.length = 0;
		state.failCreates = 0;
		state.uploads = 0;
		state.activeUploads = 0;
		state.maxActiveUploads = 0;
		state.uploadDelay = 120;
		state.metricsRequests = 0;
		state.resetDelay = 0;
		state.rewinds.length = 0;
		demoArtifacts = structuredClone(defaultArtifacts);
		sessions.splice(0, sessions.length, structuredClone(demoSession));
	};
	const closeDialog = () => {
		state.dialog = null;
		state.status = "done";
		broadcast();
	};
	// The rewind affordance needs an idle driven session.
	const setIdle = () => {
		state.status = "done";
		broadcast();
	};

	const server = createServer(async (req, res) => {
		try {
			const url = new URL(req.url ?? "/", "http://fixture");
			const path = url.pathname;
			if (path === "/api/sessions" && req.method === "GET") {
				json(res, 200, sessionSnapshot());
				return;
			}
			if (path === "/api/stream/sessions") {
				openSSE(res, sessionStreams);
				writeEvent(res, "reset", sessionSnapshot());
				return;
			}
			if (/^\/api\/stream\/transcript\/[^/]+$/.test(path)) {
				openSSE(res, transcriptStreams);
				const key = decodeURIComponent(path.split("/").pop() ?? "");
				const long = key === "long";
				const items = long ? longItems : recorded;
				const deliver = () =>
					writeEvent(res, "reset", {
						items: items.map((item, index) => ({ ...item, seq: index + 1 })),
						...transcriptStatus(),
						meta: {
							name: long ? "Long fixture session" : "Fixture session",
							first_user: "First user line",
							cwd: "/tmp/demo",
						},
					});
				// The reset-delay knob reproduces a slow phone radio: on a
				// cold connect the tail window often lands well after mount.
				if (state.resetDelay > 0) setTimeout(deliver, state.resetDelay);
				else deliver();
				return;
			}
			if (path === "/api/version") {
				json(res, 200, { version: "e2e", home: "/tmp/demo" });
				return;
			}
			if (path === "/api/spaces") {
				json(res, 200, [{ id: "sp1", name: "Forge", folder: "/tmp/demo" }]);
				return;
			}
			if (path === "/api/dirs") {
				json(res, 200, dirsListing(url.searchParams.get("path")));
				return;
			}
			if (path === "/api/quotas") {
				json(res, 200, { providers: [], updated_at: "2026-11-06T12:00:00Z" });
				return;
			}
			if (path === "/api/system/metrics") {
				const second = state.metricsRequests > 0;
				state.metricsRequests += 1;
				json(res, 200, {
					cpu_percent: second ? 68.9 : 22.4,
					memory_used_bytes: (second ? 8 : 6) * 1024 ** 3,
					memory_total_bytes: 16 * 1024 ** 3,
					sampled_at: new Date().toISOString(),
				});
				return;
			}
			if (path === "/api/models") {
				json(res, 200, [
					{ id: "fixture/fake-model", levels: ["low", "medium", "high"] },
					{ id: "fixture/other-model", levels: ["off"] },
				]);
				return;
			}
			if (path === "/api/models/refresh" && req.method === "POST") {
				json(res, 200, [{ id: "fixture/fake-model", levels: ["low", "medium", "high"] }]);
				return;
			}
			// Changes on a non-repo cwd (plan R1-R3): no repo param lists
			// nothing, ?repo= answers for the picked child, ?file= gives its
			// diff; /repos scans two children, /log their history.
			if (path === "/api/sessions/demo/changes" && req.method === "GET") {
				const repo = url.searchParams.get("repo") || "";
				const file = url.searchParams.get("file") || "";
				if (file) {
					json(res, 200, {
						file,
						diff: `diff --git a/${file} b/${file}\n--- a/${file}\n+++ b/${file}\n@@ -1 +1 @@\n-old line\n+new line\n`,
						truncated: false,
					});
					return;
				}
				if (repo) {
					json(res, 200, {
						repo: true,
						branch: "main",
						repoPath: repo,
						files: [
							{
								path: "hello.txt",
								staged: "",
								work: "M",
								added: 1,
								deleted: 1,
								binary: false,
								label: "mod",
							},
						],
					});
					return;
				}
				json(res, 200, { repo: false, branch: "", files: [] });
				return;
			}
			if (path === "/api/sessions/demo/repos" && req.method === "GET") {
				json(res, 200, {
					repos: [
						{ path: "/tmp/demo/alpha", rel: "alpha", name: "alpha", branch: "main" },
						{ path: "/tmp/demo/beta", rel: "beta", name: "beta", branch: "develop" },
					],
				});
				return;
			}
			if (path === "/api/sessions/demo/log" && req.method === "GET") {
				json(res, 200, {
					commits: [
						{
							hash: "b222222222222222222222222222222222222222",
							short: "b222222",
							author: "t",
							time: 1765400000,
							subject: "second commit",
						},
						{
							hash: "a111111111111111111111111111111111111111",
							short: "a111111",
							author: "t",
							time: 1765300000,
							subject: "init commit",
						},
					],
				});
				return;
			}
			if (path === "/api/sessions/demo/commit" && req.method === "GET") {
				const hash = url.searchParams.get("hash") || "";
				const file = url.searchParams.get("file") || "";
				if (file) {
					json(res, 200, {
						file,
						diff: `diff --git a/${file} b/${file}\n--- a/${file}\n+++ b/${file}\n@@ -1 +1 @@\n-commit old\n+commit new\n`,
						truncated: false,
					});
					return;
				}
				json(res, 200, {
					hash,
					files: [
						{
							path: "commit.txt",
							staged: "M",
							work: "",
							added: 1,
							deleted: 1,
							binary: false,
							label: "mod",
						},
					],
				});
				return;
			}
			if (path === "/api/sessions/demo/files" && req.method === "GET") {
				const dir = url.searchParams.get("dir") || "";
				if (dir === "sub") {
					json(res, 200, {
						repo: false,
						dir,
						entries: [{ name: "inner.txt", dir: false, size: 12 }],
					});
				} else {
					json(res, 200, {
						repo: false,
						dir: "",
						entries: [
							{ name: "sub", dir: true, size: 0 },
							{ name: "note.txt", dir: false, size: 11 },
						],
					});
				}
				return;
			}
			if (path === "/api/sessions/demo/files/view" && req.method === "GET") {
				json(res, 200, {
					file: url.searchParams.get("file"),
					kind: "text",
					content: "fixture preview body\n",
				});
				return;
			}
			if (path === "/api/sessions/demo/artifacts" && req.method === "GET") {
				json(res, 200, { artifacts: demoArtifacts });
				return;
			}
			if (path === "/api/sessions/demo/artifacts/hide" && req.method === "POST") {
				const hideReq = await readBody(req);
				const id = demoArtifacts.find((a) => a.id === hideReq.id)?.id;
				if (!id) {
					json(res, 404, { error: "notfound" });
					return;
				}
				demoArtifacts = demoArtifacts.filter((a) => a.id !== id);
				json(res, 200, { ok: true });
				return;
			}
			const artifactFile = path.match(
				/^\/api\/sessions\/([^/]+)\/artifacts\/([0-9]+)\/file\/([^/]+)$/,
			);
			if (artifactFile && req.method === "GET") {
				const ref = decodeURIComponent(artifactFile[3]);
				if (ref === "fixture-page.html" || ref === "late-page.html") {
					res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
					const body =
						ref === "late-page.html"
							? "<!doctype html><html><body>late ok</body></html>"
							: "<!doctype html><html><body><h1>Fixture page ok</h1></body></html>";
					res.end(body);
				} else if (ref.endsWith(".png")) {
					const png = Buffer.from(
						"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
						"base64",
					);
					res.writeHead(200, { "Content-Type": "image/png", "Content-Length": png.length });
					res.end(png);
				} else {
					res.writeHead(404);
					res.end("not found");
				}
				return;
			}
			const rewindMatch = path.match(/^\/api\/sessions\/([^/]+)\/rewind$/);
			if (rewindMatch && req.method === "POST") {
				const body = await readBody(req);
				state.rewinds.push({ key: decodeURIComponent(rewindMatch[1]), seq: body.seq });
				json(res, 200, { ok: true });
				return;
			}
			if (path === "/api/upload" && req.method === "POST") {
				for await (const _chunk of req) {
					// Drain multipart data before answering.
				}
				state.uploads += 1;
				const upload = state.uploads;
				state.activeUploads += 1;
				state.maxActiveUploads = Math.max(state.maxActiveUploads, state.activeUploads);
				await sleep(state.uploadDelay);
				state.activeUploads -= 1;
				json(res, 200, { path: `/tmp/demo/upload-${upload}` });
				return;
			}
			if (path === "/api/agents" && req.method === "POST") {
				const body = await readBody(req);
				state.agents.push(body);
				if (state.failCreates > 0) {
					state.failCreates -= 1;
					json(res, 502, { error: "create failed" });
					return;
				}
				if (!sessions.some((session) => session.key === "created-demo")) {
					sessions.unshift({
						...structuredClone(demoSession),
						key: "created-demo",
						path: "/tmp/demo/created.jsonl",
						name: "Created agent",
					});
				}
				json(res, 200, { key: "created-demo" });
				return;
			}
			const preview = path.match(/^\/api\/sessions\/[^/]+\/preview$/);
			if (preview) {
				json(res, 200, {
					title: "Fixture session",
					status: state.status,
					awaiting: state.dialog !== null,
					lines: [{ seq: 1, who: "assistant", text: "Fixture preview" }],
				});
				return;
			}
			const ask = path.match(/^\/api\/sessions\/([^/]+)\/ask\/answer$/);
			if (ask && req.method === "POST") {
				state.askAnswers.push(await readBody(req));
				json(res, 200, { ok: true });
				setTimeout(closeDialog, 50);
				return;
			}
			const prompt = path.match(/^\/api\/sessions\/([^/]+)\/prompt$/);
			if (prompt && req.method === "POST") {
				state.prompts.push(await readBody(req));
				json(res, 200, { ok: true });
				return;
			}
			const model = path.match(/^\/api\/sessions\/([^/]+)\/(model|thinking)$/);
			if (model && req.method === "POST") {
				const body = await readBody(req);
				if (model[2] === "model") state.model = body.id;
				else state.thinking = body.level;
				json(res, 200, { ok: true });
				broadcast();
				return;
			}
			if (path.startsWith("/api/")) {
				json(res, 404, { error: "notfound" });
				return;
			}

			const assets = resolve(here, "../../internal/web/app");
			const requested = resolve(assets, `.${decodeURIComponent(path)}`);
			if (requested !== assets && !requested.startsWith(`${assets}${sep}`)) {
				json(res, 400, { error: "badpath" });
				return;
			}
			let file = requested;
			try {
				if ((await stat(file)).isDirectory()) file = resolve(file, "index.html");
			} catch {
				file = resolve(assets, "index.html");
			}
			if (extname(file) === ".js") state.scripts.push(path);
			let body;
			try {
				body = await readFile(file);
			} catch {
				body = await readFile(resolve(assets, "index.html"));
			}
			res.writeHead(200, {
				"Content-Type": mime[extname(file)] ?? "application/octet-stream",
				"Cache-Control": "no-store",
			});
			res.end(body);
		} catch (error) {
			json(res, 500, { error: error instanceof Error ? error.message : "fixture error" });
		}
	});
	await new Promise((resolveListen) => server.listen(0, "127.0.0.1", resolveListen));
	const address = server.address();
	if (!address || typeof address === "string") throw new Error("fixture has no TCP port");

	return {
		origin: `http://127.0.0.1:${address.port}`,
		state,
		reset,
		openAsk(questions, id = "ask-e2e") {
			state.dialog = { id, kind: "ask", title: questions[0]?.header ?? "Question", questions };
			state.status = "blocked";
		},
		setIdle,
		setArtifacts(list) {
			demoArtifacts = structuredClone(list);
		},
		pushArtifactCall(title) {
			recorded.push({
				kind: "tool_call",
				text: JSON.stringify({ title, kind: "html" }),
				tool_name: "artifact",
			});
			// the server keys the record on the CALL's seq; the result's
			// own seq is one higher and never appears in the payload
			state.lastArtifactCallSeq = recorded.length;
			broadcastAppend(recorded[recorded.length - 1]);
		},
		pushArtifactResult(title, refs) {
			recorded.push({
				kind: "tool_result",
				text: JSON.stringify({ ok: true, refs }),
				tool_name: "artifact",
			});
			demoArtifacts.push({ seq: state.lastArtifactCallSeq, kind: "html", title, refs });
			broadcastAppend(recorded[recorded.length - 1]);
		},
		pushAssistant(text, key = "long") {
			if (key !== "long") return;
			longItems.push({ kind: "text", text });
			const item = longItems[longItems.length - 1];
			for (const res of transcriptStreams) {
				writeEvent(res, "append", { items: [{ ...item, seq: longItems.length }] });
			}
		},
		setTodos(todos) {
			state.todos = todos;
			broadcast();
		},
		close: async () => {
			for (const res of [...transcriptStreams, ...sessionStreams]) res.end();
			server.closeAllConnections();
			await new Promise((resolveClose) => server.close(resolveClose));
		},
	};
}
