// Lounge — plugins from repositories (chat/plugins.go): look at a Git
// repository or .zip link, pick skills, commands, agents and MCP servers to
// install, keep them up to date, uninstall them; bot templates from agents;
// and the admin settings (local network, people's installs, skill scripts).

import { az,
  h, rpc, state, toast
} from "./app.js";
import {
  action, confirmInline, dialog, editorDialog, pickList, sectioned
} from "./dialogs.js";

const shortSha = (c) => (c || "").slice(0, 12);
const kindLabel = { skill: "Skill", command: "Command", agent: "Bot template", mcp: "MCP server", plugin: "Plugin" };

// installedSection: the installed plugins, for the skills screen.
export async function installedSection(back, done = back) {
  let r;
  try { r = await rpc("pluginInstalls"); } catch { return { el: null, canInstall: false }; }
  const list = r.installs || [];
  if (!list.length) return { el: null, canInstall: !!r.can_install };
  const row = (p) => {
    const counts = {};
    for (const it of p.items || []) counts[it.kind] = (counts[it.kind] || 0) + 1;
    const what = Object.entries(counts).map(([k, n]) => `${n} ${(kindLabel[k] || k).toLowerCase()}${n > 1 ? "s" : ""}`).join(", ");
    return h("button", { type: "button", class: "pick skill-row", onclick: () => showInstall(p, back) },
      h("span", { class: "room-glyph skill-glyph", "aria-hidden": "true" }, "⇩"),
      h("span", { class: "who" }, h("strong", {}, p.plugin, p.version ? h("span", { class: "subtle" }, " " + p.version) : null),
        h("small", {}, `${what} · from ${p.source.input || p.source.repo || p.source.url} @ ${shortSha(p.commit)}` + (p.shared ? " · for everyone" : " · only you"))));
  };
  // Uninstall one (its row's button) or several (tick them, Uninstall selected).
  const may = (p) => state.me.is_admin || (p.owner === state.me.id && !p.shared);
  const n = (k) => `${k} plugin${k === 1 ? "" : "s"}`;
  const uninstall = async (chosen) => {
    const failed = [];
    for (const p of chosen) {
      try { await rpc("pluginUninstall", { id: p.id }); } catch (err) { failed.push(`${p.plugin} (${err.message})`); }
    }
    await done(`Uninstalled ${n(chosen.length - failed.length)}.` + (failed.length ? ` Not uninstalled: ${failed.join(", ")}.` : ""));
  };
  return {
    el: pickList(list, { row, canPick: may, verb: "Uninstall", noun: n, run: uninstall }),
    count: list.length,
    canInstall: !!r.can_install,
  };
}

// ---------------------------------------------------------------- looking at a repository

export function browseDialog(back, prefill = "") {
  const src = h("input", { value: prefill, placeholder: "owner/repo, https://github.com/owner/repo, a GitLab or Gitea link, or https://…/skills.zip", spellcheck: "false", autocapitalize: "off", required: true });
  const status = h("p", { class: "subtle", role: "status" });
  // People's private installs have an allowance: show how much is used.
  const allowance = h("p", { class: "subtle", hidden: true });
  if (!state.me.is_admin) rpc("pluginInstalls").then((r) => {
    const a = r.allowance;
    if (!a?.limit) return;
    const mb = (n) => (n / 1048576).toFixed(1) + " MB";
    allowance.textContent = `Your installed skills use ${mb(a.used)} of your ${mb(a.limit)} allowance.`;
    allowance.hidden = false;
  }).catch(() => {});
  const look = async () => {
    if (!src.value.trim()) { src.focus(); return; }
    status.textContent = "Fetching the repository… (big ones take a little while)";
    try {
      const b = await rpc("pluginBrowse", { source: src.value.trim() });
      await catalogDialog(b, back);
    } catch (err) { status.textContent = err.message; }
  };
  src.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); look(); } });
  dialog({
    title: "Install from a repository",
    wide: true,
    body: h("div", { class: "stack" },
      h("p", {}, "Point at a repository of skills or Claude Code plugins (a ", h("code", {}, ".claude-plugin/marketplace.json"), ", a plugin, or folders with a ", h("code", {}, "SKILL.md"), ") on any HTTPS Git host, or at a .zip download. You choose what to install before anything is."),
      h("label", {}, "Repository or .zip link", src),
      h("p", { class: "subtle" }, state.me.is_admin
        ? "What you install is shared with everyone. Only install from sources you trust: skills steer what bots do. MCP servers are added switched off for you to check; programs (stdio servers) and hooks aren't installed."
        : "What you install is only for your bots; to share a skill, ask an admin as usual. Only install from sources you trust."),
      allowance, status),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => back() }, "Back"), h("span", { class: "spacer" }), action("Look", look, "btn btn-primary")],
  });
  src.focus();
}

