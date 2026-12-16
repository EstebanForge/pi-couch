// Dictation diagnostics: a capped ring of lifecycle events. Dictation
// deaths are device-state dependent (suspended contexts, lost audio
// focus, pending resumes) and never reproduce on demand, so every step
// logs where it got; a dead session dumps its trail into the error
// toast and window.__picouchDictate for CDP/Safari console pulls.

export type DictateEvent = { t: number; ev: string; detail?: string };

const CAP = 80;
let events: DictateEvent[] = [];
let t0 = Date.now();

export function dictateLog(ev: string, detail?: string): void {
	events.push({ t: Date.now() - t0, ev, detail });
	if (events.length > CAP) events = events.slice(events.length - CAP);
}

export function dumpDictateLog(): string {
	return events
		.map((e) => `[+${(e.t / 1000).toFixed(1)}s] ${e.ev}${e.detail ? ` ${e.detail}` : ""}`)
		.join("\n");
}

export function resetDictateLog(): void {
	events = [];
	t0 = Date.now();
}

if (typeof window !== "undefined") {
	(window as { __picouchDictate?: unknown }).__picouchDictate = { dump: dumpDictateLog };
}
