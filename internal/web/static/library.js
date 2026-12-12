// A bot's library (web/documents.go, web/library.go): documents added one at
// a time or in bulk (a queue that reads them one after another), a report
// card on how well each one's text came out, and a page viewer that shows a
// page beside the text read from it.

import { fail, h, rpc, state } from "./app.js";
import { docExt, sizeText } from "./chat.js";
import { confirmInline } from "./dialogs.js";
import { DOC_EXTS, READER_EXTS } from "./media.js";

const MAX_FILE = 20 * 1024 * 1024;
const MAX_QUEUE = 500;
const AT_ONCE = 2; // files read at the same time
const GRADES = { good: "Good", fair: "Fair", poor: "Poor" };

// readNote: how a document was read, when it wasn't just its own text.
export function readNote(r) {
  const how = { docling: "Read by Docling", tika: "Read by Tika", vision: "Read by a vision model", "text+vision": "Pages without text read by a vision model", text: "" }[r.method] ?? `Read by ${r.method}`;
  const empty = r.empty ? (r.empty === 1 ? "1 page had no text" : `${r.empty} pages had no text`) : "";
  const parts = [how, empty, r.notes?.length ? "⚠ see notes" : ""].filter(Boolean); // separate, so each can be translated
  return parts.flatMap((p, i) => [i ? " · " : "", h("span", {}, p), p === how && r.reader ? h("span", { translate: "no" }, ` (${r.reader})`) : ""]).filter(Boolean);
}

export function gradeBadge(q) {
  if (!q) return null;
  return h("span", { class: `grade grade-${q.grade}`, title: (q.issues || []).join("\n") || "No problems found" },
    h("span", {}, GRADES[q.grade] || q.grade), h("span", { translate: "no" }, String(q.score)));
}

const extOf = (name) => (name.split(".").pop() || "").toLowerCase();
const pageWord = (d) => d.kind === "pptx" ? "slide" : d.kind === "xlsx" ? "sheet" : "page";

