// Lounge — room moderators, removing people, auto-delete and exporting a
// conversation (Markdown, or a printable page to save as PDF).

import {
  $, convName, fail, h, profileOf, refreshCurrent, rpc, state, toast
} from "./app.js";
import {
  action, closeDialog, dialog
} from "./dialogs.js";
import {
  openMenu, renderMarkdown
} from "./chat.js";
import {
  e2eFill
} from "./e2e.js";
import { featureOn } from "./media.js";
import { showFeeds } from "./feeds.js";
import { chatProjectMenu } from "./memory.js";
import { editProfile } from "./dialogs.js";

// ---------------------------------------------------------------- room settings

// loadRoomInfo fetches who moderates the open conversation and its
// auto-delete period, then redraws the members panel's parts that use them.
export async function loadRoomInfo(force = false) {
  const c = state.current;
  if (!c) return;
  const have = state.roomInfo;
  if (have?.convId === c.id) paintRoomInfo(); // what's known now; fresher below
  if (!force && have?.convId === c.id && Date.now() - have.at < 15000) return;
  try {
    const r = await rpc("roomSettings", { conversation_id: c.id });
    if (state.current?.id !== c.id) return;
    const same = have?.convId === c.id && JSON.stringify({ ...have, at: 0 }) === JSON.stringify({ ...r, convId: c.id, at: 0 });
    state.roomInfo = { ...r, convId: c.id, at: Date.now() };
    if (!same) paintRoomInfo();
  } catch { /* the panel works without it */ }
}

export const keepLabel = (d) => (!d ? "Off" : d === 1 ? "1 day" : d === 365 ? "1 year" : d + " days");
const roleOf = (info, id) => (info?.creator === id ? "creator" : info?.moderators?.includes(id) ? "moderator" : "");

// paintRoomInfo adds role badges, moderators' menus and the auto-delete
// button to the members panel.
export function paintRoomInfo() {
  const c = state.current, info = state.roomInfo;
  if (!c || info?.convId !== c.id) return;
  for (const row of document.querySelectorAll("#member-list .member-row")) {
    const id = row.dataset.user;
    const role = roleOf(info, id);
    const strong = row.querySelector(".who strong");
    strong.querySelector(".role-tag")?.remove();
    if (role && c.kind === "room") strong.append(h("span", { class: "badge role-tag" }, role));
    row.querySelector(".member-menu")?.remove();
    const canRemove = info.can_moderate && id !== state.me.id && id !== info.creator && (!info.moderators.includes(id) || info.can_appoint);
    const canAppoint = info.can_appoint && id !== info.creator;
    if (!canRemove && !canAppoint) continue;
    const name = profileOf("user", id).name;
    row.append(h("button", { type: "button", class: "icon-btn member-menu", "aria-label": "Moderate " + name, title: "Moderate " + name, onclick: (e) => {
      const items = [];
      if (canAppoint) {
        const mod = info.moderators.includes(id);
        items.push([mod ? "Remove as moderator" : "Make moderator", () => setModerator(id, !mod).catch(fail)]);
      }
      if (canRemove) items.push(["Remove from room", () => removeMember(id, name).catch(fail)]);
      openMenu(e.currentTarget, items);
    } }, "⋯"));
  }
  const keep = $("#btn-keep");
  keep.hidden = !info.can_keep;
  $("#btn-feeds").hidden = c.kind !== "room" || !featureOn("feeds");
  keep.textContent = info.keep_days ? "Auto-delete: " + keepLabel(info.keep_days) : "Auto-delete";
  keep.title = info.keep_days ? `Auto-delete: messages are deleted for everyone ${keepLabel(info.keep_days)} after they're sent` : "Auto-delete is off: messages are kept until someone deletes them";
  const note = $("#keep-note");
  note.hidden = !info.keep_days;
  note.textContent = info.keep_days ? `🕓 Messages here are deleted ${keepLabel(info.keep_days)} after they're sent.` : "";
}

async function setModerator(id, on) {
  await rpc("setModerator", { conversation_id: state.current.id, user_id: id, on });
  toast(`${profileOf("user", id).name} is ${on ? "now a moderator" : "no longer a moderator"}.`);
  await loadRoomInfo(true);
}

// confirmFirst asks before something that can't be undone.
function confirmFirst(title, text, label, fn) {
  dialog({ title, body: h("p", {}, text), actions: [h("span", { class: "spacer" }), action(label, async () => { await fn(); closeDialog(); }, "btn btn-primary")] });
}

async function removeMember(id, name) {
  confirmFirst(`Remove ${name}?`, `${name} leaves ${convName(state.current)} and can't come back unless the room's creator, a moderator or an admin invites them.`, "Remove", async () => {
    await rpc("removeMember", { conversation_id: state.current.id, user_id: id });
    toast(`${name} was removed.`);
    await refreshCurrent();
    await loadRoomInfo(true);
  });
}

export function wireRoomTools() {
  $("#btn-feeds").addEventListener("click", () => showFeeds().catch(fail));
  $("#btn-memory").addEventListener("click", (e) => chatProjectMenu(e.currentTarget, state.current, () => editProfile("memory")));
  $("#btn-keep").addEventListener("click", (e) => {
    const info = state.roomInfo;
    if (!info) return;
    openMenu(e.currentTarget, (info.keep_choices || [0, 1, 7, 30, 90, 180, 365]).map((d) => [
      (d === info.keep_days ? "✓ " : "") + (d ? `Delete after ${keepLabel(d)}` : "Keep messages (off)"),
      () => setKeep(d).catch(fail)]));
  });
  $("#btn-export").addEventListener("click", (e) => {
    openMenu(e.currentTarget, [["Download as Markdown (.md)", () => exportConversation("md").catch(fail)], ["Print or save as PDF", () => exportConversation("pdf").catch(fail)]]);
  });
}

