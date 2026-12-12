// Lounge — working in code sessions: permission modes, approvals, changes
// with undo, and the review and refactor presets (chat/code_modes.go,
// chat/code_changes.go).

import { az,
  $, fail, h, rpc, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog
} from "./dialogs.js";
import {
  openCode, renderCodePanel
} from "./code.js";

export const MODES = [
  ["ask", "Ask every time", "Every command and file change waits for someone here to allow it."],
  ["edits", "Accept edits", "File changes go ahead (you can undo them); commands that might change things wait for an OK. Read-only ones (ls, cat, grep, git diff…) don't."],
  ["plan", "Plan (read-only)", "Bots look around and write a plan; nothing changes until someone presses Go ahead."],
  ["auto", "Full auto", "Bots run anything and change files without asking. Only for bots and sandboxes you trust."],
];
const modeName = (m) => (MODES.find((x) => x[0] === m) || MODES[3])[1];

// modeControl: the mode, as a menu for whoever may change it.
export function modeControl(convId, cs) {
  if (!cs.can_manage) return h("span", { class: "code-mode-pill", title: (MODES.find((x) => x[0] === cs.mode) || [])[2] || "" }, modeName(cs.mode));
  const sel = h("select", { class: "code-mode", "aria-label": "Permission mode", title: "What bots may do without asking" },
    MODES.map(([v, label, help]) => h("option", { value: v, selected: v === cs.mode, title: help }, label)));
  sel.addEventListener("change", async () => {
    try {
      await rpc("codeSetMode", { conversation_id: convId, mode: sel.value });
      toast("Mode: " + modeName(sel.value) + ". " + MODES.find((x) => x[0] === sel.value)[2]);
      await renderCodePanel();
    } catch (err) { fail(err); }
  });
  return sel;
}

// diffBlock renders a unified diff.
export function diffBlock(text) {
  const lines = (text || "").replace(/\n$/, "").split("\n");
  return h("pre", { class: "diff-block" }, h("code", {}, ...lines.map((l) => h("span", {
    class: l.startsWith("+++") || l.startsWith("---") ? "d-file" : l.startsWith("@@") ? "d-hunk" : l.startsWith("+") ? "d-add" : l.startsWith("-") ? "d-del" : "",
  }, l + "\n"))));
}

// ---------------------------------------------------------------- approvals

function approvalCard(convId, ap, canManage, after) {
  const note = h("input", { placeholder: "Why not? (optional: the bot sees it)", maxlength: "500", hidden: true });
  const decide = async (allow, always) => {
    await rpc("codeDecide", { conversation_id: convId, id: ap.id, allow, always, note: note.value.trim() });
    await after?.();
  };
  const what = ap.kind === "command"
    ? [h("span", {}, " wants to run"), h("pre", { class: "code-cmd" }, "$ " + ap.command)]
    : [h("span", {}, " wants to " + ap.summary)];
  const alwaysLabel = ap.kind === "command" ? `Allow ${ap.programs?.join(", ") || "these"} commands for this session` : "Allow all file changes (accept edits)";
  let denyBtn;
  denyBtn = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => {
    if (note.hidden) { note.hidden = false; denyBtn.textContent = "Deny"; note.focus(); return; }
    decide(false, false).catch(fail);
  } }, "Deny…");
  return h("div", { class: "approval", role: "group", "aria-label": `${ap.bot_name} is waiting for approval` },
    h("p", { class: "approval-what" }, h("strong", {}, "🤖 " + ap.bot_name), ...what),
    ap.diff ? h("details", { class: "approval-diff", open: ap.diff.length < 4000 }, h("summary", {}, "The changes"), diffBlock(ap.diff)) : null,
    note,
    h("div", { class: "row-actions" },
      action("Allow", () => decide(true, false), "btn btn-primary btn-sm"),
      canManage ? action(alwaysLabel, () => decide(true, true), "btn btn-sm") : null,
      denyBtn));
}

// approvalsEl: what's waiting, in the Code panel.
export function approvalsEl(convId, approvals, cs) {
  if (!approvals?.length) return null;
  return h("div", { class: "approvals", role: "region", "aria-label": "Waiting for approval" },
    ...approvals.map((ap) => approvalCard(convId, ap, cs.can_manage, () => renderCodePanel())));
}