function check(label, sub, value, checked = true, disabled = false) {
  const box = h("input", { type: "checkbox", value, checked: checked && !disabled, disabled });
  return { box, el: h("label", { class: "pick-check" }, box, h("span", {}, h("strong", {}, label), sub ? h("span", { class: "subtle" }, " " + sub) : null)) };
}

// catalogDialog: the repository's plugins on the left, one at a time on the
// right. Tick several on the left (or Select all) to install them together;
// or open one and choose what to install from it. Installing comes back
// here (the list is kept in the page), so more can be installed.
async function catalogDialog(b, back, { showing = "" } = {}) {
  // Which of these are installed already (from this source).
  const sameSource = (src) => (src.repo && src.repo === b.source.repo && src.host === b.source.host && (src.subdir || "") === (b.source.subdir || "")) ||
    (src.url && src.url === b.source.url);
  let installed = new Map();
  try {
    const r = await rpc("pluginInstalls");
    installed = new Map((r.installs || []).filter((x) => sameSource(x.source || {})).map((x) => [x.plugin, x]));
  } catch { /* shown without */ }
  const reopen = (opts) => catalogDialog(b, back, opts);
  const counts = (p) => [[p.skills.length, "skill"], [p.commands.length, "command"], [p.agents.length, "agent"], [p.mcp.length, "MCP server"]]
    .filter(([n]) => n).map(([n, w]) => `${n} ${w}${n > 1 ? "s" : ""}`).join(", ");
  const bodies = b.plugins.map((p) => pluginBody(b, p, { installed: installed.get(p.name), after: (inst) => showInstall(inst, () => reopen({ showing: "p" + b.plugins.indexOf(p) })) }));
  const multi = b.plugins.length > 1;
  const about = {
    id: "__about", label: "About this repository", summary: () => `${b.plugins.length} plugin${b.plugins.length === 1 ? "" : "s"}`,
    hint: `${b.label} @ ${shortSha(b.commit)}`,
    els: [b.description ? h("p", {}, b.description) : null,
      h("p", { class: "subtle" }, "Open a plugin on the left to see what's in it and choose what to install from it. " +
        "Or tick several (or Select all) and press Install selected plugins to install everything in them."),
      installed.size ? h("p", { class: "subtle" }, `${installed.size} of these ${installed.size === 1 ? "is" : "are"} installed already.`) : null,
      (b.notes || []).length ? h("details", {}, h("summary", {}, `${b.notes.length} note${b.notes.length === 1 ? "" : "s"} on reading it`), h("ul", {}, b.notes.map((n) => h("li", { class: "subtle" }, n)))) : null],
  };
  const installBtn = action("Install selected plugins", () => installMany(b, sections.selected().map((id) => Number(id.slice(1))), bodies, back, reopen), "btn btn-primary");
  installBtn.hidden = !multi;
  const syncBtn = (ids) => {
    installBtn.disabled = !ids.length;
    installBtn.textContent = ids.length ? `Install ${ids.length} selected plugin${ids.length === 1 ? "" : "s"}` : "Install selected plugins";
  };
  const sections = sectioned([
    ...(multi ? [about] : []),
    ...b.plugins.map((p, i) => ({ id: "p" + i, label: p.name,
      selectable: multi && !p.external && bodies[i].installable,
      summary: () => (installed.has(p.name) ? "installed · " : "") + (p.external ? "in another repository" : counts(p) || "nothing to install"),
      hint: [p.version, p.category].filter(Boolean).join(" · "), els: bodies[i].el })),
  ], { find: "Find a plugin or skill", onSelect: syncBtn });
  syncBtn([]);
  sections.show(showing || (multi ? "__about" : "p0"));
  dialog({
    title: b.name || b.label,
    sheet: true,
    compact: sections.count <= 1,
    body: sections.el,
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => browseDialog(back, b.source.input || b.label) }, "Back"), h("span", { class: "spacer" }),
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => back() }, "Done"), installBtn],
  });
}

