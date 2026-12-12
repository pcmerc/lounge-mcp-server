// The Agents screen (web/agents.go): agent accounts (Hermes, OpenClaw and
// others) for admins and each agent's owner: status, posts waiting for
// approval, health and webhook deliveries, tokens with setup kits and a
// connection test, limits, and what each did.

import { fail, h, profileOf, rpc, state, toast } from "./app.js";
import { action, confirmInline, dialog } from "./dialogs.js";
import { setupHelp } from "./apiaccess.js";

const STATUS = { active: "Active", quiet: "Quiet", paused: "Paused", failing: "Failing", new: "Not connected yet" };
const SCOPES = [["read", "Read"], ["post", "Post"], ["bots", "Use bots"]];
const when = (t) => t && !String(t).startsWith("0001") ? new Date(t).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "never";
const ago = (t) => {
  if (!t || String(t).startsWith("0001")) return "never";
  const s = (Date.now() - new Date(t)) / 1000;
  return s < 90 ? "just now" : s < 3600 ? `${Math.round(s / 60)} min ago` : s < 86400 ? `${Math.round(s / 3600)} h ago` : when(t);
};
const badge = (hl) => h("span", { class: `agent-status st-${hl.status}`, title: hl.why || "" }, STATUS[hl.status] || hl.status);

// showAgents: the list.
export async function showAgents() {
  const r = await rpc("agents");
  const rows = r.agents.map((a) => h("button", { type: "button", class: "pick agent-row", onclick: () => showAgent(a.user).catch(fail) },
    h("span", { class: "who" },
      h("strong", {}, h("span", { translate: "no" }, a.display_name), " ", h("span", { class: "handle", translate: "no" }, "@" + a.user), " ", badge(a.health)),
      h("small", { class: "subtle" }, [
        a.health.why || "",
        "last call " + ago(a.health.last_seen),
        a.owner ? "owner " + (a.owner_name || a.owner) : "no owner",
        a.health.held ? `${a.health.held} waiting for approval` : "",
      ].filter(Boolean).join(" · ")))));
  const logDays = h("input", { type: "number", min: 7, max: 730, value: r.log_days, class: "page-num", "aria-label": "Days to keep agents' logs" });
  dialog({
    title: "Agents",
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Agents like Hermes and OpenClaw use the Lounge through their own accounts and tokens. Here you see how each is doing, pause it, set what it may do, approve its posts, and see what it did."),
      r.api_on ? null : h("p", { class: "notice warn" }, "API access is off on this server, so no agent can connect: an admin turns it on under Settings → API access for agents."),
      rows.length ? h("div", { class: "pick-list" }, rows) : h("p", { class: "subtle" }, r.admin ? "No agent accounts yet." : "You don't manage any agents. An admin can make one and make you its owner."),
      r.admin ? h("div", { class: "row" }, h("span", { class: "subtle" }, "Keep agents' logs for"), logDays, h("span", { class: "subtle" }, "days"),
        action("Save", async () => { await rpc("adminAgentSettings", { log_days: Number(logDays.value) }); toast("Saved"); }, "btn btn-quiet btn-sm")) : null),
    actions: [h("span", { class: "spacer" }), r.admin ? h("button", { type: "button", class: "btn btn-primary", onclick: () => newAgent() }, "New agent…") : null],
  });
}

function newAgent() {
  const f = {
    id: h("input", { required: true, pattern: "[a-z0-9._\\-]{2,32}", placeholder: "hermes", autocapitalize: "off", spellcheck: "false" }),
    name: h("input", { maxlength: "80", placeholder: "Hermes" }),
    about: h("input", { maxlength: "300", placeholder: "Hermes Agent on the office server: books rooms, files tickets" }),
    owner: h("input", { placeholder: "a username (optional)", autocapitalize: "off", spellcheck: "false" }),
  };
  dialog({
    form: true,
    title: "New agent",
    body: h("div", { class: "stack" },
      h("div", { class: "grid-2" }, h("label", {}, "Username", f.id), h("label", {}, "Display name", f.name)),
      h("label", {}, "What it is (shown on its profile)", f.about),
      h("label", {}, "Owner: someone who manages it besides admins", f.owner),
      h("p", { class: "subtle" }, "It starts with safe limits: it can't create rooms or message people directly, posts at most 60 messages an hour, and you hear if it goes quiet for a day. Next you'll make its token.")),
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showAgents() }, "Back"), h("span", { class: "spacer" }),
      action("Make it", async () => {
        const out = await rpc("adminCreateAgent", { id: f.id.value.trim(), display_name: f.name.value.trim(), about: f.about.value.trim(), owner: f.owner.value.trim() });
        await showAgent(out.agent.user, { tab: "connect" });
      }, "btn btn-primary")],
  });
}

