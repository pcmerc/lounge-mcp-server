// Lounge — a code session linked to a folder on this computer
// (chat/code_sync.go is the session's side).
//
// Chrome and Edge let a page open a folder you pick (the File System Access
// API). The Lounge copies it into the session, and from then on compares
// three things: the folder, the session's workspace, and how both looked
// when they last matched (the "baseline", kept in this browser). A file
// that changed only in the session can be written to the folder; one that
// changed only in the folder can be sent to the session; one that changed
// in both is a conflict, and you choose. Nothing is overwritten without
// that, unless you turn on automatic syncing (conflicts still wait).
//
// Other browsers: upload a folder, and download the changed files as a .tar
// to unpack over it.

import {
  fail, h, rpc, state, toast
} from "./app.js";
import {
  action, confirmInline
} from "./dialogs.js";
import {
  renderCodePanel
} from "./code.js";

export const canLinkFolders = () => typeof window.showDirectoryPicker === "function";

const SKIP_DIRS = new Set([".git", "node_modules", ".venv", "venv", "__pycache__", ".mypy_cache", ".pytest_cache", ".next", ".turbo", ".gradle", ".idea"]);
const SKIP_FILES = new Set([".DS_Store", "Thumbs.db"]);
const MAX_FILES = 20000, MAX_FILE = 50 << 20, MAX_TOTAL = 300 << 20;

// ---------------------------------------------------------------- remembering links (IndexedDB)

function db() {
  return new Promise((ok, no) => {
    let req;
    try { req = indexedDB.open("lounge-folders", 1); } catch (err) { no(err); return; }
    req.onupgradeneeded = () => req.result.createObjectStore("links");
    req.onsuccess = () => ok(req.result);
    req.onerror = () => no(req.error);
  });
}
async function idb(mode, fn) {
  const d = await db();
  return new Promise((ok, no) => {
    const tx = d.transaction("links", mode);
    const r = fn(tx.objectStore("links"));
    tx.oncomplete = () => ok(r?.result);
    tx.onerror = () => no(tx.error);
  });
}
const links = new Map(); // conversation → link (cached)
export async function linkOf(convId) {
  if (links.has(convId)) return links.get(convId);
  let l = null;
  try { l = (await idb("readonly", (s) => s.get(convId))) || null; } catch { /* no storage */ }
  links.set(convId, l);
  return l;
}
async function saveLink(convId, l) {
  links.set(convId, l);
  try { await idb("readwrite", (s) => s.put(l, convId)); } catch { /* kept for this page only */ }
}
async function dropLink(convId) {
  links.delete(convId);
  try { await idb("readwrite", (s) => s.delete(convId)); } catch { /* fine */ }
}

// ---------------------------------------------------------------- reading the folder

async function sha256(buf) {
  const d = new Uint8Array(await crypto.subtle.digest("SHA-256", buf));
  return [...d].map((b) => b.toString(16).padStart(2, "0")).join("");
}

// walk: every file under a folder handle → Map(path → {file, handle}).
async function walk(dir, prefix = "", out = new Map(), notes = []) {
  for await (const [name, entry] of dir.entries()) {
    const p = prefix + name;
    if (entry.kind === "directory") {
      if (!SKIP_DIRS.has(name)) await walk(entry, p + "/", out, notes);
      continue;
    }
    if (SKIP_FILES.has(name)) continue;
    if (out.size >= MAX_FILES) throw new Error(`That folder has more than ${MAX_FILES.toLocaleString()} files; pick a smaller one.`);
    out.set(p, { handle: entry });
  }
  return out;
}

