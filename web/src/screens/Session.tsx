import { Dialog, DialogButton } from "konsta/react";
import { memo, useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";
import { Virtuoso, type VirtuosoHandle } from "react-virtuoso";
import type { Artifact } from "../api";
import {
	closeSession,
	getArtifacts,
	getItemText,
	getPeers,
	getTranscriptPage,
	hideArtifact,
	type PeerSession,
	resumeSession,
	rewindLast,
	type StreamItem,
	sendPrompt,
	stopSession,
	type Todo,
	type TranscriptAppend,
	type TranscriptReset,
	type TranscriptStatus,
} from "../api";
import { artifactsBySeq, carriesArtifact } from "../artifacts";
import { isAskTool, stepsAskClass } from "../askTools";
import { replyPillsFor } from "../chat/prose-question";
import { ArtifactPanel } from "../components/ArtifactPanel";
import { Composer } from "../components/Composer";
import { DialogActions } from "../components/DialogActions";
import {
	FaArrowDown,
	FaCaretDown,
	FaCaretRight,
	FaCheck,
	FaChevronLeft,
	FaCircle,
	FaEllipsis,
	FaGaugeHigh,
	FaHourglassHalf,
	FaImages,
	FaLinkSimple,
	FaPencilAlt,
	FaProjector,
	FaXmark,
} from "../components/fa";
import { Lightbox } from "../components/Lightbox";
import { useLongPress } from "../components/longPress";
import { Markdown } from "../components/Markdown";
import { Spinner } from "../components/Spinner";
import { hapticLongPress } from "../haptics";
import { navigate, useSheetBack } from "../nav";
import { prefKey, readPref, writePref } from "../prefs";
import { rewindErrorCopy, rewindOffer } from "../rewind";
import { loadSeen, markSeen } from "../seen";
import { spansFullRow, TOOLS, toolEnabled } from "../session-tools";
import { useSessions } from "../state/sessions";
import {
	addPending,
	type DriverState,
	emptyDriver,
	groupWorkBlocks,
	markPending,
	mergeOlder,
	type PendingMsg,
	pairTools,
	parseSkillExpansion,
	reduceAppend,
	reduceReset,
	reduceStatus,
	removePending,
	type SkillExpansion,
	type ToolPair,
	type WorkBlock,
} from "../state/transcript";
import { isWaiting, STATUS_DOT } from "../status";
import { connectStream, type StreamStatus } from "../stream";

const LIMIT = 2000; // render tail cap; history pages backfill below it
// History page: conversation items per scroll-to-top — the server
// widens the raw fetch past tool rows until this many real messages
// ride along, so one load always shows the conversation advancing.
const PAGE = 5;
// Virtuoso's firstItemIndex headroom: pages decrement it as items
// prepend above, so the index never reaches 0 for a human-scale thread.
const INDEX_BASE = 1_000_000;

let pendingCounter = 0;
const nextPendingId = () => ++pendingCounter;

type Action =
	| { t: "reset"; p: TranscriptReset }
	| { t: "append"; p: TranscriptAppend }
	| { t: "status"; p: TranscriptStatus }
	| { t: "older"; p: StreamItem[] }
	| { t: "add-pending"; id: number; text: string; queued: boolean; at?: number }
	| { t: "mark-pending"; id: number; state: "sent" | "queued" | "unconfirmed" }
	| { t: "remove-pending"; id: number };

function driver(s: DriverState, a: Action): DriverState {
	switch (a.t) {
		case "reset":
			return reduceReset(s, a.p);
		case "append":
			return reduceAppend(s, a.p);
		case "status":
			return reduceStatus(s, a.p);
		case "older":
			return { ...s, items: mergeOlder(s.items, a.p) };
		case "add-pending":
			return addPending(s, a.id, a.text, a.queued, a.at);
		case "mark-pending":
			return markPending(s, a.id, a.state);
		case "remove-pending":
			return removePending(s, a.id);
	}
}

function itemKey(b: WorkBlock): string {
	if (b.type === "status") return "b-status";
	if (b.type === "pending") return `b-pending-${b.msg.id}`;
	if (b.type === "thinking") return `th${b.items[0].seq}`;
	return b.type === "item" ? `s${b.item.seq}` : `b${b.items[0].seq}`;
}

/** Truncated tool output and bash text expand in place: the fetch
 * returns the whole thing once and it stays for the component's life.
 * Content renders diff-colored, since most tool output worth reading
 * is a patch or a log with +/- lines. */
function diffLineClass(ln: string): string {
	if (ln.startsWith("+")) return "text-success";
	if (ln.startsWith("-")) return "text-error";
	if (ln.startsWith("@@")) return "text-accent";
	return "text-muted";
}

function DiffText({ text }: { text: string }) {
	return (
		<div className="whitespace-pre-wrap break-words font-mono text-[11.5px]">
			{text.split("\n").map((ln, i) => (
				// biome-ignore lint/suspicious/noArrayIndexKey: diff rows are positional; the line itself is the identity
				<div key={i} className={diffLineClass(ln)}>
					{ln || "\u00a0"}
				</div>
			))}
		</div>
	);
}

function FullText({ k, it }: { k: string; it: StreamItem }) {
	const [full, setFull] = useState<string | null>(null);
	const [failed, setFailed] = useState(false);
	if (full !== null) {
		return <DiffText text={full} />;
	}
	return (
		<>
			<div className="whitespace-pre-wrap break-words text-muted">{it.text}</div>
			<button
				type="button"
				onClick={() => {
					getItemText(k, it.seq)
						.then(setFull)
						.catch(() => setFailed(true));
				}}
				className="text-[11px] text-accent underline-offset-2 active:scale-[0.98]"
			>
				{failed ? "could not load" : "show all"}
			</button>
		</>
	);
}

// Tool rows read like code clients: "Edited src/a.tsx", "Ran npm test".
// The server's tool summary already carries the path or command; this
// maps the tool name to the past-tense verb in front of it.
function toolVerb(name: string): string {
	const n = name.toLowerCase();
	if (n === "edit") return "Edited";
	if (n === "write") return "Wrote";
	if (n === "read") return "Read";
	if (n === "bash") return "Ran";
	if (n === "grep" || n === "find") return "Searched";
	if (n.startsWith("codegraph")) return "Looked up";
	if (n.startsWith("browser")) return "Browsed";
	if (n.startsWith("todo")) return "Planned";
	if (n.startsWith("memory")) return "Remembered";
	if (n === "git_commit" || n === "commit") return "Committed";
	// Antigravity bridge native events (agy-native-event).
	if (n === "execute") return "Executed";
	if (n === "search_directory" || n === "find_file") return "Searched";
	if (n === "edit_file") return "Edited";
	if (n === "typecheck") return "Checked";
	if (n === "packages") return "Packages";
	return name;
}

// mm:ss under an hour, h:mm:ss beyond; the running-row clock.
function fmtElapsed(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	const sec = s % 60;
	const two = (n: number) => String(n).padStart(2, "0");
	return h > 0 ? `${h}:${two(m)}:${two(sec)}` : `${m}:${two(sec)}`;
}

// Completed-tool duration: "41s", "4m 12s", "1h 03m".
function fmtDur(ms: number): string {
	const s = Math.round(ms / 1000);
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m ${String(s % 60).padStart(2, "0")}s`;
	const h = Math.floor(m / 60);
	return `${h}h ${String(m % 60).padStart(2, "0")}m`;
}

// Ticks once a second; mounted only on the live tool row.
function Elapsed({ from }: { from: number }) {
	const [, setTick] = useState(0);
	useEffect(() => {
		const id = setInterval(() => setTick((t) => t + 1), 1000);
		return () => clearInterval(id);
	}, []);
	return <>{fmtElapsed(Date.now() - from)}</>;
}

function ToolStep({
	pair,
	sessionKey,
	live = false,
	zoom,
}: {
	pair: ToolPair;
	sessionKey: string;
	live?: boolean;
	zoom: (src: string) => void;
}) {
	const [open, setOpen] = useState(false);
	const first = pair.outs[0];
	const last = pair.outs[pair.outs.length - 1];
	const summary = pair.call ? pair.call.text : (first?.text.split("\n")[0] ?? "");
	return (
		<div className="py-0.5">
			<button
				type="button"
				className="flex min-h-9 w-full items-center gap-2 rounded-lg px-1 py-1 text-left text-[12px]"
				onClick={() => setOpen(!open)}
			>
				<span className="shrink-0 text-muted">
					{open ? <FaCaretDown size={12} /> : <FaCaretRight size={12} />}
				</span>
				{pair.call && (
					<span
						className={`shrink-0 ${isAskTool(pair.call.tool_name || "") ? "text-emerald-300" : "text-base-content"}`}
					>
						{toolVerb(pair.call.tool_name || "")}
					</span>
				)}
				<span className="truncate font-mono text-[11px] text-muted">{summary}</span>
				{live && pair.call?.time ? (
					<span className="ml-auto shrink-0 font-mono text-[11px] text-accent tabular-nums">
						<Elapsed from={pair.call.time} />
					</span>
				) : last?.duration_ms ? (
					<span className="ml-auto shrink-0 font-mono text-[11px] text-muted tabular-nums">
						{fmtDur(last.duration_ms)}
					</span>
				) : null}
			</button>
			{open && (
				<div className="ml-3 border-l border-base-300 pl-2">
					{live && pair.call && pair.outs.length === 0 && (
						// The ask tools write only the call while they run; the
						// prompt head is what the terminal shows too.
						<div className="py-0.5 text-[12px]">
							<FullText k={sessionKey} it={pair.call} />
						</div>
					)}
					{pair.call?.body && (
						// Synthesized native events keep their expansion on
						// the call item itself.
						<div className="py-0.5 text-[12px]">
							<DiffText text={pair.call.body} />
						</div>
					)}
					{pair.outs.map((o) => (
						<div key={o.seq} className="py-0.5 text-[12px]">
							{o.truncated ? <FullText k={sessionKey} it={o} /> : <DiffText text={o.text} />}
							{!!o.images && (
								<ChatImage
									src={`/api/sessions/${encodeURIComponent(sessionKey)}/items/${o.seq}/image`}
									zoom={zoom}
									alt="tool attachment"
									className="mt-1 max-h-64 rounded-xl border border-base-300"
								/>
							)}
						</div>
					))}
				</div>
			)}
		</div>
	);
}

function UserBubble({
	item,
	sessionKey,
	zoom,
	rewindable,
	onRewind,
}: {
	item: StreamItem;
	sessionKey: string;
	zoom: (src: string) => void;
	rewindable: boolean;
	onRewind: (it: StreamItem) => void;
}) {
	const press = useLongPress(() => {
		hapticLongPress();
		onRewind(item);
	});
	const exp = parseSkillExpansion(item.text);
	return (
		<div className="flex justify-end px-3.5 py-1.5">
			<div
				{...(rewindable ? { ...press, "data-testid": "rewindable" } : {})}
				className={`max-w-[85%] rounded-2xl rounded-br-sm border border-primary/25 bg-gradient-to-br from-primary/25 to-primary/15 px-3.5 py-2.5 text-[15px] leading-relaxed shadow-surface-sm whitespace-pre-wrap [overflow-wrap:anywhere] ${rewindable ? "select-none" : ""}`}
			>
				{exp && <SkillCard exp={exp} />}
				{exp ? exp.rest : item.text}
				{!!item.images && (
					<ChatImage
						src={`/api/sessions/${encodeURIComponent(sessionKey)}/items/${item.seq}/image`}
						zoom={zoom}
						alt="attachment"
						className="mt-1.5 max-h-64 rounded-xl border border-primary/20"
					/>
				)}
			</div>
		</div>
	);
}

function itemRow(
	it: StreamItem,
	expanded: boolean,
	sessionKey: string,
	zoom: (src: string) => void,
	rewindable: boolean,
	onRewind: (it: StreamItem) => void,
) {
	switch (it.kind) {
		case "user":
			return (
				<UserBubble
					item={it}
					sessionKey={sessionKey}
					zoom={zoom}
					rewindable={rewindable}
					onRewind={onRewind}
				/>
			);
		case "text":
			return <Markdown text={it.text} />;
		case "marker":
			return (
				<div className="px-3 py-1 text-center text-[11px] tracking-wider text-muted uppercase">
					{it.text}
				</div>
			);
		case "error":
			return (
				<div className="mx-3 my-1 rounded-lg border border-error/30 bg-error/10 px-3 py-2">
					<div className="text-[10px] font-medium uppercase tracking-wider text-error/80">
						api error
					</div>
					<div className="mt-0.5 break-words font-mono text-[12px] text-error [overflow-wrap:anywhere]">
						{it.text}
					</div>
				</div>
			);
		case "tool_call":
			return (
				<div className="flex gap-2 px-3 py-0.5 text-[13px]">
					<span className="shrink-0 rounded bg-base-300 px-1.5 font-mono text-[11px] text-accent">
						{it.tool_name || it.kind}
					</span>
					<span className="truncate text-muted">{it.text}</span>
				</div>
			);
		case "bash":
			// Bash output is the one truncated row the show-all affordance
			// skipped; it gets the same fetch-once expansion as tool results.
			return (
				<div className="px-3 py-0.5 pl-10 text-[12px]">
					{it.truncated ? (
						<FullText k={sessionKey} it={it} />
					) : (
						<div className="flex gap-2 text-[13px]">
							<span className="shrink-0 rounded bg-base-300 px-1.5 font-mono text-[11px] text-accent">
								{it.tool_name || it.kind}
							</span>
							<span className="truncate text-muted">{it.text}</span>
						</div>
					)}
				</div>
			);
		case "tool_result":
			return (
				<div className="px-3 py-0.5 pl-10 text-[12px]">
					{it.truncated ? (
						<FullText k={sessionKey} it={it} />
					) : expanded ? (
						<div className="whitespace-pre-wrap break-words text-muted">{it.text}</div>
					) : (
						<span className="line-clamp-1 text-muted">{it.text}</span>
					)}
					{!!it.images && (
						<ChatImage
							src={`/api/sessions/${encodeURIComponent(sessionKey)}/items/${it.seq}/image`}
							zoom={zoom}
							alt="tool attachment"
							className="mt-1 max-h-64 rounded-xl border border-base-300"
						/>
					)}
				</div>
			);
		default:
			return it.truncated ? (
				<div className="px-3 py-0.5 text-[12px]">
					<FullText k={sessionKey} it={it} />
				</div>
			) : (
				<div className="px-3 py-0.5 text-[12px] text-muted">{it.text}</div>
			);
	}
}

// Tappable chat image: opens the fullscreen viewer. Konsta ships no
// photo viewer and Popup is a bare container, so the lightbox is a
// fixed overlay like the app's other full-screen layers.
function ChatImage({
	src,
	zoom,
	alt,
	className,
}: {
	src: string;
	zoom: (src: string) => void;
	alt: string;
	className: string;
}) {
	return (
		<button type="button" className="press-scale block cursor-zoom-in" onClick={() => zoom(src)}>
			<img
				src={src}
				alt={alt}
				loading="lazy"
				draggable={false}
				className={`${className} aspect-auto min-h-[60px] bg-base-300/60 object-contain`}
			/>
		</button>
	);
}

const ThinkingGroup = memo(function ThinkingGroup({ items }: { items: StreamItem[] }) {
	const [open, setOpen] = useState(false);
	return (
		<div className="px-3 py-1">
			<button
				type="button"
				className="press-scale flex min-h-[38px] w-full items-center gap-2 rounded-xl border border-secondary/35 bg-secondary/10 px-3 py-2 text-left text-[12px] text-secondary shadow-surface-sm"
				onClick={() => setOpen(!open)}
			>
				<span>{open ? <FaCaretDown size={12} /> : <FaCaretRight size={12} />}</span>
				<span className="shrink-0 font-medium italic">Thinking</span>
				<span className="rounded-full bg-secondary/20 px-1.5 py-0.5 text-[10px] font-mono opacity-80">
					{items.length}
				</span>
			</button>
			{open && (
				<div className="mt-0.5 space-y-2 px-1">
					{items.map((it) => (
						<div
							key={it.seq}
							className="text-[13px] whitespace-pre-wrap break-words text-muted italic"
						>
							{it.text}
						</div>
					))}
				</div>
			)}
		</div>
	);
});

// pi paints an expanded $skill as a folded purple box-card in its own
// terminal; the chat mirrors that instead of showing the whole skill
// block as bubble text.
const SkillCard = memo(function SkillCard({ exp }: { exp: SkillExpansion }) {
	const [open, setOpen] = useState(false);
	return (
		<>
			<button
				type="button"
				className="mb-1.5 flex w-full items-center gap-1.5 rounded-xl border border-secondary/35 bg-secondary/10 px-2.5 py-1.5 text-left text-[12px] text-secondary"
				onClick={() => setOpen(!open)}
			>
				<span>{open ? <FaCaretDown size={12} /> : <FaCaretRight size={12} />}</span>
				<span className="font-medium">skill {exp.name}</span>
			</button>
			{open && (
				<div className="mb-1.5 max-h-72 overflow-y-auto rounded-xl border border-secondary/25 bg-secondary/5 px-2.5 py-2 text-[12px] leading-relaxed whitespace-pre-wrap break-words text-muted">
					{exp.body}
				</div>
			)}
		</>
	);
});

const Block = memo(function Block({
	block,
	sessionKey,
	zoom,
	rewindable,
	onRewind,
	artifacts,
	onOpenArtifact,
}: {
	block: WorkBlock;
	sessionKey: string;
	zoom: (src: string) => void;
	rewindable: (it: StreamItem) => boolean;
	onRewind: (it: StreamItem) => void;
	artifacts: Map<number, Artifact>;
	onOpenArtifact: (seq: number) => void;
}) {
	const [override, setOverride] = useState<boolean | null>(null);
	if (block.type === "pending") {
		const p = block.msg;
		return (
			// Same box as the real user row: when the append frame swaps
			// this for the item the height must not change, or Virtuoso
			// re-measures and the view twitches.
			<div className="flex justify-end px-3.5 py-1.5">
				<div
					className={`bubble-in max-w-[85%] rounded-2xl rounded-br-sm border border-primary/25 bg-gradient-to-br from-primary/25 to-primary/15 px-3.5 py-2.5 text-[15px] leading-relaxed shadow-surface-sm whitespace-pre-wrap [overflow-wrap:anywhere] ${
						p.state === "unconfirmed" ? "border-warning/40 bg-warning/20 shadow-none" : ""
					} ${p.state === "sending" ? "opacity-75" : ""}`}
				>
					{p.state === "sending" && <Spinner size={14} className="mr-1 text-primary" />}
					{p.state === "queued" && <FaHourglassHalf size={13} className="mr-1 inline-block" />}
					{p.text}
					{p.state === "queued" && (
						<div className="mt-1 text-[10px] text-muted">queued for the end of the turn</div>
					)}
					{p.state === "unconfirmed" && (
						<div className="mt-1 text-[10px] text-warning">
							Not confirmed. Check the transcript before sending again.
						</div>
					)}
				</div>
			</div>
		);
	}
	if (block.type === "status") {
		return block.dialog || block.awaiting ? (
			<div className="flex items-center gap-2 px-3 py-2 text-[13px] text-warning">
				<Spinner size={14} />
				{block.dialog
					? `pi asks: ${block.dialog.title || block.dialog.kind} — open Terminal`
					: "Waiting for input — open Terminal"}
			</div>
		) : (
			<div className="flex items-center gap-2 px-3 py-2 text-[13px] text-muted">
				<Spinner size={14} className={block.status === "blocked" ? "text-error" : "text-primary"} />
				{block.status === "blocked" ? "Waiting for you" : "Working"}
			</div>
		);
	}
	if (block.type === "thinking") {
		return <ThinkingGroup items={block.items} />;
	}
	if (block.type === "item") {
		return itemRow(block.item, true, sessionKey, zoom, rewindable(block.item), onRewind);
	}
	// Steps stay collapsed unless the reader opens them; the live stream
	// already carries the Working marker, so auto-expansion is noise.
	// Expanded, each tool is one titled row (verb + target) with its
	// output nested underneath — the code-client look.
	const pairs = pairTools(block.items);
	const trailing = pairs[pairs.length - 1];
	// A body marks a synthesized native call as complete by
	// construction - without this check a finished session's native
	// rows would count as live and tick forever.
	const live = !!trailing?.call && !trailing.call.body && trailing.outs.length === 0;
	// Steps stay collapsed unless the reader opens them - except a
	// running tool, which stays visible with its live clock until the
	// result lands, then the group folds back.
	const open = override ?? live;
	const names = [...new Set(block.items.map((i) => i.tool_name || i.kind))].slice(0, 3).join(", ");
	const itemNames = block.items.map((i) => i.tool_name || i.kind);
	const askCard = stepsAskClass(itemNames);
	return (
		<div className="px-3 py-1">
			<button
				type="button"
				className={`press-scale flex min-h-[38px] w-full items-center gap-2 rounded-xl border px-3 py-2 text-left text-[12px] shadow-surface-sm ${askCard}`}
				onClick={() => setOverride(!open)}
			>
				<span className="text-muted/80">
					{open ? <FaCaretDown size={12} /> : <FaCaretRight size={12} />}
				</span>
				<span
					className={`font-medium ${askCard.includes("emerald") ? "text-emerald-100/90" : "text-base-content/85"}`}
				>
					{block.items.length} {block.items.length === 1 ? "step" : "steps"} · {names}
					{block.items.length > 3 ? "…" : ""}
				</span>
			</button>
			{pairs.some((p) => p.call && artifacts.has(p.call.seq)) && (
				<div className="mt-0.5 space-y-0.5">
					{pairs.map((p) => {
						const a = p.call ? artifacts.get(p.call.seq) : null;
						if (!a) return null;
						// url artifacts leave the app for the browser, like the panel rows
						return a.kind === "url" ? (
							<a
								key={a.seq}
								href={a.url}
								target="_blank"
								rel="noopener noreferrer"
								aria-label={`Open ${a.title}`}
								className="press-scale flex min-h-9 w-full items-center gap-2 rounded-lg border border-accent/30 bg-accent/10 px-2 py-1 text-left text-[12px] text-accent"
							>
								<FaLinkSimple size={13} className="shrink-0" />
								<span className="min-w-0 flex-1 truncate font-medium">{a.title}</span>
								<span className="shrink-0 text-[10.5px] tracking-wide uppercase opacity-80">
									open link
								</span>
							</a>
						) : (
							<button
								key={a.seq}
								type="button"
								aria-label={`Open ${a.title} in the artifacts panel`}
								onClick={() => onOpenArtifact(a.seq)}
								className="press-scale flex min-h-9 w-full items-center gap-2 rounded-lg border border-accent/30 bg-accent/10 px-2 py-1 text-left text-[12px] text-accent"
							>
								<FaImages size={13} className="shrink-0" />
								<span className="min-w-0 flex-1 truncate font-medium">{a.title}</span>
								<span className="shrink-0 text-[10.5px] tracking-wide uppercase opacity-80">
									open in panel
								</span>
							</button>
						);
					})}
				</div>
			)}
			{open && (
				<div className="mt-0.5">
					{pairs.map((p) => (
						<ToolStep
							key={p.call?.seq ?? p.outs[0]?.seq ?? "pair"}
							pair={p}
							sessionKey={sessionKey}
							live={live && p === trailing}
							zoom={zoom}
						/>
					))}
				</div>
			)}
		</div>
	);
});

export default function SessionScreen({ sessionKey }: { sessionKey: string }) {
	const [state, dispatch] = useReducer(driver, emptyDriver);
	const [conn, setConn] = useState<StreamStatus>("connecting");
	const [query, setQuery] = useState<string | null>(null);
	const [overflow, setOverflow] = useState(false);
	const [confirmClose, setConfirmClose] = useState(false);
	// Long-press rewind (ADR-0010): the confirm target, the in-flight
	// flag, and the composer refill after pi accepts the branch move.
	const [rewindTarget, setRewindTarget] = useState<StreamItem | null>(null);
	const [rewindBusy, setRewindBusy] = useState(false);
	const [prefill, setPrefill] = useState<{ text: string; nonce: number } | null>(null);
	// Reply pills for a prose question: the last assistant text ends in
	// a question and lists options. Idle statuses only; a dialog or a
	// running turn has its own surfaces. Tapping fills the composer,
	// it never sends.
	const replyPills = useMemo(
		() =>
			replyPillsFor({
				status: state.status,
				items: state.items,
				pendingCount: state.pending.length,
				dialog: !!state.dialog,
				awaiting: !!state.awaiting,
			}),
		[state.status, state.items, state.pending, state.dialog, state.awaiting],
	);
	const [renameOpen, setRenameOpen] = useState(false);
	const [renameVal, setRenameVal] = useState("");
	// Reverse pagination: firstItemIndex drops as older pages prepend so
	// Virtuoso anchors the scroll instead of jumping.
	const [firstItemIndex, setFirstItemIndex] = useState(INDEX_BASE);
	const [moreHistory, setMoreHistory] = useState(true);
	const [loadingOlder, setLoadingOlder] = useState(false);
	const paging = useRef(false);
	useSheetBack(overflow, () => setOverflow(false));
	useSheetBack(confirmClose, () => setConfirmClose(false));
	useSheetBack(renameOpen, () => setRenameOpen(false));
	const [lightbox, setLightbox] = useState<string | null>(null);
	// Per-device: the panel remembers open/closed like Antigravity does.
	const [artifactsOpen, setArtifactsOpen] = useState(
		() => readPref(prefKey("artifactsPanel")) === "open",
	);
	const tablet = useTablet();
	// Derived artifacts: one fetch feeds the chips and the panel (the
	// panel is a dumb view). Focus carries the chip tap into the panel
	// (a fresh object every tap, so repeats re-focus).
	const [arts, setArts] = useState<Artifact[] | null>(null);
	const [artsFailed, setArtsFailed] = useState(false);
	const [focus, setFocus] = useState<{ seq: number; n: number } | null>(null);
	const loadArtifacts = useCallback(() => {
		getArtifacts(sessionKey)
			.then((res) => {
				setArts(res.artifacts);
				setArtsFailed(false);
			})
			.catch(() => {
				setArtsFailed(true);
			});
	}, [sessionKey]);
	const toggleArtifacts = useCallback((open: boolean) => {
		setArtifactsOpen(open);
		// closing drops any pending chip focus: a reopen must show the
		// list, not the artifact the stale focus pointed at
		if (!open) setFocus(null);
		writePref(prefKey("artifactsPanel"), open ? "open" : null);
	}, []);
	// Hiding archives server-side; the local filter is just the instant
	// echo — the next refetch would agree.
	const deleteArtifact = useCallback(
		async (id: string) => {
			const r = await hideArtifact(sessionKey, id);
			if (r.ok) setArts((prev) => prev?.filter((x) => x.id !== id) ?? prev);
			return r.ok;
		},
		[sessionKey],
	);
	const openArtifact = useCallback(
		(seq: number) => {
			setFocus((f) => ({ seq, n: (f?.n ?? 0) + 1 }));
			toggleArtifacts(true);
		},
		[toggleArtifacts],
	);
	// Chips and the panel need the derived list from the first paint.
	useEffect(() => {
		loadArtifacts();
	}, [loadArtifacts]);
	useSheetBack(!!lightbox, () => setLightbox(null));
	useSheetBack(artifactsOpen && !tablet, () => {
		toggleArtifacts(false);
		setFocus(null);
	});
	const [notice, setNotice] = useState("");
	const [unreadCount, setUnreadCount] = useState(0);
	const [atBottom, setAtBottom] = useState(true);
	const pinned = useRef(true);
	// Reading anchor: the seq of the assistant text that just landed
	// taller than the viewport. The view parks at its start instead of
	// riding its end, and unread stops ticking until the user re-pins
	// at the bottom or the next user message opens a new turn.
	const anchorSeq = useRef<number | null>(null);
	const pendingAnchor = useRef<number | null>(null);
	const virtuoso = useRef<VirtuosoHandle | null>(null);
	const scroller = useRef<HTMLDivElement | null>(null);
	const dragStart = useRef<{ y: number } | null>(null);
	const taBlur = useRef<HTMLTextAreaElement | null>(null);

	const [streamRetry, setStreamRetry] = useState(0);
	const [resuming, setResuming] = useState(false);
	// True once the session's first tail window landed. Virtuoso mounts
	// only after it: an empty mount latches the initial index at the top
	// and the entry parks mid-history instead of on the latest message.
	const [tailLoaded, setTailLoaded] = useState(false);
	const tailLoadedRef = useRef(false);
	// Bumped when a resume completes so the transcript stream reopens
	// fresh instead of trusting a connection that predates the new driver.
	const [streamGen, setStreamGen] = useState(0);
	const retried = useRef(false);
	const resumeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
	// biome-ignore lint/correctness/useExhaustiveDependencies: streamRetry and streamGen are intentionally tracked to trigger reconnections.
	useEffect(() => {
		const stream = connectStream(`/api/stream/transcript/${encodeURIComponent(sessionKey)}`, {
			onStatus: setConn,
			onEvent: (name, data) => {
				if (name === "reset") {
					// A reset replaces items with the fresh tail: history pages
					// and their index bookkeeping restart with it.
					setFirstItemIndex(INDEX_BASE);
					setMoreHistory(true);
					// The entry reset places the view; only later resets (an
					// in-place edit mid-turn, a reconnect) can carry fresh
					// messages worth anchoring.
					const p = JSON.parse(data) as TranscriptReset;
					if (tailLoadedRef.current) takeAnchorReset(p.items);
					tailLoadedRef.current = true;
					setTailLoaded(true);
					dispatch({ t: "reset", p });
					// A reconnect gap or a rewind renumbers seqs: rederive.
					loadArtifacts();
				} else if (name === "append") {
					const p = JSON.parse(data) as TranscriptAppend;
					takeAnchor(p.items);
					dispatch({ t: "append", p });
					if (carriesArtifact(p.items)) loadArtifacts();
					if (!pinned.current && anchorSeq.current === null && pendingAnchor.current === null) {
						setUnreadCount((c) => c + 1);
					}
				} else if (name === "status")
					dispatch({ t: "status", p: JSON.parse(data) as TranscriptStatus });
			},
		});
		return () => stream.close();
	}, [sessionKey, streamRetry, streamGen]);

	// A radio blip during connect can leave the SSE silently dead — no
	// error event, no frames, an eternal spinner. If nothing has ever
	// carried a status, force one reconnect.
	// biome-ignore lint/correctness/useExhaustiveDependencies: sessionKey resets retried flag on screen change.
	useEffect(() => {
		retried.current = false;
		if (resumeTimer.current) clearTimeout(resumeTimer.current);
		resumeTimer.current = null;
		setResuming(false);
	}, [sessionKey]);
	// biome-ignore lint/correctness/useExhaustiveDependencies: sessionKey resets the timeout per session.
	useEffect(() => {
		if (state.status !== "" || retried.current) return;
		const t = setTimeout(() => {
			retried.current = true;
			setStreamRetry((n) => n + 1);
		}, 12000);
		return () => clearTimeout(t);
	}, [state.status, sessionKey]);

	const blocks = useMemo(() => {
		const q = query?.trim().toLowerCase();
		const items = q ? state.items.filter((it) => it.text.toLowerCase().includes(q)) : state.items;
		const base =
			items.length > LIMIT
				? groupWorkBlocks(items.slice(items.length - LIMIT))
				: groupWorkBlocks(items);
		const out: WorkBlock[] = [...base];
		for (const msg of state.pending) out.push({ type: "pending", msg });
		if (state.dialog || state.awaiting || isWaiting(state.status))
			out.push({
				type: "status",
				dialog: state.dialog,
				awaiting: state.awaiting,
				status: state.status,
			});
		return out;
	}, [state.items, state.pending, state.dialog, state.awaiting, state.status, query]);

	// One history page per top touch. Skipped mid-search: the filtered
	// block list would desync firstItemIndex bookkeeping.
	const loadOlder = () => {
		const oldest = state.items[0];
		if (paging.current || !moreHistory || !oldest || query || state.items.length >= LIMIT) return;
		paging.current = true;
		setLoadingOlder(true);
		getTranscriptPage(sessionKey, oldest.seq, PAGE)
			.then((page) => {
				const merged = mergeOlder(state.items, page.items);
				if (merged.length !== state.items.length) {
					const delta = groupWorkBlocks(merged).length - groupWorkBlocks(state.items).length;
					dispatch({ t: "older", p: page.items });
					if (delta > 0) setFirstItemIndex((fi) => fi - delta);
				}
				setMoreHistory(page.more && merged.length < LIMIT);
			})
			.catch(() => {})
			.finally(() => {
				paging.current = false;
				setLoadingOlder(false);
			});
	};

	// Virtuoso latches startReached against the pre-stream empty list, so
	// the first tail arrival re-checks: a window still parked at the top
	// (short thread, no scroll) fetches its first history page here.
	const loadOlderRef = useRef(loadOlder);
	loadOlderRef.current = loadOlder;
	const hadItems = state.items.length > 0;
	useEffect(() => {
		if (!hadItems) return;
		const t = setTimeout(() => {
			const sc = scroller.current?.querySelector("[data-virtuoso-scroller]");
			if (sc && sc.scrollTop <= 0) loadOlderRef.current();
		}, 60);
		return () => clearTimeout(t);
	}, [hadItems]);

	const meta = useSessions((s) => s.sessions.find((x) => x.key === sessionKey));
	// Leaving the session marks it seen to now: changes that landed
	// while it was open were watched live, so the list must not show
	// a dot for them. The ref keeps the unmount cleanup off the
	// exhaustive-deps hook.
	const seenPath = useRef<string | null>(null);
	seenPath.current = meta?.path ?? null;

	// Other sessions sharing this repo, inside the soft lease window.
	// Read-only coordination: the bar only informs. A failed poll keeps
	// the last list instead of flickering the bar off; hidden tabs skip
	// the tick and refetch on return.
	const [peers, setPeers] = useState<PeerSession[]>([]);
	const [peerTotal, setPeerTotal] = useState(0);
	const [peersOpen, setPeersOpen] = useState(false);
	useEffect(() => {
		let alive = true;
		const pull = () => {
			if (document.hidden) return;
			void getPeers(sessionKey)
				.then((r) => {
					if (!alive) return;
					setPeers(r.peers);
					setPeerTotal(r.total);
				})
				.catch(() => {
					// keep the last good list
				});
		};
		pull();
		const iv = window.setInterval(pull, 60_000);
		const onVisible = () => {
			if (!document.hidden) pull();
		};
		document.addEventListener("visibilitychange", onVisible);
		return () => {
			alive = false;
			window.clearInterval(iv);
			document.removeEventListener("visibilitychange", onVisible);
		};
	}, [sessionKey]);
	useEffect(
		() => () => {
			const path = seenPath.current;
			if (path) markSeen(loadSeen(), path, Date.now());
		},
		[],
	);
	const drivenInfo = useSessions((s) => (meta ? s.driven[meta.path] : undefined));
	const undriven = !!meta && !drivenInfo;
	// A resume is in flight: the composer greys out and the bar spins
	// until the session turns driven again.
	// A resume swaps the driver under the session: the spinner holds
	// until the session turns driven, then the stream reopens. The
	// backstop timer dies with the release so a second resume inside
	// its window cannot be ungreyed early.
	useEffect(() => {
		if (!undriven && resuming) {
			if (resumeTimer.current) clearTimeout(resumeTimer.current);
			resumeTimer.current = null;
			setResuming(false);
			setStreamGen((g) => g + 1);
		}
	}, [undriven, resuming]);
	useEffect(
		() => () => {
			if (resumeTimer.current) clearTimeout(resumeTimer.current);
		},
		[],
	);
	// meta.name refreshes on every watcher tick via the sessions stream;
	// the transcript reset's header only refreshes on reconnect, so the
	// store wins — a /name rename must flip the title without one.
	const title =
		meta?.name ||
		state.header?.name ||
		meta?.first_user ||
		state.header?.first_user ||
		state.items.find((it) => it.kind === "user")?.text.slice(0, 60) ||
		"Session";
	const dot = STATUS_DOT[state.status] ?? "bg-muted";
	const hasItems = state.items.length > 0;
	// Stable identities: fresh closures per tick would re-render every
	// mounted row (and re-parse its markdown) on each stream frame.
	// Fixed-height header region: the loading spinner and the
	// exhaustion note swap inside a constant 36px box, so history loads
	// never shift the list (the old appear/disappear header jumped the
	// content twice per load — the scroll-back clunk).
	const listHeader = useMemo(
		() => ({
			Header: () =>
				!hasItems ? null : (
					<div className="flex h-9 items-center justify-center gap-2 text-[12px] text-muted">
						{loadingOlder ? (
							<>
								<Spinner size={14} />
								Loading older messages…
							</>
						) : !moreHistory ? (
							<span className="text-[11px] text-muted/60">Start of the thread</span>
						) : null}
					</div>
				),
		}),
		[loadingOlder, moreHistory, hasItems],
	);
	// Long-press rewind (ADR-0010): the offer rides the live items ref;
	// only the last user message of an idle driven session gets it.
	const itemsRef = useRef(state.items);
	itemsRef.current = state.items;
	// A newly landed assistant text becomes the reading anchor when the
	// chat is glued to the bottom: the view parks at its start instead
	// of riding its end. Measured after render, so the pick parks in
	// pendingAnchor until Virtuoso draws the block.
	const takeAnchor = (fresh: StreamItem[]) => {
		if (query) return;
		if (fresh.some((it) => it.kind === "user")) {
			anchorSeq.current = null;
			pendingAnchor.current = null;
			return;
		}
		if (!pinned.current) return;
		if (anchorSeq.current !== null || pendingAnchor.current !== null) return;
		const text = [...fresh].reverse().find((it) => it.kind === "text");
		if (!text) return;
		pinned.current = false;
		pendingAnchor.current = text.seq;
	};
	const takeAnchorReset = (items: StreamItem[]) => {
		const known = new Set(itemsRef.current.map((it) => it.seq));
		takeAnchor(items.filter((it) => !known.has(it.seq)));
	};
	// Land the anchor: taller than the viewport parks at its start,
	// shorter hands control back to the bottom follow. A block can sit
	// below Virtuoso's rendered window, so an unseen block over ~900
	// runes jumps there first and measures on the next pass.
	useEffect(() => {
		if (pendingAnchor.current === null || query) return;
		const seq = pendingAnchor.current;
		pendingAnchor.current = null;
		let alive = true;
		const timers: ReturnType<typeof setTimeout>[] = [];
		const settle = (tries: number) => {
			if (!alive) return;
			const sc = scroller.current?.querySelector("[data-virtuoso-scroller]");
			const bi = blocks.findIndex((b) => b.type === "item" && b.item.seq === seq);
			const found = blocks.find((b) => b.type === "item" && b.item.seq === seq);
			const text = found?.type === "item" ? found.item.text : "";
			// Virtuoso stamps data-item-index in absolute index space
			// (position + firstItemIndex, the 1e6 headroom), so the lookup
			// must offset too or the row never matches.
			const row = bi >= 0 ? sc?.querySelector(`[data-item-index="${bi + firstItemIndex}"]`) : null;
			if (!sc || !row) {
				if (bi >= 0 && text.length >= 900) {
					virtuoso.current?.scrollToIndex({ index: bi, align: "start", behavior: "auto" });
				}
				if (tries > 0) timers.push(setTimeout(() => settle(tries - 1), 60));
				else pinned.current = true;
				return;
			}
			if (row.clientHeight <= sc.clientHeight) {
				pinned.current = true;
				virtuoso.current?.scrollToIndex({
					index: blocks.length - 1,
					align: "end",
					behavior: "auto",
				});
				return;
			}
			anchorSeq.current = seq;
			virtuoso.current?.scrollToIndex({ index: bi, align: "start", behavior: "auto" });
		};
		timers.push(setTimeout(() => settle(8), 60));
		return () => {
			alive = false;
			for (const t of timers) clearTimeout(t);
		};
	}, [blocks, query, firstItemIndex]);
	const rewindApi = useMemo(
		() => ({
			canRewind: (it: StreamItem) =>
				rewindOffer(itemsRef.current, it, {
					undriven,
					resuming,
					waiting: isWaiting(state.status),
				}),
			onRewind: (it: StreamItem) => setRewindTarget(it),
		}),
		[undriven, resuming, state.status],
	);
	const artifactMap = useMemo(() => artifactsBySeq(arts ?? []), [arts]);
	const renderItem = useCallback(
		(_: number, b: WorkBlock) => (
			<Block
				block={b}
				sessionKey={sessionKey}
				zoom={setLightbox}
				rewindable={rewindApi.canRewind}
				onRewind={rewindApi.onRewind}
				artifacts={artifactMap}
				onOpenArtifact={openArtifact}
			/>
		),
		[sessionKey, rewindApi, artifactMap, openArtifact],
	);
	const addPendingCb = useCallback((text: string, queued: boolean) => {
		const id = nextPendingId();
		dispatch({ t: "add-pending", id, text, queued });
		pinned.current = true;
		virtuoso.current?.autoscrollToBottom();
		return id;
	}, []);
	const startResume = useCallback(
		(body: string) => {
			if (resuming) return Promise.resolve({ ok: false, error: "busy" });
			setResuming(true);
			return resumeSession(sessionKey, body).then((r) => {
				if (!r.ok) {
					setResuming(false);
				} else {
					// Backstop: the driven flip normally releases the lock;
					// never leave the composer greyed if it never comes.
					if (resumeTimer.current) clearTimeout(resumeTimer.current);
					resumeTimer.current = setTimeout(() => {
						resumeTimer.current = null;
						setResuming(false);
					}, 60_000);
				}
				return r;
			});
		},
		[resuming, sessionKey],
	);
	const markPendingCb = useCallback(
		(id: number, mark: Exclude<PendingMsg["state"], "sending">) =>
			dispatch({ t: "mark-pending", id, state: mark }),
		[],
	);
	const removePendingCb = useCallback((id: number) => dispatch({ t: "remove-pending", id }), []);
	// Queued bubbles live only in this reducer, and a queued message is
	// not in the transcript yet — leaving the thread or reloading would
	// otherwise hide it while pi still holds it in its steering queue.
	// Mirror the list to localStorage and restore it on mount; the
	// reset's reconcile drops any bubble whose item landed meanwhile.
	useEffect(() => {
		const storageKey = prefKey(`pending.${sessionKey}`);
		const raw = readPref(storageKey);
		if (!raw) return;
		try {
			const msgs = JSON.parse(raw) as PendingMsg[];
			for (const m of msgs) {
				if (typeof m.text !== "string" || m.text === "") continue;
				dispatch({
					t: "add-pending",
					id: nextPendingId(),
					text: m.text,
					queued: true,
					at: typeof m.at === "number" ? m.at : 0,
				});
			}
		} catch {
			// junk in storage: drop it
		}
	}, [sessionKey]);
	useEffect(() => {
		const storageKey = prefKey(`pending.${sessionKey}`);
		writePref(storageKey, state.pending.length === 0 ? null : JSON.stringify(state.pending));
	}, [state.pending, sessionKey]);
	// The sheet opens only when the dialog carries real content. The
	// bridge frame can land before the pane parse (up to a detector
	// tick); an empty panel sliding up reads as broken, and the
	// model-picker dialog never parses at all - which is correct, it
	// must not be answered from here.
	const sheetReady = !!(
		state.dialog &&
		((state.dialog.options?.length ?? 0) > 0 ||
			state.dialog.body ||
			(state.dialog.questions?.length ?? 0) > 0 ||
			state.dialog.kind === "input" ||
			// An emptied editor buffer is legitimate: the card's empty
			// box plus Submit is the recovery path after a refused sweep.
			state.dialog.kind === "editor")
	);

	// Hold the last card while the sheet slides out: unmounting at the
	// first null frame collapses the panel height mid-transition, which
	// read as a stuck sliver. Cleared just after the slide ends.
	const [lastDialog, setLastDialog] = useState(state.dialog ?? null);
	useEffect(() => {
		if (state.dialog) {
			setLastDialog(state.dialog);
			return;
		}
		const t = setTimeout(() => setLastDialog(null), 350);
		return () => clearTimeout(t);
	}, [state.dialog]);
	const cardDialog = state.dialog ?? lastDialog;

	const runStop = async () => {
		setOverflow(false);
		const r = await stopSession(sessionKey);
		if (!r.ok) setNotice(r.error === "notdriven" ? "No driver runs this session." : "Stop failed.");
	};

	const runRewind = async () => {
		const item = rewindTarget;
		if (!item || rewindBusy) return;
		setRewindBusy(true);
		const r = await rewindLast(sessionKey, item.seq);
		setRewindBusy(false);
		setRewindTarget(null);
		if (r.ok) {
			setPrefill({ text: item.text, nonce: Date.now() });
			setNotice("Rewound. Edit the message and send it again.");
		} else {
			setNotice(rewindErrorCopy(r.error, r.code));
		}
	};

	// pi's /name command writes a session_info entry, which rides the
	// existing watcher tick and sessions-stream upsert into the title.
	// pi executes /name immediately, idle or mid-turn, so rename is
	// never gated on session state.
	const runRename = async () => {
		const name = renameVal.trim();
		setRenameOpen(false);
		if (!name || name === title) return;
		const r = await sendPrompt(sessionKey, `/name ${name}`);
		if (!r.ok) setNotice("Rename failed.");
	};

	// pi executes /compact as an editor command like /name; the status
	// stream shows the compaction working turn while it runs.
	const runCompact = async () => {
		const r = await sendPrompt(sessionKey, "/compact");
		setNotice(r.ok ? "Compacting context\u2026" : "Compact failed.");
	};

	const runClose = async () => {
		setOverflow(false);
		setConfirmClose(false);
		const r = await closeSession(sessionKey);
		if (!r.ok) {
			setNotice(r.error === "notdriven" ? "No driver runs this session." : "Close failed.");
			return;
		}
		navigate("/", { dir: "back" });
	};

	// Fixed root: out of document flow, so focus scroll and flicks can
	// never drag the header under the status bar. md:flex-row splits the
	// screen when the artifacts panel is open (design doc D9).
	return (
		<div
			className={`fixed inset-x-0 bottom-0 flex flex-col bg-base-100 ${artifactsOpen ? "md:flex-row" : ""}`}
			style={{
				top: "var(--safe-top, 0px)",
				paddingBottom: "var(--safe-bottom, 0px)",
			}}
		>
			{/* Left column: everything the phone screen shows. At md+ with
			    the artifacts panel open it shares the row with the panel. */}
			<div className="flex min-h-0 min-w-0 flex-1 flex-col">
				<header className="header-glass flex h-12 shrink-0 items-center gap-3 border-b border-base-content/8 pl-1.5 pr-3 shadow-surface-sm">
					<button
						type="button"
						onClick={() => history.back()}
						aria-label="Back"
						className="press-scale flex size-11 items-center justify-center rounded-xl text-muted active:text-base-content"
					>
						<FaChevronLeft size={20} />
					</button>
					<div className="flex min-w-0 items-center gap-2">
						{isWaiting(state.status) ? (
							<Spinner
								size={14}
								className={state.status === "blocked" ? "text-error" : "text-primary"}
							/>
						) : (
							<span
								className={`size-2.5 shrink-0 rounded-full transition-all duration-300 ${dot}`}
								title={state.status || "idle"}
							/>
						)}
						<button
							type="button"
							onClick={() => {
								setRenameVal(title === "Session" ? "" : title);
								setRenameOpen(true);
							}}
							className="flex min-w-0 items-center gap-1.5 text-left text-[15.5px] font-semibold tracking-tight text-base-content active:opacity-60"
						>
							<span className="min-w-0 truncate">{title}</span>
							<FaPencilAlt size={13} className="shrink-0 text-base-content/40" />
						</button>
						{(state.dialog || state.awaiting) && (
							<span
								className="shrink-0 rounded-full border border-accent/60 bg-accent/10 px-2 py-0.5 text-[11px] font-medium text-accent shadow-[0_0_6px_rgba(55,181,180,0.3)]"
								title="pi waits on a dialog - open the Terminal"
							>
								{state.dialog ? state.dialog.title || state.dialog.kind : "input"}
							</span>
						)}
					</div>
					<button
						type="button"
						aria-label="Provider Quotas"
						onClick={() => navigate("/quotas", { dir: "fwd" })}
						className="press-scale ml-auto grid h-11 w-11 place-items-center rounded-xl text-muted active:text-base-content"
					>
						<FaGaugeHigh size={20} />
					</button>
				</header>
				{peers.length > 0 && (
					<button
						type="button"
						onClick={() => setPeersOpen(true)}
						className="flex w-full items-center gap-2 border-b border-base-content/6 bg-base-200/50 px-2.5 py-1.5 text-left text-[12px] text-muted backdrop-blur-sm active:bg-base-300/40"
					>
						<span>
							{peerTotal} other agent{peerTotal > 1 ? "s" : ""} in this repo
						</span>
						{peers.some((p) => p.shared.length > 0) && (
							<span className="ml-auto font-medium text-warning">same files touched</span>
						)}
					</button>
				)}
				{/* tool strip */}
				<div
					className="flex gap-1.5 overflow-x-auto border-b border-base-content/6 bg-base-200/50 px-2.5 py-1.5 backdrop-blur-sm"
					style={{ scrollbarWidth: "none" }}
				>
					{TOOLS.filter((t) => t.placement === "strip").map((t) => {
						const Icon = t.icon;
						return (
							<button
								key={t.id}
								type="button"
								disabled={t.disabled}
								aria-label={t.label}
								className="press-scale grid min-h-[36px] w-11 shrink-0 place-items-center rounded-xl bg-base-300/40 text-base-content transition-all active:bg-base-300"
								onClick={() => {
									if (t.href) navigate(t.href(sessionKey), { dir: "side" });
								}}
							>
								{Icon && <Icon size={17} />}
							</button>
						);
					})}
					<button
						type="button"
						aria-label={`Artifacts${arts?.length ? `, ${arts.length}` : ""}`}
						onClick={() => toggleArtifacts(!artifactsOpen)}
						className={`press-scale relative ml-auto grid min-h-[36px] w-11 shrink-0 place-items-center rounded-xl transition-all ${
							artifactsOpen
								? "bg-base-300 text-accent"
								: "bg-base-300/40 text-base-content active:bg-base-300"
						}`}
					>
						<FaProjector size={17} />
						{arts && arts.length > 0 && (
							<span className="absolute -right-0.5 -top-0.5 grid min-w-[16px] place-items-center rounded-full bg-primary px-1 text-[10px] font-semibold leading-[16px] text-primary-content">
								{arts.length > 99 ? "99+" : arts.length}
							</span>
						)}
					</button>
					<button
						type="button"
						className="press-scale min-h-[36px] shrink-0 rounded-xl bg-base-300/40 px-3 text-[13px] text-base-content active:bg-base-300"
						onClick={() => setOverflow(true)}
					>
						<FaEllipsis size={18} />
					</button>
				</div>
				{query !== null && (
					<div className="border-b border-base-content/8 bg-base-200/40 px-3 py-1.5 backdrop-blur-sm">
						<input
							value={query}
							onChange={(e) => setQuery(e.target.value)}
							placeholder="Filter the transcript…"
							className="w-full rounded-xl border border-base-content/10 bg-base-200 px-3.5 py-2 text-[15px] outline-none transition-all focus:border-primary/60 focus:shadow-[0_0_0_2px_rgba(64,157,212,0.18)]"
						/>
					</div>
				)}
				{state.todos.length > 0 && <TodosCard todos={state.todos} />}
				{conn === "offline" && (
					<div className="bg-error/20 px-3 py-1 text-center text-[12px] text-error">
						Reconnecting…
					</div>
				)}
				{notice && <div className="bg-warning/20 px-3 py-1 text-center text-[12px]">{notice}</div>}

				<div
					ref={scroller}
					className="relative min-h-0 flex-1"
					style={{ overscrollBehavior: "contain" }}
					onPointerDown={(e) => {
						dragStart.current = e.pointerType === "touch" ? { y: e.clientY } : null;
					}}
					onPointerUp={(e) => {
						const start = dragStart.current;
						dragStart.current = null;
						if (!start) return;
						// A tap, or a 32px+ downward drag, dismisses the keyboard.
						if (e.clientY - start.y >= 32 || Math.abs(e.clientY - start.y) < 8) {
							taBlur.current?.blur();
						}
					}}
				>
					{tailLoaded && (
						<Virtuoso
							ref={virtuoso}
							data={blocks}
							computeItemKey={(_, b) => itemKey(b)}
							firstItemIndex={firstItemIndex}
							startReached={loadOlder}
							followOutput={(isAtBottom) => (pinned.current && isAtBottom ? "auto" : false)}
							atBottomThreshold={90}
							atBottomStateChange={(bottom) => {
								pinned.current = bottom;
								setAtBottom(bottom);
								if (bottom) {
									setUnreadCount(0);
									anchorSeq.current = null;
								}
							}}
							initialTopMostItemIndex={Math.max(0, blocks.length - 1)}
							className="h-full"
							itemContent={renderItem}
							components={listHeader}
						/>
					)}
					{blocks.length === 0 && (
						<div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-2 text-[13px] text-muted">
							{state.status === "" ? <Spinner size={22} /> : <span>Nothing here yet.</span>}
						</div>
					)}
					{!atBottom && (
						<button
							type="button"
							onClick={() => {
								pinned.current = true;
								virtuoso.current?.scrollToIndex({
									index: blocks.length - 1,
									align: "end",
									behavior: "smooth",
								});
								setUnreadCount(0);
							}}
							className="press-scale absolute bottom-3 right-4 z-20 flex items-center gap-1.5 rounded-full border border-base-content/10 bg-base-200/95 px-3.5 py-2 text-[12px] font-medium text-base-content shadow-surface-lg backdrop-blur-md active:bg-base-300"
						>
							<FaArrowDown size={12} className="text-primary" />
							<span>Latest</span>
							{unreadCount > 0 && (
								<span className="ml-1 rounded-full bg-primary px-1.5 py-0.2 text-[10px] font-bold text-primary-content">
									{unreadCount}
								</span>
							)}
						</button>
					)}
				</div>

				{state.queue.length > 0 && <QueueCard queue={state.queue} />}

				{undriven && (
					<div className="flex items-center gap-2 border-t border-base-300 bg-warning/10 px-3 py-1.5 text-[12px] text-warning">
						{resuming ? (
							<>
								<Spinner className="size-3.5" />
								<span className="min-w-0 flex-1">Resuming the session…</span>
							</>
						) : (
							<>
								<span className="min-w-0 flex-1">Session ended. Sending resumes it.</span>
								<button
									type="button"
									onClick={() => void startResume("")}
									className="shrink-0 rounded-lg border border-warning/40 px-2.5 py-1 text-[12px] active:opacity-60"
								>
									Resume
								</button>
							</>
						)}
					</div>
				)}

				<Composer
					queueLen={state.queue.length}
					replyPills={replyPills}
					onReplyPill={(pill) => setPrefill({ text: pill, nonce: Date.now() })}
					sessionKey={sessionKey}
					status={state.status}
					model={state.model}
					thinking={state.thinking}
					ctxTokens={state.ctx}
					memory={state.memory}
					cwd={state.header?.cwd ?? ""}
					addPending={addPendingCb}
					markPending={markPendingCb}
					removePending={removePendingCb}
					resume={undriven ? startResume : undefined}
					disabled={resuming}
					prefill={prefill}
				/>
			</div>

			{/* Tablet: the artifacts panel takes the right 45% beside the
			    transcript. Phone: a full-height sheet above it. One instance
			    swaps surface classes on the breakpoint, so state and the
			    single fetch survive rotation. */}
			{artifactsOpen && (
				<aside
					aria-label="Artifacts panel"
					className={
						tablet
							? "flex w-[45%] min-w-0 shrink-0 flex-col border-l border-base-content/8"
							: "fixed inset-0 z-40 flex flex-col bg-base-100"
					}
					style={
						tablet
							? undefined
							: {
									paddingTop: "var(--safe-top, 0px)",
									paddingBottom: "var(--safe-bottom, 0px)",
								}
					}
				>
					<ArtifactPanel
						sessionKey={sessionKey}
						arts={arts}
						artsFailed={artsFailed}
						onRetry={loadArtifacts}
						onClose={() => toggleArtifacts(false)}
						onDeleteArtifact={deleteArtifact}
						focus={focus}
						sheet={!tablet}
					/>
				</aside>
			)}

			{/* The answering sheet: slides over the composer bottom-to-top
			    while pi waits. It stays down until the pane parse has the
			    actual content, so it appears once, complete, instead of an
			    empty panel that fills in later. The scrim matches every
			    other panel: the screen dims to say this needs action. It
			    blocks tap-through — answering (or Cancel) is the way out. */}
			<div
				aria-hidden={!sheetReady}
				className={`fixed inset-0 z-40 bg-black/50 transition-opacity duration-200 ease-in ${
					sheetReady ? "opacity-100" : "pointer-events-none opacity-0"
				}`}
			/>
			<div
				aria-hidden={!sheetReady}
				className={`fixed inset-x-0 bottom-0 z-50 transition-transform duration-200 ease-in ${
					sheetReady ? "translate-y-0" : "pointer-events-none translate-y-full"
				}`}
			>
				<div className="rounded-t-2xl border-t border-base-300 bg-base-200 pb-safe-all shadow-2xl">
					<div className="mx-auto mt-2 h-1 w-10 rounded-full bg-base-content/20" />
					{cardDialog && <DialogActions key={cardDialog.id} k={sessionKey} dialog={cardDialog} />}
				</div>
			</div>
			{lightbox && <Lightbox src={lightbox} onClose={() => setLightbox(null)} />}

			{/* The ⋯ command panel: drops top-to-bottom under the safe area
			    and lists every tool on the bar — the strip items and the
			    overflow actions alike — so the whole bar is reachable from
			    one tap. Modern frosted top drawer with M3 emphasized deceleration. */}
			<div
				aria-hidden={!overflow}
				className={`fixed inset-0 z-40 bg-black/60 backdrop-blur-xs transition-opacity duration-250 ease-out ${
					overflow ? "opacity-100" : "pointer-events-none opacity-0"
				}`}
				onClick={() => setOverflow(false)}
			/>
			<div
				aria-hidden={!overflow}
				className={`fixed inset-x-0 top-0 z-50 transition-all duration-300 ease-[cubic-bezier(0.05,0.7,0.1,1)] ${
					overflow ? "translate-y-0 opacity-100" : "pointer-events-none -translate-y-4 opacity-0"
				}`}
			>
				{/* The inset pads inside the box so the closed slide
				    clears the screen edge. */}
				<div
					className="rounded-b-[2rem] border-b border-base-content/10 bg-base-200/95 p-4 shadow-[0_12px_40px_rgba(0,0,0,0.65)] backdrop-blur-2xl"
					style={{ paddingTop: "calc(var(--safe-top, 0px) + 0.75rem)" }}
				>
					<div className="mb-3 flex items-center justify-between px-1">
						<span className="text-[12px] font-bold uppercase tracking-wider text-muted">
							Session Actions
						</span>
						<button
							type="button"
							onClick={() => setOverflow(false)}
							aria-label="Close"
							className="press-scale flex size-8 items-center justify-center rounded-full bg-base-300/80 text-muted active:text-base-content"
						>
							<FaXmark size={14} />
						</button>
					</div>

					<div className="grid grid-cols-2 gap-2 pb-2">
						{TOOLS.map((t, i) => {
							const enabled = toolEnabled(t, state.status);
							const isDangerous = t.id === "close" || t.id === "stop";
							const isSearchActive = t.id === "search" && query !== null;

							return (
								<button
									key={t.id}
									type="button"
									disabled={!enabled}
									onClick={() => {
										setOverflow(false);
										if (t.id === "search") setQuery(query === null ? "" : null);
										else if (t.id === "stop") void runStop();
										else if (t.id === "compact") void runCompact();
										else if (t.id === "close") setConfirmClose(true);
										else if (t.href) navigate(t.href(sessionKey), { dir: "side" });
									}}
									className={`press-scale flex min-h-[50px] items-center justify-between rounded-2xl border px-3.5 py-2.5 text-left transition-all ${
										spansFullRow(i, TOOLS.length) ? "col-span-2 " : ""
									}${
										!enabled
											? "border-base-content/5 bg-base-300/20 text-muted/30"
											: isDangerous
												? "border-error/20 bg-error/10 text-error active:bg-error/20"
												: isSearchActive
													? "border-accent/40 bg-accent/15 text-accent shadow-surface-sm"
													: "border-base-content/8 bg-base-300/60 text-base-content shadow-surface-sm active:bg-base-300"
									}`}
								>
									<span className="text-[14.5px] font-medium leading-snug">{t.label}</span>
									{isSearchActive && (
										<span className="size-2 rounded-full bg-accent shadow-[0_0_8px_rgba(55,181,180,0.8)]" />
									)}
								</button>
							);
						})}
					</div>

					<div className="mx-auto mt-2 h-1.5 w-12 rounded-full bg-base-content/20" />
				</div>
			</div>

			<Dialog
				opened={confirmClose}
				onBackdropClick={() => setConfirmClose(false)}
				title="Close session"
				buttons={
					<>
						<DialogButton onClick={() => setConfirmClose(false)}>Cancel</DialogButton>
						<DialogButton className="!text-error" onClick={() => void runClose()}>
							Close session
						</DialogButton>
					</>
				}
			>
				Close this session? The pi agent exits; the transcript stays readable.
			</Dialog>

			<Dialog
				opened={!!rewindTarget}
				onBackdropClick={() => {
					if (!rewindBusy) setRewindTarget(null);
				}}
				title="Rewind message"
				buttons={
					<>
						<DialogButton onClick={() => setRewindTarget(null)}>Cancel</DialogButton>
						<DialogButton disabled={rewindBusy} onClick={() => void runRewind()}>
							Rewind
						</DialogButton>
					</>
				}
			>
				{rewindTarget && (
					<div>
						<div className="mb-1.5 line-clamp-3 rounded-lg bg-base-200/60 px-2 py-1.5 text-[13px] text-muted">
							{rewindTarget.text}
						</div>
						pi drops this message and everything after it. Its text replaces the composer draft for
						editing.
					</div>
				)}
			</Dialog>

			{/* peers drop from the top like the rename editor */}
			<button
				type="button"
				aria-label="Close peers"
				className={`fixed inset-0 z-40 bg-black/50 transition-opacity duration-200 ${
					peersOpen ? "opacity-100" : "pointer-events-none opacity-0"
				}`}
				onClick={() => setPeersOpen(false)}
			/>
			<div
				className={`fixed inset-x-0 top-0 z-50 transition-transform duration-200 ease-out ${
					peersOpen ? "translate-y-0" : "-translate-y-full"
				}`}
			>
				<div
					className="rounded-b-[2rem] border-b border-base-content/10 bg-base-200/95 p-4 shadow-[0_12px_40px_rgba(0,0,0,0.65)] backdrop-blur-2xl"
					style={{ paddingTop: "calc(var(--safe-top, 0px) + 0.75rem)" }}
				>
					<div className="mb-3 flex items-center justify-between px-1">
						<span className="text-[12px] font-bold uppercase tracking-wider text-muted">
							Other agents in this repo
						</span>
						<button
							type="button"
							onClick={() => setPeersOpen(false)}
							aria-label="Close"
							className="press-scale flex size-8 items-center justify-center rounded-full bg-base-300/80 text-muted active:text-base-content"
						>
							<FaXmark size={14} />
						</button>
					</div>
					<ul className="flex flex-col gap-2">
						{peerTotal > peers.length && (
							<li className="px-1 text-[12px] text-muted">and {peerTotal - peers.length} more</li>
						)}
						{peers.map((p) => (
							<li key={p.key} className="rounded-2xl bg-base-300/40 px-3.5 py-2.5">
								<div className="flex items-center gap-2">
									<span
										className={`size-2 shrink-0 rounded-full ${STATUS_DOT[p.status] ?? "bg-muted"}`}
									/>
									<span className="min-w-0 flex-1 truncate text-[14px] font-medium">
										{p.name || p.key}
									</span>
									<span className="shrink-0 text-[11px] text-muted">{p.status || "unknown"}</span>
								</div>
								{p.files.length > 0 && (
									<div className="mt-1 flex flex-wrap gap-x-2 gap-y-0.5 font-mono text-[11px] leading-4 text-muted">
										{p.files.map((f) => (
											<span
												key={f}
												className={p.shared.includes(f) ? "font-semibold text-warning" : ""}
											>
												{f}
											</span>
										))}
									</div>
								)}
							</li>
						))}
					</ul>
				</div>
			</div>

			{/* rename drops from the top, where the title lives */}
			<button
				type="button"
				aria-label="Cancel rename"
				className={`fixed inset-0 z-40 bg-black/50 transition-opacity duration-200 ${
					renameOpen ? "opacity-100" : "pointer-events-none opacity-0"
				}`}
				onClick={() => setRenameOpen(false)}
			/>
			<div
				className={`fixed inset-x-0 top-0 z-50 transition-transform duration-200 ease-out ${
					renameOpen ? "translate-y-0" : "-translate-y-full"
				}`}
			>
				{/* the inset rides inside the box so the closed slide clears the screen edge */}
				<div
					className="rounded-b-2xl border-b border-base-content/10 bg-base-200 shadow-2xl"
					style={{ paddingTop: "var(--safe-top, 0px)" }}
				>
					<div className="flex flex-col gap-2 p-3">
						<div className="text-[13px] font-semibold uppercase tracking-wider text-muted">
							Rename session
						</div>
						<input
							value={renameVal}
							onChange={(e) => setRenameVal(e.target.value)}
							onKeyDown={(e) => {
								if (e.key === "Enter") void runRename();
							}}
							aria-label="Session name"
							placeholder="New name here"
							className="w-full rounded-2xl border border-base-content/10 bg-base-200/80 px-3 py-2 text-[15px] text-base-content placeholder:text-muted"
						/>
						<div className="flex gap-2">
							<button
								type="button"
								onClick={() => setRenameOpen(false)}
								className="press-scale min-h-[48px] flex-1 rounded-2xl border border-base-content/15 bg-base-300/40 text-[15px] font-semibold text-base-content"
							>
								Cancel
							</button>
							<button
								type="button"
								disabled={!renameVal.trim()}
								onClick={() => void runRename()}
								className="press-scale min-h-[48px] flex-1 rounded-2xl bg-primary text-[15px] font-semibold text-primary-content shadow-[0_2px_12px_rgba(64,157,212,0.4)] disabled:opacity-50"
							>
								Rename
							</button>
						</div>
					</div>
				</div>
			</div>
		</div>
	);
}

// QueueCard mirrors TodosCard for pi's painted follow-up queue (it
// exists only in the pane paint, never in the session file, so the
// detector parses it and the wire carries it). Collapsed by default
// like the todos card; sits above the composer, where queued work is
// about to land.
function QueueCard({ queue }: { queue: string[] }) {
	const [open, setOpen] = useState(false);
	return (
		<div className="border-t border-base-300 px-3 py-2">
			<button
				type="button"
				aria-expanded={open}
				onClick={() => setOpen(!open)}
				className="flex min-h-[36px] w-full items-center gap-2 text-left"
			>
				<span className="text-[11px] tracking-widest text-muted uppercase">Queued</span>
				<span className="text-[11px] text-muted">· {queue.length} · after this run</span>
				<span className="ml-auto text-muted">
					{open ? <FaCaretDown size={12} /> : <FaCaretRight size={12} />}
				</span>
			</button>
			{open && (
				<ul className="max-h-40 space-y-1 overflow-y-auto pt-1">
					{queue.map((q, i) => (
						// The queue is a FIFO of stateless rows with no stable id;
						// position is the identity, so the index key is honest.
						// biome-ignore lint/suspicious/noArrayIndexKey: see above
						<li key={i} className="flex gap-2 text-[13px] text-muted">
							<FaCircle size={7} className="mt-1.5 shrink-0" />
							<span className="min-w-0 [overflow-wrap:anywhere]">{q}</span>
						</li>
					))}
				</ul>
			)}
		</div>
	);
}

// TodoRow renders one rpiv-todo checklist row; the state glyph carries
// the status so the list reads at a glance on a phone.
// Collapsed by default: the header row is the toggle, the checklist
// appears only while open (Esteban's call - the card is noise until
// asked for).
function TodosCard({ todos }: { todos: Todo[] }) {
	const [open, setOpen] = useState(false);
	const done = todos.filter((t) => t.status === "completed").length;
	return (
		<div className="border-b border-base-300 px-3 py-2">
			<button
				type="button"
				aria-expanded={open}
				onClick={() => setOpen(!open)}
				className="flex min-h-[36px] w-full items-center gap-2 text-left"
			>
				<span className="text-[11px] tracking-widest text-muted uppercase">Todos</span>
				<span className="text-[11px] text-muted">
					· {done}/{todos.length}
				</span>
				<span className="ml-auto text-muted">
					{open ? <FaCaretDown size={12} /> : <FaCaretRight size={12} />}
				</span>
			</button>
			{open && (
				<ul className="max-h-40 space-y-1 overflow-y-auto pt-1">
					{todos.map((t) => (
						<TodoRow key={t.id} todo={t} />
					))}
				</ul>
			)}
		</div>
	);
}

function TodoRow({ todo }: { todo: Todo }) {
	const done = todo.status === "completed";
	const active = todo.status === "in_progress";
	return (
		<li
			className={`flex items-center gap-2 text-[13px] ${done ? "text-muted line-through" : active ? "text-base-content" : "text-muted"}`}
		>
			{active ? (
				<Spinner size={11} className="shrink-0 text-primary" />
			) : (
				<span className={`shrink-0 ${done ? "text-success" : "text-muted"}`}>
					{done ? <FaCheck size={11} /> : <FaCircle size={9} className="opacity-50" />}
				</span>
			)}
			<span className="min-w-0 truncate">{todo.subject}</span>
		</li>
	);
}

// The artifacts panel swaps surface at Tailwind's md breakpoint; the
// media query mirrors it so the swap survives rotation without a
// remount.
function useTablet(): boolean {
	const [tablet, setTablet] = useState(
		() => typeof window !== "undefined" && window.matchMedia("(min-width: 768px)").matches,
	);
	useEffect(() => {
		const mq = window.matchMedia("(min-width: 768px)");
		const onChange = (e: MediaQueryListEvent) => setTablet(e.matches);
		mq.addEventListener("change", onChange);
		return () => mq.removeEventListener("change", onChange);
	}, []);
	return tablet;
}
