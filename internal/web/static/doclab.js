// The document lab (web/doclab.go): test files, comparisons of ways of
// reading a document, questions to test them with, and using the best one.

import { az, fail, h, rpc, state, toast } from "./app.js";
import { docExt, sizeText } from "./chat.js";
import { confirmInline } from "./dialogs.js";
import { gradeBadge, overlay } from "./library.js";

const STATUS = { waiting: "Waiting", reading: "Reading…", done: "Done", failed: "Failed" };
const canManage = (b) => state.me?.is_admin || (b.owner && b.owner === state.me?.id);

// botSelect: the bots I can use, cloud ones marked.
function botSelect(label, chosen, filter = () => true) {
  const sel = h("select", { "aria-label": label }, az([...state.bots.values()].filter(filter), (b) => b.name).map((b) =>
    h("option", { value: b.name, selected: b.name === chosen }, b.name)));
  return sel;
}

// ---------------------------------------------------------------- home

export async function showDocLab() {
  const { root, body, foot } = overlay("Document lab", "doclab");
  const docsEl = h("div", { class: "stack-tight" });
  const cmpEl = h("div", { class: "stack-tight" });
  const status = h("p", { class: "subtle", role: "status" });
  const picker = h("input", { type: "file", multiple: true, hidden: true });
  const add = h("button", { type: "button", class: "btn btn-quiet" }, "Add test files");
  add.addEventListener("click", () => picker.click());
  const fromShare = h("button", { type: "button", class: "btn btn-quiet", hidden: !(state.shares || []).length }, "From a network share");
  fromShare.addEventListener("click", () => import("./netshares.js").then((m) => m.importFromShare({ to: "lab", onDone: async () => render(await rpc("labOverview")) })).catch(fail));
  const render = (ov) => {
    docsEl.replaceChildren(...(ov.docs.length ? ov.docs.map((d) => h("div", { class: "lib-row" },
      h("span", { class: "doc-chip" }, h("span", { class: "doc-ext" }, docExt(d.name)), h("span", { class: "doc-meta" },
        h("span", { class: "doc-name", translate: "no" }, d.name), h("span", { class: "subtle" }, sizeText(d.bytes) + (d.pages ? ` · ${d.pages} pages` : "")))),
      h("span", { class: "row lib-actions" },
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => compare({ doc: d.id }) }, "Compare"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
          if (!confirmInline(e.currentTarget, "Delete?")) return;
          try { render(await rpc("deleteLabDoc", { id: d.id })); } catch (err) { fail(err); }
        } }, "Delete")))) : [h("p", { class: "subtle" }, "No test files yet.")]));
    cmpEl.replaceChildren(...(ov.comparisons.length ? ov.comparisons.map((c) => h("div", { class: "lib-row" },
      h("button", { type: "button", class: "doc-chip", onclick: () => { root.close(); showComparison(c.id).catch(fail); } },
        h("span", { class: "doc-ext" }, docExt(c.name)), h("span", { class: "doc-meta" },
          h("span", { class: "doc-name", translate: "no" }, c.name),
          h("span", { class: "subtle" }, c.source.bot ? h("span", {}, h("span", {}, "In a bot's library:"), " ", h("span", { translate: "no" }, c.source.bot)) : "Test file"),
          h("span", { class: "subtle" }, cmpSummary(c)))),
      h("span", { class: "row lib-actions" },
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
          if (!confirmInline(e.currentTarget, "Delete?")) return;
          try { await rpc("deleteComparison", { id: c.id }); render(await rpc("labOverview")); } catch (err) { fail(err); }
        } }, "Delete")))) : [h("p", { class: "subtle" }, "No comparisons yet: press Compare next to a test file, or in a bot's report card.")]));
  };
  const compare = async (src) => {
    try {
      const r = await rpc("startComparison", src);
      root.close();
      showComparison(r.comparison.id).catch(fail);
    } catch (err) { fail(err); }
  };
  picker.addEventListener("change", async () => {
    const files = [...picker.files];
    picker.value = "";
    add.disabled = true;
    let added = 0;
    const problems = [];
    for (const f of files) { // one at a time
      status.textContent = `Adding ${f.name}…`;
      const form = new FormData();
      form.append("files", f, f.name);
      try {
        const r = await fetch("/ui/lab/upload", { method: "POST", headers: { "X-Lounge": "1" }, body: form });
        const data = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(data.error || `error ${r.status}`);
        added += data.added?.length || 0;
        problems.push(...(data.problems || []));
      } catch (err) { problems.push(`${f.name}: ${err.message}`); }
    }
    add.disabled = false;
    status.textContent = [`Added ${added}.`, ...problems].join(" ");
    render(await rpc("labOverview"));
  });
  body.append(
    h("p", { class: "subtle" }, "Compare how a document reads with the Lounge's own reader and with each document reader the server has, page by page, then test which text answers questions best, and use it in a bot's library. Only you see your lab; it's kept 60 days."),
    h("p", { class: "section-label" }, "Test files"),
    h("p", { class: "subtle" }, "Files to try out, kept here only: they don't go into any bot's library unless you choose."),
    docsEl, h("div", { class: "row" }, add, fromShare, picker), status,
    h("p", { class: "section-label" }, "Comparisons"), cmpEl);
  foot.append(h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
  render(await rpc("labOverview"));
}

