// Lounge — admin screens: model providers, people, settings, auto replies.

import { az,
  $, avatar, fail, fill, h, post, profileOf, refreshDirectory, renderHeader, rpc, state, toast
} from "./app.js";
import {
  downloadData, rerenderAll
} from "./chat.js";
import {
  action, closeDialog, confirmInline, dialog, dialogError, dirtyGuard, editorDialog, sectioned
} from "./dialogs.js";
import {
  featureOn
} from "./media.js";
import {
  modelPicker
} from "./code.js";
import {
  editUserEmail, inviteUser
} from "./account.js";


// ---------------------------------------------------------------- model providers

export const backendInfo = (name) => state.backends.find((b) => b.name === name);

// cloudTag marks a bot whose model runs on an outside service.
export function cloudTag(botName, backend) {
  const info = backendInfo(backend ?? state.bots.get(botName)?.backend);
  if (!info?.cloud) return null;
  return h("span", { class: "cloud-tag", title: `Runs on ${info.label}: messages to this bot are sent there` }, "☁ cloud");
}

// Presets for common services; all but Anthropic and Ollama speak OpenAI's API.
export const PROVIDER_PRESETS = [
  { id: "anthropic", label: "Anthropic (Claude)", kind: "anthropic", name: "claude", base: "", key: true, help: "Get a key at console.anthropic.com → API keys." },
  { id: "openai", label: "OpenAI", kind: "openai", name: "openai", base: "", key: true, help: "Get a key at platform.openai.com → API keys." },
  { id: "openrouter", label: "OpenRouter", kind: "openai", name: "openrouter", base: "https://openrouter.ai/api", key: true, help: "One key for hundreds of models from many companies; openrouter.ai → Keys." },
  { id: "groq", label: "Groq", kind: "openai", name: "groq", base: "https://api.groq.com/openai", key: true, help: "Very fast open models; console.groq.com → API keys." },
  { id: "mistral", label: "Mistral", kind: "openai", name: "mistral", base: "https://api.mistral.ai", key: true, help: "console.mistral.ai → API keys." },
  { id: "together", label: "Together AI", kind: "openai", name: "together", base: "https://api.together.xyz", key: true, help: "api.together.ai → API keys." },
  { id: "deepseek", label: "DeepSeek", kind: "openai", name: "deepseek", base: "https://api.deepseek.com", key: true, help: "platform.deepseek.com → API keys." },
  { id: "tgw", label: "text-generation-webui", kind: "openai", name: "tgw", base: "http://192.168.1.20:5000", key: false, help: "Start it with --api (and --listen); its OpenAI-compatible API is on port 5000. No key unless you set --api-key." },
  { id: "lmstudio", label: "LM Studio", kind: "openai", name: "lmstudio", base: "http://192.168.1.20:1234", key: false, help: "Start the server in LM Studio's Developer tab, with \"Serve on local network\" on." },
  { id: "ollama", label: "Another Ollama server", kind: "ollama", name: "ollama2", base: "http://192.168.1.21:11434", key: false, help: "Start Ollama with OLLAMA_HOST=0.0.0.0 so other machines can reach it." },
  { id: "optillm", label: "optillm proxy (reasoning techniques, prompt learning)", kind: "optillm", name: "optillm", base: "http://192.168.1.20:8000", key: false, help: "optillm sits in front of another model server and makes answers better with techniques like system prompt learning; pick one per bot. Run it with e.g. optillm --base_url http://<ollama>:11434/v1 (port 8000). No key unless you started it with one." },
  { id: "custom", label: "Other OpenAI-compatible service", kind: "openai", name: "", base: "", key: true, help: "Any server with /v1/chat/completions: vLLM, llama.cpp server, LocalAI, and many hosted services." },
];

export const fmtTokens = (n) => n >= 1e6 ? `${(n / 1e6).toFixed(n >= 1e7 ? 0 : 1)}M` : n >= 1e3 ? `${(n / 1e3).toFixed(n >= 1e4 ? 0 : 1).replace(/\.0$/, "")}k` : String(n || 0);

