// Lounge — projects, artifacts, publishing and code sessions.

import { az,
  $, avatar, fail, fill, h, profileOf, refreshDirectory, rpc, start, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog, dialogError, editorDialog, menuButton
} from "./dialogs.js";
import { overlay } from "./library.js";
import {
  featureOn
} from "./media.js";
import {
  backendInfo
} from "./admin.js";
import {
  approvalSoon, approvalsEl, changesTab, modeControl, presetDialog, refreshApprovalBar
} from "./codework.js";
import {
  canLinkFolders, folderTab, onSessionChanged, pickFolder, sendFolder, watchFolder
} from "./folder.js";
import {
  templatePicker
} from "./plugins.js";


// ---------------------------------------------------------------- projects (files bots write)

export const fmtSize = (n) => n >= 1048576 ? `${(n / 1048576).toFixed(1)} MB` : n >= 1024 ? `${(n / 1024).toFixed(1)} KB` : `${n} B`;
export const projectInfo = new Map(); // "conv/msg" → { at, data } from rpc("project")
export const fileText = new Map();    // "conv/msg/path" → rpc("projectFile") result

export async function loadProject(convId, msgId, fresh = false) {
  const key = convId + "/" + msgId;
  const hit = projectInfo.get(key);
  if (hit && !fresh && Date.now() - hit.at < 30 * 60 * 1000) return hit.data;
  const data = await rpc("project", { conversation_id: convId, message_id: msgId });
  projectInfo.set(key, { at: Date.now(), data });
  return data;
}

export async function loadFile(convId, msgId, path) {
  const key = convId + "/" + msgId + "/" + path;
  if (!fileText.has(key)) fileText.set(key, await rpc("projectFile", { conversation_id: convId, message_id: msgId, path }));
  return fileText.get(key);
}

export function changeSummary(p) {
  const parts = [];
  const list = (verb, xs) => { if (xs?.length) parts.push(`${verb} ${xs.length > 3 ? xs.slice(0, 2).join(", ") + ` and ${xs.length - 2} more` : xs.join(", ")}`); };
  list("added", p.added); list("changed", p.changed); list("removed", p.removed);
  return parts.join(" · ");
}

export const isPage = (path) => /\.html?$/i.test(path);
export const projectDownload = (convId, msgId, what, path) => `/ui/projects/${encodeURIComponent(convId)}/${encodeURIComponent(msgId)}/${what}` + (path ? "?path=" + encodeURIComponent(path) : "");

export function previewURL(pv) {
  if (!pv) return null;
  if (pv.url) return pv.url;
  if (pv.port) return `${location.protocol}//${location.hostname}:${pv.port}${pv.path}`;
  return pv.path;
}

// projectCard goes under a message that made a version of a project.
export const ARTIFACT_EXT = /\.(html?|jsx|tsx|md|markdown|mmd|mermaid|svg)$/i;
export const ARTIFACT_KINDS = { page: "Web page", react: "App", markdown: "Document", mermaid: "Diagram", svg: "Picture" };

// projectCard goes under a message that made a version of a project. Its
// buttons open the version in the artifact panel beside the conversation.
export function projectCard(m) {
  const p = m.data.project;
  const convId = m.conversation_id;
  const viewable = p.files.some((f) => !f.binary && ARTIFACT_EXT.test(f.path));
  const card = h("div", { class: "proj", dataset: { msg: m.id, project: p.name } });
  card._open = (tab, path) => openArtifact(m, { tab: tab === "files" ? "code" : tab, path }).catch(fail);
  const btn = (label, fn, cls = "btn btn-quiet") => h("button", { type: "button", class: cls, onclick: fn }, label);
  card.append(
    h("div", { class: "proj-head" },
      h("span", { class: "proj-icon", "aria-hidden": "true" }, "{ }"),
      h("span", { class: "proj-title" },
        h("span", { class: "proj-name" }, h("strong", {}, p.name), h("span", { class: "badge" }, `version ${p.version}`)),
        h("small", {}, `${p.files.length} file${p.files.length === 1 ? "" : "s"}` + (changeSummary(p) ? " · " + changeSummary(p) : ""))),
      h("span", { class: "proj-actions" },
        viewable ? btn("Preview", () => card._open("preview")) : null,
        btn("Code", () => card._open("code")),
        h("a", { class: "btn btn-quiet", href: projectDownload(convId, m.id, "zip"), download: "" }, "Download .zip"))));
  if (state.art?.msgId === m.id) card.classList.add("showing");
  return card;
}

// ---------------------------------------------------------------- artifact panel

// state.art: the version open beside the conversation.
//   { convId, msgId, name, tab: "preview" | "code", view (the file previewed),
//     code: { path, diff } (the file read), follow (switch to new versions) }

export const artPref = (key, def) => { try { const v = localStorage.getItem("lounge.art." + key); return v == null ? def : v; } catch { return def; } };
export const setArtPref = (key, v) => { try { localStorage.setItem("lounge.art." + key, v); } catch { /* private mode */ } };

export async function openArtifact(m, { tab, path } = {}) {
  const p = m.data.project;
  const same = state.art && state.art.convId === m.conversation_id && state.art.name === p.name;
  state.art = {
    convId: m.conversation_id, msgId: m.id, name: p.name,
    tab: tab || (same ? state.art.tab : null), view: same ? state.art.view : null,
    code: { path: path || (same ? state.art.code.path : null), diff: false },
    follow: true,
  };
  const el = $("#artifact");
  el.hidden = false;
  $("#app").classList.add("art-open");
  markShowing();
  await renderArtifactPanel();
}

export function closeArtifact() {
  if (!state.art && $("#artifact").hidden) return;
  state.art = null;
  const el = $("#artifact");
  el.hidden = true;
  el.replaceChildren();
  $("#app").classList.remove("art-open");
  markShowing();
}

// markShowing highlights the card of the version in the panel.
export function markShowing() {
  for (const c of document.querySelectorAll(".proj.showing")) c.classList.remove("showing");
  if (state.art) document.querySelector(`.proj[data-msg="${CSS.escape(state.art.msgId)}"]`)?.classList.add("showing");
}

// artifactURL: the preview address for one of the version's artifacts.
export function artifactURL(info, path) {
  const base = previewURL(info.preview);
  const views = info.artifacts || [];
  if (!path || path === views[0]?.path) return base;
  const v = views.find((x) => x.path === path);
  const enc = path.split("/").map(encodeURIComponent).join("/");
  return v?.kind === "page" ? base + enc : base + "_lounge/view/" + enc;
}

export async function renderArtifactPanel({ fresh = false } = {}) {
  const a = state.art;
  if (!a) return;
  if (a.mode === "code") return renderCodePanel();
  const el = $("#artifact");
  let info;
  try {
    info = await loadProject(a.convId, a.msgId, fresh || a.tab === "preview");
  } catch (err) {
    if (state.art !== a) return;
    el.replaceChildren(artifactHead(a, null), h("p", { class: "warn art-msg" }, err.message));
    return;
  }
  if (state.art !== a) return;
  const views = info.artifacts || [];
  if (!a.tab || (a.tab === "preview" && !views.length)) a.tab = views.length ? "preview" : "code";
  if (!a.view || !views.some((v) => v.path === a.view)) a.view = views[0]?.path || null;

  const tabs = h("div", { class: "seg art-tabs", role: "tablist", "aria-label": "Show" },
    [["preview", "Preview"], ["code", "Code"]].map(([t, label]) => h("button", {
      type: "button", role: "tab", class: "seg-btn" + (a.tab === t ? " on" : ""), "aria-selected": String(a.tab === t),
      disabled: t === "preview" && !views.length, title: t === "preview" && !views.length ? "Nothing here to preview: no page, app, document, diagram or picture" : "",
      onclick: () => { a.tab = t; renderArtifactPanel().catch(fail); },
    }, label)));
  const bar = h("div", { class: "art-bar" }, tabs);
  const body = h("div", { class: "art-body proj" });

  if (a.tab === "preview") {
    if (views.length > 1) {
      const pick = h("select", { "aria-label": "Which to preview" }, az(views, (v) => v.path).map((v) => h("option", { value: v.path, selected: v.path === a.view },
        `${v.path} · ${ARTIFACT_KINDS[v.kind] || v.kind}`)));
      pick.addEventListener("change", () => { a.view = pick.value; renderArtifactPanel().catch(fail); });
      bar.append(pick);
    }
    const url = artifactURL(info, a.view);
    const frame = h("iframe", { class: "art-frame", src: url, title: `Preview of ${a.view || info.project.name}`,
      sandbox: "allow-scripts allow-forms allow-popups allow-modals allow-downloads", referrerpolicy: "no-referrer" });
    const sizes = [["", "Full"], ["768px", "Tablet"], ["390px", "Phone"]];
    const size = artPref("size", "");
    frame.style.maxWidth = size;
    const sizeSel = h("div", { class: "seg art-sizes", "aria-label": "Width" }, sizes.map(([w, label]) => h("button", {
      type: "button", class: "seg-btn" + (w === size ? " on" : ""), title: label + " width",
      onclick: (e) => { frame.style.maxWidth = w; setArtPref("size", w); sizeSel.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.currentTarget)); },
    }, label)));
    bar.append(h("span", { class: "spacer" }), sizeSel,
      h("button", { type: "button", class: "btn btn-quiet btn-icon", title: "Reload (a fresh link)", "aria-label": "Reload the preview",
        onclick: () => renderArtifactPanel({ fresh: true }).catch(fail) }, "↻"),
      h("a", { class: "btn btn-quiet btn-icon", href: url, target: "_blank", rel: "noopener noreferrer", title: "Open in a new tab", "aria-label": "Open in a new tab" }, "↗"));
    body.classList.add("art-preview");
    body.append(h("div", { class: "art-stage" }, frame));
  } else {
    a.code.msgId = a.msgId;
    a.code.tab = "files";
    a.code.bare = true;
    await renderProjectPanel(body, a.convId, a.msgId, a.code).catch((err) => body.replaceChildren(h("p", { class: "warn" }, err.message)));
    if (state.art !== a) return;
  }
  el.replaceChildren(artifactHead(a, info), bar, body, artifactFoot(info));
}

export function artifactHead(a, info) {
  const p = info?.project;
  const hist = info?.history || [];
  const latest = hist.at(-1);
  const kind = info?.artifacts?.find((v) => v.path === a.view)?.kind;
  const versions = hist.length > 1 ? h("select", { class: "art-versions", "aria-label": "Version" }, hist.map((v) => h("option", { value: v.message_id, selected: v.message_id === a.msgId },
    `Version ${v.version}${v === latest ? " (latest)" : ""} · ${v.author}`))) : null;
  versions?.addEventListener("change", () => {
    a.msgId = versions.value;
    a.follow = versions.value === latest.message_id; // looking at an old version: stay there
    a.code.diff = false;
    markShowing();
    renderArtifactPanel().catch(fail);
  });
  const files = featureOn("files");
  return h("header", { class: "art-head" },
    h("span", { class: "proj-icon", "aria-hidden": "true" }, "{ }"),
    h("div", { class: "art-ident" },
      h("h2", { class: "art-title", title: p?.name || a.name }, p?.name || a.name),
      versions || h("small", { class: "subtle" }, p ? `${kind ? ARTIFACT_KINDS[kind] + " · " : ""}version ${p.version}` : "")),
    h("div", { class: "art-actions" },
      p && files ? h("button", { type: "button", class: "btn btn-primary art-publish", onclick: () => publishDialog(info).catch(fail) }, "Publish") : null,
      p ? h("a", { class: "btn btn-quiet", href: projectDownload(a.convId, a.msgId, "zip"), download: "", title: "Download every file as a .zip" }, ".zip") : null,
      h("button", { type: "button", class: "icon-btn", "aria-label": "Close the panel", title: "Close (Esc)", onclick: closeArtifact }, "×")),
    h("div", { class: "art-resize", role: "separator", "aria-orientation": "vertical", "aria-label": "Resize the panel", tabindex: "0" }));
}

export function artifactFoot(info) {
  const auto = h("input", { type: "checkbox", checked: artPref("auto", "1") === "1",
    onchange: (e) => setArtPref("auto", e.target.checked ? "1" : "0") });
  return h("footer", { class: "art-foot subtle" },
    h("span", {}, info.preview?.separate ? "Runs in a sandbox on its own address, apart from your account." : "Runs in a sandbox, apart from your account."),
    h("label", { class: "pick-check" }, auto, h("span", {}, "Open new ones by themselves")));
}

// onProjectMessage: a version arrived live. The panel follows its project;
// a bot's new artifact opens by itself on wide screens (if wanted).
export function onProjectMessage(m) {
  const a = state.art;
  const p = m.data.project;
  if (a && a.convId === m.conversation_id && a.name === p.name) {
    if (a.follow) { a.msgId = m.id; markShowing(); }
    renderArtifactPanel({ fresh: true }).catch(() => {});
    return;
  }
  const viewable = p.files.some((f) => !f.binary && ARTIFACT_EXT.test(f.path));
  if (viewable && m.author_kind === "bot" && !a && innerWidth >= 1100 && artPref("auto", "1") === "1") openArtifact(m).catch(() => {});
}

// Dragging the panel's edge resizes it (remembered).
export function wireArtifactResize() {
  const app = $("#app");
  const apply = (w) => app.style.setProperty("--art-w", Math.round(w) + "px");
  const saved = Number(artPref("width", 0));
  if (saved) apply(saved);
  const clampW = (w) => Math.max(340, Math.min(w, innerWidth - 420));
  $("#artifact").addEventListener("pointerdown", (e) => {
    const handle = e.target.closest(".art-resize");
    if (!handle) return;
    e.preventDefault();
    handle.setPointerCapture(e.pointerId);
    app.classList.add("art-dragging");
    const move = (ev) => apply(clampW(innerWidth - ev.clientX));
    const up = () => {
      handle.removeEventListener("pointermove", move);
      app.classList.remove("art-dragging");
      setArtPref("width", parseInt(getComputedStyle(app).getPropertyValue("--art-w")) || "");
    };
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", up, { once: true });
    handle.addEventListener("pointercancel", up, { once: true });
  });
  $("#artifact").addEventListener("keydown", (e) => {
    if (e.target.closest(".art-resize") && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
      e.preventDefault();
      const cur = $("#artifact").getBoundingClientRect().width;
      const w = clampW(cur + (e.key === "ArrowLeft" ? 40 : -40));
      apply(w);
      setArtPref("width", w);
    }
    if (e.key === "Escape" && !$("#dialog").open) closeArtifact();
  });
}

// ---------------------------------------------------------------- publishing

export const shareURL = (pub) => location.origin + pub.url;

export async function copyText(text, what) {
  try { await navigator.clipboard.writeText(text); toast(`Copied ${what}`); } catch { toast("Couldn't copy (the browser said no).", true); }
}

export async function publishDialog(info) {
  const a = state.art;
  if (!a) return;
  const p = info.project;
  const views = info.artifacts || [];
  const path = !a.view || a.view === views[0]?.path ? "" : a.view; // "" = the project's main artifact
  const res = await rpc("listPublished", { conversation_id: a.convId });
  const existing = (res.published || []).find((x) => x.mine && x.project === p.name && (x.path || "") === path);
  const publicOK = res.public_links !== false;
  const title = h("input", { value: existing?.title || p.name, maxlength: "120" });
  const vis = (v, label, sub, disabled) => h("label", { class: "pick-check" },
    h("input", { type: "radio", name: "pubvis", value: v, disabled, checked: (existing?.visibility || "users") === v }),
    h("span", {}, label, " ", h("span", { class: "subtle" }, sub)));
  const linkBox = existing ? h("div", { class: "pub-link" },
    h("input", { value: shareURL(existing), readonly: true, "aria-label": "Link", onfocus: (e) => e.target.select() }),
    h("button", { type: "button", class: "btn", onclick: () => copyText(shareURL(existing), "the link") }, "Copy"),
    h("a", { class: "btn btn-quiet", href: existing.url, target: "_blank", rel: "noopener" }, "Open ↗")) : null;
  const shows = existing ? (existing.message_id === a.msgId
    ? `The link shows version ${existing.version}, the one you're looking at.`
    : `The link shows version ${existing.version}. Saving points it at version ${p.version}, the one you're looking at.`) : "";
  const body = h("div", { class: "stack" },
    existing ? h("p", {}, existing.gone ? "This link no longer works: what it showed was deleted." : shows) : h("p", {},
      `Publishes version ${p.version}${path ? ` of ${path}` : ""} to a lasting link. Later versions don't change it until you publish again (it keeps the same link).`),
    linkBox,
    h("label", {}, "Title", title),
    h("fieldset", { class: "stack-tight" }, h("legend", {}, "Who can open it"),
      vis("users", "People signed in to this Lounge", "they sign in first; they don't need to be in this conversation"),
      vis("public", "Anyone with the link", publicOK ? "no account needed: share it only with people who should see it" : "turned off by an admin on this server", !publicOK)),
    h("p", { class: "subtle" }, "It runs sandboxed, apart from everyone's accounts. You (or an admin) can take it down any time."));
  const read = () => ({ visibility: $("#dialog input[name=pubvis]:checked")?.value || "users", title: title.value.trim() });
  const acts = [];
  if (existing) acts.push(action("Take down", async () => {
    if (!confirmInline(acts[0], "Click again: the link stops working for everyone")) return;
    await rpc("unpublish", { id: existing.id });
    toast("Taken down");
    closeDialog();
  }, "btn btn-danger-quiet"));
  acts.push(h("button", { type: "button", class: "btn btn-quiet", onclick: () => publishedDialog(false).catch(fail) }, "All my links"),
    h("span", { class: "spacer" }),
    action(existing ? "Save" : "Publish", async () => {
      const pub = await rpc("publishArtifact", { conversation_id: a.convId, message_id: a.msgId, path, ...read() });
      await copyText(shareURL(pub), "the link");
      toast(existing ? "Saved; link copied" : "Published; link copied");
      await publishDialog(info);
    }, "btn btn-primary"));
  dialog({ form: true, title: existing ? "Published" : "Publish", body, actions: acts });
}

