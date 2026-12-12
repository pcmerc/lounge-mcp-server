// Lounge — connected apps (web/connectors.go): people connect their own
// Google Drive, Microsoft 365, Jira & Confluence, GitHub or GitLab, and
// choose which bots may read it (in their direct chats with them); admins
// set the apps up and connect shared accounts for the bots they choose.

import {
  h, rpc, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog, editorDialog, sectioned
} from "./dialogs.js";

const ago = (t) => t && !t.startsWith("0001") ? `read ${new Date(t).toLocaleDateString()}` : "not used yet";
const botLabel = (n) => state.bots.get(n)?.display_name || n;

// botPicker: tick boxes for the bots that may read a connection.
function botPicker(conn, bots, save) {
  const boxes = bots.map((b) => h("label", { class: "pick-check" },
    h("input", { type: "checkbox", value: b.name, checked: conn.bots.includes(b.name) }), h("span", {}, b.display_name || b.name)));
  const status = h("small", { class: "subtle" });
  const wrap = h("details", { class: "conn-bots" }, h("summary", {}, conn.bots.length ? `Bots that may read it: ${conn.bots.map(botLabel).join(", ")}` : "No bot may read it yet: choose which"),
    h("div", { class: "stack-tight" }, ...(boxes.length ? boxes : [h("p", { class: "subtle" }, "No bots to choose from.")]),
      h("div", { class: "row" }, action("Save", async () => {
        const chosen = boxes.map((l) => l.querySelector("input")).filter((x) => x.checked).map((x) => x.value);
        await save(chosen);
        status.textContent = "Saved.";
      }, "btn btn-quiet btn-sm"), status)));
  return wrap;
}

function connRow(c, bots, refresh, shared) {
  const del = action("Disconnect", async () => {
    if (!confirmInline(del, "Disconnect? Click again")) return;
    await rpc("deleteConnection", { id: c.id });
    toast("Disconnected. You can also remove the Lounge from the app's own settings.");
    refresh();
  }, "btn btn-quiet btn-sm danger");
  const label = state.apps.find((a) => a.id === c.provider)?.label || c.provider;
  return h("div", { class: "stack-tight conn-row" },
    h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" },
      h("strong", {}, label, " ", h("span", { class: "subtle" }, "· " + c.account)),
      h("small", { class: c.broken ? "form-error" : "subtle" }, c.broken || `connected ${new Date(c.created).toLocaleDateString()} · ${ago(c.last_used)}${c.sites?.length ? " · " + c.sites.map((s) => s.name).join(", ") : ""}`)), del),
    botPicker(c, bots, async (chosen) => { await rpc("setConnectionBots", { id: c.id, bots: chosen }); refresh(); }));
}

const connectLink = (app, shared) => {
  const href = `/ui/connectors/start?app=${encodeURIComponent(app.id)}${shared ? "&shared=1" : ""}`;
  return h("a", { class: "btn btn-quiet btn-sm", href, onclick: shared ? async (e) => { // a shared one needs a fresh password
    e.preventDefault();
    try { await rpc("adminFreshAuth"); location.href = href; } catch (x) { toast(x.message, true); }
  } : null }, `Connect ${app.label}`);
};

// connectedAppsFields: Your profile → Connected apps.
export function connectedAppsFields() {
  const box = h("div", { class: "stack" }, h("p", { class: "subtle" }, "Loading…"));
  const draw = async () => {
    const r = await rpc("myConnections");
    const bots = [...state.bots.values()].filter((b) => !b.locked).sort((a, b) => (a.display_name || a.name).localeCompare(b.display_name || b.name));
    box.replaceChildren(
      h("p", { class: "subtle" }, "Bots only read what you can read there, only in your direct chats with them (never in rooms), and only the bots you choose. They can't change anything: access is read-only. Anything a bot reads becomes part of that chat."),
      ...(r.connections.length ? r.connections.map((c) => connRow(c, bots, draw, false)) : [h("p", { class: "subtle" }, "Nothing connected.")]),
      h("div", { class: "row wrap" }, r.apps.map((a) => connectLink(a, false))));
  };
  draw().catch((x) => box.replaceChildren(h("p", { class: "form-error" }, x.message)));
  return box;
}

// readConnectHash: back from an app's sign-in.
const connectErrors = {
  off: "That app isn't set up on this server.",
  admin: "Only admins can connect shared accounts.",
  confirm: "Confirm it's you first: open Connected apps again, save something sensitive (or sign in again), then connect.",
  expired: "That took too long, or was started in another browser. Try again.",
  denied: "Access wasn't allowed at the app.",
  limit: "Couldn't connect it: you may have reached the limit, or the account can't read anything.",
  failed: "Couldn't connect it. Try again, or ask an admin.",
};
export function readConnectHash() {
  const m = /^#(connected|connect-error)=([A-Za-z0-9_-]{1,40})$/.exec(location.hash);
  if (!m) return false;
  history.replaceState(null, "", location.pathname);
  setTimeout(() => m[1] === "connected"
    ? toast("Connected. Choose which bots may read it (Your profile → Connected apps).")
    : toast(connectErrors[m[2]] || connectErrors.failed, true), 400);
  return true;
}

