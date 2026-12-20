// Changes.tsx — /sessions/{key}/changes: working-tree file list, one
// file's diff, per-line comment drafts in the device tray (the legacy
// trayKey format, so drafts survive), Send All through the core.
import { Sheet, Toast } from "konsta/react";
import { useCallback, useEffect, useRef, useState } from "react";
import type {
	ChangeFile,
	ChangesDiff,
	ChangesList,
	Commit,
	PendingComment,
	RepoHit,
	SessionCommit,
} from "../api";
import {
	getChanges,
	getCommitDiff,
	getCommitFiles,
	getCommits,
	getDiff,
	getLog,
	getRepos,
	sendAllComments,
} from "../api";
import { parseDiff } from "../changes-diff";
import { dropPick, loadPick, pickerMode, savePick } from "../changes-repos";
import { FaXmark } from "../components/fa";
import { ScreenHeader } from "../components/ScreenHeader";
import { relTime } from "../fmt";
import { useSheetBack } from "../nav";
import { connectStream } from "../stream";

// Same key and shape the templ island used: drafts written there are
// still here after the rewrite.
// Legacy couch-pi-cmts fallback: the 2026-10-21 rename moved the
// prefix; comment drafts written before it must survive.
const trayKey = (key: string): string => `pi-couch-cmts:${key}`;
const trayRead = (key: string): string | null => {
	try {
		const v = localStorage.getItem(trayKey(key));
		if (v !== null) return v;
		const legacy = localStorage.getItem(`couch-pi-cmts:${key}`);
		if (legacy === null) return null;
		localStorage.setItem(trayKey(key), legacy);
		localStorage.removeItem(`couch-pi-cmts:${key}`);
		return legacy;
	} catch {
		return null;
	}
};

function loadTray(key: string): PendingComment[] {
	try {
		const raw = trayRead(key);
		return raw ? (JSON.parse(raw) as PendingComment[]) : [];
	} catch {
		return [];
	}
}

function saveTray(key: string, cs: PendingComment[]): void {
	try {
		localStorage.setItem(trayKey(key), JSON.stringify(cs));
	} catch {
		// storage blocked: drafts stay in memory for this view
	}
}

type CommentSide = "old" | "new";
const rowAnchor = (r: {
	line?: number;
	oldLine?: number;
}): { line: number; side: CommentSide } | null =>
	r.line !== undefined
		? { line: r.line, side: "new" }
		: r.oldLine !== undefined
			? { line: r.oldLine, side: "old" }
			: null;

const LABEL_COLOR: Record<string, string> = {
	mod: "bg-warning/20 text-warning",
	new: "bg-success/20 text-success",
	del: "bg-error/20 text-error",
	ren: "bg-accent/20 text-accent",
};