// localState: the folder's files with hashes (re-hashing only files whose
// size or time changed since last time).
async function localState(link) {
  const files = await walk(link.handle);
  const cache = link.cache || {};
  const out = new Map(), next = {};
  let total = 0;
  const skipped = [];
  for (const [p, e] of files) {
    const f = await e.handle.getFile();
    if (f.size > MAX_FILE) { skipped.push(p); continue; }
    total += f.size;
    const c = cache[p];
    const hash = c && c.size === f.size && c.mtime === f.lastModified ? c.hash : await sha256(await f.arrayBuffer());
    next[p] = { size: f.size, mtime: f.lastModified, hash };
    out.set(p, { hash, size: f.size, file: f });
  }
  if (total > MAX_TOTAL) throw new Error(`That folder is over ${MAX_TOTAL >> 20} MB (without node_modules, .git and the like); pick a smaller one.`);
  link.cache = next;
  return { files: out, skipped };
}

// ---------------------------------------------------------------- tar (to send files)

const enc = new TextEncoder();
function tarHeader(name, size, mode) {
  const b = new Uint8Array(512);
  let nm = name, prefix = "";
  if (enc.encode(name).length > 100) {
    const cut = name.lastIndexOf("/", 155);
    if (cut < 0 || enc.encode(name.slice(cut + 1)).length > 100) return null; // too long for tar
    prefix = name.slice(0, cut);
    nm = name.slice(cut + 1);
  }
  const put = (s, off, len) => b.set(enc.encode(s).subarray(0, len), off);
  const oct = (n, w) => n.toString(8).padStart(w, "0");
  put(nm, 0, 100); put(oct(mode, 7), 100, 8); put(oct(0, 7), 108, 8); put(oct(0, 7), 116, 8);
  put(oct(size, 11), 124, 12); put(oct(Math.floor(Date.now() / 1000), 11), 136, 12);
  b.fill(32, 148, 156); b[156] = 48; put("ustar", 257, 6); put("00", 263, 2); put(prefix, 345, 155);
  put(oct(b.reduce((a, c) => a + c, 0), 6) + "\0 ", 148, 8);
  return b;
}
// makeTar: [{path, data: Blob|ArrayBuffer, mode}] → Blob.
async function makeTar(entries) {
  const parts = [];
  for (const e of entries) {
    const data = e.data instanceof Blob ? e.data : new Blob([e.data]);
    const head = tarHeader(e.path, data.size, e.mode || 0o644);
    if (!head) continue;
    parts.push(head, data);
    if (data.size % 512) parts.push(new Uint8Array(512 - (data.size % 512)));
  }
  parts.push(new Uint8Array(1024));
  return new Blob(parts, { type: "application/x-tar" });
}

async function upload(convId, blob, folder, first) {
  const r = await fetch(`/ui/code/${encodeURIComponent(convId)}/upload?folder=${encodeURIComponent(folder || "")}${first ? "&first=1" : ""}`,
    { method: "POST", headers: { "X-Lounge": "1", "Content-Type": "application/x-tar" }, body: blob });
  const d = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(d.error || "Couldn't send the files.");
  return d;
}

async function remoteFile(convId, p) {
  const r = await fetch(`/ui/code/${encodeURIComponent(convId)}/raw?path=${encodeURIComponent(p)}`, { headers: { "X-Lounge": "1" } });
  if (!r.ok) throw new Error(`Couldn't get ${p}: ${(await r.text()).trim()}`);
  return r.blob();
}

async function remoteState(convId) {
  const r = await rpc("codeHashes", { conversation_id: convId });
  return new Map((r.files || []).map((f) => [f.path, f]));
}

// ---------------------------------------------------------------- comparing

// compare → { toFolder, toSession, conflicts } of {path, del} (del: the other
// side deleted it).
function compare(base, local, remote) {
  const out = { toFolder: [], toSession: [], conflicts: [], same: 0 };
  const paths = new Set([...Object.keys(base), ...local.keys(), ...remote.keys()]);
  for (const p of [...paths].sort()) {
    const b = base[p] || null, l = local.get(p)?.hash || null, r = remote.get(p)?.hash || null;
    if (l === r) { out.same += l ? 1 : 0; continue; }
    if (l === b) out.toFolder.push({ path: p, del: !r });
    else if (r === b) out.toSession.push({ path: p, del: !l });
    else out.conflicts.push({ path: p, localDel: !l, remoteDel: !r });
  }
  return out;
}

