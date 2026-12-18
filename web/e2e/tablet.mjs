// Tablet E2E: the artifacts panel as a split (md+) and as a phone
// sheet. Same production bundle and fixture as mobile.mjs; this file
// only changes the emulated metrics. Run via npm run test:e2e or
// focused: node --test --test-concurrency=1 e2e/tablet.mjs
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { after, afterEach, before, test } from "node:test";
import { launchBrowser } from "./cdp.mjs";
import { startFixture } from "./fixture.mjs";

const artifacts = resolve(process.env.E2E_ARTIFACTS ?? "test-results/tablet");

let fixture;
let browser;
let page;

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function eventually(check, label, timeoutMs = 5000) {
	const deadline = Date.now() + timeoutMs;
	while (Date.now() < deadline) {
		if (await check()) return;
		await sleep(50);
	}
	throw new Error(`timed out waiting for ${label}`);
}
async function open(path = "/") {
	await page.navigate(`${fixture.origin}${path}`);
}
async function setViewport(width, height, mobile) {
	await page.send("Emulation.setDeviceMetricsOverride", {
		width,
		height,
		deviceScaleFactor: 2,
		mobile,
		screenWidth: width,
		screenHeight: height,
	});
}
async function panelProbe() {
	return page.evaluate(`(() => {
		const panel = document.querySelector('[aria-label="Artifacts panel"]');
		return {
			panelVisible: !!panel && panel.offsetWidth > 0,
			isSheet: !!panel && panel.className.includes("fixed inset-0"),
			listHasPlan: document.body.innerText.includes("Fixture plan"),
			listHasPage: document.body.innerText.includes("Fixture page"),
			listHasShots: document.body.innerText.includes("Fixture shots"),
			panelRows: document.querySelectorAll('[aria-label="Artifacts panel"] li').length,
		};
	})()`);
}
const toggleArtifacts = () => page.tap('button[aria-label^="Artifacts"]');
// Count badge rides the toggle button; the aria-label carries the count too.
const badgeProbe = () =>
	page.evaluate(`(() => {
		const btn = document.querySelector('button[aria-label^="Artifacts"]');
		const badge = btn?.querySelector("span");
		return { label: btn?.getAttribute("aria-label") ?? "", badge: badge?.textContent ?? "" };
	})()`);
// The panel open/closed pref survives every test: never blind-toggle,
// read the state first.
async function ensurePanelOpen() {
	const p = await panelProbe();
	if (!p.panelVisible) {
		await toggleArtifacts();
		await eventually(async () => (await panelProbe()).panelVisible, "panel open");
	}
}
const panelBack = () => page.tap('button[aria-label="Back to artifacts"]');
// Transcript rows re-render on the live Elapsed tick, so a tap can
// land between measure and click; retry until the target surface shows.
async function tapUntil(selector, check, label, tries = 4) {
	for (let i = 0; i < tries; i++) {
		await page.tap(selector).catch(() => {});
		await sleep(350);
		if (await check()) return;
	}
	throw new Error(`timed out tapping ${label}`);
}

before(async () => {
	fixture = await startFixture();
	browser = await launchBrowser(artifacts);
	page = browser.page;
	// The 16:9 tablet case: landscape width clears the md breakpoint.
	await setViewport(1280, 800, false);
});

after(async () => {
	try {
		await browser?.close();
	} finally {
		await fixture?.close();
	}
});

afterEach(async () => {
	assert.deepEqual(page.exceptions, [], "uncaught browser exceptions");
});

test("tablet split shows the artifacts panel beside the transcript", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	// badge counts before any panel open: the at-a-glance case
	await eventually(
		async () => (await badgeProbe()).badge === "4",
		"badge count with four artifacts",
	);
	await toggleArtifacts();
	await eventually(async () => (await panelProbe()).panelVisible, "tablet aside panel");
	const probe = await panelProbe();
	assert.ok(
		probe.listHasPlan && probe.listHasPage && probe.listHasShots,
		`list rows: ${JSON.stringify(probe)}`,
	);
	// the split keeps one document: no horizontal overflow at all
	const overflow = await page.evaluate(`({
		doc: document.documentElement.scrollWidth,
		vp: window.innerWidth,
	})`);
	assert.ok(overflow.doc <= overflow.vp, `horizontal overflow: ${JSON.stringify(overflow)}`);
	await page.screenshot(artifacts, "01-tablet-split");
});

test("tablet viewer opens the html artifact in a sandboxed iframe", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	await tapUntil(
		'button[aria-label="Open Fixture page in the artifacts panel"]',
		() =>
			page.evaluate(
				"document.querySelector('iframe[title=\"Fixture page\"]') && document.querySelector('iframe[title=\"Fixture page\"]').getAttribute('sandbox') === 'allow-scripts'",
			),
		"the fixture page chip",
	);
	await page.waitFor(
		"document.querySelector('iframe[title=\"Fixture page\"]') && document.querySelector('iframe[title=\"Fixture page\"]').getAttribute('sandbox') === 'allow-scripts'",
		"sandboxed artifact iframe",
	);
	const src = await page.evaluate("document.querySelector('iframe[title=\"Fixture page\"]').src");
	assert.ok(src.includes("/artifacts/13/file/fixture-page.html"), `iframe src ${src}`);
	await page.screenshot(artifacts, "02-tablet-html-viewer");
	await panelBack();
	await eventually(async () => (await panelProbe()).listHasPage, "back to the artifact list");
});

