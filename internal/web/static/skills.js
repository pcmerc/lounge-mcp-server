// Lounge — skills: reusable know-how bots use when a message calls for it
// (chat/skills.go). Making and editing them, sharing (admins approve),
// importing and exporting SKILL.md zips, choosing a bot's skills, the "/"
// list in the message box, and the "used a skill" line on replies.

import {
  $, fail, h, profileOf, rpc, state, toast
} from "./app.js";
import {
  action, confirmInline, dialog, editorDialog, pickList, sectioned
} from "./dialogs.js";
import {
  renderMarkdown
} from "./chat.js";
import {
  browseDialog, installedSection, pluginSettings
} from "./plugins.js";

const statusLabel = { private: "Only your bots", pending: "Waiting for an admin", shared: "Shared with everyone" };

// ---------------------------------------------------------------- the skills screen

export async function showSkills(note) {
  const r = await rpc("skills");
  const skills = r.skills || [];
  paintSkillsBadge(r.pending);
  const mine = skills.filter((s) => s.owner === state.me.id);
  const shared = skills.filter((s) => s.status === "shared"); // everyone's, yours included
  const pending = state.me.is_admin ? skills.filter((s) => s.owner !== state.me.id && s.status === "pending") : [];
  const others = state.me.is_admin ? skills.filter((s) => s.owner !== state.me.id && s.status === "private") : [];
  const row = (s) => h("button", { type: "button", class: "pick skill-row", onclick: () => openSkill(s) },
    h("span", { class: "room-glyph skill-glyph", "aria-hidden": "true" }, "/"),
    h("span", { class: "who" }, h("strong", {}, s.title, " ", h("span", { class: "handle" }, "/" + s.name)),
      h("small", {}, s.description + (s.owner !== state.me.id ? ` · by ${profileOf("user", s.owner).name}` : "") + ` · ${statusLabel[s.status] || s.status}` +
        (s.source ? ` · from ${s.source.plugin}` : ""))));
  const n = (k) => `${k} skill${k === 1 ? "" : "s"}`;
  // Delete one (its row's button) or several (tick them, Delete selected).
  const remove = async (list) => {
    const res = await rpc("deleteSkills", { ids: list.map((s) => s.id) });
    const failed = (res.results || []).filter((x) => x.error);
    const msg = `Deleted ${n(res.deleted)}.` + (failed.length ? ` Not deleted: ${failed.map((x) => `/${x.name || x.id} (${x.error})`).join(", ")}.` : "");
    await showSkills(msg);
  };
  const mayChange = (s) => s.owner === state.me.id || state.me.is_admin;
  // Share or stop sharing one (its row's buttons) or several (ticked).
  const setSharing = (share) => async (list) => {
    const res = await rpc("shareSkills", { ids: list.map((s) => s.id), share });
    const failed = (res.results || []).filter((x) => x.error);
    const done = list.length - failed.length;
    const what = share ? (state.me.is_admin ? "Shared" : "Asked to share") : "Stopped sharing";
    await showSkills(`${what} ${n(done)}.` + (failed.length ? ` Not changed: ${failed.map((x) => `/${x.name || x.id} (${x.error})`).join(", ")}.` : "") +
      (share && !state.me.is_admin && done ? " An admin will look at them." : ""));
  };
  const actions = [
    { verb: state.me.is_admin ? "Share with everyone" : "Ask to share", applies: (s) => mayChange(s) && (state.me.is_admin ? s.status !== "shared" : s.status === "private"), run: setSharing(true) },
    { verb: "Stop sharing", applies: (s) => mayChange(s) && s.status !== "private", run: setSharing(false) },
    { verb: "Delete", applies: mayChange, run: remove, danger: true, confirm: true },
  ];
  const listOf = (list, empty) => pickList(list, { row, actions, noun: n, empty });
  const importInput = h("input", { type: "file", accept: ".zip,application/zip", hidden: true });
  importInput.addEventListener("change", async () => {
    const f = importInput.files[0];
    if (!f) return;
    try {
      const resp = await fetch("/ui/skill-import", { method: "POST", headers: { "X-Lounge": "1", "Content-Type": "application/zip" }, body: f });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) throw new Error(data.error || "Couldn't import that skill.");
      await showSkills(`Imported /${data.skill.name}.` + (data.skipped?.length ? ` Left out (not text): ${data.skipped.join(", ")}.` : ""));
    } catch (err) { fail(err); }
  });
  const back = () => showSkills().catch(fail);
  const plugins = await installedSection(back, (msg) => showSkills(msg));
  const intro = "A skill is know-how a bot uses when a message calls for it: a checklist, a template, a way of working. Give skills to your bots in their settings; people can also ask for one by starting a message with its /name.";
  const notice = note ? h("p", { class: "notice", role: "status" }, note) : null;
  const sections = sectioned([
    pending.length ? { id: "pending", label: "Waiting for you", hint: "People asked to share these with everyone: open one to approve or turn it down.", summary: () => n(pending.length), els: [notice, listOf(pending, "")] } : null,
    { id: "mine", label: "Yours", hint: intro, summary: () => n(mine.length), els: [pending.length ? null : notice, listOf(mine, "You haven't made any skills yet.")] },
    { id: "shared", label: "Shared with everyone", hint: "Any bot can use these: yours that are shared, and others'.", summary: () => n(shared.length), els: listOf(shared, "No shared skills yet.") },
    others.length ? { id: "others", label: "Other people's", hint: "Private skills: only their owners' bots use them.", summary: () => n(others.length), els: listOf(others, "") } : null,
    plugins.el ? { id: "plugins", label: "Installed plugins", hint: "Installed from repositories: open one to check for updates or uninstall it.", summary: () => plugins.count ? `${plugins.count} installed` : "", els: plugins.el } : null,
  ].filter(Boolean), { remember: "skills", rows: ".pick-row", find: "Find a skill" });
  if (note) sections.show(pending.length ? "pending" : "mine");
  dialog({
    title: "Skills",
    sheet: true,
    body: [sections.el, importInput],
    actions: [
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => importInput.click() }, "Import (.zip)…"),
      plugins.canInstall ? h("button", { type: "button", class: "btn btn-quiet", onclick: () => browseDialog(back) }, "Install from a repository…") : null,
      state.me.is_admin ? h("button", { type: "button", class: "btn btn-quiet", onclick: () => pluginSettings(back).catch(fail) }, "Skill settings…") : null,
      h("span", { class: "spacer" }),
      action("New skill", async () => editSkill(null), "btn btn-primary"),
    ],
  });
}

