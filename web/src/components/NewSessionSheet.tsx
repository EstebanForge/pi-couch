import { Sheet } from "konsta/react";
import { useEffect, useState } from "react";
import { createQuickAgent } from "../api";
import { swapDictatedTail } from "../chat/dictate-server";
import { useDictation } from "../chat/use-dictation";
import { navigate, useSheetBack } from "../nav";
import { DirBrowser } from "./DirBrowser";
import { FaMicrophone, FaStop } from "./fa";
import { MicWave } from "./MicWave";
import { Spinner } from "./Spinner";

// The new-agent flow behind the home FAB: a jailed directory
// browser and a required first prompt. Create lands in the session.

export function NewSessionSheet({ opened, onClose }: { opened: boolean; onClose: () => void }) {
	useSheetBack(opened, onClose);
	const [pickedPath, setPickedPath] = useState("");
	const [workspaceName, setWorkspaceName] = useState("");
	const [prompt, setPrompt] = useState("");
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const mic = useDictation({
		onAppend: (t) => setPrompt((cur) => (cur.trim() ? `${cur.trimEnd()} ${t}` : t)),
		onPolished: (raw, polished) => setPrompt((cur) => swapDictatedTail(cur, raw, polished)),
		onPolishFail: () => setError("Polish failed: raw transcript kept."),
		onFail: (reason) => setError(`Dictation failed: ${reason}.`),
	});

	useEffect(() => {
		if (!opened) {
			setPickedPath("");
			setWorkspaceName("");
			mic.cancel();
		}
	}, [opened, mic.cancel]);

	const create = (cwd: string) => {
		if (!prompt.trim() || !workspaceName.trim() || busy) return;
		setBusy(true);
		setError("");
		createQuickAgent(workspaceName.trim(), cwd, prompt)
			.then(({ key }) => {
				navigate(`/sessions/${encodeURIComponent(key)}`);
				onClose();
			})
			.catch((e: Error) => setError(e.message))
			.finally(() => setBusy(false));
	};

	return (
		<Sheet
			opened={opened}
			onBackdropClick={() => {
				if (!busy) onClose();
			}}
			className="pb-safe-all bg-base-200"
		>
			<div className="flex max-h-[80dvh] flex-col gap-2 p-3">
				<div className="mx-auto mb-1 h-1.5 w-12 rounded-full bg-base-content/25" />
				<div className="text-[13px] font-bold tracking-wider text-muted uppercase">
					New workspace
				</div>

				<input
					value={workspaceName}
					onChange={(e) => setWorkspaceName(e.target.value)}
					placeholder="Workspace name"
					className="min-h-[44px] rounded-2xl border border-base-content/10 bg-base-300/70 px-3 text-[15px] outline-none placeholder:text-muted/60 focus:border-primary/60"
				/>

				<DirBrowser onPathChange={setPickedPath} opened={opened} disabled={busy} />

				<div className="relative">
					<textarea
						value={prompt}
						onChange={(e) => setPrompt(e.target.value)}
						rows={4}
						placeholder="First prompt for the agent…"
						className="w-full rounded-2xl border border-base-content/10 bg-base-300/70 p-3 text-[15px] outline-none transition-all placeholder:text-muted/60 focus:border-primary/60 focus:shadow-[0_0_0_2px_rgba(64,157,212,0.18)]"
					/>
					{mic.recording && <MicWave levels={mic.levels} />}
				</div>

				{mic.mode !== "none" && (
					<button
						type="button"
						aria-label={mic.state === "rec" ? "Stop dictation" : "Start dictation"}
						disabled={busy || mic.state === "busy"}
						onClick={mic.toggle}
						className={`press-scale flex h-9 w-9 items-center justify-center self-end rounded-lg disabled:opacity-40 ${
							mic.state === "rec"
								? "animate-pulse bg-error/15 text-error"
								: "bg-base-300/70 text-muted"
						}`}
					>
						{mic.state === "busy" ? (
							<Spinner size={15} />
						) : mic.state === "rec" ? (
							<FaStop size={15} />
						) : (
							<FaMicrophone size={16} />
						)}
					</button>
				)}

				{error && <div className="text-[12px] text-error">{error}</div>}

				<button
					type="button"
					disabled={busy || !pickedPath || !workspaceName.trim() || !prompt.trim()}
					onClick={() => create(pickedPath)}
					className="press-scale flex min-h-[48px] items-center justify-center gap-2 rounded-2xl bg-primary text-[15px] font-semibold text-primary-content shadow-[0_2px_12px_rgba(64,157,212,0.4)] disabled:opacity-50"
				>
					{busy && <Spinner size={14} />}
					{busy ? "Creating…" : "Create workspace"}
				</button>
			</div>
		</Sheet>
	);
}
