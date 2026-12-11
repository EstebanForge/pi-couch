import { describe, expect, it } from "vitest";
import { audioWav, mergeChunks, resampleTo16k } from "./audio-encode";

describe("mergeChunks", () => {
	it("concatenates in order", () => {
		const out = mergeChunks([
			Float32Array.from([1, 2]),
			Float32Array.from([3]),
			Float32Array.from([]),
		]);
		expect(Array.from(out)).toEqual([1, 2, 3]);
	});

	it("returns an empty buffer for no chunks", () => {
		expect(mergeChunks([]).length).toBe(0);
	});
});

describe("resampleTo16k", () => {
	it("passes 16k samples through untouched", async () => {
		const samples = Float32Array.from([0.1, 0.2, 0.3]);
		const out = await resampleTo16k(samples, 16000);
		expect(out).toBe(samples);
	});

	it("downsamples a 32k ramp to the right length (linear fallback path)", async () => {
		const n = 32000;
		const samples = new Float32Array(n);
		for (let i = 0; i < n; i++) samples[i] = i / n;
		const out = await resampleTo16k(samples, 32000);
		expect(out.length).toBe(16000);
		// A 0..1 ramp stays a 0..1 ramp after halving the rate.
		expect(out[0]).toBeCloseTo(0, 1);
		expect(out[15999]).toBeGreaterThan(0.98);
	});
});

describe("audioWav", () => {
	it("writes the canonical 44-byte header the sidecar walks", async () => {
		const blob = audioWav(Float32Array.from([0.5, -0.5]), 16000);
		const view = new DataView(await blob.arrayBuffer());
		const str = (at: number, len: number) =>
			Array.from({ length: len }, (_, i) => String.fromCharCode(view.getUint8(at + i))).join("");
		expect(str(0, 4)).toBe("RIFF");
		expect(str(8, 4)).toBe("WAVE");
		expect(str(12, 4)).toBe("fmt ");
		expect(view.getUint32(16, true)).toBe(16);
		expect(view.getUint16(20, true)).toBe(1);
		expect(view.getUint16(22, true)).toBe(1);
		expect(view.getUint32(24, true)).toBe(16000);
		expect(view.getUint16(34, true)).toBe(16);
		expect(str(36, 4)).toBe("data");
		expect(view.getUint32(40, true)).toBe(4);
		expect(blob.size).toBe(48);
	});

	it("encodes s16 little-endian samples", async () => {
		const view = new DataView(await audioWav(Float32Array.from([0.5, -0.5]), 16000).arrayBuffer());
		expect(view.getInt16(44, true)).toBe(Math.round(0.5 * 32767));
		expect(view.getInt16(46, true)).toBe(Math.round(-0.5 * 32768));
	});
});
