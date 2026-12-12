// api.golden.test.ts — pins the wire contract with recorded fixture
// payloads (web/dev/golden/). Each golden must satisfy the client type:
// if the server renames a key, this fails to compile or the runtime
// shape assertions below catch it.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type {
	Artifact,
	ArtifactsResponse,
	SessionPreview,
	SessionsSnapshot,
	StreamItem,
	TranscriptAppend,
	TranscriptReset,
	TranscriptStatus,
} from "./api";
import { artifactFileUrl } from "./api";

const golden = (name: string): unknown =>
	JSON.parse(readFileSync(new URL(`../dev/golden/${name}`, import.meta.url), "utf8"));

describe("wire contract goldens", () => {
	it("sessions snapshot matches the client type", () => {
		const snap = golden("sessions.json") as SessionsSnapshot;
		expect(Array.isArray(snap.sessions)).toBe(true);
		const s = snap.sessions[0];
		for (const k of [
			"key",
			"path",
			"id",
			"cwd",
			"name",
			"first_user",
			"mtime",
			"version",
			"entries",
			"total_tokens",
			"total_cost",
			"model",
			"thinking",
		]) {
			expect(s).toHaveProperty(k);
		}
		expect(typeof snap.badges).toBe("object");
		expect(typeof snap.total).toBe("number");
		expect(typeof snap.driven).toBe("object");
		const d = Object.values(snap.driven)[0];
		if (d) {
			expect(typeof d.status).toBe("string");
		}
	});

	it("transcript reset matches the client type", () => {
		const reset = golden("transcript-reset.json") as TranscriptReset;
		const kinds = new Set(reset.items.map((i: StreamItem) => i.kind));
		expect(reset.items.length).toBeGreaterThan(0);
		for (const k of ["status", "model", "thinking"]) {
			expect(reset).toHaveProperty(k);
		}
		expect(kinds.has("user")).toBe(true);
		expect(reset.meta?.first_user).toBeTruthy();
		expect(reset.items.every((i) => typeof i.seq === "number")).toBe(true);
	});

	it("transcript append matches the client type", () => {
		const app = golden("transcript-append.json") as TranscriptAppend;
		expect(app.items[0].seq).toBeGreaterThan(0);
	});

	it("artifacts list matches the client type", () => {
		const res = golden("artifacts.json") as ArtifactsResponse;
		expect(res.artifacts.length).toBe(4);
		const kinds = new Set(res.artifacts.map((a: Artifact) => a.kind));
		expect(kinds).toEqual(new Set(["markdown", "html", "images", "url"]));
		for (const a of res.artifacts) {
			expect(typeof a.seq).toBe("number");
			expect(a.title).toBeTruthy();
		}
		const md = res.artifacts.find((a: Artifact) => a.kind === "markdown");
		expect(md?.content).toBeTruthy();
		const imgs = res.artifacts.find((a: Artifact) => a.kind === "images");
		expect(imgs?.refs?.length).toBe(3);
		if (imgs?.refs?.[0]) {
			expect(artifactFileUrl("k", 6, imgs.refs[0])).toBe(
				"/api/sessions/k/artifacts/6/file/img-0-1111.png",
			);
		}
		const link = res.artifacts.find((a: Artifact) => a.kind === "url");
		expect(typeof link?.url).toBe("string");
		expect(link?.url).toMatch(/^https:\/\//);
	});

	it("status event matches the client type", () => {
		const st = golden("status.json") as TranscriptStatus;
		for (const k of ["status", "model", "thinking"]) {
			expect(st).toHaveProperty(k);
		}
	});

	it("models rows carry the id key", () => {
		const rows = golden("models.json") as { id: string }[];
		expect(rows.length).toBeGreaterThan(0);
		expect(typeof rows[0].id).toBe("string");
	});

	it("session preview carries title, status and capped lines", () => {
		const p = golden("preview.json") as SessionPreview;
		expect(typeof p.title).toBe("string");
		expect(typeof p.status).toBe("string");
		expect(typeof p.awaiting).toBe("boolean");
		expect(Array.isArray(p.lines)).toBe(true);
		for (const l of p.lines) {
			expect(typeof l.seq).toBe("number");
			expect(typeof l.who).toBe("string");
			expect(typeof l.text).toBe("string");
		}
	});
});
