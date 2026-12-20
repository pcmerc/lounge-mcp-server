// Lounge — API access for agents (web/apiaccess.go): personal tokens under
// Your profile, the admins' screen (every token, agent accounts), and the
// setup snippets for Hermes, other MCP clients and OpenAI-style apps.

import {
  h, profileOf, rpc, state, toast
} from "./app.js";
import {
  action, confirmInline, dialog
} from "./dialogs.js";

const scopeInfo = {
  read: ["Read", "See your conversations and messages, search them, and get your @mentions"],
  post: ["Post", "Send messages as you, create rooms and open direct chats"],
  bots: ["Use bots", "Ask the Lounge's bots, and use them as OpenAI-style models (/v1)"],
  admin: ["Admin", "Admin features too (except those that need a fresh sign-in)"],
};
const expiryChoices = [[30, "30 days"], [90, "90 days"], [365, "1 year"], [0, "Never"]];

const day = (t) => new Date(t).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
const ago = (t) => {
  if (!t || t.startsWith("0001")) return "never used";
  const s = (Date.now() - new Date(t)) / 1000;
  return "used " + (s < 120 ? "just now" : s < 3600 ? `${Math.round(s / 60)} min ago` : s < 86400 ? `${Math.round(s / 3600)} h ago` : day(t));
};
const live = (t) => t && !t.startsWith("0001");

function tokenLine(t) {
  const exp = live(t.expires_at) ? (new Date(t.expires_at) < new Date() ? "expired " : "expires ") + day(t.expires_at) : "never expires";
  return [t.scopes.map((s) => scopeInfo[s]?.[0] || s).join(", "), "made " + day(t.created_at), ago(t.last_used) + (t.last_ip ? " from " + t.last_ip : ""), exp].join(" · ");
}

// base: this server's address, for the snippets.
const base = () => location.origin;

// setupHelp: how to connect, with the secret filled in.
export function setupHelp(secret, scopes) {
  const box = h("div", { class: "stack api-help" });
  const block = (label, text) => {
    const pre = h("pre", { class: "api-snippet" }, h("code", {}, text));
    return h("div", { class: "stack-tight api-block" }, h("div", { class: "api-snippet-head" }, h("strong", {}, label),
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => navigator.clipboard?.writeText(text).then(() => toast("Copied"), () => toast("Couldn't copy", true)) }, "Copy")), pre);
  };
  box.append(block("The token", secret));
  box.append(h("p", { class: "notice" }, "Copy it now: it isn't shown again. Anyone with it can act as this account (within its permissions), so keep it secret, like a password."));
  if (location.protocol !== "https:" && !/^(localhost|127\.|\[::1\])/.test(location.hostname)) {
    box.append(h("p", { class: "notice warn" }, "Tokens only work over HTTPS: this page is on plain HTTP, so agents need the server's https:// address."));
  }
  box.append(block("Hermes (~/.hermes/config.yaml)", `mcp_servers:\n  lounge:\n    url: "${base()}/lounge/mcp"\n    headers:\n      Authorization: "Bearer ${secret}"`));
  const url = `${base()}/lounge/mcp`;
  box.append(block("OpenClaw (then: openclaw mcp doctor lounge --probe)", `openclaw mcp set lounge '${JSON.stringify({ url, transport: "streamable-http", headers: { Authorization: "Bearer " + secret } })}'`));
  box.append(block("Claude Code", `claude mcp add --transport http lounge ${url} \\\n  --header "Authorization: Bearer ${secret}"`));
  box.append(block("Codex (~/.codex/config.toml; put the token in LOUNGE_TOKEN)", `[mcp_servers.lounge]\nurl = "${url}"\nbearer_token_env_var = "LOUNGE_TOKEN"\n\n# and in the shell that runs Codex:\nexport LOUNGE_TOKEN="${secret}"`));
  box.append(block("Other MCP clients (Streamable HTTP)", `URL:    ${url}\nHeader: Authorization: Bearer ${secret}`));
  if (scopes.includes("bots")) {
    box.append(block("OpenAI-style apps (bots as models)", `Base URL: ${base()}/v1\nAPI key:  ${secret}\nModel:    a bot's name (GET /v1/models lists them)`));
    box.append(block("Try it", `curl ${base()}/v1/chat/completions \\\n  -H "Authorization: Bearer ${secret}" -H "Content-Type: application/json" \\\n  -d '{"model":"BOT-NAME","messages":[{"role":"user","content":"Hello"}]}'`));
  }
  return box;
}