// installMany installs everything chosen in each ticked plugin, one after
// another, then says how each went.
async function installMany(b, which, bodies, back, reopen) {
  if (!which.length) return;
  const results = [];
  const status = h("p", { role: "status" });
  dialog({ title: "Installing…", body: status, actions: [] });
  for (const [n, i] of which.entries()) {
    const p = b.plugins[i];
    status.textContent = `Installing ${p.name} (${n + 1} of ${which.length})…`;
    const choice = bodies[i].choice();
    if (!choice) { results.push({ p, error: "nothing chosen in it" }); continue; }
    try { results.push({ p, inst: await rpc("pluginInstall", choice) }); } catch (err) { results.push({ p, error: err.message }); }
  }
  const ok = results.filter((r) => r.inst);
  toast(`Installed ${ok.length} of ${results.length} plugin${results.length === 1 ? "" : "s"}.`);
  dialog({
    title: `Installed ${ok.length} of ${results.length}`,
    body: h("ul", { class: "stack-tight install-results" }, results.map((r) => h("li", {},
      h("strong", {}, (r.inst ? "✓ " : "✗ ") + r.p.name), " ",
      h("span", { class: "subtle" }, r.inst ? `${r.inst.items.length} installed` + ((r.inst.left || []).length ? ` · ${(r.inst.left || []).length} not (open it under Skills → Installed plugins to see why)` : "") : r.error)))),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => back() }, "Done"), h("span", { class: "spacer" }),
      h("button", { type: "button", class: "btn btn-primary", onclick: () => reopen({}) }, "Back to the list")],
  });
}

