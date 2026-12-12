// Network shares (chat/netshares.go): Admin → Network shares, where admins
// add SMB and NFS shares and say who may use them; Admin → Storage, where
// the Lounge keeps its own things; and the share browser, which imports
// files into a bot's library or the document lab.

import { az, h, rpc, state, toast } from "./app.js";
import { overlay } from "./library.js";

const KINDS = {
  smb: { label: "SMB (Windows, most NAS)", share: "files", shareLabel: "Share name", hint: "SMB 2 and 3: Windows file servers, Synology, QNAP, TrueNAS, Samba. Use an account made for the Lounge, with only the access it needs." },
  nfs: { label: "NFS (version 3)", share: "/srv/files", shareLabel: "Export path", hint: "NFSv3 over TCP. Files are read and written as the user and group ids below. The Lounge doesn't run as root, so the export needs the \"insecure\" option, and should be limited to this server's address." },
  s3: { label: "S3-compatible (AWS, MinIO, Backblaze B2, R2, Wasabi)", share: "lounge-files", shareLabel: "Bucket", hint: "A bucket, or a folder in it. Use an access key that may only reach this bucket (read-only unless bots may write).", endpoint: "https://s3.eu-central-1.amazonaws.com" },
  webdav: { label: "WebDAV (Nextcloud, ownCloud, NAS)", hint: "The folder's WebDAV address, with an account made for the Lounge (in Nextcloud, an app password).", endpoint: "https://cloud.example.com/remote.php/dav/files/lounge" },
  sftp: { label: "SFTP (any server with SSH)", share: "/srv/files", shareLabel: "Folder on the server", hint: "Signs in over SSH. Use an account limited to this folder (a chroot, or internal-sftp). Test shows the server's key: trust it only if it's the one you expect." },
};

const sizeText = (n) => n >= 1 << 30 ? (n / (1 << 30)).toFixed(1) + " GB" : n >= 1 << 20 ? (n / (1 << 20)).toFixed(1) + " MB" : n >= 1024 ? Math.round(n / 1024) + " KB" : n + " B";

// checkList: a list of checkboxes; returns its element and what's ticked.
function checkList(items, chosen, empty) {
  const boxes = items.map(([id, label, sub]) => [id, h("input", { type: "checkbox", checked: chosen.includes(id) }), label, sub]);
  const el = boxes.length
    ? h("div", { class: "pick-list share-picks" }, boxes.map(([, box, label, sub]) => h("label", { class: "pick-check" }, box,
      h("span", {}, h("span", { translate: "no" }, label), sub ? [" ", h("span", { class: "subtle" }, sub)] : null))))
    : h("p", { class: "subtle" }, empty);
  return { el, value: () => boxes.filter(([, b]) => b.checked).map(([id]) => id) };
}

