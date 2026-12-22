// api.ts — typed REST + JSON SSE client for Pi Couch.

export type SessionMeta = {
	key: string;
	path: string;
	id: string;
	cwd: string;
	name: string;
	first_user: string;
	mtime: string;
	version: number;
	entries: number;
	total_tokens: number;
	total_cost: number;
	ctx_tokens?: number;
	model: string;
	thinking: string;
};

export type DriveInfo = {
	status: string;
	title?: string;
	label?: string;
};

export type SessionsSnapshot = {
	sessions: SessionMeta[];
	total: number;
	badges: Record<string, string>;
	driven: Record<string, DriveInfo>;
	awaiting: Record<string, boolean>;
};

// One /api/stream/sessions frame: entry deltas (upserts/removed) plus
// the matched total, with a full sessions list on connect or reset.
// Omitted fields keep the values the client already holds.
export type SessionsPatch = {
	total: number;
	sessions?: SessionMeta[];
	upserts?: SessionMeta[];
	removed?: string[];
	badges?: Record<string, string>;
	driven?: Record<string, DriveInfo>;
	awaiting?: Record<string, boolean>;
};

export type StreamItem = {
	kind:
		| "user"
		| "text"
		| "thinking"
		| "tool_call"
		| "tool_result"
		| "marker"
		| "bash"
		| "custom"
		| "error";
	text: string;
	tool_name?: string;
	/** Synthesized native-event rows: the expanded view (path, diff,
	 * output) behind the one-line text detail. */
	body?: string;
	is_error?: boolean;
	redacted?: boolean;
	duration_ms?: number;
	images?: number;
	/** The render path shortened this item's text; fetch the whole thing
	 * via getItemText. */
	truncated?: boolean;
	/** Entry timestamp in epoch ms; the chat ticks live elapsed time for
	 * running tools from the call's time. */
	time?: number;
	seq: number;
};

export type Todo = { id: number; subject: string; status: string; active_form?: string };

/** An open blocking pi dialog, reported by the pi-couch bridge extension. */
export type DialogOption = {
	label: string;
	description?: string;
	checkbox?: boolean;
	checked?: boolean;
	next?: boolean;
};

export type BridgeDialog = {
	id?: string;
	kind: string;
	title: string;
	/** The dialog's own text under the title (a commit draft, the
	 * question), read off the pane. */
	body?: string;
	/** The option rows parsed off the pane, cursor included. */
	options?: DialogOption[];
	cursor?: number;
	input_mode?: boolean;
	/** rpiv ask_user_question relay (ADR-0009): the questionnaire as
	 * the tool authored it; the phone answers it natively, no keys. */
	questions?: AskQuestion[];
	/** True when pi's editor viewport clipped the buffer: body is the
	 * painted tail only, so the card must not prefill from it. */
	scrolled?: boolean;
};

export type AskQuestion = {
	question: string;
	header?: string;
	multi_select?: boolean;
	options: AskOption[];
};

export type AskOption = {
	label: string;
	description?: string;
};

export type TranscriptReset = {
	items: StreamItem[];
	status: string;
	model: string;
	thinking: string;
	awaiting?: boolean;
	dialog?: BridgeDialog | null;
	todos?: Todo[];
	queue?: string[];
	memory?: string;
	meta?: {
		name: string;
		first_user: string;
		cwd: string;
		ctx_tokens?: number;
		total_cost?: number;
		last_user_at?: number;
	} | null;
};

export type TranscriptAppend = { items: StreamItem[] };
export type TranscriptStatus = {
	status: string;
	model: string;
	thinking: string;
	ctx_tokens?: number;
	awaiting?: boolean;
	dialog?: BridgeDialog | null;
	todos?: Todo[];
	queue?: string[];
	memory?: string;
};

export type PreviewLine = { seq: number; who: string; text: string };

/** One hold-to-preview card payload: the frozen recent tail plus the
 * card's status vocabulary (core badge + awaiting flag). */
export type SessionPreview = {
	title: string;
	status: string;
	awaiting: boolean;
	lines: PreviewLine[];
};