// openSkill: lists leave files' text out, so the whole skill is fetched first.
async function openSkill(listed) {
  let s;
  try { s = await rpc("skill", { id: listed.id }); } catch (err) { fail(err); return; }
  if (s.owner === state.me.id || state.me.is_admin) editSkill(s); else viewSkill(s);
}

function sourceLine(s) {
  if (!s.source) return null;
  return h("p", { class: "subtle" }, `Installed from ${s.source.repo} (${s.source.plugin}, ${s.source.path}) @ ${(s.source.commit || "").slice(0, 12)}.`);
}

function viewSkill(s) {
  dialog({
    title: s.title,
    wide: true,
    body: h("div", { class: "stack" },
      h("p", {}, h("span", { class: "handle" }, "/" + s.name), " · ", s.description, " · by ", profileOf("user", s.owner).name),
      sourceLine(s),
      h("div", { class: "skill-preview" }, renderMarkdown(s.instructions)),
      s.files?.length ? h("p", { class: "subtle" }, "Files: " + s.files.map((f) => f.name).join(", ")) : null),
    actions: [h("a", { class: "btn btn-quiet", href: `/ui/skill-export/${encodeURIComponent(s.id)}`, download: s.name + ".zip" }, "Export (.zip)"),
      h("span", { class: "spacer" }), h("button", { type: "button", class: "btn", onclick: () => showSkills().catch(fail) }, "Back")],
  });
}