// ---------------------------------------------------------------- admins

export async function showConnectorsAdmin() {
  const r = await rpc("adminConnectors");
  const c = r.config;
  const base = h("input", { type: "url", value: c.base_url || r.suggested_base || location.origin, spellcheck: "false" });
  const redirect = h("code", {}, (c.base_url || r.suggested_base || location.origin) + "/ui/connectors/callback");
  base.addEventListener("input", () => { redirect.textContent = base.value.replace(/\/+$/, "") + "/ui/connectors/callback"; });
  const fields = {};
  const sections = [{ id: "general", label: "General", summary: () => `${r.on.length} on`,
    hint: "Bots can read people's (or shared) files, issues and pages in outside apps. Read only: the apps are asked for read access, and the Lounge only reads.",
    els: [h("label", {}, h("span", {}, "The Lounge's address ", h("span", { class: "sub" }, "the apps send people back here")), base),
      h("p", { class: "subtle" }, "Redirect address to give each app: ", redirect),
      h("p", { class: "subtle" }, "People's own connections are read only in their direct chats with bots they choose. Shared connections (below) are read by the bots you choose, wherever they are, so pick an account that sees only what everyone using those bots may see.")] }];
  for (const id of r.order) {
    const a = c.apps[id];
    const f = fields[id] = {
      enabled: h("input", { type: "checkbox", checked: !!a.enabled }),
      client: h("input", { value: a.client_id || "", spellcheck: "false", autocomplete: "off" }),
      secret: h("input", { type: "password", autocomplete: "new-password", placeholder: a.has_secret ? "Saved (leave empty to keep it)" : "" }),
      tenant: id === "microsoft" ? h("input", { value: a.tenant || "", placeholder: "organizations (any work account), or your tenant id or domain", spellcheck: "false" }) : null,
      base: id === "gitlab" ? h("input", { type: "url", value: a.base_url || "", placeholder: "https://gitlab.com", spellcheck: "false" }) : null,
    };
    sections.push({ id, label: a.label, summary: () => f.enabled.checked ? "On" : "Off", hint: a.help,
      els: [h("label", { class: "pick-check" }, f.enabled, h("span", {}, h("strong", {}, `Let people connect ${a.label}`))),
        f.tenant ? h("label", {}, "Tenant", f.tenant) : null, f.base ? h("label", {}, "GitLab address", f.base) : null,
        h("div", { class: "grid-2" }, h("label", {}, "Client ID", f.client), h("label", {}, "Client secret", f.secret)),
        a.scopes?.length ? h("p", { class: "subtle" }, "Asks for: ", h("code", {}, a.scopes.join(" "))) : h("p", { class: "subtle" }, "Read-only through the GitHub App's permissions.")] });
  }
  const bots = [...state.bots.values()].sort((x, y) => (x.display_name || x.name).localeCompare(y.display_name || y.name));
  const sharedBox = h("div", { class: "stack" });
  const drawShared = async () => {
    const rr = await rpc("adminConnectors");
    sharedBox.replaceChildren(
      ...(rr.shared.length ? rr.shared.map((x) => connRow(x, bots, drawShared, true)) : [h("p", { class: "subtle" }, "No shared connections.")]),
      rr.on.length ? h("div", { class: "row wrap" }, rr.on.map((a) => connectLink(a, true))) : h("p", { class: "subtle" }, "Turn on an app (and save) first."));
  };
  drawShared();
  sections.push({ id: "shared", label: "Shared connections", summary: () => `${r.shared.length}`,
    hint: "An account the Lounge connects for everyone, read by the bots you choose in any conversation they're in. Connecting asks for your password if you haven't entered it lately.", els: sharedBox });
  const ed = editorDialog({
    title: "Connected apps",
    what: "app settings",
    remember: "connectors",
    sections,
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      const apps = {};
      for (const [id, f] of Object.entries(fields)) {
        apps[id] = { enabled: f.enabled.checked, client_id: f.client.value.trim(), client_secret: f.secret.value, tenant: f.tenant?.value.trim() || "", base_url: f.base?.value.trim() || "" };
      }
      await rpc("adminSaveConnectors", { config: { base_url: base.value.trim(), apps } });
      ed.dirty.clean();
      closeDialog(true);
      toast("Connected apps saved");
    }, "btn btn-primary")],
  });
}
