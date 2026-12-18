import assert from "node:assert/strict";
import { renderToString } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import type { Artifact } from "../api";
import { ArtifactPanel, ArtifactViewer, consumeFocus, slideNext, slidePrev } from "./ArtifactPanel";

// ArtifactPanel now mounts useSheetBack, and nav.ts reads location and
// registers popstate at import; renderToString runs in bare node, so
// seed the browser globals nav.ts expects before its module body runs.
vi.hoisted(() => {
	const g = globalThis as Record<string, unknown>;
	g.history ??= { state: null, replaceState() {}, pushState() {} };
	g.window ??= {
		location: { pathname: "/", search: "", hash: "" },
		addEventListener() {},
		removeEventListener() {},
	};
});

const flat = (html: string) => html.replace(/<!--.*?-->/g, "");

describe("slideshow helpers", () => {
	it("wrap around both ends", () => {
		expect(slideNext(0, 3)).toBe(1);
		expect(slideNext(2, 3)).toBe(0);
		expect(slidePrev(0, 3)).toBe(2);
		expect(slidePrev(2, 3)).toBe(1);
	});
	it("single image stays put", () => {
		expect(slideNext(0, 1)).toBe(0);
		expect(slidePrev(0, 1)).toBe(0);
	});
	it("no refs clamps to zero instead of NaN", () => {
		expect(slideNext(0, 0)).toBe(0);
		expect(slidePrev(0, 0)).toBe(0);
	});
});

describe("ArtifactViewer", () => {
	const key = "s1";

	it("markdown renders the body through the markdown renderer", () => {
		const art: Artifact = {
			seq: 3,
			kind: "markdown",
			title: "Plan",
			content: "# Plan\n\nStep one.",
		};
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).toContain("Plan");
		expect(html).toContain("Step one.");
		expect(html).not.toContain("<iframe");
	});

	it("html rides a sandboxed iframe pointed at the jailed file url", () => {
		const art: Artifact = {
			seq: 6,
			kind: "html",
			title: "Dashboard",
			refs: ["dashboard-ab12.html"],
		};
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).toContain("<iframe");
		expect(html).toContain('sandbox="allow-scripts"');
		expect(html).toContain("/api/sessions/s1/artifacts/6/file/dashboard-ab12.html");
	});

	it("html with no stored file shows the gone placeholder, never a bare iframe", () => {
		const art: Artifact = { seq: 6, kind: "html", title: "Dashboard" };
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).not.toContain("<iframe");
		expect(html).toContain("gone");
	});

	it("images render the current slide with the counter", () => {
		const art: Artifact = {
			seq: 9,
			kind: "images",
			title: "Shots",
			refs: ["img-0-aaaa.png", "img-1-bbbb.png", "img-2-cccc.png"],
		};
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={1} onSlide={() => {}} />),
		);
		expect(html).toContain("/api/sessions/s1/artifacts/9/file/img-1-bbbb.png");
		expect(html).toContain("2 / 3");
		expect(html).toContain("Previous screenshot");
		expect(html).toContain("Next screenshot");
	});

	it("a single image hides the slideshow bar", () => {
		const art: Artifact = { seq: 9, kind: "images", title: "Shot", refs: ["img-0-aaaa.png"] };
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).toContain("img-0-aaaa.png");
		expect(html).not.toContain("Previous screenshot");
	});
});

describe("ArtifactPanel delete affordance", () => {
	const arts: Artifact[] = [
		{ seq: 1, id: "tc1", kind: "html", title: "Dashboard", refs: ["d.html"] },
		{ seq: 2, kind: "markdown", title: "Old", content: "x" },
	];

	it("rows with an id carry a delete button; rows without stay read-only", () => {
		const html = flat(
			renderToString(
				<ArtifactPanel
					sessionKey="s1"
					arts={arts}
					onRetry={() => {}}
					onClose={() => {}}
					onDeleteArtifact={async () => true}
				/>,
			),
		);
		expect(html).toContain('aria-label="Delete Dashboard"');
		expect(html).not.toContain('aria-label="Delete Old"');
	});
});

