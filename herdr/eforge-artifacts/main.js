// Artifacts: what agents published with herdr-artifact, and their comment threads. A library and an
// inbox; the artifact itself is rendered and pinned in the browser review page (Review live).
// A panel mod: the layout stacks it beside Files and Changes, the tab row toggles it (and keeps
// the per-space panel choice); props: { id } opens one artifact, { demo: true } shows made-up data.
import { View, div, image } from "gpui-kit";
import { v_flex, h_flex, TextareaState, Textarea, TextView } from "gpui-base";
import { props, theme, agents, panes, checking, window as win } from "herdr";
import * as A from "./artifacts.js";
import * as Demo from "./demo.js";

const VERSIONS = 260;

export default class Artifacts extends View {
  init(_props, cx) {
    const p = props() ?? {};
    this.demo = Boolean(p.demo);
    this.list = null; this.loadError = null; this.missing = false;
    this.filter = this.demo ? "all" : "ready"; this.picked = [];
    this.cur = null; this.notice = null; this.busy = null;
    this.fsGroups = null; this.fsView = null; this.fsBody = null; this.fsError = null; this.fsImgSize = null;
    this.looking = new A.Looking();
    this.drafts = new A.Drafts();
    this.replyTo = null;
    this.size = { width: 1000, height: 700 };
    // Text states can't be made during render.
    this.draft = TextareaState.new({ placeholder: "Comment on the whole artifact", rows: 2 });
    this.draft.set_auto_grow(2, 6);
    this.reply = TextareaState.new({ placeholder: "Reply", rows: 2 });
    this.reply.set_auto_grow(2, 5);
    this.reply.on("submit", (_e, cx) => this.saveReply(cx));
    if (checking()) return;
    this.reload(cx, p.id);
    if (this.demo) return;
    // The store is on another machine, so folder watching cannot see it; the timer is the only refresh.
    cx.timer.every(30000, (cx) => this.reload(cx));
  }

  /** Reads the list, and the open artifact again so new versions and replies show. Also the
   *  workdir folders: the timer is the only refresh (the store is on another machine). */
  reload(cx, open) {
    if (open) this.looking.at(open);
    this.reloadFolders(cx);
    cx.spawn(async (cx) => {
      const id = this.looking.id;
      try {
        this.list = this.demo ? Demo.list() : await A.cli(A.commands.list());
        this.loadError = null; this.missing = false;
        if (id) {
          const shown = this.demo ? Demo.show(id) : await A.cli(A.commands.show(id));
          // The person may have gone back, or opened another artifact, while this was read.
          if (this.looking.stillAt(id)) this.cur = shown;
        }
      } catch (e) {
        this.missing = Boolean(e.missing);
        // A timer blip must not throw the person out of what they are reading: with data already
        // on screen, keep it and only flash the notice; the next tick repairs the view.
        if (this.missing || !this.list) this.loadError = e.message ?? String(e);
        else if (id && this.looking.stillAt(id)) this.notice = { error: true, text: e.message };
      }
      cx.notify();
    });
  }

  /** Lists every running agent's workdir _artifacts folder, deduped by cwd. One folder failing
   *  (no folder, unreachable machine) must not sink the others: it is just absent. */
  reloadFolders(cx) {
    if (this.demo) return;
    const folders = new Map();
    const live = panes();
    for (const a of agents()) {
      const p = live.find((x) => x.pane === a.pane);
      if (!p?.cwd || folders.has(p.cwd)) continue;
      folders.set(p.cwd, a.title || a.n || a.app || p.cwd);
    }
    cx.spawn(async (cx) => {
      const groups = await Promise.all([...folders].map(async ([cwd, title]) => {
        try {
          const shown = await A.cli(A.commands.fs(cwd));
          if (shown.missing) return null;
          return { cwd, title, url: shown.url, rows: A.fsRows(shown) };
        } catch { return null; }
      }));
      this.fsGroups = groups.filter(Boolean);
      cx.notify();
    });
  }

