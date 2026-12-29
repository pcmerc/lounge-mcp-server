// Lounge — messages: showing them, writing them, and what you can do with them
// (replies, reactions, emoji, pins, polls, documents, scheduled posts).

import {
  codeBlock, codeCommand, enterAddsLine, formatCode, wireCodeFormatting
} from "./codefmt.js";
import { az,
  $, avatar, fail, h, isMember, openConversation, profileOf, renderHeader, renderMembers,
  renderSidebar, renderTyping, rpc, sentence, start, state, stopReplies, toast
} from "./app.js";
import {
  action, botLocked, closeDialog, confirmInline, dialog, editorDialog, search, showProfile, sizeClass
} from "./dialogs.js";
import {
  e2eOn, e2eText, sendE2E, sendE2EAttachments
} from "./e2e.js";
import {
  avatarButton, canSpeak, clipThumb, createPicture, createVideo, wireDictation,
  imagesReady, listenButton, openSlideshow, sendPictures, startVideo, stopAudio,
  svgIcon, videosReady, viewPicture, wireAttachments
} from "./media.js";
import {
  modelPicker, projectCard
} from "./code.js";
import {
  codeChip
} from "./codework.js";
import {
  cloudTag
} from "./admin.js";
import {
  canThread, dropFromThread, findMsg, latestInThread, renderReceipts, renderThread, threadButton,
  threadSummary, updateThreadCopy
} from "./social.js";
import { maybeAutoTranslate, translatable, translateMessage } from "./translate.js";
import { wireToolsMenu } from "./composertools.js";


// ---------------------------------------------------------------- messages

export const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
export const dayFmt = new Intl.DateTimeFormat(undefined, { weekday: "long", month: "long", day: "numeric" });
// withoutThinking: a bot reply without the <think>…</think> a reasoning model
// wrote before its answer. Newer replies have it taken out on the server
// (llm/think.go); this is for ones saved before that.
function withoutThinking(text) {
  const m = /^\s*<(think|thinking|reasoning)>[\s\S]*?<\/\1>\s*/.exec(text || "");
  return m && m[0].length < text.length ? text.slice(m[0].length) : text;
}

export function dayLabel(d) {
  const today = new Date();
  const y = new Date(); y.setDate(today.getDate() - 1);
  if (d.toDateString() === today.toDateString()) return "Today";
  if (d.toDateString() === y.toDateString()) return "Yesterday";
  return dayFmt.format(d);
}

export function appendMessage(m) {
  if (state.rendered.has(m.seq)) return;
  const list = $("#messages");
  state.msgs.push(m);
  track(m);
  if (m.data?.thread) { // a reply in a thread: shown in the thread, not here
    state.rendered.set(m.seq, null);
    if (state.thread?.root.id === m.data.thread) renderThread();
    return;
  }

  if (m.kind === "tool_result") {
    const det = state.toolEls.get(m.data?.call_id);
    if (det) {
      det.append(h("pre", {}, "Result\n" + m.content));
      if (m.data?.is_error) det.classList.add("error");
      state.rendered.set(m.seq, det);
      return;
    }
  }
  const day = dayLabel(new Date(m.created_at));
  let prev = list.lastElementChild;
  if (list.dataset.lastDay !== day) {
    list.append(h("li", { class: "day" }, day));
    list.dataset.lastDay = day;
    prev = null;
  }
  if (m.kind !== "event") list.querySelectorAll(".latest-only").forEach((b) => b.remove());
  const el = renderMessage(m, prev);
  list.append(el);
  state.rendered.set(m.seq, el);
}

export function rerenderAll() {
  const msgs = state.msgs;
  state.msgs = [];
  state.rendered.clear();
  state.toolEls.clear();
  state.firstSeq = 0;
  $("#messages").replaceChildren();
  delete $("#messages").dataset.lastDay;
  for (const m of msgs) appendMessage(m);
  if (state.thread) renderThread();
  renderReceipts();
}

export function track(m) {
  state.lastSeq = Math.max(state.lastSeq, m.seq);
  state.firstSeq = state.firstSeq ? Math.min(state.firstSeq, m.seq) : m.seq;
}

export function msgHead(m) {
  const p = profileOf(m.author_kind, m.author_id);
  return h("div", { class: "msg-head" },
    m.author_kind === "bot" && m.author_id === "console"
      ? h("span", { class: "msg-name", title: m.data?.model ? "Model: " + m.data.model : null }, m.author_name || p.name)
      : h("button", { class: "msg-name", type: "button", onclick: () => showProfile(m.author_kind, m.author_id) }, p.name !== m.author_id ? p.name : (m.author_name || p.name)),
    m.author_kind === "bot" && m.author_id !== "console" ? h("span", { class: "bot-tag" }, "bot") : null,
    m.author_kind === "user" && state.agents?.has(m.author_id) ? h("span", { class: "bot-tag agent-tag", title: "An AI agent connected through the API" }, "agent") : null,
    m.author_kind === "bot" ? cloudTag(m.author_id, m.author_id === "console" ? m.data?.backend : undefined) : null,
    m.data?.scheduled ? h("span", { class: "auto-tag sched-tag", title: `Scheduled post (${m.data.scheduled.when}), set up by ${m.data.scheduled.by_name}` }, "⏰ scheduled") : null,
    m.data?.fallback ? h("span", { class: "auto-tag fallback-tag", title: `Its own model didn't answer, so its backup did: ${m.data.fallback}` }, "backup model") : null,
    m.data?.auto_reply ? h("span", { class: "auto-tag", title: m.author_kind === "user" ? "Written automatically for them by a model" : "Replied on its own (auto replies)" }, "auto") : null,
    h("time", { class: "msg-time", datetime: m.created_at }, timeFmt.format(new Date(m.created_at))),
    m.data?.edited_at ? h("span", { class: "edited-tag", title: "Edited " + new Date(m.data.edited_at).toLocaleString() }, "edited") : null);
}

// renderMessage draws a message; in the thread panel (opts.inThread) with
// that panel's own tool-call map and without the thread controls.
export function renderMessage(m, prev, opts = {}) {
  if (m.kind === "event") {
    return h("li", { class: "event" + (m.data?.event === "error" ? " error" : "") }, m.content);
  }
  const prevAuthor = prev?.dataset.author;
  const prevTime = Number(prev?.dataset.time || 0);
  const t = new Date(m.created_at).getTime();
  const continues = prevAuthor === `${m.author_kind}:${m.author_id}` && t - prevTime < 5 * 60 * 1000 && !m.data?.scheduled && !m.data?.reply_to;

  if (m.kind === "tool_call") {
    const det = h("details", { class: "tool" },
      h("summary", {}, `Used ${m.data?.tool || "a tool"}`),
      h("pre", {}, "Input\n" + JSON.stringify(m.data?.arguments ?? {}, null, 2)));
    if (m.data?.call_id) (opts.toolEls || state.toolEls).set(m.data.call_id, det);
    const sized = sizeClass(profileOf(m.author_kind, m.author_id).avatar_size);
    const li = h("li", { class: "msg" + (continues ? "" : " first") + (sized ? " " + sized : ""), dataset: { author: `${m.author_kind}:${m.author_id}`, time: String(t) } },
      continues ? h("span", { class: "gutter" }) : avatarButton(m.author_kind, m.author_id),
      continues ? null : msgHead({ ...m, kind: "message" }),
      det);
    return li;
  }

  const pics = m.data?.images?.length ? pictures(m) : null;
  const body = m.data?.caption_is_prompt
    ? h("div", { class: "msg-body" }, pics, h("p", { class: "pic-caption" }, m.content))
    : h("div", { class: "msg-body" }, m.data?.reply_to ? replyQuote(m.data.reply_to) : null,
      m.data?.e2e ? e2eText(m) : m.data?.poll ? pollCard(m) : m.content ? h("div", { class: "msg-text" }, withLinkStatus(m.data?.links, () => renderMarkdown(m.author_kind === "bot" ? withoutThinking(m.content) : m.content))) : null, pics,
      m.data?.preview ? previewCard(m) : null,
      m.data?.docs?.length ? docChips(m) : null, m.data?.files?.length ? fileChips(m) : null, m.data?.web ? webSources(m.data.web) : null, m.data?.skill?.name ? skillLine(m.data.skills?.length ? m.data.skills : [m.data.skill]) : null,
      m.data?.source_check ? sourceCheckLine(m.data.source_check) : null, m.data?.check ? factCheckCard(m) : null,
      m.data?.code ? codeChip(m) : null,
      m.data?.project ? projectCard(m) : null);
  if (m.data?.versions?.length) body.append(versionsBar(m, body));
  if (m.data?.project) linkFileMentions(body, m.data.project);
  if (!pics && !m.data?.caption_is_prompt && !m.data?.e2e && !m.data?.poll && onlyEmoji(m.content)) body.querySelector(".msg-text")?.classList.add("jumbo");
  body.append(reactionsRow(m));
  if (!opts.inThread && m.data?.thread_info?.count) body.append(threadSummary(m));
  const sized = sizeClass(profileOf(m.author_kind, m.author_id).avatar_size);
  const li = h("li", { class: "msg" + (continues ? "" : " first") + (sized ? " " + sized : ""), dataset: { author: `${m.author_kind}:${m.author_id}`, time: String(t), seq: String(m.seq) } },
    continues ? h("span", { class: "gutter" }) : avatarButton(m.author_kind, m.author_id),
    continues ? null : msgHead(m),
    body,
    msgTools(m, opts));
  maybeAutoTranslate(m, li); // translate.js
  return li;
}

// linkFileMentions turns `index.html` in a message that made a version into
// a button that opens the file.
export function linkFileMentions(body, p) {
  const paths = new Set(p.files.map((f) => f.path));
  const card = body.querySelector(".proj");
  for (const code of body.querySelectorAll(":scope > p code, :scope > ul code, :scope > ol code")) {
    const path = code.textContent;
    if (!paths.has(path)) continue;
    const b = h("button", { type: "button", class: "file-link", title: "Open " + path, onclick: () => card?._open("files", path) }, path);
    code.replaceWith(b);
  }
}

// msgTools are the buttons that show when you point at a message.
export function msgTools(m, opts = {}) {
  const tools = [canReact(m) && !opts.inThread ? replyButton(m) : null, canThread(m) && !opts.inThread ? threadButton(m) : null, canReact(m) ? reactButton(m) : null, m.kind === "message" && m.id ? moreButton(m) : null, canRate(m) ? rateButtons(m) : null, canSpeak(m) ? listenButton(m) : null,
    ...redoButtons(m), canDelete(m) ? deleteButton(m) : null].filter(Boolean);
  return tools.length ? h("div", { class: "msg-tools" }, tools) : null;
}

// ---------------------------------------------------------------- trying again

// isLatest: m is the last message (not counting notices) in the
// conversation's main timeline, or in its thread.
export function isLatest(m) {
  if (m.data?.thread) return latestInThread(m);
  for (let i = state.msgs.length - 1; i >= 0; i--) {
    const x = state.msgs[i];
    if (x.kind === "event" || x.data?.thread) continue;
    return x.id === m.id;
  }
  return false;
}

export const redoIcon = (path) => svgIcon(`<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="${path}" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`);

// canEdit: your own ordinary messages (not polls, automatic or encrypted ones).
const canEdit = (m) => m.kind === "message" && !!m.id && m.author_kind === "user" && m.author_id === state.me?.id &&
  !m.data?.auto_reply && !m.data?.poll && !m.data?.e2e;

// editLast: ↑ in an empty message box edits your latest message (as in
// Slack and Discord). Returns whether there was one.
export function editLast() {
  const c = state.current;
  if (!c || c.archived_at || !isMember(c)) return false;
  for (let i = state.msgs.length - 1; i >= 0; i--) {
    const m = state.msgs[i];
    if (!canEdit(m) || m.data?.thread) continue;
    const li = state.rendered.get(m.seq);
    if (!li) return false;
    li.scrollIntoView({ block: "nearest" });
    editInPlace(m, li);
    return true;
  }
  return false;
}

