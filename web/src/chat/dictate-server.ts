// Server dictation: record a clip locally, transcribe it through the
// couch-pi sidecar (Parakeet v3, batch). This is the preferred engine
// everywhere the endpoint answers; the Web Speech and Android native
// bridges in dictate.ts are fallbacks for deployments without it.
//
// The contract mirrors dictate.ts: finals only, then end or error. The
// difference is timing - a legacy stop() aborts recognition, while a
// server stop() means "finish the clip and transcribe it". The caller
// shows a transcribing state between stop and the final callback.
import { audioWav, mergeChunks, resampleTo16k } from "./audio-encode";

const MAX_SECONDS = 30;

export async function probeServerDictation(): Promise<boolean> {
	try {
		const res = await fetch("/api/dictate");
		return res.ok;
	} catch {
		return false;
	}
}

export type ServerDictation = { stop: () => Promise<void> };

export async function startServerDictation(cb: {
	onFinal: (text: string) => void;
	onEnd: () => void;
	onError: (reason: string) => void;
}): Promise<ServerDictation | null> {
	let stream: MediaStream;
	try {
		stream = await navigator.mediaDevices.getUserMedia({
			audio: { channelCount: 1, echoCancellation: true },
		});
	} catch (e) {
		cb.onError(`microphone unavailable (${e instanceof DOMException ? e.name : "error"})`);
		return null;
	}

	const ctx = new AudioContext();
	const rate = ctx.sampleRate;
	let worklet: AudioWorkletNode | null = null;
	const chunks: Float32Array[] = [];
	try {
		// Android WebView refuses module scripts on data:/blob: URLs
		// ("Failed to load worklet module script"), so the processor is
		// served as a real same-origin file from web/public/.
		await ctx.audioWorklet.addModule("/pcm-worklet.js");
		await ctx.resume();
		const src = ctx.createMediaStreamSource(stream);
		worklet = new AudioWorkletNode(ctx, "pcm-tap");
		worklet.port.onmessage = (e) => chunks.push(e.data as Float32Array);
		src.connect(worklet);
		// The render graph only pulls nodes with a path to the destination;
		// an unconnected worklet never runs its process(). The processor
		// never writes its outputs, so this pipe emits silence, not echo.
		worklet.connect(ctx.destination);
	} catch (e) {
		void ctx.close();
		for (const t of stream.getTracks()) t.stop();
		cb.onError(`audio pipeline failed (${e instanceof Error ? e.message.slice(0, 60) : "error"})`);
		return null;
	}

	let alive = true;
	const cap = setTimeout(() => {
		void dictation?.stop();
	}, MAX_SECONDS * 1000);

	const dictation: ServerDictation = {
		stop: async () => {
			if (!alive) return;
			alive = false;
			clearTimeout(cap);
			worklet?.port.close();
			worklet?.disconnect();
			for (const t of stream.getTracks()) t.stop();
			const native = chunks.map((c) => c);
			await ctx.close();
			if (native.length === 0) {
				cb.onError("no audio captured");
				return;
			}
			try {
				const mono = mergeChunks(native);
				const pcm = await resampleTo16k(mono, rate);
				const wav = audioWav(pcm, 16000);
				let res: Response;
				try {
					res = await fetch("/api/dictate", {
						method: "POST",
						headers: { "Content-Type": "audio/wav" },
						body: wav,
					});
				} catch {
					cb.onError("server unreachable");
					return;
				}
				if (!res.ok) {
					cb.onError(`server error ${res.status}`);
					return;
				}
				const out = (await res.json().catch(() => null)) as { text?: string } | null;
				if (!out || typeof out.text !== "string") {
					cb.onError("bad server response");
					return;
				}
				const text = out.text.trim();
				if (text.length === 0) {
					cb.onError("no speech recognized");
					return;
				}
				cb.onFinal(text);
				cb.onEnd();
			} catch {
				cb.onError("audio processing failed");
			}
		},
	};
	return dictation;
}