  /** Opens a workdir file: html renders through the desktop's chromium like file-editor previews
   *  pages, markdown and text files show as text, png/jpg fit the panel; the rare rest (binary,
   *  svg) leaves for the browser through the content door. */
  openFs(group, row, cx) {
    const textKind = row.kind === "markdown" ||
      (row.kind === "file" && /\.(txt|csv|tsv|json|log|ya?ml|toml|ini|conf|xml|sh|py|js|ts|go|rs|css|sql)$/i.test(row.path));
    const panelImage = row.kind === "images" && /\.(png|jpe?g)$/i.test(row.path);
    if (!textKind && !panelImage && row.kind !== "html") {
      this.act(cx, "Opening in your browser", async () => { await A.openFsPage(group, row.path); });
      return;
    }
    this.fsView = { group, path: row.path, kind: row.kind, when: row.when };
    this.fsBody = null; this.fsError = null; this.fsImgSize = null;
    cx.notify();
    cx.spawn(async (cx) => {
      try {
        if (row.kind === "html") this.fsBody = { page: await A.stageHtmlPage(group, row.path) };
        else if (row.kind === "images") {
          this.fsBody = { image: await A.stageImage(group, row.path) };
          this.fsImgSize = await A.imgSize(this.fsBody.image);
        }
        else this.fsBody = { text: await A.fsText(group, row.path) };
      } catch (e) {
        // The person may have gone back while this read; only show what is still on screen.
        if (this.fsView?.path === row.path) this.fsError = e.message ?? String(e);
      }
      cx.notify();
    });
  }

  closeFs(cx) { this.fsView = null; this.fsBody = null; this.fsError = null; cx.notify(); }

  /** The workdir section under the store rows: what skills left in each agent's _artifacts. */
  fsSection(t) {
    if (this.demo) return null;
    const groups = this.fsGroups ?? [];
    const files = groups.reduce((n, g) => n + g.rows.length, 0);
    const row = (g, r) => h_flex().id(`fs-${g.url}-${r.path}`).flex_none().h(44).pl(10).pr(14).gap(12).items_center().rounded(8).border_1()
      .border_color(t.border).bg(t.surface).cursor_pointer().hover((s) => s.bg(t.hover))
      .on_click((_e, cx) => this.openFs(g, r, cx))
      .child(div().flex_none().px(6).h(17).flex().items_center().rounded(4).bg(t.chrome).text_size(10.5).text_color(t.muted).child(r.kind))
      .child(v_flex().flex_1().min_w(0).gap(2)
        .child(h_flex().gap(8).items_center()
          .child(div().min_w(0).truncate().text_size(13).child(r.path))
          .child(div().flex_none().text_size(11).text_color(t.dim).child(r.when)))
        .child(div().truncate().text_size(11).text_color(t.muted).child(g.title)))
      .child(div().flex_none().text_size(15).text_color(t.dim).child("›"));
    const head = h_flex().gap(8).items_center()
      .child(div().text_size(12).font_semibold().text_color(t.muted).child("On disk"))
      .child(div().text_size(11).text_color(t.dim)
        .child(this.fsGroups === null ? "Looking…" : `${files} files in ${groups.length} ${groups.length === 1 ? "workdir" : "workdirs"} — what skills left in ${A.FS_DIR}/`));
    return v_flex().gap(8).mt(10)
      .child(head)
      .when(!groups.length, (el) => el.child(div().text_size(11.5).text_color(t.dim)
        .child("Nothing yet. An agent can leave files in its workdir's _artifacts folder.")))
      .children(groups.flatMap((g) => g.rows.map((r) => row(g, r))));
  }

