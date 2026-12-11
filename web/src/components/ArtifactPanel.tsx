import { useEffect, useRef, useState } from "react";
import { type Artifact, artifactFileUrl, getArtifacts } from "../api";
import { FaChevronLeft, FaChevronRight, FaFileCode, FaFileLines, FaImages, FaXmark } from "./fa";
import { Markdown } from "./Markdown";
import { Spinner } from "./Spinner";

type PanelState =
	| { s: "loading" }
	| { s: "ok"; arts: Artifact[] }
	| { s: "error"; message: string };

type PanelView = { s: "list" } | { s: "artifact"; art: Artifact; slide: number };

// Pure slideshow helpers, exported for tests.
export const slideNext = (n: number, len: number): number => (len <= 0 ? 0 : (n + 1) % len);
export const slidePrev = (n: number, len: number): number => (len <= 0 ? 0 : (n - 1 + len) % len);

function KindIcon({ kind }: { kind: Artifact["kind"] }) {
	const cls = "shrink-0 text-base-content/50";
	if (kind === "images") return <FaImages size={18} className={cls} />;
	if (kind === "html") return <FaFileCode size={18} className={cls} />;
	return <FaFileLines size={18} className={cls} />;
}

function kindLabel(kind: Artifact["kind"]): string {
	return kind === "markdown" ? "Page" : kind === "html" ? "HTML" : "Images";
}

function fmtTime(ms?: number): string {
	if (!ms) return "";
	const d = new Date(ms);
	const time = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
	if (d.toDateString() === new Date().toDateString()) return time;
	return `${d.toLocaleDateString([], { month: "short", day: "numeric" })}, ${time}`;
}