export async function showProviders() {
  const [res, usage, sem] = await Promise.all([rpc("adminProviders"), rpc("adminUsage"), rpc("adminSemantic").catch(() => ({}))]);
  const today = new Map((usage.today || []).map((u) => [u.scope, u]));
  const month = new Map((usage.this_month || []).map((u) => [u.scope, u]));
  const used = (scope, map) => { const u = map.get(scope); return u ? u.input_tokens + u.output_tokens : 0; };
  const cost = (scope, map) => map.get(scope)?.cost;
  const row = (p, managed) => {
    const sc = "provider:" + p.name;
    const limit = [p.daily_tokens ? `${fmtTokens(used(sc, today))} of ${fmtTokens(p.daily_tokens)} today` : `${fmtTokens(used(sc, today))} today`,
      p.monthly_tokens ? `${fmtTokens(used(sc, month))} of ${fmtTokens(p.monthly_tokens)} this month` : `${fmtTokens(used(sc, month))} this month`];
    const c = cost(sc, month);
    const mu = month.get(sc);
    const cached = mu?.input_tokens && mu.cache_read_tokens ? ` · ${Math.round(100 * mu.cache_read_tokens / mu.input_tokens)}% of input from cache` : "";
    const bots = res.bots_per_backend?.[p.name] || 0;
    return h(managed ? "button" : "div", managed ? { class: "pick", type: "button", onclick: () => editProvider(p) } : { class: "pick static" },
      h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, p.cloud ? "☁" : "⌂"),
      h("span", { class: "who" }, h("strong", {}, p.name, " ", h("span", { class: "badge" }, p.label || p.kind), managed ? null : h("span", { class: "badge" }, "set at startup")),
        h("small", {}, `${bots} bot${bots === 1 ? "" : "s"} · tokens: ${limit.join(", ")}${c ? ` · about $${c.toFixed(2)} this month` : ""}${cached}`)));
  };
  const clearAll = action("Clear all token counts", async () => {
    if (!confirmInline(clearAll, "Click again: clears every provider's, bot's and person's counts, and restarts all limits")) return;
    await rpc("adminClearUsage", { scope: "" });
    toast("All token counts cleared");
    await showProviders();
  }, "btn btn-quiet");
  const botUsage = (usage.this_month || []).filter((u) => u.scope.startsWith("bot:") || u.scope.startsWith("user:"))
    .sort((a, b) => (b.input_tokens + b.output_tokens) - (a.input_tokens + a.output_tokens)).slice(0, 12);
  dialog({
    title: "Model providers",
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Where bots' models run. Add hosted services (Anthropic, OpenAI, OpenRouter…) or servers on your network (text-generation-webui, LM Studio, another Ollama). Each one's name is the backend bots choose. Limits stop a busy room from running up a bill."),
      ...Object.entries(res.missing || {}).map(([name, n]) => h("div", { class: "warn-note stack-tight", role: "alert" },
        h("strong", {}, `${n} bot${n === 1 ? "" : "s"} use${n === 1 ? "s" : ""} “${name}”, which isn't set up`),
        h("p", {}, name === "ollama"
          ? "It was the Ollama provider set at startup, which now only appears when OLLAMA_HOST is set, or with MCP_OLLAMA=1 (or -ollama) for Ollama on this computer. Add a provider here named “ollama”, or move those bots to another provider in their editors."
          : `Add a provider named “${name}”, or move those bots to another provider in their editors.`))),
      (res.providers || []).length || (res.startup || []).length
        ? h("div", { class: "pick-list" }, (res.providers || []).map((p) => row(p, true)), (res.startup || []).map((p) => row(p, false)))
        : h("p", {}, "No providers yet."),
      ...modelCheckSection(res),
      botUsage.length ? h("details", { class: "more" }, h("summary", {}, "Usage this month by bot and person"),
        h("table", { class: "usage" }, h("thead", {}, h("tr", {}, h("th", {}, "Who"), h("th", {}, "Replies"), h("th", {}, "Tokens in"), h("th", {}, "Tokens out"), h("th", {}, h("span", { class: "visually-hidden" }, "Clear")))),
          h("tbody", {}, botUsage.map((u) => {
            const name = u.scope.startsWith("bot:") ? profileOf("bot", u.scope.slice(4)).name : profileOf("user", u.scope.slice(5)).name + " (written for them)";
            const clear = h("button", { type: "button", class: "btn btn-quiet btn-sm", title: `Clear ${name}'s counts` }, "Clear");
            clear.addEventListener("click", async () => {
              if (!confirmInline(clear, "Sure?")) return;
              await rpc("adminClearUsage", { scope: u.scope }).catch(fail);
              await showProviders();
            });
            return h("tr", {}, h("td", {}, name), h("td", {}, String(u.calls)), h("td", {}, fmtTokens(u.input_tokens)), h("td", {}, fmtTokens(u.output_tokens)), h("td", {}, clear));
          })))) : null,
      h("div", { class: "stack-tight" }, h("p", { class: "section-label" }, "Search by meaning"),
        h("p", { class: "subtle" }, sem.configured
          ? `On: ${sem.settings.model} on ${sem.settings.provider}${sem.on ? "" : " (that provider is gone: search works on words only)"}. Message search and the passages bots read from documents match what text means, not only its words.`
          : "Off: searches match words. With an embedding model (for example nomic-embed-text on Ollama), they also find messages and document passages that mean the same thing in other words."),
        h("div", {}, h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => editSemantic(sem, res.providers || []) }, sem.configured ? "Change…" : "Set up…")))),
    actions: [clearAll, h("span", { class: "spacer" }), action("Add provider", async () => editProvider(null), "btn btn-primary")],
  });
}

// modelCheckSection: Ollama models without a chat template, and models
// whose replies ran past their turn (chat/modelcheck.go).
export function modelCheckSection(res) {
  const ollama = [...(res.providers || []), ...(res.startup || [])].filter((p) => p.kind === "ollama");
  const warn = (res.ran_on || []).map((n) => h("p", { class: "warn-text" },
    `⚠ ${n.model} (on ${n.backend}) wrote past the end of its reply ${n.count === 1 ? "once" : n.count + " times"}, last ${new Date(n.last).toLocaleString()}. The extra text was cut off; check its models to fix it.`));
  if (!ollama.length) return warn;
  return [...warn, h("div", { class: "row wrap" }, ollama.map((p) =>
    h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => checkModels(p.name, res).catch(fail) }, `Check ${p.name}'s models`)))];
}

// checkModels lists an Ollama backend's models and what's wrong with them.
export async function checkModels(backend, res) {
  const r = await rpc("adminCheckModels", { backend });
  const bad = (r.models || []).filter((m) => m.problem);
  const usedBy = (m) => (r.bots?.[m] || []).join(", ");
  dialog({
    title: `${backend}'s models`,
    wide: true,
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, bad.length
        ? `${bad.length} of ${r.models.length} need attention. A model without a chat template sees the conversation as one run of text and writes both sides of it.`
        : `All ${r.models.length} models have a chat template and stop words.`),
      h("div", { class: "pick-list" }, (r.models || []).map((m) => h("div", { class: "pick static" },
        h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, m.problem ? "⚠" : "✓"),
        h("span", { class: "who" }, h("strong", {}, m.model, m.format ? h("span", { class: "badge" }, res.chat_formats?.[m.format] || m.format) : null),
          h("small", {}, m.problem || "Looks fine.", usedBy(m.model) ? ` · used by ${usedBy(m.model)}` : "")),
        m.fix_name ? h("button", { type: "button", class: "btn btn-sm", onclick: () => fixModel(backend, m, r, res) }, "Fix…") : null)))),
    actions: [h("span", { class: "spacer" }), h("button", { type: "button", class: "btn", onclick: () => showProviders().catch(fail) }, "Back")],
  });
}

function fixModel(backend, m, r, res) {
  const name = h("input", { value: m.fix_name, spellcheck: "false" });
  const fmt = h("select", {}, az(Object.entries(res.chat_formats || {}), ([, l]) => l).map(([id, label]) => h("option", { value: id, selected: id === m.suggest }, label)));
  const bots = r.bots?.[m.model] || [];
  const move = h("input", { type: "checkbox", checked: bots.length > 0 });
  dialog({
    form: true,
    title: "Make a chat version",
    body: h("div", { class: "stack" },
      h("p", {}, `This makes a new model in Ollama from ${m.model}'s weights (nothing is copied or downloaded), with a chat template and stop words. ${m.model} stays as it is.`),
      h("label", {}, "New model's name", name),
      h("label", {}, "Chat format", fmt),
      h("p", { class: "subtle" }, "Most fine-tuned models on Hugging Face use ChatML. If the model card shows [INST], choose Mistral; Llama 3 and Gemma models use their own. Not sure? Try ChatML and ask a bot a question: one answer that stops means it's right."),
      bots.length ? h("label", { class: "pick-check" }, move, h("span", {}, `Switch ${bots.join(", ")} to the new model`)) : null),
    actions: [h("span", { class: "spacer" }), action("Make it", async () => {
      const out = await rpc("adminFixModel", { backend, from: m.model, name: name.value.trim(), format: fmt.value, move_bots: move.checked });
      toast(`Made ${out.name}.` + (out.moved?.length ? ` ${out.moved.join(", ")} now use${out.moved.length === 1 ? "s" : ""} it.` : ""));
      await checkModels(backend, res);
    }, "btn btn-primary")],
  });
}

