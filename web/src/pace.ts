// Consumption-pace projection for quota windows, ported from
// QuotaGauge (src/lib/pacing.ts projectPace / paceTooltip). Linear
// burn-rate: window start = resets_at - period_seconds, projected =
// used / elapsed-progress. Windows too young, idle, or without a
// known period stay at "level" (raw usage colors only).

export type PaceSeverity = "level" | "healthy" | "close" | "runningOut" | "spent";

export interface PaceProjection {
	severity: PaceSeverity;
	projectedUsedPercent: number | null;
	evenPacePercent: number | null;
	runOutAt: number | null;
}

export function projectPace(
	window: {
		percent: number;
		period_seconds?: number;
		resets_at?: string;
	},
	now: number,
): PaceProjection {
	const used = Math.min(Math.max(window.percent, 0), 100);
	if (used > 99.5) {
		return { severity: "spent", projectedUsedPercent: 100, evenPacePercent: null, runOutAt: now };
	}
	if (used <= 0) return level();
	const periodSeconds = window.period_seconds ?? 0;
	const reset = window.resets_at ? Date.parse(window.resets_at) : Number.NaN;
	if (!periodSeconds || !Number.isFinite(reset) || reset <= now) return level();
	const start = reset - periodSeconds * 1000;
	const elapsed = Math.max(0, now - start);
	// Very young windows carry too little signal for a useful projection.
	if (elapsed < Math.max(60_000, periodSeconds * 10)) return level();
	const projected = (used / elapsed) * periodSeconds * 1000;
	if (projected <= 90) {
		return {
			severity: "healthy",
			projectedUsedPercent: projected,
			evenPacePercent: (elapsed / (periodSeconds * 1000)) * 100,
			runOutAt: null,
		};
	}
	if (used < 5) return level();
	if (projected <= 100) {
		const spare = Math.round(100 - projected);
		return {
			severity: spare >= 1 ? "close" : "runningOut",
			projectedUsedPercent: projected,
			evenPacePercent: (elapsed / (periodSeconds * 1000)) * 100,
			runOutAt: null,
		};
	}
	const candidate = start + (elapsed * 100) / used;
	return {
		severity: "runningOut",
		projectedUsedPercent: projected,
		evenPacePercent: (elapsed / (periodSeconds * 1000)) * 100,
		runOutAt: candidate > now && candidate < reset ? candidate : null,
	};
}

export function paceTooltip(value: PaceProjection): string | null {
	if (value.severity === "level") return null;
	if (value.severity === "spent") return "Limit reached";
	const projected = value.projectedUsedPercent;
	if (projected === null) return null;
	if (value.severity === "healthy") return `~${Math.round(100 - projected)}% left at reset`;
	if (value.severity === "close") return `~${Math.round(projected)}% used at reset`;
	if (projected <= 100) return "~100% used at reset";
	return `~${Math.max(1, Math.round(projected - 100))}% over limit at reset`;
}

function level(): PaceProjection {
	return { severity: "level", projectedUsedPercent: null, evenPacePercent: null, runOutAt: null };
}