test("tablet slideshow steps through a multi-image artifact", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	await ensurePanelOpen();
	await eventually(
		async () => (await panelProbe()).listHasShots,
		"artifact list shows Fixture shots",
	);
	await page.tapText("Fixture shots", "button", false);
	await page.waitFor(
		"document.body.innerText.includes('1 / 2') && document.querySelector('img[alt^=\"Fixture shots\"]')",
		"slideshow first slide",
	);
	await page.tap('button[aria-label="Next screenshot"]');
	await page.waitFor(
		"document.querySelector('img[alt^=\"Fixture shots\"]').src.includes('img-1-bbbb.png') && document.body.innerText.includes('2 / 2')",
		"slideshow second slide",
	);
	await page.screenshot(artifacts, "03-tablet-slideshow");
	await page.tap('button[aria-label="Previous screenshot"]');
	await eventually(
		() =>
			page.evaluate(
				"document.querySelector('img[alt^=\"Fixture shots\"]').src.includes('img-0-aaaa.png')",
			),
		"back on the first slide",
	);
	await panelBack();
});

// Pinch is a two-pointer gesture CDP cannot drive here; the +/− buttons
// drive the same transform, so the zoom state machine is proven through
// them (pinch itself ships unchanged from the chat viewer).
test("tablet zooms an artifact image in the lightbox", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	await ensurePanelOpen();
	await eventually(
		async () => (await panelProbe()).listHasShots,
		"artifact list shows Fixture shots",
	);
	await page.tapText("Fixture shots", "button", false);
	await page.waitFor(
		"document.querySelector('img[alt^=\"Fixture shots\"]')",
		"slideshow first slide",
	);
	await page.tap('button[aria-label="Zoom screenshot"]');
	await page.waitFor("document.querySelector('[aria-label=\"Image viewer\"]')", "lightbox open");
	const scale = () =>
		page.evaluate(`(() => {
			const img = document.querySelector('[aria-label="Image viewer"] img');
			const m = img.style.transform.match(/scale\\(([-0-9.]+)\\)/);
			return m ? parseFloat(m[1]) : 1;
		})()`);
	assert.equal(await scale(), 1, "lightbox opens at 1x");
	await page.tap('button[aria-label="Zoom in"]');
	await eventually(async () => (await scale()) > 1, "zoom in raises the scale");
	await page.screenshot(artifacts, "05-tablet-image-zoom");
	await page.tap('button[aria-label="Zoom out"]');
	await eventually(async () => (await scale()) === 1, "zoom out resets to 1x");
	await page.tap('button[aria-label="Close image"]');
	await eventually(
		async () => !(await page.evaluate("document.querySelector('[aria-label=\"Image viewer\"]')")),
		"lightbox closed",
	);
});

test("phone viewport opens the artifacts sheet instead of the split", async () => {
	await setViewport(393, 873, true);
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	// earlier tablets left the pref open, so the sheet is already up:
	// prove the remembered-open path, close it, then reopen by tap.
	await eventually(async () => (await panelProbe()).panelVisible, "sheet restored from the pref");
	const probe = await panelProbe();
	assert.ok(probe.isSheet, "phone shows the sheet surface");
	assert.ok(probe.listHasPlan, "list renders in the sheet");
	await page.screenshot(artifacts, "04-phone-sheet");
	await page.tap('button[aria-label="Close artifacts"]');
	await eventually(async () => !(await panelProbe()).panelVisible, "sheet closed");
	await toggleArtifacts();
	await eventually(async () => (await panelProbe()).panelVisible, "sheet reopens by tap");
	await setViewport(1280, 800, false);
});

test("phone viewport deletes an artifact from the sheet with a confirm", async () => {
	await setViewport(393, 873, true);
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	await ensurePanelOpen();
	await page.waitFor(
		"document.querySelector('button[aria-label=\"Delete Fixture link\"]') !== null",
		"rows carry delete buttons",
	);
	await page.tap('button[aria-label="Delete Fixture link"]');
	await page.waitFor(
		"!document.querySelector('.k-dialog')?.className.includes('invisible')",
		"confirm dialog opens",
	);
	// Cancel leaves the row alone.
	await page.tapText("Cancel", ".k-dialog button", false);
	await eventually(
		async () =>
			(await page.evaluate(
				"document.querySelector('.k-dialog')?.className.includes('invisible') === true",
			)) === true,
		"Cancel closes the dialog",
	);
	assert.ok(
		(await panelProbe()).panelRows === 4,
		`row survives Cancel (${JSON.stringify(await panelProbe())})`,
	);

	await page.tap('button[aria-label="Delete Fixture link"]');
	await page.waitFor(
		"!document.querySelector('.k-dialog')?.className.includes('invisible')",
		"confirm dialog opens again",
	);
	await page.tapText("OK", ".k-dialog button", false);
	await eventually(
		async () => (await panelProbe()).panelRows === 3,
		"deleted row leaves the sheet",
	);
	await eventually(async () => (await badgeProbe()).badge === "3", "badge drops to three");
	await page.screenshot(artifacts, "05-phone-deleted");
	await setViewport(1280, 800, false);
});

