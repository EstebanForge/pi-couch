import { useCallback, useEffect, useRef, useState } from "react";
import {
	getQuotaSettings,
	getQuotas,
	type ProviderQuota,
	type QuotasSnapshot,
	type WindowQuota,
} from "../api";
import { FaChevronLeft, FaGaugeHigh } from "../components/fa";
import { Spinner } from "../components/Spinner";
import SystemMetrics from "../components/SystemMetrics";
import { relTime, untilTime } from "../fmt";
import { type PaceProjection, paceTooltip, projectPace } from "../pace";
import { prefKey, readPref, writePref } from "../prefs";

const QUOTAS_STORE = prefKey("quotas");
const AUTO_REFRESH_MS = 10 * 60 * 1000;

type Stored = { providers: ProviderQuota[]; updated_at: string };

function loadStored(): Stored | null {
	try {
		const raw = readPref(QUOTAS_STORE);
		return raw ? (JSON.parse(raw) as Stored) : null;
	} catch {
		return null;
	}
}

export default function QuotasScreen() {
	const stored = useRef(loadStored());
	const [quotas, setQuotas] = useState<ProviderQuota[]>(stored.current?.providers ?? []);
	const [loading, setLoading] = useState(!stored.current);
	const [refreshing, setRefreshing] = useState(false);
	const [updatedAt, setUpdatedAt] = useState<string>(stored.current?.updated_at ?? "");
	const [error, setError] = useState("");
	const [enabled, setEnabled] = useState<string[] | null>(null);
	const [order, setOrder] = useState<string[]>([]);
	const syncRef = useRef<() => void>(() => {});

	const apply = useCallback((snap: QuotasSnapshot) => {
		setQuotas(snap.providers);
		setUpdatedAt(snap.updated_at);
		setLoading(false);
		writePref(
			QUOTAS_STORE,
			JSON.stringify({ providers: snap.providers, updated_at: snap.updated_at }),
		);
	}, []);

	useEffect(() => {
		getQuotaSettings()
			.then((s) => {
				setEnabled(s.enabled);
				setOrder(s.order);
			})
			.catch(() => setEnabled([]));
	}, []);

	// One fetch round per visit: the server answers the cache instantly
	// when fresh and serves a stale snapshot with refreshing set while
	// it revalidates, so the poll only continues while an update is
	// truly in flight. Providers are capped at one round per 10 minutes
	// server-side; the screen also re-checks on that same cadence.
	useEffect(() => {
		let dead = false;
		let timer: ReturnType<typeof setInterval> | null = null;
		const stop = () => {
			if (timer) clearInterval(timer);
			timer = null;
			setRefreshing(false);
		};
		const round = (first: boolean) => {
			if (first) setRefreshing(true);
			getQuotas()
				.then((snap) => {
					if (dead) return;
					apply(snap);
					if (snap.refreshing && !timer) {
						const started = Date.now();
						timer = setInterval(() => {
							if (Date.now() - started > 45_000) {
								stop();
								return;
							}
							void getQuotas()
								.then((next) => {
									if (dead) return;
									apply(next);
									if (!next.refreshing) stop();
								})
								.catch(() => {});
						}, 3000);
					}
				})
				.catch((e: Error) => {
					if (!dead) setError(e.message);
					stop();
				});
		};
		syncRef.current = () => {
			if (!timer) round(true);
		};
		round(true);
		const auto = setInterval(() => {
			if (!timer) round(true);
		}, AUTO_REFRESH_MS);
		return () => {
			dead = true;
			clearInterval(auto);
			stop();
		};
	}, [apply]);

	const visible =
		enabled === null
			? []
			: order
					.map((id) => quotas.find((p) => p.id === id))
					.filter((p): p is ProviderQuota => p !== undefined && enabled.includes(p.id));

	return (
		<div
			className="mx-auto flex min-h-dvh max-w-3xl flex-col bg-base-100 text-base-content"
			style={{ paddingBottom: "var(--safe-bottom, 0px)" }}
		>
			<header
				className="header-glass fixed inset-x-0 top-0 z-30 border-b border-base-content/8 shadow-surface-sm"
				style={{ paddingTop: "var(--safe-top, 0px)" }}
			>
				<div className="mx-auto flex max-w-3xl items-center gap-3 px-3 py-2.5">
					<button
						type="button"
						onClick={() => history.back()}
						aria-label="Back"
						className="press-scale flex size-11 items-center justify-center rounded-xl text-muted active:text-base-content"
					>
						<FaChevronLeft size={20} />
					</button>
					<div className="flex items-center gap-2">
						<FaGaugeHigh size={19} className="text-primary" />
						<h1 className="text-[18px] font-semibold tracking-tight text-base-content">
							Provider Quotas
						</h1>
					</div>
					<button
						type="button"
						onClick={() => syncRef.current()}
						disabled={refreshing || loading}
						className="press-scale ml-auto flex min-h-[38px] items-center gap-1.5 rounded-xl border border-base-content/10 bg-base-300/60 px-3.5 text-[13px] font-medium text-base-content shadow-surface-sm active:bg-base-300 disabled:opacity-40"
					>
						{refreshing ? <Spinner size={13} className="text-primary" /> : "Refresh"}
					</button>
				</div>
			</header>

			<main className="flex-1 px-4 pt-[74px] pb-12">
				<div className="mb-5">
					<SystemMetrics />
				</div>

				{updatedAt && (
					<div className="mb-4 flex items-center justify-between px-1 text-[12px] text-muted">
						{refreshing && quotas.length > 0 ? (
							<span className="flex items-center gap-1.5">
								<Spinner size={11} className="text-primary" />
								Updating from providers…
							</span>
						) : (
							<span>Synced from local environment & credentials</span>
						)}
						<span>{relTime(updatedAt)}</span>
					</div>
				)}

				{error && (
					<div className="mb-4 rounded-2xl border border-error/30 bg-error/10 p-3.5 text-[13px] text-error">
						{error}
					</div>
				)}

				{enabled === null || (loading && quotas.length === 0) ? (
					<div className="flex h-[50dvh] flex-col items-center justify-center gap-3 text-muted">
						<Spinner size={24} className="text-primary" />
						<span className="text-[14px]">
							{enabled === null ? "Loading provider settings…" : "Querying provider balances…"}
						</span>
					</div>
				) : visible.length === 0 ? (
					<div className="flex flex-col items-center gap-2 rounded-3xl border border-base-content/10 bg-base-200/70 px-5 py-10 text-center text-muted">
						<FaGaugeHigh size={22} />
						<span className="text-[14px] font-medium text-base-content">
							No quota providers enabled
						</span>
						<span className="text-[12.5px]">
							Turn providers on in Settings to show their quota cards here.
						</span>
					</div>
				) : (
					<div className="flex flex-col gap-3.5">
						{visible.map((p) => (
							<ProviderCard key={p.id} provider={p} />
						))}
					</div>
				)}
			</main>
		</div>
	);
}

