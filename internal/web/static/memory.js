// Lounge — your memory (web/usermemory.go): what bots know about you in
// every one of your private chats, with a general part and one per project.
// Bots suggest; nothing is kept until you say so. Download it as memory.md,
// or import one.

import { az,
  fill, h, profileOf, rpc, state, toast
} from "./app.js";
import { overlay } from "./library.js";
import {
  action, confirmInline
} from "./dialogs.js";
import { openMenu } from "./chat.js";

const projectName = (p) => p || "General";

// memoryChat: whether a conversation gets your memory: a direct chat or Code
// chat where you're the only person.
export function memoryChat(c) {
  if (!c || !state.memory?.on) return false;
  if (c.kind !== "direct" && c.kind !== "console") return false; // never rooms or groups (chat/usermemory.go)
  const people = (c.participants || []).filter((p) => p.kind === "user");
  return people.length === 1 && people[0].id === state.me.id && (c.participants || []).some((p) => p.kind === "bot");
}

// memoryFields: the Memory section of Your profile. Saved as you change it.
export function memoryFields() {
  const box = h("div", { class: "stack memory" }, h("p", { class: "subtle" }, "Loading…"));
  let mem = null, on = true;
  const apply = (r) => {
    mem = r.memory; on = r.on;
    state.memory = { ...(state.memory || {}), on: r.on, projects: mem.projects, chats: mem.chats || {}, pending: mem.pending.length, off: mem.off };
    render();
  };
  const call = async (method, args) => apply(await rpc(method, args));
  const projectSelect = (cur, label) => h("select", { "aria-label": label }, ["", ...az(mem.projects, projectName)].map((p) => h("option", { value: p, selected: p === (cur || "") }, projectName(p))));

  const pendingRow = (it) => {
    const text = h("input", { value: it.text, maxlength: "1000", "aria-label": "Suggested note" });
    const proj = projectSelect(it.project, "Project for this note");
    const conv = state.convs.find((c) => c.id === it.conversation_id);
    return h("div", { class: "memory-pending stack-tight" },
      h("small", { class: "subtle" }, `Suggested by ${profileOf("bot", it.bot).name || it.bot}`, conv ? ` in ${conv.kind === "direct" ? "your direct chat" : (conv.title || "a chat")}` : "", ` · ${new Date(it.created).toLocaleDateString()}`),
      h("div", { class: "row memory-edit" }, text, proj),
      h("div", { class: "row" },
        action("Keep", () => call("approveMemory", { id: it.id, text: text.value, project: proj.value }).then(() => toast("Kept")), "btn btn-primary btn-sm"),
        action("Not this", () => call("deleteMemoryItem", { id: it.id }), "btn btn-quiet btn-sm")));
  };

  const itemRow = (it) => {
    const row = h("div", { class: "memory-item" });
    const view = () => {
      const del = action("Delete", async () => {
        if (!confirmInline(del, "Delete")) return;
        await call("deleteMemoryItem", { id: it.id });
      }, "btn btn-quiet btn-sm danger");
      row.replaceChildren(
        h("span", { class: "memory-text", translate: "no" }, it.text),
        h("span", { class: "row memory-actions" },
          it.source === "bot" ? h("small", { class: "subtle", title: "Suggested by a bot, kept by you" }, `Suggested by ${profileOf("bot", it.bot).name || it.bot}`) : null,
          h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: edit }, "Edit"), del));
    };
    const edit = () => {
      const text = h("input", { value: it.text, maxlength: "1000", "aria-label": "Note" });
      const proj = projectSelect(it.project, "Project for this note");
      row.replaceChildren(h("div", { class: "row memory-edit" }, text, proj,
        action("Save", () => call("saveMemoryItem", { id: it.id, text: text.value, project: proj.value }), "btn btn-primary btn-sm"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: view }, "Cancel")));
      text.focus();
    };
    view();
    return row;
  };

  const projectBlock = (p) => {
    const items = mem.items.filter((it) => (it.project || "") === p);
    const chats = Object.values(mem.chats || {}).filter((x) => x === p).length;
    const head = h("div", { class: "row memory-head" }, h("h4", {}, projectName(p)),
      p ? h("small", { class: "subtle" }, chats === 1 ? "1 chat" : `${chats} chats`) : h("small", { class: "subtle" }, "every private chat"),
      h("span", { class: "spacer" }));
    if (p) {
      const del = action("Delete project", async () => {
        if (!confirmInline(del, `Delete "${p}" and its ${items.length} notes`)) return;
        await call("deleteMemoryProject", { name: p });
      }, "btn btn-quiet btn-sm danger");
      head.append(h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => {
        const name = h("input", { value: p, maxlength: "60", "aria-label": "Project name" });
        head.replaceChildren(name, action("Rename", () => call("saveMemoryProject", { old: p, name: name.value }), "btn btn-primary btn-sm"),
          h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: render }, "Cancel"));
        name.focus();
      } }, "Rename"), del);
    }
    return h("div", { class: "memory-block stack-tight" }, head,
      items.length ? items.map(itemRow) : h("p", { class: "subtle" }, p ? "Nothing for this project yet." : "Nothing yet."));
  };

  const render = () => {
    const use = h("input", { type: "checkbox", checked: !mem.off });
    use.addEventListener("change", () => call("saveMemorySettings", { off: !use.checked, cloud: mem.cloud }).catch((e) => toast(e.message)));
    const cloud = h("input", { type: "checkbox", checked: !!mem.cloud });
    cloud.addEventListener("change", () => call("saveMemorySettings", { off: mem.off, cloud: cloud.checked }).catch((e) => toast(e.message)));

    const text = h("textarea", { rows: "2", maxlength: "1000", placeholder: "e.g. I write Go and Python; keep answers short and show code first.", "aria-label": "Something to remember" });
    const proj = projectSelect("", "Project for the new note");
    const add = action("Remember", async () => {
      await call("saveMemoryItem", { text: text.value, project: proj.value });
      toast("Remembered");
    }, "btn btn-primary btn-sm");

    const newName = h("input", { maxlength: "60", placeholder: "New project", "aria-label": "New project name" });
    const newProj = action("Add project", () => call("saveMemoryProject", { old: "", name: newName.value }), "btn btn-quiet btn-sm");

    const file = h("input", { type: "file", accept: ".zip,.md,.markdown,.txt,application/zip,text/markdown,text/plain", hidden: true });
    file.addEventListener("change", async () => {
      const f = file.files[0];
      file.value = "";
      if (!f) return;
      if (f.size > 512 * 1024) { toast("That file is too big (up to 512 KB)."); return; }
      try {
        const prev = await rpc("previewMemoryImport", { name: f.name, data: toBase64(await f.arrayBuffer()) });
        reviewImport(f.name, prev, apply);
      } catch (err) { toast(err.message); }
    });

    box.replaceChildren(...[
      h("p", { class: "subtle" }, "What bots know about you in all your private chats with them: direct chats with bots and Code chats, never rooms or chats with other people, and never encrypted chats. General notes go to every one of them; a project's notes only to the chats you put in that project (in a chat: Details → Memory)."),
      on ? null : h("p", { class: "form-error" }, "Memory is turned off on this server, so bots don't get it right now. You can still look at it, download it and delete it."),
      h("label", { class: "pick-check" }, use, h("span", {}, h("strong", {}, "Use my memory"), h("small", { class: "subtle" }, " Off: bots don't get it or suggest anything; nothing is deleted."))),
      h("label", { class: "pick-check" }, cloud, h("span", {}, h("strong", {}, "Also for bots on cloud services"), h("small", { class: "subtle" }, " Off: only bots running on this server's network get it (and only if none of their backups is a cloud model)."))),
      mem.pending.length ? h("div", { class: "stack-tight" }, h("p", { class: "section-label" }, `Suggested by bots (${mem.pending.length})`),
        h("p", { class: "subtle" }, "Nothing here is used until you keep it. Change the wording first if you like."), mem.pending.map(pendingRow)) : null,
      h("div", { class: "stack-tight" }, h("p", { class: "section-label" }, "Add a note"), text, h("div", { class: "row" }, proj, add)),
      ["", ...mem.projects].map(projectBlock),
      h("div", { class: "row" }, newName, newProj),
      h("div", { class: "row" },
        action("Download memory.md", async () => {
          const r = await rpc("exportMemory");
          const url = URL.createObjectURL(new Blob([r.markdown], { type: "text/markdown" }));
          const a = h("a", { href: url, download: "memory.md" });
          document.body.append(a); a.click(); a.remove();
          setTimeout(() => URL.revokeObjectURL(url), 10000);
        }, "btn btn-quiet"),
        h("button", { type: "button", class: "btn btn-quiet", onclick: () => file.click() }, "Import memory…"), file),
      h("p", { class: "subtle" }, "Import a memory.md, or the .zip that claude.ai's memory export gives you. You see every note first and choose what to keep; nothing is replaced. In a claude.ai export, profile and preferences go to General, and each area and topic becomes a project. Notes about other people (people/) are left out."),
    ].flat().filter(Boolean));
  };

  rpc("myMemory").then(apply).catch((err) => box.replaceChildren(h("p", { class: "form-error" }, err.message)));
  return box;
}