// tokenForm: name, permissions, expiry. make(name, scopes, days) → secret.
function tokenForm({ admin, defaults = ["read", "post", "bots"], make, after }) {
  const name = h("input", { maxlength: "60", placeholder: "Hermes on my laptop", required: true });
  const boxes = Object.entries(scopeInfo).filter(([k]) => k !== "admin" || admin).map(([k, [label, desc]]) =>
    h("label", { class: "pick-check" }, h("input", { type: "checkbox", value: k, checked: defaults.includes(k) }), h("span", {}, h("strong", {}, label), " ", h("span", { class: "subtle" }, desc))));
  const days = h("select", { "aria-label": "Expires after" }, expiryChoices.map(([d, l]) => h("option", { value: d, selected: d === 90 }, l)));
  const out = h("div", { class: "stack" });
  const form = h("div", { class: "stack api-form" },
    h("label", {}, "Name (so you know which is which)", name),
    h("fieldset", { class: "fieldset" }, h("legend", {}, "It may"), ...boxes),
    h("label", {}, "Expires after", days),
    h("div", {}, action("Make the token", async () => {
      const scopes = boxes.map((b) => b.querySelector("input")).filter((x) => x.checked).map((x) => x.value);
      const secret = await make(name.value.trim(), scopes, Number(days.value));
      form.hidden = true;
      out.replaceChildren(setupHelp(secret, scopes));
      after?.();
    }, "btn btn-primary")));
  return h("div", { class: "stack" }, form, out);
}

// ---------------------------------------------------------------- Your profile → API access

export function apiFields() {
  const box = h("div", { class: "stack", id: "api-section" });
  const draw = (r) => {
    if (!r.on && !r.tokens.length) { box.remove(); return; }
    const rows = r.tokens.map((t) => {
      const del = action("Revoke", async () => {
        if (!confirmInline(del, "Confirm revoke")) return;
        draw(await rpc("deleteApiToken", { id: t.id }));
        toast(`Revoked "${t.name}"`);
      }, "btn btn-quiet btn-sm");
      return h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" }, h("strong", {}, t.name), h("small", { class: "subtle" }, tokenLine(t))), del);
    });
    const add = h("div", { class: "stack" });
    box.replaceChildren(h("p", { class: "section-label" }, "API access"),
      h("p", { class: "subtle" }, "Tokens let an agent (like Hermes) or another program use the Lounge as you: read and post, get your @mentions, and ask bots. Each works only for what you allow, until it expires or you revoke it. Changing your password or signing out everywhere revokes them all."),
      ...(r.on ? [] : [h("p", { class: "notice" }, "API access is turned off on this server, so these tokens don't work right now.")]),
      ...(rows.length ? rows : [h("p", { class: "subtle" }, "No tokens.")]),
      r.on ? add : null);
    if (r.on) add.append(h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => {
      add.replaceChildren(tokenForm({ admin: r.admin, make: async (name, scopes, days) => (await rpc("createApiToken", { name, scopes, days })).secret,
        after: () => rpc("apiTokens").then((x) => { const keep = add; draw(x); box.append(keep); }) }));
    } }, "New token…")));
  };
  rpc("apiTokens").then(draw).catch(() => box.remove());
  return box;
}

// ---------------------------------------------------------------- Admin → API access

