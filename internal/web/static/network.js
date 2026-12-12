// Lounge — Admin → Server → Outbound proxy (web/outbound.go).

import {
  h, rpc, toast
} from "./app.js";
import {
  action, closeDialog, editorDialog
} from "./dialogs.js";

export async function showProxy() {
  const r = await rpc("adminProxyConfig");
  const envLine = r.environment.url ? `${r.environment.url}${r.environment.no_proxy ? " (directly: " + r.environment.no_proxy + ")" : ""}` : "none set";
  const radio = (value, label, desc) => h("label", { class: "pick-check" },
    h("input", { type: "radio", name: "proxy-mode", value, checked: r.mode === value, onchange: sync }),
    h("span", {}, h("strong", {}, label), " ", h("span", { class: "subtle" }, desc)));
  const url = h("input", { value: (() => { try { const u = new URL(r.url); u.username = ""; return u.toString().replace(/\/$/, ""); } catch { return r.url || ""; } })(), placeholder: "http://proxy.example.com:3128", spellcheck: "false", autocomplete: "off" });
  const pw = h("input", { type: "password", autocomplete: "new-password", placeholder: r.has_password ? "Saved (leave empty to keep it)" : "If the proxy wants one" });
  const user = h("input", { autocomplete: "off", spellcheck: "false", placeholder: "If the proxy wants one",
    value: (() => { try { return decodeURIComponent(new URL(r.url).username); } catch { return ""; } })() });
  const noProxy = h("textarea", { rows: "3", spellcheck: "false", placeholder: "git.example.com, .corp.example, 203.0.113.0/24" }, r.no_proxy || "");
  const target = h("input", { value: "https://www.google.com/generate_204", spellcheck: "false" });
  const out = h("p", { class: "form-note", role: "status" });
  const custom = h("div", { class: "stack" },
    h("label", {}, "Proxy address", url),
    h("div", { class: "grid-2" }, h("label", {}, "User name", user), h("label", {}, "Password", pw)),
    h("label", {}, h("span", {}, "Reach these directly ", h("span", { class: "sub" }, "names, .domains and address ranges, separated by commas")), noProxy));
  const mode = () => document.querySelector("input[name=proxy-mode]:checked")?.value || "environment";
  function sync() { custom.hidden = mode() !== "custom"; }
  // The address with the user name and password put in (never shown back).
  const address = () => {
    const raw = url.value.trim();
    if (!raw || !user.value.trim()) return raw;
    try {
      const u = new URL(raw.includes("://") ? raw : "http://" + raw);
      u.username = encodeURIComponent(user.value.trim());
      u.password = pw.value ? encodeURIComponent(pw.value) : "";
      return u.toString().replace(/\/$/, "");
    } catch { return raw; }
  };
  const params = () => ({ mode: mode(), url: mode() === "custom" ? address() : "", no_proxy: mode() === "custom" ? noProxy.value : "" });
  const test = action("Try it", async () => {
    out.textContent = "";
    const t = await rpc("adminTestProxy", { ...params(), target: target.value.trim() });
    out.textContent = t.ok ? `Worked (${t.via}): ${t.note} in ${t.ms} ms.` : `Didn't work (${t.via}): ${t.error}.`;
  });
  const ed = editorDialog({
    title: "Outbound proxy",
    what: "proxy settings",
    sections: [{ id: "proxy", label: "Outbound proxy",
      hint: "Where the server's requests to the internet go: sign-in providers, cloud models, web search and link previews, plugin downloads, push notifications. Addresses on your own network (Ollama, Stable Diffusion, voices…) are always reached directly.",
      els: [
        h("fieldset", { class: "fieldset" }, h("legend", {}, "Connect out"),
          radio("environment", "As the server was started", `HTTPS_PROXY / NO_PROXY: ${envLine}`),
          radio("custom", "Through this proxy", "overrides the environment"),
          radio("off", "Directly", "no proxy, even if the environment names one")),
        custom,
        h("p", { class: "subtle" }, `In use now: ${r.in_use.url ? r.in_use.url + (r.in_use.no_proxy ? " (directly: " + r.in_use.no_proxy + ")" : "") : "no proxy"}.`),
        h("label", {}, h("span", {}, "Try an address ", h("span", { class: "sub" }, "with the settings above, saved or not")), target),
        h("div", { class: "row" }, test), out,
      ] }],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("adminSaveProxyConfig", params());
      ed.dirty.clean();
      closeDialog(true);
      toast("Proxy settings saved");
    }, "btn btn-primary")],
  });
  sync();
}
