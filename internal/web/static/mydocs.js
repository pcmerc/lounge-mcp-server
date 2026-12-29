// My documents, shared collections, and the admin screens for collections
// and the kinds of document allowed (chat/collections.go, chat/ingest.go).
// Every document is for models on your network only unless it's marked
// "OK for cloud models".

import { fail, h, rpc, state, toast } from "./app.js";
import { overlay } from "./library.js";
import { confirmInline, disarm } from "./dialogs.js";
import { docExt, sizeText } from "./chat.js";

const pageWord = (d) => (d.kind === "pptx" ? "slide" : d.kind === "xlsx" ? "sheet" : "page");

// upload sends files to a document upload address, one request for all.
async function upload(url, files, cloud) {
  const form = new FormData();
  for (const f of files) form.append("files", f, f.name);
  if (cloud) form.append("cloud", "1");
  const r = await fetch(url, { method: "POST", headers: { "X-Lounge": "1" }, body: form });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || `error ${r.status}`);
  return data;
}

// docRows: documents with download, cloud mark and delete.
function docRows(list, { href, canEdit, marks, onCloud, onDelete }) {
  if (!list.length) return [h("p", { class: "subtle" }, "No documents yet.")];
  return list.map((d) => {
    const mark = h("label", { class: "pick-check doc-cloud", title: d.image ? "Unticked, bots on cloud models can't see it, its text or its description" : "Unticked, bots on cloud models can't see it" },
      h("input", { type: "checkbox", checked: !!d.cloud, disabled: !canEdit || !marks, onchange: (e) => onCloud(d, e.target.checked) }),
      h("span", {}, "OK for cloud models"));
    const del = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Delete");
    del.addEventListener("click", () => {
      if (confirmInline(del, "Delete?")) { onDelete(d); return; }
      setTimeout(() => disarm(del, "Delete"), 4000);
    });
    return h("div", { class: "lib-row" },
      h("a", { class: "doc-chip", href: href(d), download: d.name },
        d.image ? h("img", { class: "doc-thumb-img", src: href(d), alt: "", loading: "lazy", width: 40, height: 40 }) : h("span", { class: "doc-ext" }, docExt(d.name)),
        h("span", { class: "doc-meta" },
          h("span", { class: "doc-name", translate: "no" }, d.name),
          h("span", { class: "subtle" }, sizeText(d.bytes) + (d.image ? ` · ${d.width}×${d.height}` : d.pages ? ` · ${d.pages} ${pageWord(d)}s` : "")))),
      h("span", { class: "row lib-actions" }, marks ? mark : null, canEdit ? del : null));
  });
}

function acceptList(types) {
  return (types || []).filter((t) => t.on && !t.file).flatMap((t) => (t.exts || []).map((e) => "." + e)).join(",");
}

// ---------------------------------------------------------------- my documents