// One agent-declared artifact (design doc D1-D5): the transcript
// carries the declaration, bytes live in the server's artifacts dir.
export type Artifact = {
	seq: number;
	/** stable id: the declaration's toolCall block id, or fs:<path> for workdir files; the hide endpoint archives by it */
	id?: string;
	kind: "markdown" | "html" | "images" | "url" | "file";
	title: string;
	time?: number;
	content?: string;
	refs?: string[];
	url?: string;
	/** non-transcript source: "fs" = a file under the session workdir's _artifacts folder */
	src?: "fs";
};

export type ArtifactsResponse = { artifacts: Artifact[] };

// Hiding archives: declared bytes park server-side, workdir files move
// into _artifacts/archive/ (the folder herdr-limon skips too).
export const hideArtifact = (key: string, id: string) =>
	postJSONBody(`/api/sessions/${encodeURIComponent(key)}/artifacts/hide`, { id }, 10_000);

export async function getArtifacts(key: string): Promise<ArtifactsResponse> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/artifacts`);
	if (!res.ok) throw new Error(`artifacts ${res.status}`);
	return (await res.json()) as ArtifactsResponse;
}

export const artifactFileUrl = (key: string, seq: number, ref: string) =>
	`/api/sessions/${encodeURIComponent(key)}/artifacts/${seq}/file/${encodeURIComponent(ref)}`;

// Workdir _artifacts files keep their slashes: encode per segment so
// the path stays a path.
export const artifactFsFileUrl = (key: string, ref: string) =>
	`/api/sessions/${encodeURIComponent(key)}/artifacts/fs/${ref
		.split("/")
		.map(encodeURIComponent)
		.join("/")}`;

export async function getSessionPreview(key: string): Promise<SessionPreview> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/preview`);
	if (!res.ok) throw new Error(`preview ${res.status}`);
	return (await res.json()) as SessionPreview;
}

export async function getSessions(limit?: number, q?: string): Promise<SessionsSnapshot> {
	const p = new URLSearchParams();
	if (limit) p.set("limit", String(limit));
	if (q) p.set("q", q);
	const qs = p.toString();
	const res = await fetch(`/api/sessions${qs ? `?${qs}` : ""}`);
	if (!res.ok) throw new Error(`sessions ${res.status}`);
	return (await res.json()) as SessionsSnapshot;
}

export async function getVersion(): Promise<{ version: string; home: string; driver?: string }> {
	const res = await fetch("/api/version");
	if (!res.ok) throw new Error(`version ${res.status}`);
	return (await res.json()) as { version: string; home: string; driver?: string };
}

// Server home, fetched once; path tildify needs it.
let homePromise: Promise<string> | undefined;
export function getHome(): Promise<string> {
	homePromise ??= getVersion()
		.then((v) => v.home)
		.catch(() => "");
	return homePromise;
}

// Active multiplexer driver ("hc" or "rex"), fetched once.
let driverPromise: Promise<string> | undefined;
export function getDriver(): Promise<string> {
	driverPromise ??= getVersion()
		.then((v) => v.driver || "hc")
		.catch(() => "hc");
	return driverPromise;
}

// --- new agent: folder picker and create ---

export type DirsResponse = {
	path: string;
	parent?: string;
	dirs: { name: string; path: string }[];
	truncated?: boolean;
	error?: string;
};

export async function getDirs(path?: string): Promise<DirsResponse> {
	const q = path ? `?path=${encodeURIComponent(path)}` : "";
	const res = await fetch(`/api/dirs${q}`);
	if (!res.ok) throw new Error(`dirs ${res.status}`);
	return (await res.json()) as DirsResponse;
}

export async function createAgent(
	cwd: string,
	prompt: string,
	model?: string,
	thinking?: string,
): Promise<{ key: string }> {
	return postAgent({ cwd, prompt, model, thinking });
}

export async function createAgentInSpace(
	spaceId: string,
	prompt: string,
	model?: string,
	thinking?: string,
): Promise<{ key: string }> {
	return postAgent({ space_id: spaceId, prompt, model, thinking });
}

// The Quick flow: reuse the space named label, or create at cwd.
// The first prompt is required, so the create answers {key} once pi
// writes its session file at turn start. model/thinking ride
// agent.start args as one pi --model flag.
export async function createQuickAgent(
	label: string,
	cwd: string,
	prompt: string,
	model?: string,
	thinking?: string,
): Promise<{ key: string }> {
	return postAgent({ label, cwd, prompt, model, thinking });
}

