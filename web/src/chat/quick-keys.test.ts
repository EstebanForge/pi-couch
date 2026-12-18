import { describe, expect, it } from "vitest";
import { spansFullRow, TOOLS, toolEnabled } from "../session-tools";
import { orderKeys, QUICK_KEYS } from "./quick-keys";

describe("spansFullRow", () => {
	it("an odd grid strands its last button, so it takes the whole row", () => {
		expect(spansFullRow(6, 7)).toBe(true);
	});
	it("even grids pair every button", () => {
		expect(spansFullRow(5, 6)).toBe(false);
		expect(spansFullRow(6, 6)).toBe(false);
	});
	it("mid-list odd indexes stay half width", () => {
		expect(spansFullRow(2, 7)).toBe(false);
	});
});

describe("orderKeys", () => {
	it("keeps the default order when nothing is stored", () => {
		expect(orderKeys(null).map((k) => k.id)).toEqual([
			"esc",
			"tab",
			"altenter",
			"restore",
			"space",
			"enter",
			"left",
			"up",
			"down",
			"right",
		]);
	});

	it("applies a stored order and appends omitted keys", () => {
		const ids = orderKeys(["down", "esc"]).map((k) => k.id);
		expect(ids[0]).toBe("down");
		expect(ids[1]).toBe("esc");
		// every key still present exactly once
		expect(new Set(ids).size).toBe(ids.length);
		expect(ids).toContain("altenter");
	});

	it("drops unknown stored ids and keeps every known key", () => {
		const ids = orderKeys(["bogus", "space", "lost"]).map((k) => k.id);
		expect(ids).not.toContain("bogus");
		expect(ids).not.toContain("lost");
		expect(ids[0]).toBe("space");
		expect(new Set(ids).size).toBe(ids.length);
	});
});

describe("restore key", () => {
	const restore = () => QUICK_KEYS.find((k) => k.id === "restore");

	it("presses pi's alt+up", () => {
		expect(restore()?.action).toEqual({ kind: "keys", keys: ["alt+up"] });
	});

	it("needs a driver and a non-empty queue", () => {
		const k = restore();
		expect(k?.enabled("", false, { queueLen: 2 })).toBe(false);
		expect(k?.enabled("working", false, { queueLen: 0 })).toBe(false);
		expect(k?.enabled("working", false)).toBe(false);
		expect(k?.enabled("working", false, { queueLen: 1 })).toBe(true);
		expect(k?.enabled("idle", false, { queueLen: 1 })).toBe(true);
	});
});

describe("compact tool gating", () => {
	it("runs on settled statuses only, driver required", () => {
		const compact = TOOLS.find((t) => t.id === "compact");
		if (!compact) throw new Error("compact tool missing");
		expect(compact?.placement).toBe("overflow");
		for (const bad of ["", "working", "blocked", "error", "unknown"]) {
			expect(toolEnabled(compact, bad)).toBe(false);
		}
		for (const good of ["done", "idle"]) {
			expect(toolEnabled(compact, good)).toBe(true);
		}
	});
});