export async function showNetSharesAdmin() {
  const { action, closeDialog, editorDialog } = await import("./dialogs.js");
  const { backendInfo } = await import("./admin.js");
  const r = await rpc("adminNetShares");
  const rows = [];
  const list = h("div", { class: "stack" });
  const people = [...state.users.values()].filter((u) => !u.is_admin && !u.bot)
    .map((u) => [u.id, u.display_name || u.id, u.display_name ? "@" + u.id : ""]);
  const bots = [...state.bots.values()].map((b) => {
    const cloud = !!backendInfo(b.backend)?.cloud;
    return [b.name, b.display_name || b.name, cloud ? "(cloud model)" : ""];
  });

  let sftpPublic = "";
  const addRow = (d) => {
    const kind = h("select", { "aria-label": "Kind" }, az(Object.entries(KINDS), ([, v]) => v.label).map(([k, v]) => h("option", { value: k, selected: k === (d.kind || "smb") }, v.label)));
    const name = h("input", { "aria-label": "Name", value: d.name || "", placeholder: "e.g. nas", spellcheck: "false", maxlength: 30, translate: "no" });
    const label = h("input", { value: d.label || "", placeholder: "e.g. Team files", maxlength: 60 });
    const host = h("input", { "aria-label": "Server", value: d.host || "", placeholder: "nas.example.lan or 192.168.1.20", spellcheck: "false", translate: "no" });
    const port = h("input", { "aria-label": "Port", type: "number", min: 0, max: 65535, value: d.port || "" });
    const endpoint = h("input", { "aria-label": "Address", value: d.endpoint || "", spellcheck: "false", translate: "no" });
    const region = h("input", { "aria-label": "Region", value: d.region || "", placeholder: "us-east-1 (auto for R2)", spellcheck: "false" });
    const pathStyle = h("input", { type: "checkbox", checked: d.kind === "s3" ? !!d.path_style : true });
    const share = h("input", { "aria-label": "Share", value: d.share || "", spellcheck: "false", translate: "no" });
    const root = h("input", { "aria-label": "Folder inside it", value: d.root || "", placeholder: "All of it", spellcheck: "false", translate: "no" });
    const user = h("input", { "aria-label": "Account", value: d.user || "", autocomplete: "off", spellcheck: "false", translate: "no" });
    const domain = h("input", { value: d.domain || "", placeholder: "Optional", spellcheck: "false", translate: "no" });
    const pass = h("input", { "aria-label": "Password", type: "password", autocomplete: "new-password", placeholder: d.has_password ? "Saved: leave empty to keep it" : "" });
    const uid = h("input", { type: "number", min: 1, max: 4294967295, value: d.uid || "", placeholder: "1000" });
    const gid = h("input", { type: "number", min: 1, max: 4294967295, value: d.gid || "", placeholder: "1000" });
    const maxMB = h("input", { type: "number", min: 0, max: 100, value: d.max_mb || "", placeholder: "20" });
    const on = h("input", { type: "checkbox", checked: !d.off });
    const how = h("select", { "aria-label": "Sign in with" },
      h("option", { value: "key", selected: d.kind !== "sftp" || !!d.use_key }, "The Lounge's own key"),
      h("option", { value: "password", selected: d.kind === "sftp" && !d.use_key }, "A password"));
    let hostKey = d.host_key || "";
    const keyBox = h("div", { class: "stack-tight" });
    const hostKeyEl = h("div", { class: "stack-tight", role: "status" });
    const who = h("select", { "aria-label": "Who may use it" },
      h("option", { value: "admins", selected: !d.everyone && !(d.people || []).length }, "Admins only"),
      h("option", { value: "people", selected: !d.everyone && (d.people || []).length > 0 }, "Admins and the people chosen"),
      h("option", { value: "everyone", selected: !!d.everyone }, "Everyone signed in"));
    const peopleList = checkList(people, d.people || [], "No other accounts yet.");
    const botList = checkList(bots, d.bots || [], "No bots yet.");
    const writable = h("input", { type: "checkbox", checked: !!d.writable });
    const cloudBots = h("input", { type: "checkbox", checked: !!d.cloud_bots });
    const hint = h("p", { class: "subtle" });
    const result = h("p", { class: "subtle", role: "status" });
    const field = (title, el, extra) => h("label", {}, title, el, extra || null);
    const userLabel = h("span", {});
    const passLabel = h("span", {});
    const shareLabel = h("span", {});
    const portNote = h("span", { class: "subtle" });
    const f = {
      host: field("Server", host), port: field("Port", port, portNote), endpoint: field("Address", endpoint),
      region: field("Region", region), path: h("label", { class: "pick-check" }, pathStyle, h("span", {}, "Path-style addresses ", h("span", { class: "subtle" }, "(MinIO and most others; off for AWS)"))),
      share: h("label", {}, shareLabel, share), root: field("Folder inside it", root),
      user: h("label", {}, userLabel, user), pass: h("label", {}, passLabel, pass), domain: field("Domain", domain),
      uid: field("Read and write as user id", uid), gid: field("Group id", gid), how: field("Sign in with", how),
    };
    const showHostKey = () => {
      hostKeyEl.replaceChildren(...(hostKey ? [h("p", { class: "subtle" }, h("span", {}, "Trusted server key:"), " ", h("code", { translate: "no" }, hostKey.split(" ").slice(0, 2).join(" ").slice(0, 40) + "…"))] : []));
    };
    const showKey = async () => {
      if (!sftpPublic) { try { sftpPublic = (await rpc("adminSFTPKey")).public_key; } catch (err) { keyBox.replaceChildren(h("p", { class: "notice warn" }, err.message)); return; } }
      const copy = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => navigator.clipboard?.writeText(sftpPublic).then(() => toast("Copied.")) }, "Copy");
      keyBox.replaceChildren(h("p", { class: "subtle" }, "Add the Lounge's public key to the account's ~/.ssh/authorized_keys on the server:"),
        h("div", { class: "row" }, h("code", { class: "share-key", translate: "no" }, sftpPublic), copy));
    };
    const sync = () => {
      const k = kind.value;
      const K = KINDS[k];
      hint.textContent = K.hint;
      shareLabel.textContent = K.shareLabel || "";
      share.placeholder = K.share || "";
      endpoint.placeholder = K.endpoint || "";
      port.placeholder = k === "smb" ? "445" : k === "sftp" ? "22" : "Ask the portmapper";
      portNote.textContent = k === "nfs" ? "Only for a server with MOUNT and NFS on one port." : "";
      userLabel.textContent = k === "s3" ? "Access key" : "Account";
      passLabel.textContent = k === "s3" ? "Secret" : "Password";
      const shown = {
        host: ["smb", "nfs", "sftp"], port: ["smb", "nfs", "sftp"], endpoint: ["s3", "webdav"], region: ["s3"], path: ["s3"],
        share: ["smb", "nfs", "s3", "sftp"], root: Object.keys(KINDS), user: ["smb", "s3", "webdav", "sftp"],
        pass: ["smb", "s3", "webdav"].concat(how.value === "password" ? ["sftp"] : []), domain: ["smb"], uid: ["nfs"], gid: ["nfs"], how: ["sftp"],
      };
      for (const [key, el] of Object.entries(f)) el.hidden = !shown[key].includes(k);
      keyBox.hidden = !(k === "sftp" && how.value === "key");
      hostKeyEl.hidden = k !== "sftp";
      if (!keyBox.hidden && !keyBox.childElementCount) showKey();
      peopleList.el.hidden = who.value !== "people";
    };
    const value = () => ({
      name: name.value.trim(), label: label.value.trim(), kind: kind.value, host: host.value.trim(), port: Number(port.value) || 0,
      endpoint: endpoint.value.trim(), region: region.value.trim(), path_style: kind.value === "s3" && pathStyle.checked,
      share: share.value.trim(), root: root.value.trim(), user: user.value.trim(), domain: domain.value.trim(),
      password: kind.value === "sftp" && how.value === "key" ? "" : pass.value, use_key: kind.value === "sftp" && how.value === "key", host_key: kind.value === "sftp" ? hostKey : "",
      uid: Number(uid.value) || 0, gid: Number(gid.value) || 0, max_mb: Number(maxMB.value) || 0, off: !on.checked,
      everyone: who.value === "everyone", people: who.value === "people" ? peopleList.value() : [],
      bots: botList.value(), writable: writable.checked, cloud_bots: cloudBots.checked,
    });
    const card = h("div", { class: "card stack-tight share-row" });
    const test = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Test");
    test.addEventListener("click", async () => {
      result.replaceChildren("Connecting…");
      test.disabled = true;
      try {
        const t = await rpc("adminProbeNetShare", value());
        if (t.host_key) {
          // SFTP: the server's key, for the admin to check and trust.
          const trust = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Trust this key");
          trust.addEventListener("click", () => { hostKey = t.host_key; showHostKey(); result.replaceChildren("Trusted. Test again to sign in."); });
          result.replaceChildren(h("span", { class: t.changed ? "warn-text" : "" }, t.changed ? "✗ The server's key changed. Trust the new one only if you know why:" : "The server's key isn't trusted yet. Check it's the one you expect:"),
            " ", h("code", { translate: "no" }, t.fingerprint), " ", trust);
        } else {
          result.replaceChildren(t.ok ? "✓ " + t.message : "✗ " + t.error);
        }
      } catch (err) { result.replaceChildren("✗ " + err.message); } finally { test.disabled = false; }
    });
    const logBtn = h("button", { type: "button", class: "btn btn-quiet btn-sm", hidden: !d.name }, "Log");
    logBtn.addEventListener("click", () => showShareLog(d.name).catch((err) => toast(err.message)));
    card.append(
      h("div", { class: "row" }, h("label", { class: "pick-check" }, on, h("span", {}, "On")), h("span", { class: "spacer" }), test, logBtn,
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { rows.splice(rows.indexOf(row), 1); card.remove(); } }, "Remove")),
      h("div", { class: "grid-2 align-start" }, h("label", {}, "Name", name), h("label", {}, "Label people see", label)),
      h("label", {}, "Kind", kind), hint,
      h("div", { class: "grid-2 align-start" }, f.host, f.port, f.endpoint, f.region, f.share, f.root),
      f.path,
      h("div", { class: "grid-2 align-start" }, f.how, f.user, f.pass, f.domain, f.uid, f.gid),
      keyBox, hostKeyEl,
      h("p", { class: "section-label" }, "Who may use it"),
      h("label", {}, "People who may browse it and import files", who), peopleList.el,
      h("div", { class: "field" }, h("span", { class: "field-title" }, "Bots that may read it"), botList.el),
      h("label", { class: "pick-check" }, cloudBots, h("span", {}, "Bots on cloud models too ", h("span", { class: "subtle" }, "(what they read is sent to that service)"))),
      h("label", { class: "pick-check" }, writable, h("span", {}, "Bots may write files here ", h("span", { class: "subtle" }, "(off: read-only for everyone)"))),
      h("label", {}, "Largest file read or imported (MB)", maxMB),
      result);
    kind.addEventListener("change", sync);
    who.addEventListener("change", sync);
    how.addEventListener("change", sync);
    showHostKey();
    sync();
    const row = { card, value };
    rows.push(row);
    list.append(card);
  };
  (r.shares || []).forEach(addRow);
  const add = h("button", { type: "button", class: "btn btn-quiet" }, "Add a share");
  add.addEventListener("click", () => {
    if (rows.length >= 20) { toast("Up to 20 network shares."); return; }
    addRow({ kind: "smb" });
  });

  const ed = editorDialog({
    title: "Network shares",
    what: "network shares",
    sections: [{ id: "shares", label: "Shares", summary: () => rows.length ? rows.map((x) => x.value().name).filter(Boolean).join(", ") : "None",
      hint: "SMB, NFS, S3, WebDAV and SFTP shares the Lounge connects to itself, with no restart. Each is read-only and for admins only until you choose otherwise. Every read, write and import is kept in the share's log.",
      els: [list, h("div", { class: "row" }, add),
        h("p", { class: "subtle" }, "People you allow can import files into a bot's library or their document lab. Bots you allow get tools to list and read files (and write them, if you allow it): anyone who can talk to such a bot can ask it about these files."),
        h("p", { class: "subtle" }, "SFTP, S3 and WebDAV over https are encrypted; SMB 3 is when the server asks for it; NFSv3 isn't, so keep NFS shares on your own network. For media and backups on a share, mount it on the host instead (Admin → Storage); for copies of backups in S3, see Backups.")] }],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("adminSaveNetShares", { shares: rows.map((x) => x.value()) });
      ed.dirty.clean(); closeDialog(true); toast("Network shares saved.");
      state.shares = (await rpc("shares")).shares || [];
    }, "btn btn-primary")],
  });
}

