// Lounge — dialogs: the shared dialog, profiles, bots, rooms, invites and search.

import { az,
  $, ApiError, avatar, avatarFor, convName, fail, h, hashColor, isMember, openConversation, post,
  profileOf, refreshConversations, refreshCurrent, refreshDirectory, renderHeader, renderMe,
  renderMembers, renderSidebar, rpc, sentence, showAuth, state, toast
} from "./app.js";
import {
  dayLabel, exportFields, jumpTo, libraryFields
} from "./chat.js";
import {
  e2eForgetDevice, e2eProfileFields
} from "./e2e.js";
import {
  avatarButton, dictationFields, featureOn, pictureFields, videoFields, visionFields,
  voiceFields
} from "./media.js";
import {
  accessFields, botGenerator, codeFields, filesFields, learningFields, mcpFields, modelPicker,
  showLessons, techniqueFields, webFields
} from "./code.js";
import {
  appearanceFields, devicesFields, emailFields, mfaFields, notifyFields, passkeyFields
} from "./account.js";
import {
  backendInfo, changePassword
} from "./admin.js";
import {
  openThread, privacyFields
} from "./social.js";
import {
  skillFields
} from "./skills.js";
import {
  apiFields
} from "./apiaccess.js";
import { showEvals } from "./evals.js";
import { connectedAppsFields } from "./connectors.js";
import { languageFields } from "./translate.js";
import { alertFields } from "./feeds.js";
import { memoryFields } from "./memory.js";


// ---------------------------------------------------------------- dialogs

// guard (optional) is asked before the dialog closes or is replaced by
// another (×, Esc, Back, closeDialog); returning false keeps it. What a
// button made with action() does (saving, then closing or moving on) isn't
// asked about. form: a form whose typed-in changes are asked about. sheet: a
// large, fixed-size dialog for editors with sections (sectioned below).
export function dialog({ title, body, actions = [], onClose, wide = false, sheet = false, compact = false, guard = null, form = false }) {
  const d = $("#dialog");
  if (d.open && d.guard && !d.acting && !d.guard()) return d;
  if (form && !guard) guard = dirtyGuard([body].flat().filter((x) => x instanceof Element)).guard;
  // Every window is a sheet. One that isn't in sections (a list, a short
  // form, a question) is a compact sheet: the same frame, as tall as it needs.
  if (!sheet) {
    body = h("div", { class: "sectioned single" },
      h("div", { class: "sect-pane" }, h("section", { class: "sect-panel stack" }, ...[body].flat().filter((x) => x != null))));
    sheet = compact = true;
  }
  d.classList.toggle("wide", wide);
  d.classList.toggle("sheet", sheet);
  d.classList.toggle("compact", sheet && compact);
  d.guard = guard;
  $("#dialog-title").textContent = title;
  $("#dialog-body").replaceChildren(...[body].flat());
  $("#dialog-error").textContent = "";
  $("#dialog-actions").replaceChildren(...actions.filter(Boolean)); // (a button left out is null)
  d.onclose = () => { d.guard = null; onClose?.(); };
  d.oncancel = (e) => { if (d.guard && !d.guard()) e.preventDefault(); };
  if (!d.open) d.showModal();
  const scope = d.querySelector(".dialog-body .sect-pane") ? ".dialog-body .sect-panel:not([hidden])" : ".dialog-body";
  const first = d.querySelector(["input:not([type=hidden]):not([disabled])", "textarea", "select", "button"].map((x) => `${scope} ${x}`).join(", "));
  first?.focus();
  return d;
}
// Enter inside a dialog runs its main action instead of closing the dialog.
export function wireDialog() {
  const d = $("#dialog");
  $("#dialog-close").addEventListener("click", () => closeDialog());
  $("#dialog-form").addEventListener("submit", (e) => e.preventDefault());
  d.addEventListener("keydown", (e) => {
    const t = e.target;
    const field = t.matches?.("input:not([type=checkbox]):not([type=radio]):not([type=color]), select");
    if (e.key !== "Enter" || e.isComposing || !field || t.type === "search") return;
    e.preventDefault();
    [...document.querySelectorAll("#dialog-actions .btn-primary")].at(-1)?.click();
  });
}

export function closeDialog(force = false) {
  const d = $("#dialog");
  if (!d.open || (force !== true && !d.acting && d.guard && !d.guard())) return;
  d.close();
}