async function postAgent(
	body: Record<string, string | undefined>,
): Promise<{ key: string; agent?: string }> {
	const res = await fetch("/api/agents", {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(body),
		// Bounded just past the server's 45s create budget (answerDialog's
		// same pattern) so a dead server cannot spin the sheet forever.
		signal: AbortSignal.timeout(50_000),
	});
	const data = (await res.json().catch(() => ({}))) as {
		key?: string;
		agent?: string;
		error?: string;
	};
	if (!res.ok) throw new Error(data.error || `create ${res.status}`);
	return { key: data.key ?? "", agent: data.agent };
}

export type Space = {
	id: string;
	name: string;
	folder: string;
};

export async function getSpaces(): Promise<Space[]> {
	const res = await fetch("/api/spaces");
	if (!res.ok) throw new Error(`spaces ${res.status}`);
	return (await res.json()) as Space[];
}

// --- stage 4: changes, files, comments ---

export type ChangeFile = {
	path: string;
	staged: string;
	work: string;
	added: number;
	deleted: number;
	binary: boolean;
	label: string;
};

export type ChangesList = {
	repo: boolean;
	branch: string;
	repoPath?: string;
	// "session" echoes the ?scope=session filter; absent means the whole
	// working tree.
	scope?: string;
	files: ChangeFile[];
};
export type ChangesDiff = { file: string; diff: string; truncated: boolean };
export type RepoHit = { path: string; rel: string; name: string; branch: string };
export type Commit = { hash: string; short: string; author: string; time: number; subject: string };

/** A commit the session's own tool results reported (git's
 * "[branch hash] subject" line), used to badge the repo's history. */
export type SessionCommit = { hash: string; branch?: string; subject: string };

export async function getCommits(key: string): Promise<SessionCommit[]> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/commits`);
	if (!res.ok) throw new Error(`commits ${res.status}`);
	const body = (await res.json()) as { commits: SessionCommit[] };
	return body.commits;
}

export type PeerSession = {
	key: string;
	name: string;
	status: string;
	files: string[];
	/** Repo-relative files both sessions touched: the also-touching signal. */
	shared: string[];
};

export async function getPeers(key: string): Promise<{ peers: PeerSession[]; total: number }> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/peers`);
	if (!res.ok) throw new Error(`peers ${res.status}`);
	return (await res.json()) as { peers: PeerSession[]; total: number };
}

export async function getChanges(
	key: string,
	repo?: string,
	scope?: "session",
): Promise<ChangesList> {
	const p = new URLSearchParams();
	if (repo) p.set("repo", repo);
	if (scope) p.set("scope", scope);
	const q = p.toString();
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/changes${q ? `?${q}` : ""}`);
	if (!res.ok) throw new Error(`changes ${res.status}`);
	return (await res.json()) as ChangesList;
}

export async function getRepos(key: string): Promise<{ repos: RepoHit[] }> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/repos`);
	if (!res.ok) throw new Error(`repos ${res.status}`);
	return (await res.json()) as { repos: RepoHit[] };
}

export async function getLog(
	key: string,
	repo: string,
	limit = 30,
): Promise<{ commits: Commit[] }> {
	const res = await fetch(
		`/api/sessions/${encodeURIComponent(key)}/log?repo=${encodeURIComponent(repo)}&limit=${limit}`,
	);
	if (!res.ok) throw new Error(`log ${res.status}`);
	return (await res.json()) as { commits: Commit[] };
}

export async function getCommitFiles(
	key: string,
	repo: string,
	hash: string,
): Promise<{ hash: string; files: ChangeFile[] }> {
	const res = await fetch(
		`/api/sessions/${encodeURIComponent(key)}/commit?repo=${encodeURIComponent(repo)}&hash=${encodeURIComponent(hash)}`,
	);
	if (!res.ok) throw new Error(`commit ${res.status}`);
	return (await res.json()) as { hash: string; files: ChangeFile[] };
}

export async function getCommitDiff(
	key: string,
	repo: string,
	hash: string,
	file: string,
): Promise<ChangesDiff> {
	const res = await fetch(
		`/api/sessions/${encodeURIComponent(key)}/commit?repo=${encodeURIComponent(repo)}&hash=${encodeURIComponent(hash)}&file=${encodeURIComponent(file)}`,
	);
	if (!res.ok) throw new Error(`commit diff ${res.status}`);
	return (await res.json()) as ChangesDiff;
}