// editSkill makes a new skill (s null) or changes one.
export function editSkill(s) {
  const isNew = !s;
  s = s || { name: "", title: "", description: "", instructions: "", files: [] };
  const f = {
    name: h("input", { value: s.name, required: true, pattern: "[a-z0-9][a-z0-9\\-]{1,40}", placeholder: "lease-review", spellcheck: "false", autocapitalize: "off" }),
    title: h("input", { value: s.title, maxlength: "80", placeholder: "Lease review" }),
    description: h("input", { value: s.description, maxlength: "500", placeholder: "Reviewing a commercial lease: what to check and how to report it" }),
    instructions: h("textarea", { rows: "12", class: "mono-ish tall-editor", placeholder: "Step by step: what to do, what to look for, how to lay out the answer. Markdown is fine." }, s.instructions),
  };
  let files = (s.files || []).map((x) => ({ ...x }));
  const fileList = h("ul", { class: "skill-files" });
  const drawFiles = () => fileList.replaceChildren(...files.map((x, i) => h("li", {},
    h("span", {}, x.name), h("span", { class: "subtle" }, ` ${Math.max(1, Math.round(x.text.length / 1000))}k characters `),
    h("button", { type: "button", class: "link-btn", onclick: () => { files.splice(i, 1); drawFiles(); ed?.dirty.mark(); } }, "Remove"))));
  drawFiles();
  const pick = h("input", { type: "file", multiple: true, accept: ".md,.txt,.csv,.tsv,.json,.yaml,.yml,.html,.xml", hidden: true });
  pick.addEventListener("change", async () => {
    for (const file of pick.files) {
      if (file.size > 1 << 20) { toast(`${file.name} is over 1 MB.`, true); continue; }
      files = files.filter((x) => x.name !== file.name).concat([{ name: file.name, text: await file.text() }]);
    }
    pick.value = "";
    drawFiles();
    ed?.dirty.mark();
  });
  const status = isNew ? null : h("p", { class: "subtle" }, "Status: " + (statusLabel[s.status] || s.status) +
    (s.review_note ? ` · Not shared: ${s.review_note}` : "") + (s.status === "shared" && !state.me.is_admin ? " · Changing it sends it back to an admin." : ""));
  const save = async () => {
    const out = await rpc("saveSkill", { skill: { ...s, name: f.name.value.trim(), title: f.title.value.trim(), description: f.description.value.trim(), instructions: f.instructions.value, files } });
    ed.dirty.clean();
    toast(isNew ? `Made /${out.name}.` : `Saved /${out.name}.`);
    return out;
  };
  const acts = [];
  if (!isNew) {
    const mine = s.owner === state.me.id;
    if (state.me.is_admin && s.status === "pending" && !mine) {
      acts.push(action("Approve sharing", async () => { await rpc("reviewSkill", { id: s.id, approve: true }); toast(`/${s.name} is shared.`); await showSkills(); }, "btn"));
      acts.push(h("button", { type: "button", class: "btn btn-quiet", onclick: () => turnDown(s) }, "Turn down…"));
    }
    if (mine || state.me.is_admin) {
      if (s.status === "private") acts.push(action(state.me.is_admin ? "Share with everyone" : "Ask to share", async () => {
        await save();
        const out = await rpc("shareSkill", { id: s.id, share: true });
        await showSkills(out.status === "shared" ? `/${s.name} is shared.` : `Asked an admin to share /${s.name}.`);
      }, "btn btn-quiet"));
      else acts.push(action(s.status === "pending" ? "Cancel sharing" : "Stop sharing", async () => {
        await rpc("shareSkill", { id: s.id, share: false });
        await showSkills(`/${s.name} is private again.`);
      }, "btn btn-quiet"));
      const del = action("Delete", async () => {
        if (!confirmInline(del, "Confirm delete")) return;
        await rpc("deleteSkill", { id: s.id });
        await showSkills(`Deleted /${s.name}.`);
      }, "btn btn-quiet danger");
      acts.push(del);
    }
    acts.push(h("a", { class: "btn btn-quiet", href: `/ui/skill-export/${encodeURIComponent(s.id)}`, download: s.name + ".zip" }, "Export"));
  }
  let ed = null;
  ed = editorDialog({
    title: isNew ? "New skill" : "/" + s.name,
    sections: [
      { id: "about", label: "About", hint: "What it's called, and when a bot should use it.", summary: () => "/" + (f.name.value.trim() || "…"),
        els: [status, isNew ? null : sourceLine(s),
          h("div", { class: "grid-2" }, h("label", {}, "Name (what /name calls it)", f.name), h("label", {}, "Title", f.title)),
          h("label", {}, "When to use it (one line; this is how a bot knows the skill fits)", f.description)] },
      { id: "instructions", label: "Instructions", hint: "Step by step: what to do, what to look for, how to lay out the answer. Markdown is fine.",
        summary: () => `${f.instructions.value.length.toLocaleString()} characters`, els: f.instructions },
      { id: "files", label: "Reference files", hint: "Templates, checklists or examples the instructions refer to (text files). They go to the bot with the instructions.",
        summary: () => files.length ? `${files.length} file${files.length === 1 ? "" : "s"}` : "",
        els: [fileList, pick, h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => pick.click() }, "Add files…"))] },
    ],
    actions: [...acts, h("span", { class: "spacer" }), action(isNew ? "Make it" : "Save", async () => {
      if (!f.name.checkValidity() || !f.description.value.trim()) { ed.sections.show("about"); throw new Error("Give it a name (lowercase letters, digits and -) and say when to use it."); }
      await save(); await showSkills();
    }, "btn btn-primary")],
  });
}

