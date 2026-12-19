import { describe, expect, it } from "vitest";
import { thousand, tildify, untilTime } from "./fmt";

const iso = (msFromNow: number) => new Date(Date.now() + msFromNow).toISOString();

describe("untilTime", () => {
	it("counts down to future resets", () => {
		expect(untilTime(iso(45 * 60_000))).toBe("in 45m");
		expect(untilTime(iso(2 * 3600_000 + 10 * 60_000))).toBe("in 2h 10m");
		expect(untilTime(iso(3 * 86400_000 + 2 * 3600_000))).toBe("in 3d 2h");
		expect(untilTime(iso(7 * 86400_000))).toBe("in 7d");
	});

	it("rounds up to the next minute", () => {
		expect(untilTime(iso(30_000))).toBe("in 1m");
	});

	it("returns now once the moment arrived or passed", () => {
		expect(untilTime(iso(-60_000))).toBe("now");
		expect(untilTime(iso(0))).toBe("now");
	});

	it("returns empty for absent or unparseable input", () => {
		expect(untilTime("")).toBe("");
		expect(untilTime("0001-01-01T00:00:00Z")).toBe("now");
		expect(untilTime("not-a-date")).toBe("");
	});
});

describe("thousand", () => {
	it("formats integers with Chilean dot separators", () => {
		expect(thousand(1234567)).toBe("1.234.567");
		expect(thousand(662)).toBe("662");
	});
});

describe("tildify", () => {
	it("shortens the server home prefix", () => {
		expect(tildify("/home/maria/Dev/app", "/home/maria")).toBe("~/Dev/app");
		expect(tildify("/home/maria", "/home/maria")).toBe("~");
		expect(tildify("/etc", "/home/maria")).toBe("/etc");
	});

	it("falls back to a generic /home/<user> match", () => {
		expect(tildify("/home/maria/Dev/app")).toBe("~/Dev/app");
		expect(tildify("/home/maria/x")).toBe("~/x");
	});
});