// publishedDialog lists my published links, or everyone's for an admin.
// ---------------------------------------------------------------- Lounge Code

// The Code panel uses the artifact panel's place beside the conversation:
// state.art = { mode: "code", convId, tab: "page" | "terminal" | "files", last, file }.
// state.codeOn: conversation id -> has a running session (header dot).

export async function openCode(convId, tab) {
  state.art = { mode: "code", convId, tab: tab || null, last: 0, events: [], file: null };
  $("#artifact").hidden = false;
  $("#app").classList.add("art-open");
  markShowing();
  await renderCodePanel();
  watchFolder(convId).catch(() => {});
}

export const CODE_STATUS = { starting: "Starting…", running: "Running", stopped: "Paused", failed: "Couldn't start" };

// imageLabel: an image's name as admins listed it ("Python 3.12 (python:3.12)").
function imageLabel(images, image) {
  const im = (images || []).find((x) => x.image === image);
  return im && im.name !== im.image ? `${im.name} (${im.image})` : image;
}

// changeImageDialog: make the session's container again on another image;
// /workspace stays, anything installed elsewhere goes.
function changeImageDialog(a, cs, images) {
  const { root, body, foot } = overlay("Change the session's image?", "code-image");
  const others = images.filter((x) => x.image !== cs.image);
  const pick = h("select", { "aria-label": "New image" }, others.map((x) => h("option", { value: x.image }, imageLabel(images, x.image))));
  const status = h("p", { class: "subtle", role: "status" });
  body.append(
    h("p", {}, "Now: ", h("strong", {}, imageLabel(images, cs.image)), "."),
    h("label", {}, "Change to", pick),
    h("p", {}, "The container is made again on the new image. It keeps:"),
    h("ul", { class: "bullets" },
      h("li", {}, "every file in ", h("code", {}, "/workspace"), ", with Git history and uncommitted work"),
      h("li", {}, "the session page, its log, and the Changes tab with undo")),
    h("p", { class: "warn-note" }, "Anything installed or saved outside /workspace (system packages, tools in the home folder, files in /tmp) is gone. A command that's running finishes first."),
    status);
  const go = h("button", { type: "button", class: "btn btn-primary" }, "Change image");
  go.addEventListener("click", async () => {
    go.disabled = true;
    status.textContent = "Changing…";
    try {
      await rpc("codeChangeImage", { conversation_id: a.convId, image: pick.value });
      root.close();
      toast("Changing the image; the session page shows how it goes");
      a.tab = "page";
      await renderCodePanel();
    } catch (err) { go.disabled = false; status.textContent = err.message; }
  });
  const cancel = h("button", { type: "button", class: "btn btn-quiet" }, "Cancel");
  cancel.addEventListener("click", () => root.close());
  foot.append(h("span", { class: "spacer" }), cancel, go);
  pick.focus();
}

// confirmCodeDelete: deleting a session can't be undone, so a window says
// what goes, and offers the workspace's download first.
function confirmCodeDelete(a, cs, tarURL) {
  const { root, body, foot } = overlay("Delete this Code session?", "code-delete");
  const changes = !!(a.diff && a.diff.trim());
  body.append(
    h("p", {}, "This can't be undone. It deletes:"),
    h("ul", { class: "bullets" },
      h("li", {}, "the container, and anything running in it"),
      h("li", {}, "the workspace: every file in it"),
      changes ? h("li", {}, h("strong", {}, "changes that aren't published yet")) : null),
    h("p", { class: "subtle" }, "The conversation and its messages stay. To keep the files, download the workspace first."));
  const del = h("button", { type: "button", class: "btn btn-danger" }, "Delete session");
  del.addEventListener("click", async () => {
    del.disabled = true;
    try {
      await rpc("codeDelete", { conversation_id: a.convId });
      root.close();
      toast("Code session deleted");
      state.codeOn[a.convId] = false;
      await renderCodePanel();
    } catch (err) { del.disabled = false; fail(err); }
  });
  const cancel = h("button", { type: "button", class: "btn btn-quiet" }, "Cancel");
  cancel.addEventListener("click", () => root.close());
  foot.append(h("a", { class: "btn btn-quiet", href: tarURL, download: "" }, "Download workspace (.tar)"), h("span", { class: "spacer" }), cancel, del);
  cancel.focus(); // the safe choice has the focus
}

export async function renderCodePanel() {
  const a = state.art;
  if (!a || a.mode !== "code") return;
  const el = $("#artifact");
  const st = await rpc("codeStatus", { conversation_id: a.convId });
  if (state.art !== a) return;
  a.status = st;
  const cs = st.session;
  state.codeOn[a.convId] = !!cs && cs.status !== "failed";
  $("#btn-code").classList.toggle("on", state.codeOn[a.convId]);
  const close = h("button", { type: "button", class: "icon-btn", "aria-label": "Close the panel", title: "Close (Esc)", onclick: closeArtifact }, "×");
  const headOf = (sub, actions = []) => h("header", { class: "art-head" },
    h("span", { class: "proj-icon code-icon", "aria-hidden": "true" }, "</>"),
    h("div", { class: "art-ident" }, h("h2", { class: "art-title" }, cs?.report?.title || "Code session"), sub),
    h("div", { class: "art-actions" }, ...actions, close),
    h("div", { class: "art-resize", role: "separator", "aria-orientation": "vertical", "aria-label": "Resize the panel", tabindex: "0" }));
  if (!st.enabled) {
    el.replaceChildren(headOf(null), h("p", { class: "art-msg subtle" }, "Code sessions are turned off on this server."));
    return;
  }
  if (!cs) {
    el.replaceChildren(headOf(h("small", { class: "subtle" }, "No session yet")), codeStartForm(a, st));
    return;
  }
  a.events = st.events || [];
  a.last = st.last || 0;
  a.diff = st.diff || "";
  if (!a.tab) a.tab = "page";
  const pill = h("span", { class: "code-pill code-" + cs.status }, CODE_STATUS[cs.status] || cs.status);
  const acts = [];
  acts.push(h("button", { type: "button", class: "btn btn-primary art-publish", onclick: () => publishCodeDialog(a.convId, cs).catch(fail) }, "Publish"));
  // The rest in a ⋯ menu, so the header fits any width.
  const tarURL = `/ui/code/${encodeURIComponent(a.convId)}/workspace.tar`;
  const run = (fn) => () => fn().catch(fail);
  acts.push(menuButton({ ariaLabel: "More for this session", items: [
    { label: "Download the workspace (.tar)", href: tarURL, download: "" },
    cs.can_manage && cs.status === "running" ? { label: "Pause", onSelect: run(async () => { await rpc("codeStop", { conversation_id: a.convId }); await renderCodePanel(); }) } : null,
    cs.status === "running" ? { label: "Upload a .zip…", onSelect: run(async () => {
      const zip = await pickZip();
      if (!zip) return;
      toast(`Unpacking ${zip.name}…`);
      const r = await uploadZip(a.convId, zip, false);
      toast(zipSummary(zip.name, r));
      await renderCodePanel();
    }) } : null,
    cs.status === "stopped" ? { label: "Resume", onSelect: run(async () => { await rpc("codeResume", { conversation_id: a.convId }); await renderCodePanel(); }) } : null,
    cs.can_manage && (cs.status === "running" || cs.status === "stopped") && (st.images || []).some((x) => x.image !== cs.image)
      ? { label: "Change image…", onSelect: () => changeImageDialog(a, cs, st.images) } : null,
    cs.can_manage ? { label: "Delete the session…", danger: true, onSelect: () => confirmCodeDelete(a, cs, tarURL) } : null,
  ] }));
  const sub = h("small", { class: "subtle code-sub" }, pill, " ", cs.source.kind === "git" ? cs.source.url.replace(/^https?:\/\//, "") + (cs.source.branch ? " @ " + cs.source.branch : "") : cs.source.kind === "project" ? "from " + (cs.source.project || "files") : cs.source.kind === "local" ? "from your folder " + (cs.source.project || "") : cs.source.kind === "zip" ? "from " + (cs.source.project || "a .zip") : "empty workspace");
  const tabs = h("div", { class: "seg art-tabs", role: "tablist" }, [["page", "Session page"], ["terminal", "Terminal"], ["files", "Files"], ["changes", "Changes"], ["folder", "Your folder"]].map(([t, label]) =>
    h("button", { type: "button", role: "tab", class: "seg-btn" + (a.tab === t ? " on" : ""), "aria-selected": String(a.tab === t),
      onclick: () => { a.tab = t; renderCodePanel().catch(fail); } }, label)));
  const bar = h("div", { class: "art-bar" }, tabs, h("span", { class: "spacer" }),
    h("label", { class: "code-mode-wrap" }, h("span", { class: "subtle" }, "Bots: "), modeControl(a.convId, cs)),
    h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Ask a bot to review the code (it changes nothing)", onclick: () => presetDialog("review", a.convId) }, "Review…"),
    h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Ask a bot to plan a change across the code, then carry it out in one undoable step", onclick: () => presetDialog("refactor", a.convId) }, "Refactor…"),
    state.current?.kind === "console" && state.current.id === a.convId ? restoreButton(a.convId) : null);
  const waiting = approvalsEl(a.convId, st.approvals, cs);
  const body = h("div", { class: "art-body proj code-body" });
  if (a.tab === "page") {
    const url = previewURL(st.page);
    bar.append(h("span", { class: "spacer" }), h("a", { class: "btn btn-quiet btn-icon", href: url, target: "_blank", rel: "noopener noreferrer", title: "Open in a new tab", "aria-label": "Open the session page in a new tab" }, "↗"));
    body.classList.add("art-preview");
    body.append(h("div", { class: "art-stage" }, h("iframe", { class: "art-frame", src: url, title: "Live session page",
      sandbox: "allow-scripts allow-popups", referrerpolicy: "no-referrer" })));
  } else if (a.tab === "terminal") {
    body.append(codeTerminal(a, cs));
  } else if (a.tab === "changes") {
    body.append(await changesTab(a));
    if (state.art !== a) return;
  } else if (a.tab === "folder") {
    body.append(await folderTab(a));
    if (state.art !== a) return;
  } else {
    body.append(await codeFiles(a));
    if (state.art !== a) return;
  }
  const foot = h("footer", { class: "art-foot subtle" },
    h("span", {}, `${imageLabel(st.images, cs.image)} · ${cs.network === "none" ? "no network" : "network: " + cs.network} · commands up to ${cs.command_seconds}s · pauses after ${cs.idle_minutes} min unused`),
    h("span", {}, "started by " + (cs.started_by || "?")));
  el.replaceChildren(headOf(sub, acts), bar, waiting || "", body, foot);
  refreshApprovalBar(a.convId).catch(() => {}); // (the panel shows them now)
  if (a.tab === "terminal") body.querySelector(".code-log")?.scrollTo(0, 1e9);
}

// A Code chat remembers the files its model made (chat/console_files.go):
// they can be put back after the workspace was started again or files deleted.
function restoreButton(convId) {
  const b = h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "Write the files this chat's model made back into the workspace (the missing or changed ones)" }, "Put back files");
  b.addEventListener("click", async () => {
    b.disabled = true;
    try { await restoreFiles(convId); await renderCodePanel(); } catch (err) { fail(err); } finally { b.disabled = false; }
  });
  return b;
}

async function restoreFiles(convId) {
  const r = await rpc("codeRestoreFiles", { conversation_id: convId });
  const n = r.written?.length || 0;
  toast(n ? `Put back ${n} file${n === 1 ? "" : "s"}${r.same ? ` (${r.same} already there)` : ""}` : `All ${r.same} files are already there`);
  return r;
}

async function waitRunning(convId, status) {
  for (let i = 0; ; i++) { // the container starts in the background
    const st = await rpc("codeStatus", { conversation_id: convId });
    if (st.session?.status === "running") return;
    if (st.session?.status === "failed" || i > 120) throw new Error(st.session?.error || "The session didn't start.");
    status.textContent = "Starting the container…";
    await new Promise((r) => setTimeout(r, 1000));
  }
}

export function codeStartForm(a, st) {
  if (!st.member) return h("p", { class: "art-msg subtle" }, "Join this conversation to use its code session.");
  if (!st.can_start) return h("div", { class: "art-msg stack" },
    h("p", {}, "This conversation has no code session."),
    h("p", { class: "subtle" }, "Admins decide who can start one. Once someone has, everyone here can use it and ask bots with the Code skill to work in it."));
  const projCard = [...document.querySelectorAll("#messages .proj[data-msg]")].at(-1);
  const inConsole = state.current?.kind === "console" && state.current.id === a.convId;
  const kind = (v, label, sub) => h("label", { class: "pick-check" }, h("input", { type: "radio", name: "codesrc", value: v, checked: v === (inConsole ? "empty" : "git") }),
    h("span", {}, label, sub ? h("span", { class: "subtle" }, " " + sub) : null));
  const url = h("input", { type: "url", placeholder: "https://github.com/org/repo.git", spellcheck: "false", autocomplete: "off" });
  const branch = h("input", { placeholder: "main (optional)", spellcheck: "false", autocomplete: "off" });
  const token = h("input", { type: "password", placeholder: "only for private repositories", autocomplete: "new-password" });
  const gitBox = h("div", { class: "stack-tight code-git" },
    h("label", {}, "Repository address", url),
    h("div", { class: "grid-2" }, h("label", {}, "Branch", branch), h("label", {}, "Access token", token)),
    h("p", { class: "subtle" }, "The token is used once, to clone, and never saved or shown to bots. Use a read-only one (GitHub: a fine-grained token with Contents: read)."));
  const sync = () => { gitBox.hidden = $("#artifact input[name=codesrc]:checked")?.value !== "git"; };
  const status = h("p", { class: "subtle", role: "status" });
  // A console chat that already made files: put them in the new workspace.
  const putBack = h("input", { type: "checkbox", checked: true });
  const putBackText = h("span", {});
  const putBackRow = h("label", { class: "pick-check", hidden: true }, putBack, putBackText);
  if (inConsole) {
    rpc("codeChatFiles", { conversation_id: a.convId }).then((r) => {
      const n = r.files?.length || 0;
      if (!n) return;
      putBackText.replaceChildren("Put back the ", h("strong", {}, `${n} file${n === 1 ? "" : "s"}`), " this chat's model made ",
        h("span", { class: "subtle" }, "(" + r.files.slice(0, 4).map((f) => f.path).join(", ") + (n > 4 ? ", …" : "") + ")"));
      putBackRow.hidden = false;
    }).catch(() => {});
  }
  // Images the admins offer this person: a choice when there's more than one.
  const images = st.images || [];
  const imagePick = h("select", {}, images.map((x) => h("option", { value: x.image, selected: x.image === st.image }, imageLabel(images, x.image))));
  const imageRow = images.length > 1
    ? h("label", {}, h("span", {}, "Image ", h("span", { class: "sub" }, "the tools and languages in the container; it can be changed later")), imagePick)
    : null;
  const start = h("button", { type: "button", class: "btn btn-primary" }, inConsole ? "Start the workspace" : "Start code session");
  start.onclick = async () => {
    const k = $("#artifact input[name=codesrc]:checked").value;
    let picked = null, zip = null;
    if (k === "local") {
      try { picked = await pickFolder(); } catch (err) { if (err.name !== "AbortError") status.textContent = err.message; return; }
    }
    if (k === "zip") {
      zip = await pickZip();
      if (!zip) return;
    }
    const source = k === "git" ? { kind: "git", url: url.value.trim(), branch: branch.value.trim() } : k === "project" ? { kind: "project", message_id: projCard?.dataset.msg }
      : k === "local" ? { kind: "local", project: picked.name } : k === "zip" ? { kind: "zip", project: zip.name } : { kind: "empty" };
    start.disabled = true;
    status.textContent = "Starting…";
    try {
      await rpc("startCode", { conversation_id: a.convId, source, token: k === "git" ? token.value : "", image: imageRow ? imagePick.value : "" });
      token.value = "";
      if (putBack.checked && !putBackRow.hidden) {
        await waitRunning(a.convId, status);
        status.textContent = "Putting back the chat's files…";
        await restoreFiles(a.convId);
      }
      if (zip) {
        await waitRunning(a.convId, status);
        status.textContent = `Unpacking ${zip.name}…`;
        const r = await uploadZip(a.convId, zip, true);
        toast(zipSummary(zip.name, r));
      }
      if (picked) {
        await waitRunning(a.convId, status);
        const r = await sendFolder(a.convId, picked, (t) => { status.textContent = t; });
        toast(`Sent ${r.files.toLocaleString()} files from ${picked.name}${r.skipped.length ? ` (left out ${r.skipped.length} over 50 MB)` : ""}`);
        watchFolder(a.convId).catch(() => {});
      }
      a.tab = picked ? "folder" : "terminal";
      await renderCodePanel();
    } catch (err) {
      status.textContent = err.message;
      start.disabled = false;
    }
  };
  const form = h("div", { class: "art-msg stack code-start" },
    h("p", {}, "A code session is a private Linux container for this conversation, with a workspace at ", h("code", {}, "/workspace"),
      ". You and bots with the Code skill can run commands there; a live session page shows everything that happens."),
    h("fieldset", { class: "stack-tight" }, h("legend", {}, "Start from"),
      kind("git", "A Git repository"),
      projCard ? kind("project", "This conversation's files", `(${projCard.dataset.project})`) : null,
      canLinkFolders() ? kind("local", "A folder on this computer", "(you pick it next; changes can be written back to it)") : null,
      kind("zip", "A .zip file", "(you pick it next; up to 300 MB)"),
      kind("empty", "An empty workspace")),
    gitBox, putBackRow, imageRow,
    imageRow ? (st.network === "none" ? h("p", { class: "subtle" }, "Commands have no network (cloning has its own step).") : null)
      : h("p", { class: "subtle" }, `Runs in ${imageLabel(images, st.image)}${st.network === "none" ? ", with no network (cloning has its own step)" : ""}.`),
    h("div", { class: "row" }, start), status);
  form.addEventListener("change", sync);
  queueMicrotask(sync);
  return form;
}

