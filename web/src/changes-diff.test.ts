import { describe, expect, it } from "vitest";
import { parseDiff } from "./changes-diff";

const lines = (rows: ReturnType<typeof parseDiff>, kind: string) =>
	rows
		.filter((r) => r.kind === kind)
		.map((r) => ({ text: r.text, line: r.line, oldLine: r.oldLine }));

describe("parseDiff", () => {
	it("counts the new side on adds and the old side on dels", () => {
		const rows = parseDiff(
			["@@ -2,3 +2,3 @@", " ctx", "-old one", "-old two", "+new one", "+new two"].join("\n"),
		);
		expect(lines(rows, "ctx")).toEqual([{ text: "ctx", line: 2, oldLine: 2 }]);
		expect(lines(rows, "del")).toEqual([
			{ text: "old one", line: undefined, oldLine: 3 },
			{ text: "old two", line: undefined, oldLine: 4 },
		]);
		expect(lines(rows, "add")).toEqual([
			{ text: "new one", line: 3, oldLine: undefined },
			{ text: "new two", line: 4, oldLine: undefined },
		]);
	});

	it("reads both hunk starts when the old side has a range", () => {
		const rows = parseDiff("@@ -10,4 +12,5 @@ context");
		expect(rows[0]).toMatchObject({ kind: "hunk" });
		const next = parseDiff("@@ -10,4 +12,5 @@\n ctx\n-old\n+new");
		expect(next[1]).toMatchObject({ kind: "ctx", line: 12, oldLine: 10 });
		expect(next[2]).toMatchObject({ kind: "del", oldLine: 11 });
		expect(next[3]).toMatchObject({ kind: "add", line: 13 });
	});

	it("a second hunk resets both counters", () => {
		const rows = parseDiff(
			["@@ -1,1 +1,1 @@", "-a", "+b", "@@ -30,1 +30,1 @@", "-c", "+d"].join("\n"),
		);
		expect(rows[1]).toMatchObject({ kind: "del", oldLine: 1 });
		expect(rows[2]).toMatchObject({ kind: "add", line: 1 });
		expect(rows[4]).toMatchObject({ kind: "del", oldLine: 30 });
		expect(rows[5]).toMatchObject({ kind: "add", line: 30 });
	});

	it("returns to content rows after the header ends at the first hunk", () => {
		const rows = parseDiff(
			[
				"diff --git a/f.go b/f.go",
				"index 123..456 100644",
				"--- a/f.go",
				"+++ b/f.go",
				"@@ -1,1 +1,1 @@",
				"-x",
				"+y",
			].join("\n"),
		);
		for (const i of [0, 1, 2, 3]) {
			expect(rows[i]).toMatchObject({ kind: "meta" });
			expect(rows[i].line).toBeUndefined();
			expect(rows[i].oldLine).toBeUndefined();
		}
		expect(rows[4]).toMatchObject({ kind: "hunk" });
		expect(rows[5]).toMatchObject({ kind: "del", oldLine: 1 });
		expect(rows[6]).toMatchObject({ kind: "add", line: 1 });
	});

	it("header-only diffs stay meta with no clickable rows", () => {
		for (const tail of [
			"Binary files a/img.png and b/img.png differ",
			"rename from old.txt\nrename to new.txt",
			"new file mode 100644",
		]) {
			const rows = parseDiff(["diff --git a/x b/x", tail].join("\n"));
			for (const r of rows) {
				expect(r.kind).toBe("meta");
				expect(r.line).toBeUndefined();
				expect(r.oldLine).toBeUndefined();
			}
		}
	});

	it("drops the phantom trailing row a final newline produces", () => {
		const rows = parseDiff("@@ -1,1 +1,1 @@\n-x\n+y\n");
		expect(rows.length).toBe(3);
		expect(rows[2]).toMatchObject({ kind: "add", line: 1 });
	});

	it("a deleted line that itself starts with dashes stays a del row", () => {
		const rows = parseDiff("@@ -1,1 +1,1 @@\n--- hr after heading");
		expect(rows[1]).toMatchObject({ kind: "del", text: "-- hr after heading", oldLine: 1 });
	});

	it("the no-newline marker consumes nothing", () => {
		const rows = parseDiff("@@ -1,1 +1,1 @@\n-old\n\\ No newline at end of file\n+new");
		expect(rows[1]).toMatchObject({ kind: "del", oldLine: 1 });
		expect(rows[2]).toMatchObject({ kind: "meta" });
		expect(rows[3]).toMatchObject({ kind: "add", line: 1 });
	});
});
