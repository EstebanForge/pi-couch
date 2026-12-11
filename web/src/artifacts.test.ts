import { describe, expect, it } from "vitest";
import type { Artifact, StreamItem } from "./api";
import { artifactsBySeq, carriesArtifact } from "./artifacts";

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
	it("ignores other calls, results and text rows", () => {
		expect(
			carriesArtifact([
				call("read"),
				{ kind: "tool_result", text: "y", tool_name: "artifact", seq: 2 },
			]),
		).toBe(false);
		expect(carriesArtifact([{ kind: "text", text: "artifact", seq: 3 }])).toBe(false);
		expect(carriesArtifact([])).toBe(false);
	});
});