export async function showMyDocs() {
  const { root, body, foot } = overlay("My documents", "mydocs");
  const listEl = h("div", { class: "stack-tight" });
  const status = h("p", { class: "subtle", role: "status" });
  const picker = h("input", { type: "file", multiple: true, hidden: true });
  const add = h("button", { type: "button", class: "btn btn-quiet" }, "Add documents");
  const cloud = h("input", { type: "checkbox" });
  const cloudLabel = h("label", { class: "pick-check" }, cloud, h("span", {}, "New ones OK for cloud models"));
  const fromShare = h("button", { type: "button", class: "btn btn-quiet", hidden: !(state.shares || []).length }, "From a network share");
  add.addEventListener("click", () => picker.click());
  let r;
  const render = () => {
    cloudLabel.hidden = !r.marks;
    listEl.replaceChildren(...docRows(r.docs || [], {
      href: (d) => `/ui/mydocs/${d.id}`, canEdit: true, marks: r.marks,
      onCloud: async (d, on) => { try { r.docs = (await rpc("setMyDocCloud", { doc: d.id, on })).docs; render(); } catch (err) { fail(err); } },
      onDelete: async (d) => { try { r.docs = (await rpc("deleteMyDoc", { doc: d.id })).docs; render(); } catch (err) { fail(err); } },
    }));
  };
  const load = async () => { r = await rpc("myDocs"); picker.accept = acceptList(r.types); render(); };
  picker.addEventListener("change", async () => {
    const files = [...picker.files];
    picker.value = "";
    if (!files.length) return;
    add.disabled = true;
    status.textContent = `Adding ${files.length}…`;
    try {
      const x = await upload("/ui/mydocs/upload", files.slice(0, 10), cloud.checked);
      status.textContent = [`Added ${x.added.length}.`, ...(x.problems || [])].join(" ");
      await load();
    } catch (err) { status.textContent = err.message; } finally { add.disabled = false; }
  });
  fromShare.addEventListener("click", () => import("./netshares.js").then((m) => m.importFromShare({ to: "mine", onDone: () => load() })).catch(fail));
  body.append(
    h("p", { class: "subtle" }, "Documents for bots to use in your private chats with them (a direct chat with a bot, a Code chat): they can search them, read them in full, total up their tables and compare them. No one else sees them, and bots don't use them in rooms."),
    h("p", { class: "subtle" }, "Pictures too (photos, screenshots, scans, receipts): bots that can see look at them, and the text in them is read when the server has a document reader."),
    h("p", { class: "subtle" }, "Each is for bots on your organization's own network only, unless you tick \"OK for cloud models\"."),
    listEl, h("div", { class: "row" }, add, fromShare, picker), cloudLabel, status);
  foot.append(h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
  await load();
}

// ---------------------------------------------------------------- collections

export async function showCollections() {
  const { root, body, foot } = overlay("Collections", "collections");
  const r = await rpc("collections");
  const list = r.collections || [];
  body.append(
    h("p", { class: "subtle" }, "Shared sets of documents your admins keep. In your private chats, bots can use the collections you may read; in rooms, only the ones an admin opened to that bot."),
    ...(list.length ? list.map((c) => h("button", { type: "button", class: "lib-row coll-row", onclick: () => { root.close(); showCollection(c, r.marks).catch(fail); } },
      h("span", { class: "doc-meta" }, h("strong", {}, c.name), c.description ? h("span", { class: "subtle" }, c.description) : null,
        h("span", { class: "subtle" }, `${c.docs} document${c.docs === 1 ? "" : "s"}` + (c.can_edit ? " · you can add to it" : ""))))) : [h("p", { class: "subtle" }, "None you may read yet.")]));
  foot.append(h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
}

async function showCollection(c, marks) {
  const { root, body, foot } = overlay(c.name, "collection");
  const listEl = h("div", { class: "stack-tight" });
  const status = h("p", { class: "subtle", role: "status" });
  const picker = h("input", { type: "file", multiple: true, hidden: true });
  const add = h("button", { type: "button", class: "btn btn-quiet" }, "Add documents");
  const cloud = h("input", { type: "checkbox" });
  const fromShare = h("button", { type: "button", class: "btn btn-quiet", hidden: !(state.shares || []).length }, "From a network share");
  add.addEventListener("click", () => picker.click());
  let r;
  const render = () => {
    add.hidden = !r.can_edit;
    fromShare.hidden = !r.can_edit || !(state.shares || []).length;
    cloud.closest("label").hidden = !r.can_edit || !marks;
    listEl.replaceChildren(...docRows(r.docs || [], {
      href: (d) => `/ui/collections/${c.id}/${d.id}`, canEdit: r.can_edit, marks,
      onCloud: async (d, on) => { try { r.docs = (await rpc("setCollectionDocCloud", { collection: c.id, doc: d.id, on })).docs; render(); } catch (err) { fail(err); } },
      onDelete: async (d) => { try { r.docs = (await rpc("deleteCollectionDoc", { collection: c.id, doc: d.id })).docs; render(); } catch (err) { fail(err); } },
    }));
  };
  const load = async () => { r = await rpc("collectionDocs", { collection: c.id }); render(); };
  picker.addEventListener("change", async () => {
    const files = [...picker.files];
    picker.value = "";
    if (!files.length) return;
    add.disabled = true;
    status.textContent = `Adding ${files.length}…`;
    try {
      const x = await upload(`/ui/collections/${c.id}/upload`, files.slice(0, 10), cloud.checked);
      status.textContent = [`Added ${x.added.length}.`, ...(x.problems || [])].join(" ");
      await load();
    } catch (err) { status.textContent = err.message; } finally { add.disabled = false; }
  });
  fromShare.addEventListener("click", () => import("./netshares.js").then((m) => m.importFromShare({ to: "collection", collection: c.id, onDone: () => load() })).catch(fail));
  if (c.description) body.append(h("p", { class: "subtle" }, c.description));
  body.append(listEl, h("div", { class: "row" }, add, fromShare, picker),
    h("label", { class: "pick-check" }, cloud, h("span", {}, "New ones OK for cloud models")), status);
  foot.append(h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
  await load();
}

// ---------------------------------------------------------------- admin

function checks(items, chosen, empty) {
  const boxes = items.map(([id, label]) => [id, h("input", { type: "checkbox", checked: chosen.includes(id) }), label]);
  return {
    el: boxes.length ? h("div", { class: "pick-list share-picks" }, boxes.map(([, b, label]) => h("label", { class: "pick-check" }, b, h("span", { translate: "no" }, label)))) : h("p", { class: "subtle" }, empty),
    value: () => boxes.filter(([, b]) => b.checked).map(([id]) => id),
  };
}

export async function showCollectionsAdmin() {
  const { dialog, closeDialog } = await import("./dialogs.js");
  const r = await rpc("adminCollections");
  let groups = [];
  try { groups = (await rpc("adminGroups", {})).groups || []; } catch { groups = []; }
  const users = [...state.users.values()].map((u) => [u.id, u.display_name || u.id]);
  const bots = [...state.bots.values()].map((b) => [b.name, b.display_name || b.name]);
  const edit = (c) => {
    const name = h("input", { "aria-label": "Name", value: c.name || "", maxlength: 80 });
    const desc = h("input", { "aria-label": "Description", value: c.description || "", maxlength: 500 });
    const everyone = h("input", { type: "checkbox", checked: !!c.everyone });
    const owners = checks(users, c.owners || [], "No accounts yet.");
    const people = checks(users, c.people || [], "No accounts yet.");
    const grp = checks(groups.map((g) => [g.id, g.name]), c.groups || [], "No groups yet (Admin → Groups).");
    const bts = checks(bots, c.bots || [], "No bots yet.");
    const save = h("button", { type: "button", class: "btn btn-primary" }, "Save");
    save.addEventListener("click", async () => {
      try {
        await rpc("adminSaveCollection", { id: c.id || "", name: name.value, description: desc.value, everyone: everyone.checked,
          owners: owners.value(), people: people.value(), groups: grp.value(), bots: bts.value() });
        toast("Collection saved.");
        closeDialog(true);
        showCollectionsAdmin().catch(fail);
      } catch (err) { fail(err); }
    });
    const del = c.id ? h("button", { type: "button", class: "btn btn-danger-quiet" }, "Delete") : null;
    del?.addEventListener("click", async () => {
      if (!confirmInline(del, "Click again: deletes the collection and all its documents")) return;
      try { await rpc("adminDeleteCollection", { collection: c.id }); toast("Collection deleted."); closeDialog(true); showCollectionsAdmin().catch(fail); } catch (err) { fail(err); }
    });
    dialog({
      title: c.id ? "Edit collection" : "New collection",
      body: [
        h("label", {}, "Name", name), h("label", {}, "Description", desc),
        h("div", { class: "field" }, h("span", { class: "field-title" }, "Owners"), h("span", { class: "subtle" }, "They add and remove its documents, and mark them OK for cloud models."), owners.el),
        h("p", { class: "section-label" }, "Who may read it"),
        h("label", { class: "pick-check" }, everyone, h("span", {}, "Everyone signed in")),
        h("div", { class: "field" }, h("span", { class: "field-title" }, "People"), people.el),
        h("div", { class: "field" }, h("span", { class: "field-title" }, "Groups"), grp.el),
        h("p", { class: "subtle" }, "In their private chats, bots may use the collections a person may read."),
        h("div", { class: "field" }, h("span", { class: "field-title" }, "Bots that may use it anywhere"), h("span", { class: "subtle" }, "Also in rooms: everyone who can talk to the bot there can ask it about these documents."), bts.el),
      ],
      actions: [del, h("span", { class: "spacer" }), save],
    });
  };
  const rows = (r.collections || []).map((c) => h("div", { class: "lib-row" },
    h("span", { class: "doc-meta" }, h("strong", {}, c.name),
      h("span", { class: "subtle" }, `${c.docs} document${c.docs === 1 ? "" : "s"} · ${c.everyone ? "everyone" : `${(c.people || []).length} people, ${(c.groups || []).length} groups`} · ${c.for_bots} bot${c.for_bots === 1 ? "" : "s"}`)),
    h("span", { class: "row lib-actions" },
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => showCollection(c, true).catch(fail) }, "Documents"),
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => edit(c) }, "Edit"))));
  dialog({
    title: "Collections",
    body: [
      h("p", { class: "subtle" }, "Shared sets of documents (policies, price lists, manuals) for bots to search, read in full, total up and compare. You name the owners who keep them up to date, who may read them, and which bots may use them in any conversation."),
      ...(rows.length ? rows : [h("p", { class: "subtle" }, "No collections yet.")]),
    ],
    actions: [h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => edit({}) }, "New collection")],
  });
}

