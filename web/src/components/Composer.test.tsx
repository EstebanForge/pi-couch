import { renderToString } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

// Composer imports nav.ts, which reads history/location at module scope;
// renderToString runs in bare node, so seed the globals first.
vi.hoisted(() => {
	const g = globalThis as Record<string, unknown>;
	g.history ??= { state: null, replaceState() {}, pushState() {} };
	g.window ??= {
		location: { pathname: "/", search: "", hash: "" },
		addEventListener() {},
		removeEventListener() {},
	};
});

// The dictation engine hook is the only stateful input to the capsule:
// mock it per test instead of driving AudioWorklet/network in node.
const micState = vi.hoisted(() => ({
	mode: "server" as "server" | "legacy" | "none",
	state: "off" as "off" | "rec" | "busy",
}));

vi.mock("../chat/use-dictation", () => ({
	useDictation: () => ({
		mode: micState.mode,
		state: micState.state,
		recording: micState.mode === "server" && micState.state === "rec",
		levels: { current: [] },
		toggle: () => {},
		cancel: () => {},
	}),
}));

// The draft pref seeds the textarea; localStorage does not exist in node.
const draft = vi.hoisted(() => ({ text: "" }));

vi.mock("../prefs", async (importOriginal) => {
	const actual = await importOriginal<typeof import("../prefs")>();
	return {
		...actual,
		readPref: (key: string) => (key.includes("draft.") ? draft.text : actual.readPref(key)),
	};
});

import { Composer } from "./Composer";

function renderComposer() {
	return renderToString(
		<Composer
			sessionKey="test-session"
			status="idle"
			model="test-model"
			thinking="off"
			ctxTokens={0}
			memory={null}
			cwd="/tmp"
			addPending={() => 0}
			markPending={() => {}}
			removePending={() => {}}
		/>,
	);
}

beforeEach(() => {
	micState.mode = "server";
	micState.state = "off";
	draft.text = "";
});

describe("composer dictate/send capsule", () => {
	it("empty draft: one mic button, no send, no extend half", () => {
		const html = renderComposer();
		expect(html).toContain('aria-label="Start dictation"');
		expect(html).not.toContain('aria-label="Send"');
		expect(html).not.toContain('aria-label="Extend dictation"');
	});

	it("draft with text: send and extend-dictation halves render together", () => {
		draft.text = "spoken words";
		const html = renderComposer();
		expect(html).toContain('aria-label="Send"');
		expect(html).toContain('aria-label="Extend dictation"');
	});

	it("capsule: one pill shell, mic rendered before send", () => {
		draft.text = "spoken words";
		const html = renderComposer();
		expect(html).toContain(
			"flex flex-col items-center gap-1 rounded-full bg-base-300/70 p-1 md:py-0.5 md:flex-row",
		);
		expect(html.indexOf('aria-label="Extend dictation"')).toBeLessThan(
			html.indexOf('aria-label="Send"'),
		);
	});

	it("empty draft: pill shell wraps the lone mic", () => {
		const html = renderComposer();
		expect(html).toContain(
			"flex flex-col items-center gap-1 rounded-full bg-base-300/70 p-1 md:py-0.5 md:flex-row",
		);
	});

	it("cwd footer: overflow box + head-ellipsis fallback keeps the deepest segment visible", () => {
		const html = renderComposer();
		expect(html).toContain("overflow-hidden");
		expect(html).toContain("max-w-[45%]");
		expect(html).toContain("[direction:rtl]");
	});

	it("dictation endpoint down with text: send only, no extend half", () => {
		draft.text = "typed words";
		micState.mode = "none";
		const html = renderComposer();
		expect(html).toContain('aria-label="Send"');
		expect(html).not.toContain('aria-label="Extend dictation"');
	});

	it("recording over existing text: stop only, no second mic", () => {
		draft.text = "spoken words";
		micState.state = "rec";
		const html = renderComposer();
		expect(html).toContain('aria-label="Stop dictation"');
		expect(html).not.toContain('aria-label="Extend dictation"');
		expect(html).not.toContain('aria-label="Send"');
	});
});
