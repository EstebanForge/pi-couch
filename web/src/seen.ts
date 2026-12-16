// Per-device unread tracking: the store remembers when the device last
// had each session open, and a session is unread when its file moved
// since then. localStorage-backed like the other prefs; nothing goes
// to the server, so markers never sync across devices.
import { prefKey, readPref, writePref } from "./prefs";

type SeenState = { first: number; seen: Record<string, number> };

export type { SeenState };

export function seenPrefKey(): string {
	return prefKey("seen");
}

function store(st: SeenState): void {
	writePref(seenPrefKey(), JSON.stringify(st));
}

/** Loads the store; a device's first load seeds the baseline, so the
 * sessions that already existed then never start as unread. The seed
 * persists immediately: without that, every mount until the first
 * opened session would re-seed and hide whatever changed in between. */
export function loadSeen(): SeenState {
	try {
		const raw = readPref(seenPrefKey());
		if (raw) {
			const st = JSON.parse(raw) as SeenState;
			if (typeof st.first === "number" && st.seen && typeof st.seen === "object") return st;
		}
	} catch {
		// corrupt or missing store: a fresh baseline, no throw
	}
	const st = { first: Date.now(), seen: {} };
	store(st);
	return st;
}

/** True when the session's file moved after the device last saw it. */
export function isUnread(st: SeenState, path: string, mtimeMs: number): boolean {
	return mtimeMs > (st.seen[path] ?? st.first);
}

/** Records the session as seen up to mtimeMs and persists. */
export function markSeen(st: SeenState, path: string, mtimeMs: number): void {
	st.seen[path] = mtimeMs;
	store(st);
}
