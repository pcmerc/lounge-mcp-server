// Lounge — Code (chat/console.go): chats straight with a model.
//
// A console chat is a conversation of its own kind, shown in the sidebar's
// Code list instead of Rooms or Direct. While one is open the header
// trades the room controls for a model menu, Instructions and Delete; the
// rest (messages, replies as they're written, try again, edit with ↑, code
// blocks, the Code panel as the chat's workspace) is the ordinary chat.

import { az,
  $, fail, h, openConversation, refreshConversations, rpc, showEmpty, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog, editorDialog
} from "./dialogs.js";
import { modelPicker } from "./code.js";

const LAST_MODEL = "lounge.consoleModel";
const key = (m) => m.backend + "\u0000" + m.model;

export const consoleOn = () => !!state.consoleInfo?.enabled;
export const isConsole = (c) => c?.kind === "console";
export const consoleChat = (id) => state.consoleChats?.get(id);

// noteConsole takes the console part of myConversations.
export function noteConsole(res) {
  if (res.console_info) state.consoleInfo = res.console_info;
  state.consoleChats = new Map((res.console || []).map((c) => [c.id, c]));
}

export function consoleTitle(c) { return consoleChat(c.id)?.title || "New chat"; }

function modelLabel(backend, model) {
  const m = (state.consoleInfo?.models || []).find((x) => x.backend === backend && x.model === model);
  return m ? (m.label || m.model) : (model || "the model");
}

// ---------------------------------------------------------------- sidebar

export function renderConsoleList() {
  const sec = $("#console-section");
  if (!sec) return;
  const chats = state.convs.filter(isConsole).sort((a, b) => (b.updated_at || "").localeCompare(a.updated_at || ""));
  sec.hidden = !consoleOn() && !chats.length;
  $("#btn-console-new").hidden = !consoleOn();
  const item = (c) => {
    const current = state.current?.id === c.id;
    return h("li", {}, h("button", {
      class: "conv-item console-item", type: "button", "aria-current": current ? "true" : "false",
      title: consoleTitle(c), onclick: () => openConversation(c.id).catch(fail),
    }, h("span", { class: "room-glyph", "aria-hidden": "true" }, "✦"), h("span", { class: "name" }, consoleTitle(c))));
  };
  $("#console-list").replaceChildren(...chats.map(item)); // empty: just the heading and its +
}

// newConsoleChat opens an empty chat (the open one, if it's still empty)
// with the last model you used.
export async function newConsoleChat() {
  if (!consoleOn()) { toast("Code isn't available."); return; }
  if (isConsole(state.current) && !state.msgs.some((m) => m.kind === "message")) { $("#input").focus(); return; }
  const models = state.consoleInfo.models || [];
  if (!models.length) { toast(state.me?.is_admin ? "No models are offered yet: add some under Admin → Code." : "No models are offered yet: ask an admin."); return; }
  let last = null;
  try { last = localStorage.getItem(LAST_MODEL); } catch { /* fine */ }
  const m = models.find((x) => key(x) === last) || models[0];
  const r = await rpc("consoleNew", { backend: m.backend, model: m.model });
  await refreshConversations();
  await openConversation(r.conversation.id);
}

// ---------------------------------------------------------------- header

