import { create } from "zustand";
import { getSessions, type SessionMeta, type SessionsPatch, type SessionsSnapshot } from "../api";
import { connectStream } from "../stream";

type Status = "idle" | "loading" | "ok" | "error";

// Priority split for the home list: sessions the core drives (the driven
// map is keyed by session path) float above the recency list, once
// each. A driven session without a loaded meta has no card yet.
export function splitDriven(
	sessions: SessionsSnapshot["sessions"],
	driven: SessionsSnapshot["driven"],
): { priority: SessionsSnapshot["sessions"]; recents: SessionsSnapshot["sessions"] } {
	const priority: SessionsSnapshot["sessions"] = [];
	const recents: SessionsSnapshot["sessions"] = [];
	for (const s of sessions) {
		(driven[s.path] ? priority : recents).push(s);
	}
	return { priority, recents };
}

// Stream upsert frames carry unordered new-or-changed metas; the store
// list stays mtime-desc with one entry per key.
// Upserts must not re-sort loaded rows: the home window slices a live
// list, and mtime re-sorting shifts rows across the window boundary on
// every working-agent tick, making Load-more growth look random.
// Existing rows update in place; genuinely new sessions prepend.
export function mergeUpserts(list: SessionMeta[], upserts: SessionMeta[]): SessionMeta[] {
	const index = new Map(list.map((s, i) => [s.key, i]));
	const merged = list.slice();
	const added: SessionMeta[] = [];
	for (const u of upserts) {
		const i = index.get(u.key);
		if (i === undefined) added.push(u);
		else merged[i] = u;
	}
	added.sort((a, b) => Date.parse(b.mtime) - Date.parse(a.mtime));
	return [...added, ...merged];
}

export function dropSessions(list: SessionMeta[], keys: string[]): SessionMeta[] {
	if (keys.length === 0) return list;
	const gone = new Set(keys);
	return list.filter((s) => !gone.has(s.key));
}

type SessionsState = {
	sessions: SessionsSnapshot["sessions"];
	total: number;
	badges: SessionsSnapshot["badges"];
	driven: SessionsSnapshot["driven"];
	awaiting: SessionsSnapshot["awaiting"];
	status: Status;
	error: string;
	load: (opts?: { limit?: number; q?: string }) => Promise<void>;
	apply: (patch: SessionsPatch) => void;
};

// A slower earlier response must not overwrite a newer one (typing fast
// in search, or load-more racing a search).
let loadSeq = 0;

export const useSessions = create<SessionsState>((set) => ({
	sessions: [],
	total: 0,
	badges: {},
	driven: {},
	awaiting: {},
	status: "idle",
	error: "",
	load: async (opts) => {
		const seq = ++loadSeq;
		set({ status: "loading", error: "" });
		try {
			const snap = await getSessions(opts?.limit, opts?.q);
			if (seq !== loadSeq) return;
			set({
				sessions: snap.sessions,
				total: snap.total,
				badges: snap.badges,
				driven: snap.driven ?? {},
				awaiting: snap.awaiting ?? {},
				status: "ok",
			});
		} catch (e) {
			if (seq !== loadSeq) return;
			set({ status: "error", error: e instanceof Error ? e.message : "load failed" });
		}
	},
	// Stream frames are deltas: an omitted field keeps the one we hold,
	// upserts merge by key, removals drop. GET /api/sessions stays
	// whole, so load() passes a complete snapshot.
	apply: (patch) =>
		set((s) => ({
			sessions: patch.sessions
				? patch.sessions
				: mergeUpserts(dropSessions(s.sessions, patch.removed ?? []), patch.upserts ?? []),
			total: patch.total,
			badges: patch.badges ?? s.badges,
			driven: patch.driven ?? s.driven,
			awaiting: patch.awaiting ?? s.awaiting,
			status: "ok" as Status,
		})),
}));

// One SSE connection feeds the whole SPA: the store applies every
// frame (the sessions stream only ever sends reset-named events, a
// full re-baseline on connect and deltas after), so screens read state
// and never own a socket. connectSessions is idempotent and returns
// the disposer; App holds it for the SPA's lifetime.
let conn: ReturnType<typeof connectStream> | null = null;

export function connectSessions(): () => void {
	if (conn) return closeSessions;
	conn = connectStream("/api/stream/sessions", {
		onEvent: (name, data) => {
			// Anything but reset would hit apply() with an undefined total.
			if (name !== "reset") return;
			let patch: SessionsPatch;
			try {
				patch = JSON.parse(data) as SessionsPatch;
			} catch {
				return;
			}
			useSessions.getState().apply(patch);
		},
	});
	return closeSessions;
}

export function closeSessions(): void {
	conn?.close();
	conn = null;
}