  /** The workdir file in the panel: markdown rendered, other text as it is, images fitted. */
  fsArtifact(t) {
    const v = this.fsView;
    const narrow = this.size.width < 500;
    let body;
    if (this.fsError) body = div().flex_1().min_h(0).min_w(0).p(16).child(this.message(t, "Could not show this file", [this.fsError]));
    else if (!this.fsBody) body = div().flex_1().min_h(0).min_w(0).p(16).text_size(12).text_color(t.muted).child("Loading…");
    else if (this.fsBody.image) {
      const size = this.fsImgSize ?? { width: 800, height: 600 };
      const scale = Math.min((this.size.width - 24) / size.width, (this.size.height - 90) / size.height, 1.5);
      body = div().flex_1().min_h(0).min_w(0).flex().items_center().justify_center().overflow_hidden()
        .child(image(this.fsBody.image).w(Math.max(1, size.width * scale)).h(Math.max(1, size.height * scale)));
    } else if (this.fsBody.page) {
      // The rendered page reads at its own width and scrolls, the way file-editor shows html.
      const p = this.fsBody.page;
      const width = Math.min(1080, Math.max(20, this.size.width - 26));
      body = div().id("fs-page").flex_1().min_h(0).min_w(0).overflow_y_scrollbar().px(10).py(10)
        .child(image(p.asset).w(width).h(Math.max(1, (width * p.height) / p.width)));
    } else if (v.kind === "markdown") {
      body = div().id("fs-md").flex_1().min_h(0).min_w(0).overflow_y_scrollbar().px(16).py(14)
        .child(TextView.markdown(`fs-md-${v.path}`, this.fsBody.text).raw_html(false).selectable(true).text_size(13));
    } else {
      // Plain text keeps its shape: an html TextView with the body escaped into a pre block.
      const escaped = this.fsBody.text.replace(/&/g, "&amp;").replace(/</g, "&lt;");
      body = div().id("fs-text").flex_1().min_h(0).min_w(0).overflow_y_scrollbar().px(16).py(14)
        .child(TextView.html("fs-text", `<pre style="margin:0;white-space:pre-wrap;font:12.5px/1.55 ui-monospace,Menlo,monospace">${escaped}</pre>`));
    }
    return v_flex().size_full().min_w(0)
      .child(h_flex().flex_none().w_full().min_w(0).min_h(narrow ? 46 : 56).px(14).py(8).gap(10).items_center().border_b_1().border_color(t.border).bg(t.chrome)
        .child(this.button(t, "fs-back", narrow ? "‹" : "‹ On disk", (cx) => this.closeFs(cx)))
        .child(v_flex().flex_1().min_w(0).gap(2)
          .child(h_flex().w_full().min_w(0).gap(8).items_center()
            .child(div().flex_1().min_w(0).truncate().text_size(14).font_semibold().child(v.path))
            .child(div().flex_none().px(6).h(17).flex().items_center().rounded(4).bg(t.chrome).text_size(10.5).text_color(t.muted).child(v.kind)))
          .child(div().w_full().min_w(0).truncate().text_size(11).text_color(t.dim).child(`${v.group.title} · ${v.group.cwd} · ${v.when}`))))
      .children([this.banner(t)].filter(Boolean))
      .child(body);
  }

  /** Runs one action, shows its error, then reloads. */
  act(cx, label, work, done) {
    if (this.busy) return;
    if (this.demo) { this.notice = { text: "Demo mode: nothing is saved." }; cx.notify(); return; }
    this.busy = label; this.notice = null; cx.notify();
    cx.spawn(async (cx) => {
      try { this.notice = (await work()) ?? (done ? { text: done } : null); }
      catch (e) { this.notice = { error: true, text: e.message ?? String(e) }; }
      this.busy = null;
      this.reload(cx);
    });
  }

  /** Puts the comment box's text away under the artifact it was written for, and brings back the next one's. */
  switchDraft(to) {
    this.draft.set_value(this.drafts.move(this.looking.id, to, this.draft.value()));
    this.reply.set_value("");
  }

  openArtifact(id, cx) {
    this.switchDraft(id);
    this.cur = null; this.notice = null; this.replyTo = null;
    this.reload(cx, id);
  }

  back(cx) { this.switchDraft(null); this.looking.at(null); this.cur = null; this.notice = null; this.replyTo = null; cx.notify(); }

  review(ids, cx) {
    if (this.demo) { this.notice = { text: `Demo mode: would open ${A.reviewUrl(ids)}` }; cx.notify(); return; }
    this.act(cx, "Opening the review page", async () => {
      await A.openReview(ids, { platform: win()?.platform ?? "macos" });
    });
  }