// sectioned: an editor in sections, a list on the left (a row of tabs on
// phones) and one section at a time on the right, so long settings don't
// mean scrolling through everything. Every section stays in the page (its
// fields are read on save); hidden ones just aren't shown.
//   sections: [{ id, label, hint?, els: [...], summary?: () => string }]
// Returns { el, show(id), refresh() }.
//   rows (optional): a selector for a list's rows; Find then also hides the
//   rows that don't match, so it finds a bot or a skill, not just a section.
//   s.selectable: the section gets a tick box beside its name (choosing
//   several to act on together, as installing several plugins); with any,
//   a "Select all" box heads the list. onSelect is told when ticks change;
//   selected() gives the ticked ids.
export function sectioned(sections, { remember = "", rows = "", find: findLabel = "Find a setting", onSelect = null } = {}) {
  const live = sections.filter((s) => [s.els].flat().some(Boolean));
  const pane = h("div", { class: "sect-pane" });
  const nav = h("div", { class: "sect-nav", role: "tablist", "aria-orientation": "vertical", "aria-label": "Sections" });
  const find = h("input", { type: "search", class: "sect-find", placeholder: findLabel, "aria-label": findLabel });
  const noneFound = h("p", { class: "subtle sect-none", hidden: true }, "No setting matches.");
  const items = live.map((s) => {
    const panel = h("section", { class: "sect-panel stack", id: "sect-" + s.id, role: "tabpanel", hidden: true },
      h("header", { class: "sect-head" }, h("h3", {}, s.label), s.hint ? h("p", { class: "subtle" }, s.hint) : null),
      ...[s.els].flat().filter(Boolean));
    // A heading inside that only repeats the section's name goes.
    for (const t of panel.querySelectorAll(":scope > .fieldset > legend, :scope > .stack > .section-label:first-child, :scope > .section-label")) {
      if (t.textContent.trim().toLowerCase() === s.label.toLowerCase()) t.classList.add("visually-hidden");
    }
    const sub = h("small", {});
    const tab = h("button", { type: "button", class: "sect-tab", role: "tab", "aria-selected": "false", "aria-controls": panel.id, dataset: { id: s.id }, onclick: () => show(s.id) },
      h("span", {}, s.label), sub);
    panel.setAttribute("aria-label", s.label);
    pane.append(panel);
    let box = null, node = tab;
    if (s.selectable) {
      box = h("input", { type: "checkbox", class: "sect-pick", "aria-label": "Choose " + s.label, checked: !!s.selected, onchange: () => selChanged() });
      node = h("div", { class: "sect-item" }, box, tab);
    }
    return { s, tab, panel, sub, box, node, text: "" };
  });
  const picks = items.filter((x) => x.box);
  const allBox = h("input", { type: "checkbox", "aria-label": "Select all" });
  const allCount = h("span", { class: "subtle" });
  const allRow = picks.length ? h("label", { class: "sect-all" }, allBox, h("span", {}, "Select all "), allCount) : null;
  function selChanged() {
    const shown = picks.filter((x) => !x.node.hidden);
    const n = picks.filter((x) => x.box.checked).length;
    allBox.checked = shown.length > 0 && shown.every((x) => x.box.checked);
    allBox.indeterminate = !allBox.checked && shown.some((x) => x.box.checked);
    allCount.textContent = n ? `(${n} chosen)` : "";
    onSelect?.(picks.filter((x) => x.box.checked).map((x) => x.s.id));
  }
  // Select all: every section the Find shows.
  allBox.addEventListener("change", () => {
    for (const x of picks) if (!x.node.hidden) x.box.checked = allBox.checked;
    selChanged();
  });
  nav.append(find, allRow || "", ...items.map((x) => x.node), noneFound);
  if (picks.length) selChanged();
  let current = null;
  function show(id, focusPane = false) {
    const it = items.find((x) => x.s.id === id) || items[0];
    if (!it) return;
    for (const x of items) {
      const on = x === it;
      x.panel.hidden = !on;
      x.tab.setAttribute("aria-selected", String(on));
      x.tab.tabIndex = on ? 0 : -1;
    }
    current = it.s.id;
    if (remember) state.sectionMemory = { ...(state.sectionMemory || {}), [remember]: current };
    pane.scrollTop = 0;
    if (focusPane) it.panel.querySelector("input:not([type=hidden]):not([disabled]), textarea, select")?.focus({ preventScroll: true });
    if (window.matchMedia("(max-width: 820px)").matches) it.tab.scrollIntoView({ block: "nearest", inline: "center" });
  }
  function refresh() {
    for (const x of items) {
      const t = x.s.summary?.() || "";
      x.sub.textContent = t;
      x.sub.hidden = !t;
    }
  }
  // Find: sections whose words (labels, hints, options; not what's typed in) match.
  const words = (el) => {
    const out = [];
    const walk = (n) => {
      if (n.nodeType === 3) { out.push(n.nodeValue); return; }
      if (n.nodeType !== 1 || n.matches("textarea, input, script")) return;
      if (n.matches("input[placeholder]")) out.push(n.placeholder);
      for (const c of n.childNodes) walk(c);
    };
    walk(el);
    return out.join(" ").toLowerCase();
  };
  find.addEventListener("input", () => {
    const q = find.value.trim().toLowerCase();
    let first = null;
    for (const x of items) {
      if (!x.text) x.text = words(x.panel) + " " + x.s.label.toLowerCase();
      let hit = !q || x.text.includes(q);
      if (rows) {
        let any = false;
        for (const r of x.panel.querySelectorAll(rows)) {
          const m = !q || r.textContent.toLowerCase().includes(q);
          r.hidden = !m;
          any = any || m;
        }
        hit = !q || any || x.s.label.toLowerCase().includes(q);
      }
      x.node.hidden = !hit;
      if (hit && !first) first = x;
    }
    noneFound.hidden = !!first;
    if (picks.length) selChanged();
    if (q && first && items.find((x) => x.s.id === current)?.node.hidden) show(first.s.id);
  });
  find.addEventListener("keydown", (e) => {
    if (e.key !== "Enter") return;
    e.preventDefault(); e.stopPropagation();
    const first = items.find((x) => !x.node.hidden);
    if (first) show(first.s.id, true);
  });
  nav.addEventListener("keydown", (e) => {
    if (!["ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key) || e.target === find) return;
    const vis = items.filter((x) => !x.node.hidden);
    const i = vis.findIndex((x) => x.s.id === current);
    const next = e.key === "Home" ? vis[0] : e.key === "End" ? vis.at(-1)
      : vis[(i + (e.key === "ArrowDown" || e.key === "ArrowRight" ? 1 : -1) + vis.length) % vis.length];
    if (!next) return;
    e.preventDefault();
    show(next.s.id);
    next.tab.focus();
  });
  pane.addEventListener("input", refresh);
  pane.addEventListener("change", refresh);
  refresh();
  show(state.sectionMemory?.[remember] || items[0]?.s.id);
  return { el: h("div", { class: "sectioned" + (items.length <= 1 ? " single" : "") }, nav, pane), show, refresh, current: () => current, count: items.length,
    selected: () => picks.filter((x) => x.box.checked).map((x) => x.s.id),
    select: (ids) => { for (const x of picks) x.box.checked = ids.includes(x.s.id); selChanged(); } };
}

// editorDialog: a sheet with sections and an unsaved-changes guard, for
// editors. watch: what the Save button saves (default: everything shown).
// Returns { sections, dirty }; call dirty.clean() once saved.
export function editorDialog({ title, sections: list, actions, remember = "", watch = null, what = "changes" }) {
  const sections = sectioned(list, { remember });
  const dirty = dirtyGuard(watch || sections.el, what);
  dialog({ title, sheet: true, compact: sections.count <= 1, guard: dirty.guard, body: sections.el, actions });
  return { sections, dirty };
}

// pickList: a list whose rows can be ticked and acted on together (share,
// stop sharing, delete, uninstall several), or one at a time with each
// row's own buttons.
//   items: the things; row(item): its row (a button that opens it);
//   noun(n): "3 skills";
//   actions: [{ verb ("Delete"), applies(item), run(items), danger, confirm }]
//     A row can be ticked if any action applies to it; each action's button
//     acts on the ticked rows it applies to ("Stop sharing 2"). Rows get a
//     small button for each action that applies to them.
//   (The older form, { verb, canPick, run }, is one action.)
// The tick boxes sit outside the rows (a button can't hold a box).
export function pickList(items, { row, noun, empty = "", actions, verb, canPick, run }) {
  if (!items.length) return h("p", { class: "subtle" }, empty);
  actions = (actions || [{ verb, applies: canPick || (() => true), run, danger: true, confirm: true }]).map((a) => ({ applies: () => true, ...a }));
  const picks = [];
  const confirmed = async (btn, a, list) => {
    if (a.confirm && !confirmInline(btn, `${a.verb} ${list.length === 1 ? "it" : noun(list.length)}? Click again`)) return;
    await a.run(list);
  };
  const rows = items.map((it) => {
    const r = row(it);
    const mine = actions.filter((a) => a.applies(it));
    if (!mine.length) return h("div", { class: "pick-row" }, h("span", { class: "pick-spacer", "aria-hidden": "true" }), r);
    const box = h("input", { type: "checkbox", class: "pick-box", "aria-label": `Choose ${r.querySelector("strong")?.textContent?.trim() || "this"}`, onchange: () => sync() });
    const ones = mine.map((a) => {
      const b = action(a.verb, async () => confirmed(b, a, [it]), "btn btn-quiet btn-sm pick-one" + (a.danger ? " danger" : ""));
      return b;
    });
    picks.push({ it, box });
    return h("div", { class: "pick-row" }, box, r, h("span", { class: "pick-ones" }, ones));
  });
  const all = h("input", { type: "checkbox", "aria-label": "Select all" });
  const count = h("span", { class: "subtle" });
  const shownTicked = () => picks.filter((p) => p.box.checked && !p.box.closest(".pick-row").hidden);
  const bulk = actions.map((a) => {
    const b = action(a.verb, async () => {
      const list = shownTicked().map((p) => p.it).filter(a.applies);
      if (list.length) await confirmed(b, a, list);
    }, "btn btn-quiet btn-sm" + (a.danger ? " danger" : ""));
    return { a, b };
  });
  function sync() {
    const vis = picks.filter((p) => !p.box.closest(".pick-row").hidden);
    const ticked = vis.filter((p) => p.box.checked);
    all.checked = vis.length > 0 && ticked.length === vis.length;
    all.indeterminate = ticked.length > 0 && ticked.length < vis.length;
    count.textContent = ticked.length ? `${noun(ticked.length)} chosen` : "";
    for (const { a, b } of bulk) {
      if (b.dataset.armed) continue; // asking "click again": leave it be
      const n = ticked.filter((p) => a.applies(p.it)).length;
      b.textContent = n ? `${a.verb} ${n}` : a.verb + " selected";
      b.disabled = !n;
      b.hidden = !picks.some((p) => a.applies(p.it));
    }
  }
  all.addEventListener("change", () => {
    for (const p of picks) if (!p.box.closest(".pick-row").hidden) p.box.checked = all.checked;
    sync();
  });
  const bar = picks.length ? h("div", { class: "pick-bar" }, h("label", { class: "pick-all" }, all, h("span", {}, "Select all")), count, h("span", { class: "spacer" }), bulk.map((x) => x.b)) : null;
  const list = h("div", { class: "pick-list pickable" }, rows);
  // Find (in the sections around it) hides rows: what's hidden isn't acted on.
  new MutationObserver(sync).observe(list, { subtree: true, attributes: true, attributeFilter: ["hidden"] });
  sync();
  return h("div", { class: "stack-tight" }, bar, list);
}

// dirtyGuard: a dialog guard that asks once before throwing away changes.
// roots: the element(s) whose fields are saved by the dialog's Save (parts
// that save on their own, like passkeys, aren't watched).
export function dirtyGuard(roots, what = "changes") {
  let dirty = false, armed = 0;
  for (const root of [roots].flat().filter(Boolean)) {
    root.addEventListener("input", () => { dirty = true; }, true);
    root.addEventListener("change", () => { dirty = true; }, true);
  }
  return {
    guard: () => {
      if (!dirty || Date.now() - armed < 5000) return true;
      armed = Date.now();
      dialogError(`You have unsaved ${what}. Close again to throw them away.`);
      return false;
    },
    clean: () => { dirty = false; },
    mark: () => { dirty = true; },
  };
}
export function dialogError(msg) { $("#dialog-error").textContent = sentence(msg); }

export function action(label, fn, cls = "btn") {
  return h("button", {
    type: "button", class: cls, onclick: async (e) => {
      const btn = e.currentTarget;
      const d = $("#dialog");
      btn.disabled = true;
      d.acting = (d.acting || 0) + 1; // what it does next (close, move on) is meant
      try { await fn(); } catch (err) { dialogError(err.message); } finally { btn.disabled = false; d.acting--; }
    },
  }, label);
}

// --- profile view

export function showProfile(kind, id) {
  if (kind === "system") return;
  const p = profileOf(kind, id);
  const isMe = kind === "user" && id === state.me.id;
  const body = h("div", { class: "profile-card", style: `--c:${p.color || hashColor(id)}` },
    h("div", { class: "profile-top " + sizeClass(p.avatar_size) }, avatarButton(kind, id, p.picture || sizeClass(p.avatar_size) ? "xl" : "lg", true),
      h("div", {}, h("h3", {}, p.name), h("small", {}, kind === "bot" ? `Bot${p.raw?.model ? " on " + p.raw.model : ""}` : "@" + id))),
    p.bio ? h("p", {}, p.bio) : null,
    p.traits?.length ? h("div", { class: "traits" }, p.traits.map((t) => h("span", { class: "trait" }, t))) : null,
    p.persona ? h("div", {}, h("p", { class: "subtle" }, kind === "bot" ? "Persona" : "How bots see them"), h("p", { class: "persona" }, p.persona)) : null,
    !p.bio && !p.persona && !p.traits?.length ? h("p", { class: "subtle" }, "No profile yet.") : null);

  const acts = [];
  const c = state.current;
  if (isMe) acts.push(action("Edit profile", async () => editProfile(), "btn btn-primary"));
  const locked = kind === "bot" && botLocked(id);
  // A bot's skills, and which came from a repository: what steers it is visible to the people it talks to.
  if (kind === "bot") {
    const box = h("div", { class: "profile-skills", hidden: true });
    body.append(box);
    rpc("botSkills", { bot: id }).then((r) => {
      const list = r.skills || [];
      if (!list.length) return;
      const installed = list.filter((s) => s.plugin).length;
      box.replaceChildren(h("p", { class: "subtle" }, `Skills (${list.length})` + (installed ? ` · ${installed} installed from repositories` : "")),
        h("ul", { class: "profile-skill-list" }, list.map((s) => h("li", {},
          h("strong", {}, "/" + s.name), " ", h("span", { class: "subtle" }, s.description),
          s.plugin ? h("span", { class: "skill-src", title: s.repo ? `Installed from ${s.repo}` : "" },
            `from the ${s.plugin} plugin${s.private ? ", installed privately by its owner" : ""}`) : null))));
      box.hidden = false;
    }).catch(() => {});
  }
  if (locked) body.append(h("p", { class: "subtle" }, "This bot isn't shared with you: you see what it says here, but it doesn't answer you."));
  if (kind === "bot" && c && c.participants.some((x) => x.kind === "bot" && x.id === id) && isMember(c) && !locked) {
    acts.push(action("Ask to speak", async () => {
      closeDialog();
      rpc("botTurn", { conversation_id: c.id, bot: id }).catch(fail);
    }));
    if (c.kind !== "direct") acts.unshift(action("Remove from room", async () => {
      await rpc("removeBot", { conversation_id: c.id, bot: id });
      closeDialog(); refreshCurrent();
    }, "btn btn-danger-quiet"), h("span", { class: "spacer" }));
  }
  if (kind === "bot" && p.raw && (state.me.is_admin || p.raw.owner === state.me.id)) {
    if (p.raw.learning || p.raw.lessons_pending) acts.push(action(p.raw.lessons_pending ? `Lessons (${p.raw.lessons_pending} to review)` : "Lessons", async () => showLessons(id)));
    acts.push(action("Edit bot", async () => editBot(p.raw)));
  }
  if (!isMe && !locked) acts.push(action(kind === "bot" ? "Message bot" : "Message", async () => {
    const conv = await rpc("openDirect", { kind, id });
    closeDialog();
    await refreshConversations();
    await openConversation(conv.id);
  }, "btn btn-primary"));
  dialog({ title: kind === "bot" ? "Bot profile" : "Profile", body, actions: acts });
}

// --- shared profile fields

export const SWATCHES = ["#3E7CB1", "#2F8C8C", "#4F8A5B", "#6A7A2E", "#C2862F", "#B5523B", "#B04A78", "#8C5BA8", "#55606B"];
export const PICTURE_TYPES = "image/jpeg,image/png,image/gif,image/webp,image/avif,video/mp4,video/quicktime,video/webm,.jpg,.jpeg,.png,.gif,.webp,.avif,.mp4,.m4v,.mov,.webm";

export async function uploadPicture(file) {
  const video = file.type.startsWith("video/") || /\.(mp4|m4v|mov|webm)$/i.test(file.name);
  if (file.size > (video ? 20 : 8) * 1024 * 1024) throw new ApiError(video ? "Videos can be up to 20 MB. Try a shorter or smaller clip." : "Pictures can be up to 8 MB.");
  const res = await fetch("/ui/avatar", {
    method: "POST",
    headers: { "Content-Type": file.type || "application/octet-stream", "X-Lounge": "1" },
    body: file,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(data.error || `Upload failed (${res.status})`, res.status);
  return data.picture;
}

export function profileFields(p = {}, { personaLabel, personaHint, bioHint, kind = "user", id = "" }) {
  let color = p.color || SWATCHES[0];
  let picture = p.picture || "";
  let size = p.avatar_size || "small";
  const custom = h("input", { type: "color", value: color, "aria-label": "Custom colour" });
  const swatches = h("div", { class: "swatches", role: "group", "aria-label": "Colour" });
  const paint = () => {
    for (const s of swatches.querySelectorAll(".swatch")) s.setAttribute("aria-pressed", String(s.dataset.c.toLowerCase() === color.toLowerCase()));
    custom.value = color;
  };
  for (const c of SWATCHES) swatches.append(h("button", { type: "button", class: "swatch", style: `--c:${c}`, dataset: { c }, "aria-label": c, onclick: () => { color = c; paint(); } }));
  swatches.append(custom);
  custom.addEventListener("input", () => { color = custom.value; paint(); preview(); });
  swatches.addEventListener("click", () => preview());
  paint();

  const fields = {
    avatar: h("input", { name: "avatar", value: p.avatar || "", maxlength: "16", placeholder: "🦊 or AB", oninput: () => preview() }),
    bio: h("input", { name: "bio", value: p.bio || "", maxlength: "500", placeholder: bioHint }),
    persona: h("textarea", { name: "persona", rows: "4", maxlength: "4000", placeholder: personaHint }, p.persona || ""),
    traits: h("input", { name: "traits", value: (p.traits || []).join(", "), placeholder: "curious, direct, night owl" }),
  };
  // Picture: upload a photo, GIF or short video; emoji/letters show when there's none.
  const shown = h("span", { class: "pic-preview" });
  const file = h("input", { type: "file", accept: PICTURE_TYPES, hidden: true });
  const upBtn = h("button", { type: "button", class: "btn", onclick: () => file.click() });
  const rmBtn = h("button", { type: "button", class: "btn btn-quiet", onclick: () => { picture = ""; preview(); } }, "Remove");
  const note = h("small", { class: "sub pic-note" });
  const emojiLabel = h("span", {});
  const sizes = h("div", { class: "size-choice", role: "radiogroup", "aria-label": "Picture size" });
  function preview() {
    const look = { picture, avatar: fields.avatar.value.trim(), color, name: p.display_name || p.name || id };
    shown.replaceChildren(avatarFor(look, kind, id || p.name || p.id, "xl"));
    const px = { small: 32, medium: 46, large: 60 };
    sizes.replaceChildren(...AVATAR_SIZES.map(([v, label, sub]) => {
      const a = avatarFor(look, kind, id || p.name || p.id);
      a.style.width = a.style.height = px[v] + "px";
      a.style.fontSize = px[v] * 0.4 + "px";
      return h("label", {}, h("input", { type: "radio", name: "avatar_size", value: v, checked: v === size, onchange: () => { size = v; } }),
        a, h("span", {}, h("strong", {}, label), h("small", {}, sub)));
    }));
    upBtn.textContent = picture ? "Change…" : "Upload picture or video…";
    rmBtn.hidden = !picture;
    emojiLabel.textContent = picture ? "Emoji or letters (shown if the picture can't load)" : "Emoji or letters";
    note.textContent = "JPG, PNG, GIF, WebP or a short MP4/MOV/WebM clip. Videos play silently on a loop.";
  }
  file.addEventListener("change", async () => {
    const f = file.files[0];
    file.value = "";
    if (!f) return;
    upBtn.disabled = true; upBtn.textContent = "Uploading…";
    try { picture = await uploadPicture(f); dialogError(""); } catch (err) { dialogError(err.message); } finally { upBtn.disabled = false; preview(); }
  });
  const picBlock = state.images.enabled
    ? h("div", { class: "pic-field" }, shown,
      h("div", { class: "pic-controls" }, h("span", { class: "field-title" }, "Profile picture"), h("div", { class: "row" }, upBtn, rmBtn), note), file)
    : null;

  const el = [
    picBlock,
    h("div", { class: "grid-2" },
      h("label", {}, emojiLabel, fields.avatar),
      h("div", { class: "fieldset" }, h("span", { class: "field-title" }, "Colour"), swatches)),
    h("div", { class: "stack" }, h("span", { class: "field-title" }, "Picture size"),
      h("p", { class: "subtle" }, kind === "bot"
        ? "How big this bot's picture shows next to its messages, for everyone."
        : "How big your picture shows next to your messages, for everyone."), sizes),
    h("label", {}, "Bio", fields.bio),
    h("label", {}, personaLabel, fields.persona),
    h("label", {}, h("span", {}, "Traits ", h("span", { class: "sub" }, "comma-separated")), fields.traits),
  ];
  preview();
  const read = () => ({
    avatar: fields.avatar.value.trim(),
    picture,
    avatar_size: size,
    color,
    bio: fields.bio.value.trim(),
    persona: fields.persona.value.trim(),
    traits: fields.traits.value.split(",").map((t) => t.trim()).filter(Boolean),
  });
  // set fills in fields from a generated draft.
  const set = (d) => {
    if (d.avatar !== undefined) fields.avatar.value = d.avatar;
    if (d.color) { color = d.color; paint(); }
    if (d.bio !== undefined) fields.bio.value = d.bio;
    if (d.persona !== undefined) fields.persona.value = d.persona;
    if (d.traits) fields.traits.value = d.traits.join(", ");
    preview();
  };
  return { el, read, set };
}

// --- picture size: how big a person's or bot's picture shows next to their messages, for everyone

export const AVATAR_SIZES = [["small", "Small", "Compact"], ["medium", "Medium", "Easier to see"], ["large", "Large", "Pictures and clips up close"]];
export function sizeClass(size) { return size === "medium" || size === "large" ? "av-" + size : ""; }

// --- edit my profile

export function editProfile(open = "") {
  const me = state.users.get(state.me.id) || state.me;
  const name = h("input", { name: "display_name", value: me.display_name || "", maxlength: "80", required: true });
  const prof = profileFields(me, { kind: "user", id: me.id, personaLabel: "How bots should see you", personaHint: "Bots in your conversations read this, and it shows on your profile. Interests, how you like answers, anything useful.", bioHint: "One line about you" });
  const voice = voiceFields(me, "Your voice", "Used when someone listens to your messages.");
  const dict = dictationFields(me);
  const profilePart = h("div", { class: "stack" }, h("label", {}, "Display name", name), prof.el);
  const voicePart = h("div", { class: "stack" }, voice.el, dict.el);
  const sections = sectioned([
    { id: "profile", label: "Profile", hint: "Your name and picture, and what bots know about you.", els: profilePart, summary: () => name.value.trim() },
    { id: "voice", label: "Voice & dictation", hint: "How your messages sound read aloud, and talking instead of typing.", els: [voice.el || dict.el ? voicePart : null] },
    { id: "appearance", label: "Appearance", hint: "Saved as you change it.", els: appearanceFields() },
    { id: "language", label: "Language", hint: "Saved as you change it.", els: languageFields() },
    state.memory ? { id: "memory", label: "Memory", hint: "Saved as you change it.", els: memoryFields() } : null,
    { id: "notify", label: "Notifications", hint: "Saved as you change it.", els: [emailFields(), notifyFields(), alertFields()] },
    { id: "privacy", label: "Privacy", hint: "Saved as you change it.", els: privacyFields() },
    { id: "security", label: "Sign-in & security", hint: "Passkeys, two-step sign-in and where you're signed in.", els: [passkeyFields(), mfaFields(), devicesFields()] },
    { id: "api", label: "API access", els: apiFields() },
    state.apps?.length ? { id: "apps", label: "Connected apps", hint: "Let bots you choose read your files, issues and pages, in your direct chats with them.", els: connectedAppsFields() } : null,
    { id: "encryption", label: "Encryption", els: e2eProfileFields() },
    { id: "data", label: "Your data", hint: "Download everything you've written here.", els: exportFields() },
  ].filter(Boolean), { remember: "profile" });
  const dirty = dirtyGuard([profilePart, voicePart]);
  dialog({
    title: "Your profile",
    sheet: true,
    guard: dirty.guard,
    body: sections.el,
    actions: [
      action("Sign out", async () => { await post("/ui/auth/logout"); await e2eForgetDevice(); closeDialog(true); showAuth(); }, "btn btn-quiet"),
      action("Change password", async () => changePassword(), "btn btn-quiet"),
      h("span", { class: "spacer" }),
      action("Save profile", async () => {
        if (!name.value.trim()) { sections.show("profile"); name.focus(); throw new ApiError("Your display name can't be empty."); }
        await rpc("updateMe", { display_name: name.value.trim(), ...prof.read(), ...voice.read(), ...dict.read() });
        dirty.clean();
        await refreshDirectory(); renderMe(); renderSidebar();
        if (state.current) { renderHeader(); renderMembers(); }
        closeDialog(true); toast("Profile saved");
      }, "btn btn-primary"),
    ],
  });
  if (open) sections.show(open);
}

// --- bot directory and editor

// usableBots: bots shared with me (others show up only where I meet them).
export const usableBots = () => [...state.bots.values()].filter((b) => !b.locked);
export const botLocked = (id) => !!state.bots.get(id)?.locked;

export async function showBots() {
  await refreshDirectory().catch(() => {}); // who's shared with me may have changed
  const bots = usableBots().sort((a, b) => (a.display_name || a.name).localeCompare(b.display_name || b.name));
  const row = (b) => h("button", { class: "pick", type: "button", onclick: () => showProfile("bot", b.name) },
    avatar("bot", b.name), h("span", { class: "who" }, h("strong", {}, b.display_name || b.name), h("small", {}, b.bio || `${b.backend}${b.model ? " · " + b.model : ""}`)));
  const list = (arr, empty) => arr.length ? h("div", { class: "pick-list" }, arr.map(row)) : h("p", { class: "subtle" }, empty);
  const mine = bots.filter((b) => b.owner === state.me?.id);
  const others = bots.filter((b) => b.owner !== state.me?.id);
  const n = (k) => `${k} bot${k === 1 ? "" : "s"}`;
  const canCreate = state.me?.is_admin || featureOn("user_bots");
  const sections = sectioned([
    { id: "all", label: "All bots", hint: "Every bot you can talk to. Open one to message it, or to edit it if it's yours.", summary: () => n(bots.length),
      els: list(bots, canCreate ? "No bots yet. Create the first one." : "No bots yet.") },
    mine.length ? { id: "mine", label: "Yours", hint: "Bots you made.", summary: () => n(mine.length), els: list(mine, "") } : null,
    mine.length && others.length ? { id: "others", label: "Others'", hint: "Bots others made and shared with you.", summary: () => n(others.length), els: list(others, "") } : null,
  ].filter(Boolean), { remember: "bots", rows: ".pick", find: "Find a bot" });
  dialog({ title: "Bot directory", sheet: true, compact: sections.count <= 1, body: sections.el,
    actions: canCreate ? [h("span", { class: "spacer" }), action("Create a bot", async () => editBot(null), "btn btn-primary")] : [] });
}

// backupFields: up to three backup models, tried in order when the bot's
// own fails (chat/fallback.go).
function backupFields(b) {
  const rows = h("div", { class: "stack-tight" });
  const add = (f = { backend: "", model: "" }) => {
    const be = h("select", { "aria-label": "Backup backend" }, h("option", { value: "" }, "Choose a backend…"),
      az(state.models).map((m) => { const info = backendInfo(m); return h("option", { value: m, selected: m === f.backend }, info ? `${m} · ${info.label}${info.cloud ? " (cloud)" : ""}` : m); }));
    const mo = h("input", { value: f.model || "", placeholder: "Model name", "aria-label": "Backup model", spellcheck: "false" });
    // The same picker as the bot's own model: that backend's models, ↻ and Other….
    const picker = modelPicker(be, mo, { auto: true });
    const row = h("div", { class: "backup-row" }, be, picker.el, h("button", { type: "button", class: "icon-btn", "aria-label": "Remove this backup", onclick: () => { row.remove(); more.hidden = false; } }, "×"));
    row.read = () => ({ backend: be.value, model: mo.value.trim() });
    rows.append(row);
    more.hidden = rows.children.length >= 3;
  };
  const more = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => add() }, "Add a backup model");
  const el = h("fieldset", { class: "fieldset" }, h("legend", {}, "Backup models"),
    h("p", { class: "subtle" }, "Tried in order when its own model fails (down, too slow, or over its token limit). The reply is marked \"backup model\". A bot on your network can only fall back to a cloud model if an admin allows it."),
    rows, h("div", {}, more));
  for (const f of b.fallbacks || []) add(f);
  return { el, read: () => ({ fallbacks: [...rows.children].map((r) => r.read()).filter((x) => x.backend) }) };
}

export function editBot(bot) {
  const isNew = !bot;
  const b = bot || { backend: state.models.includes("ollama") ? "ollama" : state.models[0], history_limit: 30, tools: [] };
  const f = {
    name: h("input", { value: b.name || "", required: true, pattern: "[A-Za-z0-9_\\-]{1,64}", disabled: !isNew, placeholder: "llama", spellcheck: "false" }),
    display: h("input", { value: b.display_name || "", maxlength: "80", placeholder: "Llama" }),
    system: h("textarea", { rows: "8", class: "tall", placeholder: "Optional instructions, e.g. answer in under 100 words." }, b.system_prompt || ""),
    backend: h("select", {}, az(state.models).map((m) => {
      const info = backendInfo(m);
      return h("option", { value: m, selected: m === b.backend }, info ? `${m} · ${info.label}${info.cloud ? " (cloud)" : ""}` : m);
    })),
    model: h("input", { value: b.model || "", name: "bot-model", list: "bot-models", spellcheck: "false" }),
    temp: h("input", { type: "number", min: "0", max: "2", step: "0.1", value: b.temperature ?? "", placeholder: "default" }),
    history: h("input", { type: "number", min: "1", max: "500", value: b.history_limit || 30 }),
    keep: h("input", { type: "number", min: "2", max: "499", value: b.compact_keep || "", placeholder: "two-thirds" }),
    shorten: h("select", {},
      h("option", { value: "", selected: !b.shorten_over }, "Over 8,000 characters"),
      ...[4000, 16000, 32000].map((n) => h("option", { value: String(n), selected: b.shorten_over === n }, `Over ${n.toLocaleString("en-US")} characters`)),
      h("option", { value: "-1", selected: b.shorten_over === -1 }, "Never")),
    toolOut: h("select", {},
      h("option", { value: "", selected: !b.tool_output_max }, "16,000 characters"),
      ...[4000, 8000, 32000, 60000].map((n) => h("option", { value: String(n), selected: b.tool_output_max === n }, `${n.toLocaleString("en-US")} characters`))),
    toolHist: h("select", {},
      h("option", { value: "", selected: !b.tool_history_max }, "Over 48,000 characters"),
      ...[16000, 24000, 96000, 200000].map((n) => h("option", { value: String(n), selected: b.tool_history_max === n }, `Over ${n.toLocaleString("en-US")} characters`)),
      h("option", { value: "-1", selected: b.tool_history_max === -1 }, "Never")),
    cache: h("select", {},
      h("option", { value: "", selected: !b.prompt_cache || b.prompt_cache === "off" }, "Nothing"), // "off": saved before Nothing was the default
      h("option", { value: "system", selected: b.prompt_cache === "system" }, "Instructions and tools"),
      h("option", { value: "latest", selected: b.prompt_cache === "latest" }, "Instructions, tools and the conversation")),
    recall: h("input", { type: "number", min: "0", max: "50", value: b.recall || 0 }),
    scope: h("select", {}, h("option", { value: "conversation", selected: b.recall_scope !== "user" }, "This conversation"), h("option", { value: "user", selected: b.recall_scope === "user" }, "All of the person's conversations")),
  };
  const picker = modelPicker(f.backend, f.model);
  const modelList = picker.status;
  const cloudNote = h("p", { class: "subtle cloud-note" });
  const syncBackend = () => {
    const info = backendInfo(f.backend.value);
    picker.load(false);
    f.model.placeholder = info?.default_model ? `${info.default_model} (the default)` : "llama3.1:8b";
    cloudNote.hidden = !info?.cloud;
    cloudNote.textContent = info?.cloud ? `☁ ${info.label} runs outside your network: conversations with this bot (and photos it sees) are sent there, and it may refuse some content. People see a "cloud" label on its messages.` : "";
  };
  f.backend.addEventListener("change", syncBackend);
  syncBackend();
  const toolBoxes = state.tools.map((t) => {
    const disabled = t.restricted && !state.me.is_admin;
    const on = isNew ? (state.defaultTools || []).includes(t.name) : (b.tools || []).includes(t.name);
    const box = h("input", { type: "checkbox", value: t.name, checked: on && !disabled, disabled });
    return h("label", { class: "pick-check" }, box, h("span", {}, t.name, disabled ? h("span", { class: "subtle" }, " (admins only)") : ""));
  });
  const prof = profileFields(b, { kind: "bot", id: b.name || "", personaLabel: "Persona", personaHint: "Who this bot is: background, voice, what it cares about. The bot acts this out.", bioHint: "One line people see in the directory" });
  const pic = pictureFields(b);
  const vision = visionFields(b, f.backend);
  const video = videoFields(b);
  const webf = webFields(b);
  const filesf = filesFields(b);
  const accessf = accessFields(b, isNew);
  const learnf = learningFields(b, isNew);
  const codef = codeFields(b);
  const mcpf = mcpFields(b);
  const libf = libraryFields(b, isNew);
  const srcf = sourcesFields(b);
  const skillf = skillFields(b, isNew);
  const dashf = dashboardField(b, isNew);
  const techf = techniqueFields(b, f.backend);
  const voice = voiceFields(b, "Voice", "Used when people listen to this bot's replies.");
  const gen = isNew ? botGenerator({ f, prof, pic, toolBoxes }) : null;
  const checked = (boxes) => boxes.filter((l) => l.querySelector("input").checked).length;
  const plural = (n, w) => `${n} ${w}${n === 1 ? "" : "s"}`;
  const backups = backupFields(b);
  const sections = sectioned([
    { id: "basics", label: "Basics", hint: isNew ? "Start from a description or a plugin agent, or fill it in yourself." : "Its name, and what it should always do.",
      els: [gen, h("div", { class: "grid-2" }, h("label", {}, "Handle", f.name), h("label", {}, "Display name", f.display)),
        h("label", {}, h("span", {}, "Extra instructions ", h("span", { class: "sub" }, "added to every reply's instructions")), f.system)],
      summary: () => f.display.value.trim() || f.name.value.trim() },
    { id: "profile", label: "Profile", hint: "How it looks and who it is.", els: prof.el },
    { id: "model", label: "Model", hint: "Which AI model answers, and how much of the conversation it sees.",
      els: [h("div", { class: "grid-2 align-start" }, h("label", {}, "Backend", f.backend), h("div", { class: "field" }, h("span", { class: "field-title" }, "Model"), picker.el)),
        modelList, cloudNote, techf.el,
        h("div", { class: "grid-2" }, h("label", {}, "Temperature", f.temp), h("label", {}, "Messages of context", f.history)),
        h("div", { class: "grid-2" }, h("label", {}, "Recall older messages", f.recall), h("label", {}, "Recall from", f.scope)),
        h("div", { class: "grid-2" },
          h("label", {}, h("span", {}, "Keep after folding ", h("span", { class: "sub" }, "messages, when there are more than its context")), f.keep),
          h("label", {}, h("span", {}, "Shorten older messages ", h("span", { class: "sub" }, "except the newest 4")), f.shorten)),
        h("p", { class: "subtle" }, "When a conversation has more messages than it sees, the older ones are folded into its summary in one go, keeping the newest (two-thirds of its context unless set), " +
          "so its prompt starts the same for several replies and the summary isn't rewritten on every one. Very long older messages go to it as their start and end. Anyone in a chat can type /compact to fold it now."),
        h("div", { class: "grid-2" },
          h("label", {}, h("span", {}, "Tool output sent ", h("span", { class: "sub" }, "of one result, its start and end")), f.toolOut),
          h("label", {}, h("span", {}, "Shorten earlier tool output ", h("span", { class: "sub" }, "within one reply")), f.toolHist)),
        h("p", { class: "subtle" }, "A reply that uses tools sends everything so far again at each step. A long result (a file, a web page, a command's output) goes as its start and end, and the bot can read the rest with more_output. " +
          "When a reply's tool output grows past the second setting, the earlier steps' go as a short start, all at once, so the prompt's start stays the same in between and can be cached."),
        h("label", {}, h("span", {}, "Prompt caching ", h("span", { class: "sub" }, "Nothing unless set; and only when an admin turns caching on for its provider")), f.cache),
        h("p", { class: "subtle" }, "A cloud provider bills what's cached at a cheaper price when it's sent again. With the conversation cached, background for each reply (recalled messages, web results, files) goes after the conversation, as a note in the newest message, " +
          "instead of with the instructions. That saves the most, but the model may weigh it a little differently. Only for providers with prompt caching on; never for encrypted chats."),
        backups.el],
      summary: () => f.model.value.trim() || f.backend.value },
    { id: "voice", label: "Voice", els: voice.el },
    { id: "tools", label: "Tools & web", hint: "What it can do and look up while it answers.",
      els: [h("fieldset", { class: "fieldset" }, h("legend", {}, "Tools"), h("div", { class: "check-grid" }, toolBoxes)), webf.el, srcf.el, filesf.el],
      summary: () => plural(checked(toolBoxes), "tool") },
    { id: "skills", label: "Skills", els: skillf.el,
      summary: () => { const n = skillf.read().skills.length; return n ? plural(n, "skill") : ""; } },
    { id: "media", label: "Pictures & video", hint: "Making pictures and clips, and looking at photos.", els: [pic.el, video.el, vision.el] },
    { id: "code", label: "Code & MCP", hint: "Code sessions and connected MCP servers.", els: [codef.el, mcpf.el] },
    { id: "memory", label: "Learning & library", hint: "What it learns from feedback, and the documents it can read.", els: [learnf.el, libf] },
    { id: "sharing", label: "Sharing", hint: "Who can use it, and where it shows up.", els: [accessf.el, dashf.el] },
  ], { remember: "bot" });
  const body = sections.el;
  // Fields filled in later (skills, templates) count in the summaries too.
  setTimeout(sections.refresh, 600);
  const dirty = dirtyGuard(body);

  const acts = [];
  if (!isNew) acts.push(action("Delete bot", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("deleteBot", { name: b.name });
    await refreshDirectory(); closeDialog(true); toast("Bot deleted");
  }, "btn btn-danger-quiet"), h("button", { type: "button", class: "btn btn-quiet", title: "Test prompts with checks, to run before and after a change",
    onclick: () => showEvals(b.name).catch((x) => toast(x.message, true)) }, "Evaluations…"), h("span", { class: "spacer" }));
  const saveBot = async () => {
    if (!f.name.checkValidity()) {
      sections.show("basics");
      f.name.focus();
      throw new ApiError("Give the bot a handle: letters, digits, - and _ (up to 64).");
    }
    const temp = f.temp.value === "" ? undefined : Number(f.temp.value);
    const saved = await rpc("saveBot", {
      is_new: isNew,
      bot: {
        name: f.name.value.trim(), display_name: f.display.value.trim(), ...prof.read(), ...voice.read(),
        system_prompt: f.system.value.trim(), backend: f.backend.value, model: f.model.value.trim(),
        temperature: temp, history_limit: Number(f.history.value) || 30, recall: Number(f.recall.value) || 0, prompt_cache: f.cache.value,
        compact_keep: Number(f.keep.value) || 0, shorten_over: Number(f.shorten.value) || 0,
        tool_output_max: Number(f.toolOut.value) || 0, tool_history_max: Number(f.toolHist.value) || 0,
        recall_scope: f.scope.value, tools: toolBoxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value),
        // keep fields the form doesn't show
        max_tokens: b.max_tokens, max_tool_rounds: b.max_tool_rounds,
        ...pic.read(),
        ...video.read(),
        ...webf.read(),
        ...srcf.read(), ...skillf.read(),
        ...filesf.read(),
        ...vision.read(),
        ...accessf.read(),
        ...learnf.read(),
        ...codef.read(),
        ...mcpf.read(),
        ...techf.read(),
        ...backups.read(),
      },
    });
    dirty.clean();
    await dashf.apply(saved?.name || f.name.value.trim());
    await refreshDirectory();
    if (state.current) { renderHeader(); renderMembers(); }
    toast(isNew ? "Bot created" : "Bot saved");
    showProfile("bot", saved.name);
  };
  acts.push(action(isNew ? "Create bot" : "Save bot", async () => {
    try { await saveBot(); } catch (err) { jump(err.message); throw err; }
  }, "btn btn-primary"));
  // A failed save says what's wrong; this opens the section it's about.
  const where = [[/skill/i, "skills"], [/handle|name/i, "basics"], [/model|backend|temperature|context/i, "model"],
    [/tool|web|search|source|file/i, "tools"], [/picture|video|image|vision|photo/i, "media"], [/code|mcp/i, "code"],
    [/lesson|learn|library|document/i, "memory"], [/share|access|dashboard|owner/i, "sharing"], [/voice/i, "voice"]];
  function jump(msg) {
    const hit = msg && where.find(([re]) => re.test(msg));
    if (hit && hit[1] !== sections.current()) sections.show(hit[1]);
  }
  dialog({ title: isNew ? "Create a bot" : `Edit ${b.display_name || b.name}`, body, actions: acts, sheet: true, guard: dirty.guard });
}