// A project as a .zip (chat/code_zip.go): picked here, unpacked on the server.
function pickZip() {
  return new Promise((done) => {
    const input = h("input", { type: "file", accept: ".zip,application/zip,application/x-zip-compressed", hidden: true });
    input.addEventListener("change", () => { const f = input.files[0]; input.remove(); done(f || null); });
    input.addEventListener("cancel", () => { input.remove(); done(null); });
    document.body.append(input);
    input.click();
  }).then((f) => {
    if (f && f.size > 300 * 1024 * 1024) { toast("That .zip is too big (up to 300 MB)."); return null; }
    return f;
  });
}

async function uploadZip(convId, file, first) {
  const r = await fetch(`/ui/code/${encodeURIComponent(convId)}/upload-zip?name=${encodeURIComponent(file.name)}${first ? "&first=1" : ""}`,
    { method: "POST", headers: { "X-Lounge": "1", "Content-Type": "application/zip" }, body: file });
  const d = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(d.error || "Couldn't send the .zip.");
  return d;
}

function zipSummary(name, r) {
  const n = r.files || 0;
  if (r.skipped) return n === 1 ? `Unpacked 1 file from ${name} (left out ${r.skipped}).` : `Unpacked ${n.toLocaleString()} files from ${name} (left out ${r.skipped}).`;
  return n === 1 ? `Unpacked 1 file from ${name}.` : `Unpacked ${n.toLocaleString()} files from ${name}.`;
}

export function codeEventEl(e) {
  const who = e.by ? (e.by_bot ? "🤖 " : "") + e.by : "";
  const time = h("span", { class: "subtle code-time" }, new Date(e.at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }));
  if (e.kind === "command") {
    const ok = e.exit === 0;
    const out = (e.output || "").replace(/\s+$/, "");
    return h("div", { class: "code-ev" },
      h("div", { class: "code-line" }, time, h("span", { class: "code-who" }, who),
        h("span", { class: "code-badge " + (e.timed_out ? "bad" : ok ? "ok" : "bad") }, e.timed_out ? "time limit" : ok ? "✓" : `exit ${e.exit}`),
        h("span", { class: "subtle code-dur" }, (e.duration_ms / 1000).toFixed(1) + "s")),
      h("pre", { class: "code-cmd" }, "$ " + e.command),
      out ? h("pre", { class: "code-out" }, out + (e.truncated ? "\n[trimmed]" : "")) : null);
  }
  const change = { write: "wrote", edit: "edited", delete: "deleted" }[e.kind];
  const text = change ? `${change} ${e.path}${e.diff ? " (" + e.diff + ")" : e.bytes ? ` (${e.bytes} bytes)` : ""}` : e.kind === "report" ? `updated the report: ${e.text || ""}` : e.text || "";
  return h("div", { class: "code-ev code-note" }, h("div", { class: "code-line" }, time, h("span", { class: "code-who" }, who), h("span", {}, text)));
}

export function codeTerminal(a, cs) {
  const log = h("div", { class: "code-log", role: "log", "aria-live": "polite" }, a.events.length ? a.events.map(codeEventEl) : h("p", { class: "subtle" }, "Nothing has run yet."));
  const busy = h("p", { class: "subtle code-busy", role: "status" });
  const input = h("input", { class: "code-input", placeholder: cs.status === "failed" ? "This session couldn't start" : "Run a command in /workspace (Enter)", spellcheck: "false", autocomplete: "off",
    disabled: cs.status === "failed" || cs.status === "starting", "aria-label": "Command" });
  const run = h("button", { type: "button", class: "btn btn-primary", disabled: input.disabled }, "Run");
  const go = async () => {
    const command = input.value.trim();
    if (!command) return;
    run.disabled = input.disabled = true;
    busy.textContent = "Running…";
    try {
      await rpc("codeRun", { conversation_id: a.convId, command });
      input.value = "";
    } catch (err) { toast(err.message, true); }
    finally { run.disabled = input.disabled = false; busy.textContent = ""; input.focus(); await codeRefresh(); }
  };
  run.onclick = go;
  input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); go(); } });
  a.logEl = log;
  a.busyEl = busy;
  return h("div", { class: "code-term" }, log, busy, h("div", { class: "code-run" }, input, run),
    h("p", { class: "subtle code-hint" }, "Bots with the Code skill work here too: ask them in the conversation (\"run the tests and fix what fails\")."));
}

export async function codeFiles(a) {
  let list;
  try { list = await rpc("codeList", { conversation_id: a.convId, path: "", depth: 6 }); }
  catch (err) { return h("p", { class: "warn" }, err.message); }
  const viewer = h("div", { class: "proj-view" });
  const show = async (path) => {
    a.file = path;
    for (const b of tree.querySelectorAll("button")) b.classList.toggle("on", b.dataset.path === path);
    viewer.replaceChildren(h("p", { class: "subtle" }, "Loading…"));
    try {
      const f = await rpc("codeRead", { conversation_id: a.convId, path });
      if (f.binary) { viewer.replaceChildren(h("p", { class: "subtle" }, `${path} is a binary file (${f.size} bytes).`)); return; }
      const lines = f.text.split("\n");
      viewer.replaceChildren(h("div", { class: "file-bar" }, h("strong", { class: "mono" }, path), h("span", { class: "subtle" }, `${f.size} bytes`),
        h("button", { type: "button", class: "btn btn-quiet", onclick: () => copyText(f.text, path) }, "Copy")),
        h("pre", { class: "code" }, h("code", {}, ...lines.map((l, i) => h("span", { class: "ln", dataset: { n: i + 1 } }, l + "\n")))));
    } catch (err) { viewer.replaceChildren(h("p", { class: "warn" }, err.message)); }
  };
  const tree = h("ul", { class: "proj-files code-tree" }, (list.entries || []).filter((e) => !e.dir).map((e) =>
    h("li", {}, h("button", { type: "button", dataset: { path: e.path }, title: e.path, onclick: () => show(e.path).catch(fail) },
      h("span", { class: "mono" }, e.path)))));
  if (!list.entries?.length) viewer.append(h("p", { class: "subtle" }, "The workspace is empty."));
  else if (a.file) show(a.file);
  else viewer.append(h("p", { class: "subtle" }, "Pick a file."));
  return h("div", { class: "proj-body" }, h("div", { class: "stack-tight" },
    h("button", { type: "button", class: "btn btn-quiet", onclick: () => renderCodePanel().catch(fail) }, "↻ Refresh"), tree,
    list.more ? h("p", { class: "subtle" }, "More files than shown.") : null), viewer);
}

// codeRefresh adds what's new to the terminal (or redraws the panel when
// the session itself changed).
export let codeRefreshing = null;
export async function codeRefresh() {
  const a = state.art;
  if (!a || a.mode !== "code" || !a.status?.session) return renderCodePanel();
  if (codeRefreshing) return codeRefreshing;
  codeRefreshing = (async () => {
    const d = await rpc("codeEvents", { conversation_id: a.convId, after: a.last });
    if (state.art !== a) return;
    const changed = d.session.status !== a.status.session.status || d.session.image !== a.status.session.image ||
      (d.session.report?.title || "") !== (a.status.session.report?.title || "");
    if (changed) return renderCodePanel();
    a.last = d.last;
    if (d.events?.length && a.tab === "terminal" && a.logEl) {
      a.logEl.querySelector("p.subtle")?.remove();
      for (const ev of d.events) a.logEl.append(codeEventEl(ev));
      a.logEl.scrollTo({ top: a.logEl.scrollHeight, behavior: "smooth" });
    }
  })().catch(() => {}).finally(() => { codeRefreshing = null; });
  return codeRefreshing;
}

export let codeTimer = null;
export function onCodeEvent(d) {
  if (d.what === "approval" && state.current?.id === d.conversation_id) approvalSoon(d.conversation_id);
  if (d.what === "deleted") state.codeOn[d.conversation_id] = false;
  else if (d.what === "status") state.codeOn[d.conversation_id] = true;
  if (state.current?.id === d.conversation_id) $("#btn-code").classList.toggle("on", !!state.codeOn[d.conversation_id]);
  if (state.current?.id === d.conversation_id && ["write", "edit", "delete", "undo", "rename", "command", "diff"].includes(d.what)) onSessionChanged(d.conversation_id);
  const a = state.art;
  if (!a || a.mode !== "code" || a.convId !== d.conversation_id) return;
  if (d.what === "running" && a.busyEl) a.busyEl.textContent = d.active ? `${d.name || "Someone"} is running a command…` : "";
  if (d.what === "approval" || ["write", "edit", "delete", "undo"].includes(d.what)) { clearTimeout(codeTimer); codeTimer = setTimeout(() => renderCodePanel().catch(() => {}), 200); return; }
  if (d.what === "deleted") { renderCodePanel().catch(() => {}); return; }
  clearTimeout(codeTimer);
  codeTimer = setTimeout(() => codeRefresh(), 250);
}

export async function publishCodeDialog(convId, cs) {
  const res = await rpc("listPublished", { conversation_id: convId });
  const existing = (res.published || []).find((x) => x.mine && x.kind === "code");
  const publicOK = res.public_links !== false;
  const title = h("input", { value: existing?.title || cs.report?.title || "Code session", maxlength: "120" });
  const vis = (v, label, sub, disabled) => h("label", { class: "pick-check" },
    h("input", { type: "radio", name: "pubvis", value: v, disabled, checked: (existing?.visibility || "users") === v }),
    h("span", {}, label, " ", h("span", { class: "subtle" }, sub)));
  const body = h("div", { class: "stack" },
    h("p", {}, "Publishes the live session page: the report, the changes and every command with its output. It keeps updating as the session goes on."),
    existing ? h("div", { class: "pub-link" },
      h("input", { value: shareURL(existing), readonly: true, "aria-label": "Link", onfocus: (e) => e.target.select() }),
      h("button", { type: "button", class: "btn", onclick: () => copyText(shareURL(existing), "the link") }, "Copy"),
      h("a", { class: "btn btn-quiet", href: existing.url, target: "_blank", rel: "noopener" }, "Open ↗")) : null,
    h("label", {}, "Title", title),
    h("fieldset", { class: "stack-tight" }, h("legend", {}, "Who can open it"),
      vis("users", "People signed in to this Lounge", "they sign in first"),
      vis("public", "Anyone with the link", publicOK ? "no account needed" : "turned off by an admin", !publicOK)),
    h("p", { class: "warn-note" }, "Check what's in the output first: anything a command printed (keys, passwords, private data) is on the page."));
  const acts = [];
  if (existing) acts.push(action("Take down", async () => {
    if (!confirmInline(acts[0], "Click again")) return;
    await rpc("unpublish", { id: existing.id });
    toast("Taken down");
    closeDialog();
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action(existing ? "Save" : "Publish", async () => {
    const pub = await rpc("publishCodePage", { conversation_id: convId, visibility: $("#dialog input[name=pubvis]:checked")?.value || "users", title: title.value.trim() });
    await copyText(shareURL(pub), "the link");
    toast(existing ? "Saved; link copied" : "Published; link copied");
    await publishCodeDialog(convId, cs);
  }, "btn btn-primary"));
  dialog({ form: true, title: existing ? "Published session page" : "Publish the session page", body, actions: acts });
}

// showCodeAdmin: Admin → Code sessions.
// showActivity: Admin → Activity, the log of sign-ins and changes.
export const ACTIVITY_NAMES = { "sign-in": "Signed in", "sign-out": "Signed out", "sign-out-everywhere": "Signed out everywhere else",
  "confirm-password": "Confirmed their password", "password-reset": "Reset their password", "password-changed": "Changed their password",
  "account-created": "Account created" };
export function activityName(a) {
  if (ACTIVITY_NAMES[a]) return ACTIVITY_NAMES[a];
  const words = a.replace(/^admin/, "").replace(/MCP/g, "Mcp").replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase().replace(/\bmcp\b/g, "MCP").replace(/\bmfa\b/g, "two-step sign-in").replace(/\btotp\b/g, "authenticator app");
  return words.charAt(0).toUpperCase() + words.slice(1);
}
export async function showActivity() {
  const who = h("input", { placeholder: "Person (username)", "aria-label": "Person", spellcheck: "false" });
  const text = h("input", { type: "search", placeholder: "Search", "aria-label": "Search the log" });
  const failed = h("input", { type: "checkbox" });
  const list = h("div", { class: "activity-list", role: "list" });
  const more = h("button", { type: "button", class: "btn btn-quiet btn-sm", hidden: true }, "Older");
  const note = h("p", { class: "subtle" });
  let last = null;
  const row = (e) => h("div", { class: "activity-row" + (e.ok ? "" : " failed"), role: "listitem" },
    h("time", { datetime: e.at, title: new Date(e.at).toLocaleString() }, new Date(e.at).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })),
    h("span", { class: "activity-who" }, e.who || e.target || "someone"),
    h("span", { class: "activity-what" }, (e.ok ? "" : "✗ ") + activityName(e.action) + (e.who && e.target ? ` · ${e.target}` : ""),
      e.detail ? h("small", { class: "subtle" }, " " + Object.entries(e.detail).map(([k, v]) => `${k}: ${v}`).join(", ")) : null,
      e.error ? h("small", { class: "warn" }, " " + e.error) : null),
    h("span", { class: "activity-ip subtle" }, e.ip || ""));
  const load = async (reset) => {
    if (reset) { list.replaceChildren(); last = null; }
    const r = await rpc("adminActivity", { who: who.value.trim(), text: text.value.trim(), failed: failed.checked, before: last || "", limit: 100 });
    if (r.off) { note.textContent = "The activity log is turned off on this server (-activity-log off)."; return; }
    note.textContent = `Kept on the server in ${r.file}.`;
    r.entries.forEach((e) => list.append(row(e)));
    if (r.entries.length) last = r.entries[r.entries.length - 1].at;
    more.hidden = r.entries.length < 100;
    if (!list.children.length) list.append(h("p", { class: "subtle" }, "Nothing matches."));
  };
  let t = null;
  const later = () => { clearTimeout(t); t = setTimeout(() => load(true).catch(fail), 300); };
  who.addEventListener("input", later); text.addEventListener("input", later); failed.addEventListener("change", later);
  more.addEventListener("click", () => load(false).catch(fail));
  await load(true);
  dialog({ title: "Activity", wide: true, body: h("div", { class: "stack" },
    h("p", { class: "subtle" }, "Sign-ins (and failed ones), and changes to accounts, settings, providers, bots, links and backups. Messages aren't in it."),
    h("div", { class: "activity-filters" }, who, text, h("label", { class: "pick-check" }, failed, h("span", {}, "Only what failed"))),
    list, h("div", {}, more), note) });
}

