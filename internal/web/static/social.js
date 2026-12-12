// Lounge — muting conversations, who's online, read receipts and threads.

import {
  $, avatar, convName, fail, h, isMember, openConversation, profileOf, renderSidebar, rpc, state, toast, toggleMembers
} from "./app.js";
import {
  jumpTo, openMenu, renderMessage, timeFmt
} from "./chat.js";
import {
  closeDialog, dialog, editProfile
} from "./dialogs.js";
import {
  e2eOn, sendE2E
} from "./e2e.js";
import {
  closeArtifact
} from "./code.js";

// ---------------------------------------------------------------- muting

export const MUTE_CHOICES = [[60, "For 1 hour"], [8 * 60, "For 8 hours"], [24 * 60, "For 1 day"], [7 * 24 * 60, "For 1 week"], [0, "Until I unmute it"]];

// mutedUntil: "" (until unmuted), an ISO time, or undefined (not muted).
export function mutedUntil(convId) {
  const u = state.muted?.[convId];
  if (u === undefined) return undefined;
  if (u && new Date(u) <= new Date()) { delete state.muted[convId]; return undefined; }
  return u;
}
export const isMuted = (convId) => mutedUntil(convId) !== undefined;

export function muteLabel(convId) {
  const u = mutedUntil(convId);
  if (u === undefined) return "";
  if (!u) return "Muted until you unmute it";
  const d = new Date(u);
  const sameDay = d.toDateString() === new Date().toDateString();
  return "Muted until " + (sameDay ? timeFmt.format(d) : d.toLocaleString(undefined, { weekday: "short", hour: "numeric", minute: "2-digit" }));
}

export async function setMute(convId, on, minutes = 0) {
  const r = await rpc("setMute", { conversation_id: convId, on, minutes });
  state.muted = r.muted || {};
  renderSidebar();
  renderMuteButton();
  toast(on ? muteLabel(convId) + ". No notifications from it meanwhile." : "Unmuted.");
}

// renderMuteButton: the members panel's Mute / Unmute button.
export function renderMuteButton() {
  const b = $("#btn-mute");
  const c = state.current;
  if (!b || !c) return;
  b.hidden = !isMember(c);
  const muted = isMuted(c.id);
  b.textContent = muted ? "Unmute" : "Mute";
  b.title = muted ? muteLabel(c.id) : "No notifications from this conversation for a while";
  b.setAttribute("aria-haspopup", muted ? "false" : "menu");
}

export function wireMute() {
  $("#btn-mute").addEventListener("click", (e) => {
    const c = state.current;
    if (!c) return;
    if (isMuted(c.id)) { setMute(c.id, false).catch(fail); return; }
    openMenu(e.currentTarget, MUTE_CHOICES.map(([min, label]) => [label, () => setMute(c.id, true, min).catch(fail)]));
  });
}

// ---------------------------------------------------------------- who's online

// presence marks an avatar as someone who can be online; paintPresence
// shows who is (a ring) without redrawing.
export function presence(el, kind, id) {
  if (kind !== "user" || id === state.me?.id) return el;
  el.dataset.presence = id;
  paintOne(el);
  return el;
}
function paintOne(el) {
  const on = state.online.has(el.dataset.presence);
  el.classList.toggle("is-online", on);
  const holder = el.closest("[title]") || el;
  if (holder !== el) return;
  el.title = on ? profileOf("user", el.dataset.presence).name + " is online" : el.title.replace(/ is online$/, "");
}
export function paintPresence() {
  for (const el of document.querySelectorAll("[data-presence]")) paintOne(el);
}
export function setOnline(list) {
  state.online = new Set(list || []);
  paintPresence();
}

// ---------------------------------------------------------------- read receipts

let lastMarked = { conv: "", seq: 0 };
let markTimer = null;

// markRead tells the server how far you've read here (members only; not
// while the tab is hidden).
export function markRead() {
  const c = state.current;
  if (!c || document.hidden || !isMember(c) || state.private || !state.lastSeq) return;
  if (lastMarked.conv === c.id && lastMarked.seq >= state.lastSeq) return;
  clearTimeout(markTimer);
  markTimer = setTimeout(() => {
    const seq = state.lastSeq;
    if (state.current?.id !== c.id) return;
    lastMarked = { conv: c.id, seq };
    rpc("markRead", { conversation_id: c.id, seq }).catch(() => {});
  }, 600);
}

