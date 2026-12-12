// Lounge — single sign-on (web/sso.go): the sign-in page's button, what
// comes back from the provider (#sso-error=…, #sso-mfa=…), "confirm it's
// you" with SSO, and the admins' settings.

import { az,
  h, post, rpc, toast
} from "./app.js";
import {
  action, closeDialog, editorDialog
} from "./dialogs.js";

// Fixed sentences for the codes the server sends back: nothing from the
// provider (or from a link someone sent) is shown as is.
const ssoErrors = {
  off: "Single sign-on isn't set up on this server.",
  expired: "That sign-in took too long, or was started in another browser. Try again.",
  denied: "The sign-in was cancelled at your organisation's sign-in page.",
  provider: "Couldn't reach your organisation's sign-in service. Try again in a moment.",
  failed: "That sign-in couldn't be checked. Try again, or ask an admin.",
  domain: "Your email address isn't one this server accepts. Ask an admin.",
  "no-email": "Your organisation's sign-in didn't share a confirmed email address. Ask an admin.",
  unverified: "An account here has your email address, but it isn't confirmed yet. Sign in with your password and confirm it first (Your profile → Email), or ask an admin.",
  exists: "An account here already has your email address, and it can't be linked automatically. Sign in with your password, or ask an admin.",
  "not-you": "That was a different account at your organisation's sign-in. Use your own.",
  "signed-out": "Sign in first.",
};
export const ssoErrorText = (code) => ssoErrors[code] || ssoErrors.failed;

// The "confirm it's you" window and the one that opened it talk over a
// channel only pages of this server can use. (The provider's pages may cut
// the link between the two windows, so window.opener isn't relied on.)
const channelName = "lounge-sso-confirm";

// readSSOHash handles what the provider sent back. It returns
//   { error } — show it on the sign-in page; { mfa } — the second step;
//   { done: true } — this was the confirm window (it closes itself);
//   null — nothing to do with SSO.
export function readSSOHash() {
  const m = /^#(sso-error|sso-confirm-error|sso-mfa|sso-confirmed)(?:=([A-Za-z0-9_-]{1,200}))?$/.exec(location.hash);
  if (!m) return null;
  history.replaceState(null, "", location.pathname);
  if (m[1] === "sso-confirmed" || m[1] === "sso-confirm-error") {
    try {
      const ch = new BroadcastChannel(channelName);
      ch.postMessage(m[1] === "sso-confirmed" ? { ok: true } : { error: m[2] || "failed" });
      ch.close();
    } catch { /* an old browser: the other window waits, then gives up */ }
    window.close(); // works for the window confirmPassword opened
    // Still open (opened some other way): carry on as a normal page.
    return m[1] === "sso-confirmed" ? { note: "Confirmed. You can close this window." } : { error: m[2] };
  }
  if (m[1] === "sso-mfa") return { mfa: m[2] };
  return { error: m[2] };
}

// ssoSecondStep: back from the provider with two-step sign-in on.
export async function ssoSecondStep(ticket) {
  return post("/ui/auth/sso/mfa", { ticket });
}

// ssoConfirm signs in again at the provider in a small window. Resolves
// true when the server has noted the fresh sign-in.
export function ssoConfirm() {
  return new Promise((resolve, reject) => {
    let ch;
    try { ch = new BroadcastChannel(channelName); } catch { reject(new Error("This browser can't confirm with single sign-on. Use your password or a passkey.")); return; }
    const w = window.open("/ui/auth/sso/start?confirm=1", "lounge-sso-confirm", "popup,width=520,height=680");
    if (!w) { ch.close(); reject(new Error("Allow pop-up windows for this site, then try again.")); return; }
    const timer = setTimeout(() => { ch.close(); reject(new Error("That took too long. Try again.")); }, 10 * 60 * 1000);
    ch.onmessage = (e) => {
      clearTimeout(timer);
      ch.close();
      if (e.data?.ok) resolve(true);
      else reject(new Error(ssoErrorText(String(e.data?.error || ""))));
    };
  });
}

// ---------------------------------------------------------------- admins

const lines = (s) => s.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);