// editSemantic picks the embedding model for search by meaning.
export function editSemantic(sem, providers) {
  const usable = providers.filter((p) => p.kind === "ollama" || p.kind === "openai");
  const cur = sem.settings || {};
  const prov = h("select", {}, az(usable, (p) => p.name).map((p) => h("option", { value: p.name, selected: p.name === cur.provider }, `${p.name} (${p.label || p.kind})${p.cloud ? " ☁" : ""}`)));
  const model = h("input", { value: cur.model || "", spellcheck: "false", placeholder: "nomic-embed-text", "aria-label": "Embedding model name" });
  const picker = modelPicker(prov, model, { auto: true, defaultLabel: "Choose an embedding model…" });
  const note = h("p", { class: "subtle", role: "status" });
  const cfg = () => ({ provider: prov.value, model: model.value.trim() });
  const cloudNote = () => {
    const p = usable.find((x) => x.name === prov.value);
    note.textContent = p?.cloud ? "This provider is outside your network: message and document text will be sent to it to be indexed." : "";
  };
  prov.addEventListener("change", cloudNote);
  cloudNote();
  editorDialog({
    title: "Search by meaning",
    sections: [{ id: "semantic", label: "Search by meaning",
      hint: "An embedding model turns text into numbers that are close when meanings are close. Searches then find \"car\" in a message about an automobile. New messages and documents are indexed as they arrive; older ones when they're first searched.",
      els: [usable.length ? null : h("p", { class: "warn-text" }, "Add an Ollama or OpenAI-compatible provider first (embedding models run there). On Ollama: ollama pull nomic-embed-text."),
        h("div", { class: "grid-2 align-start" }, h("label", {}, "Provider", prov), h("div", { class: "field" }, h("span", { class: "field-title" }, "Embedding model"), picker.el)), note,
        h("p", { class: "subtle" }, "Encrypted messages are never indexed. Changing the model indexes everything again.")] }],
    actions: [
      sem.configured ? action("Turn off", async () => { await rpc("adminSaveSemantic", { clear: true }); toast("Search by meaning is off."); await showProviders(); }, "btn btn-quiet") : null,
      h("span", { class: "spacer" }),
      action("Check", async () => { const r = await rpc("adminTestSemantic", cfg()); note.textContent = `It works: vectors of ${r.dimensions} numbers.`; }, "btn btn-quiet"),
      usable.length ? action("Save", async () => { await rpc("adminSaveSemantic", cfg()); toast("Search by meaning is on."); await showProviders(); }, "btn btn-primary") : null,
    ].filter(Boolean),
  });
}

