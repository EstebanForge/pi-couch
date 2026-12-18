// session-tools.ts — one registry for every per-session tool. The header
// strip renders the strip placement; the overflow dialog renders the rest.
// Order by use, not by who was added first (plan rule).

import type { ComponentType } from "react";
import { FaCodeCompare, FaFolder, FaTerminal } from "./components/fa";

export type ToolId = "changes" | "files" | "terminal" | "search" | "compact" | "stop" | "close";

export type Tool = {
	id: ToolId;
	label: string;
	placement: "strip" | "overflow";
	// stage-gated tools are listed but disabled until their stage ships
	disabled?: boolean;
	// driver-gated tools depend on the core status
	enabled?: (status: string) => boolean;
	// tool screens hop sideways from the session screen
	href?: (key: string) => string;
	icon?: ComponentType<{ size?: number; className?: string }>;
};

export const TOOLS: Tool[] = [
	{
		id: "changes",
		label: "Changes",
		placement: "strip",
		href: (k) => `/sessions/${k}/changes`,
		icon: FaCodeCompare,
	},
	{
		id: "files",
		label: "Files",
		placement: "strip",
		href: (k) => `/sessions/${k}/files`,
		icon: FaFolder,
	},
	{
		id: "terminal",
		label: "Terminal",
		placement: "strip",
		href: (k) => `/sessions/${k}/terminal`,
		icon: FaTerminal,
	},
	{ id: "search", label: "Search", placement: "overflow" },
	// pi runs /compact as an editor command; queued mid-turn it lands
	// after the current work, so gate to settled statuses.
	{
		id: "compact",
		label: "Compact context",
		placement: "overflow",
		enabled: (s) => s === "done" || s === "idle",
	},
	// Ctrl-C on an idle pi prompt can exit pi, so stop is working/blocked only.
	{
		id: "stop",
		label: "Stop",
		placement: "overflow",
		enabled: (s) => s === "working" || s === "blocked",
	},
	{ id: "close", label: "Close session", placement: "overflow" },
];

export const toolEnabled = (t: Tool, status: string): boolean =>
	!t.disabled && (!t.enabled || t.enabled(status));

/** Two-column action grid: an odd tool count leaves the last button
 * stranded at half width, so it takes the whole row. */
export const spansFullRow = (index: number, count: number): boolean =>
	count % 2 === 1 && index === count - 1;
