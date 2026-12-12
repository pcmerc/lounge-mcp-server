// Lounge — bot evaluations (web/evals.go, chat/evals.go): test prompts with
// checks, run against a bot before and after a change.

import { az,
  h, rpc, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog, editorDialog, sectioned
} from "./dialogs.js";

const KINDS = [
  ["contains", "Contains", "text the reply must include (any case)"],
  ["not_contains", "Doesn't contain", "text the reply must not include"],
  ["regex", "Matches pattern", "a regular expression the reply must match"],
  ["not_regex", "Doesn't match pattern", "a regular expression the reply must not match"],
  ["max_words", "At most … words", "a number"],
  ["judge", "Judged by a model", "a rubric, e.g. \"Polite, and points to the refund policy\""],
];
const kindLabel = (k) => KINDS.find((x) => x[0] === k)?.[1] || k;
const botName = (n) => state.bots.get(n)?.display_name || n;
const when = (t) => {
  const s = (Date.now() - new Date(t)) / 1000;
  return s < 90 ? "just now" : s < 3600 ? `${Math.round(s / 60)} min ago` : s < 86400 ? `${Math.round(s / 3600)} h ago` : new Date(t).toLocaleDateString();
};
const score = (r) => r ? `${r.passed} of ${r.status === "running" ? r.results?.length ?? "…" : r.total} passed` : "not run yet";

// showEvals: every set for the bots I manage (or one bot's).
export async function showEvals(bot = "", openSet = "") {
  const res = await rpc("evalSets", bot ? { bot } : {});
  const sets = res.sets;
  const runLine = (s) => {
    if (!s.last) return "Not run yet.";
    const d = s.prev && s.last.status === "done" && s.prev.status === "done" ? s.last.passed - s.prev.passed : 0;
    return `Last run ${when(s.last.started)}: ${score(s.last)}${s.last.status !== "done" ? ` (${s.last.status})` : ""}` +
      (d ? ` · ${d > 0 ? "▲ " + d + " more" : "▼ " + -d + " fewer"} than the run before` : "") +
      (s.prev && s.last.setup !== s.prev.setup ? " · the bot changed since the run before" : "");
  };
  const pane = (s) => {
    const del = action("Delete", async () => {
      if (!confirmInline(del, "Delete the set and its runs? Click again")) return;
      await rpc("deleteEvalSet", { id: s.id });
      toast(`Deleted "${s.name}"`);
      await showEvals(bot);
    }, "btn btn-quiet btn-sm danger");
    const runsBox = h("div", { class: "stack-tight" }, h("p", { class: "subtle" }, "Loading runs…"));
    rpc("evalRuns", { set_id: s.id }).then(({ runs }) => {
      runsBox.replaceChildren(...(runs.length ? runs.map((r, i) => h("button", { type: "button", class: "pick eval-run", onclick: () => showRun(s, r.id, runs[i + 1]?.id) },
        h("span", { class: "who" }, h("strong", {}, score(r) + (r.status !== "done" ? ` · ${r.status}` : "")),
          h("small", {}, `${new Date(r.started).toLocaleString()} · ${r.model} · by ${r.by}${r.tokens ? ` · ${r.tokens.toLocaleString()} tokens` : ""}`)))) : [h("p", { class: "subtle" }, "No runs yet.")]));
    }).catch((x) => runsBox.replaceChildren(h("p", { class: "form-error" }, x.message)));
    return [
      h("p", {}, `${s.cases.length} prompt${s.cases.length === 1 ? "" : "s"} for ${botName(s.bot)}${s.judge ? `; ${botName(s.judge)}'s model grades the judged checks` : ""}.`),
      h("p", { class: "subtle" }, runLine(s)),
      h("div", { class: "row" },
        action("Run now", async () => { const { run } = await rpc("runEvalSet", { id: s.id }); showRun(s, run.id, s.last?.id); }, "btn btn-primary btn-sm"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => editSet(s) }, "Edit"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => download(s) }, "Download"),
        del),
      h("p", { class: "section-label" }, "Runs"), runsBox,
    ];
  };
  const sections = sets.map((s) => ({ id: "set-" + s.id, label: s.name, summary: () => `${botName(s.bot)} · ${s.last ? score(s.last) : "not run"}`,
    hint: "", els: pane(s) }));
  if (!sections.length) sections.push({ id: "none", label: "Evaluations",
    hint: "A set of test prompts for a bot, each with checks its reply should pass. Run it before and after you change the bot (its instructions, model, skills…) to see whether it got better or worse.",
    els: res.bots.length ? h("p", { class: "subtle" }, "No sets yet.") : h("p", { class: "subtle" }, "You can make evaluations for bots you created.") });
  const sect = sectioned(sections, { remember: "evals", find: "Find a set" });
  if (openSet) sect.show("set-" + openSet);
  dialog({ title: bot ? `Evaluations: ${botName(bot)}` : "Evaluations", sheet: true, compact: sections.length <= 1, body: sect.el,
    actions: res.bots.length ? [h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => editSet(null, bot || res.bots[0], res.bots) }, "New set")] : [] });
}

