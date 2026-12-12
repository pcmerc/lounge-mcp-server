// Lounge — code in chat messages.
//
// Messages are Markdown-ish, so a pasted script used to lose its blank lines
// and indentation, and lines starting with # or - turned into headings and
// lists. A fenced block (``` … ```) keeps it as it is. This module:
//   - renders fenced blocks with a language label, light highlighting and Copy
//   - wraps pasted code in a fence (Ctrl+Z right after puts it back as plain
//     text; Ctrl+Shift+V pastes plain text)
//   - the </> button: fence the selection (or inline `code` for part of a line)
//   - /code [language]: send what follows as code
//   - inside an open fence, Enter adds a line (Ctrl+Enter sends)

import {
  $, h, toast
} from "./app.js";
import {
  LANG, tokens
} from "./code.js";

const FENCE = "```";

// Language names people write after ``` → the highlighter's names.
const ALIAS = { javascript: "js", typescript: "js", node: "js", python: "py", python3: "py", golang: "go", shell: "sh", bash: "sh", zsh: "sh", console: "sh",
  ps1: "sh", powershell: "sh", ruby: "rb", rust: "rs", kotlin: "java", csharp: "java", "c#": "java", "c++": "java", markdown: "md", dockerfile: "sh", makefile: "sh" };
export const hlLang = (name) => { const n = (name || "").trim().toLowerCase(); return ALIAS[n] || LANG[n] || ""; };