// pluginBody: what's in a plugin, to tick, and an Install button for it.
// choice() is what's ticked (null if nothing).
function pluginBody(b, p, { installed, after }) {
  if (p.external) return { el: h("p", { class: "subtle" }, `${p.description || ""} It lives in ${p.external}: install it from there.`), installable: false, choice: () => null };
  const groups = [];
  const all = [];
  const group = (title, hint, rows) => {
    if (!rows.length) return;
    all.push(...rows);
    groups.push(h("div", { class: "stack-tight" }, h("p", { class: "section-label" }, title), hint ? h("p", { class: "subtle" }, hint) : null, rows.map((r) => r.el)));
  };
  group("Skills", "", p.skills.map((s) => ({ kind: "skills", ...check("/" + s.name, `${s.description}${s.scripts?.length ? ` · scripts: ${s.scripts.join(", ")}` : ""}${s.skipped ? ` · ${s.skipped} files left out` : ""}`, s.path) })));
  group("Commands", "Each becomes a skill people run as /name.", p.commands.map((d) => ({ kind: "commands", ...check("/" + d.name, d.description, d.path) })));
  group("Agents", "Each becomes a bot template: Create a bot → Or start from a plugin agent. Its tool names are Claude Code's, shown for reference.", p.agents.map((d) => ({ kind: "agents", ...check(d.name, d.description + (d.tools ? ` · tools: ${d.tools}` : ""), d.path) })));
  group("MCP servers", "Added switched off, without secrets: an admin fills in keys and switches them on under Admin → MCP servers.",
    p.mcp.map((m) => ({ kind: "mcp", ...check(m.name, `${m.transport}${m.url ? " · " + m.url : ""}${m.command ? " · " + [m.command, ...(m.args || [])].join(" ") : ""}${m.why ? " · not added: " + m.why : ""}`, m.name, true, !m.can_add) })));
  const notes = [];
  if (p.hooks) notes.push("It has hooks: they're left out (they belong to Claude Code).");
  const status = h("p", { class: "subtle", role: "status" });
  const choice = () => {
    const pick = (k) => all.filter((r) => r.kind === k && r.box.checked).map((r) => r.box.value);
    const c = { browse: b.browse, plugin: p.name, skills: pick("skills"), commands: pick("commands"), agents: pick("agents"), mcp: pick("mcp") };
    return [c.skills, c.commands, c.agents, c.mcp].some((x) => x.length) ? c : null;
  };
  const install = installed ? action("See the installed copy", async () => after(installed), "btn btn-primary") : action("Install this plugin", async () => {
    const c = choice();
    if (!c) { status.textContent = "Choose something to install."; return; }
    status.textContent = "Installing…";
    const inst = await rpc("pluginInstall", c);
    toast(`Installed ${inst.items.length} from ${p.name}.`);
    after(inst);
  }, "btn btn-primary");
  const toggleAll = h("button", { type: "button", class: "link-btn", onclick: () => { const on = !all.every((r) => r.box.checked || r.box.disabled); for (const r of all) if (!r.box.disabled) r.box.checked = on; } }, "All / none");
  const el = h("div", { class: "stack plugin-body" },
    installed ? h("p", { class: "notice" }, `Installed already (at ${shortSha(installed.commit)}). To get the newest version, open the installed copy and check for updates.`) : null,
    p.description ? h("p", {}, p.description) : null,
    ...groups, notes.map((n) => h("p", { class: "subtle" }, n)),
    all.length ? h("div", { class: "row" }, install, toggleAll) : h("p", { class: "subtle" }, "Nothing in it can be installed here."), status);
  return { el, installable: !installed && all.some((r) => !r.box.disabled), choice };
}

// ---------------------------------------------------------------- an installed plugin

function showInstall(p, back) {
  const mine = p.owner === state.me.id;
  const can = mine && !p.shared || state.me.is_admin;
  const rows = (p.items || []).map((it) => h("li", {}, h("strong", {}, `${kindLabel[it.kind] || it.kind}: `),
    it.kind === "skill" || it.kind === "command" ? "/" + it.name : it.name, h("span", { class: "subtle" }, ` (${it.path})${it.note ? " · " + it.note : ""}`)));
  const acts = [h("button", { type: "button", class: "btn btn-quiet", onclick: () => back() }, "Back"), h("span", { class: "spacer" })];
  if (can) {
    const del = action("Uninstall", async () => {
      if (!confirmInline(del, "Confirm: remove all it added")) return;
      await rpc("pluginUninstall", { id: p.id });
      toast(`Uninstalled ${p.plugin}.`);
      back();
    }, "btn btn-quiet danger");
    acts.push(del, action("Check for updates", () => checkUpdate(p, back), "btn btn-primary"));
  }
  dialog({
    title: p.plugin,
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, `From ${p.source.input || p.source.url || p.source.repo} @ ${shortSha(p.commit)} · installed ${new Date(p.installed_at).toLocaleDateString()}` +
        (p.updated_at && p.updated_at !== p.installed_at ? ` · updated ${new Date(p.updated_at).toLocaleDateString()}` : "") + (p.shared ? " · for everyone" : " · only for your bots")),
      p.description ? h("p", {}, p.description) : null,
      h("p", { class: "section-label" }, "Installed"), h("ul", { class: "stack-tight" }, rows),
      (p.left || []).length ? h("details", {}, h("summary", {}, `Not installed (${p.left.length})`), h("ul", {}, p.left.map((x) => h("li", { class: "subtle" }, x)))) : null,
      h("p", { class: "subtle" }, "Changing an installed skill is fine, but an update replaces it with the repository's version.")),
    actions: acts,
  });
}

