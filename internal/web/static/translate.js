// Lounge — translation (web/translate.go): a message into your language
// (on request, or as they arrive), and your draft into another.

import { az,
  $, h, rpc, state, toast
} from "./app.js";
import { renderMarkdown } from "./chat.js";
import { modelPicker } from "./code.js";
import { currentLanguage, rememberLanguage } from "./i18n.js";

const cache = new Map(); // message id|lang|length → translation
let running = 0;
const queue = [];

export const translationOn = () => !!state.translation?.on;
const langName = (l) => state.translation?.languages?.[l] || l;

// targetLang: what you read in.
export function targetLang() {
  const p = state.prefs || {};
  const langs = state.translation?.languages || {};
  if (p.translate_to && langs[p.translate_to]) return p.translate_to;
  if (p.language && langs[p.language]) return p.language;
  const ui = currentLanguage();
  if (ui !== "en" && langs[ui]) return ui;
  const nav = (navigator.language || "en").slice(0, 2).toLowerCase();
  return langs[nav] ? nav : "en";
}

// translatable: plain text the server can read.
export function translatable(m) {
  return translationOn() && m.kind === "message" && !!m.id && !!m.content && !m.data?.e2e && !m.data?.poll && !m.data?.caption_is_prompt;
}

function show(m, li, t, auto) {
  const text = li.querySelector(":scope .msg-body > .msg-text");
  if (!text) return;
  li.querySelector(".msg-translation")?.remove();
  if (t.same) {
    if (!auto) toast(`It's already in ${langName(targetLang())}.`);
    return;
  }
  const body = h("div", { class: "msg-text" }, renderMarkdown(t.text));
  const toggle = h("button", { type: "button", class: "link-btn" }, auto ? "Show original" : "Hide");
  const box = h("div", { class: "msg-translation", lang: targetLang() },
    h("div", { class: "tr-head subtle" }, `Translated${t.from ? " from " + langName(t.from) : ""}${state.translation?.cloud ? " by a cloud service" : ""} · `, toggle), body);
  if (auto) {
    text.hidden = true;
    toggle.onclick = () => { text.hidden = !text.hidden; toggle.textContent = text.hidden ? "Show original" : "Show translation"; body.hidden = !text.hidden; };
  } else {
    toggle.onclick = () => { box.remove(); text.hidden = false; };
  }
  text.after(box);
}

async function fetchTranslation(m) {
  const lang = targetLang();
  const key = `${m.id}|${lang}|${m.content.length}`;
  if (!cache.has(key)) cache.set(key, rpc("translateMessage", { conversation_id: m.conversation_id, message_id: m.id, lang }));
  try { return await cache.get(key); } catch (x) { cache.delete(key); throw x; }
}

// translateMessage: the "Translate" menu item.
export async function translateMessage(m, li) {
  try { show(m, li, await fetchTranslation(m), false); } catch (x) { toast(x.message, true); }
}

// maybeAutoTranslate: messages from others, as they're shown, when you've
// turned it on (two at a time).
export function maybeAutoTranslate(m, li) {
  if (!state.prefs?.auto_translate || !translatable(m) || (m.author_kind === "user" && m.author_id === state.me?.id)) return;
  queue.push([m, li]);
  pump();
}

function pump() {
  while (running < 2 && queue.length) {
    const [m, li] = queue.shift();
    if (!li.isConnected) continue;
    running++;
    fetchTranslation(m).then((t) => { if (li.isConnected) show(m, li, t, true); }).catch(() => {}).finally(() => { running--; pump(); });
  }
}

// translateDraft: the composer's button: your draft into another language.
export function wireDraftTranslate() {
  const btn = $("#btn-translate");
  if (!btn) return;
  btn.addEventListener("click", () => {
    const input = $("#input");
    if (!input.value.trim()) { toast("Write something first, then translate it."); return; }
    document.querySelector(".tr-pop")?.remove();
    let last = "";
    try { last = localStorage.getItem("lounge.draftLang") || ""; } catch { /* private mode */ }
    const langs = az(Object.entries(state.translation?.languages || {}), ([, v]) => v);
    const sel = h("select", { "aria-label": "Translate into" }, langs.map(([k, v]) => h("option", { value: k, selected: k === last }, v)));
    const go = h("button", { type: "button", class: "btn btn-primary btn-sm" }, "Translate");
    const pop = h("div", { class: "tr-pop", role: "dialog", "aria-label": "Translate your message" },
      h("label", {}, "Into", sel), state.translation?.cloud ? h("small", { class: "subtle" }, "Your draft goes to a cloud service.") : null,
      h("div", { class: "row" }, go, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => pop.remove() }, "Cancel")));
    go.onclick = async () => {
      go.disabled = true;
      try {
        const before = input.value;
        const t = await rpc("translateText", { text: before, lang: sel.value });
        try { localStorage.setItem("lounge.draftLang", sel.value); } catch { /* fine */ }
        pop.remove();
        if (t.same) { toast(`It's already in ${langName(sel.value)}.`); return; }
        input.value = t.text;
        input.dispatchEvent(new Event("input", { bubbles: true }));
        toast("Translated. Press Ctrl+Z (or ⌘Z) in the box to undo.");
        input.focus();
      } catch (x) { toast(x.message, true); go.disabled = false; }
    };
    btn.closest("form").append(pop);
    sel.focus();
  });
}