// disarm puts an armed button back as it was (its label is the caller's).
export function disarm(btn, label) {
  delete btn.dataset.armed;
  if ("title0" in btn.dataset) { btn.title = btn.dataset.title0; delete btn.dataset.title0; }
  btn.textContent = label;
  btn._bubble?.remove();
}

// confirmInline: the first click asks, the second goes ahead. A short
// question replaces the button's label; a longer one would squeeze or
// overflow the button, so the button says "Click again" and the
// explanation shows in a small bubble next to it, kept on screen.
export function confirmInline(btn, label) {
  if (btn.dataset.armed) { btn._bubble?.remove(); return true; }
  btn.dataset.armed = "1";
  if (!("title0" in btn.dataset)) btn.dataset.title0 = btn.title; // put back by disarm()
  const why = label.replace(/\s*click again(?: to go ahead)?[:.]?\s*/i, " ").replace(/^\s*confirm:\s*/i, "").replace(/^[\s:;,]+|[\s:;,]+$/g, "");
  btn.title = `${why || btn.title || btn.textContent}: click again to go ahead`;
  if (label.length <= 24) { btn.textContent = label; return false; }
  if (why.length <= 24 && /\?$/.test(why)) { btn.textContent = why; return false; } // "Delete 2 skills? Click again": the question fits
  btn.textContent = "Click again";
  if (why) confirmBubble(btn, why.charAt(0).toUpperCase() + why.slice(1));
  return false;
}

