import { describe, expect, it } from "vitest";
import { pickerMode } from "./changes-repos";

const hit = (path: string): { path: string; rel: string; name: string; branch: string } => ({
	path,
	rel: path.split("/").pop() ?? path,
	name: path.split("/").pop() ?? path,
	branch: "main",
});

describe("pickerMode", () => {
	it("auto-picks the single repo", () => {
		expect(pickerMode([hit("/w/alpha")])).toBe("autopick");
	});

	it("offers the picker for several repos", () => {
		expect(pickerMode([hit("/w/alpha"), hit("/w/beta")])).toBe("picker");
	});

	it("falls to the plain empty state when nothing is found", () => {
		expect(pickerMode([])).toBe("none");
	});
});