export function syncDraftButton(encrypted) {
  const b = $("#btn-translate");
  if (b) b.hidden = !translationOn() || !!encrypted;
}

// UI_LANGUAGES: the languages the Lounge's own screens come in (i18n.js).
export const UI_LANGUAGES = { en: "English", es: "Español", fr: "Français", de: "Deutsch", pt: "Português (Brasil)" };

// languageFields: Your profile → Language (saved as you change it).
export function languageFields() {
  const p = { ...(state.prefs || {}) };
  const ui = h("select", { "aria-label": "The Lounge's language" },
    h("option", { value: "" }, "As my browser (" + (navigator.language || "en") + ")"),
    az(Object.entries(UI_LANGUAGES), ([, v]) => v).map(([k, v]) => h("option", { value: k, selected: k === p.language, translate: "no" }, v)));
  const langs = az(Object.entries(state.translation?.languages || UI_LANGUAGES), ([, v]) => v);
  const to = h("select", { "aria-label": "Translate messages into" }, h("option", { value: "" }, "The Lounge's language"),
    langs.map(([k, v]) => h("option", { value: k, selected: k === p.translate_to }, v)));
  const auto = h("input", { type: "checkbox", checked: !!p.auto_translate });
  const status = h("small", { class: "subtle", role: "status" });
  const save = async () => {
    const next = { ...state.prefs, language: ui.value, translate_to: to.value, auto_translate: auto.checked };
    try {
      state.prefs = await rpc("savePrefs", next);
      status.textContent = "Saved.";
      p.language = next.language;
      if (rememberLanguage(next.language)) { status.textContent = "Saved. Reloading in the new language…"; setTimeout(() => location.reload(), 600); }
    } catch (x) { status.textContent = x.message; }
  };
  for (const el of [ui, to, auto]) el.addEventListener("change", save);
  const on = translationOn();
  return h("div", { class: "stack" },
    h("label", {}, "The Lounge's language", ui),
    on ? h("label", {}, "Translate messages into", to) : null,
    on ? h("label", { class: "pick-check" }, auto, h("span", {}, h("strong", {}, "Translate messages as they arrive"), " ",
      h("span", { class: "subtle" }, `Messages in other languages show translated, with the original a click away.${state.translation?.cloud ? " They're sent to a cloud service to be translated." : ""} Never in encrypted chats.`))) : null,
    on ? null : h("p", { class: "subtle" }, "Translating messages isn't set up on this server."),
    status);
}

// showTranslationAdmin: Admin → Bots & models → Translation.
export async function showTranslationAdmin() {
  const { action, closeDialog, editorDialog } = await import("./dialogs.js");
  const { backendInfo } = await import("./admin.js");
  const r = await rpc("adminTranslation");
  const be = h("select", { "aria-label": "Backend" }, h("option", { value: "" }, "Off: no translating"),
    az(state.models).map((m) => { const info = backendInfo(m); return h("option", { value: m, selected: m === r.config.backend }, info ? `${m} · ${info.label}${info.cloud ? " (cloud)" : ""}` : m); }));
  const mo = h("input", { value: r.config.model || "", placeholder: "Its default model", spellcheck: "false" });
  const ed = editorDialog({
    title: "Translation",
    what: "translation settings",
    sections: [{ id: "tr", label: "Translation", summary: () => be.value || "Off",
      hint: "The model that translates messages and drafts. Each message is translated once per language and kept with it (deleted with it). Encrypted chats are never translated.",
      els: [h("div", { class: "grid-2 align-start" }, h("label", {}, "Backend", be), h("div", { class: "field" }, h("span", { class: "field-title" }, "Model"), modelPicker(be, mo, { auto: true }).el)),
        h("p", { class: "subtle" }, "A cloud model sees every message people translate, and people are told so. A small local model (e.g. a 7–8B instruct model) translates chat well enough for most languages."),
        r.feature ? null : h("p", { class: "notice warn" }, "Translation is switched off under Settings.")] }],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("adminSaveTranslation", { backend: be.value, model: mo.value.trim() });
      ed.dirty.clean(); closeDialog(true); toast("Translation saved. People see it after reloading the page.");
    }, "btn btn-primary")],
  });
}