async function showShareLog(name) {
  const r = await rpc("adminShareLog", { share: name });
  const { root, body, foot } = overlay("Share log", "share-log");
  const who = (w) => w.startsWith("bot:") ? state.bots.get(w.slice(4))?.display_name || w.slice(4) : state.users.get(w)?.display_name || w;
  body.append(h("p", { class: "subtle" }, h("span", {}, "The latest reads, writes and imports on"), " ", h("span", { translate: "no" }, name), h("span", {}, ".")),
    (r.log || []).length ? h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
      h("thead", {}, h("tr", {}, h("th", {}, "When"), h("th", {}, "Who"), h("th", {}, "What"), h("th", {}, "Path"), h("th", {}, "Result"))),
      h("tbody", {}, r.log.map((e) => h("tr", {},
        h("td", {}, new Date(e.at).toLocaleString()), h("td", { translate: "no" }, who(e.who)), h("td", {}, e.action),
        h("td", { translate: "no" }, e.path || "/"), h("td", { class: e.error ? "warn-text" : "" }, e.error || (e.bytes ? sizeText(e.bytes) : "✓")))))))
      : h("p", { class: "subtle" }, "Nothing yet."));
  foot.append(h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));
}

// ---------------------------------------------------------------- storage

const FOLDER_NAMES = { data: "Accounts, chats and settings", media: "Media and uploads", backups: "Backups" };