// showAgent: one agent.
export async function showAgent(id, opts = {}) {
  let d = await rpc("agentDetail", { id });
  const body = h("div", { class: "stack" });
  const tabs = h("div", { class: "row spend-tabs", role: "tablist" });
  const pane = h("div", { class: "stack" });
  let tab = opts.tab || (d.held.length ? "approval" : "overview");
  const TABS = () => [["overview", "Overview"], ["approval", "Approval" + (d.held.length ? ` (${d.held.length})` : "")], ["connect", "Connect"], ["limits", "Limits"], ["log", "Log"]];
  const drawTabs = () => tabs.replaceChildren(...TABS().map(([k, label]) => h("button", { type: "button", role: "tab", class: "spend-tab" + (tab === k ? " active" : ""), "aria-selected": String(tab === k),
    onclick: () => { tab = k; drawTabs(); draw(); } }, label)));
  const refresh = async () => { d = await rpc("agentDetail", { id }); head(); drawTabs(); draw(); };
  const pauseBtn = h("button", { type: "button", class: "btn" });
  pauseBtn.addEventListener("click", async () => {
    try { d = await rpc("agentPause", { id, paused: !d.paused }); toast(d.paused ? "Paused: its tokens are refused until you resume it." : "Resumed."); head(); draw(); } catch (err) { fail(err); }
  });
  const headEl = h("div", { class: "row agent-head" });
  const head = () => {
    pauseBtn.textContent = d.paused ? "Resume" : "Pause";
    pauseBtn.className = d.paused ? "btn btn-primary" : "btn btn-danger-quiet";
    headEl.replaceChildren(badge(d.health), h("span", { class: "subtle" }, d.health.why || ("last call " + ago(d.health.last_seen))), h("span", { class: "spacer" }), pauseBtn);
  };

  const sections = {
    overview: () => {
      const hl = d.health, u = d.usage, p = d.policy;
      const usage = [`${Object.values(u.messages || {}).reduce((a, b) => a + b, 0)} messages`, `${u.questions} bot questions`, `${u.tokens.toLocaleString()} model tokens`].join(" · ");
      const disp = h("input", { value: d.display_name, maxlength: 60, "aria-label": "Display name" });
      const about = h("input", { value: d.about || "", maxlength: 300, "aria-label": "What it is" });
      const owner = h("input", { value: d.owner || "", disabled: !d.admin, "aria-label": "Owner", placeholder: "a username", autocapitalize: "off", spellcheck: "false" });
      return [
        h("dl", { class: "agent-facts" },
          h("dt", {}, "Last call"), h("dd", {}, ago(hl.last_seen), hl.last_ip ? h("span", { class: "subtle" }, " from " + hl.last_ip) : null),
          h("dt", {}, "Tokens"), h("dd", {}, String(hl.tokens)),
          h("dt", {}, "Today (UTC)"), h("dd", {}, usage),
          h("dt", {}, "Webhook"), h("dd", {}, d.webhook ? (hl.failing_webhook ? `failing (${hl.failing_webhook} in a row)` : "working") : "none: it checks for mentions itself"),
          h("dt", {}, "Watched for silence"), h("dd", {}, p.silent_hours ? `after ${p.silent_hours} hours` : "no"),
          h("dt", {}, "Made"), h("dd", {}, when(d.created_at) + " by " + profileOf("user", d.created_by).name)),
        d.legacy ? h("p", { class: "notice" }, "This agent was made before limits existed, so it has none. Saving its limits (Limits) puts them in place.") : null,
        h("p", { class: "section-label" }, "About"),
        h("div", { class: "grid-2 align-start" }, h("label", {}, "Display name", disp), h("label", {}, "Owner", owner)),
        h("label", {}, "What it is", about),
        h("div", { class: "row" }, action("Save", async () => {
          const q = { id, display_name: disp.value, about: about.value, webhook: d.webhook };
          if (d.admin) q.owner = owner.value.trim();
          d = await rpc("agentSave", q); toast("Saved"); head();
        }, "btn btn-primary btn-sm")),
        h("p", { class: "section-label" }, "Webhook deliveries"),
        d.deliveries.length ? h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
          h("thead", {}, h("tr", {}, ...["When", "What", "Answer", "Tries", "Time", ""].map((t) => h("th", {}, t)))),
          h("tbody", {}, d.deliveries.slice(0, 20).map((x) => h("tr", { class: x.ok ? "" : "failed" }, h("td", {}, when(x.at)), h("td", {}, x.kind),
            h("td", {}, x.status ? String(x.status) : "–"), h("td", {}, String(x.tries)), h("td", {}, `${x.ms} ms`), h("td", { class: x.ok ? "" : "spend-down" }, x.ok ? "✓" : x.error || "failed"))))))
          : h("p", { class: "subtle" }, d.webhook ? "Nothing sent yet." : "It has no webhook.")];
    },
    approval: () => {
      const p = d.policy;
      const intro = h("p", { class: "subtle" }, p.approval === "all" ? "Everything it posts waits here for you." : p.approval === "rooms" ? "What it posts in the rooms you chose waits here for you." : "Approval is off: it posts directly. Turn it on under Limits.");
      if (!d.held.length) return [intro, h("p", { class: "subtle" }, "Nothing is waiting.")];
      return [intro, ...d.held.map((x) => h("div", { class: "card stack-tight agent-held" },
        h("div", { class: "row" }, h("strong", {}, x.conversation || "a conversation"), x.bot ? h("span", { class: "subtle" }, " → @" + x.bot) : null, h("span", { class: "spacer" }), h("small", { class: "subtle" }, when(x.at))),
        h("div", { class: "agent-held-text", translate: "no" }, x.text),
        h("div", { class: "row" },
          action("Approve and post", async () => { d = await rpc("agentDecide", { id, post: x.id, approve: true }); toast("Posted."); drawTabs(); draw(); }, "btn btn-primary btn-sm"),
          action("Reject", async () => { d = await rpc("agentDecide", { id, post: x.id, approve: false }); toast("Rejected: it won't be posted."); drawTabs(); draw(); }, "btn btn-quiet btn-sm")))),
        h("p", { class: "subtle" }, "Posts waiting more than 7 days are dropped.")];
    },
    connect: () => {
      const tokens = d.tokens.length ? d.tokens.map((t) => h("div", { class: "mfa-row" },
        h("div", { class: "stack-tight" }, h("strong", {}, t.name), h("small", { class: "subtle" },
          [t.scopes.join(", "), "made " + when(t.created_at), "last used " + ago(t.last_used) + (t.last_ip ? " from " + t.last_ip : ""), t.expires_at && !t.expires_at.startsWith("0001") ? "expires " + when(t.expires_at) : "never expires"].join(" · "))),
        h("button", { type: "button", class: "btn btn-danger-quiet btn-sm", onclick: async (e) => {
          if (!confirmInline(e.currentTarget, "Revoke?")) return;
          try { d = await rpc("agentRevokeToken", { id, token: t.id }); draw(); } catch (err) { fail(err); }
        } }, "Revoke"))) : [h("p", { class: "subtle" }, "No tokens: make one to connect it.")];
      const name = h("input", { maxlength: 60, placeholder: "e.g. Hermes on the office server", "aria-label": "Token name" });
      const boxes = SCOPES.map(([s, label]) => [s, h("input", { type: "checkbox", checked: s !== "bots" }), label]);
      const days = h("select", { "aria-label": "Expires" }, [[90, "90 days"], [365, "1 year"], [30, "30 days"], [0, "Never"]].map(([v, l]) => h("option", { value: v }, l)));
      const out = h("div", { class: "stack" });
      const make = action("Make a token", async () => {
        const scopes = boxes.filter(([, b]) => b.checked).map(([s]) => s);
        const r = await rpc("agentNewToken", { user: id, name: name.value.trim() || "token", scopes, days: Number(days.value) });
        const status = h("p", { class: "notice", role: "status" }, "Waiting for its first call: set it up with one of these, then start the agent…");
        out.replaceChildren(setupHelp(r.secret, scopes), status);
        // Test connection: watch for a call made with the new token.
        const since = new Date(r.token.created_at).getTime();
        const t0 = Date.now();
        const tick = async () => {
          if (!out.isConnected) return;
          try {
            const x = await rpc("agentDetail", { id });
            const tk = x.tokens.find((t) => t.id === r.token.id);
            if (tk && tk.last_used && !tk.last_used.startsWith("0001") && new Date(tk.last_used).getTime() >= since - 1000) {
              status.className = "notice ok";
              status.textContent = `✓ Connected: its first call came in ${ago(tk.last_used)}${tk.last_ip ? " from " + tk.last_ip : ""}.`;
              d = x; head();
              return;
            }
          } catch { /* keep waiting */ }
          if (Date.now() - t0 > 15 * 60 * 1000) { status.textContent = "No call yet. Check the address and token in its setup, then look again later: Last call on Overview shows when it connects."; return; }
          setTimeout(tick, 3000);
        };
        setTimeout(tick, 3000);
      }, "btn btn-primary btn-sm");
      const hook = h("input", { type: "url", value: d.webhook || "", placeholder: "https://agent.example.com/lounge-webhook", "aria-label": "Webhook" });
      const secret = h("code", { class: "api-secret", hidden: true }, d.secret);
      return [
        h("p", { class: "subtle" }, "Its tokens. Each works only for what you allow, until it expires or you revoke it."), ...tokens,
        h("p", { class: "section-label" }, "New token"),
        h("div", { class: "row" }, name, ...boxes.map(([, b, l]) => h("label", { class: "pick-check" }, b, h("span", {}, l))), days, make), out,
        h("p", { class: "section-label" }, "Webhook"),
        h("p", { class: "subtle" }, "Optional: each @mention of it and each reply to it is POSTed here as JSON, signed with ", h("code", {}, "X-Lounge-Signature"), ". Without one it calls wait_for_mentions. Failed deliveries are tried three times." + (d.admin ? "" : " It must be an https address on the internet.")),
        hook,
        h("div", { class: "row" },
          action("Save", async () => { d = await rpc("agentSave", { id, about: d.about, webhook: hook.value.trim() }); toast("Saved"); draw(); }, "btn btn-sm"),
          d.webhook ? action("Send a test", async () => {
            const r = await rpc("agentTestWebhook", { id });
            toast(r.ok ? `The webhook answered ${r.status}` : "The webhook didn't work: " + (r.error || r.status), !r.ok);
            d = await rpc("agentDetail", { id });
          }, "btn btn-quiet btn-sm") : null,
          h("button", { type: "button", class: "link-btn", onclick: () => { secret.hidden = !secret.hidden; } }, "Show the signing secret"),
          action("New signing secret", async () => { d = await rpc("agentRotateSecret", { id }); toast("New secret: update the agent's webhook check."); draw(); }, "btn btn-quiet btn-sm")),
        secret];
    },
    limits: () => {
      const p = JSON.parse(JSON.stringify(d.policy));
      const rooms = d.rooms.filter((r) => r.kind !== "direct");
      const anyRoom = h("input", { type: "checkbox", checked: !p.rooms.length });
      const roomBoxes = rooms.map((r) => [r.id, h("input", { type: "checkbox", checked: p.rooms.includes(r.id) }), r.title]);
      const roomList = h("div", { class: "agent-rooms" }, roomBoxes.map(([, b, t]) => h("label", { class: "pick-check" }, b, h("span", { translate: "no" }, t))));
      const syncRooms = () => { roomList.hidden = anyRoom.checked; };
      anyRoom.addEventListener("change", syncRooms); syncRooms();
      const num = (v, label, ph) => h("label", {}, label, h("input", { type: "number", min: 0, value: v || "", placeholder: ph }));
      const mph = num(p.messages_per_hour, "Messages an hour", "No limit");
      const qpd = num(p.questions_per_day, "Bot questions a day", "No limit");
      const tpd = num(p.tokens_per_day, "Model tokens a day (ask_bot and /v1)", "No limit");
      const silent = num(p.silent_hours, "Tell us if it's silent for (hours)", "Don't watch");
      const create = h("input", { type: "checkbox", checked: p.allow_create_rooms });
      const direct = h("input", { type: "checkbox", checked: p.allow_direct });
      const appr = h("select", { "aria-label": "Approval" }, h("option", { value: "" }, "Off: it posts directly"), h("option", { value: "all" }, "Everything it posts"), h("option", { value: "rooms" }, "Only in these rooms"));
      appr.value = p.approval || "";
      const apprBoxes = rooms.map((r) => [r.id, h("input", { type: "checkbox", checked: p.approval_rooms.includes(r.id) }), r.title]);
      const apprList = h("div", { class: "agent-rooms" }, apprBoxes.map(([, b, t]) => h("label", { class: "pick-check" }, b, h("span", { translate: "no" }, t))));
      const syncAppr = () => { apprList.hidden = appr.value !== "rooms"; };
      appr.addEventListener("change", syncAppr); syncAppr();
      const val = (el) => Number(el.querySelector("input").value) || 0;
      return [
        h("p", { class: "section-label" }, "Where it may post"),
        h("label", { class: "pick-check" }, anyRoom, h("span", {}, "Any room it's in")),
        rooms.length ? roomList : h("p", { class: "subtle" }, "It isn't in any rooms yet: add it to a room like any member."),
        h("label", { class: "pick-check" }, create, h("span", {}, "It may create rooms")),
        h("label", { class: "pick-check" }, direct, h("span", {}, "It may message people directly (direct chats with bots are always fine)")),
        h("p", { class: "section-label" }, "How much"),
        h("div", { class: "grid-3 align-start" }, mph, qpd, tpd),
        h("p", { class: "section-label" }, "Approval"),
        h("label", {}, "Posts wait for you (its owner) or an admin to approve them", appr), apprList,
        h("p", { class: "section-label" }, "Health"),
        h("div", { class: "grid-3 align-start" }, silent),
        h("p", { class: "subtle" }, "You hear about it in the Lounge, by push and by email (to a confirmed address) when it goes silent, its webhook keeps failing, it hits a limit, or a post waits for approval: once, until things change."),
        h("div", { class: "row" }, action("Save limits", async () => {
          const policy = {
            rooms: anyRoom.checked ? [] : roomBoxes.filter(([, b]) => b.checked).map(([r]) => r),
            allow_create_rooms: create.checked, allow_direct: direct.checked,
            messages_per_hour: val(mph), questions_per_day: val(qpd), tokens_per_day: val(tpd), silent_hours: val(silent),
            approval: appr.value, approval_rooms: apprBoxes.filter(([, b]) => b.checked).map(([r]) => r),
          };
          if (!anyRoom.checked && !policy.rooms.length) { toast("Choose at least one room, or tick Any room it's in.", true); return; }
          d = await rpc("agentSave", { id, about: d.about, webhook: d.webhook, policy }); toast("Saved"); head(); draw();
        }, "btn btn-primary"))];
    },
    log: () => {
      const list = h("div", { class: "table-wrap" });
      let events = [], last = null;
      const title = (c) => d.rooms.find((r) => r.id === c)?.title || (c ? c.slice(0, 8) : "");
      const drawRows = () => list.replaceChildren(h("table", { class: "report-table" },
        h("thead", {}, h("tr", {}, ...["When", "What", "Where", "", "From"].map((t) => h("th", {}, t)))),
        h("tbody", {}, events.map((e) => h("tr", { class: e.ok ? "" : "failed" }, h("td", {}, when(e.at)), h("td", {}, e.action),
          h("td", { translate: "no" }, title(e.conv)), h("td", { class: e.ok ? "subtle" : "spend-down" }, e.ok ? (e.note || "✓") : (e.error || "failed")), h("td", { class: "subtle" }, e.ip || ""))))));
      const more = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Older");
      const load = async () => {
        const r = await rpc("agentEvents", { id, before: last || undefined, limit: 200 });
        events = events.concat(r.events);
        if (r.events.length) last = r.events[r.events.length - 1].at;
        more.hidden = r.events.length < 200;
        drawRows();
      };
      more.addEventListener("click", () => load().catch(fail));
      const csv = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => {
        const q = (v) => `"${String(v ?? "").replaceAll('"', '""')}"`.replace(/^"([=+\-@])/, "\"'$1");
        const lines = ["at,action,conversation,ok,error,note,ip", ...events.map((e) => [e.at, e.action, e.conv, e.ok, e.error, e.note, e.ip].map(q).join(","))];
        const a = h("a", { href: URL.createObjectURL(new Blob([lines.join("\r\n") + "\r\n"], { type: "text/csv" })), download: `${id}-log.csv` });
        document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
      } }, "Download as CSV");
      load().catch(fail);
      return [h("p", { class: "subtle" }, "What it did, where and when: the tools it called and what was refused. Never what it wrote."), list, h("div", { class: "row" }, more, csv)];
    },
  };
  const draw = () => pane.replaceChildren(...sections[tab]().flat().filter(Boolean));
  head(); drawTabs(); draw();
  body.append(headEl, tabs, pane);
  dialog({
    title: d.display_name + " (@" + d.user + ")",
    wide: true,
    body,
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showAgents().catch(fail) }, "All agents"), h("span", { class: "spacer" }),
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => refresh().catch(fail) }, "Refresh")],
  });
}