// refreshApprovalBar: the same, above the message box, when the Code panel
// isn't open.
let barTimer = null;
export async function refreshApprovalBar(convId = state.current?.id) {
  const bar = $("#approval-bar");
  if (!bar) return;
  if (!convId || state.current?.id !== convId) { bar.hidden = true; return; }
  const panelOpen = state.art?.mode === "code" && state.art.convId === convId;
  let st;
  try { st = await rpc("codeStatus", { conversation_id: convId }); } catch { bar.hidden = true; return; }
  if (state.current?.id !== convId) return;
  const list = st.approvals || [];
  if (!list.length || panelOpen || !st.session) { bar.hidden = true; bar.replaceChildren(); return; }
  bar.replaceChildren(h("p", { class: "approval-head" }, "Waiting for your OK in the code session ",
    h("button", { type: "button", class: "link-btn", onclick: () => openCode(convId).catch(fail) }, "open the Code panel")),
  ...list.map((ap) => approvalCard(convId, ap, st.session.can_manage, () => refreshApprovalBar(convId))));
  bar.hidden = false;
}
export function approvalSoon(convId) {
  clearTimeout(barTimer);
  barTimer = setTimeout(() => refreshApprovalBar(convId).catch(() => {}), 150);
}

// ---------------------------------------------------------------- the Changes tab

const kindWord = { created: "new", changed: "changed", deleted: "deleted" };

export async function changesTab(a) {
  let r;
  try { r = await rpc("codeCheckpoints", { conversation_id: a.convId }); }
  catch (err) { return h("p", { class: "warn" }, err.message); }
  const cps = r.checkpoints || [];
  const viewer = h("div", { class: "proj-view changes-view" });
  if (!cps.length) {
    return h("div", { class: "art-msg stack" }, h("p", {}, "No changes yet."),
      h("p", { class: "subtle" }, "Changes bots make with their file tools show here, grouped by reply, with the diff and an Undo. (What commands change in the terminal can't be undone here.)"));
  }
  const show = async (cp, path) => {
    a.change = { cp: cp.id, path };
    for (const b of list.querySelectorAll("button.cp-file")) b.classList.toggle("on", b.dataset.cp === cp.id && b.dataset.path === path);
    viewer.replaceChildren(h("p", { class: "subtle" }, "Loading…"));
    try {
      const d = await rpc("codeCheckpointDiff", { conversation_id: a.convId, checkpoint: cp.id, path });
      viewer.replaceChildren(h("div", { class: "file-bar" }, h("strong", { class: "mono" }, path),
        cp.undone ? h("span", { class: "subtle" }, "undone") : undoBtn(a, cp, path)), diffBlock(d.diff || "(no difference)"));
    } catch (err) { viewer.replaceChildren(h("p", { class: "warn" }, err.message)); }
  };
  const list = h("div", { class: "stack-tight cp-list" }, cps.map((cp) => h("section", { class: "cp" + (cp.undone ? " undone" : "") },
    h("div", { class: "cp-head" },
      h("span", {}, h("strong", {}, (cp.by_bot ? "🤖 " : "") + cp.by), " ", h("span", { class: "subtle" }, new Date(cp.at).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }))),
      cp.undone ? h("span", { class: "subtle" }, "undone" + (cp.undone_by ? " by " + cp.undone_by : "")) : undoBtn(a, cp, "")),
    h("ul", { class: "cp-files" }, cp.files.map((f) => h("li", {}, h("button", { type: "button", class: "cp-file" + (f.undone ? " undone" : ""), dataset: { cp: cp.id, path: f.path },
      onclick: () => show(cp, f.path).catch(fail) },
    h("span", { class: "mono" }, f.path), " ", h("span", { class: "subtle" }, kindWord[f.kind] || f.kind),
    h("span", { class: "cp-count" }, h("span", { class: "d-add" }, "+" + f.added), " ", h("span", { class: "d-del" }, "−" + f.removed)))))))));
  const pick = a.change && cps.find((c) => c.id === a.change.cp);
  if (pick) show(pick, a.change.path);
  else viewer.append(h("p", { class: "subtle" }, "Pick a file to see what changed."));
  return h("div", { class: "proj-body changes-body" }, list, viewer);
}

function undoBtn(a, cp, path) {
  const label = path ? "Restore this file" : `Undo ${cp.files.length === 1 ? "this change" : "these " + cp.files.length + " files"}`;
  const btn = action(label, async () => {
    const r = await rpc("codeUndo", { conversation_id: a.convId, checkpoint: cp.id, path });
    if (r.conflicts?.length) {
      dialog({
        title: "Changed again since",
        body: h("div", { class: "stack" }, h("p", {}, `${r.conflicts.join(", ")} changed after this, so undoing would also throw away those later changes.`)),
        actions: [h("span", { class: "spacer" }), action("Undo anyway", async () => {
          await rpc("codeUndo", { conversation_id: a.convId, checkpoint: cp.id, path, force: true });
          closeDialog();
          toast("Undone");
          await renderCodePanel();
        }, "btn btn-primary")],
      });
      return;
    }
    toast("Undone: " + (r.restored || []).join(", "));
    await renderCodePanel();
  }, "btn btn-quiet btn-sm");
  return btn;
}

