import { describe, expect, it } from "vitest";
import { computeDragTargetIndex, ordersEqual, reorderItem } from "./quotaDrag";

describe("computeDragTargetIndex", () => {
	it("uses slot midpoints when slotCenters are measured", () => {
		// 3 rows of 52px: [100..152], [152..204], [204..256]
		const slotCenters = [126, 178, 230];
		const base = { startY: 126, startIndex: 0, rowHeight: 52, slotCenters, itemCount: 3 };

		expect(computeDragTargetIndex({ ...base, clientY: 80 })).toBe(0);
		expect(computeDragTargetIndex({ ...base, clientY: 151 })).toBe(0);
		expect(computeDragTargetIndex({ ...base, clientY: 152 })).toBe(1);
		expect(computeDragTargetIndex({ ...base, clientY: 203 })).toBe(1);
		expect(computeDragTargetIndex({ ...base, clientY: 204 })).toBe(2);
		expect(computeDragTargetIndex({ ...base, clientY: 400 })).toBe(2);
	});

	it("falls back to rowHeight when slotCenters are unavailable", () => {
		const base = { startY: 100, startIndex: 1, rowHeight: 50, slotCenters: [], itemCount: 4 };

		expect(computeDragTargetIndex({ ...base, clientY: 100 })).toBe(1);
		expect(computeDragTargetIndex({ ...base, clientY: 148 })).toBe(2);
		expect(computeDragTargetIndex({ ...base, clientY: 45 })).toBe(0);
		expect(computeDragTargetIndex({ ...base, clientY: 10 })).toBe(0);
		expect(computeDragTargetIndex({ ...base, clientY: 500 })).toBe(3);
	});

	it("returns 0 for single-item or empty lists", () => {
		expect(
			computeDragTargetIndex({
				clientY: 200,
				startY: 100,
				startIndex: 0,
				rowHeight: 50,
				slotCenters: [125],
				itemCount: 1,
			}),
		).toBe(0);
	});
});

describe("reorderItem", () => {
	it("moves items forward and backward", () => {
		expect(reorderItem(["a", "b", "c", "d"], "a", 2)).toEqual(["b", "c", "a", "d"]);
		expect(reorderItem(["a", "b", "c", "d"], "d", 1)).toEqual(["a", "d", "b", "c"]);
	});

	it("clamps out-of-range targets and ignores missing ids", () => {
		expect(reorderItem(["a", "b", "c"], "b", -5)).toEqual(["b", "a", "c"]);
		expect(reorderItem(["a", "b", "c"], "b", 10)).toEqual(["a", "c", "b"]);
		expect(reorderItem(["a", "b", "c"], "z", 0)).toEqual(["a", "b", "c"]);
	});
});

describe("ordersEqual", () => {
	it("checks exact element equality", () => {
		expect(ordersEqual(["a", "b"], ["a", "b"])).toBe(true);
		expect(ordersEqual(["a", "b"], ["b", "a"])).toBe(false);
		expect(ordersEqual(["a", "b"], ["a"])).toBe(false);
	});
});