function cmpSummary(c) {
  if (c.status === "reading" || c.status === "asking") return c.progress || STATUS.reading;
  const done = c.methods.filter((m) => m.quality);
  if (!done.length) return "Nothing read";
  const best = done.reduce((a, b) => (b.quality.score > a.quality.score ? b : a));
  return `Best text: ${best.label} (${best.quality.score})`;
}

// startCompare: from a library's report card.
export async function compareLibraryDoc(bot, doc) {
  const r = await rpc("startComparison", { bot, doc });
  await showComparison(r.comparison.id);
}

// ---------------------------------------------------------------- a comparison

export async function showComparison(id) {
  let c = (await rpc("getComparison", { id })).comparison;
  const { root, body, foot } = overlay(c.name, "doclab-cmp");
  root.querySelector("h2").setAttribute("translate", "no");
  const progress = h("p", { class: "subtle", role: "status" });
  const scores = h("div", { class: "table-wrap" });
  const pair = h("div", { class: "stack-tight" });
  const qs = h("div", { class: "stack-tight" });
  const results = h("div", { class: "stack-tight" });
  let timer = null;
  const busy = () => c.status === "reading" || c.status === "asking";
  const poll = () => {
    clearTimeout(timer);
    if (!busy() || !root.open) return;
    timer = setTimeout(async () => {
      try { c = (await rpc("getComparison", { id })).comparison; draw(); } catch { /* try again */ }
      poll();
    }, 1500);
  };
  root.addEventListener("close", () => clearTimeout(timer));

  // Scores per method.
  const drawScores = () => {
    const bots = [...state.bots.values()].filter(canManage);
    scores.replaceChildren(h("table", { class: "report-table lab-scores" },
      h("thead", {}, h("tr", {}, ...["Method", "Status", "Grade", "Pages", "Characters", "Seconds", "Correct", ""].map((t) => h("th", {}, t)))),
      h("tbody", {}, c.methods.map((m) => h("tr", { class: c.applied === m.key ? "applied" : "" },
        h("td", { class: "lab-method" }, m.kind === "docling" || m.kind === "tika" || m.kind === "vision" ? h("span", { translate: "no" }, m.label) : h("span", {}, m.label),
          m.notes?.length ? h("div", { class: "subtle" }, m.notes.join("; ")) : null),
        h("td", {}, h("span", {}, STATUS[m.status] || m.status), m.error ? h("div", { class: "subtle" }, m.error) : null),
        h("td", {}, gradeBadge(m.quality) || "–", m.quality?.issues?.length ? h("div", { class: "subtle" }, m.quality.issues.join("; ")) : null),
        h("td", {}, m.pages ? String(m.pages) : "–"),
        h("td", {}, m.chars ? m.chars.toLocaleString() : "–"),
        h("td", {}, m.seconds ? m.seconds.toFixed(1) : "–"),
        h("td", {}, m.asked ? `${m.correct} / ${m.asked}` : "–"),
        h("td", {}, m.status !== "done" ? null : c.applied === m.key ? h("span", { class: "subtle" }, "In use") : useButton(m, bots)))))));
  };
  const useButton = (m, bots) => {
    if (c.source.bot) {
      return h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Replace the document's text in the bot's library with this one", onclick: async (e) => {
        if (!confirmInline(e.currentTarget, "Replace its text?")) return;
        try { await rpc("useLabMethod", { id, method: m.key }); toast("The library document uses this text now."); c = (await rpc("getComparison", { id })).comparison; draw(); }
        catch (err) { fail(err); }
      } }, "Use this");
    }
    if (!bots.length) return null;
    const sel = botSelect("Bot", "", canManage);
    return h("span", { class: "row lab-use" }, sel, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => {
      try { const r = await rpc("useLabMethod", { id, method: m.key, bot: sel.value }); toast(`Added to ${r.bot}'s library with this text.`); c = (await rpc("getComparison", { id })).comparison; draw(); }
      catch (err) { fail(err); }
    } }, "Add to library"));
  };

  // Side by side, page by page.
  const done = () => c.methods.filter((m) => m.status === "done");
  const selA = h("select", { "aria-label": "Left text" });
  const selB = h("select", { "aria-label": "Right text" });
  const showPic = h("input", { type: "checkbox", checked: true });
  const where = h("input", { type: "number", min: 1, value: 1, class: "page-num", "aria-label": "Page" });
  const of = h("span", { class: "subtle" });
  const cols = h("div", { class: "lab-cols" });
  let page = 1, pages = c.pages || 1, seq = 0;
  const picked = { a: false, b: false }; // chosen by the person: kept
  selA.addEventListener("change", () => { picked.a = true; });
  selB.addEventListener("change", () => { picked.b = true; });
  const fillSelects = () => {
    const opts = (sel, pick, mine) => {
      const keep = sel.value;
      sel.replaceChildren(...az(done(), (m) => m.label).map((m) => h("option", { value: m.key }, m.label)));
      sel.value = mine && done().some((m) => m.key === keep) ? keep : pick;
    };
    const d = done();
    opts(selA, d.find((m) => m.key === "lounge")?.key || d[0]?.key || "", picked.a);
    opts(selB, (d.find((m) => m.key !== selA.value && m.key !== "auto") || d.find((m) => m.key !== selA.value) || d[0])?.key || "", picked.b);
  };
  const goPage = async (n) => {
    n = Math.max(1, Math.min(n, pages));
    page = n; where.value = n;
    const mine = ++seq;
    if (!done().length) { cols.replaceChildren(h("p", { class: "subtle" }, "Nothing to show yet.")); return; }
    try {
      const r = await rpc("labPage", { id, page: n });
      if (mine !== seq) return;
      pages = r.pages; where.max = pages; of.textContent = `of ${pages}`;
      const a = r.texts[selA.value] ?? "", b = r.texts[selB.value] ?? "";
      const [da, db] = wordDiff(a, b);
      const textCol = (label, nodes, empty) => h("div", { class: "lab-col" }, h("p", { class: "section-label" }, label),
        h("pre", { class: "page-text" + (empty ? " empty" : "") }, ...(empty ? ["No text on this page."] : nodes)));
      const label = (key) => c.methods.find((m) => m.key === key)?.label || key;
      cols.replaceChildren(
        showPic.checked && ["pdf", "png", "jpg", "webp"].includes(c.kind) ? h("div", { class: "lab-col" }, h("p", { class: "section-label" }, "The page"),
          h("div", { class: "page-pic" }, h("img", { alt: `Page ${n}`, src: `/ui/lab/${id}/page/${n}` }))) : null,
        textCol(label(selA.value), da, !a), textCol(label(selB.value), db, !b));
      cols.dataset.n = cols.children.length;
    } catch (err) { if (mine === seq) cols.replaceChildren(h("p", { class: "subtle" }, err.message)); }
  };
  for (const el of [selA, selB, showPic]) el.addEventListener("change", () => goPage(page));
  where.addEventListener("change", () => goPage(Number(where.value) || 1));
  pair.append(h("div", { class: "row lab-pair-bar" }, selA, h("span", { class: "subtle" }, "beside"), selB,
    h("label", { class: "pick-check" }, showPic, h("span", {}, "Show the page")), h("span", { class: "spacer" }),
    h("button", { type: "button", class: "btn btn-quiet", "aria-label": "Previous page", onclick: () => goPage(page - 1) }, "‹"), where, of,
    h("button", { type: "button", class: "btn btn-quiet", "aria-label": "Next page", onclick: () => goPage(page + 1) }, "›")),
  h("p", { class: "subtle" }, h("mark", { class: "diff-del" }, "Only on the left"), " ", h("mark", { class: "diff-ins" }, "Only on the right")),
  cols);

  // Questions.
  let rows = [];
  const draftBot = botSelect("Bot that drafts", "");
  const draftN = h("input", { type: "number", min: 1, max: 10, value: 6, class: "page-num", "aria-label": "How many" });
  const qList = h("div", { class: "stack-tight" });
  const drawQuestions = () => {
    rows = c.questions.map((q) => questionRow(q));
    qList.replaceChildren(...(rows.length ? rows.map((r) => r.el) : [h("p", { class: "subtle" }, "No questions yet.")]));
  };
  const questionRow = (q) => {
    const qi = h("input", { value: q.question, maxlength: 500, "aria-label": "Question", placeholder: "Question" });
    const ai = h("input", { value: q.answer, maxlength: 300, "aria-label": "Expected answer", placeholder: "Expected answer, as written in the document" });
    const ok = h("input", { type: "checkbox", checked: !q.draft });
    const row = { q, value: () => ({ id: q.id, question: qi.value, answer: ai.value, draft: !ok.checked }) };
    row.el = h("div", { class: "lab-q" + (q.draft ? " draft" : "") }, qi, ai, h("label", { class: "pick-check" }, ok, h("span", {}, "Approved")),
      h("button", { type: "button", class: "btn btn-quiet btn-sm", "aria-label": "Remove", onclick: () => { rows.splice(rows.indexOf(row), 1); row.el.remove(); } }, "×"));
    ok.addEventListener("change", () => row.el.classList.toggle("draft", !ok.checked));
    return row;
  };
  const saveQs = async () => { c = (await rpc("saveLabQuestions", { id, questions: rows.map((r) => r.value()) })).comparison; draw(); };
  const draftBtn = h("button", { type: "button", class: "btn btn-quiet" }, "Draft questions");
  draftBtn.addEventListener("click", async () => {
    draftBtn.disabled = true; draftBtn.textContent = "Drafting…";
    try {
      await rpc("saveLabQuestions", { id, questions: rows.map((r) => r.value()) });
      c = (await rpc("draftLabQuestions", { id, bot: draftBot.value, n: Number(draftN.value) || 6 })).comparison; draw();
    } catch (err) { fail(err); }
    draftBtn.disabled = false; draftBtn.textContent = "Draft questions";
  });
  qs.append(
    h("p", { class: "subtle" }, "Questions whose answers are in the document, with the answer as it's written there. A bot can draft some from the best text; check each one, then tick Approved. Only approved questions are asked."),
    h("div", { class: "row" }, h("span", { class: "subtle" }, "Draft"), draftN, h("span", { class: "subtle" }, "with"), draftBot, draftBtn),
    qList,
    h("div", { class: "row" },
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => { const r = questionRow({ id: "", question: "", answer: "", draft: false }); rows.push(r); if (rows.length === 1) qList.replaceChildren(); qList.append(r.el); r.el.querySelector("input").focus(); } }, "Add a question"),
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => saveQs().then(() => toast("Questions saved.")).catch(fail) }, "Save questions")));

  // Asking, and the answers.
  const answerBot = botSelect("Bot that answers", c.grading?.answer_bot);
  const judgeBot = botSelect("Bot that judges", c.grading?.judge_bot);
  const byText = h("input", { type: "checkbox", checked: c.grading ? c.grading.contains : true });
  const byJudge = h("input", { type: "checkbox", checked: !!c.grading?.judge });
  const askBtn = h("button", { type: "button", class: "btn btn-primary" }, "Ask the questions");
  askBtn.addEventListener("click", async () => {
    try {
      await rpc("saveLabQuestions", { id, questions: rows.map((r) => r.value()) });
      c = (await rpc("askLabQuestions", { id, answer_bot: answerBot.value, contains: byText.checked, judge: byJudge.checked, judge_bot: judgeBot.value })).comparison;
      draw(); poll();
    } catch (err) { fail(err); }
  });
  const detail = h("div", { class: "lab-answer", hidden: true });
  const drawResults = () => {
    const ms = c.methods.filter((m) => m.asked);
    const asked = c.questions.filter((q) => c.answers?.some((a) => a.question === q.id));
    if (!ms.length || !asked.length) { results.replaceChildren(); return; }
    results.replaceChildren(h("div", { class: "table-wrap" }, h("table", { class: "report-table lab-grid" },
      h("thead", {}, h("tr", {}, h("th", {}, "Question"), ...ms.map((m) => h("th", {}, m.label)))),
      h("tbody", {}, asked.map((q) => h("tr", {}, h("td", {}, q.question, h("div", { class: "subtle" }, "→ " + q.answer)),
        ...ms.map((m) => {
          const a = c.answers.find((x) => x.question === q.id && x.method === m.key);
          if (!a) return h("td", {}, "–");
          return h("td", {}, h("button", { type: "button", class: "lab-cell " + (a.pass ? "pass" : "miss"), "aria-label": a.pass ? "Right" : "Wrong",
            onclick: () => {
              detail.hidden = false;
              detail.replaceChildren(h("p", { class: "section-label" }, `${m.label}: ${q.question}`),
                h("p", {}, a.error ? h("span", { class: "subtle" }, a.error) : a.answer),
                a.contains != null ? h("p", { class: "subtle" }, a.contains ? "✓ The expected answer appears." : "✗ The expected answer doesn't appear.") : null,
                a.judged != null ? h("p", { class: "subtle" }, (a.judged ? "✓ " : "✗ ") + (a.reason || "")) : null);
            } }, a.pass ? "✓" : "✗"));
        })))))), detail);
  };

  const draw = () => {
    progress.textContent = c.progress || (c.status === "ready" ? "" : STATUS.reading);
    askBtn.disabled = busy();
    drawScores();
    fillSelects();
    if (!busy() || c.status === "reading") goPage(page);
    if (document.activeElement?.closest?.(".lab-q") == null) drawQuestions();
    drawResults();
  };
  body.append(progress,
    h("p", { class: "section-label" }, "Each way of reading"), scores,
    h("p", { class: "section-label" }, "Page by page"), pair,
    h("p", { class: "section-label" }, "Questions"), qs,
    h("p", { class: "section-label" }, "Answers"),
    h("div", { class: "row lab-ask" }, h("span", { class: "subtle" }, "Answer with"), answerBot,
      h("label", { class: "pick-check" }, byText, h("span", {}, "The expected answer appears")),
      h("label", { class: "pick-check" }, byJudge, h("span", {}, "A model judges, with")), judgeBot, askBtn),
    h("p", { class: "subtle" }, "Each method's text is searched for each question the way a bot searches its library, and the bot answers from the passages it finds. A bot on a cloud service can only be used when your admin lets cloud models read documents."),
    results);
  foot.append(h("button", { type: "button", class: "btn btn-quiet", onclick: () => { root.close(); showDocLab().catch(fail); } }, "All comparisons"),
    h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
  draw();
  poll();
}

// wordDiff marks the words only in a, and only in b (a longest common
// subsequence over words; for very long pages, nothing is marked).
export function wordDiff(a, b) {
  const ta = a.split(/(\s+)/), tb = b.split(/(\s+)/);
  const wa = ta.filter((_, i) => i % 2 === 0), wb = tb.filter((_, i) => i % 2 === 0);
  if (wa.length * wb.length > 4_000_000) return [[a], [b]];
  const n = wa.length, m = wb.length;
  const L = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) {
    L[i][j] = wa[i] === wb[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  }
  const inA = new Array(n).fill(false), inB = new Array(m).fill(false);
  for (let i = 0, j = 0; i < n && j < m;) {
    if (wa[i] === wb[j]) { inA[i] = inB[j] = true; i++; j++; } else if (L[i + 1][j] >= L[i][j + 1]) i++; else j++;
  }
  const build = (tokens, same, cls) => {
    const out = [];
    let w = 0;
    tokens.forEach((t, i) => {
      if (i % 2) { out.push(t); return; }
      if (t && !same[w]) out.push(h("mark", { class: cls }, t)); else out.push(t);
      w++;
    });
    return out;
  };
  return [build(ta, inA, "diff-del"), build(tb, inB, "diff-ins")];
}