export function editProvider(p) {
  const isNew = !p;
  p = p || {};
  const preset = h("select", {}, az(PROVIDER_PRESETS, (x) => x.label, (x) => x.id === "custom").map((x) => h("option", { value: x.id }, x.label)));
  const f = {
    name: h("input", { value: p.name || "", disabled: !isNew, spellcheck: "false", placeholder: "e.g. claude" }),
    label: h("input", { value: p.label || "", maxlength: "60", placeholder: "shown to people, e.g. Anthropic" }),
    kind: p.kind || "anthropic",
    base: h("input", { value: p.base_url || "", spellcheck: "false" }),
    key: h("input", { type: "password", autocomplete: "off", placeholder: p.has_api_key ? "unchanged" : "" }),
    model: h("input", { value: p.default_model || "", spellcheck: "false", placeholder: "model name", "aria-label": "Default model name", hidden: true }),
    cloud: h("input", { type: "checkbox", checked: isNew ? true : !!p.cloud }),
    daily: h("input", { type: "number", min: "0", step: "1000", value: p.daily_tokens || "", placeholder: "no limit" }),
    monthly: h("input", { type: "number", min: "0", step: "10000", value: p.monthly_tokens || "", placeholder: "no limit" }),
    priceIn: h("input", { type: "number", min: "0", step: "0.01", value: p.price_in || "", placeholder: "optional" }),
    priceOut: h("input", { type: "number", min: "0", step: "0.01", value: p.price_out || "", placeholder: "optional" }),
    timeout: h("input", { type: "number", min: "10", max: "3600", step: "10", value: p.timeout_seconds || "", placeholder: "300 (default)" }),
    concurrent: h("input", { type: "number", min: "1", max: "64", step: "1", value: p.max_concurrent || "", placeholder: "no limit" }),
    ctx: h("input", { type: "number", min: "512", max: "1048576", step: "1024", value: p.context_length || "", placeholder: "the server's own" }),
    cache: h("select", { id: "prov-cache" },
      h("option", { value: "" }, "Off"),
      h("option", { value: "on" }, "On: kept 5 minutes"),
      h("option", { value: "long" }, "On: kept 1 hour (Anthropic; writing it costs more)")),
    reuse: h("select", { id: "prov-reuse" },
      h("option", { value: "10m" }, "For 10 minutes"),
      h("option", { value: "" }, "For 1 hour"),
      h("option", { value: "24h" }, "For 24 hours"),
      h("option", { value: "off" }, "Off")),
    reuseStore: h("select", { id: "prov-reuse-store" },
      h("option", { value: "" }, "In memory (gone on restart)"),
      h("option", { value: "stored" }, "In the database, encrypted")),
    priceRead: h("input", { type: "number", min: "0", step: "0.001", value: p.price_cache_read || "", placeholder: "the usual share" }),
    priceWrite: h("input", { type: "number", min: "0", step: "0.01", value: p.price_cache_write || "", placeholder: "the usual share" }),
  };
  f.cache.value = p.cache === "off" ? "" : p.cache || ""; // "off": saved before Off was the default
  f.reuse.value = p.reuse || "";
  f.reuseStore.value = p.reuse_store || "";
  let models = p.models || [];
  // Default model: a drop-down of every model the server has (refreshed with
  // ↻, and whenever the address or key changes), plus "Other…" to type one.
  // f.model holds the value that's saved.
  const modelSel = h("select", { id: "prov-default-model" });
  const modelRefresh = h("button", { type: "button", class: "btn btn-quiet btn-icon", title: "Ask the server for its models again", "aria-label": "Refresh the model list" }, "↻");
  const modelStatus = h("p", { class: "subtle model-status", role: "status" });
  const fillModels = () => {
    const cur = f.model.value.trim();
    const opts = [h("option", { value: "" }, models.length ? "None (bots name their own)" : "None yet: press ↻ to list the server's models")];
    for (const m of az(models)) opts.push(h("option", { value: m }, m));
    if (cur && !models.includes(cur)) opts.push(h("option", { value: cur }, models.length ? `${cur} (not on this server now)` : cur));
    opts.push(h("option", { value: "__other__" }, "Other… (type a name)"));
    modelSel.replaceChildren(...opts);
    modelSel.value = cur;
    f.model.hidden = true;
  };
  modelSel.addEventListener("change", () => {
    if (modelSel.value === "__other__") { f.model.hidden = false; f.model.value = ""; f.model.focus(); return; }
    f.model.value = modelSel.value;
    f.model.hidden = true;
  });
  fillModels();
  const help = h("p", { class: "subtle" });
  const ctxRow = h("div", { class: "stack-tight" },
    h("label", {}, h("span", {}, "Context length ", h("span", { class: "sub" }, "tokens the model works with (num_ctx), e.g. 8192")), f.ctx),
    h("p", { class: "subtle" }, "Ollama loads models with a small window unless told otherwise (often 2048 or 4096 tokens). A bot's instructions, skills and a long conversation " +
      "can be longer than that; Ollama then cuts the start, and the model may answer nothing. More needs more memory (the model reloads with it)."));
  const cacheRow = h("div", { class: "stack-tight" },
    h("label", { for: "prov-cache" }, h("span", {}, "Prompt caching ", h("span", { class: "sub" }, "cheaper repeats of the start of a prompt"))), f.cache,
    h("div", { class: "grid-2" },
      h("label", {}, h("span", {}, "Price of cached input ", h("span", { class: "sub" }, "$ per million tokens read")), f.priceRead),
      h("label", {}, h("span", {}, "Price of caching ", h("span", { class: "sub" }, "$ per million tokens written")), f.priceWrite)),
    h("p", { class: "subtle" }, "The service bills the start of a prompt it saw moments ago at a fraction of the input price (Anthropic: a tenth or less, and 1.25× to write it; OpenAI: half or less, and 1.25× to write it from GPT-5.6 on). " +
      "Each bot also chooses what's cached, under Prompt caching in its Model settings (Nothing unless set): its instructions and tools, or the conversation too. Nothing new is sent: the service keeps what it was sent anyway for a few minutes, for this API key only. " +
      "Off unless turned on here. Encrypted chats are never cached. OpenAI caches on its own either way; Off only stops Lounge from marking what to cache (GPT-5.6 and later) and grouping a conversation's requests. Leave the prices empty to estimate them from Price in."));
  const reuseRow = h("div", { class: "stack-tight" },
    h("div", { class: "grid-2" },
      h("label", { for: "prov-reuse" }, h("span", {}, "Reuse answers ", h("span", { class: "sub" }, "to the same request again")), f.reuse),
      h("label", { for: "prov-reuse-store" }, h("span", {}, "Keep them ", h("span", { class: "sub" }, "until they expire")), f.reuseStore)),
    h("p", { class: "subtle" }, "When an app or agent using the API, or background work (draft translations, feed summaries, the evaluation grader), sends exactly the same request again at temperature 0, " +
      "the answer it got is returned without asking the model, so it costs nothing. Only to the same API key or person, never someone else's. Never for replies in conversations: Regenerate always gets a new answer. " +
      "In the database, answers are encrypted and outlast a restart (this needs the server's secret key; without one they stay in memory). Changing either setting forgets what was kept."));
  const keyRow = h("label", {}, "API key", f.key);
  const status = h("div", { class: "subtle probe", role: "status" });
  const applyPreset = (fill) => {
    const x = PROVIDER_PRESETS.find((y) => y.id === preset.value);
    f.kind = x.kind;
    ctxRow.hidden = x.kind !== "ollama";
    cacheRow.hidden = x.kind !== "anthropic" && x.kind !== "openai";
    help.textContent = x.help;
    keyRow.querySelector("input").placeholder = p.has_api_key ? "unchanged" : x.key ? "" : "only if the server needs one";
    if (fill) {
      if (isNew && x.name) f.name.value = x.name;
      const presetLabel = (y) => y.id === "anthropic" ? "Anthropic" : y.label;
      if (x.id !== "custom") f.label.value = presetLabel(x);
      else if (PROVIDER_PRESETS.some((y) => y.id !== "custom" && presetLabel(y) === f.label.value)) f.label.value = ""; // not a leftover from another preset
      f.base.value = x.base;
      f.base.placeholder = x.kind === "anthropic" ? "https://api.anthropic.com (default)" : x.id === "openai" ? "https://api.openai.com (default)" : "http://host:port";
      f.cloud.checked = !/^http:\/\/(192\.168|10\.|172\.(1[6-9]|2\d|3[01])\.|127\.|localhost)/.test(x.base) && x.kind !== "ollama";
    }
  };
  if (isNew) { preset.addEventListener("change", () => applyPreset(true)); applyPreset(true); }
  else {
    const guess = PROVIDER_PRESETS.find((x) => x.kind === p.kind && x.base && p.base_url?.startsWith(x.base)) || PROVIDER_PRESETS.find((x) => x.kind === p.kind && !x.base && !p.base_url) || PROVIDER_PRESETS.find((x) => x.id === (p.kind === "ollama" || p.kind === "optillm" ? p.kind : "custom"));
    preset.value = guess.id; applyPreset(false);
  }
  const read = () => ({
    name: f.name.value.trim(), kind: f.kind, label: f.label.value.trim(), base_url: f.base.value.trim(), api_key: f.key.value.trim(),
    default_model: f.model.value.trim(), models, cloud: f.cloud.checked,
    daily_tokens: Number(f.daily.value) || 0, monthly_tokens: Number(f.monthly.value) || 0,
    price_in: Number(f.priceIn.value) || 0, price_out: Number(f.priceOut.value) || 0,
    timeout_seconds: Number(f.timeout.value) || 0, max_concurrent: Number(f.concurrent.value) || 0,
    context_length: f.kind === "ollama" ? Number(f.ctx.value) || 0 : 0,
    cache: f.cache.value, reuse: f.reuse.value, reuse_store: f.reuseStore.value, price_cache_read: Number(f.priceRead.value) || 0, price_cache_write: Number(f.priceWrite.value) || 0,
  });
  let checking = 0;
  // check asks the server (with the settings on screen) for its models.
  // quiet: only the model list's own status line changes (automatic refreshes).
  const check = async ({ quiet = false } = {}) => {
    const my = ++checking;
    if (!quiet) status.replaceChildren("Checking…");
    modelStatus.textContent = "Asking the server for its models…";
    modelRefresh.disabled = true;
    let r;
    try { r = await rpc("adminCheckProvider", read()); }
    catch (err) { r = { ok: false, error: err.message }; }
    if (my !== checking) return;
    modelRefresh.disabled = false;
    if (!r.ok) {
      modelStatus.textContent = `Couldn't list models: ${r.error}`;
      if (!quiet) status.replaceChildren(h("p", { class: "warn" }, "Couldn't connect: " + r.error));
      return;
    }
    models = r.models || [];
    if (!f.model.value.trim() && models.length) f.model.value = models[0];
    fillModels();
    modelStatus.textContent = models.length ? `${models.length} model${models.length === 1 ? "" : "s"} available.` : "The server listed no models; choose Other… to type a name.";
    if (!quiet) status.replaceChildren(h("p", {}, `Connected. ${models.length} model${models.length === 1 ? "" : "s"} available; bots on this provider can pick from them.`));
  };
  modelRefresh.addEventListener("click", () => check({ quiet: true }));
  // New address or key: list that server's models (once there's enough to try).
  const recheck = () => { if (f.base.value.trim() || f.key.value.trim() || p.has_api_key) check({ quiet: true }); };
  f.base.addEventListener("change", recheck);
  f.key.addEventListener("change", recheck);
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("adminDeleteProvider", { name: p.name });
    await rpc("adminClearUsage", { scope: "provider:" + p.name }).catch(() => {}); // its counts go too
    await refreshDirectory(); toast("Provider deleted"); await showProviders();
  }, "btn btn-danger-quiet"));
  if (!isNew) {
    const clear = action("Clear token counts", async () => {
      if (!confirmInline(clear, "Click again: clears today's and this month's counts, which restarts its limits")) return;
      await rpc("adminClearUsage", { scope: "provider:" + p.name });
      toast(`Token counts for ${p.name} cleared`);
      await showProviders();
    }, "btn btn-quiet");
    acts.push(clear);
  }
  acts.push(h("span", { class: "spacer" }), action("Check connection", () => check()), action(isNew ? "Add provider" : "Save", async () => {
    await rpc("adminSaveProvider", read());
    ed.dirty.clean();
    await refreshDirectory(); toast(isNew ? "Provider added. Choose it as a bot's backend in the bot editor." : "Provider saved"); await showProviders();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add a model provider" : `Edit ${p.name}`,
    actions: acts,
    sections: [
      { id: "connection", label: "Connection", hint: "Which service, where it is, and how to sign in to it.", summary: () => f.label.value.trim() || f.name.value.trim(),
        els: [h("label", {}, "Service", preset), help,
          h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Name ", h("span", { class: "sub" }, "the backend bots choose")), f.name), h("label", {}, "Label", f.label)),
          h("label", {}, "Address", f.base), keyRow, status,
          h("label", { class: "pick-check" }, f.cloud, h("span", {}, "Runs outside your network ", h("span", { class: "subtle" }, "people see a \"cloud\" label on its bots' messages")))] },
      { id: "models", label: "Models", hint: "The model bots on this provider use unless they name one.", summary: () => f.model.value.trim(),
        els: [h("div", { class: "stack-tight model-picker" },
          h("label", { for: "prov-default-model" }, h("span", {}, "Default model ", h("span", { class: "sub" }, "for bots that don't name one"))),
          h("div", { class: "row model-row" }, modelSel, modelRefresh), f.model, modelStatus), ctxRow] },
      { id: "limits", label: "Limits & cost", hint: "How long a reply may take, how many at once, and how many tokens it may use.",
        els: [h("div", { class: "grid-2" },
        h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds per request, 10–3600")), f.timeout),
        h("label", {}, h("span", {}, "Requests at once ", h("span", { class: "sub" }, "1–64; the rest wait in line")), f.concurrent)),
      h("p", { class: "subtle" }, "Time limit: how long one reply may take; raise it for slow local models, lower it to give up sooner when a service hangs. " +
        "Requests at once: for Ollama, match its OLLAMA_NUM_PARALLEL (often 1–4) so requests queue here, where waiting doesn't use up the time limit and people see the bot is waiting. " +
        "When a service says it's busy, requests are retried a few times by themselves."),
      h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Tokens per day ", h("span", { class: "sub" }, "in + out, UTC days")), f.daily), h("label", {}, "Tokens per month", f.monthly)),
      h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Price in ", h("span", { class: "sub" }, "$ per million input tokens")), f.priceIn), h("label", {}, h("span", {}, "Price out ", h("span", { class: "sub" }, "$ per million output tokens")), f.priceOut)),
      h("p", { class: "subtle" }, "Prices are only for the estimate on this screen; check the provider's price list. When a limit is reached, its bots say so instead of replying until the day or month turns over. " +
        "Limits count every input token, cached ones included."),
      cacheRow, reuseRow] },
    ],
  });
  if (!isNew) check({ quiet: true }); // the server's models now, not the ones saved last time
}

