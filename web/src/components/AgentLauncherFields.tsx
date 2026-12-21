import { useEffect, useRef, useState } from "react";
import { getModels, type ModelRow } from "../api";
import {
	MAX_FILES,
	prepareAttachments,
	uploadAttachments,
	useAttachmentState,
} from "../attachments";
import { swapDictatedTail } from "../chat/dictate-server";
import { useDictation } from "../chat/use-dictation";
import { modelLabel, modelParts } from "../modelLabel";
import { clampThinking, levelsForModel } from "../thinking";
import { FaCaretDown, FaMicrophone, FaPaperclip, FaStop, FaXmark } from "./fa";
import { MicWave } from "./MicWave";
import { Spinner } from "./Spinner";

export type LaunchFields = { body: string; model?: string; thinking?: string; uploading: boolean };

// The prompt/attachments/model/thinking block shared by the quick
// and new-agent create sheets. Owns its upload and catalog state and
// reports the composed send body (attachment paths ride above the
// text, the shape the composer sends so pi reads the files off disk).
export function AgentLauncherFields({
	opened,
	busy,
	onChange,
	onDictationFail,
}: {
	opened: boolean;
	busy: boolean;
	onChange: (v: LaunchFields) => void;
	onDictationFail?: (reason: string) => void;
}) {
	const [prompt, setPrompt] = useState("");
	const { files, filesRef, setFiles } = useAttachmentState();
	const [models, setModels] = useState<ModelRow[] | null>(null);
	const [model, setModel] = useState("");
	const [thinking, setThinking] = useState("");
	const [pick, setPick] = useState<"none" | "model" | "thinking">("none");
	const [modelFilter, setModelFilter] = useState("");
	const fileInput = useRef<HTMLInputElement>(null);
	const nextId = useRef(1);
	const mic = useDictation({
		onAppend: (t) => setPrompt((cur) => (cur.trim() ? `${cur.trimEnd()} ${t}` : t)),
		onPolished: (raw, polished) => setPrompt((cur) => swapDictatedTail(cur, raw, polished)),
		onPolishFail: () =>
			onDictationFail
				? onDictationFail("polish failed: raw transcript kept")
				: console.warn("dictation polish failed: raw transcript kept"),
		onFail: (reason) =>
			onDictationFail ? onDictationFail(reason) : console.warn(`dictation failed: ${reason}`),
		enabled: !busy,
	});

	useEffect(() => {
		getModels("")
			.then(setModels)
			.catch(() => setModels([]));
	}, []);

	// A reopened sheet starts a fresh draft.
	useEffect(() => {
		if (!opened) {
			mic.cancel();
			return;
		}
		setPrompt("");
		setFiles([]);
		setModel("");
		setThinking("");
		setPick("none");
		setModelFilter("");
	}, [opened, setFiles, mic.cancel]);

	const uploading = files.some((f) => !f.path && !f.error);

	// Hold the caller's callback in a ref so the report effect can
	// depend on state only — a new parent closure per render must not
	// re-fire the report (and loop through the parent's setState).
	const report = useRef(onChange);
	report.current = onChange;
	useEffect(() => {
		const paths = files.filter((f) => f.path).map((f) => f.path as string);
		report.current({
			body: paths.length > 0 ? [...paths, prompt].join("\n") : prompt,
			model: model || undefined,
			thinking: thinking || undefined,
			uploading,
		});
	}, [prompt, files, model, thinking, uploading]);

	const onFiles = (list: FileList | null) => {
		const { picked, batch } = prepareAttachments(
			list,
			filesRef.current.length,
			() => nextId.current++,
		);
		if (batch.length === 0) return;
		setFiles((cur) => [...cur, ...batch]);
		void uploadAttachments(picked, batch, (id, patch) => {
			setFiles((cur) => cur.map((file) => (file.id === id ? { ...file, ...patch } : file)));
		});
	};

	const modelFilterText = modelFilter.trim().toLowerCase();
	const filteredModels = (models ?? []).filter(
		(m) => modelFilterText === "" || m.id.toLowerCase().includes(modelFilterText),
	);

	const picker =
		pick === "model" ? (
			<div className="flex max-h-64 flex-col gap-1 overflow-y-auto rounded-2xl border border-base-content/10 bg-base-300/60 p-1.5 shadow-surface-sm backdrop-blur-sm">
				<input
					value={modelFilter}
					onChange={(e) => setModelFilter(e.target.value)}
					placeholder="Search models…"
					className="mb-1 w-full rounded-xl border border-base-content/10 bg-base-200 px-3 py-2 text-[14px] outline-none focus:border-primary/60"
				/>
				<button
					type="button"
					disabled={busy}
					onClick={() => {
						setModel("");
						setThinking("");
						setPick("none");
					}}
					className={`press-scale block w-full rounded-xl px-3 py-2 text-left text-[14px] transition-all ${
						model === ""
							? "border border-primary/40 bg-primary/20 font-medium text-base-content"
							: "text-base-content/80 active:bg-base-200"
					}`}
				>
					Agent default
				</button>
				{filteredModels.map((m) => (
					<button
						key={m.id}
						type="button"
						disabled={busy}
						onClick={() => {
							setModel(m.id);
							// pi clamps the level onto the picked model's
							// ladder; mirror it so the create prompt can
							// never carry a level the model rejects.
							if (thinking !== "") {
								setThinking(clampThinking(levelsForModel(m.levels), thinking));
							}
							setPick("none");
						}}
						title={m.id}
						className={`press-scale block w-full rounded-xl px-3 py-2 text-left font-mono text-[13.5px] transition-all ${
							model === m.id
								? "border border-primary/40 bg-primary/20 font-medium text-base-content"
								: "text-base-content/80 active:bg-base-200"
						}`}
					>
						<span className="block truncate">{modelParts(m.id).name}</span>
						{modelParts(m.id).subtitle && (
							<span className="block truncate font-sans text-[11px] text-muted">
								{modelParts(m.id).subtitle}
							</span>
						)}
					</button>
				))}
				{filteredModels.length === 0 && (
					<div className="px-3 py-4 text-center text-[12.5px] text-muted">No models match.</div>
				)}
			</div>
		) : pick === "thinking" ? (
			<div className="flex flex-col gap-1 rounded-2xl border border-base-content/10 bg-base-300/60 p-1.5 shadow-surface-sm backdrop-blur-sm">
				<button
					type="button"
					disabled={busy}
					onClick={() => {
						setThinking("");
						setPick("none");
					}}
					className={`press-scale block w-full rounded-xl px-3 py-2 text-left text-[14px] transition-all ${
						thinking === ""
							? "border border-primary/40 bg-primary/20 font-medium text-base-content"
							: "text-base-content/80 active:bg-base-200"
					}`}
				>
					Model default
				</button>
				{levelsForModel(models?.find((r) => r.id === model)?.levels).map((lv) => (
					<button
						key={lv}
						type="button"
						disabled={busy}
						onClick={() => {
							setThinking(lv);
							setPick("none");
						}}
						className={`press-scale block w-full rounded-xl px-3 py-2 text-left text-[14px] capitalize transition-all ${
							thinking === lv
								? "border border-primary/40 bg-primary/20 font-medium text-base-content"
								: "text-base-content/80 active:bg-base-200"
						}`}
					>
						{lv}
					</button>
				))}
			</div>
		) : null;

	return (
		<>
			<div className="relative">
				<textarea
					value={prompt}
					onChange={(e) => setPrompt(e.target.value)}
					rows={4}
					placeholder="First prompt for the agent…"
					className="w-full rounded-xl border border-muted/40 bg-base-300 px-3 py-2 text-[16px] outline-none focus:border-primary/60"
				/>
				{mic.recording && <MicWave levels={mic.levels} />}
			</div>

			<div className="flex items-center gap-2">
				<button
					type="button"
					aria-label="Attach files"
					disabled={files.length >= MAX_FILES}
					onClick={() => fileInput.current?.click()}
					className="relative flex h-9 w-9 items-center justify-center rounded-lg bg-base-300 text-muted disabled:opacity-40"
				>
					<FaPaperclip size={16} />
					{files.length > 0 && (
						<span className="absolute -top-1 -right-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold text-primary-content">
							{files.length}
						</span>
					)}
				</button>
				<input
					ref={fileInput}
					type="file"
					accept="image/*"
					multiple
					className="hidden"
					onChange={(e) => {
						onFiles(e.target.files);
						e.target.value = "";
					}}
				/>

				<button
					type="button"
					disabled={busy}
					onClick={() => setPick(pick === "model" ? "none" : "model")}
					className="flex min-h-9 flex-1 items-center gap-1.5 rounded-lg bg-base-300 px-2.5 text-[13px]"
				>
					<span className="truncate">{model ? modelLabel(model) : "Agent default"}</span>
					<FaCaretDown size={11} className="ml-auto shrink-0 text-muted" />
				</button>
				<button
					type="button"
					disabled={busy || !model}
					onClick={() => setPick(pick === "thinking" ? "none" : "thinking")}
					className="flex min-h-9 items-center gap-1.5 rounded-lg bg-base-300 px-2.5 text-[13px] disabled:opacity-40"
				>
					<span className="truncate">{thinking || "Thinking"}</span>
					<FaCaretDown size={11} className="shrink-0 text-muted" />
				</button>

				{mic.mode !== "none" && (
					<button
						type="button"
						aria-label={mic.state === "rec" ? "Stop dictation" : "Start dictation"}
						disabled={busy || mic.state === "busy"}
						onClick={mic.toggle}
						className={`press-scale flex h-9 w-9 shrink-0 items-center justify-center rounded-lg disabled:opacity-40 ${
							mic.state === "rec"
								? "animate-pulse bg-error/15 text-error"
								: "bg-base-300 text-muted"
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
			</div>

			{pick === "thinking" && !model && (
				<div className="text-[11px] text-muted">
					Pick a model first — thinking rides the model flag.
				</div>
			)}
			{picker}

			{files.map((f) => (
				<div key={f.id} className="flex items-center gap-2 text-[12px]">
					<span className="min-w-0 flex-1 truncate text-muted">
						{f.name}
						{f.path && <span className="text-success"> ✓</span>}
						{f.error && <span className="text-error"> · {f.error}</span>}
					</span>
					<button
						type="button"
						aria-label={`Remove ${f.name}`}
						disabled={busy}
						onClick={() => setFiles((cur) => cur.filter((x) => x.id !== f.id))}
						className="text-muted disabled:opacity-40"
					>
						<FaXmark size={12} />
					</button>
				</div>
			))}

			{uploading && (
				<div className="flex items-center gap-2 text-[12px] text-muted">
					<Spinner size={12} /> uploading…
				</div>
			)}
		</>
	);
}