describe("ArtifactPanel shell", () => {
	it("renders the header with a close affordance while loading", () => {
		const html = flat(
			renderToString(
				<ArtifactPanel sessionKey="s1" arts={null} onRetry={() => {}} onClose={() => {}} />,
			),
		);
		expect(html).toContain("Artifacts");
		expect(html).toContain("Close artifacts");
	});
	it("an empty list shows the placeholder; a failure shows the retry", () => {
		const empty = flat(
			renderToString(
				<ArtifactPanel sessionKey="s1" arts={[]} onRetry={() => {}} onClose={() => {}} />,
			),
		);
		expect(empty).toContain("No artifacts yet.");
		const failed = flat(
			renderToString(
				<ArtifactPanel
					sessionKey="s1"
					arts={[]}
					artsFailed
					onRetry={() => {}}
					onClose={() => {}}
				/>,
			),
		);
		expect(failed).toContain("Retry");
	});
	it("focus consumes once, only for a seq the list carries", () => {
		const arts: Artifact[] = [{ seq: 6, kind: "html", title: "Dashboard", refs: ["d.html"] }];
		const first = consumeFocus(arts, { seq: 6, n: 1 }, null);
		assert.ok(first);
		expect(first.n).toBe(1);
		expect(first.view.s).toBe("artifact");
		// already handled: a later refetch must not yank the reader back
		expect(consumeFocus(arts, { seq: 6, n: 1 }, 1)).toBeNull();
		// unknown seq and empty state stay inert
		expect(consumeFocus(arts, { seq: 9, n: 2 }, 1)).toBeNull();
		expect(consumeFocus(null, { seq: 6, n: 3 }, 1)).toBeNull();
	});
});

describe("ArtifactPanel url kind", () => {
	const arts: Artifact[] = [
		{ seq: 20, kind: "url", title: "Deploy preview", url: "https://preview.example.com/report" },
		{ seq: 21, kind: "markdown", title: "Plan", content: "# Plan" },
	];

	it("renders the row as an external anchor carrying the address and host", () => {
		const html = flat(
			renderToString(
				<ArtifactPanel
					sessionKey="s1"
					arts={arts}
					onRetry={() => {}}
					onClose={() => {}}
					onDeleteArtifact={async () => true}
				/>,
			),
		);
		expect(html).toContain('href="https://preview.example.com/report"');
		expect(html).toContain('target="_blank"');
		expect(html).toContain('rel="noopener noreferrer"');
		expect(html).toContain("preview.example.com");
	});

	it("the Links filter chip exists", () => {
		const html = flat(
			renderToString(
				<ArtifactPanel
					sessionKey="s1"
					arts={arts}
					onRetry={() => {}}
					onClose={() => {}}
					onDeleteArtifact={async () => true}
				/>,
			),
		);
		expect(html).toContain("Links");
	});
});

describe("workdir artifacts", () => {
	const key = "s1";

	it("fs html rides the fs door, not the seq door", () => {
		const art: Artifact = {
			seq: -1,
			src: "fs",
			kind: "html",
			title: "report.html",
			refs: ["report.html"],
		};
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).toContain(`/api/sessions/${key}/artifacts/fs/report.html`);
		expect(html).not.toContain("/artifacts/-1/file/");
	});

	it("fs images slide through the fs door", () => {
		const art: Artifact = {
			seq: -2,
			src: "fs",
			kind: "images",
			title: "shots/a.png",
			refs: ["shots/a.png"],
		};
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).toContain(`/api/sessions/${key}/artifacts/fs/shots/a.png`);
	});

	it("fs markdown loads by fetch, so the first paint is a spinner", () => {
		const art: Artifact = {
			seq: -3,
			src: "fs",
			kind: "markdown",
			title: "notes.md",
			refs: ["notes.md"],
		};
		const html = flat(
			renderToString(<ArtifactViewer sessionKey={key} art={art} slide={0} onSlide={() => {}} />),
		);
		expect(html).toContain("Loading artifact");
		const gone = flat(
			renderToString(
				<ArtifactViewer
					sessionKey={key}
					art={{ seq: -3, src: "fs", kind: "markdown", title: "notes.md", refs: [] }}
					slide={0}
					onSlide={() => {}}
				/>,
			),
		);
		expect(gone).toContain("The artifact file is gone.");
	});

	it("a file-kind row leaves through an fs anchor", () => {
		const arts: Artifact[] = [
			{
				seq: -4,
				src: "fs",
				kind: "file",
				title: "data.csv",
				refs: ["data.csv"],
				time: 1760000000000,
			},
		];
		const html = flat(
			renderToString(
				<ArtifactPanel sessionKey={key} arts={arts} onRetry={() => {}} onClose={() => {}} />,
			),
		);
		expect(html).toContain(`href="/api/sessions/${key}/artifacts/fs/data.csv"`);
		expect(html).toContain('target="_blank"');
		expect(html).toContain("File");
	});
});