function turnDown(s) {
  const why = h("textarea", { rows: "3", maxlength: "500", placeholder: "e.g. It repeats the Contracts skill: add to that one instead." });
  dialog({
    title: `Don't share /${s.name}?`,
    body: h("div", { class: "stack" }, h("p", {}, `It stays private to ${profileOf("user", s.owner).name}, who sees your note.`), h("label", {}, "Why (optional)", why)),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => editSkill(s) }, "Back"), h("span", { class: "spacer" }),
      action("Turn it down", async () => { await rpc("reviewSkill", { id: s.id, approve: false, note: why.value.trim() }); await showSkills(`/${s.name} stays private.`); }, "btn btn-primary")],
  });
}

export function paintSkillsBadge(n) {
  const el = $("#skills-count");
  if (!el) return;
  el.hidden = !state.me?.is_admin || !n;
  el.textContent = n ? String(n) : "";
  el.title = n ? `${n} waiting for approval` : "";
}

// ---------------------------------------------------------------- a bot's skills

// skillFields: which skills a bot has (shared ones, and its owner's own).
export function skillFields(b, isNew) {
  const owner = isNew ? (state.me.is_admin ? "" : state.me.id) : (b.owner || "");
  let boxes = [];
  let max = 0;
  const box = h("div", { class: "stack-tight skill-choices" }, h("p", { class: "subtle" }, "Loading skills…"));
  const count = h("span", { class: "subtle", role: "status" });
  const filter = h("input", { type: "search", placeholder: "Filter skills", "aria-label": "Filter skills" });
  const chosenOnly = h("input", { type: "checkbox" });
  const tools = h("div", { class: "row skill-tools", hidden: true }, filter,
    h("label", { class: "pick-check" }, chosenOnly, h("span", {}, "Chosen only")),
    h("button", { type: "button", class: "link-btn", onclick: () => setShown(true) }, "Choose shown"),
    h("button", { type: "button", class: "link-btn", onclick: () => setShown(false) }, "Clear shown"), count);
  const shown = () => boxes.filter((l) => !l.hidden).map((l) => l.querySelector("input"));
  const recount = () => {
    const n = boxes.filter((l) => l.querySelector("input").checked).length;
    count.textContent = `${n} of up to ${max} chosen`;
    count.classList.toggle("danger", n > max);
  };
  const refilter = () => {
    const q = filter.value.trim().toLowerCase();
    for (const l of boxes) l.hidden = (q && !l.dataset.text.includes(q)) || (chosenOnly.checked && !l.querySelector("input").checked);
  };
  function setShown(on) {
    for (const x of shown()) x.checked = on;
    recount();
  }
  filter.addEventListener("input", refilter);
  chosenOnly.addEventListener("change", refilter);
  rpc("skills").then((r) => {
    max = r.per_bot || 200;
    const usable = (r.skills || []).filter((s) => s.status === "shared" || (owner && s.owner === owner) || (b.skills || []).includes(s.id));
    boxes = usable.map((s) => {
      const l = h("label", { class: "pick-check" },
        h("input", { type: "checkbox", value: s.id, checked: (b.skills || []).includes(s.id), onchange: recount }),
        h("span", {}, h("strong", {}, "/" + s.name), " ", h("span", { class: "subtle" }, s.description + (s.status !== "shared" ? ` (${statusLabel[s.status] || s.status})` : "") +
          (s.source ? ` · from ${s.source.plugin}` : ""))));
      l.dataset.text = [s.name, s.description, s.source?.plugin || ""].join(" ").toLowerCase();
      return l;
    });
    tools.hidden = boxes.length < 8;
    recount();
    box.replaceChildren(...(boxes.length ? boxes : [h("p", { class: "subtle" }, "No skills yet: make one under Skills in the sidebar.")]));
  }).catch(() => box.replaceChildren(h("p", { class: "subtle" }, "Couldn't load skills.")));
  const loading = h("input", { type: "checkbox", checked: !b.no_skill_loading });
  return {
    el: h("fieldset", { class: "fieldset" }, h("legend", {}, "Skills"),
      h("p", { class: "subtle" }, "The bot uses a skill when a message fits it, or the ones someone names at the start of a message (/lease-review /client-memo …, up to three). Its private skills only work on bots its owner made."),
      h("label", { class: "pick-check" }, loading, h("span", {}, h("strong", {}, "Let it load more of its skills while it answers"),
        h("span", { class: "subtle" }, " (up to three per reply, only from the ones chosen here). Turn off for small models that do best with one set of instructions."))),
      tools, box),
    read: () => ({ skills: boxes.length ? boxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value) : (b.skills || []), no_skill_loading: !loading.checked }),
  };
}

// ---------------------------------------------------------------- "/" in the message box

export async function loadSkillsHere(conv) {
  state.skillsHere = [];
  try {
    const r = await rpc("skillsHere", { conversation_id: conv.id });
    if (state.current?.id === conv.id) state.skillsHere = r.skills || [];
  } catch { /* no list */ }
}