// redoButtons: another answer and continue (on the latest reply), and edit
// (on your own messages). "Latest" ones go when something new arrives.
export function redoButtons(m) {
  const c = state.current;
  if (!c || c.archived_at || m.kind !== "message" || !isMember(c)) return [];
  const out = [];
  if (canEdit(m)) {
    out.push(h("button", { class: "msg-act", type: "button", title: "Edit", "aria-label": "Edit this message", onclick: (e) => editInPlace(m, e.currentTarget.closest("li.msg")) },
      redoIcon("M4 20h4L19 9l-4-4L4 16v4zM13.5 6.5l4 4")));
  }
  if (m.author_kind === "bot" && isLatest(m)) {
    if (m.data?.cut_short) {
      out.push(h("button", { class: "msg-act latest-only", type: "button", title: "The reply was cut short: continue it", onclick: async (e) => {
        e.currentTarget.disabled = true;
        try { await rpc("continueReply", { conversation_id: m.conversation_id, message_id: m.id }); } catch (err) { e.currentTarget.disabled = false; fail(err); }
      } }, "Continue"));
    }
    if (canDelete(m)) {
      out.push(h("button", { class: "msg-act latest-only", type: "button", title: "Try again: another answer", "aria-label": "Try again: another answer",
        onclick: async (e) => {
          e.currentTarget.disabled = true;
          try {
            const res = await rpc("regenerate", { conversation_id: m.conversation_id, message_id: m.id });
            removeMessages(m.conversation_id, [m.id]); // the new answer replaces it
            state.typing.set("bot:" + res.bot, { name: profileOf("bot", res.bot).name, activity: "thinking" });
            renderTyping();
          } catch (err) { e.currentTarget.disabled = false; fail(err); }
        } }, redoIcon("M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7")));
    }
  }
  return out;
}

// editInPlace swaps a message's text for a box to change it.
export function editInPlace(m, at) {
  const li = at || state.rendered.get(m.seq);
  const body = li?.querySelector(".msg-body");
  if (!body || li.classList.contains("editing")) return;
  li.classList.add("editing");
  const box = h("textarea", { rows: String(Math.min(12, Math.max(2, m.content.split("\n").length + 1))), "aria-label": "Your message" });
  box.value = m.content;
  const err = h("p", { class: "warn", role: "alert" });
  const repliesAfter = () => {
    const i = state.msgs.findIndex((x) => x.id === m.id);
    if (i < 0) return false;
    const after = state.msgs.slice(i + 1).filter((x) => x.kind !== "event" && (x.data?.thread || "") === (m.data?.thread || ""));
    return after.length > 0 && after.every((x) => x.author_kind === "bot");
  };
  const backToInput = () => { if (!document.activeElement || document.activeElement === document.body || li.contains(document.activeElement)) $("#input")?.focus(); };
  const done = () => { li.classList.remove("editing"); rerenderAll(); backToInput(); };
  const save = (reask) => async () => {
    err.textContent = "";
    try {
      const res = await rpc("editMessage", { conversation_id: m.conversation_id, message_id: m.id, content: box.value, reask });
      if (reask) {
        const i = state.msgs.findIndex((x) => x.id === m.id);
        removeMessages(m.conversation_id, state.msgs.slice(i + 1).filter((x) => x.author_kind === "bot" && (x.data?.thread || "") === (m.data?.thread || "")).map((x) => x.id));
        for (const b of res.asked || []) state.typing.set("bot:" + b, { name: profileOf("bot", b).name, activity: "thinking" });
        renderTyping();
      }
      replaceMessage(res.message);
      li.classList.remove("editing");
      backToInput();
    } catch (x) { err.textContent = x.message; }
  };
  box.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.preventDefault(); done(); }
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing && !enterAddsLine(box, e)) { e.preventDefault(); save(repliesAfter())(); }
  });
  body.replaceChildren(h("div", { class: "stack-tight edit-box" }, box, err,
    h("div", { class: "row-end" },
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: done }, "Cancel"),
      repliesAfter() ? h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: save(false) }, "Save") : null,
      h("button", { type: "button", class: "btn btn-primary btn-sm", onclick: save(repliesAfter()) }, repliesAfter() ? "Save and ask again" : "Save"))));
  box.focus();
  box.setSelectionRange(box.value.length, box.value.length);
}

// replaceMessage shows a message's new text (an edit, a continued reply).
export function replaceMessage(m) {
  if (state.current?.id !== m.conversation_id) return;
  const i = state.msgs.findIndex((x) => x.id === m.id);
  if (i < 0) {
    if (updateThreadCopy(m.id, (x) => ({ ...x, content: m.content, data: m.data }))) renderThread();
    return;
  }
  state.msgs[i] = { ...state.msgs[i], content: m.content, data: m.data };
  const stick = nearBottom();
  const keepLast = state.lastSeq;
  rerenderAll();
  state.lastSeq = Math.max(state.lastSeq, keepLast);
  if (stick) scrollToBottom(true);
}

// versionsBar lets people look back at the answers a reply replaced.
export function versionsBar(m, body) {
  const vs = m.data?.versions;
  if (!vs?.length) return null;
  const all = [...vs, { content: m.content, created_at: m.created_at, current: true }];
  let at = all.length - 1;
  const label = h("span", { class: "subtle", "aria-live": "polite" });
  const prev = h("button", { type: "button", class: "msg-act", "aria-label": "Earlier answer" }, "‹");
  const next = h("button", { type: "button", class: "msg-act", "aria-label": "Later answer" }, "›");
  const show = () => {
    const v = all[at];
    label.textContent = `${at + 1} / ${all.length}` + (v.current ? "" : " · earlier answer");
    prev.disabled = at === 0; next.disabled = at === all.length - 1;
    body.querySelector(".msg-text")?.replaceChildren(renderMarkdown(withoutThinking(v.content)));
    body.classList.toggle("old-version", !v.current);
  };
  prev.addEventListener("click", () => { at = Math.max(0, at - 1); show(); });
  next.addEventListener("click", () => { at = Math.min(all.length - 1, at + 1); show(); });
  queueMicrotask(show);
  return h("div", { class: "versions" }, prev, label, next);
}

// canRate: 👍/👎 on replies from bots that learn from this conversation.
export function canRate(m) {
  const c = state.current, b = state.bots.get(m.author_id);
  return !!(c && !c.archived_at && isMember(c) && m.kind === "message" && m.author_kind === "bot" && b?.learning && !b.locked &&
    (c.kind !== "direct" || b.learn_direct) && (m.content || "").trim());
}

export const rated = new Map(); // message id -> "up" | "down", this session
export function rateButtons(m) {
  const box = h("span", { class: "rate" });
  const thumb = (rating, label, path) => h("button", {
    type: "button", class: "listen rate-btn", "data-rating": rating, title: label, "aria-label": label, "aria-pressed": String(rated.get(m.id) === rating),
    onclick: () => rateReply(m, rating, box),
  }, svgIcon(`<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="${path}" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/></svg>`));
  box.append(
    thumb("up", "Good reply", "M7 11v9H4v-9h3zm0 0 4-7a2 2 0 0 1 3 2l-1 4h5a2 2 0 0 1 2 2.3l-1.2 6A2 2 0 0 1 16.8 20H7"),
    thumb("down", "Could be better", "M17 13V4h3v9h-3zm0 0-4 7a2 2 0 0 1-3-2l1-4H6a2 2 0 0 1-2-2.3l1.2-6A2 2 0 0 1 7.2 4H17"));
  return box;
}

export function rateReply(m, rating, box) {
  const name = profileOf("bot", m.author_id).name;
  const note = h("textarea", { rows: "3", maxlength: "1000", placeholder: rating === "down" ? "What should it have done? e.g. \"give the steps as a list\"" : "What was good about it? (optional)" });
  dialog({
    form: true,
    title: rating === "up" ? `What did ${name} get right?` : `How could ${name} do better?`,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, `${name} turns this into a lesson for itself, which its maker reviews before it's used. Keep it general: leave out names and private details.`),
      h("label", {}, rating === "up" ? "Note (optional)" : "What would have been better (optional)", note)),
    actions: [action("Send", async () => {
      await rpc("rateReply", { conversation_id: m.conversation_id, message_id: m.id, rating, note: note.value.trim() });
      rated.set(m.id, rating);
      for (const b of box.querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset.rating === rating));
      closeDialog(); toast(`Thanks! ${name} will learn from that.`);
    }, "btn btn-primary")],
  });
  note.focus();
}

// canDelete mirrors the server's rule: your own messages, replies from bots
// you made or talk to directly, and anything for admins.
export function canDelete(m) {
  const c = state.current;
  if (!c || c.archived_at || !state.me || m.kind === "event") return false;
  if (state.me.is_admin) return true;
  if (m.author_kind === "user") return m.author_id === state.me.id;
  if (m.author_kind === "bot") {
    if (c.kind === "direct" && isMember(c)) return true;
    return state.bots.get(m.author_id)?.owner === state.me.id;
  }
  return false;
}

export function deleteButton(m) {
  const trash = () => svgIcon(`<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="M4 7h16M9 7V4.5h6V7M6.5 7l1 13h9l1-13M10 11v6M14 11v6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`);
  const btn = h("button", { class: "msg-del", type: "button", "aria-label": "Delete this message", title: "Delete" }, trash());
  let timer = null;
  const disarm = () => { clearTimeout(timer); delete btn.dataset.armed; btn.replaceChildren(trash()); btn.setAttribute("aria-label", "Delete this message"); };
  btn.addEventListener("click", async () => {
    if (!btn.dataset.armed) { // first click asks; the second deletes
      btn.dataset.armed = "1";
      btn.replaceChildren("Delete?");
      btn.setAttribute("aria-label", "Click again to delete this message");
      timer = setTimeout(disarm, 4000);
      return;
    }
    clearTimeout(timer);
    btn.disabled = true;
    try {
      const res = await rpc("deleteMessage", { conversation_id: m.conversation_id, message_id: m.id });
      removeMessages(m.conversation_id, res.deleted || [m.id]);
    } catch (err) { btn.disabled = false; disarm(); fail(err); }
  });
  btn.addEventListener("blur", () => { if (btn.dataset.armed && !btn.disabled) setTimeout(disarm, 200); });
  return btn;
}

// removeMessages takes deleted messages off the page, keeping your place.
export function removeMessages(convId, ids) {
  if (state.current?.id !== convId) return;
  const gone = new Set(ids);
  dropFromThread(ids);
  if (!state.msgs.some((m) => gone.has(m.id))) { if (state.thread) renderThread(); return; }
  for (const m of state.msgs) if (gone.has(m.id) && state.audio.msgId === m.id) stopAudio();
  const scroller = $("#timeline");
  const atBottom = nearBottom();
  const top = scroller.scrollTop;
  state.msgs = state.msgs.filter((m) => !gone.has(m.id));
  const keepLast = state.lastSeq;
  rerenderAll();
  state.lastSeq = Math.max(state.lastSeq, keepLast); // don't fetch them again
  if (atBottom) scrollToBottom(true); else scroller.scrollTop = top;
}

export function pictureURL(m, img, download = false) {
  return mediaURL(m.conversation_id, img, download);
}
export function mediaURL(convId, img, download = false) {
  return `/ui/media/${encodeURIComponent(convId)}/${encodeURIComponent(img.id)}.${img.format || "png"}${download ? "?download=1" : ""}`;
}
export function pictureLabel(img) {
  return img.prompt || (img.source === "upload" ? "Shared photo" + (img.name ? ": " + img.name : "") : isClip(img) ? "Video" : "Picture");
}
export const isClip = (img) => img.media === "video";