// baselineOf: where both sides now agree.
function baselineOf(local, remote) {
  const base = {};
  for (const [p, r] of remote) if (local.get(p)?.hash === r.hash) base[p] = r.hash;
  return base;
}

// ---------------------------------------------------------------- writing

async function dirFor(root, p, create) {
  const parts = p.split("/");
  const name = parts.pop();
  let d = root;
  for (const seg of parts) d = await d.getDirectoryHandle(seg, { create });
  return [d, name];
}

async function writeLocal(link, convId, items) {
  const done = [];
  for (const it of items) {
    if (it.del) {
      try { const [d, name] = await dirFor(link.handle, it.path, false); await d.removeEntry(name); } catch { /* already gone */ }
    } else {
      const blob = await remoteFile(convId, it.path);
      const [d, name] = await dirFor(link.handle, it.path, true);
      const fh = await d.getFileHandle(name, { create: true });
      const w = await fh.createWritable();
      await w.write(blob);
      await w.close();
    }
    done.push(it.path);
  }
  return done;
}

async function sendToSession(link, convId, local, items, first = false) {
  const put = items.filter((i) => !i.del).map((i) => ({ path: i.path, data: local.get(i.path).file }));
  const dels = items.filter((i) => i.del).map((i) => i.path);
  if (put.length) {
    for (let i = 0; i < put.length;) { // batches under the upload limit
      let size = 0, j = i;
      while (j < put.length && (j === i || size + put[j].data.size < 200 << 20)) size += put[j++].data.size;
      await upload(convId, await makeTar(put.slice(i, j)), link.name, first && i === 0);
      i = j;
    }
  }
  if (dels.length) await rpc("codeDeleteFiles", { conversation_id: convId, paths: dels });
}

async function permitted(link, ask) {
  if (!link.handle?.queryPermission) return false;
  const opts = { mode: "readwrite" };
  if ((await link.handle.queryPermission(opts)) === "granted") return true;
  return ask ? (await link.handle.requestPermission(opts)) === "granted" : false;
}

// ---------------------------------------------------------------- linking

// pickFolder asks for a folder (needs a click).
export async function pickFolder() {
  const handle = await window.showDirectoryPicker({ mode: "readwrite", id: "lounge-code" });
  return { handle, name: handle.name };
}

// sendFolder copies a just-linked folder into the session (it's the
// starting point), and remembers the link.
export async function sendFolder(convId, picked, onStatus = () => {}) {
  const link = { handle: picked.handle, name: picked.name, base: {}, auto: false, cache: {} };
  onStatus("Reading the folder…");
  const { files, skipped } = await localState(link);
  const items = [...files.keys()].map((p) => ({ path: p }));
  onStatus(`Sending ${items.length.toLocaleString()} files…`);
  await sendToSession(link, convId, files, items, true);
  const remote = await remoteState(convId);
  link.base = baselineOf(files, remote);
  link.linkedAt = Date.now();
  await saveLink(convId, link);
  return { files: items.length, skipped };
}

// ---------------------------------------------------------------- syncing

