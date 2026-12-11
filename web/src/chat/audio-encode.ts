// Audio helpers shared by the server dictation engine: chunk merge,
// resample to the sidecar's 16 kHz, and s16 WAV encoding. Pure functions
// so the byte-level contract is unit-testable without a microphone.

export function mergeChunks(chunks: Float32Array[]): Float32Array {
	let total = 0;
	for (const c of chunks) total += c.length;
	const out = new Float32Array(total);
	let at = 0;
	for (const c of chunks) {
		out.set(c, at);
		at += c.length;
	}
	return out;
}

// Resamples mono float samples to 16 kHz via OfflineAudioContext, the
// browser's own converter; a linear fallback exists for test contexts
// where offline rendering is unavailable.
export async function resampleTo16k(
	samples: Float32Array,
	fromRate: number,
): Promise<Float32Array> {
	if (fromRate === 16000) return samples;
	const OfflineCtor: typeof OfflineAudioContext | undefined =
		typeof OfflineAudioContext === "undefined" ? undefined : OfflineAudioContext;
	if (OfflineCtor) {
		const frames = Math.max(1, Math.ceil((samples.length / fromRate) * 16000));
		const off = new OfflineCtor(1, frames, 16000);
		const buf = off.createBuffer(1, samples.length, fromRate);
		buf.getChannelData(0).set(samples);
		const src = off.createBufferSource();
		src.buffer = buf;
		src.connect(off.destination);
		src.start();
		const rendered = await off.startRendering();
		return rendered.getChannelData(0);
	}
	const out = new Float32Array(Math.round((samples.length * 16000) / fromRate));
	const ratio = fromRate / 16000;
	for (let i = 0; i < out.length; i++) {
		const p = i * ratio;
		const lo = Math.floor(p);
		const fr = p - lo;
		const a = samples[lo] ?? 0;
		const b = samples[lo + 1] ?? a;
		out[i] = a * (1 - fr) + b * fr;
	}
	return out;
}

// Encodes mono float samples as a 16-bit PCM WAV blob with the exact
// 44-byte canonical header the sidecar's decoder walks.
export function audioWav(samples: Float32Array, rate: number): Blob {
	const dataLen = samples.length * 2;
	const buf = new ArrayBuffer(44 + dataLen);
	const view = new DataView(buf);
	const str = (at: number, s: string) => {
		for (let i = 0; i < s.length; i++) view.setUint8(at + i, s.charCodeAt(i));
	};
	str(0, "RIFF");
	view.setUint32(4, 36 + dataLen, true);
	str(8, "WAVE");
	str(12, "fmt ");
	view.setUint32(16, 16, true);
	view.setUint16(20, 1, true);
	view.setUint16(22, 1, true);
	view.setUint32(24, rate, true);
	view.setUint32(28, rate * 2, true);
	view.setUint16(32, 2, true);
	view.setUint16(34, 16, true);
	str(36, "data");
	view.setUint32(40, dataLen, true);
	let at = 44;
	for (let i = 0; i < samples.length; i++, at += 2) {
		const s = Math.max(-1, Math.min(1, samples[i]));
		view.setInt16(at, Math.round(s < 0 ? s * 0x8000 : s * 0x7fff), true);
	}
	return new Blob([buf], { type: "audio/wav" });
}