// showBackups: Admin → Backups.
export async function showBackups() {
  const box = h("div", { class: "stack" });
  const size = (n) => n >= 1 << 30 ? (n / (1 << 30)).toFixed(1) + " GB" : n >= 1 << 20 ? (n / (1 << 20)).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB";
  const when = (t) => new Date(t).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
  const draw = async () => {
    const r = await rpc("listBackups", {});
    const where = { file: "the data folder on this server", mysql: "MySQL", memory: "memory only (lost when the server restarts!)" }[r.store] || r.store;
    const make = action("Make a backup now", async () => {
      make.textContent = "Making a backup…";
      const b = await rpc("makeBackup", {});
      toast(`Backup made: ${b.manifest?.counts?.messages ?? 0} messages and ${b.manifest?.media_files ?? 0} files, ${size(b.size)}`);
      await draw();
    }, "btn btn-primary btn-sm");
    let off = null;
    try { off = await rpc("adminOffsite", {}); } catch { off = null; }
    const offOn = !!off?.settings?.has_passphrase;
    const rows = r.backups.map((b) => {
      const m = b.manifest;
      const dl = action("Download", async () => {
        const x = await rpc("backupDownloadLink", { name: b.name });
        location.href = x.url;
      }, "btn btn-quiet btn-sm");
      const del = action("Delete", async () => {
        if (!confirmInline(del, "Click again to delete")) return;
        await rpc("deleteBackup", { name: b.name });
        await draw();
      }, "btn btn-danger-quiet btn-sm");
      return h("div", { class: "mfa-row" },
        h("div", { class: "stack-tight" }, h("strong", {}, when(b.made)),
          h("small", { class: "subtle" }, [size(b.size), m ? `${m.counts.users} people, ${m.counts.conversations} conversations, ${m.counts.messages} messages, ${m.media_files} files` : "",
            m?.has_secret_key ? "includes the secret key" : ""].filter(Boolean).join(" · "))),
        h("div", { class: "row-end" }, offOn ? action("Send off-site", async () => {
          await rpc("adminOffsiteSend", { name: b.name });
          toast("Sending an encrypted copy off-site…");
          setTimeout(() => draw().catch(() => {}), 1500);
        }, "btn btn-quiet btn-sm") : null, dl, del));
    });
    fill(box, 
      h("p", {}, `Chats, accounts and settings are kept in ${where}. A backup holds all of it, plus the pictures, videos and other files, in one .tar.gz file.`),
      h("p", { class: "subtle" }, r.every ? `A backup is made every ${r.every.replace(/0s$/, "").replace(/0m$/, "")} in ${r.dir} on the server; the newest ${r.keep} are kept.` : `Backups are made only when you ask, in ${r.dir} on the server.`),
      r.last_error ? h("p", { class: "warn" }, `The last backup failed (${when(r.last_error_at)}): ${r.last_error}`) : null,
      h("div", {}, r.running ? h("span", { class: "subtle" }, "A backup is being made…") : make),
      ...(rows.length ? rows : [h("p", { class: "subtle" }, "No backups yet.")]),
      off ? offsiteSection(off, draw, when, size) : null,
      h("details", {}, h("summary", {}, "Restoring a backup"),
        h("p", {}, "Stop the server, then run it once with the backup:"),
        h("pre", {}, "mcp-server -restore lounge-….tar.gz\n# over data that's already there:\nmcp-server -restore lounge-….tar.gz -restore-replace"),
        h("p", { class: "subtle" }, "Use the same -data-dir or -memory-dsn, -media-dir and key as the server, then start it as usual. A backup restores into either the data folder or MySQL, so it also moves a Lounge from one to the other.")),
      h("p", { class: "subtle" }, "Backups don't include the secret key (lounge-secret-key) unless the server runs with -backup-include-key. Keep a copy of that file somewhere safe as well: without it, saved API keys and passwords must be entered again."),
    );
  };
  await draw();
  dialog({ title: "Backups", body: box, wide: true });
}

// offsiteSection: encrypted copies of each backup in an S3-compatible
// bucket (web/offsite.go).
function offsiteSection(off, redraw, when, size) {
  const o = off.settings || {};
  const st = off.status || {};
  const f = {
    on: h("input", { type: "checkbox", checked: !!o.on }),
    endpoint: h("input", { "aria-label": "Address", value: o.endpoint || "", placeholder: "https://s3.eu-central-1.amazonaws.com", spellcheck: "false", translate: "no" }),
    region: h("input", { "aria-label": "Region", value: o.region || "", placeholder: "us-east-1 (auto for R2)", spellcheck: "false" }),
    bucket: h("input", { "aria-label": "Bucket", value: o.bucket || "", placeholder: "lounge-backups", spellcheck: "false", translate: "no" }),
    prefix: h("input", { "aria-label": "Folder in the bucket", value: (o.prefix || "").replace(/\/$/, ""), placeholder: "None", spellcheck: "false", translate: "no" }),
    path: h("input", { type: "checkbox", checked: o.endpoint ? !!o.path_style : false }),
    key: h("input", { "aria-label": "Access key", value: o.access_key || "", autocomplete: "off", spellcheck: "false", translate: "no" }),
    secret: h("input", { "aria-label": "Secret", type: "password", autocomplete: "new-password", placeholder: o.has_secret ? "Saved: leave empty to keep it" : "" }),
    pass: h("input", { "aria-label": "Backup passphrase", type: "password", autocomplete: "new-password", placeholder: o.has_passphrase ? "Saved: leave empty to keep it" : "At least 12 characters; a few words is good" }),
    pass2: h("input", { "aria-label": "Passphrase again", type: "password", autocomplete: "new-password" }),
    keep: h("input", { "aria-label": "Copies to keep", type: "number", min: 0, max: 1000, value: o.endpoint ? o.keep : 7 }),
  };
  const read = () => ({
    on: f.on.checked, endpoint: f.endpoint.value.trim(), region: f.region.value.trim(), bucket: f.bucket.value.trim(), prefix: f.prefix.value.trim(),
    path_style: f.path.checked, access_key: f.key.value.trim(), secret: f.secret.value, passphrase: f.pass.value, keep: Number(f.keep.value) || 0,
  });
  const result = h("p", { class: "subtle", role: "status" });
  const test = action("Test", async () => {
    result.textContent = "Checking…";
    const t = await rpc("adminTestOffsite", read());
    result.textContent = t.ok ? "✓ " + t.message : "✗ " + t.error;
  }, "btn btn-quiet btn-sm");
  const save = action("Save", async () => {
    if (f.pass.value !== f.pass2.value) { result.textContent = "✗ The two passphrases aren't the same."; return; }
    await rpc("adminSaveOffsite", read());
    toast("Off-site copies saved.");
    await redraw();
  }, "btn btn-primary btn-sm");
  const fetchPass = h("input", { "aria-label": "Passphrase to bring a copy back", type: "password", autocomplete: "off", placeholder: "Empty: the saved one" });
  const copies = (off.copies || []).map((c) => {
    const fetchBtn = action("Bring back", async () => {
      await rpc("adminOffsiteFetch", { name: c.name, passphrase: fetchPass.value });
      toast("Bringing it back and decrypting it into the backup folder…");
      setTimeout(() => redraw().catch(() => {}), 2000);
    }, "btn btn-quiet btn-sm");
    return h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" }, h("strong", {}, when(c.made)), h("small", { class: "subtle", translate: "no" }, `${c.name} · ${size(c.size)}`)),
      h("div", { class: "row-end" }, fetchBtn));
  });
  return h("details", { class: "offsite", open: !!o.endpoint },
    h("summary", {}, "Off-site copies (S3)"),
    h("div", { class: "stack" },
      h("p", {}, "After each backup, an encrypted copy goes to an S3-compatible bucket (AWS, Backblaze B2, Wasabi, Cloudflare R2, MinIO), so a fire, a theft or ransomware on this server doesn't take the backups with it."),
      h("p", { class: "subtle" }, "Copies are encrypted with the backup passphrase before they leave this server: the storage provider can't read them. Restoring needs the passphrase: keep it somewhere safe, away from this server. Without it, the copies can't be opened by anyone, including you."),
      st.busy ? h("p", { class: "subtle" }, `Now: ${st.busy}…`) : null,
      st.last_error ? h("p", { class: "warn" }, `Last try (${when(st.last_at)}): ${st.last_error}`) : st.last_sent ? h("p", { class: "subtle" }, `Last copy sent: ${st.last_sent} (${when(st.last_at)})`) : null,
      h("label", { class: "pick-check" }, f.on, h("span", {}, "Send a copy after each backup")),
      h("div", { class: "grid-2 align-start" },
        h("label", {}, "Address", f.endpoint), h("label", {}, "Region", f.region),
        h("label", {}, "Bucket", f.bucket), h("label", {}, "Folder in the bucket", f.prefix),
        h("label", {}, "Access key", f.key), h("label", {}, "Secret", f.secret),
        h("label", {}, "Backup passphrase", f.pass), h("label", {}, "Passphrase again", f.pass2),
        h("label", {}, "Copies to keep there", f.keep, h("span", { class: "subtle" }, "0: never delete any (with Object Lock, let the bucket's rules remove old ones)"))),
      h("label", { class: "pick-check" }, f.path, h("span", {}, "Path-style addresses ", h("span", { class: "subtle" }, "(MinIO and most others; off for AWS)"))),
      h("p", { class: "subtle" }, "Give the Lounge a key for this bucket only, allowed to list, read and write (and delete, to keep only the newest copies). Turn on versioning or Object Lock in the bucket, so a stolen key can't erase the copies."),
      h("div", { class: "row" }, test, save), result,
      off.list_error ? h("p", { class: "warn" }, `Couldn't list the copies: ${off.list_error}`) : null,
      copies.length ? h("p", { class: "section-label" }, "Copies there") : null,
      copies.length ? h("label", {}, "Passphrase they were made with", fetchPass) : null, ...copies,
      h("p", { class: "subtle" }, "Bring back puts a copy, decrypted, in this server's backup folder, ready to restore. On a new server: mcp-server -restore lounge-….tar.gz.enc, with the passphrase in LOUNGE_BACKUP_PASSPHRASE (or typed when asked).")));
}

export async function showCodeAdmin() {
  const r = await rpc("adminCodeConfig", {});
  const c = r.config;
  const f = {
    on: h("input", { type: "checkbox", checked: r.enabled }),
    endpoint: h("input", { value: c.endpoint, spellcheck: "false" }),
    tls: h("input", { value: c.tls_dir || "", placeholder: "only for tcp:// (folder with ca.pem, cert.pem, key.pem)", spellcheck: "false" }),
    user: h("input", { value: c.user, spellcheck: "false" }),
    network: h("input", { value: c.network, spellcheck: "false", list: "code-nets" }),
    clone: h("input", { value: c.clone_network, spellcheck: "false", list: "code-nets" }),
    runtime: h("input", { value: c.runtime || "", placeholder: "default (runc); runsc for gVisor", spellcheck: "false" }),
    mem: h("input", { type: "number", min: "128", max: "65536", value: c.memory_mb }),
    cpus: h("input", { type: "number", min: "0.25", max: "64", step: "0.25", value: c.cpus }),
    pids: h("input", { type: "number", min: "32", max: "8192", value: c.pids }),
    cmd: h("input", { type: "number", min: "5", max: "3600", value: c.command_seconds }),
    idle: h("input", { type: "number", min: "1", max: "1440", value: c.idle_minutes }),
    max: h("input", { type: "number", min: "1", max: "100", value: c.max_running }),
    who: h("select", {}, [["admins", "Admins only"], ["groups", "Admins and these groups"], ["everyone", "Everyone"]].map(([v, l]) => h("option", { value: v, selected: c.who === v }, l))),
  };
  const groups = h("div", { class: "stack-tight" }, (r.groups || []).map((g) => h("label", { class: "pick-check" },
    h("input", { type: "checkbox", value: g.id, checked: (c.groups || []).includes(g.id) }), h("span", {}, g.name))));
  if (!(r.groups || []).length) groups.append(h("p", { class: "subtle" }, "No groups yet (Admin → Groups)."));
  // The images people pick from: a name, the image, the default, and
  // optionally only some groups (admins can always use every one).
  const imageRows = h("div", { class: "stack-tight code-images" });
  let ed = null;
  const addImage = (im = { name: "", image: "", groups: [] }, isDefault = false) => {
    const name = h("input", { value: im.name && im.name !== im.image ? im.name : "", placeholder: "e.g. Python 3.12", maxlength: "60", "aria-label": "Name people see" });
    const ref = h("input", { value: im.image, placeholder: "e.g. python:3.12-bookworm", spellcheck: "false", "aria-label": "Image" });
    const def = h("input", { type: "radio", name: "code-default-image", checked: isDefault });
    const limit = h("input", { type: "checkbox", checked: (im.groups || []).length > 0 });
    const gbox = h("div", { class: "stack-tight" }, (r.groups || []).map((g) => h("label", { class: "pick-check" },
      h("input", { type: "checkbox", value: g.id, checked: (im.groups || []).includes(g.id) }), h("span", {}, g.name))));
    if (!(r.groups || []).length) gbox.append(h("p", { class: "subtle" }, "No groups yet (Admin → Groups)."));
    const syncLimit = () => { gbox.hidden = !limit.checked; };
    limit.addEventListener("change", syncLimit);
    syncLimit();
    const remove = h("button", { type: "button", class: "btn btn-danger-quiet btn-sm" }, "Remove");
    const row = h("fieldset", { class: "stack-tight code-image-row" },
      h("div", { class: "grid-2" }, h("label", {}, "Name people see", name), h("label", {}, "Image", ref)),
      h("div", { class: "row" }, h("label", { class: "pick-check" }, def, h("span", {}, "Default")),
        h("label", { class: "pick-check" }, limit, h("span", {}, "Only for some groups")), h("span", { class: "spacer" }), remove),
      gbox);
    row.readImage = () => ({ name: name.value.trim(), image: ref.value.trim(), default: def.checked,
      groups: limit.checked ? [...gbox.querySelectorAll("input:checked")].map((x) => x.value) : [] });
    remove.addEventListener("click", () => {
      if (imageRows.children.length <= 1) { toast("Keep at least one image"); return; }
      const wasDefault = def.checked;
      row.remove();
      if (wasDefault) imageRows.querySelector("input[type=radio]").checked = true;
      ed?.dirty.mark();
    });
    imageRows.append(row);
    return row;
  };
  const listed = c.images?.length ? c.images : [{ name: c.image, image: c.image }];
  listed.forEach((im) => addImage(im, im.image === c.image));
  const addBtn = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Add an image");
  addBtn.addEventListener("click", () => {
    const row = addImage();
    row.querySelector("input").focus();
    ed?.dirty.mark();
  });
  const readImages = () => {
    const list = [...imageRows.children].map((x) => x.readImage()).filter((x) => x.image);
    if (!list.length) throw new Error("List at least one image.");
    for (const [i, row] of [...imageRows.children].entries()) {
      const x = row.readImage();
      if (x.image && row.querySelector("input[type=checkbox]").checked && !x.groups.length) throw new Error(`Pick a group for ${x.name || x.image} (image ${i + 1}), or untick "Only for some groups".`);
    }
    return { image: (list.find((x) => x.default) || list[0]).image, images: list.map(({ name, image, groups }) => ({ name, image, groups })) };
  };
  const syncWho = () => { groups.hidden = f.who.value !== "groups"; };
  f.who.addEventListener("change", syncWho);
  syncWho();
  const read = () => ({
    endpoint: f.endpoint.value.trim(), tls_dir: f.tls.value.trim(), ...readImages(), user: f.user.value.trim(),
    network: f.network.value.trim(), clone_network: f.clone.value.trim(), runtime: f.runtime.value.trim(),
    memory_mb: Number(f.mem.value) || 0, cpus: Number(f.cpus.value) || 0, pids: Number(f.pids.value) || 0,
    command_seconds: Number(f.cmd.value) || 0, idle_minutes: Number(f.idle.value) || 0, max_running: Number(f.max.value) || 0,
    who: f.who.value, groups: [...groups.querySelectorAll("input:checked")].map((x) => x.value),
  });
  const probe = h("div", { class: "subtle", role: "status" });
  const check = async () => {
    probe.replaceChildren("Checking…");
    const x = await rpc("adminCheckDocker", { config: read() });
    if (!x.ok) { probe.replaceChildren(h("p", { class: "warn" }, "Couldn't reach Docker: " + x.error)); return; }
    const pull = (image) => action(`Download ${image}`, async () => {
      probe.append(h("p", {}, `Downloading ${image} (this can take minutes)…`));
      const p = await rpc("adminPullCodeImage", { image });
      if (p.ok) { toast("Image downloaded"); await check(); } else probe.append(h("p", { class: "warn" }, p.error));
    }, "btn btn-quiet btn-sm");
    const images = x.images || [{ image: x.image, present: x.image_present }];
    const missing = images.filter((im) => !im.present);
    probe.replaceChildren(h("p", {}, `Connected: Docker ${x.version} (API ${x.api_version}, ${x.os}/${x.arch}). `,
      missing.length ? `${images.length - missing.length} of ${images.length} images downloaded. The others download when a session first uses them, or now (save the settings first):` : `All ${images.length === 1 ? "of the image" : images.length + " images"} downloaded.`),
      ...missing.map((im) => h("div", { class: "row" }, h("code", {}, im.image), pull(im.image))),
      ...(x.warning ? [h("p", { class: "warn" }, x.warning)] : []));
  };
  const sessions = h("div", { class: "stack-tight" });
  const loadSessions = async () => {
    const s = await rpc("adminCodeSessions", {});
    sessions.replaceChildren(...(s.sessions.length ? s.sessions.map((x) => {
      const del = h("button", { type: "button", class: "btn btn-danger-quiet" }, "Delete");
      del.onclick = async () => { if (!confirmInline(del, "Click again")) return; await rpc("codeDelete", { conversation_id: x.conversation_id }); await loadSessions(); };
      return h("div", { class: "pub-row" },
        h("div", { class: "pub-main" }, h("strong", {}, x.conversation || "?"), " ", h("span", { class: "code-pill code-" + x.status }, CODE_STATUS[x.status] || x.status),
          h("small", { class: "subtle" }, `${x.source.kind === "git" ? x.source.url : x.source.kind} · ${x.image} · started by ${x.started_by} · last used ${new Date(x.last_used).toLocaleString()}`)),
        h("div", { class: "pub-acts" },
          x.status === "running" ? action("Pause", async () => { await rpc("codeStop", { conversation_id: x.conversation_id }); await loadSessions(); }, "btn btn-quiet") : null, del));
    }) : [h("p", { class: "subtle" }, "No code sessions.")]));
  };
  loadSessions().catch(() => {});
  ed = editorDialog({
    title: "Code sessions",
    what: "settings",
    sections: [
      { id: "docker", label: "Docker", hint: "Lounge Code gives a conversation a Docker container where people and bots with the Code skill run commands on a codebase.",
        summary: () => f.on.checked ? "On" : "Off",
        els: [h("datalist", { id: "code-nets" }, ["none", "bridge"].map((n) => h("option", { value: n }))),
          h("p", { class: "subtle" }, "The Lounge needs access to Docker, which is root-level access to that machine: prefer a separate Docker host, or rootless Docker. See the README."),
          h("label", { class: "pick-check" }, f.on, h("span", {}, "Turn on code sessions")),
          h("div", { class: "grid-2" }, h("label", {}, "Address", f.endpoint), h("label", {}, "TLS folder", f.tls)),
          h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Runs as ", h("span", { class: "sub" }, "uid:gid, never root")), f.user)),
          h("div", { class: "row" }, action("Check Docker", check, "btn btn-quiet")), probe] },
      { id: "images", label: "Images", hint: "What people pick from when they start a session, like Go, Python or Node. Each needs sh, coreutils and git.",
        summary: () => `${imageRows.children.length}`,
        els: [h("p", { class: "subtle" }, "People choose from these only; they can't type an image of their own. Use images from publishers you trust, and keep them updated. An image only for some groups is still open to admins."),
          imageRows, h("div", { class: "row" }, addBtn)] },
      { id: "limits", label: "Isolation & limits", hint: "What a session's commands can reach and use.",
        els: [h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Network ", h("span", { class: "sub" }, "none: no internet for commands")), f.network), h("label", {}, h("span", {}, "Network for cloning ", h("span", { class: "sub" }, "only the clone step")), f.clone)),
      h("div", { class: "grid-2" }, h("label", {}, "Runtime", f.runtime), h("label", {}, "Memory (MB)", f.mem)),
      h("div", { class: "grid-2" }, h("label", {}, "CPUs", f.cpus), h("label", {}, "Processes", f.pids)),
      h("div", { class: "grid-2" }, h("label", {}, "Longest command (seconds)", f.cmd), h("label", {}, "Pause after unused (minutes)", f.idle)),
      h("div", { class: "grid-2" }, h("label", {}, "Sessions running at once", f.max), h("label", {}, "Who can start sessions", f.who)),
      groups] },
      { id: "sessions", label: "Sessions", hint: "Every code session on this server.", els: sessions },
    ],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("adminSaveCodeConfig", { config: read(), enabled: f.on.checked });
      ed.dirty.clean();
      await refreshDirectory().catch(() => {});
      toast("Saved");
    }, "btn btn-primary")],
  });
}