// picMark: whether a message's shared pictures may go to cloud models;
// the person who shared them (or an admin) can change it.
function picMark(m) {
  const ups = m.data.images.filter((i) => i.source === "upload");
  if (!ups.length || !state.documents?.marks || m.author_kind === "bot") return null;
  const on = ups.every((i) => state.imgCloud?.[i.id]);
  const label = on ? "OK for cloud models" : "Local models only";
  if (!(m.author_id === state.me?.id || state.me?.is_admin)) return h("span", { class: "doc-mark subtle" + (on ? " on" : "") }, label);
  const b = h("button", { type: "button", class: "doc-mark pic-mark" + (on ? " on" : ""), title: on ? "Bots on cloud models can see these pictures. Press to keep them to local models." : "Only bots on your own network can see these pictures. Press to let cloud models see them too." }, label);
  b.addEventListener("click", async () => {
    try {
      const r = await rpc("setConvImageCloud", { conversation_id: m.conversation_id, images: ups.map((i) => i.id), on: !on });
      state.imgCloud = r.images || {};
      b.replaceWith(picMark(m));
    } catch (err) { toast(err.message, true); }
  });
  return b;
}

export function pictures(m) {
  return h("div", { class: "pics-wrap" },
    h("div", { class: "pics" + (m.data.images.length > 2 ? " many" : "") }, m.data.images.map((img) => h("button", {
      class: "pic" + (isClip(img) ? " clip" : ""), type: "button", "aria-label": "Open " + pictureLabel(img), onclick: () => viewPicture(m, img),
    }, isClip(img) ? clipThumb(m.conversation_id, img)
      : h("img", { src: pictureURL(m, img), width: img.width || undefined, height: img.height || undefined, alt: pictureLabel(img), loading: "lazy", decoding: "async" })))),
    h("button", { class: "pics-show", type: "button", title: "Show every picture and video in this conversation as a slideshow",
      onclick: () => openSlideshow(m.data.images[0].id, true).catch(fail) },
      svgIcon(`<svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true"><path d="M8 5v14l11-7z" fill="currentColor"/></svg>`), "Slideshow"),
    picMark(m));
}

export async function loadOlder() {
  const c = state.current;
  const res = await rpc("getMessages", { conversation_id: c.id, before_seq: state.firstSeq, limit: 80 });
  const older = res.messages || [];
  const tl = $("#timeline");
  const before = tl.scrollHeight;
  state.msgs = older.concat(state.msgs);
  rerenderAll();
  $("#load-older").hidden = older.length < 80;
  tl.scrollTop = tl.scrollHeight - before;
}

export function nearBottom() {
  const tl = $("#timeline");
  return tl.scrollHeight - tl.scrollTop - tl.clientHeight < 120;
}
export function scrollToBottom(force = false) {
  const tl = $("#timeline");
  if (force || nearBottom()) tl.scrollTop = tl.scrollHeight;
}

// ---------------------------------------------------------------- markdown (safe: builds DOM, never innerHTML)

export function renderMarkdown(src) {
  const frag = document.createDocumentFragment();
  const parts = src.split(/```([^\n`]*)\n?([\s\S]*?)```/g);
  // A fence that isn't closed (yet: a reply still being written) runs to the end.
  const tail = parts[parts.length - 1], open = /(^|\n)[ \t]*```([^\n`]*)\n?/.exec(tail);
  if (open) parts.splice(parts.length - 1, 1, tail.slice(0, open.index), open[2], tail.slice(open.index + open[0].length), "");
  for (let i = 0; i < parts.length; i++) {
    if (i % 3 === 1) continue;
    if (i % 3 === 2) { frag.append(codeBlock(parts[i].replace(/\n$/, ""), parts[i - 1])); continue; }
    for (const block of parts[i].split(/\n{2,}/)) {
      const text = block.replace(/^\n+|\n+$/g, "");
      if (text) appendBlock(frag, text.split("\n"));
    }
  }
  return frag;
}

// appendBlock renders one paragraph-level chunk, splitting runs of list or
// quote lines out of surrounding text.
// A list item: indentation, marker (- * • or 1. 1)), text.
export const LIST_ITEM = /^(\s*)([-*•]|\d+[.)])\s+(.*)$/;

// buildList reads a list starting at lines[i]. Items indented further than
// the list's own go in a list inside the item before them (so numbered
// steps can have bullets under them and keep counting); indented lines that
// aren't items continue the item before them.
export function buildList(lines, i) {
  const first = LIST_ITEM.exec(lines[i]);
  const indent = first[1].length, ordered = /\d/.test(first[2]);
  const list = h(ordered ? "ol" : "ul");
  if (ordered && parseInt(first[2], 10) > 1) list.start = parseInt(first[2], 10);
  let li = null;
  while (i < lines.length) {
    const m = LIST_ITEM.exec(lines[i]);
    if (!m) {
      if (li && /^\s+\S/.test(lines[i])) { li.append(h("br"), ...inline(lines[i].trim())); i++; continue; }
      break;
    }
    const ind = m[1].length;
    if (ind > indent && li) { const [sub, next] = buildList(lines, i); li.append(sub); i = next; continue; }
    if (ind < indent || /\d/.test(m[2]) !== ordered) break;
    li = h("li", {}, inline(m[3]));
    list.append(li);
    i++;
  }
  return [list, i];
}

export function appendBlock(frag, lines) {
  const kinds = [
    { re: LIST_ITEM, list: true },
    { re: /^>\s?/, make: (ls) => h("blockquote", {}, inline(ls.join("\n"))) },
  ];
  let i = 0;
  while (i < lines.length) {
    const kind = kinds.find((k) => k.re.test(lines[i]));
    if (kind?.list) {
      const [list, next] = buildList(lines, i);
      frag.append(list);
      i = next;
      continue;
    }
    if (kind) {
      const run = [];
      while (i < lines.length && kind.re.test(lines[i])) run.push(lines[i++].replace(kind.re, ""));
      frag.append(kind.make(run));
      continue;
    }
    const p = h("p");
    let first = true;
    while (i < lines.length && !kinds.some((k) => k.re.test(lines[i]))) {
      if (!first) p.append(h("br"));
      const heading = /^#{1,6}\s+(.*)$/.exec(lines[i]);
      p.append(...(heading ? [h("strong", {}, inline(heading[1]))] : inline(lines[i])));
      first = false;
      i++;
    }
    frag.append(p);
  }
}

// Links in a bot's reply carry a status (see chat/links.go): from a search,
// checked, broken, or couldn't be checked. Broken and unchecked ones are marked.
export let linkStatus = null;
export function withLinkStatus(links, fn) {
  linkStatus = links || null;
  try { return fn(); } finally { linkStatus = null; }
}
export const normURL = (u) => u.replace(/[.,;:!?*_'")]+$/, "").replace(/^https?:\/\/(www\.)?/i, "").replace(/\/+$/, "").toLowerCase();
export function linkEl(url, label) {
  let status = "";
  if (linkStatus) {
    const want = normURL(url);
    for (const [u, st] of Object.entries(linkStatus)) if (normURL(u) === want) { status = st; break; }
  }
  const a = h("a", { href: url, target: "_blank", rel: "noopener noreferrer nofollow" }, label);
  if (status === "broken") {
    a.className = "link-broken";
    a.title = "This page doesn't seem to exist (checked when the reply was written). The bot may have made it up.";
    return [a, h("span", { class: "link-flag broken", "aria-label": "broken link", title: a.title }, " ⚠")];
  }
  if (status === "unknown") {
    a.className = "link-unverified";
    a.title = "Not from a web search, and it couldn't be checked: it may not exist.";
    return [a, h("span", { class: "link-flag", "aria-label": "unverified link", title: a.title }, " ?")];
  }
  return [a];
}

export function inline(text) {
  const out = [];
  const re = /(`[^`\n]+`)|(\*\*[^*\n]+\*\*)|(\*[^*\n]+\*|_[^_\n]+_)|(\[[^\]\n]+\]\(https?:\/\/[^\s)]+\))|(https?:\/\/[^\s<]+[^\s<.,;:!?)\]'"])|(@[A-Za-z0-9_.-]+)/g;
  let last = 0, m;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const t = m[0];
    if (m[1]) out.push(h("code", {}, t.slice(1, -1)));
    else if (m[2]) out.push(h("strong", {}, t.slice(2, -2)));
    else if (m[3]) out.push(h("em", {}, t.slice(1, -1)));
    else if (m[4]) {
      const [, label, url] = /^\[([^\]]+)\]\((.+)\)$/.exec(t);
      out.push(...linkEl(url, label));
    } else if (m[5]) out.push(...linkEl(t, t));
    else if (m[6]) {
      const handle = t.slice(1).replace(/[.]+$/, "");
      const known = state.current?.participants.find((p) => p.id.toLowerCase() === handle.toLowerCase() || profileOf(p.kind, p.id).name.toLowerCase() === handle.toLowerCase());
      if (known) {
        const isMe = known.kind === "user" && known.id === state.me.id;
        out.push(h("span", { class: "mention" + (isMe ? " me" : "") }, "@" + handle));
        if (t.length > handle.length + 1) out.push(t.slice(handle.length + 1));
      } else out.push(t);
    }
    last = m.index + t.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

// ---------------------------------------------------------------- composer & mentions

