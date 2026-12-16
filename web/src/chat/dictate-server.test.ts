import { afterEach, describe, expect, it, vi } from "vitest";
import { polishTranscript, probeServerDictation, withTimeout } from "./dictate-server";

// Plain-object fetch stubs, matching the house pattern in bridge.test.ts.
function fetchOk(status: number, body: unknown) {
	return vi.fn(async (_url: string | URL, _init?: RequestInit) => ({
		ok: status >= 200 && status < 300,
		status,
		json: async () => body,
	}));
}

afterEach(() => vi.unstubAllGlobals());

describe("server dictation probe", () => {
	it("carries the enhance flag", async () => {
		vi.stubGlobal("fetch", fetchOk(200, { enabled: true, enhance: true }));
		await expect(probeServerDictation()).resolves.toEqual({ enabled: true, enhance: true });
	});

	it("marks enhance off when the flag is missing", async () => {
		vi.stubGlobal("fetch", fetchOk(200, { enabled: true }));
		await expect(probeServerDictation()).resolves.toEqual({ enabled: true, enhance: false });
	});

	it("treats a 404 as disabled", async () => {
		vi.stubGlobal("fetch", fetchOk(404, "not found"));
		await expect(probeServerDictation()).resolves.toEqual({ enabled: false, enhance: false });
	});

	it("treats a network failure as disabled", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn(async () => {
				throw new Error("down");
			}),
		);
		await expect(probeServerDictation()).resolves.toEqual({ enabled: false, enhance: false });
	});
});

describe("withTimeout", () => {
	it("resolves with the inner value before the deadline", async () => {
		vi.useFakeTimers();
		const p = withTimeout(Promise.resolve("ok"), 1000, "step");
		await vi.advanceTimersByTimeAsync(999);
		await expect(p).resolves.toBe("ok");
	});

	it("rejects with the inner error before the deadline", async () => {
		vi.useFakeTimers();
		const p = withTimeout(Promise.reject(new Error("boom")), 1000, "step");
		const assertion = expect(p).rejects.toThrow("boom");
		await vi.advanceTimersByTimeAsync(10);
		await assertion;
	});

	it("rejects with the labeled error at the deadline", async () => {
		vi.useFakeTimers();
		let settle: (v: string) => void = () => {};
		const p = withTimeout(new Promise<string>((r) => (settle = r)), 1000, "context resume");
		const assertion = expect(p).rejects.toThrow("context resume stuck 1000ms");
		await vi.advanceTimersByTimeAsync(1000);
		await assertion;
		settle("late");
	});

	afterEach(() => vi.useRealTimers());
});

describe("polishTranscript", () => {
	it("posts the transcript JSON to the polish endpoint", async () => {
		const f = fetchOk(200, { text: "clean text" });
		vi.stubGlobal("fetch", f);
		await polishTranscript("raw text");
		expect(String(f.mock.calls[0][0])).toBe("/api/dictate/polish");
		const init = f.mock.calls[0][1] as RequestInit | undefined;
		expect(init?.method).toBe("POST");
		expect(init?.body).toBe(JSON.stringify({ text: "raw text" }));
	});

	it("returns the polished text", async () => {
		vi.stubGlobal("fetch", fetchOk(200, { text: "clean text" }));
		await expect(polishTranscript("raw text")).resolves.toBe("clean text");
	});

	it("returns null on a server error", async () => {
		vi.stubGlobal("fetch", fetchOk(502, { error: "polish failed" }));
		await expect(polishTranscript("raw text")).resolves.toBeNull();
	});

	it("returns null on a network failure", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn(async () => {
				throw new Error("down");
			}),
		);
		await expect(polishTranscript("raw text")).resolves.toBeNull();
	});

	it("returns null on a body without text", async () => {
		vi.stubGlobal("fetch", fetchOk(200, { nope: true }));
		await expect(polishTranscript("raw text")).resolves.toBeNull();
	});

	it("returns null on a blank polished text", async () => {
		vi.stubGlobal("fetch", fetchOk(200, { text: "  " }));
		await expect(polishTranscript("raw text")).resolves.toBeNull();
	});
});