const popovers = typeof HTMLElement !== "undefined" && "popover" in HTMLElement.prototype;

// floatNear places an element (a bubble, a menu) by an anchor, inside the
// window: in the top layer where the browser has popovers (above dialogs
// too), else in the anchor's dialog or the page.
export function floatNear(el, anchor, { align = "start" } = {}) {
  if (!el.isConnected) {
    if (popovers) { el.setAttribute("popover", el.getAttribute("popover") || "manual"); document.body.append(el); }
    else (anchor.closest("dialog") || document.body).append(el);
  }
  if (popovers && !el.matches(":popover-open")) el.showPopover();
  el.style.position = "fixed";
  el.style.margin = "0";
  el.style.maxWidth = `min(320px, ${window.innerWidth - 16}px)`;
  const r = anchor.getBoundingClientRect(), b = el.getBoundingClientRect();
  let left = align === "end" ? r.right - b.width : r.left;
  left = Math.max(8, Math.min(left, window.innerWidth - b.width - 8));
  let top = r.bottom + 6;
  if (top + b.height > window.innerHeight - 8) top = Math.max(8, r.top - b.height - 6);
  el.style.left = `${left}px`;
  el.style.top = `${top}px`;
}

function confirmBubble(btn, text) {
  btn._bubble?.remove();
  const bubble = h("div", { class: "confirm-bubble", role: "status" }, text);
  btn._bubble = bubble;
  floatNear(bubble, btn);
  // Gone when the button is put back, used, scrolled away or removed.
  const done = () => { bubble.remove(); clearInterval(timer); window.removeEventListener("scroll", done, true); window.removeEventListener("resize", done); };
  const timer = setInterval(() => { if (!btn.isConnected || !btn.dataset.armed || !bubble.isConnected) done(); }, 300);
  window.addEventListener("scroll", done, true);
  window.addEventListener("resize", done);
}