async function setKeep(days) {
  const c = state.current;
  const go = async () => {
    await rpc("setKeepDays", { conversation_id: c.id, days });
    toast(days ? `Messages will be deleted after ${keepLabel(days)}.` : "Auto-delete is off.");
    await loadRoomInfo(true);
  };
  if (!days) { await go(); return; }
  confirmFirst("Turn on auto-delete?", `Messages in ${convName(c)} will be deleted for everyone ${keepLabel(days)} after they're sent, with their pictures, files and threads. Anything older is deleted now. Everyone here sees a notice.`, "Turn it on", go);
}

// ---------------------------------------------------------------- export

// allMessages loads a conversation from the start (up to 20,000 messages).
async function allMessages(c) {
  let out = [], before = 0;
  for (let i = 0; i < 100; i++) {
    const res = await rpc("getMessages", { conversation_id: c.id, limit: 200, ...(before ? { before_seq: before } : {}) });
    const page = res.messages || [];
    out = page.concat(out);
    if (page.length < 200) break;
    before = page[0].seq;
  }
  return out.filter((m) => m.kind === "message" || m.kind === "event");
}

// textOf: what a message says (encrypted ones decrypted here, when unlocked).
async function textOf(m) {
  if (!m.data?.e2e) return m.content || "";
  await e2eFill(h("div"), m);
  const t = state.e2e.plain.get(m.id);
  if (typeof t !== "string") return "🔒 (encrypted: unlock encryption to export it)";
  const files = state.e2e.files.get(m.id) || [];
  return t + files.map((f) => `\n[encrypted file: ${f.name}]`).join("");
}

function attachmentNotes(m) {
  const notes = [];
  for (const im of m.data?.images || []) notes.push(`[${im.media === "video" ? "video" : "picture"}${im.prompt ? ": " + im.prompt : ""}]`);
  for (const d of m.data?.docs || []) notes.push(`[document: ${d.name}]`);
  for (const f of m.data?.files || []) notes.push(`[file: ${f.name}]`);
  if (m.data?.poll) notes.push(`[poll: ${m.data.poll.question}]`);
  return notes.join("\n");
}

const who = (m) => m.author_name || profileOf(m.author_kind, m.author_id).name;
const stamp = (d) => new Date(d).toLocaleString(undefined, { year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

// exportConversation: the whole conversation, threads under the message
// they belong to, as Markdown or as a page to print.
export async function exportConversation(format) {
  const c = state.current;
  if (!c) return;
  toast("Gathering the conversation…");
  const msgs = await allMessages(c);
  const replies = new Map();
  for (const m of msgs) if (m.data?.thread) { if (!replies.has(m.data.thread)) replies.set(m.data.thread, []); replies.get(m.data.thread).push(m); }
  const items = [];
  for (const m of msgs) {
    if (m.data?.thread) continue;
    items.push({ m, depth: 0 });
    for (const r of replies.get(m.id) || []) items.push({ m: r, depth: 1 });
  }
  const texts = new Map();
  for (const { m } of items) texts.set(m.id, m.kind === "event" ? m.content : [await textOf(m), attachmentNotes(m)].filter(Boolean).join("\n"));
  const title = convName(c);
  const head = `Exported ${stamp(new Date())} by ${state.me.display_name || state.me.id} · ${items.length} messages`;
  if (format === "md") {
    const lines = [`# ${title}`, "", `_${head}_`, ""];
    for (const { m, depth } of items) {
      const t = texts.get(m.id);
      if (m.kind === "event") { lines.push(`_${stamp(m.created_at)} · ${t}_`, ""); continue; }
      const q = depth ? "> " : "";
      lines.push(`${q}**${who(m)}** · ${stamp(m.created_at)}${depth ? " · in the thread" : ""}`, ...t.split("\n").map((l) => q + l), "");
    }
    const blob = new Blob([lines.join("\n")], { type: "text/markdown;charset=utf-8" });
    const a = h("a", { href: URL.createObjectURL(blob), download: fileName(title) + ".md" });
    document.body.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 10000);
    return;
  }
  // Printable: drawn into the page, which prints only it (style.css @media print).
  const area = h("div", { id: "print-area" },
    h("h1", {}, title), h("p", { class: "print-meta" }, head),
    ...items.map(({ m, depth }) => m.kind === "event"
      ? h("p", { class: "print-event" }, stamp(m.created_at) + " · " + texts.get(m.id))
      : h("div", { class: "print-msg" + (depth ? " print-reply" : "") },
        h("div", { class: "print-who" }, h("strong", {}, who(m)), " · " + stamp(m.created_at) + (depth ? " · in the thread" : "")),
        renderMarkdown(texts.get(m.id)))));
  document.getElementById("print-area")?.remove();
  document.body.append(area);
  document.body.classList.add("printing");
  const done = () => { document.body.classList.remove("printing"); area.remove(); removeEventListener("afterprint", done); };
  addEventListener("afterprint", done);
  setTimeout(() => print(), 50);
}

function fileName(s) {
  return (s.replace(/[^\p{L}\p{N} _.-]+/gu, "").trim().replace(/\s+/g, "-") || "conversation").slice(0, 80);
}

