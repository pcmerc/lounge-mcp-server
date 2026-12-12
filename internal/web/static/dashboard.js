// Lounge — Admin → Dashboard: the Lounge at a glance, refreshed while open.

import {
  $, avatar, h, profileOf, rpc
} from "./app.js";
import {
  dialog
} from "./dialogs.js";

const num = (n) => Number(n || 0).toLocaleString();
const ago = (t) => {
  const s = (Date.now() - new Date(t)) / 1000;
  if (s < 90) return "just now";
  if (s < 5400) return Math.round(s / 60) + " minutes ago";
  if (s < 129600) return Math.round(s / 3600) + " hours ago";
  return Math.round(s / 86400) + " days ago";
};
const bytes = (n) => (n >= 1 << 30 ? (n / (1 << 30)).toFixed(1) + " GB" : Math.round(n / (1 << 20)) + " MB");
const plural = (n, one, many) => num(n) + " " + (n === 1 ? one : many);
const uptime = (t) => {
  const s = (Date.now() - new Date(t)) / 1000;
  if (s < 3600) return Math.max(1, Math.round(s / 60)) + " min";
  if (s < 172800) return Math.round(s / 3600) + " h";
  return Math.round(s / 86400) + " days";
};
const tokens = (n) => (n >= 1e6 ? (n / 1e6).toFixed(1) + "M" : n >= 1e4 ? Math.round(n / 1e3) + "k" : num(n));

let timer = null;
let redraw = null; // the open dashboard's refresh

export async function showDashboard() {
  clearInterval(timer);
  const body = h("div", { class: "dash", "aria-live": "polite" });
  const stamp = h("small", { class: "subtle" });
  const draw = async () => {
    const d = await rpc("adminDashboard");
    if (!body.isConnected && timer) return;
    body.replaceChildren(...render(d));
    stamp.textContent = "Updated " + new Date().toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit", second: "2-digit" });
  };
  redraw = draw;
  await draw();
  dialog({
    title: "Dashboard", wide: true, body,
    actions: [stamp, h("span", { class: "spacer" }), h("button", { type: "button", class: "btn", onclick: () => draw().catch(() => {}) }, "Refresh")],
    onClose: () => { clearInterval(timer); timer = null; },
  });
  timer = setInterval(() => { if (!document.hidden && $("#dialog").open && body.isConnected) draw().catch(() => {}); else if (!body.isConnected) clearInterval(timer); }, 15000);
}

async function setLeftOut(bot, hidden) {
  await rpc("adminSetDashboardHidden", { bot, hidden });
  await redraw?.();
}

function tile(label, value, sub, tone = "") {
  return h("div", { class: "dash-tile " + tone }, h("span", { class: "dash-label" }, label), h("strong", { class: "dash-value" }, value), sub ? h("small", { class: "subtle" }, sub) : null);
}

function render(d) {
  const p = d.people, m = d.messages, c = d.conversations, now = d.now, hl = d.health, t = d.tokens;
  const online = now.online || [];
  const onlineSub = online.length || now.online_hidden
    ? [online.slice(0, 3).map((id) => profileOf("user", id).name).join(", "), now.online_hidden ? `${now.online_hidden} private` : ""].filter(Boolean).join(" · ")
    : "Nobody has it open";
  const tiles = h("div", { class: "dash-tiles" },
    tile("Online now", num(online.length + (now.online_hidden || 0)), onlineSub, online.length ? "good" : ""),
    tile("Active people", num(p.active_today) + " today", `${num(p.active_week)} this week · ${num(p.active_month)} in 30 days · ${num(p.total)} accounts`),
    tile("Messages today", num(m.today), `${num(m.bot_today)} bot replies · ${num(m.week)} + ${num(m.bot_week)} this week`),
    tile("Conversations", plural(c.rooms, "room", "rooms"), `${plural(c.directs, "direct chat", "direct chats")}${hl.encrypted_chats ? ` (${num(hl.encrypted_chats)} encrypted)` : ""} · ${num(c.archived)} archived`),
    tile("Bots", num(d.bots.total), d.bots.busiest.length ? "Busiest this week: " + profileOf("bot", d.bots.busiest[0].id).name : "No replies this week"),
    tile("Model tokens today", tokens(t.today_in + t.today_out), `${tokens(t.month_in + t.month_out)} this month` + (t.month_cost ? ` · $${t.month_cost.toFixed(2)}` : "")),
    d.api ? tile("API requests today", num(d.api.requests_today), `${num(d.api.requests_week)} this week · ${plural(d.api.active_week, "token", "tokens")} used · ${plural(d.api.completions_today, "bot answer", "bot answers")} today` +
      (d.api.agent_messages_week ? ` · ${plural(d.api.agent_messages_week, "agent message", "agent messages")} this week` : ""), d.api.on ? "" : "muted") : null);

  // Online people, as faces.
  const faces = online.length ? h("div", { class: "dash-faces" }, online.slice(0, 24).map((id) =>
    h("span", { class: "dash-face", title: profileOf("user", id).name }, avatar("user", id, "sm")))) : null;

  const lists = h("div", { class: "dash-cols" },
    h("section", {}, h("h3", {}, "Busiest rooms this week"),
      c.busiest_rooms.length ? h("ol", { class: "dash-list" }, c.busiest_rooms.map((r) => h("li", {}, h("span", {}, r.title), h("span", { class: "subtle" }, plural(r.messages, "message", "messages"))))) : h("p", { class: "subtle" }, "No room messages this week.")),
    h("section", {}, h("h3", {}, "Busiest bots this week"),
      d.bots.busiest.length ? h("ol", { class: "dash-list" }, d.bots.busiest.map((b) => h("li", {}, h("span", {}, profileOf("bot", b.id).name),
        h("span", { class: "subtle" }, plural(b.n, "reply", "replies"),
          h("button", { type: "button", class: "link-btn dash-hide", title: "Leave this bot out of the dashboard", onclick: () => setLeftOut(b.id, true) }, "Leave out"))))) : h("p", { class: "subtle" }, "No bot replies this week."),
      d.bots.hidden?.length ? h("p", { class: "subtle dash-left-out" }, "Left out: ", ...d.bots.hidden.flatMap((b, i) => [i ? ", " : "", b.display_name, " (",
        h("button", { type: "button", class: "link-btn", title: "Show this bot on the dashboard again", onclick: () => setLeftOut(b.name, false) }, "show again"), ")"])) : null),
    h("section", {}, h("h3", {}, "Server"), health(hl, d.api)));

  return [tiles, faces, chart(d.series), lists, d.api ? apiLists(d.api) : null];
}

