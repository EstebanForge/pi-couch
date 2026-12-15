import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SessionMeta } from "../api";
import {
	closeSessions,
	connectSessions,
	dropSessions,
	mergeUpserts,
	splitDriven,
	useSessions,
} from "./sessions";

const meta = (key: string, mtime: string): SessionMeta => ({
	key,
	path: `/p/${key}`,
	id: key,
	cwd: "/tmp",
	name: key,
	first_user: "",
	mtime,
	version: 3,
	entries: 1,
	total_tokens: 0,
	total_cost: 0,
	model: "",
	thinking: "",
});

const keys = (rows: SessionMeta[]) => rows.map((s) => s.key);

// Stream upsert frames carry unordered new-or-changed metas; the store
// list stays mtime-desc with one entry per key.
describe("splitDriven", () => {
	it("lifts driven sessions into priority, mtime desc, without repeats", () => {
		const list = [
			meta("a", "2026-10-17T12:00:00Z"),
			meta("b", "2026-10-17T11:00:00Z"),
			meta("c", "2026-10-17T10:00:00Z"),
		];
		const { priority, recents } = splitDriven(list, { "/p/b": { status: "working" } });
		expect(keys(priority)).toEqual(["b"]);
		expect(keys(recents)).toEqual(["a", "c"]);
	});

	it("keeps everything in recents when nothing is driven", () => {
		const list = [meta("a", "2026-10-17T12:00:00Z")];
		const { priority, recents } = splitDriven(list, {});
		expect(keys(priority)).toEqual([]);
		expect(keys(recents)).toEqual(["a"]);
	});

	it("keeps driven rows outside the loaded window out of recents only by presence", () => {
		// a driven session whose meta is not loaded yet simply has no card
		const list = [meta("a", "2026-10-17T12:00:00Z")];
		const { priority, recents } = splitDriven(list, {
			"/p/ghost": { status: "working" },
			"/p/a": { status: "idle" },
		});
		expect(keys(priority)).toEqual(["a"]);
		expect(keys(recents)).toEqual([]);
	});
});

describe("session merge helpers", () => {
	it("merges upserts in place and prepends only new keys", () => {
		const list = [meta("a", "2026-10-17T10:00:00Z"), meta("b", "2026-10-17T09:00:00Z")];
		const out = mergeUpserts(list, [
			meta("d", "2026-10-17T08:00:00Z"),
			meta("c", "2026-10-17T12:00:00Z"),
			meta("b", "2026-10-17T13:00:00Z"),
		]);
		// b stays in its slot despite the newer mtime; new keys prepend, newest first
		expect(out.map((s) => s.key)).toEqual(["c", "d", "a", "b"]);
		expect(out[3].mtime).toBe("2026-10-17T13:00:00Z");
	});

	it("drops removed keys and keeps the rest", () => {
		const list = [meta("a", "2026-10-17T10:00:00Z"), meta("b", "2026-10-17T09:00:00Z")];
		expect(dropSessions(list, ["b"]).map((s) => s.key)).toEqual(["a"]);
		expect(dropSessions(list, []).map((s) => s.key)).toEqual(["a", "b"]);
	});
});

// The store owns the sessions SSE: one connection for the whole SPA,
// frames merge into shared state, and screens only read. Fakes mirror
// stream.test.ts's shape; visibility wake is stream.ts's own tested
// behavior and is not re-tested here.
class FakeEventSource {
	static instances: FakeEventSource[] = [];

	readonly url: string;
	onopen: ((event: Event) => void) | null = null;
	onerror: ((event: Event) => void) | null = null;
	closed = false;
	private listeners = new Map<string, Set<(event: MessageEvent) => void>>();

	constructor(url: string) {
		this.url = url;
		FakeEventSource.instances.push(this);
	}

	addEventListener(name: string, handler: (event: MessageEvent) => void): void {
		const handlers = this.listeners.get(name) ?? new Set();
		handlers.add(handler);
		this.listeners.set(name, handlers);
	}

	close(): void {
		this.closed = true;
	}

	open(): void {
		if (this.closed) throw new Error("cannot open a closed fake EventSource");
		this.onopen?.(new Event("open"));
	}

	fail(): void {
		if (this.closed) throw new Error("cannot fail a closed fake EventSource");
		this.onerror?.(new Event("error"));
	}

	emit(name: string, data: string): void {
		if (this.closed) throw new Error("cannot emit from a closed fake EventSource");
		const event = new MessageEvent(name, { data });
		for (const handler of this.listeners.get(name) ?? []) handler(event);
	}
}