export async function showDocTypesAdmin() {
  const { dialog, closeDialog } = await import("./dialogs.js");
  const r = await rpc("adminIngestTypes");
  const rows = (r.types || []).map((t) => {
    const on = h("input", { type: "checkbox", checked: t.on });
    const mb = h("input", { type: "number", min: 1, max: 20, value: t.max_mb, "aria-label": `Largest ${t.label} file (MB)`, class: "num-sm" });
    return { t, on, mb, el: h("div", { class: "lib-row" },
      h("label", { class: "pick-check" }, on, h("span", {}, t.label, " ", h("span", { class: "subtle", translate: "no" }, (t.exts || []).length ? "." + t.exts.join(", .") : ""),
        t.reader && !r.readers ? [" ", h("span", { class: "warn-text" }, "(needs a document reader)")] : null,
        t.note ? h("span", { class: "subtle share-note" }, t.note) : null)),
      h("label", { class: "row" }, mb, h("span", { class: "subtle" }, "MB"))) };
  });
  const save = h("button", { type: "button", class: "btn btn-primary" }, "Save");
  save.addEventListener("click", async () => {
    try {
      await rpc("adminSaveIngestTypes", { types: rows.map((x) => ({ key: x.t.key, label: x.t.label, on: x.on.checked, max_mb: Number(x.mb.value) || 20 })) });
      toast("Document types saved.");
      closeDialog(true);
    } catch (err) { fail(err); }
  });
  dialog({
    title: "Document types",
    body: [
      h("p", { class: "subtle" }, "The kinds of document people may share in chats and add to bots' libraries, their own documents, collections and the document lab, and how big each may be. Documents are only read, never run."),
      ...rows.filter((x) => !x.t.file).map((x) => x.el),
      h("p", { class: "section-label" }, "Other files"),
      h("p", { class: "subtle" }, "Files people share in conversations that aren't pictures or documents, for others to download. The server keeps them as they came and never opens or runs them; bots are told they're there but can't see inside."),
      ...rows.filter((x) => x.t.file).map((x) => x.el),
      h("p", { class: "subtle" }, "Whether documents may go to cloud models is in Settings (Documents may be marked for cloud models)."),
    ],
    actions: [h("span", { class: "spacer" }), save],
  });
}