export async function loadReads(conv) {
  state.reads = {};
  try {
    const r = await rpc("getReads", { conversation_id: conv.id });
    if (state.current?.id !== conv.id) return;
    for (const [u, mark] of Object.entries(r.reads || {})) state.reads[u] = mark.seq;
    for (const u of r.online || []) state.online.add(u);
    state.private = !!r.private;
    paintPresence();
    renderReceipts();
  } catch { /* nothing to show */ }
}

export function onRead(ev) {
  if (state.current?.id !== ev.conversation_id || ev.user === state.me.id) return;
  if ((state.reads[ev.user] || 0) >= ev.seq) return;
  state.reads[ev.user] = ev.seq;
  state.online.add(ev.user);
  renderReceipts();
  paintPresence();
}

// renderReceipts puts each reader's face under the last message they've seen.
export function renderReceipts() {
  const list = $("#messages");
  list.querySelectorAll(".seen-by").forEach((x) => x.remove());
  if (state.private || !state.current) return;
  const items = [...list.querySelectorAll(":scope > li.msg[data-seq]")];
  if (!items.length) return;
  const at = new Map();
  for (const [user, seq] of Object.entries(state.reads || {})) {
    let target = null;
    for (let i = items.length - 1; i >= 0; i--) if (Number(items[i].dataset.seq) <= seq) { target = items[i]; break; }
    if (!target) continue;
    if (!at.has(target)) at.set(target, []);
    at.get(target).push(user);
  }
  for (const [li, users] of at) {
    const names = users.map((u) => profileOf("user", u).name);
    const label = (state.current.kind === "direct" ? "Seen" : "Seen by " + names.join(", "));
    li.append(h("div", { class: "seen-by", title: label, "aria-label": label },
      state.current.kind === "direct" ? h("span", { class: "seen-word" }, "Seen") : null,
      ...users.slice(0, 8).map((u) => avatar("user", u, "xs")),
      users.length > 8 ? h("span", { class: "seen-more" }, "+" + (users.length - 8)) : null));
  }
}

// privacyFields is the profile's switch for sharing being online and reads.
export function privacyFields() {
  const box = h("input", { type: "checkbox", checked: !state.private, name: "share-presence" });
  const status = h("small", { class: "subtle", role: "status" });
  box.addEventListener("change", async () => {
    try {
      await rpc("setPrivacy", { private: !box.checked });
      state.private = !box.checked;
      if (state.private) { state.reads = {}; setOnline([]); renderReceipts(); }
      status.textContent = box.checked ? "Saved. People see when you're online and what you've read." : "Saved. You're hidden, and you won't see others either.";
    } catch (err) { box.checked = !box.checked; status.textContent = err.message; }
  });
  return h("div", { class: "stack" }, h("p", { class: "section-label" }, "Privacy"),
    h("label", { class: "pick-check" }, box, h("span", {}, "Show when I'm online and what I've read",
      " ", h("span", { class: "subtle" }, "Turned off, nobody sees yours, and you don't see anyone else's."))),
    status);
}

// ---------------------------------------------------------------- threads

export const threadIcon = () => {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 24 24"); s.setAttribute("width", "16"); s.setAttribute("height", "16"); s.setAttribute("aria-hidden", "true");
  const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
  p.setAttribute("d", "M4 5h11a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H9l-4 3v-3H4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2zM19 9h1a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2h-1v3l-4-3h-3");
  p.setAttribute("fill", "none"); p.setAttribute("stroke", "currentColor"); p.setAttribute("stroke-width", "1.8"); p.setAttribute("stroke-linejoin", "round"); p.setAttribute("stroke-linecap", "round");
  s.append(p);
  return s;
};

export function canThread(m) {
  const c = state.current;
  return !!(c && m.kind === "message" && m.id && !m.data?.thread && isMember(c) && !c.archived_at);
}

export function threadButton(m) {
  return h("button", { class: "msg-act", type: "button", title: "Reply in a thread", "aria-label": "Reply in a thread", onclick: () => openThread(m).catch(fail) }, threadIcon());
}

// threadSummary is the line under a message that has a thread.
export function threadSummary(m) {
  const t = m.data?.thread_info;
  if (!t?.count) return null;
  const when = new Date(t.last_at);
  const sameDay = when.toDateString() === new Date().toDateString();
  return h("button", { type: "button", class: "thread-link", onclick: () => openThread(m).catch(fail) },
    threadIcon(), h("strong", {}, t.count === 1 ? "1 reply" : `${t.count} replies`),
    h("span", { class: "subtle" }, (t.people?.length ? t.people.join(", ") + " · " : "") + "last " + (sameDay ? timeFmt.format(when) : when.toLocaleDateString())));
}