test("chips open the panel focused and mermaid renders in the transcript", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	// mermaid fence in the fixture transcript renders an svg, not code
	await page.waitFor(
		"document.querySelector('.md .mermaid svg, .md .mermaid-placeholder')",
		"mermaid diagram in the transcript",
	);
	await eventually(
		() => page.evaluate("!!document.querySelector('.md .mermaid svg')"),
		"mermaid svg after the lazy chunk lands",
	);
	// the artifact chip rides its tool_call row
	await page.tap('button[aria-label="Open Fixture page in the artifacts panel"]');
	await eventually(async () => {
		const p = await panelProbe();
		return p.panelVisible && p.isSheet === false;
	}, "panel opens from the chip");
	await page.waitFor(
		"document.querySelector('iframe[title=\"Fixture page\"]') && document.querySelector('iframe[title=\"Fixture page\"]').src.includes('/artifacts/13/')",
		"chip focus landed on the html artifact viewer",
	);
	await page.screenshot(artifacts, "05-chip-focus");
	await page.tap('button[aria-label="Close artifacts"]');
	await eventually(async () => !(await panelProbe()).panelVisible, "panel closed");
	// the strip button reopens as the split again — on the LIST, never
	// yanked back into the focused artifact (round-3 review item 2)
	await toggleArtifacts();
	await eventually(async () => (await panelProbe()).panelVisible, "panel reopens");
	await eventually(
		() =>
			page.evaluate(
				"!!document.body.innerText.includes('Fixture plan') && !document.querySelector('iframe[title=\"Fixture page\"]')",
			),
		"reopen lands on the list",
	);
	await page.tap('button[aria-label="Close artifacts"]');
});

test("live arrival: the result append completes the record and the viewer fills", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	await ensurePanelOpen();
	// the call append alone: the list gains the record, refs still empty
	fixture.pushArtifactCall("Late page");
	await eventually(
		() => page.evaluate("document.body.innerText.includes('Late page')"),
		"chip record from the call append",
	);
	// the result append carries the refs; the refetch must complete it
	fixture.pushArtifactResult("Late page", ["late-page.html"]);
	await eventually(
		() => page.evaluate("document.body.innerText.includes('Late page')"),
		"record still listed after the result append",
	);
	// the refetch after the append ticks the badge without a reload
	await eventually(
		async () => (await badgeProbe()).badge === "5",
		"badge live count after the result append",
	);
	await tapUntil(
		'button[aria-label="Open Late page in the artifacts panel"]',
		() => page.evaluate("!!document.querySelector('iframe[title=\"Late page\"]')"),
		"the late page chip",
	);
	await eventually(
		() =>
			page.evaluate(
				"document.querySelector('iframe[title=\"Late page\"]')?.src.includes('/artifacts/15/file/late-page.html')",
			),
		"late artifact viewer with the stored ref",
	);
	await page.screenshot(artifacts, "06-live-arrival");
	await page.tap('button[aria-label="Close artifacts"]');
});

test("url artifacts render as browser links, never viewer entries", async () => {
	fixture.reset();
	await open("/sessions/demo");
	await page.waitFor("document.querySelector('textarea')", "session composer");
	await ensurePanelOpen();
	// the list row is an external anchor carrying the declared address
	await page.waitFor(
		"document.querySelector('a[aria-label=\"Open Fixture link in your browser\"]')?.getAttribute('href') === 'https://fixture.example/preview'",
		"url list row anchor",
	);
	const target = await page.evaluate(
		"document.querySelector('a[aria-label=\"Open Fixture link in your browser\"]').target",
	);
	assert.ok(target === "_blank", `anchor target ${target}`);
	// the transcript chip mirrors it
	await page.waitFor(
		"document.querySelector('a[aria-label=\"Open Fixture link\"]')?.getAttribute('href') === 'https://fixture.example/preview'",
		"url transcript chip anchor",
	);
	// the Links filter narrows to the url record alone; scope the check
	// to the panel, the transcript still renders the other chips
	await page.tapText("Links", "button", false);
	await eventually(
		() =>
			page.evaluate(
				"(() => { const p = document.querySelector('[aria-label=\"Artifacts panel\"]'); const t = p ? p.innerText : ''; return t.includes('Fixture link'); })()",
			),
		"url row under the Links filter",
	);
	const narrowed = await page.evaluate(
		"(() => { const p = document.querySelector('[aria-label=\"Artifacts panel\"]'); const t = p ? p.innerText : ''; return !t.includes('Fixture plan') && !t.includes('Fixture page'); })()",
	);
	assert.ok(narrowed, "Links filter keeps other kinds out");
	await page.screenshot(artifacts, "07-url-artifact");
});