let fetching = false;
export function renderConsoleHeader(c) {
  if (!consoleChat(c.id) && !fetching) { // opened from a link before the list came in
    fetching = true;
    refreshConversations().then(() => { if (state.current?.id === c.id && consoleChat(c.id)) renderConsoleHeader(c); }).catch(() => {}).finally(() => { fetching = false; });
  }
  const cc = consoleChat(c.id) || {};
  const info = state.consoleInfo || { models: [] };
  const title = $("#room-title");
  title.replaceChildren(h("button", { type: "button", class: "console-title", title: "Rename", onclick: () => renameChat(c).catch(fail) }, consoleTitle(c)));
  $("#room-desc").textContent = "";
  // The model menu, by provider.
  const sel = h("select", { class: "console-model", "aria-label": "Model" });
  const groups = new Map();
  for (const m of info.models || []) {
    const b = (state.backends || []).find((x) => x.name === m.backend);
    const g = b?.label || m.backend;
    if (!groups.has(g)) groups.set(g, h("optgroup", { label: g }));
    groups.get(g).append(h("option", { value: key(m), selected: m.backend === cc.backend && m.model === cc.model }, m.label || m.model));
  }
  sel.append(...groups.values());
  if (cc.model && !(info.models || []).some((m) => m.backend === cc.backend && m.model === cc.model)) {
    sel.prepend(h("option", { value: "", selected: true, disabled: true }, `${cc.model} (not offered any more)`));
  }
  sel.disabled = !consoleOn();
  sel.addEventListener("change", async () => {
    const [backend, model] = sel.value.split("\u0000");
    try {
      const r = await rpc("consoleUpdate", { conversation_id: c.id, backend, model });
      state.consoleChats.set(c.id, r.chat);
      try { localStorage.setItem(LAST_MODEL, sel.value); } catch { /* fine */ }
      placeholder(c);
      toast(`Now talking to ${modelLabel(backend, model)}`);
    } catch (err) { fail(err); renderConsoleHeader(c); }
  });
  const del = h("button", { type: "button", class: "btn btn-quiet btn-sm console-del", title: "Delete this chat" }, "Delete");
  del.addEventListener("click", async () => {
    if (!confirmInline(del, "Delete?")) return;
    try {
      await rpc("consoleDelete", { conversation_id: c.id });
      await refreshConversations();
      showEmpty();
      toast("Chat deleted");
    } catch (err) { fail(err); }
  });
  $("#console-bar").replaceChildren(sel,
    h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Instructions, temperature, web search, tools, skills and pictures for this chat", onclick: () => settingsDialog(c) }, "Settings"),
    del);
  $("#console-bar").hidden = false;
  const lbl = $("#btn-code .lbl");
  if (lbl) lbl.textContent = "Workspace";
  $("#btn-code").title = "Workspace: a container where the model can read, change and run code";
  $("#btn-code").hidden = !(info.workspace || state.codeOn?.[c.id]);
  $("#messages").dataset.hello = `What are we working on? (${modelLabel(cc.backend, cc.model)})`;
  placeholder(c);
}

function placeholder(c) {
  const cc = consoleChat(c.id) || {};
  $("#input").placeholder = `Message ${modelLabel(cc.backend, cc.model)}`;
}

// leaveConsoleHeader puts the room controls back.
export function leaveConsoleHeader() {
  $("#console-bar").hidden = true;
  $("#console-bar").replaceChildren();
  const lbl = $("#btn-code .lbl");
  if (lbl) lbl.textContent = "Code";
  $("#btn-code").title = "Code session: a container where people and bots run commands on a codebase";
  $("#input").placeholder = "Write a message";
  delete $("#messages").dataset.hello;
}

async function renameChat(c) {
  const input = h("input", { value: consoleChat(c.id)?.title || "", maxlength: "120", placeholder: "Untitled" });
  dialog({
    form: true,
    title: "Rename the chat", body: h("label", {}, "Title", input),
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      const r = await rpc("consoleUpdate", { conversation_id: c.id, title: input.value });
      state.consoleChats.set(c.id, r.chat);
      closeDialog();
      renderConsoleHeader(c);
      renderConsoleList();
    }, "btn btn-primary")],
  });
}