// mcpFields: the bot editor's MCP servers (other servers' tools). Filled in
// once the list arrives; servers saved on the bot but gone are kept as they are.
export function mcpFields(b) {
  const had = new Set(b.mcp_servers || []);
  const list = h("div", { class: "stack-tight" }, h("p", { class: "subtle" }, "Loading…"));
  const el = h("div", { class: "stack", hidden: true }, h("p", { class: "section-label" }, "MCP servers"),
    h("p", { class: "subtle" }, "Tools from other MCP servers this bot can use. Its model needs to handle tools well."), list);
  let boxes = [];
  rpc("mcpServerChoices").then((r) => {
    const servers = r.servers || [];
    if (!servers.length && !had.size) return;
    el.hidden = false;
    boxes = servers.map((m) => {
      const box = h("input", { type: "checkbox", value: m.name, checked: had.has(m.name), disabled: !m.allowed && !had.has(m.name) });
      const notes = [];
      if (m.admins_only) notes.push("admins only: its tools are used only when an admin is talking");
      if (!m.enabled) notes.push("switched off");
      return h("label", { class: "pick-check" }, box, h("span", {}, m.label + " ", h("span", { class: "subtle" }, notes.join(" · "))));
    });
    const known = new Set(servers.map((m) => m.name));
    const gone = [...had].filter((n) => !known.has(n));
    list.replaceChildren(...boxes, gone.length ? h("p", { class: "subtle" }, "No longer available: " + gone.join(", ")) : "");
  }).catch(() => { list.replaceChildren(); });
  return {
    el,
    read: () => {
      if (!boxes.length) return { mcp_servers: b.mcp_servers || [] };
      const shown = new Set(boxes.map((x) => x.querySelector("input").value));
      const keep = [...had].filter((n) => !shown.has(n));
      return { mcp_servers: keep.concat(boxes.map((x) => x.querySelector("input")).filter((x) => x.checked).map((x) => x.value)) };
    },
  };
}

// Admin → MCP servers.
export async function showMCPServers() {
  const res = await rpc("adminMCPServers");
  const servers = res.servers || [];
  dialog({
    title: "MCP servers",
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Other MCP servers whose tools bots can use: a company wiki, a ticket system, a database. Add one here, then switch it on in a bot's editor. Its tools appear to the bot as mcp_<server>_<tool>."),
      servers.length ? h("div", { class: "pick-list" }, servers.map((m) => {
        const bots = res.bots?.[m.name] || [];
        return h("button", { class: "pick", type: "button", onclick: () => editMCPServer(m, res.stdio) },
          h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, m.transport === "stdio" ? "▶" : "⇄"),
          h("span", { class: "who" }, h("strong", {}, m.label || m.name, " ", h("span", { class: "badge" }, m.transport), m.enabled ? null : h("span", { class: "badge" }, "off"),
            m.access === "everyone" ? null : h("span", { class: "badge" }, "admins only")),
            h("small", {}, (m.transport === "stdio" ? m.command : m.url) + ` · ${bots.length ? "used by " + bots.join(", ") : "no bots yet"}`)));
      })) : h("p", {}, "No MCP servers yet."),
      res.stdio ? null : h("p", { class: "subtle" }, "Programs started by this server (stdio) are off; start it with -mcp-stdio to allow them.")),
    actions: [action("OpenClaw's channels…", async () => openClawBridge(res.stdio), "btn btn-quiet"),
      h("span", { class: "spacer" }), action("Add MCP server", async () => editMCPServer(null, res.stdio), "btn btn-primary")],
  });
}

// openClawBridge: a ready-made server for OpenClaw's channels. OpenClaw's
// `openclaw mcp serve` is a program (stdio) that connects to an OpenClaw
// Gateway, so this server starts it; a bot given it can read and send
// OpenClaw's Telegram, Slack, WhatsApp… conversations.
function openClawBridge(stdioOK) {
  const gw = h("input", { placeholder: "wss://gateway-host:18789", spellcheck: "false", "aria-label": "Gateway address" });
  const tokenFile = h("input", { placeholder: "/path/to/gateway.token", spellcheck: "false", "aria-label": "Gateway token file" });
  dialog({
    title: "OpenClaw's channels",
    body: h("div", { class: "stack" },
      h("p", {}, "OpenClaw can act as an MCP server for its own channel conversations: its tools list them, read them, send messages and wait for new ones (conversations_list, messages_read, messages_send, events_wait…). Given to a bot, the bot can read and answer OpenClaw's Telegram, Slack, WhatsApp and other channels from the Lounge."),
      h("p", { class: "subtle" }, "It's a program, openclaw mcp serve, that this server starts; it connects to your OpenClaw Gateway. The openclaw command must be installed on this server, with a token file for the Gateway."),
      stdioOK ? null : h("p", { class: "notice warn" }, "Programs started by this server are off: start the Lounge with -mcp-stdio first. (Or run a bridge that offers it over HTTP, and add that address as an ordinary MCP server.)"),
      h("div", { class: "grid-2 align-start" }, h("label", {}, "Gateway address (leave empty for a Gateway on this machine)", gw), h("label", {}, "Gateway token file (optional)", tokenFile)),
      h("p", { class: "subtle warn" }, "Its tools send messages to real people on those channels: keep it Admins only, and give it only to bots you trust. Turn on approval for agents that use it if you want a person to check first.")),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showMCPServers() }, "Back"), h("span", { class: "spacer" }),
      h("button", { type: "button", class: "btn btn-primary", disabled: !stdioOK, onclick: () => {
        const args = ["mcp", "serve"];
        if (gw.value.trim()) args.push("--url", gw.value.trim());
        if (tokenFile.value.trim()) args.push("--token-file", tokenFile.value.trim());
        editMCPServer({ name: "openclaw", label: "OpenClaw channels", transport: "stdio", command: "openclaw", args, enabled: true, access: "admins", timeout_sec: 120, _new: true }, stdioOK);
      } }, "Next: check and save")],
  });
}

// pairsEditor: names with secret values (headers, environment). Saved
// values are never sent back; an empty value keeps the saved one.
export function pairsEditor(names, namePh, valuePh) {
  const rows = h("div", { class: "stack-tight" });
  const add = (name = "", saved = false) => {
    const n = h("input", { value: name, spellcheck: "false", placeholder: namePh, "aria-label": "Name" });
    const v = h("input", { type: "password", autocomplete: "off", placeholder: saved ? "unchanged" : valuePh, "aria-label": "Value" });
    const del = h("button", { type: "button", class: "btn btn-quiet btn-icon", title: "Remove", "aria-label": "Remove" }, "×");
    const row = h("div", { class: "row pair-row" }, n, v, del);
    del.addEventListener("click", () => row.remove());
    rows.append(row);
  };
  for (const n of names || []) add(n, true);
  const more = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "+ Add");
  more.addEventListener("click", () => add());
  return {
    el: h("div", { class: "stack-tight" }, rows, h("div", {}, more)),
    read: () => {
      const out = {};
      for (const row of rows.children) {
        const [n, v] = row.querySelectorAll("input");
        if (n.value.trim()) out[n.value.trim()] = v.value;
      }
      return out;
    },
  };
}

export function editMCPServer(m, stdioOK) {
  const isNew = !m || !!m._new; // a ready-made one (openClawBridge) is new too
  m = m || { transport: "http", enabled: true, access: "admins" };
  const f = {
    name: h("input", { value: m.name || "", disabled: !isNew, spellcheck: "false", placeholder: "e.g. wiki", maxlength: "24" }),
    label: h("input", { value: m.label || "", maxlength: "60", placeholder: "e.g. Company wiki" }),
    transport: h("select", {},
      h("option", { value: "http" }, "Streamable HTTP (current MCP servers)"),
      h("option", { value: "sse" }, "HTTP + SSE (older MCP servers)"),
      stdioOK || m.transport === "stdio" ? h("option", { value: "stdio" }, "A program this server starts (stdio)") : null),
    url: h("input", { value: m.url || "", spellcheck: "false", placeholder: "https://host/mcp" }),
    command: h("input", { value: m.command || "", spellcheck: "false", placeholder: "e.g. npx" }),
    args: h("input", { value: (m.args || []).join(" "), spellcheck: "false", placeholder: "e.g. -y @modelcontextprotocol/server-everything" }),
    enabled: h("input", { type: "checkbox", checked: !!m.enabled }),
    access: h("select", {}, h("option", { value: "admins" }, "Admins only"), h("option", { value: "everyone" }, "Everyone who can edit bots")),
    timeout: h("input", { type: "number", min: "5", max: "600", step: "5", value: m.timeout_sec || "", placeholder: "60 (default)" }),
  };
  f.transport.value = m.transport || "http";
  f.access.value = m.access === "everyone" ? "everyone" : "admins";
  const headers = pairsEditor(m.headers, "e.g. Authorization", "e.g. Bearer …");
  const env = pairsEditor(m.env, "e.g. API_TOKEN", "value");
  let allowed = new Set(m.tools || []);
  let toolBoxes = [];
  const toolsEl = h("div", { class: "stack-tight" }, h("p", { class: "subtle" },
    allowed.size ? `Only these tools: ${[...allowed].join(", ")}. Check the connection to change the list.` : "All of its tools. Check the connection to pick some."));
  const httpRows = h("div", { class: "stack" }, h("label", {}, "Address", f.url),
    h("div", { class: "stack-tight" }, h("span", {}, "Headers ", h("span", { class: "sub" }, "e.g. an API key; saved encrypted, never shown again")), headers.el));
  const stdioRows = h("div", { class: "stack" },
    h("div", { class: "grid-2" }, h("label", {}, "Program", f.command), h("label", {}, h("span", {}, "Arguments ", h("span", { class: "sub" }, "separated by spaces")), f.args)),
    h("div", { class: "stack-tight" }, h("span", {}, "Environment ", h("span", { class: "sub" }, "only these, plus PATH and HOME; saved encrypted")), env.el),
    h("p", { class: "subtle warn" }, "The program runs on this server with its rights. Only add programs you trust."));
  const showRows = () => { const st = f.transport.value === "stdio"; httpRows.hidden = st; stdioRows.hidden = !st; };
  f.transport.addEventListener("change", showRows);
  showRows();
  const status = h("div", { class: "subtle probe", role: "status" });
  const read = () => {
    const out = {
      name: f.name.value.trim(), label: f.label.value.trim(), transport: f.transport.value,
      enabled: f.enabled.checked, access: f.access.value, timeout_sec: Number(f.timeout.value) || 0,
      tools: toolBoxes.length ? toolBoxes.filter((x) => x.checked).map((x) => x.value) : [...allowed],
    };
    if (toolBoxes.length && out.tools.length === toolBoxes.length) out.tools = []; // all
    if (out.transport === "stdio") {
      out.command = f.command.value.trim();
      out.args = f.args.value.trim() ? f.args.value.trim().split(/\s+/) : [];
      out.env = env.read();
    } else {
      out.url = f.url.value.trim();
      out.headers = headers.read();
    }
    return out;
  };
  const check = async () => {
    status.replaceChildren("Connecting…");
    let r;
    try { r = await rpc("adminCheckMCPServer", read()); } catch (err) { r = { ok: false, error: err.message }; }
    if (!r.ok) { status.replaceChildren(h("p", { class: "warn" }, "Couldn't connect: " + r.error)); return; }
    const tools = r.tools || [];
    status.replaceChildren(h("p", {}, `Connected to ${r.server?.name || "the server"}${r.server?.version ? " " + r.server.version : ""}. ${tools.length} tool${tools.length === 1 ? "" : "s"}.`));
    toolBoxes = tools.map((t) => h("input", { type: "checkbox", value: t.name, checked: allowed.size ? allowed.has(t.name) : true }));
    toolsEl.replaceChildren(h("p", { class: "subtle" }, "Tools bots may use:"),
      ...tools.map((t, i) => h("label", { class: "pick-check" }, toolBoxes[i], h("span", {}, t.name, " ", h("span", { class: "subtle" }, t.description || "")))));
  };
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("adminDeleteMCPServer", { name: m.name });
    toast("MCP server deleted"); await showMCPServers();
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Check connection", () => check()), action(isNew ? "Add MCP server" : "Save", async () => {
    await rpc("adminSaveMCPServer", read());
    ed.dirty.clean();
    toast(isNew ? "MCP server added. Switch it on in a bot's editor." : "MCP server saved");
    await showMCPServers();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add an MCP server" : `Edit ${m.label || m.name}`,
    actions: acts,
    sections: [
      { id: "connection", label: "Connection", hint: "Where the server is, or the program to start.", summary: () => f.label.value.trim() || f.name.value.trim(),
        els: [h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Name ", h("span", { class: "sub" }, "short; part of its tools' names")), f.name), h("label", {}, "Label", f.label)),
          h("label", {}, "Kind", f.transport), httpRows, stdioRows, status] },
      { id: "use", label: "Use", hint: "Whether it's on, who may use it, and which of its tools.", summary: () => f.enabled.checked ? "On" : "Off",
        els: [h("label", { class: "pick-check" }, f.enabled, h("span", {}, "Switched on ", h("span", { class: "subtle" }, "off: bots keep it but don't get its tools"))),
          h("div", { class: "grid-2" },
            h("label", {}, h("span", {}, "Who can use it ", h("span", { class: "sub" }, "admins only: only admins can add it to bots, and its tools only run when an admin is talking")), f.access),
            h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds per tool call")), f.timeout)),
          toolsEl] },
    ],
  });
}