export function wireComposer() {
  wireLongPress();
  const input = $("#input");
  const autosize = () => { input.style.height = "auto"; input.style.height = Math.min(input.scrollHeight, innerHeight * 0.4) + "px"; };
  input.addEventListener("input", (e) => { autosize(); if (!e.isComposing) completeShortcode(); updateMentions(); });
  input.addEventListener("keydown", (e) => {
    if (!$("#mention-pop").hidden && handleMentionKey(e)) return;
    if (e.key === "ArrowUp" && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing && input.value === "" &&
      !state.attach.items.length && editLast()) { e.preventDefault(); return; }
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing && !enterAddsLine(input, e)) { e.preventDefault(); $("#composer").requestSubmit(); }
    if (e.key === "Escape" && $(".stop-reply")) { e.preventDefault(); stopReplies(); }
    else if (e.key === "Escape" && state.replyTo) { e.preventDefault(); clearReply(); }
  });
  input.addEventListener("blur", () => setTimeout(() => ($("#mention-pop").hidden = true), 150));
  input.addEventListener("focus", () => { if (!emojiLoading) setTimeout(() => loadEmoji().catch(() => {}), 300); }, { once: true });
  wireAttachments();
  wireCodeFormatting(input);
  $("#btn-code-fmt").addEventListener("click", () => formatCode(input));
  $("#btn-emoji").addEventListener("click", (e) => {
    openEmojiPicker($("#btn-plus") || e.currentTarget, (emoji) => insertAtCursor(input, emoji), { title: "Add an emoji" }); // the menu closes: open by the + (composertools.js)
  });
  wireDictation(); // click, hold, or Ctrl+Space (media.js)
  wireToolsMenu(); // the + menu (composertools.js)
  $("#composer").addEventListener("submit", async (e) => {
    e.preventDefault();
    let content = input.value.replace(/^\s*\n|\s+$/g, ""); // (keeps the first line's indentation)
    if (!/^\s*```/.test(content)) content = content.trim();
    const cc = codeCommand(content, input);
    if (cc?.typed) return;
    if (cc?.send) content = cc.send;
    if (state.attach.items.length && state.current) { if (e2eOn(state.current.id)) sendE2EAttachments(content); else sendPictures(content); return; }
    if (!content || !state.current) return;
    if (e2eOn(state.current.id)) {
      const reply = state.replyTo?.conversation_id === state.current.id ? state.replyTo.id : undefined;
      input.value = ""; autosize();
      try { await sendE2E(state.current.id, content, reply); if (reply) clearReply(); }
      catch (err) { input.value = content; autosize(); fail(err); }
      return;
    }
    const kcmd = /^\/compact(?:\s+([\s\S]*))?$/i.exec(content);
    if (kcmd) {
      const m = /^@([A-Za-z0-9_.-]+)\s*([\s\S]*)$/.exec((kcmd[1] || "").trim());
      input.value = ""; autosize();
      try {
        const res = await rpc("compactConversation", { conversation_id: state.current.id, bot: m ? m[1] : "", focus: (m ? m[2] : kcmd[1] || "").trim() });
        const n = (res?.bots || []).length;
        toast(`Compacting for ${n === 1 ? profileOf("bot", res.bots[0]).name : n + " bots"}… a note appears when it's done.`);
      } catch (err) { input.value = content; autosize(); fail(err); }
      return;
    }
    const pcmd = /^\/poll\b\s*([\s\S]*)$/i.exec(content);
    if (pcmd) {
      const parts = pcmd[1].split("|").map((x) => x.trim()).filter(Boolean);
      input.value = ""; autosize();
      createPollDialog(parts[0] || "", parts.slice(1));
      return;
    }
    const vcmd = /^\/(video|clip|film)\b\s*([\s\S]*)$/i.exec(content);
    if (vcmd && videosReady()) {
      input.value = ""; autosize();
      if (!vcmd[2].trim()) { createVideo(); return; }
      try { await startVideo({ prompt: vcmd[2].trim() }); }
      catch (err) { input.value = content; autosize(); fail(err); }
      return;
    }
    const command = /^\/(image|img|picture)\b\s*([\s\S]*)$/i.exec(content);
    if (command && imagesReady()) {
      input.value = ""; autosize();
      if (!command[2].trim()) { createPicture(); return; }
      try { await rpc("generateImage", { conversation_id: state.current.id, prompt: command[2].trim() }); }
      catch (err) { input.value = content; autosize(); fail(err); }
      return;
    }
    input.value = ""; autosize();
    try {
      const reply = state.replyTo?.conversation_id === state.current.id ? state.replyTo.id : undefined;
      const res = await rpc("send", { conversation_id: state.current.id, content, reply_to: reply });
      if (reply) clearReply();
      if (/shared with/.test(res?.note || "")) toast(sentence(res.note) + ".");
      if (state.archivedMine[state.current.id]) { delete state.archivedMine[state.current.id]; renderSidebar(); renderHeader(); renderMembers(); }
    } catch (err) {
      input.value = content; autosize();
      fail(err);
    }
  });
}

export let mentionIndex = 0;
export function mentionCandidates(prefix) {
  const q = prefix.toLowerCase();
  return state.current.participants
    .filter((p) => !(p.kind === "user" && p.id === state.me.id) && !(p.kind === "bot" && botLocked(p.id)))
    .map((p) => ({ ...p, label: profileOf(p.kind, p.id).name }))
    .filter((p) => p.id.toLowerCase().startsWith(q) || p.label.toLowerCase().startsWith(q))
    .sort((a, b) => (a.kind === b.kind ? a.label.localeCompare(b.label) : a.kind === "bot" ? -1 : 1))
    .slice(0, 8);
}
export function currentMention() {
  const input = $("#input");
  const before = input.value.slice(0, input.selectionStart);
  const m = /(^|\s)@([A-Za-z0-9_.-]*)$/.exec(before);
  return m ? { prefix: m[2], start: before.length - m[2].length - 1 } : null;
}
// currentSlash: "/na" typed at the very start of the message.
// (Several may start a message: "/lease-review /client-memo …"; this is the
// one being typed, after any finished ones.)
function currentSlash() {
  const input = $("#input");
  const m = /^((?:\s*\/[a-z0-9-]+\s+){0,2})\/([a-z0-9-]*)$/.exec(input.value.slice(0, input.selectionStart));
  return m ? { prefix: m[2], before: m[1] } : null;
}
function updateSlash(pop) {
  const cur = state.current && currentSlash();
  const builtIn = cur?.before ? [] : [{ name: "code", description: "Send what follows as code, spacing kept (/code python …)" }];
  if (!cur?.before && state.current?.participants?.some((p) => p.kind === "bot") && !e2eOn(state.current.id)) {
    builtIn.push({ name: "compact", description: "Fold the conversation so far into the bots' summaries, so their prompts start short (/compact @bot keep …)" });
  }
  const taken = new Set((cur?.before || "").match(/[a-z0-9-]+/g) || []);
  const opts = cur ? [...builtIn, ...(state.skillsHere || [])].filter((s) => s.name.startsWith(cur.prefix) && !taken.has(s.name)).slice(0, 8) : [];
  if (!opts.length) return false;
  pop._kind = "skill";
  mentionIndex = Math.min(mentionIndex, opts.length - 1);
  pop.replaceChildren(...opts.map((s, i) => h("button", {
    type: "button", class: "mention-opt skill-opt", role: "option", "aria-selected": String(i === mentionIndex),
    onmousedown: (e) => { e.preventDefault(); insertSlash(s); },
  }, h("span", { class: "skill-glyph-sm", "aria-hidden": "true" }, "/"), h("span", {}, h("strong", {}, s.name), " ", h("small", { class: "subtle" }, s.description + (s.plugin ? ` · from ${s.plugin}` : ""))))));
  pop.hidden = false;
  pop._opts = opts;
  return true;
}
function insertSlash(s) {
  const input = $("#input");
  const cur = currentSlash();
  if (!s || !cur) return;
  const text = cur.before + "/" + s.name + " ";
  input.value = text + input.value.slice(input.selectionStart);
  input.setSelectionRange(text.length, text.length);
  $("#mention-pop").hidden = true;
  mentionIndex = 0;
  input.focus();
}
export function updateMentions() {
  const pop = $("#mention-pop");
  if (updateSlash(pop)) return;
  const cur = state.current && currentMention();
  const opts = cur ? mentionCandidates(cur.prefix) : [];
  if (!opts.length) { updateShortcodes(); return; }
  pop._kind = "mention";
  mentionIndex = Math.min(mentionIndex, opts.length - 1);
  pop.replaceChildren(...opts.map((p, i) => h("button", {
    type: "button", class: "mention-opt", role: "option", "aria-selected": String(i === mentionIndex),
    onmousedown: (e) => { e.preventDefault(); insertMention(p); },
  }, avatar(p.kind, p.id, "sm"), h("span", {}, p.label), h("span", { class: "handle" }, "@" + p.id))));
  pop.hidden = false;
  pop._opts = opts;
}
export function handleMentionKey(e) {
  const pop = $("#mention-pop");
  const opts = pop._opts || [];
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    mentionIndex = (mentionIndex + (e.key === "ArrowDown" ? 1 : -1) + opts.length) % opts.length;
    updateMentions();
    return true;
  }
  if (e.key === "Enter" || e.key === "Tab") {
    e.preventDefault();
    if (pop._kind === "emoji") insertShortcode(opts[mentionIndex]); else if (pop._kind === "skill") insertSlash(opts[mentionIndex]); else insertMention(opts[mentionIndex]);
    return true;
  }
  if (e.key === "Escape") { pop.hidden = true; return true; }
  return false;
}
export function insertMention(p) {
  const input = $("#input");
  const cur = currentMention();
  if (!cur || !p) return;
  const after = input.value.slice(input.selectionStart);
  const text = "@" + p.id + " ";
  input.value = input.value.slice(0, cur.start) + text + after;
  const pos = cur.start + text.length;
  input.setSelectionRange(pos, pos);
  $("#mention-pop").hidden = true;
  mentionIndex = 0;
  input.focus();
}

// ---------------------------------------------------------------- replies

export const replyIcon = () => svgIcon('<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="M9 14L4 9l5-5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/><path d="M4 9h10a6 6 0 0 1 6 6v4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>');

export function replyButton(m) {
  return h("button", { class: "msg-act", type: "button", title: "Reply to this message", "aria-label": "Reply", onclick: () => startReply(m) }, replyIcon());
}

export function excerptOf(m) {
  if (m.data?.e2e) { const p = state.e2e.plain.get(m.id); return typeof p === "string" ? (p.length > 160 ? p.slice(0, 160) + "…" : p || "(" + (state.e2e.files.get(m.id)?.[0]?.name || "a file") + ")") : "🔒 Encrypted message"; }
  const t = (m.content || "").replace(/\[(image|video)[^\]]*\]/gi, "").replace(/\s+/g, " ").trim();
  if (t) return t.length > 160 ? t.slice(0, 160) + "…" : t;
  if (m.data?.images?.length) return "(a picture)";
  if (m.data?.docs?.length) return "(" + m.data.docs[0].name + ")";
  if (m.data?.files?.length) return "(" + m.data.files[0].name + ")";
  return "(a message)";
}

export function startReply(m) {
  state.replyTo = { id: m.id, conversation_id: m.conversation_id, name: profileOf(m.author_kind, m.author_id).name, excerpt: excerptOf(m) };
  renderReplyBar();
  $("#input").focus();
}

export function clearReply() {
  state.replyTo = null;
  renderReplyBar();
}

export function renderReplyBar() {
  const bar = $("#reply-bar");
  const r = state.replyTo;
  if (!r || r.conversation_id !== state.current?.id) { bar.hidden = true; bar.replaceChildren(); return; }
  bar.hidden = false;
  bar.replaceChildren(replyIcon(), h("span", { class: "reply-bar-text" }, h("strong", {}, "Replying to " + r.name), h("span", { class: "subtle" }, r.excerpt)),
    h("button", { type: "button", class: "btn btn-quiet btn-icon", "aria-label": "Cancel the reply", title: "Cancel the reply (Esc)", onclick: clearReply }, "×"));
}

