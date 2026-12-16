import { useCallback, useEffect, useRef, useState } from "react";
import { type Dictation, dictationSupported, startDictation } from "./dictate";
import { dictateLog } from "./dictate-log";
import { probeServerDictation, startServerDictation } from "./dictate-server";

// A session wedged in busy (start or stop that never settled) locks
// the composer: the toggle guard ignores every tap. The cap force
// resets so the mic recovers without a reload.
const BUSY_CAP_MS = 20000;

// Shared dictation engine state for any prompt box: the server sidecar
// (Parakeet) when its endpoint answers, browser/native recognizers
// otherwise. Finals land through onAppend; a polish pass (external
// model cleanup) rides onPolished/onPolishFail afterwards; failures
// surface through onFail while the hook resets itself to idle.
export function useDictation(opts: {
	onAppend: (text: string) => void;
	/** The polish pass succeeded: swap the raw tail for the polished text. */
	onPolished: (raw: string, polished: string) => void;
	/** The polish pass failed; the raw text stays in place. */
	onPolishFail: () => void;
	onFail: (reason: string) => void;
	enabled?: boolean;
}) {
	const [mode, setMode] = useState<"server" | "legacy" | "none">("none");
	const [state, setState] = useState<"off" | "rec" | "busy" | "improving">("off");
	const [enhance, setEnhance] = useState(false);
	const active = useRef<Dictation | null>(null);
	const levels = useRef<number[]>([]);
	// Dictation session id: polish events from a stale session (a new
	// recording started while its polish was in flight) must not swap text.
	const session = useRef(0);

	useEffect(() => {
		let alive = true;
		void probeServerDictation().then((p) => {
			if (!alive) return;
			setMode(p.enabled ? "server" : dictationSupported() ? "legacy" : "none");
			setEnhance(p.enhance);
		});
		return () => {
			alive = false;
			const a = active.current;
			active.current = null;
			void a?.stop();
		};
	}, []);

	const onFailRef = useRef(opts.onFail);
	useEffect(() => {
		onFailRef.current = opts.onFail;
	});

	useEffect(() => {
		if (state !== "busy") return;
		// Keyed on state only: a streaming session re-renders constantly
		// and would otherwise reset this timer on every render.
		const t = setTimeout(() => {
			dictateLog("busy cap fired");
			active.current = null;
			session.current++;
			setState("off");
			onFailRef.current("dictation stuck; force reset");
		}, BUSY_CAP_MS);
		return () => clearTimeout(t);
	}, [state]);

	const fail = useCallback(
		(reason: string) => {
			opts.onFail(reason);
			setState("off");
			active.current = null;
		},
		[opts.onFail],
	);

	const cancel = useCallback(() => {
		const a = active.current;
		active.current = null;
		setState("off");
		session.current++;
		void a?.stop();
	}, []);

	const toggle = () => {
		if (opts.enabled === false || state === "busy") return;
		const a = active.current;
		if (a) {
			active.current = null;
			setState("busy");
			void a.stop();
			return;
		}
		setState("busy");
		levels.current = [];
		const sid = ++session.current;
		const start =
			mode === "server"
				? startServerDictation({
						enhance,
						onFinal: (t) => {
							if (sid !== session.current) return;
							opts.onAppend(t);
							// The raw text is in the box; polish runs visibly.
							if (enhance) setState("improving");
						},
						onPolished: (raw, polished) => {
							if (sid === session.current) opts.onPolished(raw, polished);
						},
						onPolishFailed: () => {
							if (sid === session.current) opts.onPolishFail();
						},
						onEnd: () => {
							if (sid === session.current) setState("off");
						},
						onError: (reason) => {
							if (sid === session.current) fail(reason);
						},
						onLevel: (rms) => {
							levels.current.push(rms);
							if (levels.current.length > 128) levels.current.shift();
						},
					})
				: Promise.resolve(
						startDictation({
							onFinal: opts.onAppend,
							onEnd: () => setState("off"),
							onError: fail,
						}),
					);
		void start.then((d) => {
			if (!d) return; // engine already reported the reason
			active.current = d;
			setState("rec");
		});
	};

	return {
		mode,
		state,
		recording: mode === "server" && state === "rec",
		levels,
		toggle,
		cancel,
	};
}