/** One transcript item's untruncated text (tool output, bash). */
export async function getItemText(key: string, seq: number): Promise<string> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/items/${seq}`);
	if (!res.ok) throw new Error(`item ${res.status}`);
	return ((await res.json()) as { text: string }).text;
}

/** One reverse-pagination page: items strictly older than `before`,
 * ascending; more says whether an older page exists. */
export async function getTranscriptPage(
	key: string,
	before: number,
	// Conversation target, not raw items: the server widens the page
	// past tool rows until it holds this many user/assistant texts.
	limit = 5,
): Promise<{ items: StreamItem[]; more: boolean }> {
	const res = await fetch(
		`/api/sessions/${encodeURIComponent(key)}/transcript?before=${before}&limit=${limit}`,
	);
	if (!res.ok) throw new Error(`transcript ${res.status}`);
	return (await res.json()) as { items: StreamItem[]; more: boolean };
}

export async function getDiff(key: string, file: string, repo?: string): Promise<ChangesDiff> {
	const q = repo ? `&repo=${encodeURIComponent(repo)}` : "";
	const res = await fetch(
		`/api/sessions/${encodeURIComponent(key)}/changes?file=${encodeURIComponent(file)}${q}`,
	);
	if (!res.ok) throw new Error(`diff ${res.status}`);
	return (await res.json()) as ChangesDiff;
}

export type FileEntry = { name: string; dir: boolean; size: number };
export type FilesList = { repo: boolean; dir: string; entries: FileEntry[] };
export type FileView = { file: string; kind: string; content: string };

export async function getFiles(key: string, dir = ""): Promise<FilesList> {
	const q = dir ? `?dir=${encodeURIComponent(dir)}` : "";
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/files${q}`);
	if (!res.ok) throw new Error(`files ${res.status}`);
	return (await res.json()) as FilesList;
}

export async function getFileView(key: string, file: string): Promise<FileView> {
	const res = await fetch(
		`/api/sessions/${encodeURIComponent(key)}/files/view?file=${encodeURIComponent(file)}`,
	);
	if (!res.ok) throw new Error(`view ${res.status}`);
	return (await res.json()) as FileView;
}

export type PendingComment = {
	file: string;
	line: number;
	text: string;
	// "old" anchors the comment to the file as it was before the change
	// (a removed line); absent means the new side, also for drafts
	// stored by older builds.
	side?: "old" | "new";
	// The commented line as the diff showed it, so the prompt re-anchors
	// the comment when line numbers drift before Send All.
	snippet?: string;
};

// Send-all posts the JSON twin under /api.
export async function sendAllComments(
	key: string,
	comments: PendingComment[],
): Promise<{ ok: boolean; error?: string }> {
	const res = await fetch(`/api/sessions/${encodeURIComponent(key)}/comments`, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify({ comments }),
	});
	let body: { ok?: boolean; error?: string } = {};
	try {
		body = (await res.json()) as typeof body;
	} catch {
		// empty body: the status decides
	}
	if (!res.ok) return { ok: false, error: body.error ?? `http ${res.status}` };
	return { ok: true };
}

async function postJSON(path: string): Promise<{ ok: boolean; error?: string }> {
	const res = await fetch(path, { method: "POST" });
	let body: { ok?: boolean; error?: string } = {};
	try {
		body = (await res.json()) as typeof body;
	} catch {
		// empty or non-JSON body: fall through on status alone
	}
	if (!res.ok) return { ok: false, error: body.error ?? `http ${res.status}` };
	return { ok: true };
}

export const stopSession = (key: string) =>
	postJSON(`/api/sessions/${encodeURIComponent(key)}/stop`);
export const closeSession = (key: string) =>
	postJSON(`/api/sessions/${encodeURIComponent(key)}/close`);