const source = (index: number): FakeEventSource => {
	const instance = FakeEventSource.instances[index];
	if (!instance) throw new Error(`missing fake EventSource ${index}`);
	return instance;
};

const resetStore = () =>
	useSessions.setState({
		sessions: [],
		total: 0,
		badges: {},
		driven: {},
		awaiting: {},
		status: "idle",
		error: "",
	});

describe("connectSessions", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		FakeEventSource.instances = [];
		resetStore();
		vi.stubGlobal("document", Object.assign(new EventTarget(), { visibilityState: "visible" }));
		vi.stubGlobal("window", new EventTarget());
		vi.stubGlobal("EventSource", FakeEventSource as unknown as typeof EventSource);
	});

	afterEach(() => {
		closeSessions();
		vi.unstubAllGlobals();
		vi.useRealTimers();
	});

	it("opens one socket and merges frames into the store", () => {
		connectSessions();
		connectSessions();
		expect(FakeEventSource.instances).toHaveLength(1);
		expect(source(0).url).toBe("/api/stream/sessions");

		source(0).open();
		source(0).emit(
			"reset",
			JSON.stringify({
				total: 2,
				sessions: [meta("a", "2026-10-17T12:00:00Z"), meta("b", "2026-10-17T11:00:00Z")],
				badges: { a: "2" },
				driven: { "/p/a": { status: "working" } },
			}),
		);
		let st = useSessions.getState();
		expect(st.sessions.map((s) => s.key)).toEqual(["a", "b"]);
		expect(st.total).toBe(2);
		expect(st.badges).toEqual({ a: "2" });
		expect(st.status).toBe("ok");

		// Deltas ride the same event name: an upsert merges in place, a
		// removal drops, omitted maps keep what we hold.
		source(0).emit(
			"reset",
			JSON.stringify({
				total: 2,
				upserts: [meta("b", "2026-10-17T13:00:00Z")],
				removed: ["a"],
			}),
		);
		st = useSessions.getState();
		expect(st.sessions.map((s) => s.key)).toEqual(["b"]);
		expect(st.sessions[0].mtime).toBe("2026-10-17T13:00:00Z");
		expect(st.badges).toEqual({ a: "2" });
		expect(st.driven).toEqual({ "/p/a": { status: "working" } });

		// Malformed frames are ignored, not thrown.
		expect(() => source(0).emit("reset", "not json")).not.toThrow();
		expect(useSessions.getState().total).toBe(2);

		// Only reset-named frames are on the wire contract; anything
		// else must not reach apply() and clobber total with undefined.
		source(0).emit("status", JSON.stringify({}));
		expect(useSessions.getState().total).toBe(2);
	});

	it("reconnects with backoff and re-baselines from the fresh socket", () => {
		connectSessions();
		source(0).open();
		source(0).fail();
		vi.advanceTimersByTime(250);
		expect(FakeEventSource.instances).toHaveLength(2);

		source(1).open();
		source(1).emit(
			"reset",
			JSON.stringify({ total: 1, sessions: [meta("z", "2026-10-17T12:00:00Z")] }),
		);
		expect(useSessions.getState().sessions.map((s) => s.key)).toEqual(["z"]);
	});

	it("survives a StrictMode connect-close-connect cycle", () => {
		connectSessions();
		source(0).open();
		closeSessions();
		expect(source(0).closed).toBe(true);

		connectSessions();
		closeSessions();
		expect(source(1).closed).toBe(true);

		// The newest generation is live and delivering.
		connectSessions();
		expect(FakeEventSource.instances).toHaveLength(3);
		expect(source(2).closed).toBe(false);
		source(2).open();
		source(2).emit(
			"reset",
			JSON.stringify({ total: 1, sessions: [meta("k", "2026-10-17T12:00:00Z")] }),
		);
		expect(useSessions.getState().sessions.map((s) => s.key)).toEqual(["k"]);
	});

	it("stops listening after closeSessions", () => {
		connectSessions();
		source(0).open();
		// Arm a backoff reconnect, then close: the pending timer must
		// not open a replacement socket.
		source(0).fail();
		closeSessions();
		vi.advanceTimersByTime(10_000);
		expect(FakeEventSource.instances).toHaveLength(1);

		// A later connect opens a fresh socket.
		connectSessions();
		expect(FakeEventSource.instances).toHaveLength(2);
		expect(source(1).closed).toBe(false);
	});
});