const busy = new Set();
// syncNow compares and (auto, or when told) applies the side that changed.
export async function syncNow(convId, { apply = null, auto = false } = {}) {
  const link = await linkOf(convId);
  if (!link?.handle || busy.has(convId)) return null;
  busy.add(convId);
  try {
    if (!(await permitted(link, !auto))) return { needsPermission: true, link };
    const [{ files: local }, remote] = await Promise.all([localState(link), remoteState(convId)]);
    let diff = compare(link.base || {}, local, remote);
    const doFolder = apply === "folder" || apply === "both" || (auto && link.auto);
    const doSession = apply === "session" || apply === "both" || (auto && link.auto);
    let wrote = 0, sent = 0;
    if (doFolder && diff.toFolder.length) wrote = (await writeLocal(link, convId, diff.toFolder)).length;
    if (doSession && diff.toSession.length) { await sendToSession(link, convId, local, diff.toSession); sent = diff.toSession.length; }
    // Files that match on both sides become the baseline; gone on both is
    // gone. (Files that differ keep theirs: it says which side changed.)
    const settle = (l, r) => {
      link.base = { ...(link.base || {}), ...baselineOf(l, r) };
      for (const p of Object.keys(link.base)) if (!l.has(p) && !r.has(p)) delete link.base[p];
    };
    if (wrote || sent) {
      const [{ files: l2 }, r2] = await Promise.all([localState(link), remoteState(convId)]);
      settle(l2, r2);
      diff = compare(link.base, l2, r2);
    } else settle(local, remote);
    link.checkedAt = Date.now();
    await saveLink(convId, link);
    if (wrote) toast(`Wrote ${wrote} file${wrote === 1 ? "" : "s"} to ${link.name}`);
    if (sent) toast(`Sent ${sent} file${sent === 1 ? "" : "s"} from ${link.name} to the session`);
    return { link, diff, wrote, sent };
  } finally {
    busy.delete(convId);
  }
}

// resolve a conflict: keep one side's version.
async function resolve(convId, c, keep) {
  const link = await linkOf(convId);
  if (!(await permitted(link, true))) throw new Error("The Lounge needs permission to change the folder.");
  if (keep === "session") await writeLocal(link, convId, [{ path: c.path, del: c.remoteDel }]);
  else {
    const { files } = await localState(link);
    await sendToSession(link, convId, files, [{ path: c.path, del: c.localDel }]);
  }
  delete link.base[c.path];
  await saveLink(convId, link);
}

// Automatic syncing: after the session's files change, and when the
// folder changes (checked every few seconds while the conversation is open).
let autoTimer = null, pollTimer = null, lastSeen = "";
export function onSessionChanged(convId) {
  clearTimeout(autoTimer);
  autoTimer = setTimeout(async () => {
    const l = await linkOf(convId);
    if (l?.auto) syncNow(convId, { auto: true }).then(refreshTab).catch(() => {});
  }, 1500);
}
export async function watchFolder(convId) {
  clearInterval(pollTimer);
  const l = await linkOf(convId);
  if (!l?.auto || !l.handle) return;
  pollTimer = setInterval(async () => {
    if (document.hidden || state.current?.id !== convId) return;
    const link = await linkOf(convId);
    if (!link?.auto || !(await permitted(link, false))) return;
    try {
      const files = await walk(link.handle);
      let sig = "";
      for (const [p, e] of files) { const f = await e.handle.getFile(); sig += p + f.size + ":" + f.lastModified + ";"; }
      if (sig !== lastSeen) { lastSeen = sig; syncNow(convId, { auto: true }).then(refreshTab).catch(() => {}); }
    } catch { /* the folder moved or permission went: the tab says so */ }
  }, 4000);
}

function refreshTab(r) {
  if (r && (r.wrote || r.sent) && state.art?.mode === "code" && state.art.tab === "folder") renderCodePanel().catch(() => {});
}

// ---------------------------------------------------------------- the "Your folder" tab

