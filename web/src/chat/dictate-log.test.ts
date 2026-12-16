import { afterEach, describe, expect, it, vi } from "vitest";
import { dictateLog, dumpDictateLog, resetDictateLog } from "./dictate-log";

afterEach(() => {
	resetDictateLog();
	vi.unstubAllGlobals();
});

describe("dictate event log", () => {
	it("formats events with an offset clock and detail", () => {
		resetDictateLog();
		dictateLog("gum ok", "1 track");
		const out = dumpDictateLog();
		expect(out).toMatch(/^\[\+0\.0s\] gum ok 1 track$/m);
	});

	it("caps the buffer at the newest events", () => {
		resetDictateLog();
		for (let i = 0; i < 90; i++) dictateLog(`ev${i}`);
		const out = dumpDictateLog();
		expect(out).not.toContain("ev0 ");
		expect(out).toContain("ev89");
		expect(out.split("\n").length).toBe(80);
	});

	it("resets cleanly", () => {
		dictateLog("ev");
		resetDictateLog();
		expect(dumpDictateLog()).toBe("");
	});

	it("attaches a window dumper when window exists", async () => {
		const g = globalThis as unknown as { window?: Record<string, unknown> };
		g.window = {};
		vi.resetModules();
		const mod = await import("./dictate-log");
		mod.resetDictateLog();
		mod.dictateLog("gum ok");
		const w = g.window.__picouchDictate as { dump: () => string };
		expect(w.dump()).toContain("gum ok");
	});
});
