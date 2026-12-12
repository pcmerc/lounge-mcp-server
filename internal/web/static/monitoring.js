// Lounge — monitoring (web/metrics.go): the tokens Prometheus or another
// scraper uses to read /metrics, and how to set it up.

import {
  h, rpc, toast
} from "./app.js";
import {
  action, confirmInline, dialog
} from "./dialogs.js";

const day = (t) => new Date(t).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
const used = (t) => t.last_used ? `last read ${new Date(t.last_used).toLocaleString()}${t.last_ip ? " from " + t.last_ip : ""}` : "not used yet";

function snippet(label, text) {
  return h("div", { class: "stack-tight api-block" },
    h("div", { class: "api-snippet-head" }, h("strong", {}, label),
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => navigator.clipboard?.writeText(text).then(() => toast("Copied"), () => toast("Couldn't copy", true)) }, "Copy")),
    h("pre", { class: "api-snippet" }, h("code", {}, text)));
}

export async function showMonitoring(note = "") {
  const { tokens = [] } = await rpc("adminMetricsTokens");
  const host = location.host;
  const plain = location.protocol !== "https:" && !/^(localhost|127\.|\[::1\])/.test(location.hostname);
  const rows = tokens.map((t) => {
    const del = action("Delete", async () => {
      if (!confirmInline(del, "Delete it? Click again")) return;
      await rpc("adminDeleteMetricsToken", { id: t.id });
      await showMonitoring(`Deleted "${t.name}". It stopped working at once.`);
    }, "btn btn-quiet btn-sm danger");
    return h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" }, h("strong", {}, t.name),
      h("small", { class: "subtle" }, `made ${day(t.created_at)} by ${t.created_by} · ${used(t)}`)), del);
  });
  const name = h("input", { maxlength: "60", placeholder: "Prometheus", "aria-label": "Name for the new token" });
  const made = h("div", { class: "stack" });
  const make = action("Make a token", async () => {
    const r = await rpc("adminMakeMetricsToken", { name: name.value.trim() });
    name.value = "";
    form.hidden = true;
    made.replaceChildren(
      snippet("The token", r.secret),
      h("p", { class: "notice" }, "Copy it now: it isn't shown again. It can only read the numbers below, but keep it as secret as a password."),
      snippet("Prometheus (prometheus.yml)", `scrape_configs:\n  - job_name: lounge\n    scheme: ${location.protocol.replace(":", "")}\n    metrics_path: /metrics\n    authorization:\n      credentials: ${r.secret}\n    static_configs:\n      - targets: ["${host}"]`),
      snippet("Try it", `curl -H "Authorization: Bearer ${r.secret}" ${location.origin}/metrics`),
      h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => showMonitoring() }, "Done")));
  }, "btn btn-primary");
  const form = h("div", { class: "row" }, name, make);
  dialog({
    title: "Monitoring",
    body: h("div", { class: "stack" },
      note ? h("p", { class: "notice" }, note) : null,
      h("p", { class: "subtle" }, "Prometheus (or Grafana Agent, Datadog, anything that reads Prometheus metrics) can read the server's numbers at /metrics with a token made here: requests and errors, model calls, their time and tokens, sign-ins, live connections, memory. Never who did what, or anything anyone wrote."),
      h("p", { class: "subtle" }, `Health checks (load balancers, uptime monitors) can use ${location.origin}/healthz without a token: it says only "ok", or "unavailable" when the database doesn't answer.`),
      plain ? h("p", { class: "notice warn" }, "This page is on plain HTTP: a token sent over it can be read on the network. Use the server's https:// address for monitoring.") : null,
      h("p", { class: "section-label" }, "Tokens"),
      ...(rows.length ? rows : [h("p", { class: "subtle" }, "No tokens yet.")]),
      form, made),
  });
}
