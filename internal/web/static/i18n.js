// Lounge — interface languages. The screens are written in English, and
// English stays the default and the fallback. For another language this
// translates the page as it's drawn: text and a few attributes (placeholder,
// title, aria-label, alt) are looked up in /static/i18n/<lang>.json, exact
// strings first, then patterns with {0}-style holes ("Deleted {0}."). Anything
// not in the catalog stays in English.
//
// Safety: translations only ever go in as text (nodeValue / setAttribute),
// never as HTML, and what people and bots wrote (message text, names, titles,
// typed input, code) is never touched.

export const UI_LANGS = ["en", "es", "fr", "de", "pt"];
const STORE = "lounge.lang";
const ATTRS = ["placeholder", "title", "aria-label", "alt"];
// What people and bots wrote, and what you type: never translated.
const SKIP = [
  "[translate=no]", "script", "style", "textarea", "pre", "code", "kbd", "[contenteditable]",
  ".msg-text", ".msg-name", ".msg-translation", ".conv-item .name", "#room-title", ".tr-pop textarea",
].join(",");

let lang = "en";
let wanted = "en"; // what init was asked for (lang falls back to en if the catalog fails)
let strings = null; // Map: English → translation
let patterns = []; // [{ re, out, lit }]

const norm = (t) => t.replace(/\s+/g, " ").trim();

// chosen: the language to show. The account's setting wins (kept on this
// device too, so the sign-in page already speaks it); otherwise the browser's.
export function chosenLanguage(pref) {
  let l = pref;
  if (l === undefined) { try { l = localStorage.getItem(STORE) || ""; } catch { l = ""; } }
  if (!l) l = (navigator.language || "en").slice(0, 2).toLowerCase();
  return UI_LANGS.includes(l) ? l : "en";
}

export const currentLanguage = () => lang;

// remember: keeps the account's choice on this device; true if the page
// shows a different language than it should (so the caller reloads).
export function rememberLanguage(pref) {
  try {
    if ((localStorage.getItem(STORE) || "") !== (pref || "")) {
      if (pref) localStorage.setItem(STORE, pref); else localStorage.removeItem(STORE);
    }
  } catch { /* private mode: follows the browser */ }
  return chosenLanguage(pref || "") !== wanted;
}

// A hole glued to the end of a word ("file{1}") is a plural ending; a hole
// right before " word{n}" is the count. Narrow holes mean a near miss falls
// back to English instead of coming out wrong.
function plural(parts, i) {
  const before = parts[i - 1], after = parts[i + 1] ?? "";
  if (!/[A-Za-z]$/.test(before)) return false;
  return after === "" ? i + 2 >= parts.length : /^[\s.,;:!?)·]/.test(after);
}

