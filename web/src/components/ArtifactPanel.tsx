import { useEffect, useRef, useState } from "react";
import { type Artifact, artifactFileUrl, artifactFsFileUrl } from "../api";
import { type ArtifactFilter, filterByKind } from "../artifacts";
import { useSheetBack } from "../nav";
import {
	FaChevronLeft,
	FaChevronRight,
	FaFile,
	FaFileCode,
	FaFileLines,
	FaImages,
	FaLinkSimple,
	FaTrashCan,
	FaXmark,
} from "./fa";
import { Lightbox } from "./Lightbox";
import { Markdown } from "./Markdown";
import { Spinner } from "./Spinner";

type PanelView = { s: "list" } | { s: "artifact"; art: Artifact; slide: number };

// Pure slideshow helpers, exported for tests.
export const slideNext = (n: number, len: number): number => (len <= 0 ? 0 : (n + 1) % len);
export const slidePrev = (n: number, len: number): number => (len <= 0 ? 0 : (n - 1 + len) % len);

function KindIcon({ kind }: { kind: Artifact["kind"] }) {
	const cls = "shrink-0 text-base-content/50";
	if (kind === "images") return <FaImages size={18} className={cls} />;
	if (kind === "html") return <FaFileCode size={18} className={cls} />;
	if (kind === "url") return <FaLinkSimple size={18} className={cls} />;
	if (kind === "file") return <FaFile size={18} className={cls} />;
	return <FaFileLines size={18} className={cls} />;
}

function kindLabel(kind: Artifact["kind"]): string {
	return kind === "markdown"
		? "Page"
		: kind === "html"
			? "HTML"
			: kind === "images"
				? "Images"
				: kind === "file"
					? "File"
					: "Link";
}

// The host is the part of a link artifact worth reading at a glance;
// the full address lives in the anchor href.
export function urlHost(u?: string): string {
	if (!u) return "Link";
	try {
		return new URL(u).hostname;
	} catch {
		return "Link";
	}
}

function fmtTime(ms?: number): string {
	if (!ms) return "";
	const d = new Date(ms);
	const time = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
	if (d.toDateString() === new Date().toDateString()) return time;
	return `${d.toLocaleDateString([], { month: "short", day: "numeric" })}, ${time}`;
}

// Pure focus decision, exported for tests: consume a chip tap once —
// matching seq yields the viewer to open, anything else yields null.
export function consumeFocus(
	arts: Artifact[] | null,
	focus: { seq: number; n: number } | null,
	handledN: number | null,
): { n: number; view: PanelView } | null {
	if (!focus || focus.n === handledN || arts === null) return null;
	const art = arts.find((a) => a.seq === focus.seq);
	if (!art) return null;
	return { n: focus.n, view: { s: "artifact", art, slide: 0 } };
}

