// Lounge — summaries of long conversations (chat/summaries.go). When a
// conversation outgrows what a bot sees at once, the bot keeps a running
// summary of the earlier messages. The header's Summary button shows them;
// it's only there when there's one. Members read them (as plain text);
// moderators, or the people in a direct chat, can clear them.

import { $, fail, fill, h, rpc, state, toast } from "./app.js";
import { overlay } from "./library.js";
import { confirmInline, disarm } from "./dialogs.js";
import { featureOn } from "./media.js";

let seq = 0;

// refreshSummaries asks what the open conversation has (on opening it, and
// when the stream says they changed).
export async function refreshSummaries() {
  const c = state.current;
  const btn = $("#btn-summary");
  if (!btn) return;
  if (!c || !featureOn("conversation_summaries")) { state.summaries = null; btn.hidden = true; return; }
  const mine = ++seq;
  try {
    const r = await rpc("conversationSummaries", { conversation_id: c.id });
    if (mine !== seq || state.current?.id !== c.id) return;
    state.summaries = r;
  } catch { if (mine === seq) state.summaries = null; }
  renderSummaryButton();
}

export function renderSummaryButton() {
  const btn = $("#btn-summary");
  if (!btn) return;
  const list = state.summaries?.summaries || [];
  btn.hidden = !list.length;
  const n = list.reduce((a, s) => Math.max(a, s.messages || 0), 0);
  btn.title = list.length ? `Earlier messages are summarized (${n} so far)` : "";
}

export async function showSummaries() {
  const c = state.current;
  if (!c) return;
  await refreshSummaries();
  const r = state.summaries || { summaries: [] };
  const { root, body, foot } = overlay("Summary of earlier messages", "conv-summaries");
  const draw = (r) => {
    const list = r.summaries || [];
    fill(body,
      h("p", { class: "subtle" }, "This conversation is longer than a bot sees at once, so each bot keeps a summary of the earlier messages, written by its own model. It goes with each reply as background. It's dropped when a message it covers is deleted or edited, and built again from what's left."),
      list.length ? null : h("p", { class: "subtle" }, "No summary right now."),
      ...list.map((s) => h("section", { class: "summary-card stack-tight" },
        h("header", { class: "row summary-head" },
          h("strong", {}, s.name),
          h("span", { class: "subtle" }, `${s.messages} earlier message${s.messages === 1 ? "" : "s"} · ${new Date(s.updated_at).toLocaleString()}`),
          r.can_clear ? h("button", { type: "button", class: "btn btn-quiet", "aria-label": `Clear ${s.name}'s summary`, onclick: (e) => clear(e.currentTarget, s.bot) }, "Clear") : null),
        s.skipped ? h("p", { class: "subtle" }, "Started part-way through: older messages are only found by searching.") : null,
        // What a model wrote: always as text.
        h("div", { class: "summary-text", translate: "no" }, s.text))));
    fill(foot,
      r.can_clear && list.length > 1 ? h("button", { type: "button", class: "btn", onclick: (e) => clear(e.currentTarget, "") }, "Clear all") : null,
      h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Close"));
  };
  async function clear(btn, bot) {
    if (!confirmInline(btn, "Click again: the next reply starts a new summary")) return;
    disarm(btn);
    try {
      await rpc("clearConversationSummary", { conversation_id: c.id, bot });
      toast(bot ? "Summary cleared" : "Summaries cleared");
      await refreshSummaries();
      if (!(state.summaries?.summaries || []).length) { root.close(); return; }
      draw(state.summaries);
    } catch (err) { fail(err); }
  }
  draw(r);
}
