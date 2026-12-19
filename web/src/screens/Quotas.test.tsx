import { renderToString } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ProviderCard } from "./Quotas";

const errored = {
	id: "minimax",
	name: "MiniMax",
	plan: "Standard",
	updated_at: "2026-10-29T00:00:00Z",
	error: 'Get "https://www.minimax.io/v1/token_plan/remains": context deadline exceeded',
};

describe("ProviderCard", () => {
	it("shows an unavailable chip, not the raw error, in the header", () => {
		const html = renderToString(<ProviderCard provider={errored} />);
		expect(html).toContain("unavailable");
		// the raw reason must not ride in the title flex row, where a
		// long URL shoves it out of the card
		const headerEnd = html.indexOf("</header>");
		const reasonAt = html.indexOf("context deadline exceeded");
		expect(reasonAt).toBeGreaterThan(headerEnd);
	});

	it("wraps the reason inside the card instead of overflowing", () => {
		const html = renderToString(<ProviderCard provider={errored} />);
		expect(html).toContain("break-words");
		expect(html).toContain("context deadline exceeded");
	});

	it("keeps rendering quota windows when there is no error", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "zai",
					name: "Zai GLM",
					plan: "Pro",
					updated_at: "2026-10-29T00:00:00Z",
					windows: [
						{
							label: "Session remaining (5h)",
							percent: 15,
							unit: "%",
							resets_at: "2026-10-29T02:00:00Z",
						},
					],
				}}
			/>,
		);
		expect(html).not.toContain("unavailable");
		expect(html).toContain("Session remaining (5h)");
	});

	const pacedWindow = (percent: number) => ({
		label: "Session (5h)",
		percent,
		unit: "%",
		period_seconds: 5 * 3600,
		resets_at: new Date(Date.now() + 2.5 * 3600_000).toISOString(),
	});

	it("warns in the label when the burn projects past 100", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "claude",
					name: "Claude",
					plan: "Pro",
					updated_at: "2026-10-29T00:00:00Z",
					windows: [pacedWindow(60)],
				}}
			/>,
		);
		expect(html).toContain("Limit in");
		expect(html).toContain("bg-error");
	});

	it("marks a close pace as spare with a tick on the bar", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "claude",
					name: "Claude",
					plan: "Pro",
					updated_at: "2026-10-29T00:00:00Z",
					windows: [pacedWindow(46)],
				}}
			/>,
		);
		expect(html).toContain("~8% spare");
		expect(html).toContain("bg-warning");
		// even pace sits at 50% of the window. Fixture and render read
		// Date.now() independently, so allow millisecond drift.
		const tick = /left:([\d.]+)%/.exec(html);
		if (!tick) throw new Error("pace tick missing");
		expect(Math.abs(Number.parseFloat(tick[1]) - 50)).toBeLessThan(0.1);
	});

	it("keeps a healthy pace quiet and on the primary color", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "claude",
					name: "Claude",
					plan: "Pro",
					updated_at: "2026-10-29T00:00:00Z",
					windows: [pacedWindow(30)],
				}}
			/>,
		);
		expect(html).toContain("bg-primary");
		expect(html).not.toContain("spare");
		expect(html).not.toContain("Limit");
	});

	it("reads Limit reached once the window is spent", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "claude",
					name: "Claude",
					plan: "Pro",
					updated_at: "2026-10-29T00:00:00Z",
					windows: [pacedWindow(100)],
				}}
			/>,
		);
		expect(html).toContain("Limit reached");
		expect(html).toContain("bg-error");
	});

	it("shows a future reset as a countdown, not as 'Resets now'", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "claude",
					name: "Claude",
					plan: "Pro",
					updated_at: "2026-10-29T00:00:00Z",
					windows: [
						{
							label: "Session (5h)",
							percent: 21,
							unit: "%",
							resets_at: new Date(Date.now() + 6 * 3600_000).toISOString(),
						},
					],
				}}
			/>,
		);
		expect(html).toContain("in 6h");
		expect(html).not.toContain("Resets now");
	});

	it("orders antigravity windows in the preferred interleaved order", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "antigravity",
					name: "Antigravity",
					plan: "Pro",
					updated_at: "2026-11-14T00:00:00Z",
					windows: [
						{ label: "Gemini weekly", percent: 93, unit: "%", resets_at: "" },
						{ label: "Claude/GPT weekly", percent: 50, unit: "%", resets_at: "" },
						{ label: "Gemini 5h", percent: 76, unit: "%", resets_at: "" },
						{ label: "Claude/GPT 5h", percent: 100, unit: "%", resets_at: "" },
					],
				}}
			/>,
		);
		const at = (label: string) => html.indexOf(label);
		expect(at("Gemini 5h")).toBeLessThan(at("Gemini weekly"));
		expect(at("Gemini weekly")).toBeLessThan(at("Claude/GPT 5h"));
		expect(at("Claude/GPT 5h")).toBeLessThan(at("Claude/GPT weekly"));
	});

	it("still ranks non-antigravity cards weekly before 5h-free labels", () => {
		const html = renderToString(
			<ProviderCard
				provider={{
					id: "copilot",
					name: "GitHub Copilot",
					plan: "Individual",
					updated_at: "2026-11-14T00:00:00Z",
					windows: [
						{ label: "Chat", percent: 0, unit: "%", resets_at: "" },
						{ label: "Session remaining (5h)", percent: 15, unit: "%", resets_at: "" },
					],
				}}
			/>,
		);
		expect(html.indexOf("Session remaining (5h)")).toBeLessThan(html.indexOf("Chat"));
	});
});