// codeFields: the bot editor's Code skill.
export function codeFields(b) {
  const on = h("input", { type: "checkbox", checked: !!b.code });
  const el = h("div", { class: "stack", hidden: !featureOn("code") }, h("p", { class: "section-label" }, "Code"),
    h("label", { class: "pick-check" }, on, h("span", {}, "Works in code sessions ", h("span", { class: "subtle" },
      "in a conversation with a code session, it can run commands, read and write files there, and keep the live session page's report. Its model needs to handle tools well."))));
  return { el, read: () => ({ code: on.checked }) };
}

export async function publishedDialog(all) {
  const res = await rpc("listPublished", { all });
  const list = res.published || [];
  const rows = list.map((x) => {
    const status = x.gone ? "No longer works (deleted)" : x.paused ? "Paused: public links are off"
      : x.kind === "code" ? "Live session page"
      : `Version ${x.version}${x.latest_version > x.version ? ` (newest is ${x.latest_version})` : ""}`;
    const down = h("button", { type: "button", class: "btn btn-danger-quiet" }, "Take down");
    down.onclick = async () => {
      if (!confirmInline(down, "Click again")) return;
      try { await rpc("unpublish", { id: x.id }); toast("Taken down"); await publishedDialog(all); } catch (err) { dialogError(err.message); }
    };
    const newer = !x.gone && x.latest_version > x.version && x.mine ? h("button", { type: "button", class: "btn btn-quiet", onclick: async () => {
      try { await rpc("updatePublished", { id: x.id, latest: true }); toast(`Now shows version ${x.latest_version}`); await publishedDialog(all); } catch (err) { dialogError(err.message); }
    } }, `Show version ${x.latest_version}`) : null;
    return h("li", { class: "pub-row" },
      h("div", { class: "pub-main" },
        h("strong", {}, x.title), " ",
        h("span", { class: "badge" + (x.visibility === "public" ? " warn-badge" : "") }, x.visibility === "public" ? "anyone with the link" : "signed-in people"),
        h("small", { class: "subtle" }, [(x.kind === "code" ? "" : x.project + (x.path ? " · " + x.path : "")), status, all ? "by " + (x.publisher || "?") : ""].filter(Boolean).join(" · "))),
      h("div", { class: "pub-acts" },
        x.gone ? null : h("button", { type: "button", class: "btn btn-quiet", onclick: () => copyText(shareURL(x), "the link") }, "Copy link"),
        x.gone ? null : h("a", { class: "btn btn-quiet", href: x.url, target: "_blank", rel: "noopener" }, "Open ↗"),
        newer, down));
  });
  dialog({
    title: all ? "Published links" : "My published links", wide: true,
    body: h("div", { class: "stack" },
      all ? h("p", { class: "subtle" }, "Everything published on this server. " + (res.public_links === false ? "Public links are turned off (Settings), so those are paused." : "Turn off public links under Settings to pause every public one at once.")) : null,
      list.length ? h("ul", { class: "pub-list" }, rows) : h("p", { class: "subtle" }, all ? "Nothing is published." : "You haven't published anything. Open an artifact and press Publish.")),
    actions: [action("Close", closeDialog)],
  });
}

export async function renderProjectPanel(panel, convId, cardMsgId, view) {
  const info = await loadProject(convId, view.msgId, view.tab === "preview");
  const p = info.project;
  const hist = info.history || [];
  const idx = hist.findIndex((x) => x.message_id === view.msgId);
  const prev = idx > 0 ? hist[idx - 1] : null;
  const latest = hist.at(-1);

  const versions = h("select", { "aria-label": "Version" }, hist.map((v) => h("option", { value: v.message_id, selected: v.message_id === view.msgId },
    `Version ${v.version}${v.message_id === cardMsgId ? " (this message)" : ""}${v === latest ? " · latest" : ""} · ${v.author}`)));
  versions.addEventListener("change", () => { view.msgId = versions.value; view.diff = false; renderProjectPanel(panel, convId, cardMsgId, view).catch(fail); });
  const tabs = h("div", { class: "seg proj-tabs", role: "tablist" },
    ["files", "preview"].filter((t) => t === "files" || info.preview).map((t) => h("button", {
      type: "button", role: "tab", class: "seg-btn" + (view.tab === t ? " on" : ""), "aria-selected": String(view.tab === t),
      onclick: () => { view.tab = t; renderProjectPanel(panel, convId, cardMsgId, view).catch(fail); },
    }, t === "files" ? "Files" : "Preview")));
  const bar = view.bare ? null : h("div", { class: "proj-bar" }, tabs, h("span", { class: "spacer" }),
    hist.length > 1 ? versions : h("span", { class: "subtle" }, `Version ${p.version}`));

  if (view.tab === "preview" && info.preview) {
    const url = previewURL(info.preview);
    const openLink = h("a", { class: "btn btn-quiet", href: url, target: "_blank", rel: "noopener noreferrer" }, "Open in a new tab ↗");
    const frame = h("iframe", { class: "proj-frame", src: url, title: `Preview of ${p.name}`,
      sandbox: "allow-scripts allow-forms allow-popups allow-modals allow-downloads", referrerpolicy: "no-referrer", loading: "lazy" });
    const sizes = [["", "Full width"], ["768px", "Tablet"], ["390px", "Phone"]];
    const sizeSel = h("div", { class: "seg proj-sizes" }, sizes.map(([w, label]) => h("button", { type: "button", class: "seg-btn" + (w === "" ? " on" : ""),
      onclick: (e) => { frame.style.maxWidth = w || ""; sizeSel.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.currentTarget)); } }, label)));
    panel.replaceChildren(bar,
      h("div", { class: "proj-bar" }, sizeSel, h("span", { class: "spacer" }),
        h("button", { type: "button", class: "btn btn-quiet", onclick: async () => { // a fresh link: they last 30 minutes
          const fresh = await loadProject(convId, view.msgId, true).catch(() => null);
          const next = fresh?.preview ? previewURL(fresh.preview) : url;
          frame.src = next; openLink.href = next;
        } }, "Reload"),
        openLink),
      h("div", { class: "proj-stage" }, frame),
      h("p", { class: "subtle proj-note" }, info.preview.separate
        ? "Runs in a sandbox on its own address: it can't see your Lounge account. The link works for 30 minutes; Reload gets a new one."
        : "Runs in a sandbox: it can't see your Lounge account. The link works for 30 minutes; Reload gets a new one."));
    return;
  }

  // Files: a list on the left, the selected file on the right.
  const changed = new Set([...(p.added || []), ...(p.changed || [])]);
  if (!view.path || !p.files.some((f) => f.path === view.path)) {
    view.path = (p.files.find((f) => changed.has(f.path) && !f.binary) || p.files.find((f) => /(^|\/)index\.html$/.test(f.path)) || p.files[0])?.path;
  }
  const list = h("ul", { class: "proj-files", role: "listbox", "aria-label": "Files" }, p.files.map((f) => {
    const depth = f.path.split("/").length - 1;
    return h("li", {}, h("button", {
      type: "button", role: "option", class: "proj-file" + (f.path === view.path ? " on" : ""), "aria-selected": String(f.path === view.path),
      style: depth ? `padding-left:${10 + depth * 12}px` : "", title: f.path,
      onclick: () => { view.path = f.path; view.diff = false; renderProjectPanel(panel, convId, cardMsgId, view).catch(fail); },
    }, h("span", { class: "name" }, depth ? f.path.slice(f.path.lastIndexOf("/") + 1) : f.path),
      p.added?.includes(f.path) ? h("span", { class: "chg add", title: "Added in this version" }, "new")
        : p.changed?.includes(f.path) ? h("span", { class: "chg", title: "Changed in this version" }, "changed") : null));
  }));
  // Folders as labels above their files.
  let lastDir = "";
  for (const li of [...list.children]) {
    const path = li.querySelector("button").title;
    const dir = path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
    if (dir && dir !== lastDir) li.before(h("li", { class: "proj-dir", style: `padding-left:${10 + (dir.split("/").length - 1) * 12}px` }, dir + "/"));
    lastDir = dir;
  }
  if (p.removed?.length) list.append(h("li", { class: "proj-removed" }, "Removed: " + p.removed.join(", ")));

  const viewer = h("div", { class: "proj-view" });
  panel.replaceChildren(...[bar, h("div", { class: "proj-body" }, list, viewer)].filter(Boolean));
  const f = p.files.find((x) => x.path === view.path);
  if (!f) { viewer.append(h("p", { class: "subtle" }, "No files.")); return; }
  const canDiff = prev && p.changed?.includes(f.path) && !f.binary;
  const copyBtn = h("button", { type: "button", class: "btn btn-quiet" }, "Copy");
  viewer.append(h("div", { class: "proj-bar file-bar" },
    h("strong", { class: "path" }, f.path), h("span", { class: "subtle" }, fmtSize(f.size)), h("span", { class: "spacer" }),
    canDiff ? h("label", { class: "pick-check diff-toggle" }, h("input", { type: "checkbox", checked: view.diff,
      onchange: (e) => { view.diff = e.target.checked; renderProjectPanel(panel, convId, cardMsgId, view).catch(fail); } }), h("span", {}, `Changes since version ${prev.version}`)) : null,
    f.binary ? null : copyBtn,
    h("a", { class: "btn btn-quiet", href: projectDownload(convId, view.msgId, "file", f.path), download: "" }, "Download")));
  const box = h("div", { class: "code-box" }, h("p", { class: "subtle" }, "Loading…"));
  viewer.append(box);
  const file = await loadFile(convId, view.msgId, f.path);
  if (file.binary) {
    box.replaceChildren(h("p", { class: "subtle" }, `A binary file (${fmtSize(f.size)}). Download it to open it.`));
    return;
  }
  copyBtn.onclick = async () => {
    try { await navigator.clipboard.writeText(file.text); toast("Copied " + f.path); } catch { toast("Couldn't copy (the browser said no).", true); }
  };
  if (view.diff && canDiff) {
    const before = await loadFile(convId, prev.message_id, f.path).catch(() => ({ text: "" }));
    box.replaceChildren(diffView(before.text || "", file.text));
    return;
  }
  box.replaceChildren(codeView(file.text, f.path));
}

// ---------------------------------------------------------------- code view

export const KEYWORDS = {
  js: "async await break case catch class const continue debugger default delete do else export extends false finally for from function if import in instanceof let new null of return static super switch this throw true try typeof undefined var void while with yield",
  py: "and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return self True try while with yield",
  go: "break case chan const continue default defer else fallthrough false for func go goto if import interface map nil package range return select struct switch true type var",
  sh: "case do done elif else esac export fi for function if in local return then until while echo exit set",
  css: "important inherit initial none auto",
  sql: "select from where insert into values update set delete create table index join left right inner outer on group by order having limit as and or not null primary key references",
  rb: "begin class def do else elsif end ensure false for if in module next nil not or rescue return self then true unless until when while yield",
  rs: "as async await break const continue crate else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while",
  java: "abstract boolean break byte case catch char class const continue default do double else enum extends false final finally float for if implements import instanceof int interface long new null package private protected public return short static super switch this throw throws true try void volatile while",
};
export const LANG = { js: "js", mjs: "js", cjs: "js", ts: "js", tsx: "js", jsx: "js", json: "js", py: "py", go: "go", sh: "sh", bash: "sh", zsh: "sh", css: "css", scss: "css",
  sql: "sql", rb: "rb", rs: "rs", java: "java", kt: "java", c: "java", h: "java", cpp: "java", cs: "java", php: "js", swift: "java", html: "html", htm: "html", xml: "html", svg: "html", vue: "html",
  md: "md", yml: "yaml", yaml: "yaml", toml: "yaml", ini: "yaml", env: "yaml", dockerfile: "sh" };

export function langOf(path) {
  const base = path.split("/").pop().toLowerCase();
  if (base === "dockerfile" || base === "makefile") return "sh";
  return LANG[base.includes(".") ? base.split(".").pop() : ""] || "";
}