// The open thread: its root, the replies fetched when it opened, and the
// ones that arrive live (kept in state.msgs, like everything else).
export function threadMessages() {
  const t = state.thread;
  if (!t) return [];
  const byId = new Map(t.fetched.map((m) => [m.id, m]));
  for (const m of state.msgs) if (m.data?.thread === t.root.id) byId.set(m.id, m);
  return [...byId.values()].sort((a, b) => a.seq - b.seq);
}
export function threadRoot() {
  const t = state.thread;
  return t && (state.msgs.find((m) => m.id === t.root.id) || t.root);
}
export const inOpenThread = (id) => !!state.thread && (state.thread.root.id === id || threadMessages().some((m) => m.id === id));

// updateThreadCopy changes a message the open thread fetched (one that isn't
// among the conversation's loaded messages).
export function updateThreadCopy(id, change) {
  const t = state.thread;
  if (!t) return false;
  let hit = false;
  if (t.root.id === id) { t.root = change(t.root); hit = true; }
  t.fetched = t.fetched.map((m) => (m.id === id ? ((hit = true), change(m)) : m));
  return hit;
}

// findMsg finds a loaded message, in the conversation or the open thread.
export function findMsg(id) {
  return state.msgs.find((x) => x.id === id) || state.thread?.fetched.find((x) => x.id === id) ||
    (state.thread?.root.id === id ? state.thread.root : undefined);
}

export function dropFromThread(ids) {
  const t = state.thread;
  if (!t) return;
  const gone = new Set(ids);
  if (gone.has(t.root.id)) { closeThread(); toast("That thread was deleted."); return; }
  t.fetched = t.fetched.filter((m) => !gone.has(m.id));
}

export async function openThread(m) {
  const c = state.current;
  const res = await rpc("getThread", { conversation_id: c.id, message_id: m.data?.thread || m.id });
  if (state.current?.id !== c.id) return;
  closeArtifact();
  toggleMembers(false);
  state.thread = { convId: c.id, root: res.root, fetched: res.messages || [] };
  const panel = $("#thread");
  panel.hidden = false;
  $("#app").classList.add("thread-open");
  renderThread(true);
  if (matchMedia("(min-width: 821px)").matches) $("#thread-input")?.focus();
}

export function closeThread() {
  state.thread = null;
  const panel = $("#thread");
  if (panel) { panel.hidden = true; panel.replaceChildren(); }
  $("#app").classList.remove("thread-open");
}

// renderThread draws the open thread (from scratch: threads are short).
export function renderThread(toBottom = false) {
  const t = state.thread;
  const panel = $("#thread");
  if (!t || !panel || t.convId !== state.current?.id) { if (t) closeThread(); return; }
  let list = $("#thread-msgs");
  const keep = list && list.scrollHeight - list.scrollTop - list.clientHeight < 80;
  const drafts = list ? [...list.querySelectorAll("li.draft")] : [];
  if (!list) {
    const input = h("textarea", { id: "thread-input", rows: "1", placeholder: "Reply in the thread", "aria-label": "Reply in the thread" });
    const form = h("form", { class: "composer thread-composer" }, input, h("button", { class: "btn btn-primary send", type: "submit" }, "Send"));
    const autosize = () => { input.style.height = "auto"; input.style.height = Math.min(input.scrollHeight, innerHeight * 0.3) + "px"; };
    input.addEventListener("input", autosize);
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); form.requestSubmit(); }
      if (e.key === "Escape" && !input.value) { e.preventDefault(); closeThread(); }
    });
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const content = input.value.trim();
      const th = state.thread;
      if (!content || !th) return;
      input.value = ""; autosize();
      try {
        if (e2eOn(th.convId)) await sendE2E(th.convId, content, undefined, th.root.id);
        else await rpc("send", { conversation_id: th.convId, content, thread: th.root.id });
      } catch (err) { input.value = content; autosize(); fail(err); }
    });
    list = h("ol", { id: "thread-msgs", class: "messages thread-msgs", "aria-live": "polite" });
    panel.replaceChildren(
      h("header", { class: "members-head" }, h("h2", {}, "Thread"),
        h("button", { class: "icon-btn", type: "button", "aria-label": "Close the thread", onclick: closeThread }, "×")),
      list, form);
  }
  const root = threadRoot();
  const replies = threadMessages();
  const els = [];
  let prev = null;
  const rootEl = renderMessage(root, null, { inThread: true });
  els.push(rootEl);
  els.push(h("li", { class: "day thread-count" }, replies.filter((m) => m.kind === "message").length === 1 ? "1 reply" : `${replies.filter((m) => m.kind === "message").length} replies`));
  const toolEls = new Map();
  for (const m of replies) {
    if (m.kind === "tool_result") {
      const det = toolEls.get(m.data?.call_id);
      if (det) { det.append(h("pre", {}, "Result\n" + m.content)); if (m.data?.is_error) det.classList.add("error"); continue; }
    }
    const el = renderMessage(m, prev, { inThread: true, toolEls });
    els.push(el);
    prev = el;
  }
  list.replaceChildren(...els, ...drafts);
  const member = isMember(state.current) && !state.current.archived_at;
  panel.querySelector(".thread-composer").hidden = !member;
  if (toBottom || keep) list.scrollTop = list.scrollHeight;
}