// replyQuote: the quoted message above a reply; clicking it goes there.
export function replyQuote(r) {
  const name = profileOf(r.author_kind, r.author_id).name || r.author_name;
  return h("button", { type: "button", class: "reply-quote", title: "Go to the message",
    onclick: () => {
      const target = state.msgs.find((x) => x.id === r.id);
      const li = target && document.querySelector(`#messages li[data-seq="${target.seq}"]`);
      if (!li) { toast("That message is further back in the conversation."); return; }
      li.scrollIntoView({ block: "center", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
      li.classList.remove("flash"); void li.offsetWidth; li.classList.add("flash");
    } }, h("strong", {}, name), h("span", {}, (() => { const p = state.e2e.plain.get(r.id); return typeof p === "string" ? p.slice(0, 160) : r.excerpt; })()));
}

// ---------------------------------------------------------------- documents

export function docExt(name) { const e = (name.split(".").pop() || "").toUpperCase(); return e.length <= 5 ? e : "DOC"; }

export function sizeText(n) {
  return n >= 1048576 ? (n / 1048576).toFixed(1) + " MB" : n >= 1024 ? Math.round(n / 1024) + " KB" : n + " bytes";
}

export function docChips(m) {
  const marks = !!state.documents?.marks;
  const mine = m.author_id === state.me?.id || state.me?.is_admin;
  const mark = (d) => {
    if (!marks || m.author_kind === "bot") return null;
    const on = !!state.docCloud?.[d.id];
    const label = on ? "OK for cloud models" : "Local models only";
    if (!mine) return h("span", { class: "doc-mark subtle" + (on ? " on" : "") }, label);
    const b = h("button", { type: "button", class: "doc-mark" + (on ? " on" : ""), title: on ? "Bots on cloud models can read it. Press to keep it to local models." : "Only bots on your own network can read it. Press to let cloud models read it too." }, label);
    b.addEventListener("click", async () => {
      try {
        const r = await rpc("setConvDocCloud", { conversation_id: m.conversation_id, doc: d.id, on: !on });
        state.docCloud = r.cloud || {};
        b.replaceWith(mark(d));
      } catch (err) { toast(err.message, true); }
    });
    return b;
  };
  return h("div", { class: "doc-chips" }, m.data.docs.map((d) => h("span", { class: "doc-chip-wrap" }, h("a", {
    class: "doc-chip", href: `/ui/doc/${encodeURIComponent(m.conversation_id)}/${encodeURIComponent(d.id)}`, download: d.name,
    title: `Download ${d.name}`,
  }, h("span", { class: "doc-ext" }, docExt(d.name)), h("span", { class: "doc-meta" }, h("span", { class: "doc-name" }, d.name),
    h("span", { class: "subtle" }, [sizeText(d.bytes), d.pages ? `${d.pages} ${d.kind === "pptx" ? "slide" : d.kind === "xlsx" ? "sheet" : "page"}${d.pages === 1 ? "" : "s"}` : ""].filter(Boolean).join(" · ")))), mark(d))));
}

// fileChips: files shared for download (chat/sharedfiles.go). The server
// sends them as plain bytes under the name they were shared with.
function fileChips(m) {
  return h("div", { class: "doc-chips" }, m.data.files.map((f) => h("span", { class: "doc-chip-wrap" }, h("a", {
    class: "doc-chip" + (f.kind === "programs" ? " doc-chip-program" : ""), href: `/ui/file/${encodeURIComponent(m.conversation_id)}/${encodeURIComponent(f.id)}`, download: f.name,
    title: f.kind === "programs" ? `Download ${f.name}. It's a program: open it only if you trust who sent it.` : `Download ${f.name}`,
  }, h("span", { class: "doc-ext" }, f.name.includes(".") ? docExt(f.name) : "FILE"), h("span", { class: "doc-meta" }, h("span", { class: "doc-name" }, f.name),
    h("span", { class: "subtle" }, [sizeText(f.bytes), f.kind === "archives" ? "Compressed file" : f.kind === "programs" ? "Program" : ""].filter(Boolean).join(" · ")))))));
}

// A bot's library (library.js).
export { libraryFields, readNote } from "./library.js";

// ---------------------------------------------------------------- scheduled posts

export const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

export async function showSchedules() {
  const c = state.current;
  if (!c) return;
  const res = await rpc("listSchedules", { conversation_id: c.id });
  const items = res.schedules || [];
  const fmt = (t) => t && !t.startsWith("0001") ? new Date(t).toLocaleString([], { weekday: "short", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }) : "";
  const bots = c.participants.filter((p) => p.kind === "bot");
  dialog({
    title: "Scheduled posts",
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Have a bot post here on a schedule: a morning summary, a weekly check of the stock, a reminder. It runs as the person who set it up, with what they're allowed to use."),
      items.length ? h("div", { class: "pick-list" }, items.map((it) => {
        const sc = it.schedule;
        const status = !sc.enabled ? "Off" + (sc.last_error ? ": " + sc.last_error : "") :
          "Next: " + fmt(sc.next_run) + (sc.last_error ? ` · Last time: ${sc.last_error}` : sc.runs ? ` · Posted ${sc.runs} time${sc.runs === 1 ? "" : "s"}` : "");
        return h("div", { class: "pick sched-row" },
          avatar("bot", sc.bot, "sm"),
          h("span", { class: "who" }, h("strong", {}, profileOf("bot", sc.bot).name + " · " + it.when + (sc.tz !== Intl.DateTimeFormat().resolvedOptions().timeZone ? ` (${sc.tz})` : "")),
            h("small", {}, sc.task), h("small", { class: sc.last_error ? "warn" : "subtle" }, status + ` · Set up by ${it.by_name}`)),
          it.can_edit ? h("span", { class: "row" },
            h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => {
              try { await rpc("runScheduleNow", { id: sc.id }); toast(profileOf("bot", sc.bot).name + " is posting now."); closeDialog(); } catch (err) { fail(err); }
            } }, "Run now"),
            h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => editSchedule(sc) }, "Edit")) : null);
      })) : h("p", {}, "No scheduled posts here yet."),
      bots.length ? null : h("p", { class: "subtle" }, "Add a bot to this conversation first.")),
    actions: [h("span", { class: "spacer" }), bots.length ? action("Add a scheduled post", async () => editSchedule(null), "btn btn-primary") : null].filter(Boolean),
  });
}

export function editSchedule(sc) {
  const c = state.current;
  const isNew = !sc;
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  sc = sc || { bot: "", task: "", repeat: "weekdays", time: "08:00", days: [1], hours: 4, date: "", tz, enabled: true };
  const bots = c.participants.filter((p) => p.kind === "bot");
  const f = {
    bot: h("select", {}, az(bots, (b) => profileOf("bot", b.id).name).map((b) => h("option", { value: b.id, selected: b.id === sc.bot }, profileOf("bot", b.id).name))),
    task: h("textarea", { rows: "3", maxlength: "2000", placeholder: "e.g. Summarise yesterday's conversation in five bullet points, then list open questions." }, sc.task || ""),
    repeat: h("select", {}, [["daily", "Every day"], ["weekdays", "Weekdays (Mon–Fri)"], ["weekly", "On certain days"], ["hourly", "Every few hours"], ["once", "Once"]]
      .map(([v, l]) => h("option", { value: v, selected: v === sc.repeat }, l))),
    time: h("input", { type: "time", value: sc.time || "08:00", required: true }),
    hours: h("select", {}, [1, 2, 3, 4, 6, 8, 12, 24].map((n) => h("option", { value: String(n), selected: n === (sc.hours || 4) }, n === 1 ? "Every hour" : `Every ${n} hours`))),
    date: h("input", { type: "date", value: sc.date || new Date(Date.now() + 864e5).toISOString().slice(0, 10) }),
    enabled: h("input", { type: "checkbox", checked: sc.enabled !== false }),
  };
  const dayBoxes = WEEKDAYS.map((d, i) => h("label", { class: "day-pick" }, h("input", { type: "checkbox", value: String(i), checked: (sc.days || []).includes(i) }), h("span", {}, d)));
  const timeRow = h("label", {}, "At", f.time), daysRow = h("div", { class: "day-picks", role: "group", "aria-label": "Days" }, dayBoxes);
  const hoursRow = h("label", {}, "How often", f.hours), dateRow = h("label", {}, "On", f.date);
  const showRows = () => {
    const r = f.repeat.value;
    timeRow.hidden = r === "hourly"; daysRow.hidden = r !== "weekly"; hoursRow.hidden = r !== "hourly"; dateRow.hidden = r !== "once";
  };
  f.repeat.addEventListener("change", showRows);
  showRows();
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("deleteSchedule", { id: sc.id });
    toast("Scheduled post deleted"); await showSchedules();
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action(isNew ? "Schedule it" : "Save", async () => {
    const out = {
      id: sc.id || "", conversation_id: c.id, bot: f.bot.value, task: f.task.value.trim(), repeat: f.repeat.value,
      time: f.time.value, hours: Number(f.hours.value), date: f.date.value, tz: isNew ? tz : sc.tz, enabled: f.enabled.checked,
      days: dayBoxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => Number(x.value)),
    };
    const r = await rpc("saveSchedule", out);
    ed.dirty.clean();
    toast(r.schedule.enabled ? `Scheduled. Next post: ${new Date(r.schedule.next_run).toLocaleString([], { weekday: "short", hour: "numeric", minute: "2-digit" })}.` : "Saved (switched off).");
    await showSchedules();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add a scheduled post" : "Edit the scheduled post",
    actions: acts,
    sections: [{ id: "post", label: "Scheduled post", hint: "A bot posts here on a schedule.",
      els: [h("label", {}, "Bot", f.bot),
        h("label", {}, h("span", {}, "What should it do? ", h("span", { class: "sub" }, "the bot reads this each time, with the conversation so far")), f.task),
        h("div", { class: "grid-2" }, h("label", {}, "When", f.repeat), timeRow, hoursRow, dateRow),
        daysRow,
        h("p", { class: "subtle" }, `Times are in ${isNew ? tz : sc.tz}.`),
        h("label", { class: "pick-check" }, f.enabled, h("span", {}, "Switched on"))] }],
  });
}

// ---------------------------------------------------------------- more (pin, save, copy)

export let menuEl = null;
export function closeMenu() {
  if (!menuEl) return;
  document.removeEventListener("pointerdown", menuEl.onDown, true);
  document.removeEventListener("keydown", menuEl.onKey, true);
  menuEl.el.remove();
  menuEl.anchor?.setAttribute("aria-expanded", "false");
  menuEl = null;
}
export function openMenu(anchor, items) {
  const again = menuEl?.anchor === anchor;
  closeMenu();
  if (again) return;
  const el = h("div", { class: "pop-menu", role: "menu" }, items.filter(Boolean).map(([label, fn]) =>
    h("button", { type: "button", role: "menuitem", onclick: () => { closeMenu(); fn(); } }, label)));
  document.body.append(el);
  const r = anchor.getBoundingClientRect();
  el.style.top = Math.min(r.bottom + 4, innerHeight - el.offsetHeight - 8) + "px";
  el.style.left = Math.max(8, Math.min(r.right - el.offsetWidth, innerWidth - el.offsetWidth - 8)) + "px";
  const onDown = (e) => { if (!el.contains(e.target) && !anchor.contains(e.target)) closeMenu(); };
  const onKey = (e) => { if (e.key === "Escape") { e.preventDefault(); closeMenu(); anchor.focus(); } };
  document.addEventListener("pointerdown", onDown, true);
  document.addEventListener("keydown", onKey, true);
  menuEl = { el, anchor, onDown, onKey };
  anchor.setAttribute("aria-expanded", "true");
  el.querySelector("button")?.focus();
}

export function moreButton(m) {
  return h("button", { class: "msg-act", type: "button", title: "More", "aria-label": "More actions", "aria-haspopup": "menu",
    onclick: (e) => {
      const anchorLi = e.currentTarget.closest("li.msg");
      const c = state.current;
      const pinned = state.pins.some((p) => p.id === m.id);
      const saved = state.savedSet.has(m.conversation_id + ":" + m.id);
      const text = m.data?.e2e ? state.e2e.plain.get(m.id) : m.content;
      openMenu(e.currentTarget, [
        c && isMember(c) && !c.archived_at ? [pinned ? "Unpin" : "Pin for everyone", () => setPin(m, !pinned)] : null,
        [saved ? "Remove from saved" : "Save for me", () => setSaved(m, !saved)],
        typeof text === "string" && text ? ["Copy text", () => navigator.clipboard?.writeText(text).then(() => toast("Copied"), () => toast("Couldn't copy", true))] : null,
        translatable(m) ? ["Translate", () => translateMessage(m, anchorLi)] : null,
        m.author_kind === "bot" && m.kind === "message" && !m.data?.e2e && m.content && state.web?.ready && m.data?.check?.status !== "running" && c && isMember(c)
          ? [m.data?.check ? "Double-check again" : "Double-check facts", () => checkFacts(m)] : null,
      ]);
    } }, svgIcon('<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><circle cx="5" cy="12" r="1.8" fill="currentColor"/><circle cx="12" cy="12" r="1.8" fill="currentColor"/><circle cx="19" cy="12" r="1.8" fill="currentColor"/></svg>'));
}

// ---------------------------------------------------------------- pins and saved

export async function refreshPins() {
  const c = state.current;
  if (!c) return;
  try {
    const r = await rpc("listPins", { conversation_id: c.id });
    if (state.current?.id === c.id) { state.pins = r.pins || []; renderPinCount(); }
  } catch { /* keep what we had */ }
}

export function renderPinCount() {
  const n = state.pins?.length || 0;
  const b = $("#btn-pins");
  b.querySelector(".pin-count").textContent = n ? String(n) : "";
  b.title = n ? `${n} pinned message${n === 1 ? "" : "s"}` : "Pinned messages";
}