export async function showSSOAdmin() {
  const res = await rpc("adminSSOConfig");
  const c = res.config;
  const groups = res.groups || [];
  const f = {
    enabled: h("input", { type: "checkbox", checked: !!c.enabled }),
    label: h("input", { maxlength: "60", value: c.label || "", placeholder: "Sign in with Microsoft" }),
    issuer: h("input", { type: "url", value: c.issuer || "", placeholder: "https://login.microsoftonline.com/<tenant id>/v2.0", spellcheck: "false" }),
    client: h("input", { value: c.client_id || "", spellcheck: "false", autocomplete: "off" }),
    secret: h("input", { type: "password", autocomplete: "new-password", placeholder: c.has_secret ? "Saved (leave empty to keep it)" : "From your provider's app registration" }),
    redirect: h("input", { type: "url", value: c.redirect_url || res.suggested_redirect || location.origin + "/ui/auth/sso/callback", spellcheck: "false" }),
    scopes: h("input", { value: (c.scopes || []).join(" "), placeholder: "openid email profile", spellcheck: "false" }),
    lan: h("input", { type: "checkbox", checked: !!c.allow_lan }),
    domains: h("textarea", { rows: "3", spellcheck: "false", placeholder: "example.com" }, (c.domains || []).join("\n")),
    trust: h("input", { type: "checkbox", checked: !!c.trust_email }),
    claim: h("input", { value: c.groups_claim || "groups", spellcheck: "false" }),
    require: h("input", { type: "checkbox", checked: !!c.require }),
  };
  const mapRows = h("div", { class: "stack-tight" });
  const addMap = (m = {}) => {
    const value = h("input", { value: m.value || "", placeholder: "Group name or id at the provider", "aria-label": "Provider group", spellcheck: "false" });
    const group = h("select", { "aria-label": "Lounge group" }, h("option", { value: "" }, "Choose a Lounge group…"),
      az(groups, (g) => g.name).map((g) => h("option", { value: g.id, selected: g.id === m.group }, g.name)));
    const row = h("div", { class: "grid-2 sso-map" }, value, h("div", { class: "row" }, group,
      h("button", { type: "button", class: "icon-btn", "aria-label": "Remove this mapping", onclick: () => { row.remove(); ed.dirty.mark(); } }, "×")));
    row.read = () => ({ value: value.value.trim(), group: group.value });
    mapRows.append(row);
  };
  for (const m of c.group_map || []) addMap(m);

  const testOut = h("p", { class: "form-note", role: "status" });
  const test = action("Check the provider", async () => {
    testOut.textContent = "";
    try {
      const r = await rpc("adminTestSSO", { issuer: f.issuer.value.trim(), allow_lan: f.lan.checked });
      testOut.textContent = `Found it: signs people in at ${r.authorization}; tokens from ${r.token}.`;
    } catch (x) { testOut.textContent = x.message; }
  });
  const read = () => ({
    enabled: f.enabled.checked, label: f.label.value.trim(), issuer: f.issuer.value.trim(), client_id: f.client.value.trim(),
    client_secret: f.secret.value, redirect_url: f.redirect.value.trim(), scopes: lines(f.scopes.value), allow_lan: f.lan.checked,
    domains: lines(f.domains.value.toLowerCase()), trust_email: f.trust.checked, groups_claim: f.claim.value.trim(),
    group_map: [...mapRows.children].map((r) => r.read()).filter((m) => m.value || m.group), require: f.require.checked,
  });
  const check = (label, box, desc) => h("label", { class: "pick-check" }, box, h("span", {}, h("strong", {}, label), " ", h("span", { class: "subtle" }, desc)));
  const sub = (label, hint) => h("span", {}, label + " ", h("span", { class: "sub" }, hint));

  const ed = editorDialog({
    title: "Single sign-on",
    what: "sign-on settings",
    remember: "sso",
    sections: [
      { id: "provider", label: "Provider", summary: () => f.enabled.checked ? (res.active ? "On" : "On (incomplete)") : "Off",
        hint: "People sign in with your organisation's accounts (Microsoft Entra ID, Google Workspace, Okta, Keycloak… anything that speaks OpenID Connect). Register the Lounge as a web app there, with the redirect address below.",
        els: [check("Turn on single sign-on", f.enabled, "shows a sign-in button on the sign-in page"),
          h("label", {}, sub("Button", "what the sign-in button says"), f.label),
          h("label", {}, sub("Issuer", "the provider's address; it must start with https://"), f.issuer),
          h("div", { class: "grid-2" }, h("label", {}, "Client ID", f.client), h("label", {}, "Client secret", f.secret)),
          h("label", {}, sub("Redirect address", "give your provider exactly this"), f.redirect),
          h("label", {}, sub("Scopes", "openid, email and profile are always asked for"), f.scopes),
          check("The provider is on this network", f.lan, "e.g. a Keycloak on your LAN. Leave off for cloud providers."),
          h("div", { class: "row" }, test), testOut] },
      { id: "accounts", label: "Accounts", summary: () => lines(f.domains.value).join(", ") || "No domains",
        hint: "Anyone whose email address is at one of these domains can sign in. The first time, the Lounge makes them an account, or links the account that already has that confirmed address. Admin accounts are never linked automatically.",
        els: [h("label", {}, sub("Email domains", "one per line"), f.domains),
          check("Trust the provider's addresses", f.trust, "for Microsoft Entra ID, which doesn't say whether an address is confirmed. Such addresses can make new accounts, but never take over an existing one.")] },
      { id: "groups", label: "Groups", summary: () => { const n = [...mapRows.children].length; return n ? `${n} mapped` : "None mapped"; },
        hint: "Map groups at the provider to Lounge groups. At each sign-in, people are added to or removed from the mapped groups to match the provider. Groups you don't map are left alone, and the provider can never make anyone an admin.",
        els: [h("label", {}, sub("Groups claim", "where the provider lists someone's groups; Entra ID sends group ids"), f.claim),
          mapRows, groups.length ? h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { addMap(); ed.dirty.mark(); } }, "Add a mapping"))
            : h("p", { class: "subtle" }, "Make groups first (People & access → Groups).")] },
      { id: "rules", label: "Sign-in rules", summary: () => f.require.checked ? "SSO required" : "Passwords too",
        hint: "Once everyone has signed in with SSO, you can make it the only way in.",
        els: [check("Require single sign-on", f.require, "people can't sign in with a password or passkey, create accounts, or reset passwords. Admins still can, so you can get in if the provider is down.")] },
    ],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("adminSaveSSOConfig", { config: read() });
      ed.dirty.clean();
      closeDialog(true);
      toast("Single sign-on saved");
    }, "btn btn-primary")],
  });
}
