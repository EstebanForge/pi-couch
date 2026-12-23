// pi-couch bridge: surface pi's blocking dialogs as herdr blocked state,
// and carry each dialog's kind and title to Pi Couch by direct dial so
// the phone can show which dialog pi waits on (herdr drops the label).
// The rpiv ask_user_question questionnaire rides a second relay
// (ADR-0009): its rpiv:ask-user:prompt event carries the questions, and
// the inbound rpiv:ask-user:answer event lets the phone answer without
// a keystroke; this extension polls Pi Couch for pending answers while
// a questionnaire is open and re-emits them on pi's event bus.
//
// API-only by design (ADR-0007): this extension listens to pi's typed
// ui_prompt_start / ui_prompt_end extension events, re-emits them on
// pi's event bus as the herdr:blocked event that herdr's own managed
// integration (herdr-agent-state.ts) already consumes and forwards via
// pane.report_agent, and POSTs {phase, kind, title, id, session_path} to
// Pi Couch's /api/bridge/dialog. The id is generated here per dialog so
// the phone's answer endpoint can refuse keys into a replaced dialog.
// It never mutates pi objects, never answers dialogs by itself, and
// degrades silently when events are absent.
//
// Install: symlink this file into ~/.pi/agent/extensions/.

import { execFile } from "node:child_process";
import { readFileSync } from "node:fs";
import { connect } from "node:net";
import { basename } from "node:path";

declare const process: { env: Record<string, string | undefined> };
declare const crypto: { randomUUID?: () => string };

type PromptKind = "select" | "confirm" | "input" | "editor" | "custom";

interface PromptEvent {
	type: "ui_prompt_start" | "ui_prompt_end";
	kind: PromptKind;
	title?: string;
}

interface AskQuestion {
	question: string;
	header?: string;
	multiSelect?: boolean;
	options?: Array<{ label: string; description?: string }>;
}

interface AskPromptEvent {
	toolCallId?: string;
	questions?: AskQuestion[];
}

interface AskAnswerResultEvent {
	toolCallId?: string;
	requestId?: string;
	ok?: boolean;
	code?: string;
	reason?: string;
}

interface ExtensionContext {
	mode?: string;
	sessionManager?: { getSessionFile?: () => string | undefined };
}

interface ExtensionAPI {
	events: {
		emit(event: string, data: unknown): void;
		on(event: string, handler: (data: unknown) => void): () => void;
	};
	on(event: "ui_prompt_start", handler: (event: PromptEvent) => void): () => void;
	on(event: "ui_prompt_end", handler: (event: PromptEvent) => void): () => void;
	on(event: "session_start", handler: (event: unknown, ctx: ExtensionContext) => void): () => void;
	registerCommand(name: string, opts: { description?: string; handler: (args: string, ctx: CommandContext) => void | Promise<void> }): void;
}

// What the rewind handler touches of pi's command context. pi completes
// the navigateTree action in interactive mode (ADR-0010).
interface CommandContext {
	sessionManager: {
		getEntry(id: string): { type?: string; message?: { role?: string } } | undefined;
	};
	navigateTree(targetId: string, options?: { summarize?: boolean }): Promise<{ cancelled: boolean }>;
}

// Bump on every bridge behavior change. Doctor compares it with the
// installed file's value to flag agents still running old code.
const BRIDGE_REV = "20261223";

const HERDR_ENV = process.env.HERDR_ENV;
const PANE_ID = process.env.HERDR_PANE_ID;
// herdr-core (hc) presents itself through a different gate: the
// terminal's id and socket ride the environment instead (ADR-0008).
const HC_TERMINAL_ID = process.env.HC_TERMINAL_ID;
const HC_TERMINAL_SOCKET = process.env.HC_TERMINAL_SOCKET;
// rex presents itself via REX_BLOCK and TERM_PROGRAM=rex (ADR-0014).
const REX_BLOCK = process.env.REX_BLOCK;
const underHerdr = HERDR_ENV === "1" && !!PANE_ID;
const underHC = !!HC_TERMINAL_ID && !!HC_TERMINAL_SOCKET;
const underRex = !!REX_BLOCK || process.env.TERM_PROGRAM === "rex";
// Pi Couch's loopback listener. Fire-and-forget: dialogs surface when
// the server is up, and vanish by TTL when it is not.
const PICOUCH_URL = process.env.PICOUCH_URL || "http://127.0.0.1:8090";

