import { describe, expect, it } from "vitest";
import { modelLabel, modelParts } from "./modelLabel";

describe("modelLabel", () => {
	it("drops the repeated account segment", () => {
		expect(modelLabel("fireworks/accounts/fireworks/models/deepseek-v4p1-flash-1214")).toBe(
			"fireworks/models/deepseek-v4p1-flash-1214",
		);
		expect(modelLabel("fireworks/accounts/fireworks/routers/glm-5p3-fast")).toBe(
			"fireworks/routers/glm-5p3-fast",
		);
	});

	it("leaves ordinary provider/model ids alone", () => {
		expect(modelLabel("zai/glm-5p3")).toBe("zai/glm-5p3");
		expect(modelLabel("antigravity/gemini-4-carbon")).toBe("antigravity/gemini-4-carbon");
	});
});

describe("modelParts", () => {
	it("separates the name from provider and path", () => {
		expect(modelParts("fireworks/accounts/fireworks/models/deepseek-v4p1-flash-1214")).toEqual({
			name: "deepseek-v4p1-flash-1214",
			subtitle: "fireworks/models",
		});
		expect(modelParts("zai/glm-5p3")).toEqual({ name: "glm-5p3", subtitle: "zai" });
	});
});
