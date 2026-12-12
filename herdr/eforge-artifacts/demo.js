// Made-up artifacts and threads in the CLI's JSON shapes, for screenshots and trying the mod
// without a store (props: { demo: true }). Nothing here is saved.

const minutes = (n) => new Date(Date.now() - n * 60000).toISOString().replace(/\.\d+Z$/, "Z");

export const agents = () => [
  { address: "t4", program: { name: "Claude Code" }, pane_name: null },
  { address: "t9", program: { name: "Codex" }, pane_name: null },
];

const ARTIFACTS = [
  {
    id: "pricing-page-3f1a2c", title: "Pricing page", kind: "html", source: "~/demo/site/pricing.html",
    status: "ready", first_publisher: "t4", updated: minutes(4),
    versions: [
      { n: 1, at: minutes(95), note: "First draft: three plans and a FAQ", resolves: [] },
      { n: 2, at: minutes(41), note: "Named the free plan limit", resolves: ["c_1a2b3c"] },
      { n: 3, at: minutes(4), note: "Monthly and yearly toggle above the cards", resolves: [] },
    ],
    comments: [
      { id: "c_1a2b3c", version: 1, anchor: { kind: "pin", x: 0.32, y: 0.4, label: "the Free card" }, body: "Say how many projects the free plan gets.",
        author: { kind: "person" }, sent_to_agent: true, at: minutes(80), open: false, resolved_in: 2,
        replies: [{ author: { kind: "terminal", address: "t4" }, body: "Added \"Up to 3 projects\" under the price.", at: minutes(41) }] },
      { id: "c_4d5e6f", version: 3, anchor: { kind: "element", selector: "main > section > a.cta", label: "a.cta", text: "Start free trial", x: 0.5, y: 0.5, page: "pricing.html" },
        body: "This button should go to sign-up, not the docs.", author: { kind: "person" }, sent_to_agent: true, at: minutes(3), open: true, resolved_in: null, replies: [] },
      { id: "c_7a8b9c", version: 3, anchor: { kind: "text", quote: "Billed annually, cancel anytime", line: 48 },
        body: "Is this true for the monthly plan too?", author: { kind: "person" }, sent_to_agent: false, at: minutes(2), open: true, resolved_in: null, replies: [] },
    ],
  },
  {
    id: "onboarding-flow-9c2e11", title: "Onboarding flow", kind: "url", source: "http://localhost:5173/welcome",
    status: "changes_requested", first_publisher: "t9", updated: minutes(22),
    versions: [{ n: 1, at: minutes(60), note: "Three steps with a progress bar", resolves: [] }, { n: 2, at: minutes(30), note: "Skip button on every step", resolves: [] }],
    comments: [
      { id: "c_2b3c4d", version: 2, anchor: { kind: "pin", x: 0.8, y: 0.1, label: null, page: "/welcome?step=2" }, body: "The progress bar jumps here.",
        author: { kind: "person" }, sent_to_agent: true, at: minutes(22), open: true, resolved_in: null,
        replies: [{ author: { kind: "terminal", address: "t9" }, body: "Looking at it now.", at: minutes(20) }] },
    ],
  },
  {
    id: "architecture-notes-5e6f70", title: "Architecture notes", kind: "markdown", source: "~/demo/docs/architecture.md",
    status: "working", first_publisher: "t12", updated: minutes(70),
    versions: [{ n: 1, at: minutes(70), note: "Outline", resolves: [] }], comments: [],
  },
  {
    id: "logo-sketch-a1b2c3", title: "Logo sketch", kind: "svg", source: "~/demo/brand/logo.svg",
    status: "approved", first_publisher: null, updated: minutes(60 * 26),
    versions: [{ n: 1, at: minutes(60 * 30), note: "", resolves: [] }, { n: 2, at: minutes(60 * 26), note: "Rounder corners", resolves: [] }],
    comments: [{ id: "c_9d8e7f", version: 1, anchor: null, body: "Rounder, please.", author: { kind: "person" }, sent_to_agent: false, at: minutes(60 * 28), open: false, resolved_in: null, replies: [] }],
  },
];

/** As `list --json` prints it. */
export const list = () => ARTIFACTS.map((a) => ({
  id: a.id, title: a.title, kind: a.kind, source: a.source, status: a.status, first_publisher: a.first_publisher,
  updated: a.updated, version: a.versions.length, open_comments: a.comments.filter((c) => c.open).length,
}));

/** As `show --json` prints it. */
export function show(id) {
  const a = ARTIFACTS.find((x) => x.id === id);
  if (!a) throw new Error(`no artifact ${id}`);
  const { comments, ...artifact } = a;
  return { artifact: { ...artifact, created: a.versions[0].at }, comments };
}