let accessToken: string | undefined;
let tokenLookedUp = false;
let warned = false;

// The server enforces its bearer token by default; without it every
// dialog POST 401s and the bridge stays dead while looking alive. Env
// wins, then the systemd unit's 0600 env file.
function accessTokenForDial(): string {
	if (tokenLookedUp) {
		return accessToken ?? "";
	}
	tokenLookedUp = true;
	accessToken = process.env.PICOUCH_ACCESS_TOKEN;
	if (!accessToken) {
		try {
			const raw = readFileSync(`${process.env.HOME || ""}/.config/pi-couch/env`, "utf8");
			const line = raw.split("\n").find((l) => l.startsWith("PICOUCH_ACCESS_TOKEN="));
			if (line) accessToken = line.slice("PICOUCH_ACCESS_TOKEN=".length).trim();
		} catch {
			// no env file either: the dial still goes out and the warn explains
		}
	}
	return accessToken ?? "";
}

// Ask relay (ADR-0009): the extension polls Pi Couch for a pending
// phone answer while a questionnaire is open and re-emits it on pi's
// event bus. One poll tick of latency per answer.
const ASK_POLL_MS = 700;

// Whole-state re-send while a dialog or questionnaire is open. The
// server keeps bridge state in memory with a TTL; a heartbeat lets a
// restarted server recover the card without changing old agents.
const HEARTBEAT_MS = 30_000;

// rpiv's answer channel reads camelCase (toolCallId / requestId /
// questionIndex / optionIndexes); the server wire is snake_case, so
// the poll must translate before emitting or rpiv refuses everything.
type AskAnswerWireShape = {
	request_id?: unknown;
	tool_call_id?: unknown;
	answers?: unknown;
	cancel?: unknown;
};

function askAnswerForRpiv(wire: AskAnswerWireShape): Record<string, unknown> {
	const answers = Array.isArray(wire.answers)
		? (wire.answers as { question_index?: unknown; option_indexes?: unknown; text?: unknown }[]).map(
				(entry): Record<string, unknown> => {
					const out: Record<string, unknown> = { questionIndex: entry.question_index };
					if (Array.isArray(entry.option_indexes)) out.optionIndexes = entry.option_indexes;
					if (typeof entry.text === "string" && entry.text !== "") out.text = entry.text;
					return out;
				},
		  )
		: undefined;
	return {
		...(typeof wire.tool_call_id === "string" ? { toolCallId: wire.tool_call_id } : {}),
		...(typeof wire.request_id === "string" ? { requestId: wire.request_id } : {}),
		...(answers ? { answers } : {}),
		...(wire.cancel === true ? { cancel: true } : {}),
	};
}

// One fire-and-forget POST path for dialogs and the ask relay.
// Dialogs surface while the server is up; failures warn once.
function postBridge(path: string, body: unknown): void {
	try {
		fetch(`${PICOUCH_URL}${path}`, {
			method: "POST",
			headers: {
				"content-type": "application/json",
				...authHeaders(),
			},
			body: JSON.stringify(body),
			signal: AbortSignal.timeout(1500),
		})
			.then((res) => {
				if (!res.ok && !warned) {
					warned = true;
					console.error(`pi-couch bridge: POST rejected (HTTP ${res.status}); check PICOUCH_ACCESS_TOKEN`);
				}
			})
			.catch(() => {
				if (!warned) {
					warned = true;
					console.error("pi-couch bridge: cannot reach the server; dialogs surface only while it is up");
				}
			});
	} catch {
		// no fetch, no server, no problem: herdr blocked state still carries
	}
}