// tokens splits code into [text, class] pairs: comments, strings, numbers,
// keywords and (for markup) tags. Small on purpose; good enough to read by.
export function tokens(code, lang) {
  const kw = KEYWORDS[lang] ? new Set(KEYWORDS[lang].split(" ")) : null;
  const parts = [];
  const hashComments = ["py", "sh", "rb", "yaml"].includes(lang);
  const res = [];
  if (lang === "css") res.push(/\/\*[\s\S]*?\*\//.source, /"[^"\n]*"|'[^'\n]*'/.source, /[\w-]+(?=\s*:[^:{;]*[;}\n])/.source, /#[\da-fA-F]{3,8}\b|-?\b\d+(?:\.\d+)?(?:px|rem|em|%|vh|vw|s|ms|deg)?\b/.source, /@[\w-]+/.source);
  else if (lang === "html") res.push(/<!--[\s\S]*?-->/.source, /<\/?[A-Za-z][\w:-]*|\/?>/.source, /"[^"\n]*"|'[^'\n]*'/.source, /\b[\w:-]+(?==)/.source);
  else if (lang === "md") res.push(/^#{1,6} .*$/m.source, /`[^`\n]+`/.source, /\*\*[^*\n]+\*\*/.source);
  else {
    if (hashComments) res.push(/#[^\n]*/.source);
    if (!hashComments || lang === "py") res.push(/\/\/[^\n]*|\/\*[\s\S]*?\*\//.source);
    if (lang === "sql") res.push(/--[^\n]*/.source);
    if (lang === "py") res.push(/"""[\s\S]*?"""|'''[\s\S]*?'''/.source);
    res.push(/"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|`(?:[^`\\]|\\.)*`/.source, /\b\d[\d_]*(?:\.\d+)?(?:e[+-]?\d+)?\b|\b0x[\da-f]+\b/.source, /\b[A-Za-z_$][\w$]*\b/.source);
  }
  if (!res.length) return [[code, ""]];
  const re = new RegExp(res.map((r) => `(${r})`).join("|"), lang === "sql" ? "gim" : "gm");
  let last = 0, mt;
  while ((mt = re.exec(code))) {
    if (mt[0] === "") { re.lastIndex++; continue; }
    if (mt.index > last) parts.push([code.slice(last, mt.index), ""]);
    const t = mt[0];
    let cls = "";
    if (lang === "css") cls = t.startsWith("/*") ? "c" : /^["']/.test(t) ? "s" : t.startsWith("@") ? "k" : /^(#|-?\d)/.test(t) ? "n" : "a";
    else if (lang === "html") cls = t.startsWith("<!--") ? "c" : /^<|>$/.test(t) ? "k" : /^["']/.test(t) ? "s" : "a";
    else if (lang === "md") cls = t.startsWith("#") ? "k" : t.startsWith("`") ? "s" : "a";
    else if (/^(\/\/|\/\*|#|--)/.test(t) && !(lang === "css" && t.startsWith("#"))) cls = "c";
    else if (/^("|'|`)/.test(t)) cls = "s";
    else if (/^\d|^0x/i.test(t)) cls = "n";
    else if (kw?.has(lang === "sql" ? t.toLowerCase() : t)) cls = "k";
    parts.push([t, cls]);
    last = mt.index + t.length;
  }
  if (last < code.length) parts.push([code.slice(last), ""]);
  return parts;
}

// codeView shows a file with line numbers and light highlighting.
export function codeView(text, path) {
  const lang = text.length > 300000 ? "" : langOf(path);
  const code = h("code", {});
  let line = h("span", { class: "ln" });
  const lines = [line];
  for (const [t, cls] of tokens(text.replace(/\n$/, ""), lang)) {
    const pieces = t.split("\n");
    pieces.forEach((piece, i) => {
      if (i > 0) { line = h("span", { class: "ln" }); lines.push(line); }
      if (piece) line.append(cls ? h("span", { class: "t-" + cls }, piece) : document.createTextNode(piece));
    });
  }
  for (const l of lines) { if (!l.childNodes.length) l.append("​"); code.append(l); }
  return h("pre", { class: "code", tabindex: "0" }, code);
}

// diffView shows what changed between two versions of a file, with three
// lines around each change.
export function diffView(a, b) {
  const x = a.replace(/\n$/, "").split("\n"), y = b.replace(/\n$/, "").split("\n");
  if (x.length * y.length > 4e6) return h("p", { class: "subtle" }, "This file is too long to compare here; download both versions to compare them.");
  const n = x.length, m = y.length;
  const dp = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) dp[i][j] = x[i] === y[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
  const ops = [];
  let i = 0, j = 0;
  while (i < n && j < m) {
    if (x[i] === y[j]) { ops.push([" ", x[i], i + 1, j + 1]); i++; j++; }
    else if (dp[i + 1][j] >= dp[i][j + 1]) { ops.push(["-", x[i], i + 1, null]); i++; }
    else { ops.push(["+", y[j], null, j + 1]); j++; }
  }
  while (i < n) { ops.push(["-", x[i], i + 1, null]); i++; }
  while (j < m) { ops.push(["+", y[j], null, j + 1]); j++; }
  const show = ops.map((o, k) => o[0] !== " " || ops.slice(Math.max(0, k - 3), k + 4).some((q) => q[0] !== " "));
  const code = h("code", {});
  let added = 0, removed = 0, gap = false;
  ops.forEach((o, k) => {
    if (o[0] === "+") added++;
    if (o[0] === "-") removed++;
    if (!show[k]) { if (!gap) { code.append(h("span", { class: "ln gap" }, "⋯")); gap = true; } return; }
    gap = false;
    code.append(h("span", { class: "ln" + (o[0] === "+" ? " add" : o[0] === "-" ? " del" : ""), dataset: { n: String(o[3] ?? o[2]) } }, (o[0] === " " ? "  " : o[0] + " ") + (o[1] || "​")));
  });
  return h("div", {}, h("p", { class: "subtle diff-sum" }, `${added} line${added === 1 ? "" : "s"} added, ${removed} removed`), h("pre", { class: "code diff", tabindex: "0" }, code));
}

// ---------------------------------------------------------------- adding files

// projectNamesHere lists projects seen in the loaded part of the conversation, latest first.
export function projectNamesHere() {
  const names = [];
  for (const m of [...state.msgs].reverse()) {
    const n = m.data?.project?.name;
    if (n && !names.includes(n)) names.push(n);
  }
  return names;
}

export function addFiles() {
  const c = state.current;
  if (!c) return;
  let chosen = []; // { file, path }
  const pickFiles = h("input", { type: "file", multiple: true, hidden: true });
  const pickFolder = h("input", { type: "file", multiple: true, hidden: true, webkitdirectory: "" });
  const list = h("ul", { class: "add-files" });
  const total = h("p", { class: "subtle" });
  const render = () => {
    list.replaceChildren(...chosen.slice(0, 200).map((x, i) => h("li", {}, h("span", { class: "name" }, x.path), h("span", { class: "subtle" }, fmtSize(x.file.size)),
      h("button", { type: "button", class: "icon-btn", "aria-label": "Remove " + x.path, onclick: () => { chosen.splice(i, 1); render(); } }, "×"))));
    const bytes = chosen.reduce((s, x) => s + x.file.size, 0);
    total.textContent = chosen.length ? `${chosen.length} file${chosen.length === 1 ? "" : "s"}, ${fmtSize(bytes)}` + (chosen.length === 1 && /\.zip$/i.test(chosen[0].path) ? " (unpacked into the project)" : "") : "Nothing chosen yet. A .zip is unpacked into the project.";
  };
  const take = (files) => {
    for (const file of files) {
      const path = file.webkitRelativePath || file.name;
      chosen = chosen.filter((x) => x.path !== path);
      chosen.push({ file, path });
    }
    render();
  };
  pickFiles.addEventListener("change", () => { take(pickFiles.files); pickFiles.value = ""; });
  pickFolder.addEventListener("change", () => { take(pickFolder.files); pickFolder.value = ""; });
  const names = projectNamesHere();
  const proj = h("select", {}, [...az(names).map((n) => h("option", { value: n }, n)), h("option", { value: "" }, names.length ? "A new project…" : "A new project")]);
  const newName = h("input", { placeholder: "e.g. portfolio-site", maxlength: "40", spellcheck: "false" });
  const newRow = h("label", {}, "Project name", newName);
  const syncProj = () => { newRow.hidden = proj.value !== ""; };
  proj.addEventListener("change", syncProj); syncProj();
  const note = h("textarea", { rows: "2", placeholder: "Optional: ask a bot about them (\"@dev fix the layout on phones\"). Without a message, nobody replies." });
  const drop = h("div", { class: "drop-zone" }, "Drop files or a folder here, or ",
    h("button", { type: "button", class: "link-btn", onclick: () => pickFiles.click() }, "choose files"), " / ",
    h("button", { type: "button", class: "link-btn", onclick: () => pickFolder.click() }, "a folder"), ".");
  drop.addEventListener("dragover", (e) => { e.preventDefault(); drop.classList.add("over"); });
  drop.addEventListener("dragleave", () => drop.classList.remove("over"));
  drop.addEventListener("drop", (e) => { e.preventDefault(); drop.classList.remove("over"); take(e.dataTransfer.files); });
  render();
  dialog({
    form: true,
    title: "Add files",
    body: h("div", { class: "stack" }, pickFiles, pickFolder,
      h("p", { class: "subtle" }, "Add code or a website for bots to work on. Files become a new version of the project; text files up to 1 MB, images and fonts up to 5 MB, 300 files."),
      drop, total, list,
      h("label", {}, "Project", proj), newRow, h("label", {}, "Message", note)),
    actions: [action("Add files", async () => {
      if (!chosen.length) throw new Error("Choose some files first.");
      const form = new FormData();
      form.append("conversation_id", c.id);
      form.append("project", proj.value || newName.value.trim());
      form.append("content", note.value.trim());
      form.append("paths", JSON.stringify(chosen.map((x) => x.path)));
      for (const x of chosen) form.append("files", x.file, x.file.name);
      const res = await fetch("/ui/projects/upload", { method: "POST", headers: { "X-Lounge": "1" }, body: form });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || `Upload failed (${res.status})`);
      closeDialog();
      toast(data.skipped?.length ? `Files added. Left out: ${data.skipped.slice(0, 4).join(", ")}${data.skipped.length > 4 ? "…" : ""}` : "Files added");
    }, "btn btn-primary")],
  });
}

// filesFields is the bot editor's "Files" section.
export function filesFields(b) {
  const keep = () => ({ files: b.files });
  if (!state.files.enabled) return { el: null, read: keep };
  const choices = [
    ["off", "Off", "The bot can show code in its messages, but doesn't make files."],
    ["blocks", "Writes files in its messages", "Works with any model. The bot writes each file in a code block named with its path; those become files people can open, download and preview."],
    ["tool", "Writes files with a tool", "Gives the bot write_files and read_file tools. Best for bigger projects. Needs a model that supports tool calling."],
    ["research", "Researches questions that need it", "Works with any model: for questions that need it, several searches, then the most useful pages are read" + (state.web.pages ? "" : " (once Admin → Web search allows reading pages)") + ", and the reply cites numbered sources. Slower: up to a minute or two. Anyone can also start a message with research: to ask for this."],
  ];
  const mode = h("select", { "aria-label": "Files" }, choices.map(([v, l]) => h("option", { value: v, selected: v === (b.files || "off") }, l)));
  const help = h("p", { class: "subtle" });
  const sync = () => { help.textContent = choices.find((c) => c[0] === mode.value)[2]; };
  mode.addEventListener("change", sync);
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Files"), h("label", {}, "Making files", mode), help,
      h("p", { class: "subtle" }, "The bot sees the current project's files when it replies. Previews of websites run sandboxed, away from people's accounts.")),
    read: () => ({ files: mode.value === "off" ? "" : mode.value }),
  };
}

// modelPicker: a drop-down of the models the backend has right now (for
// Ollama, the ones pulled on that machine), with a refresh button and
// "Other…" for typing a name. The text input stays the value that's saved.
// Every place that picks a backend and a model uses it, so ↻ is everywhere.
// defaultLabel: the first choice (value ""), e.g. "Choose a model…" where
// there's no backend default; onList(names): what the backend listed. With
// auto, it follows the backend drop-down, and hides while none is chosen.
export function modelPicker(backendSel, input, { auto = false, disabled = false, defaultLabel = "", onList = null } = {}) {
  const sel = h("select", { "aria-label": "Model" });
  const refresh = h("button", { type: "button", class: "btn btn-quiet btn-icon", title: "Ask the backend again", "aria-label": "Refresh the model list" }, "↻");
  const status = h("p", { class: "subtle model-status", role: "status" });
  const gb = (n) => n >= 1e9 ? (n / 1e9).toFixed(1) + " GB" : n >= 1e6 ? Math.round(n / 1e6) + " MB" : "";
  let seq = 0;
  const fill = (models, error) => {
    const info = backendInfo(backendSel.value);
    const cur = input.value.trim();
    const names = models.map((m) => m.name);
    onList?.(names);
    const opts = [h("option", { value: "" }, defaultLabel || (info?.default_model ? `Default (${info.default_model})` : "Backend default"))];
    for (const m of az(models, (x) => x.name)) {
      const extra = [m.parameter_size, m.quantization, gb(m.size)].filter(Boolean).join(" · ");
      opts.push(h("option", { value: m.name }, extra ? `${m.name}  (${extra})` : m.name));
    }
    if (cur && !names.includes(cur)) opts.push(h("option", { value: cur }, `${cur} (not on this backend now)`));
    opts.push(h("option", { value: "__other__" }, "Other… (type a name)"));
    sel.replaceChildren(...opts);
    sel.value = cur;
    input.hidden = true;
    status.title = error || "";
    status.textContent = error ? (/can't reach|connection refused|timeout|no such host/i.test(error) ? "Couldn't reach the backend to list its models; type a name, or try ↻." : `Couldn't list models: ${error}`) : models.length ? `${models.length} model${models.length === 1 ? "" : "s"} available.` :
      info?.kind === "test" ? "" : "The backend listed no models.";
    if (error && !models.length) { sel.value = "__other__"; input.hidden = false; }
  };
  const load = async (fresh) => {
    const my = ++seq;
    if (auto) el.hidden = !backendSel.value;
    if (!backendSel.value) return;
    const info = backendInfo(backendSel.value);
    // Show what we know at once (saved lists), then ask the backend.
    fill((info?.models || []).map((name) => ({ name })), "");
    if (info?.kind === "test") return;
    status.textContent = "Asking the backend for its models…";
    refresh.disabled = true;
    try {
      const r = await rpc("backendModels", { backend: backendSel.value, fresh });
      if (my === seq) fill(r.models || [], r.error || "");
    } catch (err) { if (my === seq) fill((info?.models || []).map((name) => ({ name })), err.message); }
    finally { refresh.disabled = disabled; }
  };
  sel.addEventListener("change", () => {
    if (sel.value === "__other__") { input.hidden = false; input.value = ""; input.focus(); return; }
    input.value = sel.value;
    input.hidden = true;
  });
  refresh.addEventListener("click", () => load(true));
  input.removeAttribute("list");
  if (disabled) sel.disabled = refresh.disabled = input.disabled = true;
  const el = h("div", { class: "stack-tight model-picker" }, h("div", { class: "row model-row" }, sel, refresh), input, status);
  if (auto) { // follows its backend drop-down by itself
    backendSel.addEventListener("change", () => load(false));
    load(false);
  }
  return { el, load, status: null };
}

// botGenerator: describe a bot and a model fills in the editor (nothing is
// saved until Create bot). It writes with the backend and model chosen below.
export function botGenerator({ f, prof, pic, toolBoxes }) {
  const desc = h("textarea", { rows: "3", maxlength: "2000", placeholder: "A cheerful Italian chef who teaches simple home cooking and tells stories about Naples" });
  const status = h("p", { class: "subtle", role: "status" });
  const btn = h("button", { type: "button", class: "btn btn-primary" }, "✨ Fill in from description");
  btn.addEventListener("click", async () => {
    if (!desc.value.trim()) { status.textContent = "Describe the bot first."; desc.focus(); return; }
    btn.disabled = true;
    status.textContent = "Writing the bot… (local models can take a minute)";
    try {
      const d = await rpc("draftBot", { description: desc.value.trim(), backend: f.backend.value, model: f.model.value.trim() });
      f.name.value = d.name;
      f.display.value = d.display_name;
      if (d.system_prompt) f.system.value = d.system_prompt;
      prof.set(d);
      pic.setAppearance(d.appearance || "");
      const want = new Set(d.tools || []);
      for (const l of toolBoxes) { const x = l.querySelector("input"); if (!x.disabled) x.checked = want.has(x.value); }
      status.textContent = `Filled in by ${d.backend}${d.model ? " · " + d.model : ""}. Check it over and change anything, then Create bot. Try again for another take.`;
      btn.textContent = "✨ Try again";
    } catch (err) {
      status.textContent = err.message;
    } finally { btn.disabled = false; }
  });
  return h("div", { class: "stack bot-generator" },
    h("p", { class: "section-label" }, "Start from a description"),
    h("label", {}, h("span", {}, "Describe the bot ", h("span", { class: "sub" }, "who it is, how it talks, what it's for")), desc),
    h("div", { class: "row" }, btn), status, templatePicker({ f, prof }));
}

// techniqueFields: for bots on an optillm proxy, which technique it applies.
export const OPTILLM_TECHNIQUES = [
  ["", "None", "Plain replies; optillm passes them through."],
  ["spl", "System prompt learning (spl)", "Learns problem-solving strategies from experience and adds the relevant ones to the prompt. Strategies live on the optillm server, shared by every bot that uses it."],
  ["memory", "Memory (memory)", "Keeps notes so long conversations stay on track."],
  ["spl&memory", "Prompt learning + memory", "Both of the above, one after the other."],
  ["re2", "Re-reading (re2)", "Reads the question twice before answering. Cheap and often helps."],
  ["cot_reflection", "Think, then check (cot_reflection)", "Reasons step by step, then reflects before the final answer. Slower."],
  ["leap", "Learn from mistakes (leap)", "Works out principles from examples before answering."],
  ["plansearch", "Plan search (plansearch)", "Tries several plans; good for code."],
  ["self_consistency", "Self-consistency", "Answers several ways and keeps the most consistent. Slower."],
  ["rto", "Round-trip check (rto)", "Checks its answer by working back to the question."],
  ["z3", "Solver (z3)", "Hands logic and maths to a solver."],
  ["moa", "Mixture of agents (moa)", "Combines several answers. Needs a backend that returns several at once (not Ollama or llama.cpp)."],
  ["__custom__", "Other…", "Any optillm slug or combination, e.g. re2&memory."],
];
export function techniqueFields(b, backendSel) {
  const known = OPTILLM_TECHNIQUES.some(([v]) => v === (b.technique || ""));
  const pick = h("select", { "aria-label": "Technique" }, az(OPTILLM_TECHNIQUES, ([, l]) => l, ([v]) => v === "" || v === "__custom__").map(([v, l]) => h("option", { value: v, selected: known ? v === (b.technique || "") : v === "__custom__" }, l)));
  const custom = h("input", { value: known ? "" : b.technique || "", placeholder: "re2&memory", spellcheck: "false", "aria-label": "optillm technique" });
  const learn = h("input", { type: "checkbox", checked: !!b.technique_learning });
  const learnRow = h("label", { class: "pick-check" }, learn, h("span", {}, "Let it learn new strategies from this bot's conversations ", h("span", { class: "subtle" }, "(spl_learning; otherwise it only uses what it has learned)")));
  const help = h("p", { class: "subtle" });
  const box = h("div", { class: "stack" }, h("p", { class: "section-label" }, "optillm technique"),
    h("label", {}, "Technique", pick), custom, help, learnRow);
  const value = () => pick.value === "__custom__" ? custom.value.trim().toLowerCase() : pick.value;
  const sync = () => {
    box.hidden = backendInfo(backendSel.value)?.kind !== "optillm";
    custom.hidden = pick.value !== "__custom__";
    help.textContent = OPTILLM_TECHNIQUES.find(([v]) => v === pick.value)[2];
    learnRow.hidden = !value().includes("spl");
  };
  pick.addEventListener("change", sync);
  custom.addEventListener("input", sync);
  backendSel.addEventListener("change", sync);
  sync();
  return {
    el: box,
    read: () => box.hidden ? { technique: b.technique || "", technique_learning: !!b.technique_learning }
      : { technique: value(), technique_learning: learn.checked && value().includes("spl") },
  };
}

// learningFields: the Lounge's own learning, reviewed by the bot's maker.
export function learningFields(b, isNew) {
  const on = h("input", { type: "checkbox", checked: !!b.learning });
  const direct = h("input", { type: "checkbox", checked: !!b.learn_direct });
  const directRow = h("label", { class: "pick-check" }, direct, h("span", {}, "Also from direct chats ", h("span", { class: "subtle" }, "(the lessons it suggests still come to you for review)")));
  const sync = () => { directRow.hidden = !on.checked; };
  on.addEventListener("change", sync);
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Learning"),
      h("label", { class: "pick-check" }, on, h("span", {}, "Learn from conversations ", h("span", { class: "subtle" }, "every so often it reads back a room conversation, and people can rate its replies 👍/👎; it suggests lessons for itself"))),
      directRow,
      h("p", { class: "subtle" }, "Suggested lessons wait for you (or an admin) to approve, edit or reject; approved ones go into its instructions for everyone it talks to."),
      !isNew ? h("div", { class: "row" }, action(b.lessons_pending ? `Review lessons (${b.lessons_pending} waiting)` : "Lessons…", async () => showLessons(b.name), "btn btn-quiet")) : null),
    read: () => ({ learning: on.checked, learn_direct: on.checked && direct.checked }),
  };
}

// showLessons: review what a bot has suggested, and what it already follows.
export async function showLessons(bot) {
  const r = await rpc("botLessons", { bot });
  const name = profileOf("bot", bot).name;
  const pending = r.lessons.filter((l) => l.status === "pending"), active = r.lessons.filter((l) => l.status === "active");
  const again = async (msg) => { if (msg) toast(msg); await refreshDirectory(); await showLessons(bot); };
  const row = (l) => {
    const text = h("textarea", { rows: "2", maxlength: "300" }, l.text);
    const acts = l.status === "pending"
      ? [action("Approve", async () => { await rpc("saveLesson", { bot, id: l.id, text: text.value, status: "active" }); await again("Lesson approved"); }, "btn btn-primary btn-sm"),
        action("Reject", async () => { await rpc("deleteLesson", { bot, id: l.id }); await again(); }, "btn btn-quiet btn-sm")]
      : [action("Save", async () => { await rpc("saveLesson", { bot, id: l.id, text: text.value, status: "active" }); await again("Lesson saved"); }, "btn btn-quiet btn-sm"),
        action("Remove", async () => { await rpc("deleteLesson", { bot, id: l.id }); await again(); }, "btn btn-danger-quiet btn-sm")];
    return h("div", { class: "lesson" }, text,
      h("div", { class: "lesson-foot" }, h("small", { class: "subtle" }, { reflection: "from a conversation", feedback: "from a rating", manual: "added by hand" }[l.source] || "", " · ", new Date(l.created_at).toLocaleDateString()),
        h("span", { class: "spacer" }), ...acts));
  };
  const add = h("textarea", { rows: "2", maxlength: "300", placeholder: "Add a lesson by hand, e.g. \"Use metric units.\"" });
  const status = h("p", { class: "subtle", role: "status" });
  dialog({
    title: `What ${name} has learned`,
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, r.learning ? `${name} suggests lessons from room conversations${r.learn_direct ? " and direct chats" : ""} and from ratings. ` : `Learning is off for ${name}; lessons you keep here still apply. `,
        `Ratings so far: 👍 ${r.up} · 👎 ${r.down}.`),
      h("p", { class: "section-label" }, `Waiting for review (${pending.length})`),
      pending.length ? h("div", { class: "lessons" }, pending.map(row)) : h("p", { class: "subtle" }, "Nothing waiting."),
      h("p", { class: "section-label" }, `In use (${active.length})`),
      active.length ? h("div", { class: "lessons" }, active.map(row)) : h("p", { class: "subtle" }, "None yet."),
      h("div", { class: "stack-tight lesson-add" }, add, action("Add lesson", async () => { await rpc("saveLesson", { bot, text: add.value }); await again("Lesson added"); }, "btn btn-quiet btn-sm")),
      status),
    actions: r.learning ? [action("Learn now", async () => {
      status.textContent = "Reading back recent conversations…";
      const res = await rpc("learnNow", { bot });
      await again(res.suggested ? `${res.suggested} new lesson${res.suggested === 1 ? "" : "s"} to review` : "Nothing new to learn right now");
    })] : [],
  });
}

// accessFields is the bot editor's "Who can use it" section. Admins can
// also share with groups. New bots people make for themselves start private.
export function accessFields(b, isNew) {
  const a = b.access || {};
  const startPrivate = isNew && !state.me.is_admin;
  const restricted = startPrivate || !!a.restricted;
  const mode = h("select", { "aria-label": "Who can use it" },
    h("option", { value: "everyone", selected: !restricted }, "Everyone"),
    h("option", { value: "some", selected: restricted }, "Only the people and groups I pick"));
  const users = new Set(a.users || []), groups = new Set(a.groups || []);
  const me = state.me.id;
  const people = [...state.users.values()].filter((u) => u.id !== me && u.id !== b.owner).sort((x, y) => (x.display_name || x.id).localeCompare(y.display_name || y.id));
  const peopleBoxes = people.map((u) => h("label", { class: "pick-check" },
    h("input", { type: "checkbox", value: u.id, checked: users.has(u.id) }), avatar("user", u.id, "sm"), h("span", {}, u.display_name || u.id, " ", h("span", { class: "subtle" }, "@" + u.id))));
  const filter = h("input", { type: "search", placeholder: "Find people", "aria-label": "Find people" });
  filter.addEventListener("input", () => {
    const q = filter.value.trim().toLowerCase();
    for (const l of peopleBoxes) l.hidden = q && !l.textContent.toLowerCase().includes(q);
  });
  const groupBox = h("div", { class: "stack-tight" });
  let groupBoxes = [];
  if (state.me.is_admin) {
    rpc("adminGroups").then((r) => {
      groupBoxes = (r.groups || []).map((g) => h("label", { class: "pick-check" },
        h("input", { type: "checkbox", value: g.id, checked: groups.has(g.id) }), h("span", {}, g.name, " ", h("span", { class: "subtle" }, `${g.members.length} ${g.members.length === 1 ? "person" : "people"}`))));
      groupBox.replaceChildren(h("strong", {}, "Groups"), ...(groupBoxes.length ? groupBoxes : [h("span", { class: "subtle" }, "No groups yet (Admin → Groups).")]));
    }).catch(() => {});
  }
  const owner = b.owner && b.owner !== me ? ` its maker (@${b.owner}),` : "";
  const note = h("p", { class: "subtle" });
  const picks = h("div", { class: "stack access-picks" }, groupBox,
    h("strong", {}, "People"), people.length > 8 ? filter : null,
    h("div", { class: "access-people" }, peopleBoxes.length ? peopleBoxes : h("span", { class: "subtle" }, "No one else has an account yet.")));
  const sync = () => {
    const some = mode.value === "some";
    picks.hidden = !some;
    note.textContent = some
      ? `Only you,${owner} admins, and the people and groups ticked below can see it, talk to it, add it to rooms or make it reply. In a room, others still see what it says.`
      : "Everyone can see it, talk to it and add it to rooms.";
  };
  mode.addEventListener("change", sync);
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Who can use it"), h("label", {}, "Shared with", mode), note, picks),
    read: () => mode.value === "everyone" ? { access: { restricted: false } } : {
      access: {
        restricted: true,
        users: peopleBoxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value),
        // Groups this editor couldn't load (not an admin) are kept as they were.
        groups: state.me.is_admin && groupBoxes.length ? groupBoxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value) : [...groups],
      },
    },
  };
}

// --- admin: groups, for sharing bots

export async function showGroups() {
  const res = await rpc("adminGroups");
  const list = res.groups || [];
  dialog({
    title: "Groups",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Groups are for sharing bots with several people at once: in a bot's settings, under Who can use it, tick the groups. Bots shared with everyone don't need them."),
      list.length ? h("div", { class: "pick-list" }, list.map((g) => h("button", { class: "pick", type: "button", onclick: () => editGroup(g) },
        h("span", { class: "room-glyph" }, "👥"),
        h("span", { class: "who" }, h("strong", {}, g.name),
          h("small", {}, `${g.members.length} ${g.members.length === 1 ? "person" : "people"}` + (g.bots?.length ? ` · ${g.bots.length} bot${g.bots.length === 1 ? "" : "s"}: ${g.bots.map((n) => state.bots.get(n)?.display_name || n).join(", ")}` : " · no bots yet"))))))
        : h("p", {}, "No groups yet.")),
    actions: [action("New group", async () => editGroup(null), "btn btn-primary")],
  });
}

export function editGroup(g) {
  const isNew = !g;
  g = g || { name: "", members: [] };
  const name = h("input", { value: g.name, maxlength: "80", placeholder: "Family" });
  const members = new Set(g.members);
  const boxes = [...state.users.values()].sort((x, y) => (x.display_name || x.id).localeCompare(y.display_name || y.id)).map((u) => h("label", { class: "pick-check" },
    h("input", { type: "checkbox", value: u.id, checked: members.has(u.id) }), avatar("user", u.id, "sm"), h("span", {}, u.display_name || u.id, " ", h("span", { class: "subtle" }, "@" + u.id))));
  const acts = [];
  if (!isNew) acts.push(action("Delete group", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("adminDeleteGroup", { id: g.id });
    await refreshDirectory(); toast("Group deleted"); await showGroups();
  }, "btn btn-danger-quiet"), h("span", { class: "spacer" }));
  acts.push(action(isNew ? "Create group" : "Save group", async () => {
    await rpc("adminSaveGroup", { id: g.id || "", name: name.value.trim(), members: boxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value) });
    ed.dirty.clean();
    await refreshDirectory(); toast(isNew ? "Group created" : "Group saved"); await showGroups();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "New group" : `Edit ${g.name}`,
    actions: acts,
    sections: [{ id: "group", label: "Group", hint: "A group of people, for sharing bots and code sessions.",
      els: [h("label", {}, "Name", name),
        !isNew && g.bots?.length ? h("p", { class: "subtle" }, "Opens: " + g.bots.map((n) => state.bots.get(n)?.display_name || n).join(", ") + ". Deleting the group takes it off those bots.") : null,
        h("p", { class: "section-label" }, "People"), h("div", { class: "access-people" }, boxes)] }],
  });
  name.focus();
}