// menuButton: a "⋯" button with a menu of actions (keyboard: arrows, Home,
// End, Esc). items: { label, onSelect, danger, href, download, title }.
export function menuButton({ label = "⋯", ariaLabel = "More", items = [] }) {
  const btn = h("button", { type: "button", class: "btn btn-quiet btn-icon more-btn", "aria-label": ariaLabel, title: ariaLabel, "aria-haspopup": "menu", "aria-expanded": "false" }, label);
  const menu = h("div", { class: "menu-pop", role: "menu", "aria-label": ariaLabel, hidden: true });
  for (const it of items.filter(Boolean)) {
    const el = it.href
      ? h("a", { role: "menuitem", class: "menu-item", href: it.href, download: it.download ?? null, title: it.title || null, tabindex: "-1" }, it.label)
      : h("button", { type: "button", role: "menuitem", class: "menu-item" + (it.danger ? " danger" : ""), title: it.title || null, tabindex: "-1" }, it.label);
    el.addEventListener("click", (e) => { close(false); if (!it.href) { e.preventDefault(); it.onSelect?.(); } });
    menu.append(el);
  }
  const list = () => [...menu.querySelectorAll('[role="menuitem"]')];
  const outside = (e) => { if (!menu.contains(e.target) && !btn.contains(e.target)) close(false); };
  // Esc closes the menu (only the menu: not the panel or window behind it).
  const esc = (e) => { if (e.key === "Escape") { e.preventDefault(); e.stopImmediatePropagation(); close(true); } };
  const close = (focus) => {
    if (menu.hidden) return;
    menu.hidden = true;
    if (popovers && menu.matches(":popover-open")) menu.hidePopover();
    menu.remove();
    btn.setAttribute("aria-expanded", "false");
    document.removeEventListener("pointerdown", outside, true);
    document.removeEventListener("keydown", esc, true);
    window.removeEventListener("resize", onMove);
    window.removeEventListener("scroll", onMove, true);
    if (focus) btn.focus();
  };
  const onMove = () => close(false);
  const open = (focusFirst) => {
    menu.hidden = false;
    floatNear(menu, btn, { align: "end" });
    btn.setAttribute("aria-expanded", "true");
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("keydown", esc, true);
    window.addEventListener("resize", onMove);
    window.addEventListener("scroll", onMove, true);
    if (focusFirst) list()[0]?.focus();
  };
  btn.addEventListener("click", (e) => { if (menu.hidden) open(e.detail === 0); else close(false); });
  btn.addEventListener("keydown", (e) => { if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); open(true); } });
  menu.addEventListener("keydown", (e) => {
    const l = list(), i = l.indexOf(document.activeElement);
    if (e.key === "ArrowDown") { e.preventDefault(); l[(i + 1) % l.length]?.focus(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); l[(i - 1 + l.length) % l.length]?.focus(); }
    else if (e.key === "Home") { e.preventDefault(); l[0]?.focus(); }
    else if (e.key === "End") { e.preventDefault(); l[l.length - 1]?.focus(); }
    else if (e.key === "Tab") close(false);
  });
  return btn;
}