export async function setPin(m, on) {
  try {
    state.pins = (await rpc("pinMessage", { conversation_id: m.conversation_id, message_id: m.id, on })).pins || [];
    renderPinCount();
    toast(on ? "Pinned for everyone here" : "Unpinned");
  } catch (err) { fail(err); }
}

export async function setSaved(m, on) {
  try {
    await rpc("saveMessage", { conversation_id: m.conversation_id, message_id: m.id, on });
    const key = m.conversation_id + ":" + m.id;
    if (on) state.savedSet.add(key); else state.savedSet.delete(key);
    toast(on ? "Saved. Find it under Saved messages." : "Removed from saved");
  } catch (err) { fail(err); }
}

export async function loadSaved() {
  try {
    const r = await rpc("listSaved", {});
    state.savedSet = new Set((r.saved || []).map((x) => x.pin.conversation_id + ":" + x.pin.id));
    return r.saved || [];
  } catch { return []; }
}

// jumpTo shows a message if it's loaded (after opening its conversation).
export async function jumpTo(convId, msgId) {
  if (state.current?.id !== convId) await openConversation(convId);
  const target = state.msgs.find((x) => x.id === msgId);
  const li = target && document.querySelector(`#messages li[data-seq="${target.seq}"]`);
  if (!li) { toast("That message is further back: scroll up and press \"Show earlier messages\"."); return; }
  li.scrollIntoView({ block: "center" });
  li.classList.remove("flash"); void li.offsetWidth; li.classList.add("flash");
}

export function pinRow(p, extra, onOpen) {
  const when = new Date(p.created_at).toLocaleDateString([], { month: "short", day: "numeric" });
  const plain = state.e2e.plain.get(p.id);
  return h("div", { class: "pick pin-row" },
    avatar(p.author_kind, p.author_id, "sm"),
    h("button", { type: "button", class: "who link-like", onclick: onOpen },
      h("strong", {}, (profileOf(p.author_kind, p.author_id).name || p.author_name) + " · " + when + (extra ? " · " + extra : "")),
      h("small", {}, typeof plain === "string" ? plain.slice(0, 200) : p.excerpt)),
    null);
}

export async function showPins() {
  const c = state.current;
  if (!c) return;
  await refreshPins();
  const member = isMember(c) && !c.archived_at;
  dialog({
    title: "Pinned messages",
    body: h("div", { class: "stack" },
      state.pins.length ? h("div", { class: "pick-list" }, state.pins.map((p) => {
        const row = pinRow(p, "", () => { closeDialog(); jumpTo(c.id, p.id); });
        if (member) row.append(h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => { await setPin({ id: p.id, conversation_id: c.id }, false); showPins(); } }, "Unpin"));
        return row;
      })) : h("p", { class: "subtle" }, "Nothing pinned yet. Pin a message from its ⋯ menu: everyone here sees it in this list.")),
  });
}

export async function showSaved() {
  const items = await loadSaved();
  dialog({
    title: "Saved messages",
    body: h("div", { class: "stack" },
      items.length ? h("div", { class: "pick-list" }, items.map(({ pin, conversation, kind }) => {
        const where = kind === "direct" ? "direct chat" : (conversation || "a room");
        const row = pinRow(pin, where, () => { closeDialog(); jumpTo(pin.conversation_id, pin.id).catch(fail); });
        row.append(h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => { await setSaved({ id: pin.id, conversation_id: pin.conversation_id }, false); showSaved(); } }, "Remove"));
        return row;
      })) : h("p", { class: "subtle" }, "Nothing saved yet. Save a message from its ⋯ menu: only you see this list.")),
  });
}

// ---------------------------------------------------------------- link previews

export function previewCard(m) {
  const p = m.data.preview;
  let host = p.site;
  try { host = host || new URL(p.url).hostname; } catch { /* keep */ }
  const img = p.image_id ? h("img", { class: "lp-img", alt: "", loading: "lazy", src: `/ui/media/${m.conversation_id}/${p.image_id}.${p.image_ext || "png"}`,
    width: p.width || undefined, height: p.height || undefined }) : null;
  return h("a", { class: "link-preview" + (img && p.width && p.width < p.height * 1.3 ? " lp-small" : ""), href: p.url, target: "_blank", rel: "noopener noreferrer nofollow" },
    img, h("span", { class: "lp-text" }, h("span", { class: "lp-site" }, host), h("strong", { class: "lp-title" }, p.title),
      p.description ? h("span", { class: "lp-desc" }, p.description) : null));
}

// ---------------------------------------------------------------- polls

export function createPollDialog(question, options) {
  const c = state.current;
  if (!c) return;
  const q = h("input", { value: question, maxlength: "300", placeholder: "e.g. Where should we eat on Friday?" });
  const list = h("div", { class: "stack-tight" });
  const addOpt = (v = "") => {
    if (list.children.length >= 10) return;
    const inp = h("input", { value: v, maxlength: "120", placeholder: `Answer ${list.children.length + 1}`, "aria-label": `Answer ${list.children.length + 1}` });
    list.append(inp);
    return inp;
  };
  for (const o of options) addOpt(o);
  while (list.children.length < 2) addOpt();
  const more = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => addOpt()?.focus() }, "+ Add an answer");
  const multi = h("input", { type: "checkbox" });
  dialog({
    form: true,
    title: "Start a poll",
    body: h("div", { class: "stack" }, h("label", {}, "Question", q), h("div", { class: "stack-tight" }, h("span", { class: "field-label" }, "Answers"), list, h("div", {}, more)),
      h("label", { class: "pick-check" }, multi, h("span", {}, "People can choose more than one answer"))),
    actions: [h("span", { class: "spacer" }), action("Post the poll", async () => {
      await rpc("createPoll", { conversation_id: c.id, question: q.value, options: [...list.querySelectorAll("input")].map((x) => x.value), multi: multi.checked });
      closeDialog();
      scrollToBottom(true);
    }, "btn btn-primary")],
  });
  setTimeout(() => (question ? list.querySelector("input") : q).focus(), 50);
}

export function pollCard(m) {
  const p = m.data.poll;
  const c = state.current;
  const me = state.me.id;
  const total = new Set(p.options.flatMap((o) => o.votes || [])).size;
  const can = c && isMember(c) && !c.archived_at && !p.closed;
  const mineNow = new Set(p.options.filter((o) => (o.votes || []).includes(me)).map((o) => o.id));
  const vote = async (id) => {
    const next = new Set(mineNow);
    if (p.multi) { if (next.has(id)) next.delete(id); else next.add(id); }
    else if (next.has(id)) next.clear(); else { next.clear(); next.add(id); }
    try { const r = await rpc("votePoll", { conversation_id: m.conversation_id, message_id: m.id, options: [...next] }); updatePoll(m.conversation_id, m.id, r.poll); }
    catch (err) { fail(err); }
  };
  const mayClose = c && isMember(c) && ((m.author_kind === "user" && m.author_id === me) || state.me.is_admin || c.created_by === me);
  return h("div", { class: "poll" + (p.closed ? " closed" : ""), dataset: { mid: m.id } },
    h("p", { class: "poll-q" }, p.question),
    h("div", { class: "poll-opts", role: p.multi ? "group" : "radiogroup", "aria-label": p.question }, p.options.map((o) => {
      const n = (o.votes || []).length, pct = total ? Math.round(100 * n / total) : 0, mine = mineNow.has(o.id);
      const names = (o.votes || []).map((u) => (u === me ? "You" : profileOf("user", u).name));
      return h("button", { type: "button", class: "poll-opt" + (mine ? " mine" : ""), disabled: !can, role: p.multi ? "checkbox" : "radio", "aria-checked": String(mine),
        title: names.length ? names.join(", ") : "No votes yet", onclick: () => vote(o.id) },
        h("span", { class: "poll-bar", style: `width:${pct}%` }),
        h("span", { class: "poll-label" }, (mine ? "✓ " : "") + o.text), h("span", { class: "poll-n" }, `${n}${total ? ` · ${pct}%` : ""}`));
    })),
    h("p", { class: "poll-foot subtle" }, `${total} ${total === 1 ? "person" : "people"} voted` + (p.multi ? " · several answers allowed" : "") + (p.closed ? " · closed" : ""),
      mayClose ? h("button", { type: "button", class: "link-btn", onclick: async () => {
        try { const r = await rpc("closePoll", { conversation_id: m.conversation_id, message_id: m.id, closed: !p.closed }); updatePoll(m.conversation_id, m.id, r.poll); } catch (err) { fail(err); }
      } }, p.closed ? "Reopen" : "Close the poll") : null));
}

export function updatePoll(convID, msgID, poll) {
  if (state.current?.id !== convID || !poll) return;
  const m = findMsg(msgID);
  if (!m) return;
  m.data = { ...(m.data || {}), poll };
  document.querySelectorAll(`.poll[data-mid="${CSS.escape(msgID)}"]`).forEach((el) => el.replaceWith(pollCard(m)));
}

// ---------------------------------------------------------------- download my data

export function exportFields() {
  return h("div", { class: "stack" }, h("p", { class: "section-label" }, "Your data"),
    h("p", { class: "subtle" }, "Download everything the Lounge keeps about you: your profile, every conversation you're in (with pictures and documents), saved messages, your bots and scheduled posts, as a zip."),
    h("div", {}, action("Download my data", async () => downloadData(""), "btn btn-quiet")));
}

export async function downloadData(userId) {
  const r = await rpc("exportLink", userId ? { user_id: userId } : {});
  const a = h("a", { href: r.url, download: "" });
  document.body.append(a); a.click(); a.remove();
  toast("Your download is starting. A big account can take a minute.");
}

// ---------------------------------------------------------------- emoji

// The emoji list (emoji.js, ~140 KB) loads the first time it's needed.
export let emojiIndex = null, emojiLoading = null;
export function loadEmoji() {
  if (!emojiLoading) {
    emojiLoading = import("/static/emoji.js").then(({ GROUPS }) => {
      const all = [], byCode = new Map();
      GROUPS.forEach((g, gi) => {
        for (const [e, name, codes, kw] of g.emoji) {
          const item = { e, name, codes: codes.split(" "), words: (name + " " + kw).toLowerCase(), group: gi };
          all.push(item);
          for (const c of item.codes) if (!byCode.has(c)) byCode.set(c, item);
        }
      });
      emojiIndex = { groups: GROUPS, all, byCode };
      return emojiIndex;
    }).catch((err) => { emojiLoading = null; throw err; });
  }
  return emojiLoading;
}

// searchEmoji ranks: shortcode starts with it, then a word of the name or
// keywords does, then it appears anywhere.
export function searchEmoji(q, limit) {
  q = q.toLowerCase().trim().replace(/^:|:$/g, "");
  if (!emojiIndex || !q) return [];
  const scored = [];
  for (const it of emojiIndex.all) {
    let score = -1;
    if (it.codes.some((c) => c === q)) score = 0;
    else if (it.codes.some((c) => c.startsWith(q))) score = 1;
    else if ((" " + it.words).includes(" " + q)) score = 2;
    else if (it.words.includes(q) || it.codes.some((c) => c.includes(q))) score = 3;
    if (score >= 0) scored.push([score, it]);
  }
  scored.sort((a, b) => a[0] - b[0]);
  return scored.slice(0, limit).map((x) => x[1]);
}

export const RECENT_KEY = "lounge.emoji.recent";
export function recentEmoji() {
  try { return JSON.parse(localStorage.getItem(RECENT_KEY) || "[]").filter((e) => typeof e === "string").slice(0, 24); } catch { return []; }
}
export function noteRecentEmoji(e) {
  try { localStorage.setItem(RECENT_KEY, JSON.stringify([e, ...recentEmoji().filter((x) => x !== e)].slice(0, 24))); } catch { /* private mode */ }
}