// libraryFields: a bot's reference documents, in its editor (saved at once,
// not with the bot).
export function libraryFields(b, isNew) {
  const el = h("div", { class: "stack lib-section" }, h("p", { class: "section-label" }, "Reference documents"));
  if (isNew) {
    el.append(h("p", { class: "subtle" }, "Save the bot first, then add manuals, policies or notes here for it to answer from."));
    return el;
  }
  const exts = state.docreaders ? [...DOC_EXTS, ...READER_EXTS] : DOC_EXTS; // scans and pictures, when a reader can read them
  const accept = exts.map((e) => "." + e).join(",");
  let docs = [];
  const list = h("div", { class: "stack-tight" }, h("p", { class: "subtle" }, "Loading…"));
  const picker = h("input", { type: "file", multiple: true, hidden: true, accept });
  const folder = h("input", { type: "file", multiple: true, hidden: true, webkitdirectory: true });
  const add = h("button", { type: "button", class: "btn btn-quiet" }, "Add documents");
  const addFolder = h("button", { type: "button", class: "btn btn-quiet" }, "Add a folder");
  const report = h("button", { type: "button", class: "btn btn-quiet", hidden: true }, "Report card");
  const fromShare = h("button", { type: "button", class: "btn btn-quiet", hidden: !(state.shares || []).length }, "From a network share");
  fromShare.addEventListener("click", () => import("./netshares.js").then((m) => m.importFromShare({ to: "library", bot: b.name, onDone: () => load() })).catch(fail));
  const queueEl = h("div", { class: "lib-queue", hidden: true });
  const status = h("p", { class: "subtle", role: "status" });
  add.addEventListener("click", () => picker.click());
  addFolder.addEventListener("click", () => folder.click());
  report.addEventListener("click", () => showReportCard(b, () => load()).catch(fail));

  const show = (list_) => {
    docs = list_;
    report.hidden = !docs.length;
    list.replaceChildren(...(docs.length ? docs.map((d) => h("div", { class: "lib-row" },
      h("a", { class: "doc-chip", href: `/ui/library/${encodeURIComponent(b.name)}/${d.id}?name=${encodeURIComponent(d.name)}`, download: d.name },
        h("span", { class: "doc-ext" }, docExt(d.name)), h("span", { class: "doc-meta" }, h("span", { class: "doc-name" }, d.name),
          h("span", { class: "subtle" }, sizeText(d.bytes) + (d.pages ? ` · ${d.pages} ${pageWord(d)}s` : "")),
          d.read ? h("span", { class: "subtle doc-read", title: (d.read.notes || []).join("\n") }, ...readNote(d.read)) : null)),
      h("span", { class: "row lib-actions" }, gradeBadge(d.quality),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => showPageViewer(b, d).catch(fail) }, "View"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
          if (!confirmInline(e.currentTarget, "Remove?")) return;
          try { show((await rpc("removeLibraryDoc", { bot: b.name, id: d.id })).library || []); } catch (err) { fail(err); }
        } }, "Remove")))) : [h("p", { class: "subtle" }, "None yet.")]));
  };
  const load = () => rpc("libraryReport", { bot: b.name }).then((r) => show(r.library || []))
    .catch(() => list.replaceChildren(h("p", { class: "subtle" }, "Couldn't load the library.")));

  // The queue: each file is sent on its own, a couple at a time, so a big
  // batch neither times out nor stops at the first problem.
  let running = null;
  const enqueue = (files) => {
    files = files.slice(0, MAX_QUEUE);
    if (!files.length) return;
    if (running) { running.more(files); return; }
    const rows = [];
    const counts = { added: 0, problems: 0, skipped: 0 };
    const bar = h("progress", { max: 1, value: 0 });
    const summary = h("span", { class: "subtle" });
    const cancel = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Stop");
    const rowsEl = h("ol", { class: "lib-queue-rows" });
    let stopped = false;
    const ctl = new AbortController();
    cancel.addEventListener("click", () => { stopped = true; ctl.abort(); });
    queueEl.replaceChildren(h("div", { class: "row" }, bar, summary, h("span", { class: "spacer" }), cancel), rowsEl);
    queueEl.hidden = false;
    add.disabled = addFolder.disabled = true;
    const update = () => {
      const done = counts.added + counts.problems + counts.skipped;
      bar.max = rows.length; bar.value = done;
      summary.textContent = `${done} of ${rows.length}`;
    };
    const push = (list_) => {
      for (const f of list_) {
        const state_ = h("span", { class: "subtle" }, "Waiting");
        const row = { f, state: state_, el: h("li", {}, h("span", { class: "lib-q-name" }, f.webkitRelativePath || f.name), state_) };
        if (!exts.includes(extOf(f.name))) { row.skip = "Skipped: not a document this server reads"; }
        else if (f.size > MAX_FILE) { row.skip = "Skipped: over 20 MB"; }
        if (row.skip) { state_.textContent = row.skip; counts.skipped++; row.el.classList.add("q-skip"); }
        rows.push(row); rowsEl.append(row.el);
      }
      update();
    };
    push(files);
    let next = 0;
    const one = async (row) => {
      row.state.textContent = "Reading…";
      row.el.classList.add("q-busy");
      const form = new FormData();
      form.append("bot", b.name);
      form.append("files", row.f, row.f.name);
      try {
        const r = await fetch("/ui/library/upload", { method: "POST", headers: { "X-Lounge": "1" }, body: form, signal: ctl.signal });
        const data = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(data.error || `error ${r.status}`);
        const d = data.added?.[0];
        if (d) {
          counts.added++;
          row.state.replaceChildren(h("span", {}, "Added"), d.quality ? " · " : "", gradeBadge(d.quality) || "");
          if (d.quality?.issues?.length) row.state.append(h("span", { class: "subtle" }, " · " + d.quality.issues[0]));
          row.el.classList.add("q-ok");
        } else {
          counts.problems++;
          row.state.textContent = (data.problems || ["Couldn't add it"]).join(" ");
          row.el.classList.add("q-bad");
        }
      } catch (err) {
        counts.problems++;
        row.state.textContent = stopped ? "Stopped" : "Couldn't add it: " + err.message;
        row.el.classList.add("q-bad");
      }
      row.el.classList.remove("q-busy");
      update();
    };
    const worker = async () => {
      while (!stopped) {
        while (next < rows.length && rows[next].skip) next++;
        if (next >= rows.length) return;
        await one(rows[next++]);
      }
    };
    running = { more: push };
    Promise.all(Array.from({ length: AT_ONCE }, worker)).then(async () => {
      for (const r of rows.slice(next)) if (!r.skip && r.state.textContent === "Waiting") { r.state.textContent = "Not sent"; counts.skipped++; }
      running = null;
      add.disabled = addFolder.disabled = false;
      cancel.remove();
      update();
      status.textContent = [`Added ${counts.added}.`, counts.problems ? `${counts.problems} couldn't be added.` : "", counts.skipped ? `${counts.skipped} skipped.` : ""].filter(Boolean).join(" ");
      await load();
    });
  };
  picker.addEventListener("change", () => { const f = [...picker.files]; picker.value = ""; enqueue(f); });
  folder.addEventListener("change", () => { const f = [...folder.files]; folder.value = ""; enqueue(f); });

  // Dropping files or folders on the section.
  el.addEventListener("dragover", (e) => { if ([...e.dataTransfer.types].includes("Files")) { e.preventDefault(); el.classList.add("drop-here"); } });
  el.addEventListener("dragleave", (e) => { if (!el.contains(e.relatedTarget)) el.classList.remove("drop-here"); });
  el.addEventListener("drop", async (e) => {
    e.preventDefault(); e.stopPropagation();
    el.classList.remove("drop-here");
    enqueue(await droppedFiles(e.dataTransfer));
  });

  load();
  el.append(h("p", { class: "subtle" }, h("span", {}, "Manuals, policies, price lists, notes: PDF, Word, Excel, PowerPoint, OpenDocument, e-books, emails, web pages or text, up to 100."),
    state.docreaders ? h("span", {}, " ", h("span", {}, "Scans, pictures of pages and old Office files are read by the server's document readers.")) : null,
    " ", h("span", {}, "On each turn the bot reads the passages that best match the question and says which document they came from. Everyone who can talk to the bot can get answers from them.")),
    h("p", { class: "subtle" }, "Add many at once: choose several files, a folder, or drop them here. Each is read in turn and checked: the report card says how well its text came out."),
    list, h("div", { class: "row" }, add, addFolder, fromShare, report, picker, folder), queueEl, status);
  return el;
}