// chart: the last 30 days, people's messages and bot replies stacked.
function chart(series) {
  const W = 720, H = 130, pad = 22, n = series.length;
  const max = Math.max(4, ...series.map((s) => s.messages + s.bot_messages + (s.agent_messages || 0)));
  const bw = (W - pad) / n;
  const y = (v) => H - pad - (v / max) * (H - pad - 8);
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
  svg.setAttribute("class", "dash-chart");
  svg.setAttribute("role", "img");
  const total = series.reduce((a, s) => a + s.messages + s.bot_messages + (s.agent_messages || 0), 0);
  const anyAgents = series.some((s) => s.agent_messages);
  svg.setAttribute("aria-label", `Messages over the last ${n} days: ${total} in all`);
  const el = (tag, attrs, text) => {
    const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
    if (text) e.textContent = text;
    svg.append(e);
    return e;
  };
  el("line", { x1: pad, x2: W, y1: H - pad, y2: H - pad, class: "dash-axis" });
  el("text", { x: 0, y: y(max) + 4, class: "dash-tick" }, String(max));
  series.forEach((s, i) => {
    const x = pad + i * bw + 1.5, w = Math.max(2, bw - 3);
    const tip = `${new Date(s.day + "T12:00:00").toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" })}: ${s.messages} by people, ${s.bot_messages} by bots` +
      (s.agent_messages ? `, ${s.agent_messages} by agents` : "") + `, ${s.people} active` + (s.api_requests ? `, ${s.api_requests} API requests` : "");
    if (s.messages) el("rect", { x, width: w, y: y(s.messages), height: H - pad - y(s.messages), rx: 2, class: "dash-bar-people" }).append(Object.assign(document.createElementNS("http://www.w3.org/2000/svg", "title"), { textContent: tip }));
    if (s.bot_messages) el("rect", { x, width: w, y: y(s.messages + s.bot_messages), height: y(s.messages) - y(s.messages + s.bot_messages), rx: 2, class: "dash-bar-bots" }).append(Object.assign(document.createElementNS("http://www.w3.org/2000/svg", "title"), { textContent: tip }));
    const ag = s.agent_messages || 0, top = s.messages + s.bot_messages;
    if (ag) el("rect", { x, width: w, y: y(top + ag), height: y(top) - y(top + ag), rx: 2, class: "dash-bar-agents" }).append(Object.assign(document.createElementNS("http://www.w3.org/2000/svg", "title"), { textContent: tip }));
    if (!s.messages && !s.bot_messages && !ag) el("rect", { x, width: w, y: H - pad - 1, height: 1, class: "dash-bar-none" });
    if (i % 7 === n % 7 || i === n - 1) el("text", { x: x + w / 2, y: H - 6, class: "dash-tick", "text-anchor": "middle" }, i === n - 1 ? "today" : new Date(s.day + "T12:00:00").toLocaleDateString(undefined, { month: "short", day: "numeric" }));
  });
  return h("figure", { class: "dash-figure" }, h("figcaption", {}, h("strong", {}, "Messages, last 30 days"), " ",
    h("span", { class: "dash-key people" }, "people"), h("span", { class: "dash-key bots" }, "bots"), anyAgents ? h("span", { class: "dash-key agents" }, "agents") : null), svg);
}