  saveComment(cx, send) {
    const body = this.draft.value().trim(), id = this.cur?.artifact.id;
    if (!body || !id) return;
    this.act(cx, send ? "Sending" : "Saving", async () => {
      const made = await A.cli(A.commands.comment(id, body));
      // Only the text that was saved is cleared: the person may have moved on or kept typing meanwhile.
      if (!this.looking.stillAt(id)) this.drafts.forget(id, body);
      else if (A.untouched(this.draft.value(), body)) this.draft.set_value("");
      if (!send) return { text: "Saved as a note." };
      try { await A.cli(A.commands.send(made.comment.id)); }
      catch (e) { return { error: true, text: `Saved, not sent: ${e.message}` }; }
      return { text: "Saved and sent to the agent." };
    });
  }

  saveReply(cx) {
    const body = this.reply.value().trim(), to = this.replyTo;
    if (!body || !to) return;
    // A thread the agent already has gets the reply too, as the browser review page does.
    const sent = Boolean(this.cur?.comments?.find((c) => c.id === to)?.sent_to_agent);
    this.act(cx, sent ? "Replying and sending" : "Replying", async () => {
      const notice = await A.reply(to, body, sent);
      if (this.replyTo === to && A.untouched(this.reply.value(), body)) { this.reply.set_value(""); this.replyTo = null; }
      return notice;
    });
  }

  // ---- drawing ----

  pill(t, status, label) {
    const color = t[A.STATUSES[status]?.color ?? "unknown"];
    return div().flex_none().px(8).h(20).flex().items_center().rounded(10).border_1().border_color(color)
      .text_size(11).text_color(color).child(label);
  }

  button(t, id, label, action, { primary = false, disabled = false } = {}) {
    return div().id(id).flex_none().h(28).px(11).flex().items_center().rounded(7).border_1()
      .border_color(primary ? t.solid : t.input).bg(primary ? t.solid : t.raised)
      .text_color(primary ? t.solid_foreground : t.foreground).text_size(12)
      .when(disabled, (el) => el.opacity(0.45))
      .when(!disabled, (el) => el.cursor_pointer().hover((s) => s.opacity(0.85)))
      .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
      .on_click((_e, cx) => { cx.stop_propagation(); if (!disabled) action(cx); })
      .child(label);
  }

  small(t, id, label, action) {
    return div().id(id).flex_none().px(8).h(22).flex().items_center().rounded(6).border_1().border_color(t.border)
      .text_size(11).text_color(t.muted).cursor_pointer().hover((s) => s.bg(t.hover))
      .on_click((_e, cx) => action(cx)).child(label);
  }

  banner(t) {
    const n = this.busy ? { text: `${this.busy}…` } : this.notice;
    if (!n) return null;
    const color = n.error ? t.blocked : t.muted;
    return h_flex().id("notice").flex_none().mx(16).mt(10).px(12).py(8).gap(10).items_center().rounded(8)
      .border_1().border_color(n.error ? t.blocked : t.border).text_size(12)
      .child(div().flex_1().min_w(0).text_color(color).child(n.text))
      .when(!this.busy, (el) => el.child(this.small(t, "notice-x", "Dismiss", (cx) => { this.notice = null; cx.notify(); })));
  }

  message(t, title, lines) {
    return v_flex().gap(6).p(18).rounded(10).border_1().border_color(t.border)
      .child(div().text_size(13).font_medium().child(title))
      .children(lines.map((l) => div().text_size(12).text_color(t.muted).child(l)));
  }

