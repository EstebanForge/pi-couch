// One entry per key cap in the strip above the composer. Transport is
// the terminal input endpoint; sends ride one promise chain per session
// so taps stay ordered (a lone Esc needs ~150ms to settle on the pty).

/** Context the strip passes so a key can gate on live transcript
 * facts, like the parsed follow-up queue. */
export type QuickKeyContext = { queueLen: number };

export type QuickKey = {
	id: string;
	label: string;
	// keys go to the TUI; queue is the Alt+Enter flow (draft first, then
	// the key, per the spike).
	action: { kind: "keys"; keys: string[] } | { kind: "queue" };
	enabled: (status: string, hasText: boolean, ctx?: QuickKeyContext) => boolean;
};

const hasDriver = (status: string) => status !== "";

export const QUICK_KEYS: QuickKey[] = [
	{
		id: "esc",
		label: "Esc",
		action: { kind: "keys", keys: ["esc"] },
		enabled: (status) => status === "working" || status === "blocked",
	},
	{ id: "tab", label: "Tab", action: { kind: "keys", keys: ["tab"] }, enabled: hasDriver },
	{
		id: "altenter",
		label: "Alt+⏎",
		action: { kind: "queue" },
		enabled: (status, hasText) => status === "working" && hasText,
	},
	{
		// pi's own restore-queued-messages key: pulls the queued rows
		// (steering and follow-ups alike) back into PI's editor on the
		// terminal, joined with blank lines; the phone does not mirror
		// that buffer. The gate counts only the parsed follow-ups panel,
		// so steering-only queues leave the key dark. Same caveat as
		// every key here: an ok reply proves nothing if the name is
		// wrong, so the tap is cheap to retry.
		id: "restore",
		label: "Restore",
		action: { kind: "keys", keys: ["alt+up"] },
		enabled: (status, _hasText, ctx) => status !== "" && (ctx?.queueLen ?? 0) > 0,
	},
	// Space drives extension dialogs (space cycles a settings value or
	// toggles multi-select); in pi's plain editor it inserts the
	// character. A key endpoint may silently no-op unknown names (an ok
	// reply proves nothing), so long selects scroll with held arrows.
	{ id: "space", label: "Space", action: { kind: "keys", keys: ["space"] }, enabled: hasDriver },
	{ id: "enter", label: "⏎", action: { kind: "keys", keys: ["enter"] }, enabled: hasDriver },
	{ id: "left", label: "←", action: { kind: "keys", keys: ["left"] }, enabled: hasDriver },
	{ id: "up", label: "↑", action: { kind: "keys", keys: ["up"] }, enabled: hasDriver },
	{ id: "down", label: "↓", action: { kind: "keys", keys: ["down"] }, enabled: hasDriver },
	{ id: "right", label: "→", action: { kind: "keys", keys: ["right"] }, enabled: hasDriver },
];

// After an Esc, wait before the next key: the lone-Esc finding.
export const ESC_SETTLE_MS = 150;

// orderKeys applies a stored id order (the settings screen's reorder):
// stored ids first in stored order, then any key the stored list omits
// in default order - so a new key always appears without a settings
// visit - and unknown stored ids vanish. Null stored means default.
export function orderKeys(stored: string[] | null): QuickKey[] {
	if (!stored) return QUICK_KEYS;
	const byId = new Map(QUICK_KEYS.map((k) => [k.id, k]));
	const out: QuickKey[] = [];
	for (const id of stored) {
		const k = byId.get(id);
		if (k) {
			out.push(k);
			byId.delete(id);
		}
	}
	return [...out, ...byId.values()];
}
