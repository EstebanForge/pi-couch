// Server dictation: record a clip locally, transcribe it through the
// pi-couch sidecar (Parakeet v3, batch). This is the preferred engine
// everywhere the endpoint answers; the Web Speech and Android native
// bridges in dictate.ts are fallbacks for deployments without it.
//
// The contract mirrors dictate.ts: finals only, then end or error. The
// difference is timing - a legacy stop() aborts recognition, while a
// server stop() means "finish the clip and transcribe it". The caller
// shows a transcribing state between stop and the final callback.
import { audioWav, mergeChunks, resampleTo16k } from "./audio-encode";
import { dictateLog, resetDictateLog } from "./dictate-log";

// Batch clip ceiling: 10 minutes. The recorded clip resamples to 16 kHz
// mono s16 on the client, so a full-cap WAV is ~19 MB — just under the
// relay's 20 MB dictateMaxBytes.
const MAX_SECONDS = 600;

// The platform can strand the pipeline silently: a pending resume on a
// lost gesture, a context suspended by an interruption mid-session.
// These deadlines turn every dead state into a visible error that
// carries the cause.
const START_TIMEOUT_MS = 6000;
const FIRST_FRAME_TIMEOUT_MS = 5000;
const FRAME_RETRY_MS = 2000;

export function withTimeout<T>(p: Promise<T>, ms: number, label: string): Promise<T> {
	return new Promise<T>((resolve, reject) => {
		const t = setTimeout(() => reject(new Error(`${label} stuck ${ms}ms`)), ms);
		p.then(
			(v) => {
				clearTimeout(t);
				resolve(v);
			},
			(e) => {
				clearTimeout(t);
				reject(e instanceof Error ? e : new Error(String(e)));
			},
		);
	});
}

export type ServerDictationProbe = { enabled: boolean; enhance: boolean };

export async function probeServerDictation(): Promise<ServerDictationProbe> {
	try {
		const res = await fetch("/api/dictate");
		if (!res.ok) return { enabled: false, enhance: false };
		const out = (await res.json().catch(() => null)) as { enhance?: boolean } | null;
		return { enabled: true, enhance: !!out?.enhance };
	} catch {
		return { enabled: false, enhance: false };
	}
}

// polishTranscript sends a finished transcript through the server's
// external-model cleanup (ADR-0019 amendment). Null means the polish
// pass failed or is unavailable: the caller keeps the raw text.
export async function polishTranscript(text: string): Promise<string | null> {
	try {
		const res = await fetch("/api/dictate/polish", {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ text }),
		});
		if (!res.ok) return null;
		const out = (await res.json().catch(() => null)) as { text?: string } | null;
		const polished = out?.text?.trim();
		return polished ? polished : null;
	} catch {
		return null;
	}
}

// swapDictatedTail replaces the raw dictation tail with the polished
// text. Shared by every useDictation consumer so all prompt boxes
// polish identically. If the tail no longer matches (user edits during
// the polish window), the user's text wins and the swap is skipped.
export function swapDictatedTail(cur: string, raw: string, polished: string): string {
	const base = cur.trimEnd();
	if (!base.endsWith(raw)) return cur;
	const head = base.slice(0, base.length - raw.length).trimEnd();
	return head ? `${head} ${polished}` : polished;
}

export type ServerDictation = { stop: () => Promise<void> };

// Recording state chirps. Own AudioContext, created lazily: the capture
// context closes with the recording, and these must survive it. Cues are
// decoration - any failure here must never block dictation.
let cueCtx: AudioContext | null = null;
function playCue(dir: "up" | "down") {
	try {
		cueCtx ??= new AudioContext();
		if (cueCtx.state === "suspended") void cueCtx.resume();
		const t0 = cueCtx.currentTime;
		const dur = dir === "up" ? 0.11 : 0.14;
		const osc = cueCtx.createOscillator();
		const gain = cueCtx.createGain();
		osc.type = "sine";
		// Phone speakers barely reproduce anything under ~600 Hz, and
		// media volume often sits low, so both cues stay high and loud.
		osc.frequency.setValueAtTime(dir === "up" ? 660 : 990, t0);
		osc.frequency.exponentialRampToValueAtTime(dir === "up" ? 990 : 660, t0 + dur);
		gain.gain.setValueAtTime(0.0001, t0);
		gain.gain.exponentialRampToValueAtTime(0.22, t0 + 0.015);
		gain.gain.exponentialRampToValueAtTime(0.0001, t0 + dur);
		osc.connect(gain).connect(cueCtx.destination);
		osc.start(t0);
		osc.stop(t0 + dur + 0.02);
	} catch {
		// decoration only
	}
}