  library(t) {
    const list = this.list ?? [], count = A.counts(list), live = this.demo ? Demo.agents() : agents();
    const rows = A.libraryRows(list, this.filter, live);
    const chip = ([key, label]) => h_flex().id(`f-${key}`).flex_none().h(28).px(11).gap(6).items_center().rounded(14)
      .border_1().cursor_pointer().border_color(this.filter === key ? t.accent : t.border)
      .bg(this.filter === key ? t.selected : t.chrome).text_size(12)
      .text_color(this.filter === key ? t.foreground : t.muted).hover((s) => s.bg(t.hover))
      .on_click((_e, cx) => { this.filter = key; cx.notify(); })
      .child(label).child(div().text_color(t.dim).child(String(count[key] ?? 0)));
    const box = (r) => {
      const on = this.picked.includes(r.id);
      return div().id(`pick-${r.id}`).flex_none().size(18).flex().items_center().justify_center().rounded(4).border_1()
        .border_color(on ? t.accent : t.input).bg(on ? t.accent : t.background).text_size(11).text_color(t.accent_foreground)
        .cursor_pointer().on_mouse_down("left", (_e, cx) => cx.stop_propagation())
        .on_click((_e, cx) => {
          cx.stop_propagation();
          this.picked = on ? this.picked.filter((x) => x !== r.id) : [...this.picked, r.id];
          cx.notify();
        })
        .child(on ? "✓" : "");
    };
    const row = (r) => h_flex().id(`a-${r.id}`).flex_none().h(58).pl(10).pr(14).gap(12).items_center().rounded(8).border_1()
      .border_color(r.open ? t.accent : t.border).bg(r.open ? t.raised : t.surface).cursor_pointer()
      .hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.openArtifact(r.id, cx))
      .child(div().flex_none().w(3).h(34).rounded(2).bg(r.open ? t.accent : t.surface))
      .child(box(r))
      .child(v_flex().flex_1().min_w(0).gap(3)
        .child(h_flex().gap(8).items_center()
          .child(div().min_w(0).truncate().text_size(13.5).font_medium().child(r.title))
          .child(div().flex_none().px(6).h(17).flex().items_center().rounded(4).bg(t.chrome).text_size(10.5).text_color(t.muted).child(r.kind))
          .child(div().flex_none().text_size(11).text_color(t.dim).child(`v${r.version}`)))
        .child(div().truncate().text_size(11.5).text_color(t.muted).child(`${r.publisher} · ${r.changed}`)))
      .when(r.open > 0, (el) => el.child(div().flex_none().px(8).h(22).flex().items_center().rounded(11).bg(t.accent)
        .text_color(t.accent_foreground).text_size(11).font_semibold().child(`${r.open} open`)))
      .child(this.pill(t, r.status, r.statusLabel));
    let body;
    if (this.missing) body = this.message(t, "herdr-artifact is not installed on the artifacts machine", [A.MISSING, "Then open Artifacts again."]);
    else if (this.loadError) body = this.message(t, "Could not read the artifacts", [this.loadError]);
    else if (this.list === null) body = div().text_size(12).text_color(t.muted).child("Loading…");
    else if (!list.length) {
      body = this.message(t, "No artifacts yet", [
        "An agent publishes a file for you to review with: herdr-artifact publish <file> --title \"Name\" -m \"what it is\"",
        "A page on a dev server: herdr-artifact publish --url http://localhost:5173/page. The agent's manual: herdr-artifact --skill"]);
    } else if (!rows.length) body = div().text_size(12).text_color(t.muted).child("Nothing here. Try All.");
    else body = v_flex().gap(8).children(rows.map(row));
    const narrow = this.size.width < 500;
    const pad = narrow ? 12 : 24;
    return v_flex().size_full()
      .child(v_flex().flex_none().px(pad).pt(narrow ? 12 : 22).pb(narrow ? 10 : 14).gap(10)
        .child(h_flex().items_center().gap(10)
          .child(v_flex().flex_1().min_w(0).gap(3)
            .child(div().text_size(narrow ? 15 : 20).font_semibold().child("Artifacts"))
            .child(div().text_size(12).text_color(t.muted).truncate().child(this.picked.length
              ? `${this.picked.length} selected`
              : "What your agents published for review.")))
          .when(this.picked.length > 0, (el) => el
            .child(this.button(t, "pick-clear", "Clear", (cx) => { this.picked = []; cx.notify(); }))
            .child(this.button(t, "pick-review", this.picked.length > 1 ? `Review ${this.picked.length}` : "Review live",
              (cx) => this.review(this.picked, cx), { primary: true }))))
          .when(!this.missing && (rows.length > 0 || list.length > 0), (el) => el
            .child(this.small(t, "review-browser", "Open review", (cx) => this.review(rows.length ? rows.map((r) => r.id) : list.map((r) => r.id), cx))))
        .child(h_flex().gap(6).flex_wrap().children(A.FILTERS.map(chip))))
      .children([this.banner(t)].filter(Boolean))
      .child(div().id("rows").flex_1().min_h(0).overflow_y_scrollbar()
        .child(div().px(pad).pt(4).pb(24).children([body, this.fsSection(t)].filter(Boolean))));
  }

  thread(t, c, canSend) {
    const replying = this.replyTo === c.id;
    const tag = (text, color) => div().flex_none().px(6).h(18).flex().items_center().rounded(4).border_1().border_color(color)
      .text_size(10.5).text_color(color).child(text);
    return v_flex().id(`c-${c.id}`).flex_none().p(12).gap(8).rounded(10).border_1()
      .border_color(c.open ? t.border : t.border).bg(c.open ? t.surface : t.chrome)
      .child(h_flex().gap(8).items_center()
        .child(div().flex_1().min_w(0).truncate().text_size(11.5).text_color(t.muted).child(c.anchor))
        .child(tag(c.sent ? "Sent to agent" : "Not sent", c.sent ? t.done : t.dim))
        .child(tag(c.state, c.open ? t.accent : t.idle)))
      .child(div().text_size(11.5).text_color(t.dim).child(`${c.author} · v${c.version} · ${c.when}`))
      .child(div().text_size(13).child(c.body))
      .children(c.replies.map((r, i) => v_flex().id(`r-${c.id}-${i}`).gap(2).pl(10).ml(2).border_l_2().border_color(t.border)
        .child(div().text_size(11.5).text_color(t.muted).child(`${r.author} · ${r.when}`))
        .child(div().text_size(12.5).child(r.body))))
      .when(replying, (el) => el.child(v_flex().gap(6).p(8).rounded(8).border_1().border_color(t.input).bg(t.background)
        .child(Textarea.new(this.reply).w_full().text_size(13).text_color(t.foreground))
        .child(h_flex().gap(6).justify_end()
          .child(this.button(t, `reply-cancel-${c.id}`, "Cancel", (cx) => { this.replyTo = null; cx.notify(); }))
          .child(this.button(t, `reply-save-${c.id}`, "Save reply", (cx) => this.saveReply(cx), { primary: true })))))
      .child(h_flex().gap(6)
        .when(!replying, (el) => el.child(this.small(t, `reply-${c.id}`, "Reply", (cx) => {
          this.replyTo = c.id; this.reply.set_value(""); this.reply.focus(); cx.notify();
        })))
        .child(c.open
          ? this.small(t, `resolve-${c.id}`, "Resolve", (cx) => this.act(cx, "Resolving", () => A.cli(A.commands.resolve(c.id)).then(() => null)))
          : this.small(t, `reopen-${c.id}`, "Reopen", (cx) => this.act(cx, "Reopening", () => A.cli(A.commands.reopen(c.id)).then(() => null))))
        .when(c.open && !c.sent && canSend, (el) => el.child(this.small(t, `send-${c.id}`, "Send to agent",
          (cx) => this.act(cx, "Sending", () => A.cli(A.commands.send(c.id)).then(() => null), "Sent to the agent.")))));
  }

  versions(t, v) {
    return v_flex().gap(8)
      .child(div().text_size(12).font_semibold().text_color(t.muted).child(`Versions (${v.versions.length})`))
      .children(v.versions.map((x) => v_flex().id(`v-${x.n}`).flex_none().gap(2).p(9).rounded(8).border_1().border_color(t.border)
        .child(h_flex().gap(6)
          .child(div().text_size(12).font_semibold().child(`v${x.n}`))
          .child(div().flex_1().text_size(11).text_color(t.dim).child(x.when))
          .when(x.resolves > 0, (el) => el.child(div().text_size(11).text_color(t.idle).child(`resolved ${x.resolves}`))))
        .child(div().text_size(12).text_color(x.note ? t.foreground : t.dim).child(x.note || "No note"))));
  }

  artifact(t) {
    const v = A.artifactView(this.cur, this.demo ? Demo.agents() : agents());
    const wide = this.size.width >= 760;
    const narrow = this.size.width < 500;
    const composer = v_flex().flex_none().p(narrow ? 10 : 12).gap(8).border_t_1().border_color(t.border).bg(t.chrome)
      .child(v_flex().p(9).gap(8).rounded(10).border_1().border_color(t.input).bg(t.background)
        .child(Textarea.new(this.draft).w_full().text_size(13).text_color(t.foreground))
        .child(h_flex().gap(6).items_center()
          .child(div().flex_1().text_size(11).text_color(t.dim)
            .child(v.canSend ? `Sends to ${v.publisher}` : "Published by a person: nobody to send to"))
          .child(this.button(t, "save-note", "Save note", (cx) => this.saveComment(cx, false)))
          .child(this.button(t, "save-send", "Save and send", (cx) => this.saveComment(cx, true), { primary: true, disabled: !v.canSend }))));
    const threads = v_flex().gap(10)
      .child(div().text_size(12).font_semibold().text_color(t.muted)
        .child(`Comments: ${v.openCount} open${v.threads.length > v.openCount ? `, ${v.threads.length - v.openCount} resolved` : ""}`))
      .when(!v.threads.length, (el) => el.child(div().text_size(12).text_color(t.dim)
        .child("No comments yet. Write one below, or use Review live to pin one on the page.")))
      .children(v.threads.map((c) => this.thread(t, c, v.canSend)));
    const actions = narrow
      ? h_flex().flex_none().px(14).pb(10).gap(6)
        .child(this.button(t, "review-live", "Review live", (cx) => this.review([v.id], cx), { primary: true }))
        .child(this.button(t, "request-changes", "Request changes",
          (cx) => this.act(cx, "Saving", () => A.cli(A.commands.status(v.id, "changes_requested")).then(() => null))))
        .child(this.button(t, "approve", "Approve",
          (cx) => this.act(cx, "Saving", () => A.cli(A.commands.status(v.id, "approved")).then(() => null))))
      : null;
    return v_flex().size_full()
      .child(v_flex().flex_none().gap(0).border_b_1().border_color(t.border).bg(t.chrome)
        .child(h_flex().flex_none().h(narrow ? 46 : 56).px(14).gap(10).items_center()
          .child(this.button(t, "back", narrow ? "‹" : "‹ Artifacts", (cx) => this.back(cx)))
          .child(v_flex().flex_1().min_w(0).gap(2)
            .child(h_flex().gap(8).items_center()
              .child(div().min_w(0).truncate().text_size(14).font_semibold().child(v.title))
              .child(this.pill(t, v.status, v.statusLabel)))
            .child(div().truncate().text_size(11).text_color(t.dim).child(`${v.publisher} · ${v.source}`)))
          .when(!narrow, (el) => el
            .child(this.button(t, "review-live", "Review live", (cx) => this.review([v.id], cx), { primary: true }))
            .child(this.button(t, "request-changes", "Request changes",
              (cx) => this.act(cx, "Saving", () => A.cli(A.commands.status(v.id, "changes_requested")).then(() => null))))
            .child(this.button(t, "approve", "Approve",
              (cx) => this.act(cx, "Saving", () => A.cli(A.commands.status(v.id, "approved")).then(() => null))))))
        .when(Boolean(actions), (el) => el.child(actions)))
      .when(Boolean(v.latest), (el) => el.child(h_flex().flex_none().px(16).py(8).gap(8).border_b_1().border_color(t.border).text_size(12)
        .child(div().flex_none().font_semibold().child(`v${v.latest.n}`))
        .child(div().flex_none().text_color(t.dim).child(v.latest.when))
        .child(div().flex_1().min_w(0).truncate().text_color(v.latest.note ? t.muted : t.dim).child(v.latest.note || "No note"))))
      .children([this.banner(t)].filter(Boolean))
      .child(h_flex().flex_1().min_h(0)
        .child(v_flex().flex_1().min_w(0).h_full()
          .child(div().id("threads").flex_1().min_h(0).overflow_y_scrollbar()
            .child(v_flex().p(16).gap(16).when(!wide, (el) => el.child(this.versions(t, v))).child(threads)))
          .child(composer))
        .when(wide, (el) => el.child(div().id("versions").w(VERSIONS).flex_none().h_full().border_l_1().border_color(t.border)
          .bg(t.chrome).overflow_y_scrollbar().child(div().p(14).child(this.versions(t, v))))));
  }

  render() {
    const t = theme();
    return div().id("artifacts-root").size_full().bg(t.surface).text_color(t.foreground).text_size(13)
      .on_size_change((size, cx) => { this.size = size; cx.notify(); })
      .child(this.fsView ? this.fsArtifact(t) : this.cur ? this.artifact(t) : this.library(t));
  }
}