// apiLists: the week's busiest tokens, and the agents.
function apiLists(a) {
  const who = (t) => t.revoked ? "a revoked token" : `${t.name} · ${profileOf("user", t.user).name}${t.agent ? " (agent)" : ""}`;
  return h("div", { class: "dash-cols dash-api" },
    h("section", {}, h("h3", {}, "Busiest API tokens this week"),
      a.busiest.length ? h("ol", { class: "dash-list" }, a.busiest.map((t) => h("li", {}, h("span", {}, who(t)),
        h("span", { class: "subtle" }, plural(t.requests, "request", "requests") + (t.posts ? ` · ${plural(t.posts, "post", "posts")}` : ""))))) : h("p", { class: "subtle" }, "No API requests this week.")),
    h("section", {}, h("h3", {}, "Agents this week"),
      a.agents.length ? h("ol", { class: "dash-list" }, a.agents.map((g) => h("li", {}, h("span", {}, profileOf("user", g.user).name),
        h("span", { class: "subtle" }, plural(g.messages, "message", "messages") + (g.webhook ? (g.webhook_fails ? ` · webhook failed ${g.webhook_fails}×` : " · webhook OK") : ""))))) : h("p", { class: "subtle" }, "No agent accounts.")),
    h("section", {}, h("h3", {}, "API access"), h("ul", { class: "dash-health" },
      h("li", { class: a.on ? "ok" : "" }, h("span", { "aria-hidden": "true" }, a.on ? "✓" : "·"), h("span", {}, a.on ? `On · ${plural(a.tokens, "token", "tokens")}` : `Off (${plural(a.tokens, "token", "tokens")} kept, not working)`)),
      h("li", {}, h("span", { "aria-hidden": "true" }, "·"), h("span", {}, `${plural(a.completions_week, "bot answer", "bot answers")} through the API this week`)))));
}

function health(hl, api) {
  const row = (ok, text) => h("li", { class: ok === true ? "ok" : ok === false ? "bad" : "" }, h("span", { "aria-hidden": "true" }, ok === true ? "✓" : ok === false ? "⚠" : "·"), h("span", {}, text));
  const items = [];
  items.push(row(null, `Version ${hl.version || "?"}, up ${uptime(hl.started)}, ${hl.store} storage` + (hl.test_copy ? " · TEST COPY" : "")));
  const b = hl.backups;
  if (!b) items.push(row(false, "Backups are off (no backup folder)"));
  else if (b.error) items.push(row(false, `The last backup failed ${ago(b.error_at)}: ${b.error}`));
  else if (!b.last) items.push(row(false, "No backups yet"));
  else {
    const stale = Date.now() - new Date(b.last) > 3 * 86400000;
    items.push(row(!stale, `Last backup ${ago(b.last)} (${num(b.count)} kept${b.every && b.every !== "0s" ? ", automatic" : ", automatic backups off"})`));
  }
  if (hl.disk_total) {
    const pct = (hl.disk_free / hl.disk_total) * 100;
    items.push(row(pct > 10, `${bytes(hl.disk_free)} free on the media disk (${Math.round(pct)}%)`));
  }
  for (const w of hl.model_warnings || []) items.push(row(false, `${w.model} wrote past its replies ${w.count}×: check it under Model providers`));
  items.push(row(hl.providers > 0, `${num(hl.providers)} model provider${hl.providers === 1 ? "" : "s"}`));
  items.push(row(hl.mail ? true : null, hl.mail ? "Email is set up" : "Email isn't set up (no notifications or sign-in links by email)"));
  items.push(row(hl.web_search ? true : null, hl.web_search ? "Web search is on" : "Web search is off"));
  items.push(row(hl.semantic ? true : null, hl.semantic ? "Search by meaning is on" : "Search by meaning is off"));
  if (api) {
    for (const g of api.agents) if (g.webhook_fails) items.push(row(false, `${profileOf("user", g.user).name}'s webhook failed ${g.webhook_fails}× this week: check it under API access`));
    if (api.bad_auth_today >= 10) items.push(row(false, `${num(api.bad_auth_today)} API requests with a wrong or expired token today: an agent may need a new token, or one may have leaked`));
    if (api.limited_today) items.push(row(false, `${num(api.limited_today)} API requests refused today for going too fast`));
  }
  return h("ul", { class: "dash-health" }, items);
}

