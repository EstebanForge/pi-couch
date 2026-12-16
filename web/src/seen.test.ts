import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { isUnread, loadSeen, markSeen, seenPrefKey } from "./seen";

let backing: Map<string, string>;
beforeEach(() => {
	backing = new Map();
	(globalThis as Record<string, unknown>).localStorage = {
		getItem: (k: string) => backing.get(k) ?? null,
		setItem: (k: string, v: string) => void backing.set(k, v),
		removeItem: (k: string) => void backing.delete(k),
	};
});
afterEach(() => {
	delete (globalThis as Record<string, unknown>).localStorage;
});

describe("seen", () => {
	it("sessions older than first load are never unread", () => {
		const first = 1_000;
		backing.set(seenPrefKey(), JSON.stringify({ first, seen: {} }));
		expect(isUnread(loadSeen(), "/s/a", first - 1)).toBe(false);
		expect(isUnread(loadSeen(), "/s/a", first)).toBe(false);
	});

	it("a session that changes after first load is unread until opened", () => {
		const first = 1_000;
		backing.set(seenPrefKey(), JSON.stringify({ first, seen: {} }));
		expect(isUnread(loadSeen(), "/s/a", first + 5)).toBe(true);
	});

	it("marking seen clears the marker until the next change", () => {
		const st = loadSeen();
		markSeen(st, "/s/a", 2_000);
		expect(isUnread(st, "/s/a", 2_000)).toBe(false);
		expect(isUnread(st, "/s/a", 2_001)).toBe(true);
		// The mark persisted.
		expect(isUnread(loadSeen(), "/s/a", 2_000)).toBe(false);
	});

	it("a corrupt store degrades to a fresh state", () => {
		backing.set(seenPrefKey(), "{not json");
		const st = loadSeen();
		expect(isUnread(st, "/s/a", 1)).toBe(false);
		expect(() => markSeen(st, "/s/a", 2)).not.toThrow();
	});

	it("a missing store behaves like first load", () => {
		const st = loadSeen();
		expect(isUnread(st, "/s/a", Date.now() + 1)).toBe(true);
	});

	it("the first-load baseline persists, so away time counts", () => {
		loadSeen();
		expect(backing.has(seenPrefKey())).toBe(true);
		// A later mount keeps the original baseline instead of re-seeding.
		const again = loadSeen();
		expect(isUnread(again, "/s/old", 1)).toBe(false);
	});
});
