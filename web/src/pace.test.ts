import { describe, expect, it } from "vitest";
import { type PaceProjection, paceTooltip, projectPace } from "./pace";

const now = Date.parse("2026-12-19T14:00:00Z");
const fiveHours = 5 * 3600_000;

// One window mid-flight: 5h period ending 2.5h from now, so elapsed
// progress is exactly 0.5.
const quota = (usedPercent: number, progress: number, resetsAt?: string | null) => {
	const periodSeconds = fiveHours / 1000;
	const reset = now + (1 - progress) * fiveHours;
	return {
		label: "Session (5h)",
		percent: usedPercent,
		unit: "%",
		period_seconds: periodSeconds,
		resets_at: resetsAt === null ? undefined : (resetsAt ?? new Date(reset).toISOString()),
	};
};

const level = (): PaceProjection => ({
	severity: "level",
	projectedUsedPercent: null,
	evenPacePercent: null,
	runOutAt: null,
});

describe("projectPace", () => {
	it("sorts mid-flight burns into healthy, close and runningOut", () => {
		expect(projectPace(quota(30, 0.5), now).severity).toBe("healthy");
		expect(projectPace(quota(46, 0.5), now).severity).toBe("close");
		expect(projectPace(quota(60, 0.5), now).severity).toBe("runningOut");
		expect(projectPace(quota(30, 0.5), now).evenPacePercent).toBe(50);
	});

	it("gives a run-out time once the burn projects past 100", () => {
		const out = projectPace(quota(60, 0.5), now);
		// start 11:30Z + 2.5h elapsed scaled by 100/60 used
		expect(out.runOutAt).toBe(Date.parse("2026-12-19T15:40:00Z"));
		expect(out.runOutAt).toBeGreaterThan(now);
	});

	it("reports spent at or past the full limit", () => {
		expect(projectPace(quota(100, 0.5), now).severity).toBe("spent");
		expect(projectPace(quota(99.51, 0.5), now).severity).toBe("spent");
		expect(projectPace(quota(99.5, 0.5), now).severity).not.toBe("spent");
	});

	it("stays level while the window is too young to project", () => {
		// 1% used, 1.5% elapsed (4.5min of a 5h window): over the floor.
		expect(projectPace(quota(1, 0.015), now).severity).toBe("healthy");
		// 0.9% elapsed (2.7min): below the 1%-of-period floor, no projection.
		expect(projectPace(quota(1, 0.009), now).projectedUsedPercent).toBeNull();
	});

	it("stays level with no usage, no reset, or no period", () => {
		const untracked = level();
		expect(projectPace(quota(0, 0.5), now)).toEqual(untracked);
		expect(projectPace(quota(-0.1, 0.5), now)).toEqual(untracked);
		expect(projectPace(quota(30, 0.5, null), now)).toEqual(untracked);
		expect(projectPace({ ...quota(30, 0.5), period_seconds: 0 }, now)).toEqual(untracked);
	});

	it("clamps a reset beyond the window end to level", () => {
		// Reset past the period end would push elapsed negative; the
		// projection must refuse rather than divide by zero progress.
		expect(projectPace(quota(50, -0.5), now)).toEqual(level());
	});
});

describe("paceTooltip", () => {
	it("summarizes each severity in one line", () => {
		expect(paceTooltip(projectPace(quota(30, 0.5), now))).toBe("~40% left at reset");
		expect(paceTooltip(projectPace(quota(46, 0.5), now))).toBe("~92% used at reset");
		expect(paceTooltip(projectPace(quota(60, 0.5), now))).toBe("~20% over limit at reset");
		expect(paceTooltip(projectPace(quota(100, 0.5), now))).toBe("Limit reached");
		expect(paceTooltip(level())).toBeNull();
	});
});