// ---------------------------------------------------------------- admin: people and settings

export function changePassword() {
  const cur = h("input", { type: "password", autocomplete: "current-password", required: true });
  const next = h("input", { type: "password", autocomplete: "new-password", minlength: "8", required: true });
  const again = h("input", { type: "password", autocomplete: "new-password", minlength: "8", required: true });
  dialog({
    form: true,
    title: "Change password",
    body: h("div", { class: "stack" },
      h("label", {}, "Current password", cur),
      h("label", {}, h("span", {}, "New password ", h("span", { class: "sub" }, "at least 8 characters")), next),
      h("label", {}, "New password again", again),
      h("p", { class: "subtle" }, "You stay signed in here; you're signed out everywhere else, and your API tokens are revoked.")),
    actions: [action("Change password", async () => {
      if (next.value.length < 8) return dialogError("The new password needs at least 8 characters.");
      if (next.value !== again.value) return dialogError("The new passwords don't match.");
      const r = await post("/ui/auth/password", { current: cur.value, new: next.value });
      const n = r.tokens_revoked || 0; // a new password revokes your API tokens
      closeDialog(); toast(n === 0 ? "Password changed" : n === 1 ? "Password changed, and your API token was revoked" : `Password changed, and your ${n} API tokens were revoked`);
    }, "btn btn-primary")],
  });
  cur.focus();
}