// guessLang: a best guess for a label (empty when unsure).
export function guessLang(text) {
  const t = text.slice(0, 4000), first = t.split("\n", 1)[0];
  if (/^#!.*\bpython/.test(first)) return "python";
  if (/^#!.*\b(ba|z)?sh\b/.test(first)) return "bash";
  if (/^#!.*\bnode\b/.test(first)) return "javascript";
  if (/^\s*[{[]/.test(t) && /^\s*[{[][\s\S]*[}\]]\s*$/.test(t) && /"\s*:/.test(t)) { try { JSON.parse(t); return "json"; } catch { /* not JSON */ } }
  if (/^\s*<(!doctype|html|div|svg|\?xml)/i.test(t)) return "html";
  if (/^package \w+/m.test(t) && /\bfunc\b/.test(t)) return "go";
  if (/^\s*(def |class \w+.*:|import \w+$|from [\w.]+ import )/m.test(t) && !/[;{}]\s*$/m.test(t)) return "python";
  if (/^\s*(fn |let mut |use \w+::|impl )/m.test(t)) return "rust";
  if (/^\s*(const|let|var|function|import|export)\b|=>/m.test(t) && /[;{})]\s*$/m.test(t)) return "javascript";
  if (/^\s*(SELECT|INSERT|UPDATE|DELETE|CREATE TABLE|WITH)\b/im.test(t) && /\b(FROM|INTO|SET|TABLE|AS)\b/i.test(t)) return "sql";
  if (/^\s*[\w.-]+\s*\{[^}]*:[^}]*;/m.test(t)) return "css";
  if (/^\s*(\$ |sudo |apt(-get)? |pip3? |npm |cd |export \w+=|if \[|for \w+ in |echo )/m.test(t)) return "bash";
  if (/^[\w-]+:(\s|$)/m.test(t) && /^\s+- /m.test(t) && !/[;{}]/.test(t)) return "yaml";
  return "";
}

// looksLikeCode: is pasted text a snippet (rather than prose)?
export function looksLikeCode(text) {
  const lines = text.replace(/\r/g, "").split("\n").filter((l) => l.trim());
  if (lines.length < 2) return false;
  if (/^#!/.test(lines[0])) return true;
  let score = 0;
  for (const l of lines) {
    if (/^(\t| {2,})\S/.test(l)) score += 1; // indented
    if (/[;{}]\s*$|^\s*[}\])]/.test(l)) score += 1; // ends like code
    if (/^\s*(def|class|function|func|import|from|const|let|var|return|if|for|while|elif|else|fi|done|package|public|private|#include|SELECT|echo|export)\b/.test(l)) score += 1;
    if (/[=!<>]=|=>|->|::|&&|\|\||\w\(.*\)|\$\{?\w/.test(l)) score += 0.5;
    if (/^\s*(#|\/\/|--) /.test(l)) score += 0.5; // comments
    if (/[.!?]["')]?$/.test(l) && l.split(" ").length > 6) score -= 1; // reads like a sentence
  }
  return score / lines.length >= 0.6;
}

// insideFence: is the caret within an unclosed ``` block?
export function insideFence(value, pos) {
  const before = value.slice(0, pos);
  return ((before.match(/(^|\n)\s*```/g) || []).length % 2) === 1;
}

// replaceRange edits the textarea with the browser's own undo (execCommand
// keeps Ctrl+Z working; falls back to setting the value).
function replaceRange(input, start, end, text, selStart = null, selEnd = null) {
  input.focus();
  input.setSelectionRange(start, end);
  let ok = false;
  try { ok = document.execCommand("insertText", false, text); } catch { ok = false; }
  if (!ok) {
    input.value = input.value.slice(0, start) + text + input.value.slice(end);
    input.dispatchEvent(new Event("input"));
  }
  const s = selStart ?? start + text.length;
  input.setSelectionRange(s, selEnd ?? s);
}

// fenced: text inside a fence, on its own lines.
function fenced(value, start, end, code, lang) {
  const pre = start > 0 && value[start - 1] !== "\n" ? "\n" : "";
  const post = end < value.length && value[end] !== "\n" ? "\n" : "";
  const body = code.replace(/\r/g, "").replace(/\n+$/, "");
  const open = pre + FENCE + (lang || "") + "\n";
  return { text: open + body + "\n" + FENCE + post, bodyStart: start + open.length, bodyEnd: start + open.length + body.length };
}

// formatCode: the </> button.
export function formatCode(input) {
  const { selectionStart: s, selectionEnd: e, value } = input;
  const sel = value.slice(s, e);
  if (sel && !sel.includes("\n")) { // part of a line → `inline`
    const tick = sel.includes("`") ? "``" : "`";
    replaceRange(input, s, e, tick + sel + tick, s + tick.length, s + tick.length + sel.length);
    return;
  }
  if (!sel && insideFence(value, s)) { toast("You're already in a code block."); return; }
  const f = fenced(value, s, e, sel, sel ? guessLang(sel) : "");
  replaceRange(input, s, e, f.text, f.bodyStart, f.bodyEnd);
}

let plainPaste = false, hintTimer = null;
// hint: a note under the box for a few seconds (it's empty otherwise, so
// the box stays uncluttered; the shortcuts live in the + menu).
function hint(text) {
  const el = $("#composer-note");
  if (!el) return;
  el.textContent = text;
  el.hidden = false;
  clearTimeout(hintTimer);
  hintTimer = setTimeout(() => { el.hidden = true; el.textContent = ""; }, 8000);
}

export function wireCodeFormatting(input) {
  input.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === "v") plainPaste = true;
  });
  input.addEventListener("paste", (e) => {
    const plain = plainPaste;
    plainPaste = false;
    const text = e.clipboardData?.getData("text/plain") || "";
    if (plain || !text.includes("\n") || text.includes(FENCE) || insideFence(input.value, input.selectionStart) || /^\/code\b/i.test(input.value)) return;
    if (e.clipboardData.files?.length || !looksLikeCode(text)) return;
    e.preventDefault();
    const s = input.selectionStart, e2 = input.selectionEnd;
    const body = text.replace(/\r/g, "");
    replaceRange(input, s, e2, body); // first as plain text (so Ctrl+Z gets back to it)…
    const f = fenced(input.value, s, s + body.length, body, guessLang(body));
    replaceRange(input, s, s + body.length, f.text); // …then fenced
    hint("Pasted as code. Ctrl+Z makes it plain text; Ctrl+Shift+V pastes without this.");
  });
}

// sendsOnEnter: false inside an open fence (Enter adds a line there).
export function enterAddsLine(input, e) {
  if (e.ctrlKey || e.metaKey) return false;
  return insideFence(input.value, input.selectionStart);
}

// codeCommand: "/code [lang]\n…" → a fenced message; "/code" alone → a
// fence to type into. Returns { send } or { typed } or null.
export function codeCommand(content, input) {
  const m = /^\/code\b[ \t]*([\w+#.-]*)[ \t]*(?:\n([\s\S]*)|[ \t]+([\s\S]*))?$/i.exec(content);
  if (!m) return null;
  let lang = m[1] || "", body = (m[2] ?? m[3] ?? "");
  if (!m[2] && !m[3] && lang && !hlLang(lang) && !/^[a-z]+$/i.test(lang)) { body = lang; lang = ""; }
  if (!body.trim()) {
    input.value = "";
    const f = fenced("", 0, 0, "", lang);
    replaceRange(input, 0, 0, f.text, f.bodyStart, f.bodyStart);
    hint("Type or paste the code. Enter adds a line here; Ctrl+Enter sends.");
    return { typed: true };
  }
  if (body.trim().startsWith(FENCE)) return { send: body.trim() };
  return { send: FENCE + (lang || guessLang(body)) + "\n" + body.replace(/\n+$/, "") + "\n" + FENCE };
}

// A file name for a block's Download: the one written after the language
// (```python hello.py), else snippet.<extension>.
const EXT = { python: "py", py: "py", javascript: "js", js: "js", typescript: "ts", ts: "ts", go: "go", golang: "go", rust: "rs", rs: "rs",
  java: "java", kotlin: "kt", c: "c", cpp: "cpp", "c++": "cpp", csharp: "cs", "c#": "cs", ruby: "rb", rb: "rb", php: "php", swift: "swift",
  bash: "sh", sh: "sh", shell: "sh", zsh: "sh", powershell: "ps1", ps1: "ps1", sql: "sql", html: "html", css: "css", json: "json",
  yaml: "yml", yml: "yml", toml: "toml", xml: "xml", markdown: "md", md: "md", dockerfile: "Dockerfile", makefile: "Makefile" };
export function blockFileName(lang) {
  const [l = "", name = ""] = (lang || "").trim().split(/\s+/);
  if (/^[\w][\w.\-/]{0,120}$/.test(name) && !name.includes("..")) return name.split("/").pop();
  const ext = EXT[l.toLowerCase()];
  if (ext === "Dockerfile" || ext === "Makefile") return ext;
  return "snippet." + (ext || "txt");
}

// codeBlock renders one fenced block.
export function codeBlock(code, lang) {
  const label = (lang || "").trim().split(/\s+/)[0];
  const hl = code.length > 100000 ? "" : hlLang(label);
  const c = h("code", {});
  for (const [t, cls] of hl ? tokens(code, hl) : [[code, ""]]) c.append(cls ? h("span", { class: "t-" + cls }, t) : document.createTextNode(t));
  const copy = h("button", { type: "button", class: "code-copy", "aria-label": "Copy the code" }, "Copy");
  copy.addEventListener("click", async (e) => {
    e.stopPropagation();
    try { await navigator.clipboard.writeText(code); copy.textContent = "Copied"; }
    catch { copy.textContent = "Couldn't copy"; }
    setTimeout(() => { copy.textContent = "Copy"; }, 1500);
  });
  const fname = blockFileName(lang);
  const named = /\S\s+\S*\.\w|\S\s+(Dockerfile|Makefile)\b/.test((lang || "").trim()) && !fname.startsWith("snippet.");
  const save = h("button", { type: "button", class: "code-copy", "aria-label": "Download the code as " + fname, title: "Download as " + fname }, "Download");
  save.addEventListener("click", (e) => {
    e.stopPropagation();
    const url = URL.createObjectURL(new Blob([code.endsWith("\n") ? code : code + "\n"], { type: "text/plain" }));
    const a = h("a", { href: url, download: fname });
    document.body.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  });
  return h("div", { class: "code-block" },
    h("div", { class: "code-head" }, h("span", { class: "code-lang" }, label || "code"),
      named ? h("span", { class: "code-file", title: "Saved in the chat's project as " + fname }, fname) : null, h("span", { class: "code-acts" }, save, copy)),
    h("pre", { tabindex: "0" }, c));
}