async function checkUpdate(p, back) {
  const up = await rpc("pluginCheckUpdate", { id: p.id });
  if (up.up_to_date) { toast(`${p.plugin} is up to date (${shortSha(up.newest)}).`); return; }
  const changes = up.changes || [];
  const adds = changes.filter((c) => c.change === "new").map((c) => ({ c, ...check(`${kindLabel[c.kind] || c.kind}: ${c.name}`, c.path, c.path, false) }));
  const other = changes.filter((c) => c.change !== "new");
  dialog({
    title: `Update ${p.plugin}?`,
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, `${shortSha(up.current)} → ${shortSha(up.newest)}`),
      other.length ? h("ul", { class: "stack-tight" }, other.map((c) => h("li", {}, h("strong", {}, c.change === "removed" ? "Removed: " : "Changed: "), `${kindLabel[c.kind] || c.kind} ${c.name}`, h("span", { class: "subtle" }, ` (${c.path})`))))
        : h("p", {}, "Nothing you installed changed."),
      adds.length ? h("div", { class: "stack-tight" }, h("p", { class: "section-label" }, "New in the repository (tick to add)"), adds.map((a) => a.el)) : null,
      h("p", { class: "subtle" }, "Changed items are replaced and removed ones are uninstalled.")),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showInstall(p, back) }, "Back"), h("span", { class: "spacer" }),
      action("Update", async () => {
        const inst = await rpc("pluginUpdate", { id: p.id, browse: up.browse, add: adds.filter((a) => a.box.checked).map((a) => a.c.path) });
        toast(`Updated ${p.plugin} to ${shortSha(inst.commit)}.`);
        showInstall(inst, back);
      }, "btn btn-primary")],
  });
}

// ---------------------------------------------------------------- bot templates

// templatePicker: "Start from a plugin agent" for the new-bot editor.
export function templatePicker({ f, prof }) {
  const sel = h("select", { "aria-label": "Plugin agent" }, h("option", { value: "" }, "Loading…"));
  const status = h("p", { class: "subtle", role: "status" });
  const box = h("div", { class: "stack-tight", hidden: true }, h("p", { class: "section-label" }, "Or start from a plugin agent"), sel, status);
  let list = [];
  rpc("botTemplates").then((r) => {
    list = r.templates || [];
    box.hidden = !list.length;
    sel.replaceChildren(h("option", { value: "" }, "Choose an agent…"), ...az(list.map((t, i) => [t, i]), ([t]) => `${t.display_name} (${t.plugin})`).map(([t, i]) => h("option", { value: String(i) }, `${t.display_name} (${t.plugin})`)));
  }).catch(() => {});
  sel.addEventListener("change", () => {
    const t = list[Number(sel.value)];
    if (!t) return;
    f.name.value = t.name;
    f.display.value = t.display_name;
    f.system.value = t.prompt;
    prof.set({ bio: (t.description || "").slice(0, 500) });
    status.textContent = `Filled in from ${t.path}.` + (t.tools_hint?.length ? ` It was written for Claude Code's tools (${t.tools_hint.join(", ")}): choose this bot's tools under Tools & web.` : "") +
      (t.model_hint ? ` It suggests the model "${t.model_hint}".` : "");
  });
  return box;
}

// ---------------------------------------------------------------- admin settings