// The tablet side panel and the phone sheet share one component: the
// session screen mounts it inside an aside at md+ and inside a
// full-height sheet below it. Back returns to the list; onClose hides
// the panel (tablet) or the sheet (phone).
export function ArtifactPanel({
	sessionKey,
	arts,
	artsFailed,
	onRetry,
	onClose,
	onDeleteArtifact,
	focus = null,
	sheet = false,
}: {
	sessionKey: string;
	/** the session's derived artifacts; null while the first load runs */
	arts: Artifact[] | null;
	/** the last load failed: offer a retry */
	artsFailed?: boolean;
	onRetry: () => void;
	onClose: () => void;
	/** archives one artifact server-side; false keeps the confirm armed */
	onDeleteArtifact?: (id: string) => Promise<boolean>;
	/** chip taps land here; the panel opens that artifact once */
	focus?: { seq: number; n: number } | null;
	/** mounted in the phone sheet: the detail view takes its own history level */
	sheet?: boolean;
}) {
	const [view, setView] = useState<PanelView>({ s: "list" });
	const [filter, setFilter] = useState<ArtifactFilter>("all");
	const [pending, setPending] = useState<{ art: Artifact; id: string } | null>(null);
	const [deleting, setDeleting] = useState(false);

	// Phone sheet only: without this level the back gesture pops the sheet
	// marker and jumps straight to the chat. The tablet side panel is not
	// a history level.
	useSheetBack(sheet && view.s === "artifact", () => setView({ s: "list" }));

	// A chip tap focuses its artifact exactly once: later refetches or
	// reopens must not yank the reader back (round-3 review).
	const handledFocus = useRef<number | null>(null);
	useEffect(() => {
		const next = consumeFocus(arts, focus, handledFocus.current);
		if (next) {
			handledFocus.current = next.n;
			setView(next.view);
		}
	}, [focus, arts]);

	// The derivation walks oldest-first; the panel reads newest-first
	// through the kind filter (D8).
	const list = arts === null ? [] : filterByKind([...arts].reverse(), filter);

	return (
		<div className="flex min-h-0 flex-1 flex-col bg-base-100">
			<header className="flex h-12 shrink-0 items-center gap-1 border-b border-base-content/8 px-1.5">
				{view.s === "artifact" ? (
					<button
						type="button"
						aria-label="Back to artifacts"
						onClick={() => setView({ s: "list" })}
						className="press-scale flex size-11 items-center justify-center rounded-xl text-muted active:text-base-content"
					>
						<FaChevronLeft size={20} />
					</button>
				) : (
					<span className="flex size-11 items-center justify-center">
						<FaImages size={17} className="text-base-content/60" />
					</span>
				)}
				<span className="min-w-0 truncate text-[15.5px] font-semibold tracking-tight text-base-content">
					{view.s === "artifact" ? view.art.title : "Artifacts"}
				</span>
				<button
					type="button"
					aria-label="Close artifacts"
					onClick={onClose}
					className="press-scale ml-auto flex size-11 items-center justify-center rounded-xl text-muted active:text-base-content"
				>
					<FaXmark size={20} />
				</button>
			</header>

			{arts === null && !artsFailed && (
				<div
					role="status"
					aria-label="Loading artifacts"
					className="flex flex-1 items-center justify-center"
				>
					<Spinner size={22} />
				</div>
			)}
			{artsFailed && (
				<div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-[13px] text-muted">
					<span>Load failed.</span>
					<button
						type="button"
						className="press-scale rounded-xl bg-base-300/60 px-4 py-2 text-[13px] text-base-content active:bg-base-300"
						onClick={onRetry}
					>
						Retry
					</button>
				</div>
			)}
			{arts !== null && !artsFailed && view.s === "list" && (
				<div
					className="flex gap-1.5 overflow-x-auto border-b border-base-content/6 px-3 py-1.5"
					style={{ scrollbarWidth: "none" }}
				>
					{(["all", "images", "markdown", "html", "file", "url"] as const).map((f) => (
						<button
							key={f}
							type="button"
							className={`press-scale min-h-[30px] shrink-0 rounded-lg px-2.5 text-[12px] font-medium transition-all ${
								filter === f
									? "bg-base-300 text-accent"
									: "bg-base-300/40 text-base-content/80 active:bg-base-300"
							}`}
							onClick={() => setFilter(f)}
						>
							{f === "all"
								? "All"
								: f === "markdown"
									? "Pages"
									: f === "html"
										? "HTML"
										: f === "images"
											? "Images"
											: f === "file"
												? "Files"
												: "Links"}
						</button>
					))}
				</div>
			)}
			{arts !== null && !artsFailed && view.s === "list" && (
				<div className="min-h-0 flex-1 overflow-y-auto">
					{list.length === 0 ? (
						<div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center text-[13px] text-muted">
							<FaImages size={22} className="text-base-content/30" />
							<span>{filter === "all" ? "No artifacts yet." : "No artifacts of this kind."}</span>
							<span className="text-[12px]">
								Ask the agent for a page, a plan or screenshots: it declares them with the artifact
								tool.
							</span>
						</div>
					) : (
						<ul>
							{list.map((a) => {
								const row = (
									<>
										<KindIcon kind={a.kind} />
										<span className="flex min-w-0 flex-1 flex-col">
											<span className="truncate text-[14.5px] font-medium text-base-content">
												{a.title}
											</span>
											<span className="text-[11.5px] text-muted">
												{a.kind === "url" ? urlHost(a.url) : kindLabel(a.kind)}
												{a.refs && a.refs.length > 1 ? ` · ${a.refs.length}` : ""}
												{a.time ? ` · ${fmtTime(a.time)}` : ""}
											</span>
										</span>
									</>
								);
								// links and unrenderable files leave the panel: the
								// viewing device's browser owns the tab, sandbox and session
								const linkHref =
									a.kind === "url"
										? a.url
										: a.kind === "file" && a.refs?.[0]
											? artifactFsFileUrl(sessionKey, a.refs[0])
											: undefined;
								const id = a.id;
								return (
									<li key={a.seq} className="flex items-center">
										{linkHref !== undefined ? (
											<a
												href={linkHref}
												target="_blank"
												rel="noopener noreferrer"
												aria-label={`Open ${a.title} in your browser`}
												className="press-scale flex min-h-14 min-w-0 flex-1 items-center gap-3 px-3.5 py-2.5 text-left active:bg-base-200/60"
											>
												{row}
											</a>
										) : (
											<button
												type="button"
												onClick={() => setView({ s: "artifact", art: a, slide: 0 })}
												className="press-scale flex min-h-14 min-w-0 flex-1 items-center gap-3 px-3.5 py-2.5 text-left active:bg-base-200/60"
											>
												{row}
											</button>
										)}
										{id !== undefined && onDeleteArtifact && (
											<button
												type="button"
												aria-label={`Delete ${a.title}`}
												onClick={() => setPending({ art: a, id })}
												className="press-scale flex size-11 shrink-0 items-center justify-center rounded-xl text-muted active:bg-base-200/60 active:text-base-content"
											>
												<FaTrashCan size={16} />
											</button>
										)}
									</li>
								);
							})}
						</ul>
					)}
				</div>
			)}
			{pending && view.s === "list" && (
				<div
					role="alertdialog"
					aria-label={`Delete ${pending.art.title}`}
					className="flex items-center gap-2 border-t border-base-content/8 px-3.5 py-2"
				>
					<span className="min-w-0 flex-1 truncate text-[12.5px] text-muted">
						Delete “{pending.art.title}”?
					</span>
					<button
						type="button"
						className="press-scale rounded-lg px-3 py-1.5 text-[12.5px] text-muted active:bg-base-300/60"
						onClick={() => setPending(null)}
					>
						Keep
					</button>
					<button
						type="button"
						disabled={deleting}
						className="press-scale rounded-lg bg-error/15 px-3 py-1.5 text-[12.5px] font-medium text-error active:bg-error/25 disabled:opacity-50"
						onClick={async () => {
							if (!onDeleteArtifact) return;
							setDeleting(true);
							const ok = await onDeleteArtifact(pending.id);
							setDeleting(false);
							if (ok) setPending(null);
						}}
					>
						{deleting ? "Deleting…" : "Delete"}
					</button>
				</div>
			)}
			{arts !== null && view.s === "artifact" && (
				<ArtifactViewer
					sessionKey={sessionKey}
					art={view.art}
					slide={view.slide}
					onSlide={(slide) => setView({ s: "artifact", art: view.art, slide })}
				/>
			)}
		</div>
	);
}

