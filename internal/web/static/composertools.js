// The message box's tools, behind its + button: one menu with each tool's
// name and shortcut, so the box itself is only the text and Send.

import { $, h } from "./app.js";

const NAMES = {
  "btn-attach": ["Pictures or documents", ""],
  "btn-files": ["Files for bots", ""],
  "btn-emoji": ["Emoji", ":"],
  "btn-code-fmt": ["Code block", "/code"],
  "btn-poll": ["Poll", "/poll"],
  "btn-translate": ["Translate my message", ""],
  "btn-suggest": ["Suggest a reply", ""],
  "btn-image": ["Create a picture", "/image"],
  "btn-video": ["Make a video", "/video"],
  "btn-mic": ["Dictate", "Ctrl+Space"],
  "btn-voice": ["Voice mode", ""],
};

const items = () => [...$("#composer-tools").querySelectorAll('[role="menuitem"]')].filter((b) => !b.hidden);

export function toolsOpen() { return !$("#composer-tools").hidden; }

export function closeTools(focusPlus = false) {
  const menu = $("#composer-tools"), plus = $("#btn-plus");
  if (!menu || menu.hidden) return;
  menu.hidden = true;
  plus.setAttribute("aria-expanded", "false");
  plus.classList.remove("open");
  if (focusPlus) plus.focus();
}

function openTools(focusFirst) {
  const menu = $("#composer-tools"), plus = $("#btn-plus");
  menu.hidden = false;
  plus.setAttribute("aria-expanded", "true");
  plus.classList.add("open");
  if (focusFirst) items()[0]?.focus();
}

export function wireToolsMenu() {
  const menu = $("#composer-tools"), plus = $("#btn-plus");
  for (const [id, [name, key]] of Object.entries(NAMES)) {
    const b = $("#" + id);
    if (!b) continue;
    b.removeAttribute("title"); // the name is shown
    b.append(h("span", { class: "tool-name" }, name), key ? h("kbd", { class: "tool-key", translate: "no" }, key) : h("span"));
  }
  plus.addEventListener("click", (e) => { if (toolsOpen()) closeTools(); else openTools(e.detail === 0); });
  plus.addEventListener("keydown", (e) => {
    if (e.key === "ArrowUp" || e.key === "ArrowDown") { e.preventDefault(); openTools(true); }
  });
  // Choosing a tool closes the menu (after its own handler has run).
  menu.addEventListener("click", (e) => { if (e.target.closest('[role="menuitem"]')) setTimeout(() => closeTools(), 0); });
  menu.addEventListener("keydown", (e) => {
    const list = items(), i = list.indexOf(document.activeElement);
    if (e.key === "Escape") { e.preventDefault(); closeTools(true); }
    else if (e.key === "ArrowDown") { e.preventDefault(); list[(i + 1) % list.length]?.focus(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); list[(i - 1 + list.length) % list.length]?.focus(); }
    else if (e.key === "Home") { e.preventDefault(); list[0]?.focus(); }
    else if (e.key === "End") { e.preventDefault(); list[list.length - 1]?.focus(); }
    else if (e.key === "Tab") closeTools();
  });
  document.addEventListener("pointerdown", (e) => {
    if (toolsOpen() && !menu.contains(e.target) && !plus.contains(e.target)) closeTools();
  });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && toolsOpen()) closeTools(true); });
}