// webFields is the bot editor's "Web search" section.
export function webFields(b) {
  const keep = () => ({ web_search: b.web_search, web_only: !!b.web_only });
  if (!state.web.ready || !featureOn("web_search")) return { el: null, read: keep };
  const choices = [
    ["off", "Off", "The bot answers from what its model knows."],
    ["auto", "Looks things up when a question needs it", "Works with any model. For messages that look like questions, the bot's model is asked (a short extra call) whether a search would help; if so, the results go to the bot with its reply."],
    ["tool", "Searches when its model decides to", "Gives the bot a web_search tool" + (state.web.pages ? " and a tool to read pages" : "") + ". Needs a model that supports tool calling."],
    ["research", "Researches questions that need it", "Works with any model: for questions that need it, several searches, then the most useful pages are read" + (state.web.pages ? "" : " (once Admin → Web search allows reading pages)") + ", and the reply cites numbered sources. Slower: up to a minute or two. Anyone can also start a message with research: to ask for this."],
  ];
  const mode = h("select", { "aria-label": "Web search" }, choices.map(([v, l]) => h("option", { value: v, selected: v === (b.web_search || "off") }, l)));
  const help = h("p", { class: "subtle" });
  const only = h("input", { type: "checkbox", checked: !!b.web_only });
  const onlyRow = h("label", { class: "pick-check" }, only, h("span", {}, "Answer facts only from what it finds ",
    h("span", { class: "subtle" }, "When the search finds nothing that answers the question, the bot says it couldn't find it instead of answering from memory. Small talk is unaffected.")));
  const sync = () => { help.textContent = choices.find((c) => c[0] === mode.value)[2]; onlyRow.hidden = mode.value === "off"; };
  mode.addEventListener("change", sync);
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Web search"), h("label", {}, "Looking things up", mode), help, onlyRow,
      h("p", { class: "subtle" }, "Searches go to the search service the admin set up, with words from the conversation. Replies show what was searched and the sources.")),
    read: () => ({ web_search: mode.value === "off" ? "" : mode.value, web_only: mode.value !== "off" && only.checked }),
  };
}

// --- admin: web search service

export async function showWebSearch() {
  const res = await rpc("adminWebSearch");
  const c = res.settings || { provider: "searxng", results: 5, safe_search: "moderate", timeout_seconds: 15, pages: true };
  const f = {
    provider: h("select", {}, az([["searxng", "SearXNG (self-hosted, free)"], ["brave", "Brave Search API"], ["tavily", "Tavily"]], ([, l]) => l)
      .map(([v, l]) => h("option", { value: v, selected: v === c.provider }, l))),
    url: h("input", { value: c.url || "", placeholder: "http://172.21.5.95:8080", spellcheck: "false" }),
    key: h("input", { type: "password", autocomplete: "off", placeholder: c.has_api_key ? "unchanged" : "" }),
    results: h("input", { type: "number", min: "1", max: "10", value: c.results || 5 }),
    safe: h("select", {}, [["off", "Off"], ["moderate", "Moderate"], ["strict", "Strict"]].map(([v, l]) => h("option", { value: v, selected: v === c.safe_search }, l))),
    lang: h("input", { value: c.language || "", placeholder: "e.g. en (empty = any)", maxlength: "10" }),
    pages: h("input", { type: "checkbox", checked: !!c.pages }),
    checkLinks: h("input", { type: "checkbox", checked: !c.no_link_check }),
    timeout: h("input", { type: "number", min: "2", max: "120", value: c.timeout_seconds || 15 }),
    query: h("input", { placeholder: "a test search, e.g. weather in Seattle" }),
  };
  const urlRow = h("label", {}, h("span", {}, "SearXNG address ", h("span", { class: "sub" }, "its settings.yml needs json under search → formats")), f.url);
  const keyRow = h("label", {}, "API key", f.key);
  const providerHelp = h("p", { class: "subtle" });
  const sync = () => {
    const p = f.provider.value;
    urlRow.hidden = p !== "searxng";
    keyRow.hidden = p === "searxng";
    providerHelp.textContent = { searxng: "A free metasearch engine you run yourself (e.g. the searxng/searxng Docker image). Nothing leaves your network except the searches themselves.",
      brave: "A paid API with a free tier; get a key at api-dashboard.search.brave.com.", tavily: "A search API made for AI; get a key at tavily.com." }[p];
  };
  f.provider.addEventListener("change", sync);
  sync();
  const out = h("div", { class: "test-results", role: "status" });
  const read = () => ({ provider: f.provider.value, url: f.url.value.trim(), api_key: f.key.value.trim(), results: Number(f.results.value) || 5,
    safe_search: f.safe.value, language: f.lang.value.trim(), pages: f.pages.checked, timeout_seconds: Number(f.timeout.value) || 15, no_link_check: !f.checkLinks.checked });
  const acts = [];
  if (res.configured) acts.push(action("Turn off", async () => {
    if (!confirmInline(acts[0], "Click again to turn off")) return;
    await rpc("adminSaveWebSearch", { clear: true });
    await refreshDirectory(); closeDialog(); toast("Web search turned off");
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Test search", async () => {
    out.replaceChildren("Searching…");
    const r = await rpc("adminTestWebSearch", { ...read(), query: f.query.value.trim() });
    if (!r.ok) { out.replaceChildren(h("p", { class: "form-error" }, "Couldn't search: " + r.error)); return; }
    out.replaceChildren(h("p", {}, `${r.results.length} result${r.results.length === 1 ? "" : "s"}:`),
      h("ol", {}, r.results.map((x) => h("li", {}, h("strong", {}, x.title), h("br"), h("small", {}, x.url)))));
  }), action("Save", async () => {
    await rpc("adminSaveWebSearch", read());
    ed.dirty.clean();
    await refreshDirectory(); closeDialog(); toast("Web search saved. Turn it on per bot in the bot's settings.");
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: "Web search",
    actions: acts,
    what: "settings",
    sections: [
      { id: "service", label: "Search service", hint: "Lets bots look things up on the web. After saving, turn it on for each bot under Web search in its settings. The switch under Settings turns it off for everyone.",
        summary: () => f.provider.selectedOptions[0]?.textContent.split(" (")[0] || "",
        els: [h("label", {}, "Search service", f.provider), providerHelp, urlRow, keyRow,
          h("div", { class: "grid-2" }, h("label", {}, "Results per search", f.results), h("label", {}, "Safe search", f.safe)),
          h("div", { class: "grid-2" }, h("label", {}, "Language", f.lang), h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds")), f.timeout))] },
      { id: "pages", label: "Pages & links", hint: "Opening result pages, and checking the links bots write.",
        els: [h("label", { class: "pick-check" }, f.pages, h("span", {}, "Bots may also open result pages ", h("span", { class: "subtle" }, "public pages only; addresses on your network are always refused"))),
          h("label", { class: "pick-check" }, f.checkLinks, h("span", {}, "Check links in bots' replies ", h("span", { class: "subtle" }, "links that didn't come from a search are opened briefly to see if they exist; ones that don't are marked")))] },
      { id: "test", label: "Test", hint: "Try a search with the settings on screen (nothing is saved).", els: [h("div", { class: "pw-row" }, f.query), out] },
    ],
  });
}