export async function showAPIAdmin(note) {
  const r = await rpc("adminApiAccess");
  const tokens = r.tokens || [], agents = r.agents || [];
  const tokenRow = (t) => {
    const del = action("Revoke", async () => {
      if (!confirmInline(del, "Confirm revoke")) return;
      await rpc("adminDeleteApiToken", { id: t.id });
      await showAPIAdmin(`Revoked ${profileOf("user", t.user).name}'s "${t.name}".`);
    }, "btn btn-quiet btn-sm");
    return h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" },
      h("strong", {}, t.name, " ", h("span", { class: "subtle" }, "· " + profileOf("user", t.user).name + (state.agents?.has(t.user) ? " (agent)" : ""))),
      h("small", { class: "subtle" }, tokenLine(t) + (t.created_by !== t.user ? " · made by " + profileOf("user", t.created_by).name : ""))), del);
  };
  const agentRow = (a) => h("div", { class: "mfa-row" },
    h("div", { class: "stack-tight" }, h("strong", {}, a.display_name, " ", h("span", { class: "handle" }, "@" + a.user)),
      h("small", { class: "subtle" }, [a.about, a.webhook ? "webhook: " + a.webhook : "no webhook (it checks for mentions itself)"].filter(Boolean).join(" · "))),
    h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => import("./agents.js").then((m) => m.showAgent(a.user)).catch((err) => toast(err.message, true)) }, "Manage"));
  dialog({
    title: "API access",
    wide: true,
    body: h("div", { class: "stack" },
      note ? h("p", { class: "notice", role: "status" }, note) : null,
      r.on ? h("p", { class: "subtle" }, "People make their own tokens under Your profile → API access. Agents connect to ", h("code", {}, base() + "/lounge/mcp"), " (MCP) or ", h("code", {}, base() + "/v1"), " (OpenAI-style, bots as models). Tokens only work over HTTPS. Turn it off under Settings → API access for agents.")
        : h("p", { class: "notice" }, "API access is off: turn on \"API access for agents\" under Settings. Until then, no token works."),
      h("section", { class: "stack-tight" }, h("p", { class: "section-label" }, "Agent accounts"),
        h("p", { class: "subtle" }, "An agent account is a member with no password that works only through its tokens: add it to rooms, and people @mention it like anyone else. It hears about mentions with wait_for_mentions, or at once through a webhook."),
        ...(agents.length ? agents.map(agentRow) : [h("p", { class: "subtle" }, "None yet.")])),
      h("section", { class: "stack-tight" }, h("p", { class: "section-label" }, `Every token (${tokens.length})`),
        ...(tokens.length ? tokens.map(tokenRow) : [h("p", { class: "subtle" }, "Nobody has made one.")]))),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => import("./agents.js").then((m) => m.showAgents()) }, "Agents screen"),
      h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => newAgent() }, "New agent account…")],
  });
}

function newAgent() {
  const f = {
    id: h("input", { required: true, pattern: "[a-z0-9._\\-]{2,32}", placeholder: "hermes", autocapitalize: "off", spellcheck: "false" }),
    name: h("input", { maxlength: "80", placeholder: "Hermes" }),
    about: h("input", { maxlength: "300", placeholder: "Hermes Agent on the office server: books rooms, files tickets" }),
    hook: h("input", { type: "url", placeholder: "https://agent.example.com/lounge-webhook (optional)" }),
  };
  dialog({
    form: true,
    title: "New agent account",
    body: h("div", { class: "stack" },
      h("div", { class: "grid-2" }, h("label", {}, "Username", f.id), h("label", {}, "Display name", f.name)),
      h("label", {}, "What it is (shown on its profile)", f.about),
      h("label", {}, "Webhook (optional): where to send its @mentions as they happen", f.hook),
      h("p", { class: "subtle" }, "Next you'll make its token. It has no password, so nobody can sign in as it.")),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showAPIAdmin() }, "Back"), h("span", { class: "spacer" }),
      action("Make it", async () => {
        const out = await rpc("adminCreateAgent", { id: f.id.value.trim(), display_name: f.name.value.trim(), about: f.about.value.trim(), webhook: f.hook.value.trim() });
        const m = await import("./agents.js");
        await m.showAgent(out.agent.user, { tab: "connect" });
      }, "btn btn-primary")],
  });
}