function settingsDialog(c) {
  const cc = consoleChat(c.id) || {};
  const info = state.consoleInfo || {};
  const sys = h("textarea", { rows: "7", maxlength: "20000", placeholder: info.default_system || "" });
  sys.value = cc.system || "";
  const own = h("input", { type: "checkbox", checked: cc.temperature != null });
  const temp = h("input", { type: "range", min: "0", max: "2", step: "0.1", value: String(cc.temperature ?? 0.7), "aria-label": "Temperature" });
  const tempOut = h("output", {}, temp.value);
  const syncTemp = () => { temp.disabled = !own.checked; tempOut.textContent = own.checked ? temp.value : "the model's own"; };
  temp.addEventListener("input", syncTemp);
  own.addEventListener("change", syncTemp);
  syncTemp();
  const web = h("input", { type: "checkbox", checked: !!cc.web && !!info.web, disabled: !info.web });
  const files = h("input", { type: "checkbox", checked: !cc.no_files });
  // Tools, as on a bot (admin-only ones for admins).
  const tools = (state.tools || []).filter((t) => t.name !== "create_poll").map((t) => { // (polls need other people)
    const off = t.restricted && !state.me?.is_admin;
    const box = h("input", { type: "checkbox", value: t.name, checked: (cc.tools || []).includes(t.name) && !off, disabled: off });
    return h("label", { class: "pick-check" }, box, h("span", { class: "mono" }, t.name, off ? h("span", { class: "subtle" }, " (admins only)") : ""));
  });
  // Skills: mine and shared ones.
  const skills = (info.skills || []).map((sk) => h("label", { class: "pick-check" },
    h("input", { type: "checkbox", value: sk.id, checked: (cc.skills || []).includes(sk.id) }),
    h("span", {}, h("strong", {}, "/" + sk.name), " ", h("span", { class: "sub" }, sk.description))));
  // Pictures.
  const gens = state.images?.enabled ? (state.images.generators || []) : [];
  const pics = h("select", { "aria-label": "Picture generator" }, h("option", { value: "" }, "No pictures"),
    az(gens, (g) => g.label || g.name).map((g) => h("option", { value: g.name, selected: cc.pictures === g.name }, g.label || g.name)));
  const count = (list) => list.filter((l) => l.querySelector("input").checked).length;
  const ed = editorDialog({
    title: "This chat's settings",
    what: "settings",
    remember: "console",
    sections: [
      { id: "instructions", label: "Instructions", hint: "What the model is told before your messages; empty: the default shown.",
        summary: () => own.checked ? `temperature ${temp.value}` : "",
        els: [h("label", {}, h("span", {}, "Instructions ", h("span", { class: "sub" }, "what the model is told before your messages; empty: the default shown")), sys),
          h("label", { class: "pick-check" }, own, h("span", {}, "Set the temperature: ", tempOut, h("span", { class: "sub" }, " lower is steadier, higher more varied"))), temp] },
      { id: "web", label: "Web search", summary: () => web.checked ? "On" : "Off",
        els: [h("label", { class: "pick-check" }, web, h("span", {}, "The model can search the web and read pages ", h("span", { class: "sub" }, "(the model needs to handle tools)"))),
          info.web ? null : h("p", { class: "subtle" }, info.web_why || "Web search isn't available.")] },
      { id: "tools", label: "Tools", hint: "What the model may call while it answers, as for a bot. It needs a model that handles tools.",
        summary: () => tools.length ? `${count(tools)} on` : "",
        els: tools.length ? h("div", { class: "tool-grid" }, tools) : h("p", { class: "subtle" }, "This server has no tools for models.") },
      { id: "skills", label: "Skills", hint: "Instructions for a kind of task: start a message with /name, or the model picks one when your message fits its description.",
        summary: () => count(skills) ? `${count(skills)} chosen` : "",
        els: skills.length ? h("div", { class: "stack-tight" }, skills) : h("p", { class: "subtle" }, "You have no skills yet (Skills, in the sidebar).") },
      { id: "pictures", label: "Pictures", summary: () => gens.length ? (pics.value || "None") : "",
        els: [gens.length ? pics : h("p", { class: "subtle" }, "No picture generators are set up."),
          gens.length ? h("p", { class: "subtle" }, "When you ask to see something, the model makes a picture with this generator.") : null] },
      { id: "files", label: "Files", summary: () => info.files ? (files.checked ? "On" : "Off") : "",
        els: info.files ? h("label", { class: "pick-check" }, files, h("span", {}, "Save code as files ",
          h("span", { class: "sub" }, "scripts and pages it writes become files you can open, preview and download as a .zip (in a chat with a workspace, they go in the workspace)"))) : null },
    ],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      const checked = (list) => list.map((l) => l.querySelector("input")).filter((i) => i.checked && !i.disabled).map((i) => i.value);
      const p = { conversation_id: c.id, system: sys.value, web: web.checked, files: files.checked, tools: checked(tools), skills: checked(skills) };
      if (gens.length) p.pictures = pics.value;
      if (own.checked) p.temperature = Number(temp.value); else p.no_temperature = true;
      const r = await rpc("consoleUpdate", p);
      state.consoleChats.set(c.id, r.chat);
      ed.dirty.clean();
      closeDialog(true);
      loadSkillsAgain(c);
      toast("Saved: it applies from the next reply");
    }, "btn btn-primary")],
  });
}

// The "/" list knows the chat's skills.
function loadSkillsAgain(c) {
  rpc("skillsHere", { conversation_id: c.id }).then((r) => { if (state.current?.id === c.id) state.skillsHere = r.skills || []; }).catch(() => {});
}

// After your first message, the chat is named after it.
export function onConsoleMessage(c, m) {
  if (!isConsole(c) || m.kind !== "message" || consoleChat(c.id)?.title) return;
  setTimeout(() => refreshConversations().then(() => { if (state.current?.id === c.id) renderConsoleHeader(c); }).catch(() => {}), 300);
}

// ---------------------------------------------------------------- admin

