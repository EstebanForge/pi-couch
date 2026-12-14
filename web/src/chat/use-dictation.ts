import { useCallback, useEffect, useRef, useState } from "react";
import { type Dictation, dictationSupported, startDictation } from "./dictate";
import { probeServerDictation, startServerDictation } from "./dictate-server";

// Shared dictation engine state for any prompt box: the server sidecar
// (Parakeet) when its endpoint answers, browser/native recognizers
// otherwise. Finals land through onAppend; failures surface through
// onFail while the hook resets itself to idle.
export function useDictation(opts: {
	onAppend: (text: string) => void;
	onFail: (reason: string) => void;
	enabled?: boolean;
}) {
	const [mode, setMode] = useState<"server" | "legacy" | "none">("none");
	const [state, setState] = useState<"off" | "rec" | "busy">("off");
	const active = useRef<Dictation | null>(null);
	const levels = useRef<number[]>([]);

	useEffect(() => {
		let alive = true;
		void probeServerDictation().then((ok) => {
			if (alive) setMode(ok ? "server" : dictationSupported() ? "legacy" : "none");
		});
		return () => {
			alive = false;
			const a = active.current;
			active.current = null;
			void a?.stop();
		};
	}, []);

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
		const start =
			mode === "server"
				? startServerDictation({
						onFinal: opts.onAppend,
						onEnd: () => setState("off"),
						onError: fail,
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