export async function startServerDictation(cb: {
	onFinal: (text: string) => void;
	/** Fires after onFinal when enhancement is on: swaps the raw tail. */
	onPolished: (raw: string, polished: string) => void;
	/** The polish pass failed; the raw text stays in place. */
	onPolishFailed: () => void;
	onEnd: () => void;
	onError: (reason: string) => void;
	onLevel?: (rms: number) => void;
	enhance: boolean;
}): Promise<ServerDictation | null> {
	// Before the first await: inside the tap gesture, so the context is
	// allowed to run on iOS where post-await activation may lapse.
	playCue("up");
	resetDictateLog();
	dictateLog("start");
	let stream: MediaStream;
	try {
		stream = await withTimeout(
			navigator.mediaDevices.getUserMedia({
				audio: { channelCount: 1, echoCancellation: true },
			}),
			START_TIMEOUT_MS,
			"microphone",
		);
	} catch (e) {
		dictateLog("gum failed", e instanceof DOMException ? e.name : String(e));
		cb.onError(`microphone unavailable (${e instanceof DOMException ? e.name : "error"})`);
		return null;
	}
	dictateLog("gum ok", `${stream.getAudioTracks().length} track(s)`);

	const ctx = new AudioContext();
	dictateLog("ctx created", ctx.state);
	ctx.onstatechange = () => dictateLog("ctx state", ctx.state);
	const rate = ctx.sampleRate;
	let worklet: AudioWorkletNode | null = null;
	const chunks: Float32Array[] = [];
	let levelSum = 0;
	let levelFrames = 0;
	try {
		// Android WebView refuses module scripts on data:/blob: URLs
		// ("Failed to load worklet module script"), so the processor is
		// served as a real same-origin file from web/public/.
		await withTimeout(
			ctx.audioWorklet.addModule("/pcm-worklet.js"),
			START_TIMEOUT_MS,
			"worklet module",
		);
		await withTimeout(ctx.resume(), START_TIMEOUT_MS, "context resume");
		dictateLog("ctx running", ctx.state);
		const src = ctx.createMediaStreamSource(stream);
		worklet = new AudioWorkletNode(ctx, "pcm-tap");
		worklet.port.onmessage = (e) => {
			const d = e.data as Float32Array;
			if (!gotFrame) {
				gotFrame = true;
				dictateLog("first frame");
				clearTimeout(frameWatch);
				clearTimeout(frameRetry);
			}
			chunks.push(d);
			// Rolling RMS for the live mic strip: batches of ~2400 frames
			// are one emit per ~50ms at device sample rate.
			for (let i = 0; i < d.length; i++) levelSum += d[i] * d[i];
			levelFrames += d.length;
			if (levelFrames >= 2400 && cb.onLevel) {
				cb.onLevel(Math.sqrt(levelSum / levelFrames));
				levelSum = 0;
				levelFrames = 0;
			}
		};
		src.connect(worklet);
		// The render graph only pulls nodes with a path to the destination;
		// an unconnected worklet never runs its process(). The processor
		// never writes its outputs, so this pipe emits silence, not echo.
		worklet.connect(ctx.destination);
	} catch (e) {
		dictateLog("start failed", e instanceof Error ? e.message : String(e));
		void ctx.close();
		for (const t of stream.getTracks()) t.stop();
		cb.onError(`audio pipeline failed (${e instanceof Error ? e.message.slice(0, 60) : "error"})`);
		return null;
	}

	let alive = true;
	let gotFrame = false;
	let silentDeath = false;
	// A rec session that never captures a frame means the platform
	// suspended the context after start (interruption, audio focus
	// loss). One gesture-less resume retry, then fail with the cause
	// instead of sitting silent forever.
	const describe = () => {
		const track = stream.getAudioTracks()[0];
		return `ctx ${ctx.state}, track ${track ? track.readyState : "none"}`;
	};
	const frameWatch = setTimeout(() => {
		dictateLog("no frames", describe());
		void ctx.resume().then(
			() => dictateLog("resume retry ok", ctx.state),
			(e) => dictateLog("resume retry failed", String(e)),
		);
		frameRetry = setTimeout(() => {
			if (alive && !gotFrame) {
				silentDeath = true;
				dictateLog("capture silent", describe());
				void dictation?.stop();
			}
		}, FRAME_RETRY_MS);
	}, FIRST_FRAME_TIMEOUT_MS);
	let frameRetry: ReturnType<typeof setTimeout>;
	const cap = setTimeout(() => {
		void dictation?.stop();
	}, MAX_SECONDS * 1000);

	const dictation: ServerDictation = {
		stop: async () => {
			if (!alive) return;
			alive = false;
			playCue("down");
			clearTimeout(cap);
			clearTimeout(frameWatch);
			clearTimeout(frameRetry);
			dictateLog("stop", `${chunks.length} chunks`);
			try {
				worklet?.port.close();
				worklet?.disconnect();
				for (const t of stream.getTracks()) t.stop();
			} catch (e) {
				dictateLog("teardown failed", String(e));
			}
			const native = chunks.map((c) => c);
			try {
				await ctx.close();
				dictateLog("ctx closed");
			} catch (e) {
				dictateLog("ctx close failed", String(e));
			}
			if (native.length === 0) {
				cb.onError(silentDeath ? `capture silent (${describe()})` : "no audio captured");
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
				if (cb.enhance) {
					const polished = await polishTranscript(text);
					if (polished) {
						cb.onPolished(text, polished);
					} else {
						cb.onPolishFailed();
					}
				}
				cb.onEnd();
			} catch {
				cb.onError("audio processing failed");
			}
		},
	};
	return dictation;
}
