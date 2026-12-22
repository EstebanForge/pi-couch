// Settings.tsx — /settings: per-device UI prefs. Reached from the home
// side menu. Values live in localStorage (the settings screen writes,
// the composer reads at mount), so they follow the browser/device, not
// the session. Konsta supplies the controls (Segmented, Toggle); List
// stays rejected like everywhere else (material look fights dracula).
import { Dialog, DialogButton, Segmented, SegmentedButton, Sheet, Toggle } from "konsta/react";
import { type PointerEvent as ReactPointerEvent, useEffect, useRef, useState } from "react";
import {
	getQuotaSettings,
	getVersion,
	type QuotaProviderInfo,
	refreshModels,
	saveQuotaSettings,
} from "../api";
import { orderKeys, QUICK_KEYS } from "../chat/quick-keys";
import { DirBrowser } from "../components/DirBrowser";
import {
	FaArrowDown,
	FaArrowsRotate,
	FaArrowUp,
	FaCheck,
	FaGripLines,
	FaPlus,
	FaXmark,
} from "../components/fa";
import { ScreenHeader } from "../components/ScreenHeader";
import { Spinner } from "../components/Spinner";
import { useSheetBack } from "../nav";
import {
	type EnterSendsPref,
	effectiveEnterSends,
	enterSendsPref,
	quickCommands,
	quickKeyOrder,
	quickKeysEnabled,
	quickPath,
	type SpinnerStyle,
	setEnterSendsPref,
	setQuickCommands,
	setQuickKeyOrder,
	setQuickKeysEnabled,
	setQuickPath,
	setSpinnerStylePref,
	spinnerStylePref,
} from "../prefs";
import { activeScheme, SCHEMES, setScheme } from "../theme";
import { attachDragReorder, type QuotaSaveStatus } from "./quotaDrag";
import { SaveBadge } from "./SaveBadge";

const ENTER_CHOICES: { value: EnterSendsPref; label: string; hint: string }[] = [
	{ value: "auto", label: "Auto", hint: "send on a keyboard, newline on touch" },
	{ value: "send", label: "Always send", hint: "Enter always sends" },
	{ value: "newline", label: "Always newline", hint: "Enter always adds a line" },
];

const SPINNER_CHOICES: { value: SpinnerStyle; label: string }[] = [
	{ value: "blocks", label: "Blocks" },
	{ value: "gears", label: "Orbit" },
];

