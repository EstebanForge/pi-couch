import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { herdrPublishArgs, parsePublishOutput } from "./couch-pi-artifacts.ts";

describe("herdrPublishArgs", () => {
	it("publishes a stored html copy with its title", () => {
		assert.deepEqual(herdrPublishArgs({ title: "My Page", file: "/store/a.html" }), [
			"publish",
			"/store/a.html",
			"--title=My Page",
		]);
	});

	it("publishes a url artifact with --url", () => {
		assert.deepEqual(
			herdrPublishArgs({ title: "Docs", url: "https://example.com/x" }),
			["publish", "--url=https://example.com/x", "--title=Docs"],
		);
	});

	it("numbers image publishes only when there are several", () => {
		assert.deepEqual(
			herdrPublishArgs({ title: "Shots", file: "/store/img-0.png", index: 0, count: 3 }),
			["publish", "/store/img-0.png", "--title=Shots 1/3"],
		);
		assert.deepEqual(
			herdrPublishArgs({ title: "Shots", file: "/store/img-2.png", index: 2, count: 3 }),
			["publish", "/store/img-2.png", "--title=Shots 3/3"],
		);
		assert.deepEqual(
			herdrPublishArgs({ title: "Shots", file: "/store/img-0.png", index: 0, count: 1 }),
			["publish", "/store/img-0.png", "--title=Shots"],
		);
	});

	it("keeps dash-leading titles out of the flag parser", () => {
		assert.deepEqual(
			herdrPublishArgs({ title: "-not-a-flag", file: "/store/a.md" }),
			["publish", "/store/a.md", "--title=-not-a-flag"],
		);
	});
});

describe("parsePublishOutput", () => {
	it("reads the id and version from a publish line", () => {
		assert.deepEqual(parsePublishOutput("published probe-163037eb v1"), {
			id: "probe-163037eb",
			version: 1,
		});
		assert.deepEqual(parsePublishOutput("published pricing-3f1a2c v12"), {
			id: "pricing-3f1a2c",
			version: 12,
		});
	});

	it("takes the first line and refuses junk", () => {
		assert.deepEqual(parsePublishOutput("published a-1 v2\nhint text"), {
			id: "a-1",
			version: 2,
		});
		assert.equal(parsePublishOutput(""), null);
		assert.equal(parsePublishOutput("error: no store"), null);
	});

	it("reads the unchanged-republish report as a result", () => {
		assert.deepEqual(parsePublishOutput("a-1 is unchanged since v4"), {
			id: "a-1",
			version: 4,
		});
	});
});