// randomBelow returns a uniform random integer in [0, n): values from the
// top of the range that would favour small results are drawn again.
function randomBelow(n) {
  const limit = 2 ** 32 - (2 ** 32 % n);
  const v = new Uint32Array(1);
  do crypto.getRandomValues(v); while (v[0] >= limit);
  return v[0] % n;
}

export function randomPassword() {
  const words = "amber brook cedar delta ember fable grove harbor indigo juniper kettle lantern meadow nectar orbit pebble quartz river saffron timber umber violet willow".split(" ");
  const pick = () => words[randomBelow(words.length)];
  return `${pick()}-${pick()}-${pick()}-${randomBelow(90) + 10}`;
}

// passwordNote shows a password once, with a copy button, so the admin can pass it on.
export function passwordNote(user, pw) {
  const copy = h("button", { type: "button", class: "btn btn-quiet" }, "Copy");
  copy.addEventListener("click", async () => { try { await navigator.clipboard.writeText(pw); copy.textContent = "Copied"; } catch { copy.textContent = "Select and copy it"; } });
  return h("div", { class: "pw-note" }, h("p", {}, `Password for @${user}:`), h("div", { class: "pw-row" }, h("code", {}, pw), copy),
    h("p", { class: "subtle" }, "Pass it on privately; it isn't shown again. They can change it under Your profile → Change password."));
}

export async function showUsers(note) {
  const res = await rpc("adminUsers");
  const users = res.users || [];
  const row = (u) => {
    const badges = [u.is_me ? h("span", { class: "badge" }, "you") : null,
      u.is_admin ? h("span", { class: "badge admin" }, "admin") : null,
      u.fixed_admin ? h("span", { class: "badge", title: "Set with -admins when the server starts" }, "from startup") : null,
      u.mfa ? h("span", { class: "badge", title: "Signs in with a password and a code" }, "two-step") : null,
      u.passkeys ? h("span", { class: "badge", title: "Can sign in with a passkey" }, u.passkeys === 1 ? "passkey" : `${u.passkeys} passkeys`) : null].filter(Boolean);
    const acts = [];
    if (!u.fixed_admin && !(u.is_me && u.is_admin)) {
      acts.push(action(u.is_admin ? "Remove admin" : "Make admin", async () => {
        await rpc("adminSetAdmin", { id: u.id, admin: !u.is_admin });
        toast(u.is_admin ? `${u.display_name || u.id} is no longer an admin` : `${u.display_name || u.id} is now an admin`);
        await showUsers();
      }, "btn btn-quiet btn-sm"));
    }
    acts.push(action("Email…", async () => editUserEmail(u), "btn btn-quiet btn-sm"));
    acts.push(action("Download data", async () => downloadData(u.id), "btn btn-quiet btn-sm"));
    if (!u.is_me) acts.push(action("Sign out", async () => {
      const r = await rpc("adminEndSessions", { id: u.id }), who = u.display_name || u.id, n = r.tokens_revoked || 0;
      toast(n === 0 ? `${who} is signed out everywhere` : n === 1 ? `${who} is signed out everywhere, and their API token was revoked`
        : `${who} is signed out everywhere, and their ${n} API tokens were revoked`);
    }, "btn btn-quiet btn-sm"));
    acts.push(u.is_me ? action("Change password", async () => changePassword(), "btn btn-quiet btn-sm")
      : action("New password", async () => resetPassword(u), "btn btn-quiet btn-sm"));
    if (u.mfa && !u.is_me) {
      const off = action("Reset two-step", async () => {
        if (!confirmInline(off, "Click again to reset")) return;
        await rpc("adminResetMFA", { id: u.id });
        toast(`Two-step sign-in is off for @${u.id}; they can sign in with their password and set it up again`);
        await showUsers();
      }, "btn btn-quiet btn-sm");
      acts.push(off);
    }
    if (u.passkeys && !u.is_me) {
      const off = action("Remove passkeys", async () => {
        if (!confirmInline(off, "Click again to remove")) return;
        await rpc("adminRemovePasskeys", { id: u.id });
        toast(`@${u.id}'s passkeys are removed and they're signed out everywhere; they can sign in with their password`);
        await showUsers();
      }, "btn btn-quiet btn-sm");
      acts.push(off);
    }
    if (!u.is_me && !u.fixed_admin) {
      const del = action("Delete", async () => {
        if (!confirmInline(del, `Delete @${u.id}?`)) return;
        const r = await rpc("adminDeleteUser", { id: u.id });
        toast(`Deleted @${u.id}` + (r.left_rooms ? `, removed from ${r.left_rooms} room${r.left_rooms > 1 ? "s" : ""}` : ""));
        await refreshDirectory();
        await showUsers();
      }, "btn btn-danger-quiet btn-sm");
      acts.push(del);
    }
    return h("div", { class: "user-row" },
      avatar("user", u.id),
      h("div", { class: "who" }, h("strong", {}, u.display_name || u.id, " ", ...badges),
        h("small", {}, `@${u.id} · joined ${new Date(u.created_at).toLocaleDateString()}`),
        u.email ? h("small", {}, u.email, " ", u.email_verified ? h("span", { class: "ok" }, "✓ confirmed") : h("span", { class: "warn-text" }, "not confirmed")) : null),
      h("div", { class: "user-acts" }, acts));
  };
  const admins = users.filter((u) => u.is_admin);
  const n = (k) => `${k} account${k === 1 ? "" : "s"}`;
  const sections = sectioned([
    { id: "everyone", label: "Everyone", summary: () => n(users.length),
      hint: "Admins manage people, settings, generators and servers. Deleting someone removes their account, their direct chats with bots, and their place in rooms; their messages stay, and their username can't be used again.",
      els: [note || null, h("div", { class: "user-list" }, users.map(row))] },
    { id: "admins", label: "Admins", hint: "People who can manage this server.", summary: () => n(admins.length), els: h("div", { class: "user-list" }, admins.map(row)) },
  ], { remember: "users", rows: ".user-row", find: "Find a person" });
  if (note) sections.show("everyone");
  dialog({
    title: "Users",
    sheet: true,
    body: sections.el,
    actions: [h("span", { class: "spacer" }), action("Invite by email", async () => inviteUser(), "btn"), action("Add person", async () => addUser(), "btn btn-primary")],
  });
}