async function postJSONBody<T = Record<string, unknown>>(
	path: string,
	body: unknown,
	timeoutMs?: number,
): Promise<{ ok: boolean; error?: string } & Partial<T>> {
	const res = await fetch(path, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(body),
		...(timeoutMs ? { signal: AbortSignal.timeout(timeoutMs) } : {}),
	});
	let parsed: Record<string, unknown> = {};
	try {
		parsed = (await res.json()) as Record<string, unknown>;
	} catch {
		// 204 and other empty bodies: the status decides
	}
	if (!res.ok) {
		const err = typeof parsed.error === "string" ? parsed.error : `http ${res.status}`;
		return { ok: false, error: err } as { ok: boolean; error?: string } & Partial<T>;
	}
	// A body that carries its own ok (the ask verdict) wins over the
	// HTTP status; every other 200 stays ok:true as before.
	return { ...parsed, ok: parsed.ok !== false } as { ok: boolean; error?: string } & Partial<T>;
}

export const sendPrompt = (key: string, text: string, whenBusy?: "followUp") =>
	// Bounded: a wedged request must settle so the composer's send gate
	// reopens instead of locking the input until reload.
	postJSONBody(
		`/api/sessions/${encodeURIComponent(key)}/prompt`,
		whenBusy ? { text, whenBusy } : { text },
		30_000,
	);

export const resumeSession = (key: string, text: string) =>
	postJSONBody(`/api/sessions/${encodeURIComponent(key)}/resume`, { text }, 30_000);

/** Answer an open pi confirm dialog: yes presses enter, no presses
 * down+enter. was carries the body the card answered against (the
 * editor type verb's content proof). ok:false carries the in-band
 * refusal (changed, rewrite mismatch, notfound, send failed) and the
 * caller hides its buttons. */
export const answerDialog = (
	key: string,
	id: string,
	answer: string,
	text?: string,
	was?: string,
) =>
	// Bounded just past the server's 20s answer ctx: an unanswered
	// request must resolve as unreachable, not hang the busy spinner.
	postJSONBody(
		`/api/sessions/${encodeURIComponent(key)}/dialog/answer`,
		{
			id,
			answer,
			...(text !== undefined ? { text } : {}),
			...(was !== undefined ? { was } : {}),
		},
		25_000,
	);
export type AskAnswer = {
	question_index: number;
	option_indexes?: number[];
	text?: string;
};

export type AskAnswerRequest = {
	tool_call_id: string;
	answers?: AskAnswer[];
	cancel?: boolean;
};

export type AskAnswerResult = {
	ok: boolean;
	code?: string;
	reason?: string;
};

/** Answer an open ask_user_question questionnaire natively (ADR-0009):
 * the structured answer rides the rpiv answer channel and the response
 * carries the real verdict. Bounded just past the server's 8s verdict
 * wait: an unanswered request resolves as timeout, not a hung spinner. */
export const answerAsk = (key: string, body: AskAnswerRequest) =>
	postJSONBody<AskAnswerResult>(
		`/api/sessions/${encodeURIComponent(key)}/ask/answer`,
		body,
		10_000,
	);

export type RewindResult = { ok: boolean; code?: string; reason?: string };

/** Rewind to just before a sent user message (ADR-0010): the server
 * fires /picouch-rewind through the agent and waits out the bridge
 * verdict, bounded past the server's 8s wait like answerAsk. */
export const rewindLast = (key: string, seq: number) =>
	postJSONBody<RewindResult>(`/api/sessions/${encodeURIComponent(key)}/rewind`, { seq }, 12_000);

export const setModel = (key: string, pattern: string) =>
	postJSONBody(`/api/sessions/${encodeURIComponent(key)}/model`, { pattern });
export const setThinking = (key: string, level: string) =>
	postJSONBody(`/api/sessions/${encodeURIComponent(key)}/thinking`, { level });
export const sendKeys = (key: string, keys: string[]) =>
	postJSONBody(`/api/sessions/${encodeURIComponent(key)}/terminal/input`, { keys });
// Paste raw text into the TUI over hc's writer attach (kind-6
// automatic input): pi sees the bytes with no Enter appended, so a
// paste never submits a line by itself (ADR-0012).
export const sendPaste = (key: string, text: string) =>
	postJSONBody(`/api/sessions/${encodeURIComponent(key)}/terminal/input`, { text });

export type ModelRow = { id: string; context?: number; levels?: string[] };

export async function getModels(q: string): Promise<ModelRow[]> {
	const res = await fetch(`/api/models?q=${encodeURIComponent(q)}`);
	if (!res.ok) throw new Error(`models ${res.status}`);
	return (await res.json()) as ModelRow[];
}

