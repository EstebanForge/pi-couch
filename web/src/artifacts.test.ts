import { describe, expect, it } from "vitest";
import type { Artifact, StreamItem } from "./api";
import { type ArtifactFilter, artifactsBySeq, carriesArtifact, filterByKind } from "./artifacts";

const art = (seq: number, title = "T"): Artifact => ({ seq, kind: "markdown", title });

describe("artifactsBySeq", () => {
	it("keys artifacts by their transcript seq", () => {
		const map = artifactsBySeq([art(3, "Plan"), art(12, "Page")]);
		expect(map.get(3)?.title).toBe("Plan");
		expect(map.get(12)?.title).toBe("Page");
		expect(map.get(9)).toBeUndefined();
	});
	it("an empty list yields an empty map, not a crash", () => {
		expect(artifactsBySeq([]).size).toBe(0);
	});
});

describe("carriesArtifact", () => {
	const call = (tool: string): StreamItem => ({
		kind: "tool_call",
		text: "x",
		tool_name: tool,
		seq: 1,
	});

	it("fires on an artifact tool call", () => {
		expect(carriesArtifact([call("read"), call("artifact")])).toBe(true);
	});
	it("fires on the artifact result too: it is what carries the refs", () => {
		expect(
			carriesArtifact([{ kind: "tool_result", text: "y", tool_name: "artifact", seq: 2 }]),
		).toBe(true);
		expect(carriesArtifact([{ kind: "text", text: "artifact", seq: 3 }])).toBe(false);
		expect(carriesArtifact([])).toBe(false);
	});
});

describe("filterByKind", () => {
	const arts: Artifact[] = [
		{ seq: 1, kind: "markdown", title: "a" },
		{ seq: 2, kind: "html", title: "b" },
		{ seq: 3, kind: "images", title: "c" },
		{ seq: 4, kind: "url", title: "d", url: "https://example.com/x" },
	];
	it("all keeps the order", () => {
		expect(filterByKind(arts, "all" satisfies ArtifactFilter).map((a) => a.seq)).toEqual([
			1, 2, 3, 4,
		]);
	});
	it("each kind narrows to itself", () => {
		expect(filterByKind(arts, "markdown").map((a) => a.seq)).toEqual([1]);
		expect(filterByKind(arts, "html").map((a) => a.seq)).toEqual([2]);
		expect(filterByKind(arts, "images").map((a) => a.seq)).toEqual([3]);
		expect(filterByKind(arts, "url").map((a) => a.seq)).toEqual([4]);
	});
});