export function addUser() {
  const user = h("input", { autocomplete: "off", spellcheck: "false", placeholder: "e.g. sam", pattern: "[a-z0-9][a-z0-9_.\\-]{1,31}" });
  const name = h("input", { maxlength: "80", placeholder: "Sam Lee" });
  const pw = h("input", { type: "text", autocomplete: "off", spellcheck: "false", value: randomPassword(), minlength: "8" });
  const admin = h("input", { type: "checkbox" });
  const email = h("input", { type: "email", placeholder: "optional", autocapitalize: "none", spellcheck: "false" });
  const gen = h("button", { type: "button", class: "btn btn-quiet" }, "New suggestion");
  gen.addEventListener("click", () => { pw.value = randomPassword(); });
  dialog({
    form: true,
    title: "Add a person",
    body: h("div", { class: "stack" },
      h("div", { class: "grid-2" },
        h("label", {}, h("span", {}, "Username ", h("span", { class: "sub" }, "lowercase; they sign in with it")), user),
        h("label", {}, "Display name", name)),
      h("label", {}, h("span", {}, "Email ", h("span", { class: "sub" }, "they'll get a link to confirm it, if email is set up")), email),
      h("label", {}, h("span", {}, "Password ", h("span", { class: "sub" }, "at least 8 characters; they can change it")), h("div", { class: "pw-row" }, pw, gen)),
      h("label", { class: "pick-check" }, admin, h("span", {}, "Admin ", h("span", { class: "subtle" }, "can manage people, settings, generators and servers")))),
    actions: [action("Add person", async () => {
      const res = await rpc("adminCreateUser", { username: user.value.trim(), display_name: name.value.trim(), password: pw.value, admin: admin.checked, email: email.value.trim() });
      await refreshDirectory();
      await showUsers(passwordNote(res.user.id, pw.value));
    }, "btn btn-primary")],
  });
  user.focus();
}

export function resetPassword(u) {
  const pw = h("input", { type: "text", autocomplete: "off", spellcheck: "false", value: randomPassword(), minlength: "8" });
  dialog({
    form: true,
    title: `New password for ${u.display_name || u.id}`,
    body: h("div", { class: "stack" },
      h("label", {}, "New password", pw),
      h("p", { class: "subtle" }, `@${u.id} is signed out everywhere, their API tokens are revoked, and they sign in with this password next time.`)),
    actions: [action("Set password", async () => {
      if (pw.value.length < 8) return dialogError("Passwords need at least 8 characters.");
      await rpc("adminSetPassword", { id: u.id, password: pw.value });
      await showUsers(passwordNote(u.id, pw.value));
    }, "btn btn-primary")],
  });
}

export async function showSettings() {
  const res = await rpc("adminSettings");
  const boxes = new Map();
  const groups = [];
  for (const f of res.features || []) {
    let g = groups.find((x) => x.name === f.group);
    if (!g) groups.push(g = { name: f.group, items: [] });
    const box = h("input", { type: "checkbox", role: "switch", checked: !!res.values[f.key] });
    boxes.set(f.key, box);
    g.items.push(h("label", { class: "setting" }, box, h("span", {}, h("strong", {}, f.label), h("span", { class: "subtle" }, f.help))));
  }
  const sections = sectioned(groups.map((g, i) => ({
    id: "g" + i, label: g.name, hint: "Switch features on or off for everyone on this server, then Save settings. Admins can still create bots and rooms when those are off.",
    els: h("div", { class: "stack-tight" }, g.items),
    summary: () => { const on = g.items.filter((l) => l.querySelector("input").checked).length; return `${on} of ${g.items.length} on`; },
  })), { remember: "settings" });
  const dirty = dirtyGuard(sections.el, "settings");
  dialog({
    title: "Settings",
    sheet: true,
    guard: dirty.guard,
    body: sections.el,
    actions: [h("span", { class: "spacer" }), action("Save settings", async () => {
      const values = {};
      for (const [k, b] of boxes) values[k] = b.checked;
      await rpc("adminSaveSettings", { values });
      dirty.clean();
      await refreshDirectory();
      if (state.current) { renderHeader(); rerenderAll(); }
      closeDialog(true); toast("Settings saved");
    }, "btn btn-primary")],
  });
}

// ---------------------------------------------------------------- auto replies

export const AUTO_OFTEN = [
  ["addressed", "Only when named", "Only when its name comes up, or always in a direct conversation."],
  ["rarely", "Rarely", "Now and then (about 1 message in 7)."],
  ["sometimes", "Sometimes", "About 1 message in 3."],
  ["often", "Often", "About 2 messages in 3."],
  ["always", "Every message", "Answers every message, including other bots'."],
];
export const QUIET_CHOICES = [[0, "Never"], [5, "5 minutes"], [15, "15 minutes"], [30, "30 minutes"], [60, "1 hour"], [180, "3 hours"], [720, "12 hours"]];

export async function refreshAuto() {
  const c = state.current;
  if (!c || !state.models.length) return;
  try {
    const res = await rpc("autoReplies", { conversation_id: c.id });
    if (state.current?.id !== c.id) return;
    state.auto = res;
    const on = (res.auto_replies || []).filter((x) => x.setting.enabled);
    const btn = $("#btn-auto");
    btn.classList.toggle("on", on.length > 0);
    btn.title = on.length ? "Auto replies on: " + on.map((x) => profileOf(x.setting.kind, x.setting.id).name).join(", ")
      : "Auto replies: let bots, or a stand-in for you, reply on their own";
  } catch { /* not important */ }
}