// --- rooms

export function createRoom() {
  const title = h("input", { required: true, maxlength: "120", placeholder: "Late-night jazz" });
  const desc = h("textarea", { rows: "2", maxlength: "1000", placeholder: "What's this room for? Bots read this too." });
  const vis = (v, label, sub) => h("label", { class: "pick-check" }, h("input", { type: "radio", name: "vis", value: v, checked: v === "public" }), h("span", {}, label, " ", h("span", { class: "subtle" }, sub)));
  const bots = usableBots().map((b) => h("label", { class: "pick-check" }, h("input", { type: "checkbox", value: b.name }), avatar("bot", b.name, "sm"), h("span", {}, b.display_name || b.name)));
  const people = [...state.users.values()].filter((u) => u.id !== state.me.id).map((u) => h("label", { class: "pick-check" }, h("input", { type: "checkbox", value: u.id }), avatar("user", u.id, "sm"), h("span", {}, u.display_name || u.id)));
  const checked = (els) => els.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value);
  dialog({
    form: true,
    title: "Create a room",
    body: h("div", { class: "stack" },
      h("label", {}, "Name", title),
      h("label", {}, "Description", desc),
      h("fieldset", { class: "fieldset" }, h("legend", {}, "Who can find it"), vis("public", "Public", "anyone can browse and join"), vis("private", "Private", "only people you invite")),
      bots.length ? h("fieldset", { class: "fieldset" }, h("legend", {}, "Bots"), bots) : null,
      people.length ? h("fieldset", { class: "fieldset" }, h("legend", {}, "Invite people"), people) : null),
    actions: [action("Create room", async () => {
      if (!title.value.trim()) return dialogError("Give the room a name.");
      const conv = await rpc("createRoom", {
        title: title.value.trim(), description: desc.value.trim(),
        visibility: $("#dialog input[name=vis]:checked").value, bots: checked(bots), users: checked(people),
      });
      closeDialog();
      await refreshConversations();
      await openConversation(conv.id);
    }, "btn btn-primary")],
  });
}