// droppedFiles: the files dropped, with folders opened (up to MAX_QUEUE).
async function droppedFiles(dt) {
  const entries = [...dt.items].map((i) => i.webkitGetAsEntry?.()).filter(Boolean);
  if (!entries.length) return [...dt.files];
  const out = [];
  const walk = async (entry, depth) => {
    if (out.length >= MAX_QUEUE || depth > 8) return;
    if (entry.isFile) {
      out.push(await new Promise((ok, no) => entry.file(ok, no)).catch(() => null));
    } else if (entry.isDirectory) {
      const reader = entry.createReader();
      for (;;) {
        const batch = await new Promise((ok) => reader.readEntries(ok, () => ok([])));
        if (!batch.length) break;
        for (const x of batch) await walk(x, depth + 1);
      }
    }
  };
  for (const e of entries) await walk(e, 0);
  return out.filter(Boolean);
}

// overlay: a window over the bot's editor (which stays open beneath), in
// the same frame as every other window (a sheet).
export function overlay(title, cls) {
  const body = h("section", { class: "sect-panel stack lib-ov-body" });
  const foot = h("footer", { class: "dialog-actions" });
  const root = h("dialog", { class: "dialog sheet lib-overlay " + cls, "aria-label": title },
    h("div", { class: "dialog-inner" },
      h("header", { class: "dialog-head" }, h("h2", {}, title),
        h("button", { type: "button", class: "icon-btn", "aria-label": "Close", onclick: () => root.close() }, "×")),
      h("div", { class: "dialog-body" }, h("div", { class: "sectioned single" }, h("div", { class: "sect-pane" }, body))),
      foot));
  root.addEventListener("close", () => root.remove());
  document.body.append(root);
  root.showModal();
  return { root, body, foot };
}

// showReportCard: every document, how it was read and how well its text
// came out, worst first.
export async function showReportCard(b, changed) {
  const r = await rpc("libraryReport", { bot: b.name });
  let docs = r.library || [];
  const { root, body, foot } = overlay("Report card", "lib-report");
  const order = { poor: 0, fair: 1, good: 2 };
  const render = () => {
    const n = { good: 0, fair: 0, poor: 0 };
    docs.forEach((d) => { if (d.quality) n[d.quality.grade]++; });
    const sorted = [...docs].sort((a, b_) => (order[a.quality?.grade] ?? 3) - (order[b_.quality?.grade] ?? 3) || (a.quality?.score ?? 0) - (b_.quality?.score ?? 0));
    body.replaceChildren(
      h("p", { class: "subtle" }, "A check of the text read from each document: pages without text, garbled words, stray characters, words run together. Poor ones are worth a look: click View to see a page beside its text."),
      h("div", { class: "row report-tally" }, ...["good", "fair", "poor"].map((g) => h("span", { class: `grade grade-${g}` }, h("span", {}, GRADES[g]), h("span", { translate: "no" }, String(n[g]))))),
      h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
        h("thead", {}, h("tr", {}, ...["Document", "Pages", "Read by", "Grade", "What to check", ""].map((t) => h("th", {}, t)))),
        h("tbody", {}, sorted.map((d) => h("tr", {},
          h("td", { class: "doc-name", translate: "no" }, d.name),
          h("td", {}, d.pages ? String(d.pages) : "–"),
          h("td", {}, d.read?.reader ? h("span", { translate: "no" }, d.read.reader) : "The Lounge"),
          h("td", {}, gradeBadge(d.quality) || "–"),
          h("td", { class: "subtle" }, ...(d.quality?.issues?.length ? d.quality.issues.map((i) => h("div", {}, i)) : [h("span", {}, "Nothing")])),
          h("td", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => showPageViewer(b, d).catch(fail) }, "View"),
            state.doclab ? h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Compare ways of reading it in the document lab", onclick: () => {
              root.close();
              import("./doclab.js").then((m) => m.compareLibraryDoc(b.name, d.id)).catch(fail);
            } }, "Compare") : null,
            r.readers ? h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
              const btn = e.currentTarget; btn.disabled = true; btn.textContent = "Reading…";
              try { const x = await rpc("rereadLibraryDoc", { bot: b.name, id: d.id }); docs = x.library || docs; render(); changed?.(); }
              catch (err) { fail(err); btn.disabled = false; btn.textContent = "Read again"; }
            } }, "Read again") : null)))))));
  };
  render();
  const csv = h("button", { type: "button", class: "btn btn-quiet" }, "Download as CSV");
  csv.addEventListener("click", () => {
    const q = (v) => `"${String(v ?? "").replaceAll('"', '""')}"`.replace(/^"([=+\-@])/, "\"'$1"); // no formulas in a spreadsheet
    const lines = [["document", "kind", "pages", "characters", "read_by", "method", "grade", "score", "words", "word_like", "everyday_words", "odd_characters", "empty_pages", "tables", "issues"].join(",")];
    for (const d of docs) {
      const x = d.quality || {};
      lines.push([d.name, d.kind, d.pages || "", d.chars, d.read?.reader || "lounge", d.read?.method || "text", x.grade, x.score, x.words, x.word_like, x.common, x.odd, (x.empty_pages || []).join(" "), x.tables || 0, (x.issues || []).join("; ")].map(q).join(","));
    }
    const a = h("a", { href: URL.createObjectURL(new Blob([lines.join("\r\n") + "\r\n"], { type: "text/csv" })), download: `${b.name}-report-card.csv` });
    document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
  });
  foot.append(csv, h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
}