// autoRow is the settings for one participant: bot, or your own stand-in.
export function autoRow(kind, id, current, canChange) {
  const a = current || { enabled: false, often: kind === "user" ? "addressed" : "sometimes",
    delay_min: kind === "user" ? 5 : 2, delay_max: kind === "user" ? 20 : 8, quiet_minutes: 0, max_per_hour: 20 };
  const dis = !canChange;
  const name = profileOf(kind, id).name;
  const on = h("input", { type: "checkbox", checked: !!a.enabled, disabled: dis });
  const often = h("select", { disabled: dis }, AUTO_OFTEN.map(([v, l]) => h("option", { value: v, selected: v === a.often }, l)));
  const oftenHelp = h("p", { class: "subtle" });
  const dmin = h("input", { type: "number", min: "0", max: "3600", value: a.delay_min ?? 0, disabled: dis });
  const dmax = h("input", { type: "number", min: "0", max: "3600", value: a.delay_max ?? 0, disabled: dis });
  const quiet = h("select", { disabled: dis }, QUIET_CHOICES.map(([v, l]) => h("option", { value: v, selected: v === (a.quiet_minutes || 0) }, l)));
  if (a.quiet_minutes && !QUIET_CHOICES.some(([v]) => v === a.quiet_minutes)) quiet.append(h("option", { value: a.quiet_minutes, selected: true }, `${a.quiet_minutes} minutes`));
  const perHour = h("input", { type: "number", min: "1", max: "120", value: a.max_per_hour || 20, disabled: dis });
  let backend = null, model = null, instr = null;
  if (kind === "user") {
    backend = h("select", { disabled: dis }, az(state.models).map((m) => h("option", { value: m, selected: m === (a.backend || (state.models.includes("ollama") ? "ollama" : "")) }, m)));
    model = h("input", { value: a.model || "", placeholder: "e.g. llama3.1:8b", spellcheck: "false", disabled: dis, "aria-label": "Model name" });
    instr = h("textarea", { rows: "2", maxlength: "2000", disabled: dis, placeholder: "e.g. Keep it short and friendly. Never agree to plans for me." }, a.instructions || "");
  }
  const details = h("div", { class: "stack auto-details" },
    h("label", {}, "How often", often), oftenHelp,
    kind === "user" ? h("div", { class: "grid-2 align-start" }, h("label", {}, "Backend", backend),
      h("div", { class: "field" }, h("span", { class: "field-title" }, "Model"), modelPicker(backend, model, { auto: true, disabled: dis }).el)) : null,
    kind === "user" ? h("label", {}, h("span", {}, "Instructions for it ", h("span", { class: "sub" }, "it also follows your profile's persona")), instr) : null,
    h("div", { class: "grid-2" },
      h("label", {}, h("span", {}, "Wait at least ", h("span", { class: "sub" }, "seconds")), dmin),
      h("label", {}, h("span", {}, "and at most ", h("span", { class: "sub" }, "seconds")), dmax)),
    h("div", { class: "grid-2" },
      h("label", {}, "Speak up after a quiet spell of", quiet),
      h("label", {}, "At most, per hour", perHour)));
  const sync = () => {
    details.hidden = !on.checked;
    oftenHelp.textContent = AUTO_OFTEN.find((o) => o[0] === often.value)[2];
  };
  on.addEventListener("change", sync);
  often.addEventListener("change", sync);
  sync();
  const title = kind === "user" ? "Reply for me automatically" : name;
  const el = h("div", { class: "auto-row" + (dis ? " locked" : "") },
    h("label", { class: "pick-check auto-head" }, on, kind === "bot" ? avatar("bot", id, "sm") : null,
      h("span", {}, h("strong", {}, title), dis ? h("span", { class: "subtle" }, " (set by the room's creator or the bot's maker)") : null)),
    details);
  return {
    el, kind, id, canChange,
    changed: () => true,
    read: () => ({
      kind, id, enabled: on.checked, often: often.value,
      delay_min: Math.max(0, Number(dmin.value) || 0), delay_max: Math.max(Number(dmin.value) || 0, Number(dmax.value) || 0),
      quiet_minutes: Number(quiet.value) || 0, max_per_hour: Number(perHour.value) || 20,
      ...(kind === "user" ? { backend: backend.value, model: model.value.trim(), instructions: instr.value.trim() } : {}),
    }),
  };
}

export async function showAutoReplies() {
  const c = state.current;
  if (!c) return;
  await refreshAuto();
  const res = state.auto || { auto_replies: [], bots_you_can_set: {}, you_can_set_yours: false };
  const find = (kind, id) => (res.auto_replies || []).find((x) => x.setting.kind === kind && x.setting.id === id);
  const rows = [];
  const bots = c.participants.filter((p) => p.kind === "bot");
  for (const b of bots) rows.push(autoRow("bot", b.id, find("bot", b.id)?.setting, !!res.bots_you_can_set?.[b.id]));
  const mine = res.you_can_set_yours && featureOn("stand_ins") ? autoRow("user", state.me.id, find("user", state.me.id)?.setting, true) : null;
  const others = (res.auto_replies || []).filter((x) => x.setting.kind === "user" && x.setting.id !== state.me.id && x.setting.enabled)
    .map((x) => profileOf("user", x.setting.id).name);
  const editable = rows.filter((r) => r.canChange).concat(mine ? [mine] : []);
  const intro = "With auto replies, bots join in on their own, without being @mentioned, and can even answer each other. " +
    "They may stay quiet when they have nothing to add. To keep them from talking forever, they pause after 8 messages in a row without a person typing, until someone writes.";
  const onOff = (r) => () => r.el.querySelector(".auto-head input")?.checked ? "On" : "Off";
  // One section per bot (and you), so each one's settings have room.
  const sections = rows.map((r, i) => ({ id: "bot-" + r.id, label: profileOf("bot", r.id).name, hint: i === 0 ? intro : "", els: r.el, summary: onOff(r) }));
  if (!rows.length) sections.push({ id: "none", label: "Bots", hint: intro, els: h("p", { class: "subtle" }, "No bots here yet. Invite one to let it reply on its own.") });
  if (mine) sections.push({ id: "me", label: "You", summary: onOff(mine), els: mine.el,
    hint: "A model writes as you, in your profile's persona, and posts under your name, marked \"auto\". Bots answer it as if you'd written it. Handy for role-play, or to keep a conversation going while you're away." });
  if (others.length) sections.at(-1).els = [sections.at(-1).els, h("p", { class: "subtle" }, `Also replying automatically: ${others.join(", ")}.`)];
  const ed = editorDialog({
    title: "Auto replies",
    what: "auto-reply settings",
    sections,
    actions: editable.length ? [h("span", { class: "spacer" }), action("Save", async () => {
      for (const r of editable) {
        await rpc("setAutoReply", { conversation_id: c.id, ...r.read() });
      }
      ed.dirty.clean();
      await refreshAuto();
      closeDialog(true);
      toast("Auto replies saved");
    }, "btn btn-primary")] : [],
  });
}