// ---------------------------------------------------------------- presets

// presetDialog: Review… or Refactor…, as a message to a code bot.
export function presetDialog(kind, convId) {
  const c = state.convs?.find?.((x) => x.id === convId) || state.current;
  const inRoom = (c?.participants || []).filter((p) => p.kind === "bot");
  const coders = inRoom.filter((p) => state.bots?.get?.(p.id)?.code === true);
  const bots = coders.length ? coders : inRoom;
  const what = h("textarea", { rows: "3", placeholder: kind === "review"
    ? "What to review (default: the uncommitted changes, or the last commit). E.g. the login changes, focus on error handling."
    : "What to change. E.g. rename getUser to fetchUser everywhere, and update the tests." });
  const pickBot = bots.length > 1 ? h("select", { "aria-label": "Which bot" }, az(bots, (b) => b.name || b.id).map((b) => h("option", { value: b.id }, b.name || b.id))) : null;
  dialog({
    title: kind === "review" ? "Code review" : "Plan a refactor",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, kind === "review"
        ? "The bot reads the code, tests and configuration and writes findings by severity, with test cases worth adding. It doesn't change anything."
        : "The bot finds everything the change touches and writes a plan. Nothing changes until you press Go ahead on its reply; then it's done in one step you can undo."),
      pickBot ? h("label", {}, "Bot", pickBot) : null,
      h("label", {}, kind === "review" ? "What to review" : "The change", what)),
    actions: [h("span", { class: "spacer" }), action(kind === "review" ? "Start the review" : "Plan it", async () => {
      const bot = pickBot ? pickBot.value : bots[0]?.id;
      const text = what.value.trim();
      if (kind === "refactor" && !text) throw new Error("Say what to change.");
      await rpc("send", { conversation_id: convId, content: `/${kind} ${bot && bots.length > 1 ? "@" + bot + " " : ""}${text}`.trim() });
      closeDialog();
    }, "btn btn-primary")],
  });
}

// ---------------------------------------------------------------- on a bot's reply

// codeChip: under a reply that changed files or wrote a plan.
export function codeChip(m) {
  const cd = m.data?.code;
  if (!cd) return null;
  const parts = [];
  if (cd.files) {
    parts.push(h("span", {}, `Changed ${cd.files} file${cd.files === 1 ? "" : "s"}`),
      h("button", { type: "button", class: "link-btn", onclick: () => { openCode(m.conversation_id, "changes").then(() => {}).catch(fail); } }, "View"),
      h("button", { type: "button", class: "link-btn", onclick: async (e) => {
        const btn = e.currentTarget;
        if (!confirmInline(btn, "Undo all of them?")) return;
        try {
          const r = await rpc("codeUndo", { conversation_id: m.conversation_id, checkpoint: cd.checkpoint });
          if (r.conflicts?.length) { toast(`${r.conflicts.join(", ")} changed since: undo it from the Code panel's Changes tab.`, true); return; }
          toast("Undone: " + (r.restored || []).join(", "));
        } catch (err) { fail(err); }
      } }, "Undo"));
  }
  if (cd.plan) {
    parts.push(h("span", {}, cd.intent === "review" ? "Review (read-only)" : "Plan (read-only)"));
    if (cd.intent !== "review") parts.push(h("button", { type: "button", class: "btn btn-primary btn-sm", onclick: () => goAhead(m).catch(fail) }, "Go ahead"));
  }
  return h("p", { class: "code-chip" }, h("span", { class: "code-glyph", "aria-hidden": "true" }, "</>"), ...parts);
}

async function goAhead(m) {
  const st = await rpc("codeStatus", { conversation_id: m.conversation_id });
  if (st.session?.mode === "plan") {
    if (!st.session.can_manage) throw new Error("The session is in plan mode: whoever started it (or an admin) can switch it to Accept edits.");
    await rpc("codeSetMode", { conversation_id: m.conversation_id, mode: "edits" });
  }
  await rpc("send", { conversation_id: m.conversation_id, content: (m.author_id === "console" ? "" : `@${m.author_id} `) + "Go ahead with the plan." });
}