// showPageViewer: a page's picture beside the text read from it.
export async function showPageViewer(b, d, start = 1) {
  const { root, body, foot } = overlay(d.name, "lib-pages");
  root.querySelector("h2").setAttribute("translate", "no");
  const pic = h("div", { class: "page-pic" });
  const text = h("pre", { class: "page-text", tabindex: 0, "aria-label": "Text read from this page" });
  const where = h("input", { type: "number", min: 1, value: start, "aria-label": "Page", class: "page-num" });
  const of = h("span", { class: "subtle" });
  const prev = h("button", { type: "button", class: "btn btn-quiet", "aria-label": "Previous page" }, "‹");
  const next = h("button", { type: "button", class: "btn btn-quiet", "aria-label": "Next page" }, "›");
  const issues = d.quality?.issues?.length ? h("p", { class: "notice warn" }, d.quality.issues.join(" · ")) : null;
  body.append(h("div", { class: "row" }, gradeBadge(d.quality), d.read ? h("span", { class: "subtle" }, ...readNote(d.read)) : null), issues,
    h("div", { class: "page-pair" }, pic, text));
  foot.append(prev, where, of, next, h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
  let page = start, pages = d.pages || 1, seq = 0;
  const go = async (n) => {
    n = Math.max(1, Math.min(n, pages));
    const mine = ++seq;
    page = n; where.value = n;
    text.textContent = "Loading…";
    try {
      const r = await rpc("libraryPage", { bot: b.name, id: d.id, page: n });
      if (mine !== seq) return;
      pages = r.pages; where.max = pages;
      of.textContent = `of ${pages}`;
      prev.disabled = n <= 1; next.disabled = n >= pages;
      text.textContent = r.text || "";
      text.classList.toggle("empty", !r.text);
      if (!r.text) text.textContent = "No text was read from this page.";
      if (r.picture) {
        const img = h("img", { alt: `Page ${n}`, src: `/ui/library/${encodeURIComponent(b.name)}/${d.id}/page/${n}` });
        img.addEventListener("error", () => pic.replaceChildren(h("p", { class: "subtle" }, "Couldn't draw this page.")));
        pic.replaceChildren(img);
      } else {
        pic.replaceChildren(h("p", { class: "subtle" }, ["pdf", "png", "jpg", "webp"].includes(d.kind)
          ? "This server can't draw PDF pages (pdftoppm isn't installed)." : "There's no picture for this kind of document: only its text."));
      }
    } catch (err) { if (mine === seq) text.textContent = err.message; }
  };
  prev.addEventListener("click", () => go(page - 1));
  next.addEventListener("click", () => go(page + 1));
  where.addEventListener("change", () => go(Number(where.value) || 1));
  root.addEventListener("keydown", (e) => {
    if (e.target === where) return;
    if (e.key === "ArrowRight" || e.key === "PageDown") { e.preventDefault(); go(page + 1); }
    if (e.key === "ArrowLeft" || e.key === "PageUp") { e.preventDefault(); go(page - 1); }
  });
  await go(start);
}