export async function showStorageAdmin() {
  const { dialog, closeDialog } = await import("./dialogs.js");
  const r = await rpc("adminStorage");
  const card = (f) => h("div", { class: "card stack-tight storage-card" },
    h("div", { class: "row" }, h("strong", {}, FOLDER_NAMES[f.name] || f.name), h("span", { class: "spacer" }),
      f.kind ? h("span", { class: "grade" + (f.network ? " grade-fair" : " grade-good") }, f.network ? `Network (${f.kind.toUpperCase()})` : f.kind === "local" ? "Local disk" : f.kind) : null),
    h("code", { translate: "no" }, f.path),
    f.total ? h("p", { class: "subtle" }, `${sizeText(f.free)} free of ${sizeText(f.total)}`) : null,
    h("p", { class: f.writable ? "subtle" : "notice warn" }, f.writable ? (f.missing ? "Not made yet: the Lounge makes it when it's first needed." : "✓ The Lounge can write here.") : f.error),
    f.warning ? h("p", { class: "notice warn" }, f.warning) : null);
  dialog({
    title: "Storage",
    body: [
      h("p", { class: "subtle" }, "Where this Lounge keeps things. To put media or backups on a network share (SMB or NFS), mount it on the host and point the Lounge at it: with Docker, docker-compose.storage.yml does it. Keep accounts and chats on a local disk."),
      ...(r.folders || []).map(card),
      ...(r.store === "mysql" ? [h("p", { class: "subtle" }, "Accounts and chats are in MySQL.")] : [])],
    actions: [h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => closeDialog() }, "Done")],
  });
}