export async function folderTab(a) {
  const link = await linkOf(a.convId);
  const box = h("div", { class: "art-msg stack folder-tab" });
  if (!link) {
    box.append(h("p", {}, "Link this session with a folder on your computer: the Lounge copies it in, and then keeps the two in step. Bots' changes can be written to your folder, and your edits sent to the session."));
    if (canLinkFolders()) {
      box.append(h("div", {}, action("Link a folder…", async () => {
        const picked = await pickFolder();
        const r = await sendFolder(a.convId, picked, (t) => toast(t));
        toast(`Linked ${picked.name}: sent ${r.files} files${r.skipped.length ? `, left out ${r.skipped.length} over 50 MB` : ""}.`);
        await watchFolder(a.convId);
        await renderCodePanel();
      }, "btn btn-primary")),
      h("p", { class: "subtle" }, "If the session already has files, those with the same names are replaced by yours. Left out: .git, node_modules and similar folders (the session commits what you send as a starting point, so bots can see what changed)."));
    } else box.append(uploadFallback(a));
    return box;
  }
  if (!link.handle) { // linked by upload (no folder access in this browser)
    box.append(h("p", {}, `Sent from ${link.name || "a folder"}. This browser can't write to folders, so download what changed and unpack it over your folder.`), uploadFallback(a, link));
    return box;
  }
  const status = h("p", { class: "subtle", role: "status" }, "Comparing…");
  const lists = h("div", { class: "stack" });
  const auto = h("input", { type: "checkbox", checked: !!link.auto });
  auto.addEventListener("change", async () => {
    link.auto = auto.checked;
    await saveLink(a.convId, link);
    if (link.auto) { await permitted(link, true); await watchFolder(a.convId); draw(await syncNow(a.convId, { auto: true })); }
    else clearInterval(pollTimer);
  });
  box.append(
    h("div", { class: "folder-head" }, h("span", { class: "folder-icon", "aria-hidden": "true" }, "📁"), h("strong", {}, link.name),
      h("span", { class: "spacer" }),
      action("Check now", async () => draw(await syncNow(a.convId)), "btn btn-quiet btn-sm"),
      (() => { const b = action("Unlink", async () => {
        if (!confirmInline(b, "Unlink? (Nothing is deleted)")) return;
        await dropLink(a.convId); clearInterval(pollTimer); await renderCodePanel();
      }, "btn btn-quiet btn-sm"); return b; })()),
    status, lists,
    h("label", { class: "pick-check" }, auto, h("span", {}, "Keep in sync automatically ",
      h("span", { class: "subtle" }, "Write the session's changes to your folder, and send your edits to the session, as they happen (while this page is open). Files changed on both sides still wait for you."))),
    h("p", { class: "subtle" }, "Left out: .git, node_modules and similar folders. Files can't be marked executable on your computer from here."));
  const row = (it, side) => h("li", {}, h("span", { class: "mono" }, it.path), " ",
    h("span", { class: "subtle" }, it.del ? (side === "folder" ? "deleted in the session" : "deleted in your folder") : side === "folder" ? "changed in the session" : "changed in your folder"));
  const draw = (r) => {
    if (!r) return;
    if (r.needsPermission) {
      status.textContent = "The Lounge needs your OK to read and write the folder again (browsers ask after a while).";
      lists.replaceChildren(action("Allow access to " + link.name, async () => draw(await syncNow(a.convId)), "btn btn-primary"));
      return;
    }
    const d = r.diff;
    const n = d.toFolder.length + d.toSession.length + d.conflicts.length;
    status.textContent = n ? `${n} file${n === 1 ? "" : "s"} differ · ${d.same} the same · checked ${new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" })}`
      : `In sync: ${d.same} files the same.`;
    const parts = [];
    if (d.toFolder.length) parts.push(h("section", { class: "stack-tight" }, h("p", { class: "section-label" }, `From the session (${d.toFolder.length})`),
      h("ul", { class: "folder-list" }, d.toFolder.slice(0, 200).map((it) => row(it, "folder"))),
      h("div", {}, action(`Write ${d.toFolder.length === 1 ? "it" : "them"} to ${link.name}`, async () => draw(await syncNow(a.convId, { apply: "folder" })), "btn btn-primary btn-sm"))));
    if (d.toSession.length) parts.push(h("section", { class: "stack-tight" }, h("p", { class: "section-label" }, `From your folder (${d.toSession.length})`),
      h("ul", { class: "folder-list" }, d.toSession.slice(0, 200).map((it) => row(it, "session"))),
      h("div", {}, action(`Send ${d.toSession.length === 1 ? "it" : "them"} to the session`, async () => draw(await syncNow(a.convId, { apply: "session" })), "btn btn-primary btn-sm"))));
    if (d.conflicts.length) parts.push(h("section", { class: "stack-tight" }, h("p", { class: "section-label" }, `Changed on both sides (${d.conflicts.length})`),
      h("ul", { class: "folder-list" }, d.conflicts.slice(0, 200).map((c) => h("li", {}, h("span", { class: "mono" }, c.path), " ",
        action("Keep the session's", async () => { await resolve(a.convId, c, "session"); draw(await syncNow(a.convId)); }, "btn btn-quiet btn-sm"),
        action("Keep yours", async () => { await resolve(a.convId, c, "local"); draw(await syncNow(a.convId)); }, "btn btn-quiet btn-sm"))))));
    lists.replaceChildren(...parts);
  };
  syncNow(a.convId).then(draw).catch((err) => { status.textContent = err.message; });
  return box;
}