function download(s) {
  const out = { name: s.name, bot: s.bot, judge: s.judge || undefined, cases: s.cases.map(({ name, prompt, checks }) => ({ name: name || undefined, prompt, checks })) };
  const a = h("a", { href: URL.createObjectURL(new Blob([JSON.stringify(out, null, 2)], { type: "application/json" })), download: `${s.name.replace(/[^\w.-]+/g, "-")}.eval.json` });
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
}

// editSet: the set's name, bot, grader and prompts.
function editSet(s, bot, bots) {
  const isNew = !s;
  s = s || { bot, name: "", judge: "", cases: [] };
  const name = h("input", { value: s.name, maxlength: "80", placeholder: "Refund questions", required: true });
  const botSel = h("select", { disabled: !isNew, "aria-label": "Bot" }, az(bots || [s.bot], botName).map((b) => h("option", { value: b, selected: b === s.bot }, botName(b))));
  const judge = h("select", { "aria-label": "Grader" }, h("option", { value: "" }, "The bot's own model"),
    az([...state.bots.values()].filter((b) => !b.locked), (b) => b.display_name || b.name).map((b) => h("option", { value: b.name, selected: b.name === s.judge }, b.display_name || b.name)));
  const list = h("div", { class: "stack eval-cases" });
  const checkRow = (c = { kind: "contains", value: "" }) => {
    const kind = h("select", { "aria-label": "Check" }, az(KINDS, ([, l]) => l).map(([k, l]) => h("option", { value: k, selected: k === c.kind }, l)));
    const value = h("input", { value: c.value, "aria-label": "Check value", spellcheck: "false" });
    const hint = () => { value.placeholder = KINDS.find((x) => x[0] === kind.value)?.[2] || ""; };
    kind.onchange = hint; hint();
    const row = h("div", { class: "eval-check" }, kind, value,
      h("button", { type: "button", class: "icon-btn", "aria-label": "Remove this check", onclick: () => { row.remove(); ed.dirty.mark(); } }, "×"));
    row.read = () => ({ kind: kind.value, value: value.value.trim() });
    return row;
  };
  const caseBox = (c = { name: "", prompt: "", checks: [{ kind: "contains", value: "" }] }) => {
    const nm = h("input", { value: c.name || "", maxlength: "80", placeholder: "Optional name", "aria-label": "Prompt name" });
    const prompt = h("textarea", { rows: "3", maxlength: "8000", placeholder: "What someone might ask the bot", "aria-label": "Prompt" }, c.prompt);
    const checks = h("div", { class: "stack-tight" }, (c.checks || []).map(checkRow));
    const box = h("fieldset", { class: "fieldset eval-case" }, h("legend", {}, "Prompt"),
      h("div", { class: "row" }, nm, h("button", { type: "button", class: "btn btn-quiet btn-sm danger", onclick: () => { box.remove(); ed.dirty.mark(); renumber(); } }, "Remove prompt")),
      prompt, h("p", { class: "section-label" }, "The reply should pass"), checks,
      h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { checks.append(checkRow()); ed.dirty.mark(); } }, "Add a check")));
    box.read = () => ({ id: c.id, name: nm.value.trim(), prompt: prompt.value.trim(), checks: [...checks.children].map((r) => r.read()) });
    return box;
  };
  const renumber = () => [...list.children].forEach((b, i) => { b.querySelector("legend").textContent = `Prompt ${i + 1}`; });
  for (const c of s.cases) list.append(caseBox(c));
  if (!s.cases.length) list.append(caseBox());
  renumber();
  const ed = editorDialog({
    title: isNew ? "New evaluation set" : `Edit ${s.name}`,
    what: "the evaluation set",
    sections: [
      { id: "set", label: "Set", summary: () => name.value || "Unnamed",
        hint: "Run the set whenever you change the bot; each run is kept (the last 20), so you can compare.",
        els: [h("label", {}, "Name", name), h("label", {}, "Bot", botSel),
          h("label", {}, h("span", {}, "Grader ", h("span", { class: "sub" }, "the model that grades \"Judged by a model\" checks")), judge),
          h("p", { class: "subtle" }, "A judge is a model too, and a reply can try to talk it round: use the other checks for anything that must hold.")] },
      { id: "cases", label: "Prompts", summary: () => `${list.children.length} prompt${list.children.length === 1 ? "" : "s"}`,
        hint: "Each prompt is sent to the bot on its own (a fresh conversation). Its reply passes when every check passes.",
        els: [list, h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { list.append(caseBox()); renumber(); ed.dirty.mark(); list.lastChild.querySelector("textarea").focus(); } }, "Add a prompt"))] },
    ],
    actions: [h("span", { class: "spacer" }), action(isNew ? "Create set" : "Save set", async () => {
      const { set } = await rpc("saveEvalSet", { set: { id: s.id, bot: botSel.value, name: name.value.trim(), judge: judge.value, cases: [...list.children].map((b) => b.read()) } });
      ed.dirty.clean();
      closeDialog(true);
      toast(isNew ? "Set created" : "Set saved");
      await showEvals("", set.id);
    }, "btn btn-primary")],
  });
}