// ---------------------------------------------------------------- browser

// importFromShare: browse the shares this person may use and import files.
// to: "library" (with bot) or "lab". onDone runs after an import.
export async function importFromShare({ to, bot = "", collection = "", onDone = () => {} }) {
  const shares = state.shares || [];
  if (!shares.length) { toast("No network shares are open to you."); return; }
  const { root, body, foot } = overlay("Import from a network share", "share-browser");
  const pick = h("select", { "aria-label": "Share" }, az(shares, (s) => s.label).map((s) => h("option", { value: s.name }, s.label)));
  const crumbs = h("nav", { class: "row share-crumbs", "aria-label": "Folder" });
  const listEl = h("div", { class: "stack-tight share-list" });
  const status = h("p", { class: "subtle", role: "status" });
  const chosen = new Set();
  const go = h("button", { type: "button", class: "btn btn-primary", disabled: true }, "Import");
  let dir = "";
  const sync = () => {
    go.disabled = !chosen.size;
    go.textContent = chosen.size ? `Import ${chosen.size}` : "Import";
  };
  const open = async (d) => {
    dir = d;
    listEl.replaceChildren(h("p", { class: "subtle" }, "Loading…"));
    const parts = dir ? dir.split("/") : [];
    crumbs.replaceChildren(h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => open("") }, "Top"),
      ...parts.map((p, i) => [h("span", { class: "subtle" }, "/"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", translate: "no", onclick: () => open(parts.slice(0, i + 1).join("/")) }, p)]).flat());
    try {
      const r = await rpc("shareList", { share: pick.value, path: dir });
      const entries = r.entries || [];
      listEl.replaceChildren(...(entries.length ? entries.map((e) => {
        const p = dir ? dir + "/" + e.name : e.name;
        if (e.dir) {
          return h("button", { type: "button", class: "share-entry share-dir", onclick: () => open(p) },
            h("span", { "aria-hidden": "true" }, "📁"), h("span", { translate: "no" }, e.name));
        }
        const box = h("input", { type: "checkbox", checked: chosen.has(p) });
        box.addEventListener("change", () => {
          if (box.checked) {
            if (chosen.size >= 10) { box.checked = false; toast("Up to 10 files at a time."); return; }
            chosen.add(p);
          } else chosen.delete(p);
          sync();
        });
        return h("label", { class: "pick-check share-entry" }, box, h("span", { translate: "no" }, e.name), h("span", { class: "subtle" }, sizeText(e.size)));
      }) : [h("p", { class: "subtle" }, "This folder is empty.")]));
    } catch (err) {
      listEl.replaceChildren(h("p", { class: "notice warn" }, err.message));
    }
  };
  pick.addEventListener("change", () => { chosen.clear(); sync(); open(""); });
  go.addEventListener("click", async () => {
    go.disabled = true;
    status.textContent = "Importing…";
    try {
      const r = await rpc("shareImport", { share: pick.value, paths: [...chosen], to, bot, collection });
      status.textContent = [r.added === 1 ? "Imported 1 file." : `Imported ${r.added} files.`, ...(r.problems || [])].join(" ");
      chosen.clear();
      if (r.added) onDone();
      open(dir);
    } catch (err) { status.textContent = err.message; }
    sync();
  });
  body.append(
    shares.length > 1 ? h("label", {}, "Share", pick) : h("p", {}, h("strong", { translate: "no" }, shares[0].label)),
    crumbs, listEl, status,
    h("p", { class: "subtle" }, `Choose documents to import (up to 10 at a time, ${shares[0].max_mb} MB each). Folders open when you press them.`));
  foot.append(h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-quiet", onclick: () => root.close() }, "Close"), go);
  open("");
}