export function ArtifactViewer({
	sessionKey,
	art,
	slide,
	onSlide,
}: {
	sessionKey: string;
	art: Artifact;
	slide: number;
	onSlide: (n: number) => void;
}) {
	const refs = art.refs ?? [];
	const [zoomSrc, setZoomSrc] = useState<string | null>(null);
	useSheetBack(!!zoomSrc, () => setZoomSrc(null));
	// Workdir files ride the fs door, declared ones the seq door.
	const fileUrl = (ref: string) =>
		art.src === "fs"
			? artifactFsFileUrl(sessionKey, ref)
			: artifactFileUrl(sessionKey, art.seq, ref);
	if (art.kind === "markdown") {
		if (art.content === undefined && art.src === "fs") {
			return <FsMarkdown url={refs[0] ? fileUrl(refs[0]) : undefined} />;
		}
		return (
			<div className="min-h-0 flex-1 overflow-y-auto px-3.5 py-3">
				<Markdown text={art.content ?? ""} />
			</div>
		);
	}
	if (art.kind === "html") {
		const src = refs[0] ? fileUrl(refs[0]) : undefined;
		if (!src) {
			return <ViewerPlaceholder text="The artifact file is gone." />;
		}
		return (
			<div className="min-h-0 flex-1 bg-white">
				<iframe
					src={src}
					title={art.title}
					sandbox="allow-scripts"
					className="size-full border-0"
				/>
			</div>
		);
	}
	// images slideshow
	if (refs.length === 0) {
		return <ViewerPlaceholder text="The artifact files are gone." />;
	}
	const idx = Math.min(Math.max(slide, 0), refs.length - 1);
	const src = fileUrl(refs[idx]);
	return (
		<div className="flex min-h-0 flex-1 flex-col bg-black/80">
			<div className="flex min-h-0 flex-1 items-center justify-center">
				<button
					type="button"
					aria-label="Zoom screenshot"
					className="press-scale cursor-zoom-in"
					onClick={() => setZoomSrc(src)}
				>
					<img
						src={src}
						alt={`${art.title} (${idx + 1} of ${refs.length})`}
						className="max-h-full max-w-full object-contain"
					/>
				</button>
			</div>
			{refs.length > 1 && (
				<div className="flex h-14 shrink-0 items-center justify-center gap-2 text-[13px] text-white/90">
					<button
						type="button"
						aria-label="Previous screenshot"
						onClick={() => onSlide(slidePrev(idx, refs.length))}
						className="press-scale flex size-12 items-center justify-center rounded-xl active:bg-white/10"
					>
						<FaChevronLeft size={20} />
					</button>
					<span aria-live="polite" className="min-w-10 text-center tabular-nums">
						{idx + 1} / {refs.length}
					</span>
					<button
						type="button"
						aria-label="Next screenshot"
						onClick={() => onSlide(slideNext(idx, refs.length))}
						className="press-scale flex size-12 items-center justify-center rounded-xl active:bg-white/10"
					>
						<FaChevronRight size={20} />
					</button>
				</div>
			)}
			{zoomSrc && <Lightbox src={zoomSrc} onClose={() => setZoomSrc(null)} />}
		</div>
	);
}

function ViewerPlaceholder({ text }: { text: string }) {
	return (
		<div className="flex flex-1 items-center justify-center px-6 text-center text-[13px] text-muted">
			<span>{text}</span>
		</div>
	);
}

// Workdir markdown arrives by fetch: the list endpoint carries only
// paths, so the viewer pulls the body on open.
function FsMarkdown({ url }: { url?: string }) {
	const [text, setText] = useState<string | null>(null);
	useEffect(() => {
		if (!url) return;
		let live = true;
		setText(null);
		fetch(url)
			.then((r) => (r.ok ? r.text() : Promise.reject(new Error(String(r.status)))))
			.then((t) => {
				if (live) setText(t);
			})
			.catch(() => {
				if (live) setText("");
			});
		return () => {
			live = false;
		};
	}, [url]);
	if (url === undefined || text === "") {
		return <ViewerPlaceholder text="The artifact file is gone." />;
	}
	if (text === null) {
		return (
			<div
				role="status"
				aria-label="Loading artifact"
				className="flex flex-1 items-center justify-center"
			>
				<Spinner size={22} />
			</div>
		);
	}
	return (
		<div className="min-h-0 flex-1 overflow-y-auto px-3.5 py-3">
			<Markdown text={text} />
		</div>
	);
}