// Daily-ish windows read first: a card opens on the tightest limit,
// with weekly and everything else below. Stable sort keeps the
// provider's own order inside each rank.
function windowRank(w: WindowQuota): number {
	const l = w.label.toLowerCase();
	// antigravity labels hourly windows "5h", without the word "hour"
	if (
		l.includes("session") ||
		l.includes("day") ||
		l.includes("hour") ||
		l.includes("interval") ||
		l.includes("5h")
	)
		return 0;
	if (l.includes("week")) return 1;
	return 2;
}

// Per-provider row orders beat windowRank: some providers read best
// with weekly and hourly windows interleaved, which a global rank
// cannot express. Unlisted labels sort after the listed ones by
// windowRank, so a new agy bucket still lands sensibly.
const preferredWindowOrder: Record<string, string[]> = {
	antigravity: ["Gemini 5h", "Gemini weekly", "Claude/GPT 5h", "Claude/GPT weekly"],
};

function windowOrder(providerId: string, w: WindowQuota): number {
	const order = preferredWindowOrder[providerId];
	if (!order) return windowRank(w);
	const i = order.indexOf(w.label);
	return i === -1 ? order.length + windowRank(w) : i;
}

export function ProviderCard({ provider }: { provider: ProviderQuota }) {
	const hasWindows = provider.windows && provider.windows.length > 0;
	const isError = Boolean(provider.error);

	return (
		<div className="rounded-3xl border border-base-content/10 bg-base-200/90 p-4 shadow-surface-sm backdrop-blur-sm">
			<div className="flex items-center justify-between pb-3">
				<div className="flex items-center gap-2">
					<span className="text-[16px] font-bold text-base-content tracking-tight">
						{provider.name}
					</span>
					{provider.plan && (
						<span className="rounded-full border border-primary/30 bg-primary/10 px-2 py-0.5 text-[11px] font-semibold text-primary">
							{provider.plan}
						</span>
					)}
				</div>
				{isError && (
					<span className="rounded-full border border-error/30 bg-error/10 px-2 py-0.5 text-[11px] font-semibold text-error">
						unavailable
					</span>
				)}
			</div>

			{isError && (
				<p className="border-t border-base-content/6 pt-3 text-[12px] leading-snug break-words text-error/80">
					{provider.error}
				</p>
			)}

			{hasWindows && (
				<div className="flex flex-col gap-3 border-t border-base-content/6 pt-3">
					{[...(provider.windows ?? [])]
						.sort((a, b) => windowOrder(provider.id, a) - windowOrder(provider.id, b))
						.map((w) => (
							<WindowRow key={w.label} window={w} />
						))}
				</div>
			)}
		</div>
	);
}