// The GET catalog is cached server-side for up to a week; this forces
// a re-fetch against pi so machine-side model changes show at once.
export async function refreshModels(): Promise<ModelRow[]> {
	const res = await fetch("/api/models/refresh", { method: "POST" });
	if (!res.ok) throw new Error(`models refresh ${res.status}`);
	return (await res.json()) as ModelRow[];
}

export type SkillInfo = { name: string; description: string };
export type PromptInfo = { name: string; description: string; hint?: string };

export async function runCommand(
	cmd: string,
	cwd: string,
): Promise<{ output: string; code: number; truncated?: boolean }> {
	// The server cuts commands at 60s; the client budget sits past it so
	// the handler's own timeout wins.
	const res = await fetch("/api/exec", {
		method: "POST",
		headers: { "content-type": "application/json" },
		body: JSON.stringify({ cmd, cwd }),
		signal: AbortSignal.timeout(70_000),
	});
	if (!res.ok) throw new Error(`exec ${res.status}`);
	return (await res.json()) as { output: string; code: number; truncated?: boolean };
}

export async function getSkills(cwd?: string): Promise<SkillInfo[]> {
	const res = await fetch(`/api/skills${cwd ? `?cwd=${encodeURIComponent(cwd)}` : ""}`);
	if (!res.ok) throw new Error(`skills ${res.status}`);
	return ((await res.json()) as { skills: SkillInfo[] }).skills;
}

export async function getPrompts(cwd?: string): Promise<PromptInfo[]> {
	const res = await fetch(`/api/prompts${cwd ? `?cwd=${encodeURIComponent(cwd)}` : ""}`);
	if (!res.ok) throw new Error(`prompts ${res.status}`);
	return ((await res.json()) as { prompts: PromptInfo[] }).prompts;
}

export async function uploadImage(file: File): Promise<string> {
	const fd = new FormData();
	fd.append("file", file);
	const res = await fetch("/api/upload", {
		method: "POST",
		body: fd,
		signal: AbortSignal.timeout(120_000),
	});
	if (!res.ok) throw new Error(`upload ${res.status}`);
	const data = (await res.json()) as { path: string };
	return data.path;
}

export type WindowQuota = {
	label: string;
	percent: number;
	used?: number;
	limit?: number;
	unit: string;
	resets_at?: string;
	period_seconds?: number;
	remaining?: string;
};

export type ProviderQuota = {
	id: string;
	name: string;
	plan: string;
	windows?: WindowQuota[];
	updated_at: string;
	error?: string;
};

export type QuotasSnapshot = {
	providers: ProviderQuota[];
	updated_at: string;
	/** The server is revalidating a stale snapshot in the background. */
	refreshing?: boolean;
};

export async function getQuotas(): Promise<QuotasSnapshot> {
	const res = await fetch("/api/quotas");
	if (!res.ok) throw new Error(`quotas ${res.status}`);
	return (await res.json()) as QuotasSnapshot;
}

export type QuotaProviderInfo = { id: string; name: string };

export type QuotaSettings = {
	providers: QuotaProviderInfo[];
	enabled: string[];
	order: string[];
};

export async function getQuotaSettings(): Promise<QuotaSettings> {
	const res = await fetch("/api/quotas/settings");
	if (!res.ok) throw new Error(`quota settings ${res.status}`);
	return (await res.json()) as QuotaSettings;
}

export async function saveQuotaSettings(
	enabled: string[],
	order: string[],
): Promise<QuotaSettings> {
	const res = await fetch("/api/quotas/settings", {
		method: "PUT",
		headers: { "content-type": "application/json" },
		body: JSON.stringify({ enabled, order }),
	});
	if (!res.ok) throw new Error(`quota settings ${res.status}`);
	return (await res.json()) as QuotaSettings;
}

export type SystemMetricsSample = {
	cpu_percent: number;
	memory_used_bytes: number;
	memory_total_bytes: number;
	sampled_at: string;
};

export async function getSystemMetrics(signal?: AbortSignal): Promise<SystemMetricsSample> {
	const res = await fetch("/api/system/metrics", { cache: "no-store", signal });
	if (!res.ok) throw new Error(`system metrics ${res.status}`);
	return (await res.json()) as SystemMetricsSample;
}