export async function browseRooms() {
  const res = await rpc("listRooms");
  const rooms = res.rooms || [];
  const list = h("div", { class: "pick-list" }, rooms.length ? rooms.map((r) => {
    const joined = r.participants.some((p) => p.kind === "user" && p.id === state.me.id);
    const people = r.participants.filter((p) => p.kind === "user").length;
    const bots = r.participants.filter((p) => p.kind === "bot").length;
    return h("button", { class: "pick", type: "button", onclick: async () => { closeDialog(); await openConversation(r.id); } },
      h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, "#"),
      h("span", { class: "who" }, h("strong", {}, r.title, joined ? h("span", { class: "bot-tag" }, "joined") : null),
        h("small", {}, (r.description ? r.description + " — " : "") + `${people} ${people === 1 ? "person" : "people"}, ${bots} ${bots === 1 ? "bot" : "bots"}`)));
  }) : h("p", { class: "subtle" }, "No public rooms yet."));
  dialog({ title: "Public rooms", body: list, actions: [action("Create a room", async () => createRoom(), "btn btn-primary")] });
}

export function newDirect() {
  const q = h("input", { type: "search", placeholder: "Search people and bots", "aria-label": "Search people and bots" });
  const list = h("div", { class: "pick-list" });
  const entries = [
    ...usableBots().map((b) => ({ kind: "bot", id: b.name, name: b.display_name || b.name, sub: b.bio || "Bot" })),
    ...[...state.users.values()].filter((u) => u.id !== state.me.id).map((u) => ({ kind: "user", id: u.id, name: u.display_name || u.id, sub: u.bio || "@" + u.id })),
  ];
  const render = () => {
    const term = q.value.trim().toLowerCase();
    const hits = entries.filter((e) => !term || e.name.toLowerCase().includes(term) || e.id.toLowerCase().includes(term));
    list.replaceChildren(...(hits.length ? hits.map((e) => h("button", {
      class: "pick", type: "button", onclick: async () => {
        try {
          const conv = await rpc("openDirect", { kind: e.kind, id: e.id });
          closeDialog(); await refreshConversations(); await openConversation(conv.id);
        } catch (err) { dialogError(err.message); }
      },
    }, avatar(e.kind, e.id), h("span", { class: "who" }, h("strong", {}, e.name, e.kind === "bot" ? h("span", { class: "bot-tag" }, "bot") : null), h("small", {}, e.sub))))
      : [h("p", { class: "subtle" }, "No one matches that.")]));
  };
  q.addEventListener("input", render);
  render();
  dialog({ title: "Start a direct conversation", body: h("div", { class: "stack" }, q, list) });
}