// latestInThread: m is the newest message (not counting notices) of its
// thread, for "try again".
export function latestInThread(m) {
  const all = threadMessages().filter((x) => x.kind !== "event");
  return all.length > 0 && all[all.length - 1].id === m.id;
}


// ---------------------------------------------------------------- activity

// paintActivityCount shows how many mentions, thread replies and reactions
// are new.
export function paintActivityCount(n) {
  if (n !== undefined) state.activityUnread = n;
  const el = $("#activity-count");
  if (!el) return;
  const k = state.activityUnread || 0;
  el.hidden = !k;
  el.textContent = k > 99 ? "99+" : String(k || "");
  $("#btn-for-me").setAttribute("aria-label", "Mentions and replies" + (k ? `, ${k} new` : ""));
}

const actWords = { agent: "", mention: "mentioned you", thread: "replied in your thread", reaction: "reacted", keyword: "used a word you watch for:", memory: "suggested something to remember:" };

export async function showForMe() {
  const r = await rpc("myActivity");
  const items = r.items || [];
  const list = h("div", { class: "pick-list" }, items.map((a) => {
    const conv = state.convs.find((c) => c.id === a.conversation_id);
    const where = conv ? (conv.kind === "direct" ? "your direct chat" : convName(conv)) : "a conversation";
    const when = new Date(a.at);
    const fresh = r.unread > 0 && items.indexOf(a) < r.unread;
    return h("button", { type: "button", class: "pick activity-row" + (fresh ? " fresh" : ""), onclick: async () => {
      closeDialog();
      if (a.kind === "memory") { editProfile("memory"); return; } // to keep or not (memory.js)
      if (a.kind === "agent" && !a.conversation_id) { import("./agents.js").then((m) => m.showAgent(a.by_id)).catch(fail); return; } // an alert (agents.js)
      try {
        if (state.current?.id !== a.conversation_id) await openConversation(a.conversation_id);
        if (a.thread) await openThread({ id: a.thread, data: {} });
        else await jumpTo(a.conversation_id, a.message_id);
      } catch (err) { fail(err); }
    } },
      avatar(a.by_kind, a.by_id, "sm"),
      h("span", { class: "who" },
        h("strong", {}, profileOf(a.by_kind, a.by_id).name || a.by_name, " ", h("span", { class: "subtle" }, a.kind === "agent" ? (a.conversation_id ? "in " + where : "agent alert") : (actWords[a.kind] || a.kind) + (a.emoji ? " " + a.emoji : "") + " in " + where)),
        h("small", {}, (a.excerpt ? a.excerpt.slice(0, 160) + " · " : "") + (when.toDateString() === new Date().toDateString() ? timeFmt.format(when) : when.toLocaleDateString()))));
  }));
  dialog({
    title: "Mentions & replies",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Mentions of you, replies in threads you started, and reactions to your messages, from all your conversations."),
      items.length ? list : h("p", { class: "subtle" }, "Nothing yet. When someone @mentions you, replies in your thread or reacts to your message, it shows up here.")),
  });
  if (r.unread) rpc("markActivitySeen").then(() => paintActivityCount(0)).catch(() => {});
}