function WindowRow({ window }: { window: WindowQuota }) {
	const used = Math.min(Math.max(window.percent, 0), 100);
	// The whole row speaks "remaining": bar and number both start at
	// 100 and drain as the window is consumed.
	const left = 100 - used;
	const pace = projectPace(window, Date.now());
	const paceVisible =
		pace.severity === "close" || pace.severity === "runningOut" || pace.severity === "spent";
	// Bar color keys on pace when a projection exists: a fast burn
	// warns before raw usage crosses the static thresholds. Healthy
	// pace demotes a bar that raw usage alone would mark orange.
	const isHigh = pace.severity === "close" || (pace.severity === "level" && used >= 80);
	const isCritical =
		pace.severity === "runningOut" ||
		pace.severity === "spent" ||
		(pace.severity === "level" && used >= 95);

	const barColor = isCritical ? "bg-error" : isHigh ? "bg-warning" : "bg-primary";
	const resetFormatted =
		window.resets_at && new Date(window.resets_at).getFullYear() > 2000
			? untilTime(window.resets_at)
			: "";
	const paceText = paceLabel(pace);
	// Even-pace position on the draining bar: the fill edge should sit
	// on the tick when consumption rides at an even rate; below it
	// means burning fast.
	const tickPercent =
		paceVisible && pace.evenPacePercent !== null
			? Math.min(99.5, Math.max(0.5, 100 - pace.evenPacePercent))
			: null;

	return (
		<div className="flex flex-col gap-1.5">
			<div className="flex items-center justify-between text-[13px]">
				<span className="font-medium text-base-content">{window.label}</span>
				<div className="flex items-center gap-2">
					{window.remaining && (
						<span className="font-mono text-[11.5px] text-muted">{window.remaining}</span>
					)}
					<span
						className={`font-semibold tabular-nums ${isCritical ? "text-error" : isHigh ? "text-warning" : "text-base-content"}`}
					>
						{left.toFixed(0)}%
					</span>
				</div>
			</div>

			{/* Progress track: the bar shows what is LEFT, starting full
				and depleting as usage climbs; color tracks pace. */}
			<div className="relative h-2 w-full">
				<div className="absolute inset-0 overflow-hidden rounded-full bg-base-300">
					<div
						className={`h-full rounded-full transition-all duration-500 ${barColor}`}
						style={{ width: `${left}%` }}
					/>
				</div>
				{tickPercent !== null && (
					<span
						aria-hidden="true"
						className="absolute top-1/2 h-2.5 w-0.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-base-content/70"
						style={{ left: `${tickPercent}%` }}
					/>
				)}
			</div>

			{(paceText || resetFormatted) && (
				<div className="flex items-baseline justify-between text-[11px] text-muted">
					{paceText && (
						<span className={isCritical ? "font-medium text-error" : "font-medium text-warning"}>
							{paceText}
						</span>
					)}
					{resetFormatted && <span className="ml-auto">Resets {resetFormatted}</span>}
				</div>
			)}
		</div>
	);
}

// paceLabel renders the same chip QuotaGauge shows next to the meter:
// a run-out countdown once the burn projects past 100, the spare
// margin on a close pace, and nothing on a healthy one.
function paceLabel(pace: PaceProjection): string {
	switch (pace.severity) {
		case "spent":
			return "Limit reached";
		case "runningOut":
			return pace.runOutAt !== null
				? `Limit ${untilTime(new Date(pace.runOutAt).toISOString())}`
				: (paceTooltip(pace) ?? "");
		case "close": {
			const spare = Math.max(1, Math.round(100 - (pace.projectedUsedPercent ?? 100)));
			return `~${spare}% spare`;
		}
		default:
			return "";
	}
}