export default function ChangesScreen({ sessionKey }: { sessionKey: string }) {
	const [list, setList] = useState<ChangesList | null>(null);
	const [error, setError] = useState("");
	const [openFile, setOpenFile] = useState<string | null>(null);
	const [diff, setDiff] = useState<ChangesDiff | null>(null);
	const [picked, setPicked] = useState<string | null>(() => loadPick(sessionKey));
	const [repos, setRepos] = useState<RepoHit[] | null>(null);
	const [view, setView] = useState<"changes" | "history">("changes");
	const [commits, setCommits] = useState<Commit[] | null>(null);
	const [logLoading, setLogLoading] = useState(false);
	const [openCommit, setOpenCommit] = useState<Commit | null>(null);
	const [commitFiles, setCommitFiles] = useState<ChangeFile[] | null>(null);
	const [commitFilesLoading, setCommitFilesLoading] = useState(false);
	// Commits this session's own tool results reported, for the
	// history badges.
	const [sessionCommits, setSessionCommits] = useState<SessionCommit[]>([]);
	const [tray, setTray] = useState<PendingComment[]>(() => loadTray(sessionKey));
	const [scope, setScope] = useState<"all" | "session">("all");
	const [sheet, setSheet] = useState<{
		file: string;
		line: number;
		side: CommentSide;
		snippet: string;
	} | null>(null);
	const [draft, setDraft] = useState("");
	const [sending, setSending] = useState(false);
	const [toast, setToast] = useState("");
	const toastTimer = useRef(0);

	const refreshSeq = useRef(0);
	const say = useCallback((msg: string) => {
		setToast(msg);
		window.clearTimeout(toastTimer.current);
		toastTimer.current = window.setTimeout(() => setToast(""), 2500);
	}, []);

	const refresh = useCallback(
		(file: string | null) => {
			const seq = ++refreshSeq.current;
			void getChanges(sessionKey, picked ?? undefined, scope === "session" ? "session" : undefined)
				.then((l) => {
					// A slow answer from an older toggle must not win.
					if (seq !== refreshSeq.current) return;
					setList(l);
					setError("");
				})
				.catch((e: unknown) => {
					setError(String(e));
					// A refused pin (server 400: repo gone or unjailed)
					// drops and rescans; a stale pin must not dead-end.
					if (picked && String(e).includes("400")) {
						dropPick(sessionKey);
						setPicked(null);
						setRepos(null);
					}
				});
			if (file) {
				void getDiff(sessionKey, file, picked ?? undefined)
					.then(setDiff)
					.catch(() => setDiff(null));
			}
		},
		[sessionKey, picked, scope],
	);

	const scan = useCallback(
		(autopick: boolean) => {
			setRepos(null);
			void getRepos(sessionKey)
				.then(({ repos: found }) => {
					setRepos(found);
					// One repo needs no choice (R3): pin it straight away.
					if (autopick && pickerMode(found) === "autopick") {
						savePick(sessionKey, found[0].path);
						setPicked(found[0].path);
					}
				})
				.catch(() => setRepos([]));
		},
		[sessionKey],
	);

	useEffect(() => {
		if (list && !list.repo && !picked && repos === null) scan(true);
	}, [list, picked, repos, scan]);

	const activeRepo = picked ?? list?.repoPath ?? null;

	useEffect(() => {
		if (view !== "history" || !activeRepo) return;
		setLogLoading(true);
		void getLog(sessionKey, activeRepo)
			.then((r) => setCommits(r.commits))
			.catch(() => setCommits([]))
			.finally(() => setLogLoading(false));
	}, [view, activeRepo, sessionKey]);

	// Session commits never change per repo: one fetch per history visit.
	useEffect(() => {
		if (view !== "history") return;
		void getCommits(sessionKey)
			.then(setSessionCommits)
			.catch(() => setSessionCommits([]));
	}, [view, sessionKey]);

	const applyPick = (path: string) => {
		savePick(sessionKey, path);
		setPicked(path);
		setView("changes");
		setCommits(null);
		setOpenCommit(null);
		setCommitFiles(null);
		setOpenFile(null);
		setDiff(null);
	};

	const changeRepo = () => {
		dropPick(sessionKey);
		setPicked(null);
		setRepos(null);
		setView("changes");
		setCommits(null);
		setOpenCommit(null);
		setCommitFiles(null);
		setOpenFile(null);
		setDiff(null);
	};

	useEffect(() => {
		refresh(null);
	}, [refresh]);

	// Live: a hash-gated reset means the tree moved; refresh the list
	// and any open diff. A pin rides the stream URL, so reset events
	// follow the picked repo.
	useEffect(() => {
		const url = `/api/stream/changes/${encodeURIComponent(sessionKey)}${picked ? `?repo=${encodeURIComponent(picked)}` : ""}`;
		const stream = connectStream(url, {
			onEvent: (name) => {
				if (name === "reset") refresh(openCommit ? null : openFile);
			},
		});
		return () => stream.close();
	}, [sessionKey, openFile, openCommit, refresh, picked]);

	const open = (f: ChangeFile) => {
		if (f.label === "new" || f.binary) return;
		setOpenFile(f.path);
		setDiff(null);
		refresh(f.path);
	};

	const openCommitDetail = (c: Commit) => {
		if (!activeRepo) return;
		setOpenCommit(c);
		setCommitFiles(null);
		setCommitFilesLoading(true);
		setError("");
		void getCommitFiles(sessionKey, activeRepo, c.hash)
			.then((r) => setCommitFiles(r.files))
			.catch((e: unknown) => {
				setCommitFiles([]);
				setError(String(e));
			})
			.finally(() => setCommitFilesLoading(false));
	};

	const openCommitFileDiff = (f: ChangeFile) => {
		if (!openCommit || !activeRepo || f.binary) return;
		setOpenFile(f.path);
		setDiff(null);
		void getCommitDiff(sessionKey, activeRepo, openCommit.hash, f.path)
			.then(setDiff)
			.catch(() => setDiff(null));
	};

	const saveDraft = () => {
		if (!sheet) return;
		const body = draft.trim();
		if (!body) return;
		const next = [
			...tray,
			{
				file: sheet.file,
				line: sheet.line,
				text: body,
				side: sheet.side,
				snippet: sheet.snippet || undefined,
			},
		];
		setTray(next);
		saveTray(sessionKey, next);
		setSheet(null);
		setDraft("");
	};

	const discard = (i: number) => {
		const next = tray.filter((_, j) => j !== i);
		setTray(next);
		saveTray(sessionKey, next);
	};

	const sendAll = async () => {
		if (tray.length === 0 || sending) return;
		setSending(true);
		const r = await sendAllComments(sessionKey, tray);
		setSending(false);
		if (r.ok) {
			setTray([]);
			saveTray(sessionKey, []);
			say("Comments sent to the agent");
		} else if (r.error === "notdriven") {
			say("No driver for this session");
		} else {
			// The tray stays the source of truth on any failure.
			say("Send failed, comments kept");
		}
	};

	const rows = diff ? parseDiff(diff.diff) : [];
	const closeDiff = useCallback(() => {
		setOpenFile(null);
		setDiff(null);
		if (!openCommit) refresh(null);
	}, [openCommit, refresh]);
	const closeCommit = useCallback(() => {
		setOpenCommit(null);
		setCommitFiles(null);
		setOpenFile(null);
		setDiff(null);
	}, []);
	// Back steps out one layer:
	//   Files:   comment sheet -> file diff -> changes list -> chat.
	//   History: file diff -> commit files -> commit list -> chat.
	useSheetBack(openCommit !== null, closeCommit);
	useSheetBack(openFile !== null, closeDiff);
	useSheetBack(sheet !== null, () => setSheet(null));

	return (
		<div
			className="mx-auto flex min-h-dvh max-w-3xl flex-col"
			style={{ paddingBottom: "var(--safe-bottom, 0px)", paddingTop: "64px" }}
		>
			<ScreenHeader
				title={openFile ?? (openCommit ? openCommit.short : "Changes")}
				subtitle={
					openCommit
						? openCommit.subject
						: activeRepo
							? list?.branch || "no branch"
							: repos !== null && repos.length > 1
								? "pick a repository"
								: "not a git repository"
				}
				onBack={openFile ? closeDiff : openCommit ? closeCommit : () => history.back()}
			/>

			<main className="flex-1 px-3 pb-40">
				{error && <p className="mt-6 rounded-xl bg-base-200 p-4 text-sm text-error">{error}</p>}
				{!openFile && !openCommit && activeRepo && (
					<div className="mt-2 flex items-center justify-between gap-2">
						<button
							type="button"
							onClick={changeRepo}
							className="flex min-w-0 items-center gap-2 rounded-full bg-base-300/60 px-3 py-1.5 text-left active:scale-[0.99]"
						>
							<span className="truncate text-[12.5px] font-medium">
								{activeRepo.split("/").pop()}
							</span>
							<span className="shrink-0 text-[11px] font-semibold text-accent">change</span>
						</button>
						<div className="flex shrink-0 rounded-full bg-base-300/60 p-0.5 text-[12px] font-semibold">
							{(["changes", "history"] as const).map((v) => (
								<button
									key={v}
									type="button"
									onClick={() => {
										setView(v);
										if (v === "history") setCommits(null);
									}}
									className={`rounded-full px-3 py-1 ${
										view === v ? "bg-base-100 text-base-content" : "text-muted"
									}`}
								>
									{v === "changes" ? "Files" : "History"}
								</button>
							))}
						</div>
					</div>
				)}
				{!openFile && view === "changes" && activeRepo && (
					<div className="mt-2 flex justify-end">
						<div className="flex rounded-full bg-base-300/60 p-0.5 text-[12px] font-semibold">
							{(["all", "session"] as const).map((s) => (
								<button
									key={s}
									type="button"
									onClick={() => setScope(s)}
									className={`rounded-full px-3 py-1 ${
										scope === s ? "bg-base-100 text-base-content" : "text-muted"
									}`}
								>
									{s === "all" ? "All files" : "This session"}
								</button>
							))}
						</div>
					</div>
				)}
				{!openFile && view === "changes" && (
					<ul className="mt-2 flex flex-col gap-2">
						{(list?.files ?? []).map((f) => (
							<li key={f.path}>
								<button
									type="button"
									onClick={() => open(f)}
									className="flex w-full items-center gap-3 rounded-2xl bg-base-200 px-4 py-3 text-left active:scale-[0.99]"
								>
									<span
										className={`shrink-0 rounded-md px-1.5 py-0.5 text-[11px] font-semibold ${LABEL_COLOR[f.label] ?? "bg-base-300 text-muted"}`}
									>
										{f.label}
									</span>
									<span className="min-w-0 flex-1 truncate text-[14px]">{f.path}</span>
									<span className="shrink-0 text-xs text-muted">
										{f.binary ? "binary" : `+${f.added} −${f.deleted}`}
									</span>
								</button>
							</li>
						))}
						{list?.repo && list.files.length === 0 && (
							<p className="mt-6 px-1 text-sm text-muted">
								{list.scope === "session"
									? "No files touched by this session. Shell-made edits and rewound work are not tracked."
									: "Working tree is clean."}
							</p>
						)}
					</ul>
				)}
				{!openFile && !openCommit && view === "history" && (
					<ul className="mt-2 flex flex-col gap-1">
						{logLoading && <p className="mt-6 px-1 text-sm text-muted">Loading history…</p>}
						{!logLoading && (commits ?? []).length === 0 && (
							<p className="mt-6 px-1 text-sm text-muted">No commits yet.</p>
						)}
						{(commits ?? []).map((c) => (
							<li key={c.hash}>
								<button
									type="button"
									onClick={() => openCommitDetail(c)}
									className="w-full rounded-xl bg-base-200 px-4 py-2.5 text-left active:scale-[0.99]"
								>
									<p className="truncate text-[13.5px]">
										{c.subject}
										{sessionCommits.some((sc) => c.hash.startsWith(sc.hash)) && (
											<span className="ml-1.5 rounded-md bg-primary/20 px-1.5 py-0.5 text-[10px] font-semibold text-primary">
												this session
											</span>
										)}
									</p>
									<p className="mt-0.5 text-[11.5px] text-muted">
										{c.short} · {c.author} · {relTime(new Date(c.time * 1000).toISOString())}
									</p>
								</button>
							</li>
						))}
					</ul>
				)}
				{!openFile && openCommit && (
					<div className="mt-2 flex flex-col gap-2">
						<div className="rounded-2xl bg-base-200 px-4 py-3">
							<p className="text-[14px] font-medium">{openCommit.subject}</p>
							<p className="mt-1 text-[11.5px] text-muted">
								{openCommit.short} · {openCommit.author} ·{" "}
								{relTime(new Date(openCommit.time * 1000).toISOString())}
							</p>
						</div>
						{commitFilesLoading && <p className="mt-4 px-1 text-sm text-muted">Loading files…</p>}
						{!commitFilesLoading && (commitFiles ?? []).length === 0 && (
							<p className="mt-4 px-1 text-sm text-muted">No files changed in this commit.</p>
						)}
						<ul className="flex flex-col gap-2">
							{(commitFiles ?? []).map((f) => (
								<li key={f.path}>
									<button
										type="button"
										disabled={f.binary}
										onClick={() => openCommitFileDiff(f)}
										className="flex w-full items-center gap-3 rounded-2xl bg-base-200 px-4 py-3 text-left active:scale-[0.99] disabled:opacity-60"
									>
										<span
											className={`shrink-0 rounded-md px-1.5 py-0.5 text-[11px] font-semibold ${LABEL_COLOR[f.label] ?? "bg-base-300 text-muted"}`}
										>
											{f.label}
										</span>
										<span className="min-w-0 flex-1 truncate text-[14px]">{f.path}</span>
										<span className="shrink-0 text-xs text-muted">
											{f.binary ? "binary" : `+${f.added} −${f.deleted}`}
										</span>
									</button>
								</li>
							))}
						</ul>
					</div>
				)}
				{list &&
					!list.repo &&
					!picked &&
					(repos === null ? (
						<p className="mt-6 px-1 text-sm text-muted">Scanning for repositories…</p>
					) : repos.length > 1 ? (
						<>
							<p className="mt-6 px-1 text-sm text-muted">Pick a repository</p>
							<ul className="mt-2 flex flex-col gap-2">
								{repos.map((r) => (
									<li key={r.path}>
										<button
											type="button"
											onClick={() => applyPick(r.path)}
											className="flex w-full items-center gap-3 rounded-2xl bg-base-200 px-4 py-3 text-left active:scale-[0.99]"
										>
											<span className="min-w-0 flex-1">
												<span className="block truncate text-[14px] font-medium">{r.name}</span>
												<span className="block truncate text-[11.5px] text-muted">{r.rel}</span>
											</span>
											{r.branch && (
												<span className="shrink-0 rounded-md bg-accent/20 px-1.5 py-0.5 text-[11px] font-semibold text-accent">
													{r.branch}
												</span>
											)}
										</button>
									</li>
								))}
							</ul>
						</>
					) : repos.length === 0 ? (
						<p className="mt-6 px-1 text-sm text-muted">No repositories found under this folder.</p>
					) : null)}

				{openFile && (
					<div className="mt-2 overflow-x-auto rounded-2xl bg-base-200 text-[12px] leading-5">
						{!diff && <p className="p-4 text-sm text-muted">Loading diff…</p>}
						{diff && rows.length === 0 && <p className="p-4 text-sm text-muted">Empty diff.</p>}
						{rows.map((r, i) => (
							// Diff rows are a positional, never-reordered parse of one
							// text; the index is their identity.
							<button
								// biome-ignore lint/suspicious/noArrayIndexKey: static parse order
								key={`${i}:${r.line ?? "x"}`}
								type="button"
								onClick={() => {
									if (openCommit) return;
									const anchor = rowAnchor(r);
									if (!anchor) return;
									const line = r.text.trimEnd();
									setSheet({
										file: openFile,
										line: anchor.line,
										side: anchor.side,
										snippet: line.length > 400 ? `${line.slice(0, 399)}…` : line,
									});
									setDraft("");
								}}
								className={`block w-full text-left font-mono whitespace-pre ${
									r.kind === "add"
										? "bg-success/10 text-success"
										: r.kind === "del"
											? "bg-error/10 text-error"
											: r.kind === "hunk"
												? "px-2 text-muted"
												: r.kind === "meta"
													? "px-2 text-muted/60"
													: "px-2"
								} ${!openCommit && rowAnchor(r) ? "hover:bg-base-300" : "cursor-default"}`}
							>
								{r.line !== undefined && (
									<span className="mr-2 inline-block w-8 shrink-0 select-none text-right text-muted/50">
										{r.line}
									</span>
								)}
								{r.line === undefined && r.oldLine !== undefined && (
									<span className="mr-2 inline-block w-8 shrink-0 select-none text-right text-muted/50 line-through">
										{r.oldLine}
									</span>
								)}
								{r.text}
							</button>
						))}
						{diff?.truncated && (
							<p className="px-3 py-2 text-xs text-warning">Diff truncated by the server.</p>
						)}
					</div>
				)}
			</main>

			{/* tray bar */}
			{tray.length > 0 && (
				<div className="fixed inset-x-0 bottom-0 z-20 mx-auto max-w-3xl border-t border-base-300 bg-base-300/95 px-3 pt-2 backdrop-blur">
					{tray.map((c, i) => (
						// Tray rows delete by index and may hold duplicates.
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: delete-by-index
							key={`${c.file}:${c.line}:${i}`}
							className="flex items-center gap-2 py-1 text-[13px]"
						>
							<span className="min-w-0 flex-1 truncate">
								<span className="text-muted">
									{c.file}:{c.line}
									{c.side === "old" ? " (before the change)" : ""}
								</span>{" "}
								{c.text}
							</span>
							<button
								type="button"
								aria-label="Discard comment"
								onClick={() => discard(i)}
								className="shrink-0 rounded-lg px-2 py-1 text-muted active:scale-95"
							>
								<FaXmark size={14} />
							</button>
						</div>
					))}
					<div className="flex items-center gap-2 py-2">
						<span className="text-xs text-muted">{tray.length} pending</span>
						<button
							type="button"
							disabled={sending}
							onClick={() => void sendAll()}
							className="ml-auto min-h-[44px] rounded-xl bg-primary px-5 font-medium text-primary-content active:scale-[0.98] disabled:opacity-50"
						>
							{sending ? "Sending…" : "Send all"}
						</button>
					</div>
				</div>
			)}

			{/* comment draft sheet */}
			<Sheet opened={sheet !== null} onBackdropClick={() => setSheet(null)} className="pb-safe-all">
				<div className="p-4">
					<p className="pb-2 text-sm text-muted">
						{sheet
							? `${sheet.file}:${sheet.line}${sheet.side === "old" ? " (before the change)" : ""}`
							: ""}
					</p>
					<textarea
						value={draft}
						onChange={(e) => setDraft(e.target.value)}
						rows={3}
						placeholder="Comment for this line…"
						className="w-full rounded-xl bg-base-200 p-3 text-[15px]"
						autoCorrect="off"
					/>
					<div className="flex gap-2 pt-3">
						<button
							type="button"
							onClick={() => setSheet(null)}
							className="min-h-[44px] flex-1 rounded-xl bg-base-300 active:scale-[0.98]"
						>
							Cancel
						</button>
						<button
							type="button"
							onClick={saveDraft}
							className="min-h-[44px] flex-1 rounded-xl bg-primary font-medium text-primary-content active:scale-[0.98]"
						>
							Save
						</button>
					</div>
				</div>
			</Sheet>

			{toast && <Toast opened={true}>{toast}</Toast>}
		</div>
	);
}