export function insertAtCursor(input, text) {
  const start = input.selectionStart ?? input.value.length, end = input.selectionEnd ?? start;
  input.value = input.value.slice(0, start) + text + input.value.slice(end);
  const pos = start + text.length;
  input.focus();
  input.setSelectionRange(pos, pos);
  input.dispatchEvent(new Event("input"));
}

// :shortcodes: in the composer. ":smi" offers 😄 😊 …; a complete ":smile:"
// turns into 😄 as you type the closing colon.
export function currentShortcode() {
  const input = $("#input");
  const before = input.value.slice(0, input.selectionStart);
  const m = /(^|[\s(\[])(:[a-z0-9_+-]{2,30})$/i.exec(before);
  return m ? { q: m[2].slice(1), start: before.length - m[2].length } : null;
}
export function updateShortcodes() {
  const pop = $("#mention-pop");
  const cur = state.current && currentShortcode();
  if (!cur) { pop.hidden = true; return; }
  if (!emojiIndex) { loadEmoji().then(() => updateMentions()).catch(() => {}); pop.hidden = true; return; }
  const opts = searchEmoji(cur.q, 8);
  if (!opts.length) { pop.hidden = true; return; }
  mentionIndex = Math.min(mentionIndex, opts.length - 1);
  pop._kind = "emoji";
  pop._opts = opts;
  pop.replaceChildren(...opts.map((it, i) => h("button", {
    type: "button", class: "mention-opt", role: "option", "aria-selected": String(i === mentionIndex),
    onmousedown: (e) => { e.preventDefault(); insertShortcode(it); },
  }, h("span", { class: "emoji-glyph" }, it.e), h("span", {}, it.name), h("span", { class: "handle" }, ":" + it.codes[0] + ":"))));
  pop.hidden = false;
}
export function insertShortcode(it) {
  const input = $("#input");
  const cur = currentShortcode();
  if (!cur || !it) return;
  const after = input.value.slice(input.selectionStart);
  input.value = input.value.slice(0, cur.start) + it.e + after;
  const pos = cur.start + it.e.length;
  input.setSelectionRange(pos, pos);
  $("#mention-pop").hidden = true;
  mentionIndex = 0;
  noteRecentEmoji(it.e);
  input.focus();
}
export function completeShortcode() {
  const input = $("#input");
  if (input.selectionStart !== input.selectionEnd) return;
  const before = input.value.slice(0, input.selectionStart);
  if (!before.endsWith(":")) return;
  if (!emojiIndex) { if (/:[a-z0-9_+-]{2,30}:$/i.test(before)) loadEmoji().then(completeShortcode).catch(() => {}); return; }
  const m = /(^|[\s(\[]):([a-z0-9_+-]{2,30}):$/i.exec(before);
  const it = m && emojiIndex.byCode.get(m[2].toLowerCase());
  if (!it) return;
  const start = before.length - m[2].length - 2;
  input.value = input.value.slice(0, start) + it.e + input.value.slice(input.selectionStart);
  input.setSelectionRange(start + it.e.length, start + it.e.length);
  noteRecentEmoji(it.e);
}

// onlyEmoji: a message of one to three emoji (shown large).
export const graphemes = typeof Intl !== "undefined" && Intl.Segmenter ? new Intl.Segmenter(undefined, { granularity: "grapheme" }) : null;
export function onlyEmoji(text) {
  const t = (text || "").replace(/\s+/g, "");
  if (!t || t.length > 40 || !graphemes) return false;
  const parts = [...graphemes.segment(t)];
  return parts.length <= 3 && parts.every(({ segment }) => /\p{Extended_Pictographic}|\p{Regional_Indicator}|⃣/u.test(segment) && !/[\p{L}]/u.test(segment));
}

// The picker: search, recent, groups. onPick gets the emoji; opts.quick puts
// a row of common reactions at the top.
export const QUICK_REACTIONS = ["👍", "❤️", "😂", "😮", "😢", "🙏", "🎉", "👎"];
export let pickerEl = null;
export function closeEmojiPicker() {
  if (!pickerEl) return;
  const { el, anchor, onKey, onDown } = pickerEl;
  pickerEl = null;
  document.removeEventListener("keydown", onKey, true);
  document.removeEventListener("pointerdown", onDown, true);
  el.remove();
  anchor?.setAttribute("aria-expanded", "false");
}
export async function openEmojiPicker(anchor, onPick, opts = {}) {
  const again = pickerEl?.anchor === anchor;
  closeEmojiPicker();
  if (again) return; // the button toggles
  const search = h("input", { type: "search", class: "emoji-search", placeholder: "Search emoji", "aria-label": "Search emoji", autocomplete: "off", spellcheck: "false" });
  const tabs = h("div", { class: "emoji-tabs", role: "tablist" });
  const grid = h("div", { class: "emoji-grid", tabindex: "-1" }, h("p", { class: "subtle" }, "Loading…"));
  const preview = h("div", { class: "emoji-preview subtle", "aria-live": "polite" }, " ");
  const el = h("div", { class: "emoji-picker", role: "dialog", "aria-label": opts.title || "Emoji" },
    opts.quick ? h("div", { class: "emoji-quick" }, QUICK_REACTIONS.map((e) => h("button", { type: "button", class: "emoji-btn", "data-e": e, title: e }, e))) : null,
    search, tabs, grid, preview);
  document.body.append(el);
  anchor?.setAttribute("aria-expanded", "true");
  const pick = (e) => { noteRecentEmoji(e); closeEmojiPicker(); onPick(e); };
  el.addEventListener("click", (ev) => {
    const b = ev.target.closest("[data-e]");
    if (b) pick(b.dataset.e);
  });
  el.addEventListener("pointerover", (ev) => {
    const b = ev.target.closest("[data-e]");
    if (b) preview.textContent = b.dataset.e + "  " + (b.title || "");
  });
  const onKey = (ev) => { if (ev.key === "Escape") { ev.stopPropagation(); ev.preventDefault(); closeEmojiPicker(); anchor?.focus?.(); } };
  const onDown = (ev) => { if (!el.contains(ev.target) && !anchor?.contains(ev.target)) closeEmojiPicker(); };
  document.addEventListener("keydown", onKey, true);
  document.addEventListener("pointerdown", onDown, true);
  pickerEl = { el, anchor, onKey, onDown };
  place();
  if (matchMedia("(hover: hover)").matches) search.focus();

  function place() {
    const small = innerWidth < 560;
    el.classList.toggle("sheet", small);
    if (small || !anchor) return;
    const r = anchor.getBoundingClientRect(), w = el.offsetWidth, ht = el.offsetHeight;
    let left = Math.min(Math.max(8, r.right - w), innerWidth - w - 8);
    let top = r.top - ht - 6;
    if (top < 8) top = Math.min(r.bottom + 6, innerHeight - ht - 8);
    el.style.left = left + "px"; el.style.top = Math.max(8, top) + "px";
  }

  let idx;
  try { idx = await loadEmoji(); } catch { grid.replaceChildren(h("p", { class: "warn" }, "Couldn't load the emoji list.")); return; }
  if (pickerEl?.el !== el) return;
  const btn = (it) => h("button", { type: "button", class: "emoji-btn", "data-e": it.e, title: it.name }, it.e);
  const sections = [];
  const recent = recentEmoji();
  if (recent.length) {
    const names = new Map(idx.all.map((it) => [it.e, it.name]));
    sections.push({ icon: "🕘", label: "Recent", items: recent.map((e) => ({ e, name: names.get(e) || "" })) });
  }
  idx.groups.forEach((g, gi) => sections.push({ icon: g.icon, label: g.label, items: idx.all.filter((it) => it.group === gi) }));
  const heads = [];
  const full = () => grid.replaceChildren(...sections.map((sec) => {
    const head = h("p", { class: "emoji-head" }, sec.label);
    heads.push(head);
    return h("div", { class: "emoji-sec" }, head, h("div", { class: "emoji-cells" }, sec.items.map(btn)));
  }));
  full();
  tabs.replaceChildren(...sections.map((sec, i) => h("button", { type: "button", class: "emoji-tab", role: "tab", title: sec.label, "aria-label": sec.label,
    onclick: () => { if (search.value) { search.value = ""; heads.length = 0; full(); } grid.scrollTop = heads[i].offsetTop - grid.offsetTop; } }, sec.icon)));
  search.addEventListener("input", () => {
    const q = search.value.trim();
    if (!q) { heads.length = 0; full(); return; }
    const found = searchEmoji(q, 120);
    grid.replaceChildren(found.length ? h("div", { class: "emoji-cells" }, found.map(btn)) : h("p", { class: "subtle" }, "No emoji found."));
    grid.scrollTop = 0;
  });
  search.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") { ev.preventDefault(); const first = grid.querySelector("[data-e]"); if (first) pick(first.dataset.e); }
  });
  place();
}

// ---------------------------------------------------------------- reactions

export function canReact(m) {
  const c = state.current;
  return !!(c && !c.archived_at && isMember(c) && m.kind === "message" && m.id);
}

export const reactIcon = () => svgIcon('<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><circle cx="11" cy="12" r="8" fill="none" stroke="currentColor" stroke-width="2"/><path d="M7.5 14a4 4 0 0 0 7 0" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><circle cx="8.5" cy="10" r="1" fill="currentColor"/><circle cx="13.5" cy="10" r="1" fill="currentColor"/><path d="M19 2.5v5M16.5 5h5" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>');

export function reactButton(m) {
  return h("button", { class: "msg-act react-btn", type: "button", title: "Add a reaction", "aria-label": "Add a reaction", "aria-haspopup": "dialog",
    onclick: (e) => pickReaction(m, e.currentTarget) }, reactIcon());
}

export function pickReaction(m, anchor) {
  openEmojiPicker(anchor, (emoji) => toggleReaction(m, emoji, true), { quick: true, title: "React" });
}

export function reactionsOf(m) { return Array.isArray(m.data?.reactions) ? m.data.reactions : []; }

export function reactionsRow(m) {
  const list = reactionsOf(m);
  const row = h("div", { class: "reactions", dataset: { mid: m.id } });
  if (!list.length) { row.hidden = true; return row; }
  const can = canReact(m);
  for (const r of list) {
    const mine = r.users.includes(state.me?.id);
    const names = r.users.map((u) => (u === state.me?.id ? "You" : profileOf("user", u).name));
    const who = names.length > 6 ? names.slice(0, 6).join(", ") + ` and ${names.length - 6} more` : names.join(", ");
    row.append(h("button", { type: "button", class: "reaction" + (mine ? " mine" : ""), "aria-pressed": String(mine), disabled: !can,
      title: `${who} reacted with ${r.emoji}`, "aria-label": `${r.emoji} ${r.users.length}: ${who}${can ? (mine ? ". Click to take yours off" : ". Click to add yours") : ""}`,
      onclick: () => toggleReaction(m, r.emoji, !mine) }, h("span", { class: "reaction-e" }, r.emoji), h("span", { class: "reaction-n" }, String(r.users.length))));
  }
  if (can) row.append(h("button", { type: "button", class: "reaction reaction-add", title: "Add a reaction", "aria-label": "Add a reaction",
    onclick: (e) => pickReaction(m, e.currentTarget) }, reactIcon()));
  return row;
}

export async function toggleReaction(m, emoji, on) {
  // Show it at once; the server's answer (and everyone's live event) settles it.
  const cur = findMsg(m.id) || m;
  const before = reactionsOf(cur).map((r) => ({ ...r, users: [...r.users] }));
  const next = before.map((r) => ({ ...r, users: [...r.users] }));
  let r = next.find((x) => x.emoji === emoji);
  if (on) { if (!r) next.push(r = { emoji, users: [] }); if (!r.users.includes(state.me.id)) r.users.push(state.me.id); }
  else if (r) { r.users = r.users.filter((u) => u !== state.me.id); }
  updateReactions(m.conversation_id, m.id, next.filter((x) => x.users.length));
  try {
    const res = await rpc("react", { conversation_id: m.conversation_id, message_id: m.id, emoji, on });
    updateReactions(m.conversation_id, m.id, res.reactions || []);
  } catch (err) {
    updateReactions(m.conversation_id, m.id, before);
    fail(err);
  }
}

export function updateReactions(convID, msgID, list) {
  if (state.current?.id !== convID) return;
  const m = findMsg(msgID);
  if (!m) return;
  m.data = { ...(m.data || {}), reactions: list };
  const old = document.querySelectorAll(`.reactions[data-mid="${CSS.escape(msgID)}"]`);
  if (!old.length) return;
  const stick = nearBottom();
  old.forEach((el) => el.replaceWith(reactionsRow(m)));
  if (stick) scrollToBottom(true);
}

// Long-press a message on a touch screen to react.
export function wireLongPress() {
  const list = $("#messages");
  let timer = null, start = null;
  const cancel = () => { clearTimeout(timer); timer = null; };
  list.addEventListener("touchstart", (e) => {
    const li = e.target.closest("li.msg");
    if (!li || e.touches.length !== 1 || e.target.closest("button, a, input, textarea, video, audio, details, .reactions")) return;
    const m = state.msgs.find((x) => String(x.seq) === li.dataset.seq);
    if (!m || !canReact(m)) return;
    start = { x: e.touches[0].clientX, y: e.touches[0].clientY };
    timer = setTimeout(() => {
      timer = null;
      navigator.vibrate?.(10);
      pickReaction(m, li.querySelector(".react-btn") || li);
    }, 500);
  }, { passive: true });
  list.addEventListener("touchmove", (e) => {
    if (timer && start && Math.hypot(e.touches[0].clientX - start.x, e.touches[0].clientY - start.y) > 10) cancel();
  }, { passive: true });
  list.addEventListener("touchend", cancel);
  list.addEventListener("touchcancel", cancel);
  // On a phone a message's buttons (reply, react, edit…) would take a third
  // of the width: they show under the message you tap instead.
  list.addEventListener("click", (e) => {
    if (!matchMedia("(hover: none) and (max-width: 640px)").matches) return;
    if (e.target.closest("button, a, input, textarea, select, video, audio, details, summary, .reactions, .msg-tools")) return;
    const li = e.target.closest("li.msg");
    if (!li || getSelection()?.toString()) return;
    const on = !li.classList.contains("show-tools");
    for (const x of list.querySelectorAll("li.msg.show-tools")) x.classList.remove("show-tools");
    li.classList.toggle("show-tools", on);
  });
}

// ---------------------------------------------------------------- web search

export const safeLink = (u) => { try { const x = new URL(u); return x.protocol === "https:" || x.protocol === "http:" ? x.href : null; } catch { return null; } };

// webSources is the "searched the web" line under a bot's reply.
export function webSources(web) {
  const queries = (web.queries || []).filter(Boolean);
  const sources = (web.sources || []).map((s) => ({ ...s, url: safeLink(s.url) })).filter((s) => s.url);
  if (!queries.length && !sources.length) return null;
  const label = web.research ? `Researched: ${queries.length} search${queries.length === 1 ? "" : "es"}, ${web.pages || 0} page${web.pages === 1 ? "" : "s"} read`
    : queries.length ? `Searched the web: ${queries.map((q) => `“${q}”`).join(", ")}` : "Read on the web";
  return h("details", { class: "web-sources" },
    h("summary", {}, svgIcon(`<svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true"><circle cx="10.5" cy="10.5" r="6.5" fill="none" stroke="currentColor" stroke-width="2"/><path d="M15.5 15.5 21 21" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>`),
      label, sources.length ? ` · ${sources.length} source${sources.length === 1 ? "" : "s"}` : ""),
    sources.length ? h("ol", {}, sources.map((s) => h("li", {},
      h("a", { href: s.url, target: "_blank", rel: "noopener noreferrer nofollow" }, s.title || new URL(s.url).host),
      h("span", { class: "host" }, " " + new URL(s.url).host)))) : null);
}

// sourceCheckLine: citations or quotes in a reply that aren't in the
// sources it was given (chat/sourcecheck.go). Nothing when all check out.
function sourceCheckLine(c) {
  const refs = c.refs || [], quotes = c.quotes || [];
  const n = refs.length + quotes.length;
  if (!n) return null;
  const what = [refs.length ? `${refs.length} citation${refs.length === 1 ? "" : "s"}` : "", quotes.length ? `${quotes.length} quote${quotes.length === 1 ? "" : "s"}` : ""].filter(Boolean).join(" and ");
  return h("details", { class: "source-check" },
    h("summary", {}, h("span", { "aria-hidden": "true" }, "⚠ "), `${what} couldn't be found in the sources it was given`),
    h("p", { class: "subtle" }, "The bot may have made these up, or misremembered them. Check them before relying on this reply."),
    h("ul", {}, refs.map((r) => h("li", {}, "Cites ", h("code", {}, r), ", which isn't one of its sources")),
      quotes.map((q) => h("li", {}, "Quotes “", q, "”, which isn't in its sources"))));
}

// factCheckCard: the result of Double-check (chat/factcheck.go).
const verdictInfo = {
  supported: ["✓", "Supported", "ok"], partly: ["◐", "Partly supported", "partly"],
  contradicted: ["✗", "Contradicted", "bad"], unverified: ["?", "Couldn't verify", "unknown"],
};
function factCheckCard(m) {
  const fc = m.data.check;
  if (fc.status === "running") return h("p", { class: "fact-check running", role: "status" }, h("span", { class: "spinner", "aria-hidden": "true" }), "Double-checking against the web…");
  if (fc.status === "failed") return h("p", { class: "fact-check failed" }, "Couldn't double-check this: " + (fc.error || "something went wrong") + ".");
  const claims = fc.claims || [];
  const by = fc.by ? ` · asked by ${profileOf("user", fc.by).name}` : "";
  if (!claims.length) return h("p", { class: "fact-check" }, "Double-checked: " + (fc.note || "nothing to check") + by);
  const count = (v) => claims.filter((c) => c.verdict === v).length;
  const summary = Object.keys(verdictInfo).filter((v) => count(v)).map((v) => `${count(v)} ${verdictInfo[v][1].toLowerCase()}`).join(" · ");
  const srcs = new Map((fc.sources || []).map((s) => [s.n, { ...s, url: safeLink(s.url) }]));
  const bad = count("contradicted") > 0;
  return h("details", { class: "fact-check" + (bad ? " has-bad" : ""), open: bad },
    h("summary", {}, h("strong", {}, "Double-checked: "), summary, h("span", { class: "subtle" }, by)),
    h("ul", { class: "fact-claims" }, claims.map((c) => {
      const [mark, label, tone] = verdictInfo[c.verdict] || verdictInfo.unverified;
      return h("li", { class: "fact " + tone },
        h("span", { class: "fact-mark", title: label, "aria-label": label }, mark),
        h("div", {}, h("p", { class: "fact-text" }, c.text),
          h("p", { class: "subtle" }, h("strong", {}, label), c.note ? " · " + c.note : "",
            ...(c.sources || []).map((n) => { const s = srcs.get(n); return s?.url ? h("a", { href: s.url, target: "_blank", rel: "noopener noreferrer nofollow", title: s.title, class: "fact-src" }, `[${n}]`) : null; }))));
    })),
    srcs.size ? h("ol", { class: "fact-sources" }, [...srcs.values()].filter((s) => s.url).map((s) => h("li", { value: s.n },
      h("a", { href: s.url, target: "_blank", rel: "noopener noreferrer nofollow" }, s.title || new URL(s.url).host), h("span", { class: "host" }, " " + new URL(s.url).host)))) : null,
    h("p", { class: "subtle fact-foot" }, "Checked by the bot's own model against a web search. It can be wrong too: open the sources for anything that matters."));
}

async function checkFacts(m) {
  try {
    await rpc("checkFacts", { conversation_id: m.conversation_id, message_id: m.id });
    toast("Double-checking: the result will show under the reply.");
  } catch (err) { fail(err); }
}

// skillLine: "Used the … skill" under a reply that used one.
// skillLine: "Used the A, B and C skills", each saying how it came in
// (asked for, chosen to fit, or loaded by the bot) and any plugin it's from.
function skillLine(list) {
  const how = { asked: (s) => "Asked for with /" + s.name, loaded: () => "The bot loaded it while answering", matched: () => "Chosen because the message fits it" };
  const parts = [];
  list.forEach((sk, i) => {
    if (i) parts.push(i === list.length - 1 ? " and " : ", ");
    parts.push(h("strong", { title: (how[sk.how] || how.matched)(sk) + (sk.repo ? ` · installed from ${sk.repo}` : "") }, sk.title || sk.name));
    if (sk.plugin) parts.push(h("span", { class: "skill-from" }, ` (from the ${sk.plugin} plugin)`));
    if (sk.how === "loaded") parts.push(h("span", { class: "skill-from" }, " (loaded)"));
  });
  return h("p", { class: "skill-used" }, h("span", { class: "skill-glyph-sm", "aria-hidden": "true" }, "/"), "Used the ", ...parts, list.length > 1 ? " skills" : " skill");
}

// ---------------------------------------------------------------- suggested replies

// suggestReply drafts your next message, in your voice, for you to edit and send.
export function suggestReply() {
  const c = state.current;
  if (!c) return;
  const input = $("#input");
  const want = h("textarea", { rows: "2", maxlength: "1000", placeholder: "Optional: what should it say? e.g. say yes, but ask to make it Saturday" }, input.value.trim());
  const backend = h("select", {}, h("option", { value: "" }, "Automatic"), az(state.models).map((m) => h("option", { value: m }, m)));
  const model = h("input", { placeholder: "empty = that backend's default", spellcheck: "false" });
  const out = h("div", { class: "draft", hidden: true, "aria-live": "polite" });
  let text = "";
  const write = async () => {
    out.hidden = false;
    out.classList.add("loading");
    out.replaceChildren("Writing…");
    try {
      const res = await rpc("draftReply", { conversation_id: c.id, prompt: want.value.trim(), backend: backend.value, model: backend.value ? model.value.trim() : "" });
      text = res.text;
      out.classList.remove("loading");
      out.replaceChildren(h("p", { class: "draft-text" }, text), h("p", { class: "subtle" }, `Written with ${res.model || res.backend}.`));
      useBtn.hidden = false;
      goBtn.textContent = "Try again";
    } catch (err) {
      out.classList.remove("loading");
      out.replaceChildren();
      out.hidden = true;
      throw err;
    }
  };
  const goBtn = action("Write it", write, "btn");
  const useBtn = action("Use this", async () => {
    input.value = text;
    input.dispatchEvent(new Event("input"));
    closeDialog();
    input.focus();
    input.setSelectionRange(text.length, text.length);
  }, "btn btn-primary");
  useBtn.hidden = true;
  dialog({
    form: true,
    title: "Suggest a reply",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "A model writes your next message in your voice, from the conversation and your profile. Nothing is sent: edit it, then send it yourself."),
      h("label", {}, "What should it say?", want),
      h("details", { class: "more" }, h("summary", {}, "Model"),
        h("div", { class: "grid-2 align-start", style: "margin-top:12px" }, h("label", {}, "Backend", backend), h("div", { class: "field" }, h("span", { class: "field-title" }, "Model"), modelPicker(backend, model, { auto: true }).el)),
        h("p", { class: "subtle" }, "Automatic uses the model you chose for your auto replies here, or else the model of a bot in this conversation.")),
      out),
    actions: [goBtn, useBtn],
  });
  want.focus();
}