export async function showConsoleAdmin() {
  const r = await rpc("adminConsoleConfig", {});
  const c = r.config;
  let models = [...(c.models || [])];
  const on = h("input", { type: "checkbox", checked: r.enabled });
  const who = h("select", {}, [["admins", "Admins only"], ["groups", "Admins and these groups"], ["everyone", "Everyone"]].map(([v, l]) => h("option", { value: v, selected: c.who === v }, l)));
  const groups = h("div", { class: "stack-tight" }, (r.groups || []).map((g) => h("label", { class: "pick-check" },
    h("input", { type: "checkbox", value: g.id, checked: (c.groups || []).includes(g.id) }), h("span", {}, g.name))));
  if (!(r.groups || []).length) groups.append(h("p", { class: "subtle" }, "No groups yet (Admin → Groups)."));
  const syncWho = () => { groups.hidden = who.value !== "groups"; };
  who.addEventListener("change", syncWho);
  syncWho();
  const sys = h("textarea", { rows: "4", maxlength: "20000", placeholder: r.default_system });
  sys.value = c.system || "";

  // Models on offer.
  const list = h("div", { class: "stack-tight console-models" });
  const bLabel = (name) => (r.backends || []).find((b) => b.name === name)?.label || name;
  const drawList = () => {
    list.replaceChildren(...(models.length ? models.map((m, i) => {
      const label = h("input", { value: m.label || "", placeholder: m.model, maxlength: "80", "aria-label": "Label for " + m.model });
      label.addEventListener("input", () => { models[i].label = label.value; });
      const up = h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Move up", disabled: i === 0, onclick: () => { [models[i - 1], models[i]] = [models[i], models[i - 1]]; drawList(); ed.dirty.mark(); } }, "↑");
      return h("div", { class: "pub-row" },
        h("div", { class: "pub-main" }, h("strong", {}, m.model), h("small", { class: "subtle" }, bLabel(m.backend)), label),
        h("div", { class: "pub-acts" }, up, h("button", { type: "button", class: "btn btn-danger-quiet btn-sm", onclick: () => { models.splice(i, 1); drawList(); ed.dirty.mark(); } }, "Remove")));
    }) : [h("p", { class: "subtle" }, "No models yet: add some below. The first one is where new chats start.")]));
  };
  drawList();
  const backend = h("select", { "aria-label": "Provider" }, az(r.backends || [], (b) => b.label || b.name).map((b) => h("option", { value: b.name }, b.label || b.name)));
  const model = h("input", { placeholder: "model name", spellcheck: "false", "aria-label": "Model name" });
  let found = [];
  // The models this provider has, with ↻ and Other… (code.js).
  const picker = modelPicker(backend, model, { auto: true, defaultLabel: "Choose a model…", onList: (names) => { found = names; } });
  const add = (name) => {
    name = name.trim();
    if (!name || models.some((m) => m.backend === backend.value && m.model === name)) return;
    models.push({ backend: backend.value, model: name });
  };
  const ed = editorDialog({
    title: "Code",
    remember: "console-admin",
    what: "Code settings",
    sections: [
      { id: "access", label: "Access", summary: () => on.checked ? who.selectedOptions[0]?.textContent : "Off",
        hint: "Code lets people chat straight with a model, outside rooms and direct chats: they pick a model, write their own instructions, " +
          "and can give a chat a workspace (a code session, if they may start those). Chats are private to the person. Replies count towards the model's usage like bots' do.",
        els: [h("label", { class: "pick-check" }, on, h("span", {}, "Turn on Code")), h("label", {}, "Who can use it", who), groups] },
      { id: "models", label: "Models on offer", hint: "The first one is where new chats start.", summary: () => models.length ? `${models.length} model${models.length === 1 ? "" : "s"}` : "None yet",
        els: [list,
      h("div", { class: "row console-add align-start" }, backend, picker.el,
        h("button", { type: "button", class: "btn btn-quiet", onclick: () => { add(model.value); model.value = ""; picker.load(false); drawList(); ed.dirty.mark(); } }, "Add"),
        h("button", { type: "button", class: "btn btn-quiet", title: "Add every model this provider lists", onclick: () => { if (!found.length) { toast("That provider listed no models."); return; } found.forEach(add); drawList(); ed.dirty.mark(); } }, "Add all"))] },
      { id: "instructions", label: "Default instructions", hint: "For chats without their own; empty: the default shown.",
        els: [h("label", {}, h("span", { class: "visually-hidden" }, "Default instructions"), sys)] },
    ],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      const x = await rpc("adminSaveConsoleConfig", {
        enabled: on.checked,
        config: { who: who.value, groups: [...groups.querySelectorAll("input:checked")].map((i) => i.value), models, system: sys.value },
      });
      models = x.config.models || [];
      ed.dirty.clean();
      closeDialog(true);
      toast("Code settings saved");
      await refreshConversations();
    }, "btn btn-primary")],
  });
}