function compile(en, out) {
  const parts = en.split(/(\{\d+\})/);
  let src = "^";
  const lits = [];
  for (let i = 0; i < parts.length; i++) {
    const p = parts[i];
    if (i % 2 === 0) { src += p.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"); if (p.trim()) lits.push(p); continue; }
    src += plural(parts, i) ? "(s|es|)"
      : /^ [A-Za-z]+$/.test(parts[i + 1]) && i + 2 < parts.length && plural(parts, i + 2) ? "(\\d[\\d.,]*)"
      : "(.+?)";
  }
  src += "$";
  const lit = lits.sort((a, b) => b.length - a.length)[0] || "";
  return { re: new RegExp(src, "s"), out, lit: lit.trim(), n: lits.join("").length };
}

let started = false;
export async function initLanguage(pref) {
  if (started) return;
  started = true;
  lang = wanted = chosenLanguage(pref);
  document.documentElement.lang = lang === "pt" ? "pt-BR" : lang;
  if (lang === "en") return;
  try {
    const v = new URL(import.meta.url).searchParams.get("v") || "";
    const res = await fetch(`/static/i18n/${lang}.json` + (v ? "?v=" + v : ""));
    if (!res.ok) throw new Error(String(res.status));
    const cat = await res.json();
    strings = new Map(Object.entries(cat.strings || {}).filter(([k, t]) => typeof t === "string" && k));
    patterns = (cat.patterns || []).filter((p) => Array.isArray(p) && typeof p[0] === "string" && typeof p[1] === "string")
      .map(([en, out]) => compile(en, out)).sort((a, b) => b.n - a.n);
  } catch {
    lang = "en"; strings = null; document.documentElement.lang = "en";
    return;
  }
  translateTree(document.body);
  new MutationObserver(onMutations).observe(document.body, {
    subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ATTRS,
  });
}

// t: a string in the current language (for code that wants it directly).
export function t(en) { return strings ? lookup(en) ?? en : en; }

function lookup(text) {
  const key = norm(text);
  // The catalog has nothing longer; this also keeps the patterns quick.
  if (!key || key.length > 700 || !/[A-Za-z]/.test(key)) return null;
  const hit = strings.get(key);
  if (hit !== undefined) return hit;
  for (const p of patterns) {
    if (p.lit && !key.includes(p.lit)) continue;
    const m = p.re.exec(key);
    if (m) return p.out.replace(/\{(\d+)\}/g, (_, i) => m[+i + 1] ?? "");
  }
  return null;
}

// az: a sorted copy of a list for a drop-down, A–Z the way the reader's
// language sorts: upper and lower case alike, accents beside their letter, and
// numbers in number order ("model-2" before "model-10"). label gives an item's
// shown text (in English: it's sorted as translated). Items pin() picks, such
// as "Default" or "Other…", keep their places; the rest fill the slots between.
let coll = null, collLang = "";
export function az(list, label = (x) => x, pin = () => false) {
  if (!coll || collLang !== lang) {
    try { coll = new Intl.Collator(lang, { numeric: true, sensitivity: "base" }); } catch { coll = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" }); }
    collLang = lang;
  }
  const all = [...(list || [])];
  const key = (x) => t(String(label(x) ?? ""));
  const loose = all.filter((x) => !pin(x)).map((x) => [key(x), x])
    .sort((a, b) => coll.compare(a[0], b[0]) || (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0)).map(([, x]) => x);
  let i = 0;
  return all.map((x) => (pin(x) ? x : loose[i++]));
}

// Last value we wrote into each node or attribute, so our own writes don't loop.
const wrote = new WeakMap();

function translateText(node) {
  const v = node.nodeValue;
  if (!v || wrote.get(node) === v) return;
  const parent = node.parentElement;
  if (!parent || parent.closest(SKIP)) return;
  const tr = lookup(v);
  if (tr == null) return;
  const lead = v.match(/^\s*/)[0], trail = v.match(/\s*$/)[0];
  const next = lead + tr + trail;
  wrote.set(node, next);
  if (next !== v) node.nodeValue = next;
}

function translateAttrs(el) {
  if (el.closest(SKIP) && !(el.matches("textarea, [contenteditable]") && !el.parentElement?.closest(SKIP))) return;
  let mine = wrote.get(el);
  for (const a of ATTRS) {
    const v = el.getAttribute(a);
    if (!v || mine?.[a] === v) continue;
    const tr = lookup(v);
    if (tr == null) continue;
    mine = mine || {};
    mine[a] = tr;
    wrote.set(el, mine);
    if (tr !== v) el.setAttribute(a, tr);
  }
}

function translateTree(root) {
  if (root.nodeType === Node.TEXT_NODE) return translateText(root);
  if (root.nodeType !== Node.ELEMENT_NODE) return;
  translateAttrs(root);
  const w = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => n.nodeType === Node.ELEMENT_NODE && n.matches(SKIP) && !n.matches("textarea, [contenteditable]")
      ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT,
  });
  for (let n = w.nextNode(); n; n = w.nextNode()) {
    if (n.nodeType === Node.TEXT_NODE) translateText(n);
    else translateAttrs(n);
  }
}

function onMutations(list) {
  for (const m of list) {
    if (m.type === "characterData") translateText(m.target);
    else if (m.type === "attributes") translateAttrs(m.target);
    else for (const n of m.addedNodes) translateTree(n);
  }
}