export default function SettingsScreen() {
	const [schemeId, setSchemeId] = useState(activeScheme().id);
	const [spinner, setSpinner] = useState<SpinnerStyle>(spinnerStylePref);
	const [enter, setEnter] = useState<EnterSendsPref>(enterSendsPref);
	const [keys, setKeys] = useState(quickKeysEnabled);
	const [order, setOrder] = useState(() => orderKeys(quickKeyOrder()).map((k) => k.id));
	const [qPath, setQPath] = useState(quickPath);
	const [pickerOpen, setPickerOpen] = useState(false);
	const [cmds, setCmds] = useState(quickCommands);
	const [newCmd, setNewCmd] = useState("");
	const [editIdx, setEditIdx] = useState<number | null>(null);
	const [editText, setEditText] = useState("");
	const [confirmIdx, setConfirmIdx] = useState<number | null>(null);
	useSheetBack(pickerOpen, () => setPickerOpen(false));
	useSheetBack(editIdx !== null, () => setEditIdx(null));
	const [picked, setPicked] = useState("");
	const [version, setVersion] = useState<string | null>(null);
	const [refreshing, setRefreshing] = useState(false);
	const [refreshMsg, setRefreshMsg] = useState<string | null>(null);
	const [quotaProviders, setQuotaProviders] = useState<QuotaProviderInfo[]>([]);
	const [quotaEnabled, setQuotaEnabled] = useState<string[]>([]);
	const [quotaOrder, setQuotaOrder] = useState<string[]>([]);
	const [quotaSaveStatus, setQuotaSaveStatus] = useState<QuotaSaveStatus>("idle");
	const [quotaMsg, setQuotaMsg] = useState<string | null>(null);
	const [draggingQuota, setDraggingQuota] = useState<string | null>(null);
	const [draggingKey, setDraggingKey] = useState<string | null>(null);
	const [keysSaved, setKeysSaved] = useState(false);
	const quotaListRef = useRef<HTMLDivElement | null>(null);
	const quickListRef = useRef<HTMLDivElement | null>(null);
	const quotaEnabledRef = useRef<string[]>([]);
	quotaEnabledRef.current = quotaEnabled;
	const quotaOrderRef = useRef<string[]>([]);
	quotaOrderRef.current = quotaOrder;
	const lastSavedRef = useRef<{ enabled: string[]; order: string[] }>({
		enabled: [],
		order: [],
	});
	const saveInFlightRef = useRef(false);
	const pendingSaveRef = useRef<{ enabled: string[]; order: string[] } | null>(null);
	const mountedRef = useRef(true);
	const dragCleanupRef = useRef<(() => void) | null>(null);
	const quotaDragRef = useRef(false);
	const quickDragRef = useRef(false);
	const quickDragCleanupRef = useRef<(() => void) | null>(null);

	// Same action as the model sheet's refresh icon; the server cache
	// can sit for days, so both entry points force a re-fetch.
	const refreshCatalog = () => {
		if (refreshing) return;
		setRefreshing(true);
		setRefreshMsg(null);
		refreshModels()
			.then((rows) => setRefreshMsg(`${rows.length} models fetched`))
			.catch(() => setRefreshMsg("Refresh failed"))
			.finally(() => setRefreshing(false));
	};

	useEffect(() => {
		getVersion()
			.then((v) => setVersion(v.version))
			.catch(() => {});
	}, []);

	useEffect(() => {
		mountedRef.current = true;
		return () => {
			mountedRef.current = false;
			dragCleanupRef.current?.();
			quickDragCleanupRef.current?.();
		};
	}, []);

	useEffect(() => {
		let active = true;
		getQuotaSettings()
			.then((s) => {
				if (!active) return;
				lastSavedRef.current = { enabled: s.enabled, order: s.order };
				setQuotaProviders(s.providers);
				setQuotaEnabled(s.enabled);
				setQuotaOrder(s.order);
			})
			.catch(() => {
				if (!active) return;
				setQuotaMsg("Could not load quota providers");
			});
		return () => {
			active = false;
		};
	}, []);

	const runQuotaSave = (enabled: string[], order: string[]) => {
		saveInFlightRef.current = true;
		setQuotaSaveStatus("saving");
		setQuotaMsg(null);
		saveQuotaSettings(enabled, order)
			.then((s) => {
				if (!mountedRef.current) return;
				lastSavedRef.current = { enabled: s.enabled, order: s.order };
				if (pendingSaveRef.current) {
					const next = pendingSaveRef.current;
					pendingSaveRef.current = null;
					runQuotaSave(next.enabled, next.order);
					return;
				}
				saveInFlightRef.current = false;
				setQuotaEnabled(s.enabled);
				if (!quotaDragRef.current) {
					setQuotaOrder(s.order);
				}
				setQuotaSaveStatus("saved");
			})
			.catch(() => {
				if (!mountedRef.current) return;
				saveInFlightRef.current = false;
				pendingSaveRef.current = null;
				setQuotaEnabled(lastSavedRef.current.enabled);
				setQuotaOrder(lastSavedRef.current.order);
				setQuotaSaveStatus("error");
				setQuotaMsg("Save failed");
			});
	};

	const persistQuota = (enabled: string[], order: string[]) => {
		quotaEnabledRef.current = enabled;
		quotaOrderRef.current = order;
		setQuotaEnabled(enabled);
		setQuotaOrder(order);
		if (saveInFlightRef.current) {
			pendingSaveRef.current = { enabled, order };
			return;
		}
		runQuotaSave(enabled, order);
	};

	const toggleQuota = (id: string) => {
		const cur = quotaEnabledRef.current;
		const next = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id];
		persistQuota(next, quotaOrderRef.current);
	};

	const moveQuota = (id: string, dir: -1 | 1) => {
		const cur = quotaOrderRef.current;
		const i = cur.indexOf(id);
		const j = i + dir;
		if (i < 0 || j < 0 || j >= cur.length) return;
		const next = [...cur];
		[next[i], next[j]] = [next[j], next[i]];
		persistQuota(quotaEnabledRef.current, next);
	};

	const startQuotaDrag = (e: ReactPointerEvent<HTMLButtonElement>, id: string) => {
		if (e.pointerType === "mouse" && e.button !== 0) return;
		if (quotaDragRef.current) return;
		const curOrder = quotaOrderRef.current;
		if (!curOrder.includes(id)) return;
		quotaDragRef.current = true;
		setDraggingQuota(id);
		dragCleanupRef.current = attachDragReorder({
			event: e,
			id,
			order: curOrder,
			list: quotaListRef.current,
			rowSelector: "[data-quota-row]",
			onReorder: (next) => {
				quotaOrderRef.current = next;
				setQuotaOrder(next);
			},
			onCommit: (finalOrder) => persistQuota(quotaEnabledRef.current, finalOrder),
			onCancel: (baseOrder) => {
				quotaOrderRef.current = baseOrder;
				setQuotaOrder(baseOrder);
			},
			onFinish: () => {
				dragCleanupRef.current = null;
				quotaDragRef.current = false;
				if (mountedRef.current) setDraggingQuota(null);
			},
		});
	};

	// move swaps one key past its neighbor and persists the whole id
	// list; the strip re-reads it at mount.
	const move = (id: string, dir: -1 | 1) => {
		const i = order.indexOf(id);
		const j = i + dir;
		if (i < 0 || j < 0 || j >= order.length) return;
		const next = [...order];
		[next[i], next[j]] = [next[j], next[i]];
		setOrder(next);
		setQuickKeyOrder(next);
		setKeysSaved(true);
	};

	const startKeyDrag = (e: ReactPointerEvent<HTMLButtonElement>, id: string) => {
		if (e.pointerType === "mouse" && e.button !== 0) return;
		if (quickDragRef.current) return;
		if (!order.includes(id)) return;
		quickDragRef.current = true;
		setKeysSaved(false);
		setDraggingKey(id);
		quickDragCleanupRef.current = attachDragReorder({
			event: e,
			id,
			order,
			list: quickListRef.current,
			rowSelector: "[data-quick-row]",
			onReorder: setOrder,
			onCommit: (finalOrder) => {
				setQuickKeyOrder(finalOrder);
				setKeysSaved(true);
			},
			onCancel: setOrder,
			onFinish: () => {
				quickDragCleanupRef.current = null;
				quickDragRef.current = false;
				if (mountedRef.current) setDraggingKey(null);
			},
		});
	};

	return (
		<div className="min-h-dvh bg-base-100 text-base-content">
			<ScreenHeader title="Settings" onBack={() => history.back()} />
			<div
				className="mx-auto flex min-h-dvh max-w-3xl flex-col gap-6 px-3 pt-[80px]"
				style={{ paddingBottom: "var(--safe-bottom, 0px)" }}
			>
				<section>
					<h2 className="px-1 pb-2 text-[11px] font-semibold uppercase tracking-wider text-muted">
						Model catalog
					</h2>
					<div className="flex items-center justify-between rounded-2xl border border-base-content/10 bg-base-200/80 px-4 py-3.5 shadow-surface-sm backdrop-blur-sm">
						<span className="text-[15px] font-medium text-base-content">Refresh model catalog</span>
						<button
							type="button"
							onClick={refreshCatalog}
							disabled={refreshing}
							aria-label="Refresh model catalog"
							className="press-scale flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-primary/30 bg-primary/15 text-primary transition-colors disabled:opacity-50"
						>
							<FaArrowsRotate size={15} className={refreshing ? "animate-spin" : ""} />
						</button>
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						{refreshMsg ??
							"Re-fetches the model list from pi. Use it after changing providers or model scopes."}
					</p>
				</section>

				<section>
					<div className="flex items-center justify-between gap-2 px-1 pb-2">
						<h2 className="text-[11px] font-semibold uppercase tracking-wider text-muted">
							Quota providers
						</h2>
						<SaveBadge status={quotaSaveStatus} error={quotaMsg} />
					</div>
					<div
						ref={quotaListRef}
						className={`overflow-hidden rounded-2xl border border-base-content/10 bg-base-200/80 shadow-surface-sm backdrop-blur-sm ${draggingQuota ? "select-none" : ""}`}
					>
						{quotaOrder.map((id, i) => {
							const p = quotaProviders.find((x) => x.id === id);
							if (!p) return null;
							const isDragging = draggingQuota === id;
							return (
								<div
									key={id}
									data-quota-row
									className={`flex min-h-[52px] items-center justify-between gap-2 px-2 transition-colors ${i > 0 ? "border-t border-base-content/8" : ""} ${isDragging ? "relative z-10 bg-primary/15 ring-1 ring-inset ring-primary/40 shadow-sm" : ""}`}
								>
									<button
										type="button"
										aria-label={`Drag ${p.name} to reorder`}
										onPointerDown={(e) => startQuotaDrag(e, id)}
										className={`flex h-11 w-10 shrink-0 touch-none items-center justify-center rounded-lg transition-colors active:bg-base-content/10 ${isDragging ? "cursor-grabbing text-primary" : "cursor-grab text-muted hover:text-base-content"}`}
									>
										<FaGripLines size={15} />
									</button>
									<span className="min-w-0 flex-1 truncate text-[15px] font-medium text-base-content">
										{p.name}
									</span>
									<div className="flex shrink-0 items-center gap-1">
										<button
											type="button"
											aria-label={`Move ${p.name} up`}
											disabled={i === 0}
											onClick={() => moveQuota(id, -1)}
											className="press-scale flex size-8 items-center justify-center rounded-lg text-muted active:text-base-content disabled:opacity-30"
										>
											<FaArrowUp size={13} />
										</button>
										<button
											type="button"
											aria-label={`Move ${p.name} down`}
											disabled={i === quotaOrder.length - 1}
											onClick={() => moveQuota(id, 1)}
											className="press-scale flex size-8 items-center justify-center rounded-lg text-muted active:text-base-content disabled:opacity-30"
										>
											<FaArrowDown size={13} />
										</button>
										<Toggle
											checked={quotaEnabled.includes(id)}
											onChange={() => toggleQuota(id)}
											colors={{ checkedBgMaterial: "bg-primary" }}
										/>
									</div>
								</div>
							);
						})}
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						{quotaMsg ??
							"Pick which providers show on the quota page and drag or use the arrows to set their order. All are off by default; the choice is saved on the server."}
					</p>
				</section>

				<section>
					<h2 className="px-1 pb-2 text-[11px] font-semibold uppercase tracking-wider text-muted">
						Color scheme
					</h2>
					<div className="overflow-hidden rounded-2xl border border-base-content/10 bg-base-200/80 shadow-surface-sm backdrop-blur-sm">
						{SCHEMES.map((s, i) => (
							<button
								key={s.id}
								type="button"
								onClick={() => {
									setScheme(s.id);
									setSchemeId(s.id);
								}}
								className={`press-scale flex w-full items-center gap-3 px-4 py-3.5 text-left active:bg-base-300 ${i > 0 ? "border-t border-base-content/8" : ""}`}
							>
								<span className="flex shrink-0 gap-1.5">
									{[
										s.vars["--color-base-100"],
										s.vars["--color-primary"],
										s.vars["--color-accent"],
										s.vars["--color-warning"],
									].map((c) => (
										<span
											key={c}
											className="h-4 w-4 rounded-full border border-white/10 shadow-sm"
											style={{ background: c }}
										/>
									))}
								</span>
								<span className="flex-1 text-[15.5px] font-medium text-base-content">
									{s.label}
								</span>
								{schemeId === s.id && <FaCheck size={15} className="text-primary" />}
							</button>
						))}
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						Applies everywhere at once, including the terminal grid.
					</p>
				</section>

				<section>
					<h2 className="px-1 pb-2 text-[11px] font-semibold uppercase tracking-wider text-muted">
						Waiting spinner
					</h2>
					<div className="rounded-2xl border border-base-content/10 bg-base-200/80 p-1.5 shadow-surface-sm">
						<Segmented
							className="w-full"
							colors={{ strongBgMaterial: "bg-base-300", strongHighlightBgMaterial: "bg-primary" }}
						>
							{SPINNER_CHOICES.map((c) => (
								<SegmentedButton
									key={c.value}
									active={spinner === c.value}
									onClick={() => {
										setSpinnerStylePref(c.value);
										setSpinner(c.value);
									}}
									className={`text-[13px] font-medium ${spinner === c.value ? "text-primary-content" : "text-base-content"}`}
								>
									<span className="flex items-center justify-center gap-1.5">
										<Spinner variant={c.value} size={13} />
										{c.label}
									</span>
								</SegmentedButton>
							))}
						</Segmented>
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						Shows wherever pi is working or waiting on you. Both buttons preview their style live.
					</p>
				</section>

				<section>
					<h2 className="px-1 pb-2 text-[11px] font-semibold uppercase tracking-wider text-muted">
						Enter key
					</h2>
					<div className="rounded-2xl border border-base-content/10 bg-base-200/80 p-1.5 shadow-surface-sm">
						<Segmented
							className="w-full"
							colors={{ strongBgMaterial: "bg-base-300", strongHighlightBgMaterial: "bg-primary" }}
						>
							{ENTER_CHOICES.map((c) => (
								<SegmentedButton
									key={c.value}
									active={enter === c.value}
									onClick={() => {
										setEnterSendsPref(c.value);
										setEnter(c.value);
									}}
									className={`text-[13px] font-medium ${enter === c.value ? "text-primary-content" : "text-base-content"}`}
								>
									{c.label}
								</SegmentedButton>
							))}
						</Segmented>
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						{ENTER_CHOICES.find((c) => c.value === enter)?.hint}
					</p>
					<p className="px-1 pt-1 text-xs text-muted">
						Current effective behavior: Enter {effectiveEnterSends() ? "sends" : "adds a newline"}.
					</p>
				</section>

				<section>
					<div className="flex items-center justify-between px-1 pb-2">
						<h2 className="text-[11px] font-semibold uppercase tracking-wider text-muted">
							Quick keys
						</h2>
						<SaveBadge status={keysSaved ? "saved" : "idle"} error={null} />
					</div>
					<div className="flex items-center justify-between rounded-2xl border border-base-content/10 bg-base-200/80 px-4 py-3.5 shadow-surface-sm backdrop-blur-sm">
						<span className="text-[15px] font-medium text-base-content">
							Show the quick-keys strip in sessions
						</span>
						<Toggle
							checked={keys}
							onChange={() => {
								setQuickKeysEnabled(!keys);
								setKeys(!keys);
							}}
							colors={{ checkedBgMaterial: "bg-primary" }}
						/>
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						Esc, Enter, arrows and the dialog keys above the composer.
					</p>
					<div
						ref={quickListRef}
						className={`mt-3 overflow-hidden rounded-2xl border border-base-content/10 bg-base-200/80 shadow-surface-sm backdrop-blur-sm ${draggingKey ? "select-none" : ""}`}
					>
						{order.map((id, i) => {
							const label = QUICK_KEYS.find((k) => k.id === id)?.label ?? id;
							const isDragging = draggingKey === id;
							return (
								<div
									key={id}
									data-quick-row
									className={`flex min-h-[52px] items-center justify-between gap-2 px-2 transition-colors ${i > 0 ? "border-t border-base-content/8" : ""} ${isDragging ? "relative z-10 bg-primary/15 ring-1 ring-inset ring-primary/40 shadow-sm" : ""}`}
								>
									<button
										type="button"
										aria-label={`Drag ${label} to reorder`}
										onPointerDown={(e) => startKeyDrag(e, id)}
										className={`flex h-11 w-10 shrink-0 touch-none items-center justify-center rounded-lg transition-colors active:bg-base-content/10 ${isDragging ? "cursor-grabbing text-primary" : "cursor-grab text-muted hover:text-base-content"}`}
									>
										<FaGripLines size={15} />
									</button>
									<span className="min-w-0 flex-1 truncate text-[15px] font-medium text-base-content">
										{label}
									</span>
									<span className="flex shrink-0 gap-1.5">
										<button
											type="button"
											aria-label={`Move ${id} up`}
											disabled={i === 0}
											onClick={() => move(id, -1)}
											className="press-scale min-h-[38px] min-w-[44px] rounded-xl border border-base-content/8 bg-base-300/80 px-3 text-base-content active:bg-base-300 disabled:opacity-30"
										>
											<FaArrowUp size={14} />
										</button>
										<button
											type="button"
											aria-label={`Move ${id} down`}
											disabled={i === order.length - 1}
											onClick={() => move(id, 1)}
											className="press-scale min-h-[38px] min-w-[44px] rounded-xl border border-base-content/8 bg-base-300/80 px-3 text-base-content active:bg-base-300 disabled:opacity-30"
										>
											<FaArrowDown size={14} />
										</button>
									</span>
								</div>
							);
						})}
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						Drag or use the arrows to order the keys; sessions pick it up on the next visit.
					</p>
				</section>

				<section>
					<h2 className="px-1 pb-2 text-[11px] font-semibold uppercase tracking-wider text-muted">
						Quick agent
					</h2>
					<button
						type="button"
						onClick={() => {
							setPicked(qPath);
							setPickerOpen(true);
						}}
						className="press-scale flex min-h-[50px] w-full items-center justify-between rounded-2xl border border-base-content/10 bg-base-200/80 px-4 text-left shadow-surface-sm backdrop-blur-sm active:bg-base-300"
					>
						<span className="truncate text-[15.5px] font-medium text-base-content">
							{qPath ? qPath.replace(/^\/home\/[^/]+/, "~") : "Choose a folder…"}
						</span>
						<span className="ml-2 shrink-0 rounded-lg bg-base-300/80 px-2.5 py-1 text-[11.5px] font-medium text-primary">
							browse
						</span>
					</button>
					<p className="px-1 pt-2 text-xs text-muted">
						The home FAB's Quick agent starts pi here without asking. Each tap adds one agent at
						this folder.
					</p>
				</section>

				<section>
					<h2 className="px-1 pb-2 text-[11px] font-semibold uppercase tracking-wider text-muted">
						Quick commands
					</h2>
					<div className="flex flex-col gap-1.5">
						{cmds.map((c, i) => (
							<div
								key={c}
								className="flex min-h-[44px] items-center rounded-2xl border border-base-content/10 bg-base-200/80 shadow-surface-sm"
							>
								<button
									type="button"
									aria-label={`Edit ${c}`}
									onClick={() => {
										setEditIdx(i);
										setEditText(c);
									}}
									className="min-w-0 flex-1 px-4 py-2 text-left"
								>
									<span className="block truncate font-mono text-[14px] text-base-content">
										{c}
									</span>
								</button>
								<button
									type="button"
									aria-label={`Remove ${c}`}
									onClick={() => setConfirmIdx(i)}
									className="grid h-11 w-11 shrink-0 place-items-center text-muted active:text-error"
								>
									<FaXmark size={14} />
								</button>
							</div>
						))}
					</div>
					<div className="mt-1.5 flex gap-1.5">
						<input
							type="text"
							value={newCmd}
							onChange={(e) => setNewCmd(e.target.value)}
							onKeyDown={(e) => {
								if (e.key === "Enter") {
									e.preventDefault();
									const v = newCmd.trim();
									if (v && !cmds.includes(v)) {
										const next = [...cmds, v];
										setCmds(next);
										setQuickCommands(next);
									}
									setNewCmd("");
								}
							}}
							placeholder="/command or bash one-liner"
							aria-label="New quick command"
							className="h-11 min-w-0 flex-1 rounded-2xl border border-base-content/10 bg-base-200/80 px-4 font-mono text-[14px] text-base-content placeholder:text-muted"
						/>
						<button
							type="button"
							aria-label="Add quick command"
							disabled={!newCmd.trim() || cmds.includes(newCmd.trim())}
							onClick={() => {
								const v = newCmd.trim();
								if (v && !cmds.includes(v)) {
									const next = [...cmds, v];
									setCmds(next);
									setQuickCommands(next);
								}
								setNewCmd("");
							}}
							className="press-scale grid h-11 w-11 shrink-0 place-items-center rounded-2xl bg-primary text-base-100 disabled:opacity-40"
						>
							<FaPlus size={15} />
						</button>
					</div>
					<p className="px-1 pt-2 text-xs text-muted">
						Tap a command to edit it; the ✕ removes it after a confirmation. Entries starting with /
						are pi commands: they fill the chat box so pi can take arguments. Anything else is bash
						and runs right away in the session's folder. Clearing every entry restores the defaults.
					</p>
				</section>

				<p className="pt-2 text-center text-xs text-muted">Pi Couch {version ?? "…"}</p>
			</div>

			<Sheet
				opened={pickerOpen}
				onBackdropClick={() => setPickerOpen(false)}
				className="pb-safe-all bg-base-200"
			>
				<div className="flex max-h-[80dvh] flex-col gap-2 p-3">
					<div className="text-[13px] font-semibold tracking-wider text-muted uppercase">
						Quick agent folder
					</div>
					<DirBrowser onPathChange={setPicked} />
					<button
						type="button"
						disabled={!picked}
						onClick={() => {
							setQPath(picked);
							setQuickPath(picked);
							setPickerOpen(false);
						}}
						className="press-scale flex min-h-[48px] items-center justify-center rounded-2xl bg-primary text-[15px] font-semibold text-primary-content shadow-[0_2px_12px_rgba(64,157,212,0.4)] disabled:opacity-50"
					>
						Use this folder
					</button>
				</div>
			</Sheet>

			<Sheet
				opened={editIdx !== null}
				onBackdropClick={() => setEditIdx(null)}
				className="pb-safe-all bg-base-200"
			>
				<div className="flex flex-col gap-2 p-3">
					<div className="text-[13px] font-semibold tracking-wider text-muted uppercase">
						Edit command
					</div>
					<textarea
						value={editText}
						onChange={(e) => setEditText(e.target.value)}
						rows={3}
						aria-label="Command"
						className="w-full resize-none rounded-2xl border border-base-content/10 bg-base-200/80 px-3 py-2 font-mono text-[14px] leading-relaxed text-base-content placeholder:text-muted"
					/>
					<div className="flex gap-2">
						<button
							type="button"
							onClick={() => setEditIdx(null)}
							className="press-scale min-h-[48px] flex-1 rounded-2xl border border-base-content/15 bg-base-300/40 text-[15px] font-semibold text-base-content"
						>
							Cancel
						</button>
						<button
							type="button"
							disabled={
								!editText.trim() || cmds.some((c, i) => i !== editIdx && c === editText.trim())
							}
							onClick={() => {
								if (editIdx === null) return;
								const next = cmds.map((c, i) => (i === editIdx ? editText.trim() : c));
								setCmds(next);
								setQuickCommands(next);
								setEditIdx(null);
							}}
							className="press-scale min-h-[48px] flex-1 rounded-2xl bg-primary text-[15px] font-semibold text-primary-content shadow-[0_2px_12px_rgba(64,157,212,0.4)] disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
			</Sheet>

			<Dialog
				opened={confirmIdx !== null}
				onBackdropClick={() => setConfirmIdx(null)}
				title="Remove command"
				buttons={
					<>
						<DialogButton onClick={() => setConfirmIdx(null)}>Cancel</DialogButton>
						<DialogButton
							className="!text-error"
							onClick={() => {
								const next = cmds.filter((_, i) => i !== confirmIdx);
								setCmds(next);
								setQuickCommands(next);
								setConfirmIdx(null);
							}}
						>
							Remove
						</DialogButton>
					</>
				}
			>
				{confirmIdx !== null && cmds[confirmIdx] ? (
					<span className="font-mono text-[13px]">{cmds[confirmIdx]}</span>
				) : (
					""
				)}
			</Dialog>
		</div>
	);
}