// uploadFallback: for browsers without folder access.
function uploadFallback(a, link) {
  const input = h("input", { type: "file", webkitdirectory: "", multiple: true, hidden: true });
  input.addEventListener("change", async () => {
    try {
      const all = [...input.files];
      if (!all.length) return;
      const root = all[0].webkitRelativePath.split("/")[0];
      const entries = [];
      const base = {};
      let total = 0;
      for (const f of all) {
        const rel = f.webkitRelativePath.split("/").slice(1).join("/");
        if (!rel || rel.split("/").some((s) => SKIP_DIRS.has(s)) || SKIP_FILES.has(f.name) || f.size > MAX_FILE) continue;
        total += f.size;
        if (total > MAX_TOTAL) throw new Error(`That folder is over ${MAX_TOTAL >> 20} MB.`);
        entries.push({ path: rel, data: f });
        base[rel] = await sha256(await f.arrayBuffer());
      }
      toast(`Sending ${entries.length} files…`);
      await upload(a.convId, await makeTar(entries), root, !link);
      await saveLink(a.convId, { name: root, base, linkedAt: Date.now() });
      toast(`Sent ${entries.length} files from ${root}`);
      await renderCodePanel();
    } catch (err) { fail(err); }
  });
  const download = link ? action("Download what changed (.tar)", async () => {
    const remote = await remoteState(a.convId);
    const changed = [...remote.values()].filter((f) => link.base[f.path] !== f.hash);
    const gone = Object.keys(link.base).filter((p) => !remote.has(p));
    if (!changed.length && !gone.length) { toast("Nothing changed in the session since you sent it."); return; }
    const entries = [];
    for (const f of changed) entries.push({ path: f.path, data: await remoteFile(a.convId, f.path) });
    if (gone.length) entries.push({ path: "DELETED-IN-SESSION.txt", data: new Blob([gone.join("\n") + "\n"]) });
    const blob = await makeTar(entries);
    const el = h("a", { href: URL.createObjectURL(blob), download: `${link.name || "changes"}-changes.tar` });
    document.body.append(el); el.click(); el.remove();
    setTimeout(() => URL.revokeObjectURL(el.href), 10000);
    for (const f of changed) link.base[f.path] = f.hash;
    for (const p of gone) delete link.base[p];
    await saveLink(a.convId, link);
    toast(`${changed.length} changed file${changed.length === 1 ? "" : "s"}${gone.length ? `, and a list of ${gone.length} deleted` : ""}: unpack it over your folder.`);
  }, "btn btn-primary") : null;
  return h("div", { class: "stack-tight" },
    !link ? h("p", { class: "subtle" }, "This browser can't link folders (Chrome and Edge can). You can upload one instead, then download what changed.") : null,
    h("div", { class: "row-actions" }, h("button", { type: "button", class: "btn" + (link ? " btn-quiet" : " btn-primary"), onclick: () => input.click() }, link ? "Upload the folder again…" : "Upload a folder…"), download),
    input);
}