export function invite() {
  const c = state.current;
  const inRoom = (kind, id) => c.participants.some((p) => p.kind === kind && p.id === id);
  const entries = [
    ...usableBots().filter((b) => !inRoom("bot", b.name)).map((b) => ({ kind: "bot", id: b.name, name: b.display_name || b.name })),
    ...[...state.users.values()].filter((u) => !inRoom("user", u.id)).map((u) => ({ kind: "user", id: u.id, name: u.display_name || u.id })),
  ];
  const list = h("div", { class: "pick-list" }, entries.length ? entries.map((e) => h("button", {
    class: "pick", type: "button", onclick: async () => {
      try {
        await rpc("invite", e.kind === "bot" ? { conversation_id: c.id, bot: e.id } : { conversation_id: c.id, user_id: e.id });
        closeDialog(); refreshCurrent(); toast(`${e.name} added`);
      } catch (err) { dialogError(err.message); }
    },
  }, avatar(e.kind, e.id), h("span", { class: "who" }, h("strong", {}, e.name, e.kind === "bot" ? h("span", { class: "bot-tag" }, "bot") : null)))) : h("p", { class: "subtle" }, "Everyone's already here."));
  dialog({ title: `Invite to ${convName(c)}`, body: list });
}

export function search() {
  const q = h("input", { type: "search", placeholder: state.current ? `Search ${convName(state.current)}` : "Search all your conversations", "aria-label": "Search messages" });
  const scope = h("select", { "aria-label": "Where to search" },
    state.current ? h("option", { value: "here" }, "This conversation") : null,
    h("option", { value: "all" }, "All my conversations"));
  // Filters: who wrote it, when, with a file, in threads.
  const people = state.current ? state.current.participants.map((p) => [p.kind, p.id])
    : [...state.users.keys()].map((id) => ["user", id]).concat([...state.bots.keys()].map((n) => ["bot", n]));
  const from = h("select", { "aria-label": "From" }, h("option", { value: "" }, "Anyone"),
    az(people, ([k, id]) => profileOf(k, id).name).map(([k, id]) => h("option", { value: k + ":" + id }, profileOf(k, id).name + (k === "bot" ? " (bot)" : id === state.me.id ? " (you)" : ""))));
  const after = h("input", { type: "date", "aria-label": "From date" });
  const before = h("input", { type: "date", "aria-label": "To date" });
  const files = h("input", { type: "checkbox" });
  const threads = h("select", { "aria-label": "Threads" }, h("option", { value: "" }, "Everywhere"), h("option", { value: "none" }, "Not in threads"), h("option", { value: "only" }, "Only in threads"));
  const filters = h("details", { class: "more search-filters" }, h("summary", {}, "Filters"),
    h("div", { class: "grid-2" }, h("label", {}, "From", from), h("label", {}, "Where", threads)),
    h("div", { class: "grid-2" }, h("label", {}, "On or after", after), h("label", {}, "On or before", before)),
    h("label", { class: "pick-check" }, files, h("span", {}, "With a picture, video or document")));
  const results = h("div", { class: "pick-list" });
  const run = async () => {
    const params = { query: q.value.trim(), from: from.value || undefined, has_file: files.checked || undefined, threads: threads.value || undefined };
    if (after.value) params.after = new Date(after.value + "T00:00:00").toISOString();
    if (before.value) { const d = new Date(before.value + "T00:00:00"); d.setDate(d.getDate() + 1); params.before = d.toISOString(); }
    if (!params.query && !params.from && !params.has_file && !params.threads && !params.after && !params.before) return;
    if (scope.value === "here" && state.current) params.conversation_id = state.current.id;
    const res = await rpc("searchMessages", params);
    const hits = res.messages || [];
    results.replaceChildren(...(hits.length ? hits.map((m) => {
      const conv = state.convs.find((c) => c.id === m.conversation_id);
      const plain = state.e2e.plain.get(m.id);
      const text = typeof plain === "string" ? plain : m.content;
      return h("button", { class: "result", type: "button", onclick: async () => {
        closeDialog();
        if (m.data?.thread) { await openConversation(m.conversation_id); await openThread(m); } else await jumpTo(m.conversation_id, m.id);
      } },
        h("strong", {}, m.author_name || profileOf(m.author_kind, m.author_id).name), " ",
        h("small", {}, (conv ? "in " + convName(conv) + ", " : "") + dayLabel(new Date(m.created_at)) + (m.data?.thread ? " · in a thread" : "")),
        h("div", {}, text.length > 220 ? text.slice(0, 220) + "…" : text));
    }) : [h("p", { class: "subtle" }, "Nothing found.")]));
  };
  q.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); run().catch((err) => dialogError(err.message)); } });
  const how = h("p", { class: "subtle" }, state.semantic ? "Finds messages that mean what you typed, even in other words (and exact words too)." : "Finds messages with the words you typed.");
  dialog({ title: "Search messages", body: h("div", { class: "stack" }, h("div", { class: "grid-2" }, q, scope), filters, how, results), actions: [action("Search", run, "btn btn-primary")] });
}

// sourcesFields: how careful the bot is about where its answers come from.
export function sourcesFields(b) {
  const links = h("select", { "aria-label": "Links in its replies" },
    h("option", { value: "", selected: !b.sources }, "Mark links that don't check out (⚠)"),
    h("option", { value: "strict", selected: b.sources === "strict" }, "Leave out links that don't check out"));
  const lib = h("input", { type: "checkbox", checked: !!b.library_only });
  return {
    el: h("fieldset", { class: "fieldset" }, h("legend", {}, "Sources"),
      h("label", {}, "Links in its replies", links),
      h("small", { class: "subtle" }, "Models make up web addresses. Links from a web search are kept; others are checked when web search is set up, and the strict setting leaves out any that don't lead to a real page."),
      h("label", { class: "pick-check" }, lib, h("span", {}, "Answer only from its library, citing document and page",
        " ", h("span", { class: "subtle" }, "When the library doesn't cover a question, it says so instead of answering from memory. Add documents under Library below.")))),
    read: () => ({ sources: links.value, library_only: lib.checked }),
  };
}

// dashboardField: admins only: leave the bot out of the admin dashboard
// (its replies, rooms' counts of them and its model tokens). Kept apart from
// the bot's settings, so its owner can't change it.
function dashboardField(b, isNew) {
  if (!state.me?.is_admin) return { el: null, apply: async () => {} };
  const box = h("input", { type: "checkbox" });
  let was = false;
  if (!isNew) rpc("adminDashboardHidden").then((r) => { was = (r.bots || []).includes(b.name); box.checked = was; }).catch(() => {});
  return {
    el: h("fieldset", { class: "fieldset" }, h("legend", {}, "Admin"),
      h("label", { class: "pick-check" }, box, h("span", {}, "Leave out of the admin dashboard ",
        h("span", { class: "subtle" }, "Its replies, the rooms' counts of them and its model tokens aren't shown there (for test or private bots). Only admins see this.")))),
    apply: async (name) => { if (box.checked !== was && name) await rpc("adminSetDashboardHidden", { bot: name, hidden: box.checked }); },
  };
}