export async function pluginSettings(back) {
  const r = await rpc("adminPluginConfig");
  const on = (v) => h("input", { type: "checkbox", checked: !!v });
  const f = {
    enabled: on(r.enabled), users: on(r.users), private: on(r.config.allow_private), scripts: on(r.scripts),
    image: h("input", { value: r.scripts_config.image || "", placeholder: "the code sessions' image", spellcheck: "false" }),
    memory: h("input", { type: "number", min: "64", max: "8192", value: r.scripts_config.memory_mb || 512 }),
    timeout: h("input", { type: "number", min: "1", max: "900", value: r.scripts_config.timeout_sec || 60 }),
    perBot: h("input", { type: "number", min: "1", max: "1000", value: r.limits.per_bot }),
    quota: h("input", { type: "number", min: "1", max: "10000", value: r.config.user_quota_mb || 100 }),
    shortlist: h("input", { type: "number", min: "3", max: "50", value: r.limits.shortlist }),
  };
  const row = (box, label, hint) => h("label", { class: "pick-check" }, box, h("span", {}, h("strong", {}, label), h("span", { class: "subtle" }, " " + hint)));
  const ed = editorDialog({
    title: "Skill settings",
    what: "settings",
    sections: [
      { id: "limits", label: "Skills per bot", summary: () => `up to ${f.perBot.value}`,
        els: [h("div", { class: "grid-2" },
          h("label", {}, "Skills a bot (or console chat) may have", f.perBot),
          h("label", {}, "Shortlist without embeddings", f.shortlist)),
        h("p", { class: "subtle" }, "With embeddings, a message is matched to skills by meaning, which stays quick with hundreds of skills. Without them, the bot's model is asked which skill fits, " +
          "choosing from the shortlist: the skills that share the most words with the message. A longer shortlist finds more but makes every reply's question bigger (small local models do best with 10–20).")] },
      { id: "plugins", label: "Plugins from repositories", summary: () => f.enabled.checked ? (f.users.checked ? "Everyone" : "Admins") : "Off",
        els: [row(f.enabled, "Install from repositories", "Admins can install skills, commands, agents and MCP servers from Git repositories and .zip links."),
      row(f.users, "Everyone may install, privately", "Off by default. People's installs only work on their own bots; sharing still goes through an admin."),
      row(f.private, "Allow repositories on the local network (admins' installs)", "Off: only internet addresses (a self-hosted Git server on your network needs this on). People's installs never reach the local network, and cloud metadata and link-local addresses are always refused."),
      h("label", {}, h("span", {}, "Each person's allowance ", h("span", { class: "sub" }, "MB of text their private installs may hold (admins' installs don't count)")), f.quota),
      h("p", { class: "subtle" }, r.stdio ? "This server allows MCP programs (-mcp-stdio): plugins' stdio servers are added switched off." : "Plugins' stdio MCP servers (programs) are listed but not added: this server runs without -mcp-stdio.")] },
      { id: "scripts", label: "Skill scripts", summary: () => f.scripts.checked ? "On" : "Off",
        els: [row(f.scripts, "Bots may run their skills' scripts", "Python and shell scripts that come with skills, in a throwaway container with no network (or in the chat's code session). Uses the Docker set up under Admin → Code sessions."),
          h("div", { class: "grid-2" }, h("label", {}, "Image (needs python3)", f.image), h("label", {}, "Memory (MB)", f.memory)),
          h("label", {}, "Time limit per run (seconds)", f.timeout)] },
    ],
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => back() }, "Back"), h("span", { class: "spacer" }),
      action("Save", async () => {
        await rpc("adminSavePluginConfig", {
          enabled: f.enabled.checked, users: f.users.checked, scripts: f.scripts.checked,
          config: { allow_private: f.private.checked, user_quota_mb: Number(f.quota.value) || 0 },
          scripts_config: { image: f.image.value.trim(), memory_mb: Number(f.memory.value) || 0, timeout_sec: Number(f.timeout.value) || 0 },
          limits: { per_bot: Number(f.perBot.value) || 0, shortlist: Number(f.shortlist.value) || 0 },
        });
        ed.dirty.clean();
        toast("Saved the skill settings.");
        back();
      }, "btn btn-primary")],
  });
}