// showRun: a run's results, next to the one before; updated while it runs.
async function showRun(s, runID, prevID) {
  const [{ run }, prev] = await Promise.all([
    rpc("evalRun", { set_id: s.id, run_id: runID }),
    prevID ? rpc("evalRun", { set_id: s.id, run_id: prevID }).then((x) => x.run).catch(() => null) : null,
  ]);
  const before = new Map((prev?.results || []).map((r) => [r.case_id, r]));
  const caseSection = (r, i) => {
    const was = before.get(r.case_id);
    const change = was ? (was.pass && !r.pass ? "newly failing" : !was.pass && r.pass ? "newly passing" : "") : "";
    return { id: "case-" + i, label: `${r.pass ? "✓" : "✗"} ${r.name || r.prompt.slice(0, 50)}`, summary: () => change || (r.pass ? "passed" : "failed"),
      hint: "", els: [
        h("p", { class: "section-label" }, "Prompt"), h("pre", { class: "eval-text" }, r.prompt),
        h("p", { class: "section-label" }, "Reply"), r.error ? h("p", { class: "form-error" }, r.error) : h("pre", { class: "eval-text" }, r.reply || "(empty)"),
        h("p", { class: "section-label" }, "Checks"),
        h("ul", { class: "eval-checks" }, r.checks.map((c) => h("li", { class: c.pass ? "ok" : "bad" },
          `${c.pass ? "✓" : "✗"} ${kindLabel(c.kind)}: ${c.value}${c.note ? ` (${c.note})` : ""}`))),
        was && was.reply !== r.reply ? h("details", {}, h("summary", {}, "The reply in the run before"), h("pre", { class: "eval-text" }, was.reply || was.error || "(empty)")) : null,
        h("p", { class: "subtle" }, `${(r.ms / 1000).toFixed(1)} s${r.tokens ? ` · ${r.tokens.toLocaleString()} tokens` : ""}`),
      ] };
  };
  const newlyFailing = (run.results || []).filter((r) => before.get(r.case_id)?.pass && !r.pass).length;
  const head = { id: "summary", label: "Summary", summary: () => score(run), hint: "", els: [
    h("p", {}, `${score(run)}${run.status !== "done" ? ` · ${run.status}` : ""}.`),
    h("p", { class: "subtle" }, `${new Date(run.started).toLocaleString()} · ${run.model} · run by ${run.by}`),
    prev ? h("p", { class: newlyFailing ? "notice warn" : "subtle" }, `Compared with the run before (${score(prev)}): ${newlyFailing ? newlyFailing + " newly failing" : "nothing newly failing"}.` +
      (prev.setup !== run.setup ? " The bot's settings changed between the two runs." : " The bot's settings were the same.")) : null,
    run.error ? h("p", { class: "form-error" }, run.error) : null,
  ] };
  const sect = sectioned([head, ...(run.results || []).map(caseSection)], { find: "Find a prompt" });
  const acts = [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showEvals("", s.id) }, "Back to the set"), h("span", { class: "spacer" })];
  if (run.status === "running") acts.push(action("Stop", async () => { await rpc("stopEvalRun", { set_id: s.id, run_id: run.id }); }, "btn btn-quiet"));
  dialog({ title: `${s.name}: ${run.status === "running" ? "running…" : "results"}`, sheet: true, body: sect.el, actions: acts });
  if (run.status === "running") {
    const timer = setInterval(async () => {
      if (!document.querySelector("#dialog[open]") || !sect.el.isConnected) { clearInterval(timer); return; }
      try {
        const { run: now } = await rpc("evalRun", { set_id: s.id, run_id: run.id });
        if (now.status !== "running" || (now.results?.length || 0) !== (run.results?.length || 0)) {
          clearInterval(timer);
          if (sect.el.isConnected) showRun(s, run.id, prevID);
        }
      } catch { clearInterval(timer); }
    }, 1500);
  }
}