// The tablet side panel and the phone sheet share one component: the
// session screen mounts it inside an aside at md+ and inside a
// full-height sheet below it. Back returns to the list; onClose hides
// the panel (tablet) or the sheet (phone).
export function ArtifactPanel({
	sessionKey,
	onClose,
	refreshKey = 0,
	focus = null,
}: {
	sessionKey: string;
	onClose: () => void;
	/** bumps when the session learns of a new artifact (SSE): refetch */
	refreshKey?: number;
	/** chip taps land here; the panel opens that artifact */
	focus?: { seq: number; n: number } | null;
}) {
	const [state, setState] = useState<PanelState>({ s: "loading" });
	const [view, setView] = useState<PanelView>({ s: "list" });

	useEffect(() => {
		let alive = true;
		setView({ s: "list" });
		setState({ s: "loading" });
		getArtifacts(sessionKey)
			.then((res) => {
				if (alive) setState({ s: "ok", arts: res.artifacts });
			})
			.catch((err: unknown) => {
				if (alive) {
					setState({ s: "error", message: err instanceof Error ? err.message : "load failed" });
				}
			});
		return () => {
			alive = false;
		};
	}, [sessionKey]);

	// Live arrival: a version bump refetches without clobbering the
	// open viewer; the merge lands in state only.
	const first = useRef(true);
	// biome-ignore lint/correctness/useExhaustiveDependencies: refreshKey is a trigger: the version bump refetches the derived list
	useEffect(() => {
		if (first.current) {
			first.current = false;
			return;
		}
		let alive = true;
		getArtifacts(sessionKey)
			.then((res) => {
				if (alive) setState({ s: "ok", arts: res.artifacts });
			})
			.catch(() => {
				// keep the current list; the next bump retries
			});
		return () => {
			alive = false;
		};
	}, [refreshKey, sessionKey]);

	// A chip tap focuses its artifact once the list carries it.
	useEffect(() => {
		if (!focus || state.s !== "ok") return;
		const art = state.arts.find((a) => a.seq === focus.seq);
		if (art) setView({ s: "artifact", art, slide: 0 });
	}, [focus, state]);

	// The derivation walks oldest-first; the panel reads newest-first.
	const arts = state.s === "ok" ? [...state.arts].reverse() : [];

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

			{state.s === "loading" && (
				<div
					role="status"
					aria-label="Loading artifacts"
					className="flex flex-1 items-center justify-center"
				>
					<Spinner size={22} />
				</div>
			)}
			{state.s === "error" && (
				<div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-[13px] text-muted">
					<span>{state.message}</span>
					<button
						type="button"
						className="press-scale rounded-xl bg-base-300/60 px-4 py-2 text-[13px] text-base-content active:bg-base-300"
						onClick={() => {
							// the alive guard above is gone by now; a fresh
							// session key cannot arrive between render and tap
							setState({ s: "loading" });
							getArtifacts(sessionKey)
								.then((res) => setState({ s: "ok", arts: res.artifacts }))
								.catch(() => setState({ s: "error", message: "load failed" }));
						}}
					>
						Retry
					</button>
				</div>
			)}
			{state.s === "ok" && view.s === "list" && (
				<div className="min-h-0 flex-1 overflow-y-auto">
					{arts.length === 0 ? (
						<div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center text-[13px] text-muted">
							<FaImages size={22} className="text-base-content/30" />
							<span>No artifacts yet.</span>
							<span className="text-[12px]">
								Ask the agent for a page, a plan or screenshots: it declares them with the artifact
								tool.
							</span>
						</div>
					) : (
						<ul>
							{arts.map((a) => (
								<li key={a.seq}>
									<button
										type="button"
										onClick={() => setView({ s: "artifact", art: a, slide: 0 })}
										className="press-scale flex min-h-14 w-full items-center gap-3 px-3.5 py-2.5 text-left active:bg-base-200/60"
									>
										<KindIcon kind={a.kind} />
										<span className="flex min-w-0 flex-1 flex-col">
											<span className="truncate text-[14.5px] font-medium text-base-content">
												{a.title}
											</span>
											<span className="text-[11.5px] text-muted">
												{kindLabel(a.kind)}
												{a.refs && a.refs.length > 1 ? ` · ${a.refs.length}` : ""}
												{a.time ? ` · ${fmtTime(a.time)}` : ""}
											</span>
										</span>
									</button>
								</li>
							))}
						</ul>
					)}
				</div>
			)}
			{state.s === "ok" && view.s === "artifact" && (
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
	if (art.kind === "markdown") {
		return (
			<div className="min-h-0 flex-1 overflow-y-auto px-3.5 py-3">
				<Markdown text={art.content ?? ""} />
			</div>
		);
	}
	if (art.kind === "html") {
		const src = refs[0] ? artifactFileUrl(sessionKey, art.seq, refs[0]) : undefined;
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
	const src = artifactFileUrl(sessionKey, art.seq, refs[idx]);
	return (
		<div className="flex min-h-0 flex-1 flex-col bg-black/80">
			<div className="flex min-h-0 flex-1 items-center justify-center">
				<img
					src={src}
					alt={`${art.title} (${idx + 1} of ${refs.length})`}
					className="max-h-full max-w-full object-contain"
				/>
			</div>
			{refs.length > 1 && (
				<div className="flex h-12 shrink-0 items-center justify-center gap-2 text-[13px] text-white/90">
					<button
						type="button"
						aria-label="Previous screenshot"
						onClick={() => onSlide(slidePrev(idx, refs.length))}
						className="press-scale flex size-11 items-center justify-center rounded-xl active:bg-white/10"
					>
						<FaChevronLeft size={16} />
					</button>
					<span aria-live="polite" className="min-w-10 text-center tabular-nums">
						{idx + 1} / {refs.length}
					</span>
					<button
						type="button"
						aria-label="Next screenshot"
						onClick={() => onSlide(slideNext(idx, refs.length))}
						className="press-scale flex size-11 items-center justify-center rounded-xl active:bg-white/10"
					>
						<FaChevronRight size={16} />
					</button>
				</div>
			)}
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