function toBase64(buf) {
  const bytes = new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}

// reviewImport: every note a file would add, grouped by project, each with a
// tick; only the ticked ones are saved. Shown as text, never as a page.
function reviewImport(fileName, prev, apply) {
  const { root, body, foot } = overlay("Import memory", "memory-import");
  const groups = new Map();
  for (const n of prev.notes) {
    if (!groups.has(n.project)) groups.set(n.project, []);
    groups.get(n.project).push(n);
  }
  const ticks = [];
  const count = h("span", { class: "subtle" });
  const go = h("button", { type: "button", class: "btn btn-primary" });
  const update = () => {
    const n = ticks.filter((t) => t.box.checked).length;
    go.textContent = n === 1 ? "Import 1 note" : `Import ${n} notes`;
    go.disabled = n === 0;
    count.textContent = `${n} of ${ticks.filter((t) => !t.box.disabled).length} chosen`;
  };
  const row = (n) => {
    const box = h("input", { type: "checkbox", checked: !n.known, disabled: !!n.known, onchange: update });
    ticks.push({ box, note: n });
    return h("label", { class: "pick-check memory-import-row" }, box,
      h("span", {}, n.text,
        n.known ? h("small", { class: "subtle" }, " Already in your memory") : null,
        n.cut ? h("small", { class: "subtle" }, " Shortened to 1,000 characters") : null));
  };
  const group = ([project, notes]) => {
    const all = h("input", { type: "checkbox", checked: notes.some((n) => !n.known), "aria-label": `All of ${projectName(project)}` });
    const mine = [];
    const section = h("section", { class: "stack-tight memory-import-group" },
      h("label", { class: "pick-check" }, all, h("strong", {}, projectName(project)),
        h("small", { class: "subtle" }, project && !(state.memory?.projects || []).includes(project) ? " new project" : "")),
      notes.map((n) => { const r = row(n); mine.push(ticks[ticks.length - 1]); return r; }));
    all.addEventListener("change", () => { for (const t of mine) if (!t.box.disabled) t.box.checked = all.checked; update(); });
    return section;
  };
  const skipped = prev.skipped || [];
  fill(body,
    h("p", { class: "subtle" }, `From ${fileName}. Tick the notes bots should know about you; untick anything you'd rather they didn't. Nothing is saved until you press Import.`),
    prev.people ? h("p", { class: "subtle" }, prev.people === 1 ? "1 note about other people (people/) was left out." : `${prev.people} notes about other people (people/) were left out.`) : null,
    prev.notes.length ? null : h("p", {}, "No notes found in that file."),
    h("div", { class: "row" },
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { for (const t of ticks) if (!t.box.disabled) t.box.checked = true; update(); } }, "Select all"),
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { for (const t of ticks) t.box.checked = false; update(); } }, "Select none"),
      count),
    [...groups].map(group),
    skipped.length ? h("details", {}, h("summary", {}, skipped.length === 1 ? "1 file wasn't read" : `${skipped.length} files weren't read`),
      h("ul", { class: "bullets" }, skipped.map((s) => h("li", {}, s)))) : null);
  go.addEventListener("click", async () => {
    const notes = ticks.filter((t) => t.box.checked).map((t) => ({ text: t.note.text, project: t.note.project }));
    go.disabled = true;
    try {
      const r = await rpc("importMemory", { notes });
      apply(r);
      toast(r.added ? (r.added === 1 ? "Added 1 note" : `Added ${r.added} notes`) : "Nothing new to add");
      root.close();
    } catch (err) { toast(err.message); update(); }
  });
  fill(foot, h("button", { type: "button", class: "btn", onclick: () => root.close() }, "Cancel"), go);
  update();
}

// chatProjectMenu: put this chat in a memory project.
export function chatProjectMenu(anchor, c, openMemory) {
  const cur = state.memory?.chats?.[c.id] || "";
  const pick = (p) => async () => {
    try {
      const r = await rpc("setChatProject", { conversation_id: c.id, project: p });
      state.memory = { ...state.memory, chats: r.memory.chats || {}, projects: r.memory.projects };
      updateChatProjectButton(c);
      toast(p ? `This chat is in "${p}"` : "This chat uses your general memory");
    } catch (err) { toast(err.message); }
  };
  openMenu(anchor, [
    ...["", ...(state.memory?.projects || [])].map((p) => [(p === cur ? "✓ " : "") + projectName(p), pick(p)]),
    ["Your memory…", openMemory],
  ]);
}

export function updateChatProjectButton(c) {
  const btn = document.querySelector("#btn-memory");
  if (!btn) return;
  btn.hidden = !memoryChat(c);
  const p = state.memory?.chats?.[c?.id] || "";
  btn.textContent = p ? `Memory: ${p}` : "Memory: General";
  btn.title = state.memory?.off ? "Your memory is paused (Your profile → Memory)" : "Which of your memory's projects bots here get";
}