// One poll tick: the pending phone answer, or undefined when the
// server has none (204) or cannot be reached.
async function fetchAskAnswer(toolCallID: string): Promise<unknown> {
	const res = await fetch(`${PICOUCH_URL}/api/bridge/ask/answer?tool_call_id=${encodeURIComponent(toolCallID)}`, {
		headers: authHeaders(),
		signal: AbortSignal.timeout(1500),
	});
	if (res.status !== 200) return undefined;
	try {
		return await res.json();
	} catch {
		return undefined;
	}
}

function authHeaders(): Record<string, string> {
	const token = accessTokenForDial();
	return token ? { authorization: `Bearer ${token}` } : {};
}

function newDialogID(): string {
	try {
		if (typeof crypto !== "undefined" && crypto.randomUUID) return crypto.randomUUID();
	} catch {
		// fall through to the counter below
	}
	return `d-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

function dial(phase: "start" | "end", kind: string, title: string | undefined, sessionPath: string | undefined, id: string | undefined): void {
	postBridge("/api/bridge/dialog", { phase, kind, title, id, session_path: sessionPath });
}

let labelWarned = false;
function warnLabel(): void {
	if (labelWarned) return;
	labelWarned = true;
	console.error("pi-couch bridge: cannot reach the hc socket; the pi.session label stays stale until the next session start");
}

// Under hc the terminal finds its session by the pi.session label (the
// pane-id scheme does not exist there), so every session_start
// relabels, covering /new and /resume too.
function labelTerminal(sessionPath: string | undefined): void {
	if (!sessionPath || !HC_TERMINAL_SOCKET || !HC_TERMINAL_ID) return;
	try {
		const socket = connect(HC_TERMINAL_SOCKET);
		const payload = `${JSON.stringify({
			jsonrpc: "2.0",
			id: 1,
			method: "terminal.label",
			params: {
				terminal: HC_TERMINAL_ID,
				labels: { "pi.session": sessionPath, "pi.bridge": BRIDGE_REV },
			},
		})}\n`;
		let buf = "";
		socket.setTimeout(2000, () => socket.destroy());
		socket.on("connect", () => socket.write(payload));
		socket.on("data", (chunk: Buffer) => {
			buf += chunk.toString();
			if (buf.includes("\n")) socket.destroy();
		});
		socket.on("error", warnLabel);
	} catch {
		warnLabel();
	}
}

function rexBlockLabel(sessionPath: string): string {
	const full = `pi.session=${sessionPath}`;
	// rex rejects block labels longer than 128 bytes/chars with bad_request.
	if (new TextEncoder().encode(full).length <= 128) return full;
	return `pi.file=${basename(sessionPath)}`;
}

function labelRexBlock(sessionPath: string | undefined): void {
	if (!sessionPath || !REX_BLOCK) return;
	try {
		execFile("rex", ["block", "rename", REX_BLOCK, rexBlockLabel(sessionPath)], { timeout: 2000 }, (err) => {
			if (err) warnLabel();
		});
	} catch {
		warnLabel();
	}
}

export default function piCouchBridge(pi: ExtensionAPI) {
	// Sensor only for driver-run TUI sessions: herdr's extension owns
	// the same gate, and dialogs never fire without a UI anyway.
	if (!underHerdr && !underHC && !underRex) {
		return;
	}
	let tui = false;
	let depth = 0;
	let sessionPath: string | undefined;
	let dialogID: string | undefined;
	let openDialog:
		| { kind: string; title: string | undefined; sessionPath: string | undefined; id: string }
		| undefined;
	let dialogHeartbeat: ReturnType<typeof setInterval> | undefined;
	// Ask relay state: one open questionnaire per pane (the latest
	// prompt wins), the pending poll timer, and the request id of the
	// answer this extension last delivered from the phone.
	let askID: string | undefined;
	let askQuestions: AskQuestion[] | undefined;
	let askSessionPath: string | undefined;
	let askPoll: ReturnType<typeof setTimeout> | undefined;
	let askHeartbeat: ReturnType<typeof setInterval> | undefined;
	let askRequestID: string | undefined;

	function startHeartbeat(fn: () => void): ReturnType<typeof setInterval> {
		const timer = setInterval(fn, HEARTBEAT_MS);
		(timer as unknown as { unref?: () => void }).unref?.();
		return timer;
	}

	function stopDialogHeartbeat(): void {
		if (dialogHeartbeat) {
			clearInterval(dialogHeartbeat);
			dialogHeartbeat = undefined;
		}
	}

	function stopAskHeartbeat(): void {
		if (askHeartbeat) {
			clearInterval(askHeartbeat);
			askHeartbeat = undefined;
		}
	}

	function endAsk(): void {
		const id = askID;
		const path = askSessionPath ?? sessionPath;
		askID = undefined;
		askRequestID = undefined;
		askQuestions = undefined;
		askSessionPath = undefined;
		stopAskHeartbeat();
		if (askPoll) {
			clearTimeout(askPoll);
			askPoll = undefined;
		}
		if (!id) return;
		postBridge("/api/bridge/ask", { phase: "close", tool_call_id: id, session_path: path });
	}

	function armAskPoll(): void {
		if (askPoll) return;
		const tick = (): void => {
			askPoll = undefined;
			const id = askID;
			if (!id) return;
			fetchAskAnswer(id)
				.then((payload) => {
					if (!payload || askID !== id) return;
					const wire = payload as AskAnswerWireShape;
					askRequestID = typeof wire.request_id === "string" ? wire.request_id : undefined;
					pi.events.emit("rpiv:ask-user:answer", askAnswerForRpiv(wire));
				})
				.catch(() => {
					// server down: keep ticking, the dialog outlives the outage
				})
				.finally(() => {
					if (askID === id) askPoll = setTimeout(tick, ASK_POLL_MS);
				});
		};
		askPoll = setTimeout(tick, ASK_POLL_MS);
	}

	pi.on("session_start", (_event, ctx) => {
		tui = ctx?.mode === "tui";
		sessionPath = ctx?.sessionManager?.getSessionFile?.();
		// a new or resumed session owns fresh dialog state: a lost
		// ui_prompt_end must not mute every later dialog in the pane
		depth = 0;
		dialogID = undefined;
		openDialog = undefined;
		stopDialogHeartbeat();
		endAsk();
		// A non-TUI child inherits HC_TERMINAL_*/REX_BLOCK: it must not
		// steal the parent's session label.
		if (underHC && tui) {
			labelTerminal(sessionPath);
		} else if (underRex && tui) {
			labelRexBlock(sessionPath);
		}
	});
	pi.on("ui_prompt_start", (event) => {
		if (!tui) {
			return;
		}
		depth += 1;
		if (depth === 1) {
			// herdr's managed integration is the only herdr:blocked
			// consumer; hc learns blocked from pi's own OSC 7501
			if (underHerdr) {
				pi.events.emit("herdr:blocked", {
					active: true,
					label: event.title || event.kind,
				});
			}
			// pi enforces one dialog at a time, so the id belongs to the
			// outermost prompt - the one the server's entry describes.
			dialogID = newDialogID();
			openDialog = { kind: event.kind, title: event.title, sessionPath, id: dialogID };
			dial("start", event.kind, event.title, sessionPath, dialogID);
			stopDialogHeartbeat();
			dialogHeartbeat = startHeartbeat(() => {
				const open = openDialog;
				if (open) dial("start", open.kind, open.title, open.sessionPath, open.id);
			});
		}
	});
	pi.on("ui_prompt_end", () => {
		if (!tui || depth === 0) {
			return;
		}
		depth -= 1;
		if (depth === 0) {
			if (underHerdr) {
				pi.events.emit("herdr:blocked", { active: false });
			}
			const open = openDialog;
			dial("end", "", undefined, open?.sessionPath ?? sessionPath, open?.id ?? dialogID);
			dialogID = undefined;
			openDialog = undefined;
			stopDialogHeartbeat();
			// A lost rpiv blocked:false must not strand the poll; endAsk
			// no-ops when no questionnaire is open.
			endAsk();
		}
	});

	// rpiv ask_user_question relay (ADR-0009). The prompt event carries
	// the questions; the inbound answer event answers without keys; the
	// result event carries the verdict back to Pi Couch. These are
	// cross-extension event-bus channels, NOT pi lifecycle events:
	// pi.on only registers lifecycle handlers, so they must ride
	// pi.events.on or they never fire.
	pi.events.on("rpiv:ask-user:prompt", (data) => {
		if (!tui) return;
		const event = data as AskPromptEvent | null;
		const id = event?.toolCallId;
		const questions = event?.questions;
		if (typeof id !== "string" || !Array.isArray(questions)) return;
		stopAskHeartbeat();
		askID = id;
		askQuestions = questions;
		askSessionPath = sessionPath;
		askRequestID = undefined;
		postBridge("/api/bridge/ask", {
			phase: "open",
			tool_call_id: id,
			session_path: askSessionPath,
			questions,
		});
		askHeartbeat = startHeartbeat(() => {
			const currentID = askID;
			const currentQuestions = askQuestions;
			if (!currentID || !currentQuestions) return;
			postBridge("/api/bridge/ask", {
				phase: "open",
				tool_call_id: currentID,
				session_path: askSessionPath,
				questions: currentQuestions,
			});
		});
		armAskPoll();
	});
	pi.events.on("rpiv:ask-user:blocked", (data) => {
		if (!tui) return;
		const event = data as { active?: boolean; toolCallId?: string } | null;
		if (event?.active) return;
		if (event?.toolCallId && event.toolCallId !== askID) return;
		endAsk();
	});
	pi.events.on("rpiv:ask-user:answer-result", (data) => {
		if (!tui) return;
		const event = data as AskAnswerResultEvent | null;
		if (!event || typeof event.toolCallId !== "string") return;
		if (askID && event.toolCallId !== askID) return;
		if (!event.requestId || (askRequestID && event.requestId !== askRequestID)) return;
		postBridge("/api/bridge/ask/verdict", {
			request_id: event.requestId,
			tool_call_id: event.toolCallId,
			ok: !!event.ok,
			...(event.code ? { code: event.code } : {}),
			...(event.reason ? { reason: event.reason } : {}),
		});
	});

	// Rewind relay (ADR-0010): the server fires this command through the
	// prompt path and pi performs the branch itself; the bridge only
	// validates the target and reports the outcome.
	pi.registerCommand("picouch-rewind", {
		description: "Pi Couch: rewind to before a sent user message",
		handler: async (args, ctx) => {
			const id = args.trim();
			const report = (ok: boolean, reason?: string): void => {
				postBridge("/api/bridge/rewind", {
					session_path: sessionPath,
					entry_id: id,
					ok,
					...(reason ? { reason } : {}),
				});
			};
			if (!/^\S{1,128}$/.test(id)) {
				report(false, "invalid_entry");
				return;
			}
			const entry = ctx.sessionManager.getEntry(id);
			if (!entry || entry.type !== "message" || entry.message?.role !== "user") {
				report(false, "not_user_message");
				return;
			}
			try {
				await ctx.navigateTree(id, { summarize: false });
				report(true);
			} catch (err) {
				report(false, err instanceof Error ? err.message : "navigate_failed");
			}
		},
	});
}
