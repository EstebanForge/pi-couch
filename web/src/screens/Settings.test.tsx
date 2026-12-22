import { renderToString } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { SaveBadge } from "./SaveBadge";

describe("SaveBadge", () => {
	it("renders nothing when idle", () => {
		expect(renderToString(<SaveBadge status="idle" error={null} />)).toBe("");
	});

	it("renders Saving… with spinner when saving", () => {
		const html = renderToString(<SaveBadge status="saving" error={null} />);
		expect(html).toContain("Saving…");
		expect(html).toContain("<svg");
	});

	it("renders Saved with check icon on success", () => {
		const html = renderToString(<SaveBadge status="saved" error={null} />);
		expect(html).toContain("Saved");
		expect(html).toContain("<svg");
		expect(html).toContain("text-success");
	});

	it("renders error alert when saving fails", () => {
		const html = renderToString(<SaveBadge status="error" error="Save failed" />);
		expect(html).toContain('role="alert"');
		expect(html).toContain("Save failed");
		expect(html).toContain("text-error");
	});
});
