// Lounge — pictures, videos, reading aloud, dictation and slideshows.

import { az,
  $, avatar, convName, fill, h, isMember, profileOf, refreshDirectory, renderHeader,
  renderMembers, renderSidebar, renderTyping, rpc, sentence, showAuth, start, state, toast,
  watchClip
} from "./app.js";
import {
  clearReply, dayLabel, docExt, isClip, mediaURL, pictureLabel, pictureURL, scrollToBottom,
  timeFmt
} from "./chat.js";
import {
  action, closeDialog, confirmInline, dialog, dialogError, editorDialog, showProfile
} from "./dialogs.js";
import {
  addFiles, modelPicker
} from "./code.js";
import { backendInfo } from "./admin.js";


// ---------------------------------------------------------------- pictures

// on: is a server feature switched on? (Admins switch them in Settings.)
export const featureOn = (key) => state.features[key] !== false;
export const imagesReady = () => featureOn("pictures") && state.images.enabled && state.images.generators.length > 0;

export function updateImageUI() {
  $("#btn-image").hidden = !imagesReady();
  $("#btn-generators").hidden = !(state.images.enabled && state.me?.is_admin);
  $("#btn-published").hidden = !(state.me?.is_admin && featureOn("files"));
  $("#btn-codeadmin").hidden = !state.me?.is_admin;
  $("#btn-consoleadmin").hidden = !state.me?.is_admin;
  $("#btn-backups").hidden = !state.me?.is_admin;
  $("#btn-mcpservers").hidden = !state.me?.is_admin;
  $("#btn-activity").hidden = !state.me?.is_admin;
  $("#btn-videogens").hidden = !(state.videos.enabled && state.me?.is_admin);
  $("#btn-video").hidden = !videosReady();
  const cmds = [imagesReady() ? "/image" : "", videosReady() ? "/video" : ""].filter(Boolean);
  // Whole sentences, so each can be translated (i18n.js).
  $("#hint").textContent = cmds.length > 1 ? "Enter sends, Shift+Enter adds a line. Type @ to call on someone, : for emoji, or /image or /video and a description to create a picture or a short video."
    : cmds[0] === "/image" ? "Enter sends, Shift+Enter adds a line. Type @ to call on someone, : for emoji, or /image and a description to create a picture."
    : cmds[0] === "/video" ? "Enter sends, Shift+Enter adds a line. Type @ to call on someone, : for emoji, or /video and a description to create a short video."
    : "Enter sends, Shift+Enter adds a line. Type @ to call on someone, : for emoji.";
}

export const SHAPES = [["square", "Square"], ["portrait", "Portrait"], ["landscape", "Landscape"]];

export function segmented(name, options, value) {
  return h("div", { class: "seg", role: "radiogroup" }, options.map(([v, label]) =>
    h("label", {}, h("input", { type: "radio", name, value: v, checked: v === value }), h("span", {}, label))));
}

// lastPictureSeed: the seed of the newest made picture loaded in this conversation.
export function lastPictureSeed() {
  for (let i = state.msgs.length - 1; i >= 0; i--) {
    const imgs = state.msgs[i].data?.images || [];
    for (let j = imgs.length - 1; j >= 0; j--) {
      const x = imgs[j];
      if (x.seed > 0 && x.source !== "upload" && !isClip(x)) return x.seed;
    }
  }
  return 0;
}

// networkPicker: a generator's LoRAs and embeddings, to type into a prompt
// field the way the generator reads them: <lora:name:strength> (the same
// LoRA again changes its strength) or the embedding's name; with leaveOut,
// a negative embedding can go there instead. Only names the generator
// listed can be added, and the rows show only when it lists some.
// fill sets the lists; load asks the server for a generator's.
export function networkPicker({ id, target, leaveOut, loraHint, embHint }) {
  let loraNames = [], embNames = [], asked = 0;
  const loraList = h("datalist", { id: `${id}-loras` }), embList = h("datalist", { id: `${id}-embeddings` });
  const lora = h("input", { id: `${id}-lora`, list: `${id}-loras`, autocomplete: "off", maxlength: "200", placeholder: "Start typing a name" });
  const loraWeight = h("input", { type: "number", class: "lora-weight", min: "-4", max: "4", step: "0.05", value: "1", "aria-label": "LoRA strength", title: "Strength: 1 = as trained, lower = subtler" });
  const emb = h("input", { id: `${id}-embedding`, list: `${id}-embeddings`, autocomplete: "off", maxlength: "200", placeholder: "Start typing a name" });
  // putIn adds a comma-separated item to a field, or swaps it for the one
  // that matches `same` (the same LoRA at another strength).
  const putIn = (field, item, same) => {
    const v = field.value, limit = Number(field.getAttribute("maxlength")) || 1000;
    const next = same && same.test(v) ? v.replace(same, item) : v.trim() ? v.replace(/[\s,]*$/, "") + ", " + item : item;
    if (next.length > limit) { dialogError(`There's no room for that: the limit is ${limit} characters.`); return false; }
    field.value = next;
    dialogError("");
    return true;
  };
  const reEscape = (x) => x.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const addLora = () => {
    const name = lora.value.trim(), w = Number(loraWeight.value);
    if (!loraNames.includes(name)) return dialogError("Pick a LoRA from the list.");
    if (loraWeight.value === "" || !Number.isFinite(w) || w < -4 || w > 4) return dialogError("LoRA strength must be between -4 and 4.");
    if (putIn(target, `<lora:${name}:${Math.round(w * 100) / 100}>`, new RegExp(`<lora:${reEscape(name)}(?::[^>]*)?>`))) { lora.value = ""; lora.focus(); }
  };
  const addEmbedding = (field) => {
    const name = emb.value.trim();
    if (!embNames.includes(name)) return dialogError("Pick an embedding from the list.");
    if (field.value.split(",").map((x) => x.trim()).includes(name) || putIn(field, name)) { emb.value = ""; emb.focus(); }
  };
  const loraRow = h("div", { class: "field", hidden: true },
    h("label", { class: "field-title", for: `${id}-lora` }, h("span", {}, "LoRA ", h("span", { class: "sub" }, loraHint))),
    h("div", { class: "row seed-row" }, lora, loraWeight,
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: addLora }, "Add")), loraList);
  const embRow = h("div", { class: "field", hidden: true },
    h("label", { class: "field-title", for: `${id}-embedding` }, h("span", {}, "Embedding ", h("span", { class: "sub" }, embHint))),
    h("div", { class: "row seed-row" }, emb,
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => addEmbedding(target) }, "Add"),
      leaveOut ? h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => addEmbedding(leaveOut) }, "Add to Leave out") : null), embList);
  const fill = (loras, embs) => {
    loraNames = loras; embNames = embs;
    loraList.replaceChildren(...loras.map((n) => h("option", { value: n })));
    embList.replaceChildren(...embs.map((n) => h("option", { value: n })));
    loraRow.hidden = !loras.length; embRow.hidden = !embs.length;
  };
  const reset = () => { asked++; fill([], []); };
  const load = async (backend) => {
    reset();
    const mine = asked;
    if (!backend) return;
    try {
      const r = await rpc("imageOptions", { backend });
      if (mine === asked) fill(r.loras || [], r.embeddings || []);
    } catch { /* none to offer */ }
  };
  return { rows: [loraRow, embRow], fill, load, reset };
}

export function createPicture(prefill = {}) {
  if (!state.current) return;
  const o = prefill.settings || {};
  const prompt = h("textarea", { id: "pic-prompt", rows: "3", maxlength: "1000", placeholder: "A lighthouse on a cliff at night, stormy sea, warm light in the window" }, prefill.prompt || "");
  const negative = h("input", { id: "pic-negative", maxlength: "1000", value: prefill.negative || "", placeholder: "text, watermark, extra fingers" });
  const gens = state.images.generators;
  const gen = gens.length > 1 ? h("select", {}, az(gens, (g) => g.name).map((g) => h("option", { value: g.name, selected: g.name === prefill.backend }, g.name))) : null;
  const genInfo = () => gens.find((g) => g.name === (gen?.value || prefill.backend)) || gens[0] || {};
  // Settings: empty means the generator's default.
  const seed = h("input", { type: "number", id: "pic-seed", min: "0", step: "1", inputmode: "numeric", value: o.seed > 0 ? o.seed : "", placeholder: "random" });
  const lastSeed = lastPictureSeed();
  const useLast = h("button", { type: "button", class: "btn btn-quiet btn-sm", disabled: !lastSeed, title: lastSeed ? `Seed ${lastSeed}` : "No pictures here yet" }, "Last picture's");
  const random = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "🎲 Random");
  const vary = h("input", { type: "range", min: "0", max: "1", step: "0.05", value: o.variation_strength || 0, "aria-label": "Variation" });
  const varyOut = h("output", {});
  const varyRow = h("label", {}, h("span", {}, "Variation ", h("span", { class: "sub" }, "0 = the same picture, small = a close variation of that seed's picture"), " ", varyOut), vary);
  const steps = h("input", { type: "number", min: "1", max: "150", value: o.steps || "", "aria-label": "Steps" });
  const cfg = h("input", { type: "number", min: "1", max: "30", step: "0.5", value: o.cfg_scale || "", "aria-label": "Guidance" });
  const sampler = h("select", { "aria-label": "Sampler" });
  const scheduler = h("select", { "aria-label": "Scheduler" });
  const hires = h("select", {}, [["", "Generator default"], ["on", "On: render small, then upscale with detail"], ["off", "Off"]].map(([v, l]) =>
    h("option", { value: v, selected: v === (o.hires_fix === true ? "on" : o.hires_fix === false ? "off" : "") }, l)));
  const nets = networkPicker({ id: "pic", target: prompt, leaveOut: negative,
    loraHint: "a style or subject add-on, added to your description", embHint: "a trained word; put negative ones in Leave out" });
  const fillChoices = async () => {
    const g = genInfo();
    nets.reset();
    steps.placeholder = String(g.steps || 25);
    cfg.placeholder = String(g.cfg_scale || 7);
    const set = (sel, list, cur, def) => {
      const opts = [h("option", { value: "" }, def ? `Default (${def})` : "Generator default")];
      for (const x of az(list)) opts.push(h("option", { value: x }, x));
      if (cur && !list.includes(cur)) opts.push(h("option", { value: cur }, cur));
      sel.replaceChildren(...opts);
      sel.value = cur || "";
    };
    set(sampler, [], o.sampler, g.sampler); set(scheduler, [], o.scheduler, g.scheduler);
    try {
      const r = await rpc("imageOptions", { backend: g.name });
      set(sampler, r.samplers || [], sampler.value || o.sampler, g.sampler);
      set(scheduler, r.schedulers || [], scheduler.value || o.scheduler, g.scheduler);
      scheduler.closest("label").hidden = !(r.schedulers || []).length && !o.scheduler;
      if (genInfo() === g) nets.fill(r.loras || [], r.embeddings || []);
    } catch { /* keep the defaults */ }
  };
  const syncVary = () => {
    varyRow.hidden = !seed.value;
    varyOut.textContent = Number(vary.value) ? Number(vary.value).toFixed(2) : "off";
  };
  useLast.addEventListener("click", () => { seed.value = lastSeed; syncVary(); });
  random.addEventListener("click", () => { seed.value = ""; vary.value = 0; syncVary(); });
  seed.addEventListener("input", syncVary);
  vary.addEventListener("input", syncVary);
  gen?.addEventListener("change", fillChoices);
  const advanced = !!(o.seed || o.steps || o.cfg_scale || o.sampler || o.scheduler || o.hires_fix !== undefined || prefill.negative);
  dialog({
    form: true,
    title: prefill.title || "Create a picture",
    body: h("div", { class: "stack" },
      h("label", {}, "Describe the picture", prompt),
      h("div", { class: "fieldset" }, h("span", { class: "field-label" }, "Shape"), segmented("shape", SHAPES, prefill.shape || "square")),
      h("details", { class: "more", open: advanced },
        h("summary", {}, "More options"),
        h("div", { class: "stack", style: "margin-top:12px" },
          h("label", {}, h("span", {}, "Leave out ", h("span", { class: "sub" }, "things you don't want in the picture")), negative),
          gen ? h("label", {}, "Generator", gen) : null,
          ...nets.rows,
          h("div", { class: "field" }, h("label", { class: "field-title", for: "pic-seed" }, h("span", {}, "Seed ", h("span", { class: "sub" }, "same seed + settings = same picture; reuse one to keep a look"))),
            h("div", { class: "row seed-row" }, seed, useLast, random)),
          varyRow,
          h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Steps ", h("span", { class: "sub" }, "more = more detail, slower")), steps),
            h("label", {}, h("span", {}, "Guidance (CFG) ", h("span", { class: "sub" }, "how closely it follows you")), cfg)),
          h("div", { class: "grid-2" }, h("label", {}, "Sampler", sampler), h("label", {}, "Scheduler", scheduler)),
          h("label", {}, "Hires fix", hires)))),
    actions: [action("Create picture", async () => {
      if (!prompt.value.trim()) return dialogError("Describe the picture you want.");
      const opts = {};
      if (seed.value) opts.seed = Number(seed.value);
      if (seed.value && Number(vary.value) > 0) opts.variation_strength = Number(vary.value);
      if (steps.value) opts.steps = Number(steps.value);
      if (cfg.value) opts.cfg_scale = Number(cfg.value);
      if (sampler.value) opts.sampler = sampler.value;
      if (scheduler.value) opts.scheduler = scheduler.value;
      if (hires.value) opts.hires_fix = hires.value === "on";
      await rpc("generateImage", {
        conversation_id: state.current.id, prompt: prompt.value.trim(), negative_prompt: negative.value.trim(),
        shape: $("#dialog input[name=shape]:checked")?.value || "square", backend: gen?.value || "", ...opts,
      });
      closeDialog();
    }, "btn btn-primary")],
  });
  syncVary();
  fillChoices();
  prompt.focus();
}

export function viewPicture(m, img) {
  const by = profileOf(m.author_kind, m.author_id).name;
  const row = (label, value) => value ? [h("dt", {}, label), h("dd", {}, String(value))] : [];
  const shape = img.width === img.height ? "square" : img.width > img.height ? "landscape" : "portrait";
  const uploaded = img.source === "upload";
  const clip = isClip(img);
  const kb = img.bytes ? (img.bytes > 1e6 ? `${(img.bytes / 1e6).toFixed(1)} MB` : `${Math.max(1, Math.round(img.bytes / 1e3))} KB`) : "";
  const member = isMember(state.current);
  dialog({
    title: clip ? `Video by ${by}` : uploaded ? `Photo shared by ${by}` : `Picture by ${by}`,
    wide: true,
    body: h("div", { class: "viewer" },
      clip ? h("video", { src: pictureURL(m, img), poster: img.from ? mediaURL(m.conversation_id, { id: img.from, format: "png" }) : undefined,
        controls: true, autoplay: true, loop: true, muted: true, playsinline: true, width: img.width || undefined, height: img.height || undefined,
        "aria-label": pictureLabel(img) })
        : h("img", { src: pictureURL(m, img), width: img.width || undefined, height: img.height || undefined, alt: pictureLabel(img) }),
      h("dl", { class: "meta" },
        ...(uploaded ? [...row("File", img.name), ...row("Caption", m.content)] : []),
        row("Prompt", img.prompt), row("Left out", img.negative_prompt),
        row("Length", clip && img.seconds ? `${img.seconds} s, ${img.frames} frames at ${img.fps} fps` : ""),
        row("Size", img.width ? `${img.width} × ${img.height}${kb ? ", " + kb : ""}` : kb), row("Seed", img.seed),
        ...(img.settings && !clip ? [
          ...row("Variation", img.settings.variation_strength ? `${img.settings.variation_strength} (seed ${img.settings.variation_seed})` : ""),
          ...row("Steps", img.settings.steps), ...row("Guidance", img.settings.cfg_scale),
          ...row("Sampler", [img.settings.sampler, img.settings.scheduler].filter(Boolean).join(", ")),
          ...row("Clip skip", img.settings.clip_skip > 1 ? img.settings.clip_skip : ""),
          ...row("Hires fix", img.settings.hires_fix ? `×${img.settings.hires_scale}, denoise ${img.settings.denoising_strength}` : "")] : []),
        row("Started from", clip && img.from ? (img.source === "animate" ? "an animated picture" : "a still painted first") : ""),
        row("Model", img.model), row("Generator", img.backend)),
      uploaded ? (() => {
        const seen = h("div", { class: "seen", hidden: true });
        rpc("photoDescription", { conversation_id: m.conversation_id, image_id: img.id }).then((r) => {
          if (!r.description) return;
          seen.replaceChildren(h("p", { class: "section-label" }, "What bots see"), h("p", {}, r.description));
          seen.hidden = false;
        }).catch(() => {});
        return seen;
      })() : null),
    actions: [
      h("a", { class: "btn btn-quiet", href: pictureURL(m, img, true), download: "" }, "Download"),
      action("Slideshow", async () => openSlideshow(img.id), "btn btn-quiet"),
      h("span", { class: "spacer" }),
      !clip && member && animateReady() ? action("Animate", async () => createVideo({ from: { conv: m.conversation_id, img } }), "btn") : null,
      clip && member && videosReady() && img.prompt && img.source !== "animate" ? action("Make another", async () => createVideo({ prompt: img.prompt, negative: img.negative_prompt, shape, backend: img.backend }), "btn btn-primary") : null,
      !clip && imagesReady() && member && img.prompt && img.seed > 0 ? action("Variation", async () => createPicture({
        title: "A variation", prompt: img.prompt, negative: img.negative_prompt, shape, backend: img.backend,
        settings: { ...(img.settings || {}), seed: img.seed, variation_strength: 0.25 } }), "btn") : null,
      !clip && imagesReady() && member && img.prompt && img.seed > 0 ? action("Same seed", async () => createPicture({
        title: "Same seed, new picture", prompt: img.prompt, negative: img.negative_prompt, shape, backend: img.backend,
        settings: { ...(img.settings || {}), seed: img.seed, variation_strength: 0 } }), "btn") : null,
      !clip && imagesReady() && member && img.prompt ? action("Use this prompt", async () => createPicture({ prompt: img.prompt, negative: img.negative_prompt, shape, backend: img.backend }), "btn btn-primary") : null,
    ].filter(Boolean),
  });
}

// visionFields is the bot editor's "Seeing photos" section. In "describe",
// the vision model can be on any backend (VisionBackend; "" = the bot's).
export function visionFields(b, backendSel = null) {
  const keep = () => ({ vision: b.vision, vision_model: b.vision_model, vision_backend: b.vision_backend });
  if (!state.images.enabled) return { el: null, read: keep };
  const choices = [
    ["off", "Doesn't look at photos", "It's told someone shared a photo, and reads a description if another bot already made one."],
    ["direct", "Its model can see photos", "For vision models such as llama3.2-vision, gemma3, qwen2.5vl, llava, Claude or GPT-4o. The photo goes straight to the bot's model."],
    ["describe", "Describe photos with another model", "For text-only models (like most role-play models). A small vision model, on whichever backend you choose, describes each photo once, and the bot reads the description."],
  ];
  const mode = h("select", { "aria-label": "Seeing photos" },
    choices.map(([v, l]) => h("option", { value: v, selected: v === (b.vision || "off") }, l)));
  const label = (m) => { const info = backendInfo(m); return info ? `${m} · ${info.label}${info.cloud ? " (cloud)" : ""}` : m; };
  // Its backend: the bot's own (followed when the bot's changes), or another.
  const vback = h("select", { "aria-label": "Vision model's backend" });
  const fillBackends = () => {
    const own = backendSel?.value || b.backend || "";
    const cur = vback.value || b.vision_backend || "";
    vback.replaceChildren(h("option", { value: "" }, own ? `The bot's backend (${label(own)})` : "The bot's backend"),
      ...az(state.models.filter((m) => m !== own), label).map((m) => h("option", { value: m }, label(m))));
    vback.value = cur && cur !== own && state.models.includes(cur) ? cur : "";
  };
  fillBackends();
  // modelPicker lists the models of whichever backend this proxy names.
  const target = { get value() { return vback.value || backendSel?.value || b.backend || ""; }, addEventListener: () => {} };
  const model = h("input", { value: b.vision_model || "", maxlength: "200", placeholder: "gemma3:4b", spellcheck: "false" });
  const pick = modelPicker(target, model, { defaultLabel: "Choose a vision model…" });
  const cloudNote = h("p", { class: "subtle cloud-note" });
  const syncCloud = () => {
    const info = backendInfo(target.value);
    const botCloud = !!backendInfo(backendSel?.value || b.backend)?.cloud;
    cloudNote.hidden = !info?.cloud || botCloud;
    cloudNote.textContent = info?.cloud ? `☁ ${info.label} runs outside your network: only photos marked "OK for cloud models" are sent to it to be described; the others stay unseen.` : "";
  };
  const modelRow = h("div", { class: "stack-tight" },
    h("label", {}, "Backend for the vision model", vback),
    h("div", { class: "field" }, h("span", { class: "field-title" }, "Vision model ", h("span", { class: "sub" }, "on Ollama, run ollama pull with this name first")), pick.el),
    cloudNote);
  vback.addEventListener("change", () => { model.value = ""; pick.load(false); syncCloud(); });
  backendSel?.addEventListener("change", () => { fillBackends(); if (mode.value === "describe") pick.load(false); syncCloud(); });
  const help = h("p", { class: "subtle" });
  let listed = false;
  const sync = () => {
    modelRow.hidden = mode.value !== "describe";
    if (!modelRow.hidden && !listed) { listed = true; pick.load(false); } // ask the backend only when it's needed
    help.textContent = choices.find((c) => c[0] === mode.value)[2];
    syncCloud();
  };
  mode.addEventListener("change", sync);
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Seeing photos"),
      h("label", {}, "When someone shares a photo", mode), help, modelRow),
    read: () => ({ vision: mode.value, vision_model: model.value.trim(), vision_backend: mode.value === "describe" ? vback.value : "" }),
  };
}

// pictureFields is the bot editor's "Pictures" section.
export function pictureFields(b) {
  const keep = () => ({ image_backend: b.image_backend, image_mode: b.image_mode, image_style: b.image_style, image_negative: b.image_negative,
    image_auto: b.image_auto, image_every: b.image_every, image_max: b.image_max, appearance: b.appearance });
  if (!state.images.enabled || !state.images.generators.length) return { el: null, read: keep, setAppearance: (v) => { b.appearance = v; } };

  const isNew = !b.name;
  const gen = h("select", {},
    h("option", { value: "" }, "No pictures"),
    az(state.images.generators, (g) => g.name).map((g) => h("option", { value: g.name, selected: g.name === b.image_backend }, g.name)));
  const auto = h("select", {},
    [["requests", "When someone asks for one"], ["moments", "When asked, and at good moments"], ["off", "Off"]]
      .map(([v, l]) => h("option", { value: v, selected: v === (b.image_auto || (isNew ? "requests" : "off")) }, l)));
  const every = h("input", { type: "number", min: "1", max: "50", value: b.image_every || 4 });
  const everyRow = h("label", {}, h("span", {}, "At most every ", h("span", { class: "sub" }, "replies")), every);
  const mode = (v, label, sub) => h("label", { class: "pick-check" },
    h("input", { type: "radio", name: "image_mode", value: v, checked: (b.image_mode || "off") === v }),
    h("span", {}, label, " ", h("span", { class: "subtle" }, sub)));
  const appearance = h("textarea", { rows: "2", maxlength: "1000", placeholder: "Long dark hair, green eyes, freckles, usually in a linen sundress" }, b.appearance || "");
  const style = h("input", { value: b.image_style || "", maxlength: "500", placeholder: "soft watercolor, pastel colours" });
  const leave = h("input", { id: "bot-pic-negative", value: b.image_negative || "", maxlength: "500", placeholder: "text, watermark, extra fingers" });
  // The generator's LoRAs and embeddings, for the style; asked for once
  // the style is on screen (not every time the bot editor opens).
  const nets = networkPicker({ id: "bot-pic", target: style, leaveOut: leave,
    loraHint: "a style or subject add-on, added to the picture style", embHint: "a trained word; put negative ones in Leave out" });
  let styleShown = false;
  const loadNets = () => (styleShown ? nets.load(gen.value) : nets.reset());
  new IntersectionObserver((seen, watcher) => {
    if (!seen.some((e) => e.isIntersecting)) return;
    watcher.disconnect();
    styleShown = true;
    loadNets();
  }).observe(style);
  const most = h("input", { type: "number", min: "1", max: "8", value: b.image_max || 4 });
  const mostRow = h("label", { class: "most-row" }, h("span", {}, "Most pictures per reply ", h("span", { class: "sub" }, "when asked for several; each takes the generator's usual time")), most);

  const details = h("div", { class: "stack" },
    h("div", { class: "grid-2" }, h("label", {}, "Automatic pictures", auto), everyRow),
    h("p", { class: "subtle", id: "auto-help" }),
    h("label", {}, h("span", {}, "Appearance ", h("span", { class: "sub" }, "keeps the bot looking the same in its pictures")), appearance),
    h("label", {}, h("span", {}, "Picture style ", h("span", { class: "sub" }, "added to every picture it makes")), style),
    h("label", {}, h("span", {}, "Leave out ", h("span", { class: "sub" }, "kept out of every picture it makes")), leave),
    ...nets.rows,
    h("div", { class: "fieldset" }, h("span", { class: "field-label" }, "The model can also add pictures itself"),
      mode("off", "No", ""),
      mode("inline", "In its replies", "writes [image: …] where a picture should go"),
      mode("tool", "As a tool", "needs a model that supports tool calling")),
    mostRow);
  const help = details.querySelector("#auto-help");
  const sync = () => {
    details.hidden = !gen.value;
    mostRow.hidden = (details.querySelector("input[name=image_mode]:checked")?.value || "off") !== "inline";
    everyRow.hidden = auto.value !== "moments";
    help.textContent = {
      requests: "After it replies, the bot sends a picture whenever someone asks to see something, like \"send me a pic\" or \"what do you look like?\". Works with any model.",
      moments: "Also shows a picture on its own when the conversation calls for one, such as a new place or something being described. Works with any model.",
      off: "The bot only shows pictures if the model adds them itself (below).",
    }[auto.value];
  };
  gen.addEventListener("change", sync);
  gen.addEventListener("change", loadNets);
  auto.addEventListener("change", sync);
  details.addEventListener("change", (e) => { if (e.target.name === "image_mode") sync(); });
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Pictures"), h("label", {}, "Generator", gen), details),
    read: () => ({
      image_backend: gen.value,
      image_auto: gen.value ? auto.value : "",
      image_every: Number(every.value) || 4,
      image_max: Math.min(8, Math.max(1, Number(most.value) || 4)),
      image_mode: gen.value ? ($("#dialog input[name=image_mode]:checked")?.value || "off") : "",
      image_style: style.value.trim(),
      image_negative: leave.value.trim(),
      appearance: appearance.value.trim(),
    }),
    setAppearance: (v) => { appearance.value = v; },
  };
}

// --- admin: image generators

export async function showGenerators() {
  const res = await rpc("listImageBackends");
  const list = res.backends || [];
  dialog({
    title: "Image generators",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Stable Diffusion servers people and bots can use. AUTOMATIC1111, Forge, reForge and SD.Next work; start them with --api, and --listen to reach them from this server."),
      list.length ? h("div", { class: "pick-list" }, list.map((g) => h("button", { class: "pick", type: "button", onclick: () => editGenerator(g) },
        h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, "▣"),
        h("span", { class: "who" }, h("strong", {}, g.name), h("small", {}, `${g.url}, ${g.width} px${g.checkpoint ? ", " + g.checkpoint : ""}`)))))
        : h("p", {}, "No generators yet.")),
    actions: [action("Add generator", async () => editGenerator(null), "btn btn-primary")],
  });
}

export function editGenerator(g) {
  const isNew = !g;
  g = g || { width: 512, steps: 25, cfg_scale: 7 };
  const f = {
    name: h("input", { value: g.name || "", disabled: !isNew, placeholder: "studio", spellcheck: "false" }),
    url: h("input", { value: g.url || "", placeholder: "http://172.21.5.80:7860", spellcheck: "false" }),
    user: h("input", { value: g.username || "", autocomplete: "off", placeholder: "only if started with --api-auth" }),
    pass: h("input", { type: "password", autocomplete: "new-password", placeholder: g.has_password ? "unchanged (retype it if you change the address)" : "" }),
    checkpoint: h("select", { name: "gen-checkpoint", id: "gen-checkpoint" }),
    width: h("select", {}, [[512, "512 (SD 1.5)"], [640, "640"], [768, "768 (SD 2)"], [896, "896"], [1024, "1024 (SDXL, Flux)"], [1152, "1152"], [1280, "1280"]]
      .map(([v, l]) => h("option", { value: v, selected: v === (g.width || 512) }, l))),
    steps: h("input", { type: "number", min: "1", max: "150", value: g.steps || 25 }),
    cfg: h("input", { type: "number", min: "1", max: "30", step: "0.5", value: g.cfg_scale || 7 }),
    sampler: h("input", { value: g.sampler || "", list: "gen-samplers", placeholder: "server default" }),
    prefix: h("input", { value: g.prompt_prefix || "", placeholder: "best quality, detailed" }),
    negative: h("textarea", { rows: "2", placeholder: "lowres, blurry, watermark, text" }, g.negative_prompt || ""),
    timeout: h("input", { type: "number", min: "10", max: "3600", value: g.timeout_seconds || 300 }),
    scheduler: h("input", { value: g.scheduler || "", list: "gen-schedulers", placeholder: "server default (e.g. Karras)" }),
    clipSkip: h("input", { type: "number", min: "0", max: "12", value: g.clip_skip || "", placeholder: "server default" }),
    vae: h("input", { value: g.vae || "", list: "gen-vaes", placeholder: "the model's own" }),
    hires: h("input", { type: "checkbox", checked: !!g.hires_fix }),
    hiresScale: h("input", { type: "number", min: "1", max: "4", step: "0.05", value: g.hires_scale || "", placeholder: "1.5" }),
    hiresUpscaler: h("input", { value: g.hires_upscaler || "", list: "gen-upscalers", placeholder: "Latent" }),
    hiresSteps: h("input", { type: "number", min: "0", max: "150", value: g.hires_steps || "", placeholder: "same as steps" }),
    hiresDenoise: h("input", { type: "number", min: "0", max: "1", step: "0.05", value: g.hires_denoise || "", placeholder: "0.5" }),
    faces: h("input", { type: "checkbox", checked: !!g.restore_faces }),
    tiling: h("input", { type: "checkbox", checked: !!g.tiling }),
    refiner: h("input", { value: g.refiner || "", list: "gen-refiners", placeholder: "none (SDXL only)" }),
    refinerAt: h("input", { type: "number", min: "0", max: "1", step: "0.05", value: g.refiner_switch_at || "", placeholder: "0.8" }),
  };
  const samplerList = h("datalist", { id: "gen-samplers" });
  const lists = { schedulers: h("datalist", { id: "gen-schedulers" }), vaes: h("datalist", { id: "gen-vaes" }),
    upscalers: h("datalist", { id: "gen-upscalers" }), refiners: h("datalist", { id: "gen-refiners" }) };
  const status = h("p", { class: "subtle", role: "status" });
  // The model dropdown: filled from the server, keeping the saved choice even
  // if the server no longer has it (so opening and saving changes nothing).
  let known = null; // checkpoints the server listed, once asked
  const ckptNote = h("span", { class: "sub ckpt-note" });
  const fillCheckpoints = (inv) => {
    const want = f.checkpoint.value || g.checkpoint || "";
    const list = inv?.checkpoints || [];
    const opts = [h("option", { value: "" }, inv?.loaded ? `Whatever is loaded (now ${inv.loaded})` : "Whatever is loaded on the server")];
    if (want && !list.includes(want)) opts.push(h("option", { value: want }, known ? `${want} (not on the server now)` : want));
    az(list).forEach((c) => opts.push(h("option", { value: c }, c + (c === inv?.loaded ? "  ● loaded" : ""))));
    f.checkpoint.replaceChildren(...opts);
    f.checkpoint.value = want;
  };
  fillCheckpoints(null);
  const refreshBtn = h("button", { type: "button", class: "btn btn-quiet refresh-models", title: "Ask the server for its models again, including files added since it started" }, "↻ Refresh");
  let loading = null; // { rescan, promise } while a request is out
  const fetchModels = async (rescan) => {
    const before = known;
    const res = await rpc("probeImageBackend", { ...read(), name: read().name || "new", rescan });
    if (!res.ok) return { error: res.error };
    known = res.checkpoints || [];
    fillCheckpoints(res);
    samplerList.replaceChildren(...az(res.samplers || []).map((c) => h("option", { value: c })));
    const fill = (dl, items) => dl.replaceChildren(...az(items || []).map((c) => h("option", { value: c })));
    fill(lists.schedulers, res.schedulers); fill(lists.vaes, ["None", "Automatic", ...(res.vaes || [])]);
    fill(lists.upscalers, res.upscalers); fill(lists.refiners, res.checkpoints);
    ckptNote.textContent = `${known.length} on the server`;
    return { res, added: before ? known.filter((c) => !before.includes(c)).length : 0 };
  };
  // loadModels fills the dropdown; quiet ones (on opening, address changes)
  // only speak up about errors-free news. A request already out is reused
  // unless this one needs a rescan and that one didn't.
  const loadModels = async (rescan, quiet) => {
    if (!f.url.value.trim()) { if (!quiet) status.textContent = "Enter the server's address first."; return false; }
    if (!quiet) status.textContent = rescan ? "Looking for models on the server…" : "Checking…";
    refreshBtn.disabled = true; refreshBtn.classList.add("spinning");
    try {
      let r;
      const pending = loading;
      if (pending && (pending.rescan || !rescan)) r = await pending.promise;
      else {
        const mine = { rescan, promise: fetchModels(rescan) };
        loading = mine;
        try { r = await mine.promise; } finally { if (loading === mine) loading = null; }
      }
      if (r.error) { if (!quiet) status.textContent = "Couldn't connect: " + r.error; return false; }
      if (!quiet || r.added) status.textContent = `Connected. ${known.length} model${known.length === 1 ? "" : "s"} available` +
        (r.added ? `, ${r.added} new` : "") + (rescan && !r.res.rescanned ? " (this server can't rescan its folder; restart it to see new files)" : "") + ".";
      return true;
    } finally { if (!loading) { refreshBtn.disabled = false; refreshBtn.classList.remove("spinning"); } }
  };
  refreshBtn.addEventListener("click", () => loadModels(true, false).catch((e) => { status.textContent = e.message; }));
  f.url.addEventListener("change", () => { known = null; loadModels(false, true).catch(() => {}); });
  const read = () => ({
    name: f.name.value.trim(), url: f.url.value.trim(), username: f.user.value.trim(), password: f.pass.value,
    checkpoint: f.checkpoint.value.trim(), width: Number(f.width.value), steps: Number(f.steps.value) || 25,
    cfg_scale: Number(f.cfg.value) || 7, sampler: f.sampler.value.trim(), prompt_prefix: f.prefix.value.trim(),
    negative_prompt: f.negative.value.trim(), timeout_seconds: Number(f.timeout.value) || 300,
    scheduler: f.scheduler.value.trim(), clip_skip: Number(f.clipSkip.value) || 0, vae: f.vae.value.trim(),
    hires_fix: f.hires.checked, hires_scale: Number(f.hiresScale.value) || 0, hires_upscaler: f.hiresUpscaler.value.trim(),
    hires_steps: Number(f.hiresSteps.value) || 0, hires_denoise: Number(f.hiresDenoise.value) || 0,
    restore_faces: f.faces.checked, tiling: f.tiling.checked, refiner: f.refiner.value.trim(), refiner_switch_at: Number(f.refinerAt.value) || 0,
  });
  const hiresBox = h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Upscale by ", h("span", { class: "sub" }, "1-4")), f.hiresScale),
    h("label", {}, "Upscaler", f.hiresUpscaler), h("label", {}, "Hires steps", f.hiresSteps), h("label", {}, h("span", {}, "Denoising ", h("span", { class: "sub" }, "0-1")), f.hiresDenoise));
  const syncHires = () => { hiresBox.hidden = !f.hires.checked; };
  f.hires.addEventListener("change", syncHires);
  syncHires();
  const check = async () => {
    if (await loadModels(false, false)) status.textContent += " Pick one under Model, or keep \"Whatever is loaded\".";
  };
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("deleteImageBackend", { name: g.name });
    await refreshDirectory(); toast("Generator deleted"); await showGenerators();
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Check connection", check), action(isNew ? "Add generator" : "Save", async () => {
    await rpc("saveImageBackend", read());
    ed.dirty.clean();
    await refreshDirectory(); toast(isNew ? "Generator added" : "Generator saved"); await showGenerators();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add an image generator" : `Edit ${g.name}`,
    actions: acts,
    sections: [
      { id: "connection", label: "Connection", hint: "The Stable Diffusion server (AUTOMATIC1111 or Forge) and how to sign in.", summary: () => f.name.value.trim(),
        els: [samplerList, ...Object.values(lists),
          h("div", { class: "grid-2" }, h("label", {}, "Name", f.name), h("label", {}, "Address", f.url)),
          h("div", { class: "grid-2" }, h("label", {}, "Username", f.user), h("label", {}, "Password", f.pass)),
          status, h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds per picture")), f.timeout)] },
      { id: "defaults", label: "Pictures", hint: "What every picture starts from. People and bots can change some of these per picture.", summary: () => f.checkpoint.value.trim() || "",
        els: [h("div", { class: "field" }, h("label", { for: "gen-checkpoint" }, h("span", {}, "Model ", h("span", { class: "sub" }, "checkpoint loaded for every picture "), ckptNote)),
        h("div", { class: "select-row" }, f.checkpoint, refreshBtn)),
      h("div", { class: "grid-2" }, h("label", {}, "Square size", f.width), h("label", {}, "Sampler", f.sampler)),
      h("div", { class: "grid-2" }, h("label", {}, "Steps", f.steps), h("label", {}, "Guidance (CFG)", f.cfg)),
      h("label", {}, h("span", {}, "Added to every prompt ", h("span", { class: "sub" }, "e.g. quality tags")), f.prefix),
      h("label", {}, h("span", {}, "Always leave out ", h("span", { class: "sub" }, "negative prompt")), f.negative)] },
      { id: "advanced", label: "More defaults", hint: "Scheduler, VAE, hires fix, refiner and the rest.",
        els: [h("div", { class: "stack" },
          h("p", { class: "subtle" }, "Empty means the server's own setting. People and bots can change seed, steps, guidance, sampler, scheduler, variation and hires fix per picture."),
          h("div", { class: "grid-2" }, h("label", {}, "Scheduler", f.scheduler), h("label", {}, h("span", {}, "Clip skip ", h("span", { class: "sub" }, "2 suits many anime models")), f.clipSkip)),
          h("label", {}, "VAE", f.vae),
          h("label", { class: "pick-check" }, f.hires, h("span", {}, "Hires fix ", h("span", { class: "sub" }, "render at the size above, then upscale with added detail (slower)"))),
          hiresBox,
          h("label", { class: "pick-check" }, f.faces, h("span", {}, "Restore faces")),
          h("label", { class: "pick-check" }, f.tiling, h("span", {}, "Tiling ", h("span", { class: "sub" }, "seamless repeating textures"))),
          h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Refiner ", h("span", { class: "sub" }, "SDXL")), f.refiner), h("label", {}, h("span", {}, "Switch to refiner at ", h("span", { class: "sub" }, "0-1")), f.refinerAt)))] },
    ],
  });
  if (!isNew) loadModels(false, true).catch(() => {}); // fill the model list straight away
}

// ---------------------------------------------------------------- videos

export const videosReady = () => featureOn("videos") && state.videos.enabled && state.videos.generators.some((g) => g.can_imagine);
export const animateReady = () => featureOn("videos") && state.videos.enabled && state.videos.generators.some((g) => g.can_animate);
export const VIDEO_SHAPES = [["landscape", "Landscape"], ["portrait", "Portrait"], ["square", "Square"]];
export const filmIcon = () => svgIcon(`<svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true"><path d="M7 4.5v15l12-7.5z" fill="currentColor"/></svg>`);

// clipThumb is a clip in the chat: silent, looping, playing while on screen.
export function clipThumb(convId, img) {
  const v = h("video", { src: mediaURL(convId, img), muted: true, loop: true, playsinline: true, preload: "metadata",
    poster: img.from ? mediaURL(convId, { id: img.from, format: "png" }) : undefined,
    width: img.width || undefined, height: img.height || undefined, "aria-hidden": "true" });
  v.muted = true;
  const aspect = img.width && img.height ? img.width / img.height : 16 / 9;
  const wrap = h("span", { class: "clip-wrap", style: `width:${Math.round(Math.min(420, 380 * aspect))}px` }, v,
    h("span", { class: "clip-badge" }, filmIcon(), img.seconds ? `${img.seconds} s` : "Video"));
  watchClip(v);
  return wrap;
}

export let jobsTimer = null;
// refreshVideoJobs loads the clips being made here (for "Stop" buttons and
// for people who open the conversation while one is on the way).
export function refreshVideoJobs(seed = false) {
  clearTimeout(jobsTimer);
  jobsTimer = setTimeout(async () => {
    const c = state.current;
    if (!c || !state.videos.enabled) return;
    try {
      const res = await rpc("videoJobs", { conversation_id: c.id });
      if (state.current?.id !== c.id) return;
      state.videoJobs = res.jobs || [];
      if (seed) for (const j of state.videoJobs) {
        state.typing.set(`${j.author_kind}:${j.author_id}:film`, { name: profileOf(j.author_kind, j.author_id).name || j.author_name,
          activity: j.state === "queued" ? "filming_queued" : "filming" });
      }
      renderTyping();
    } catch { /* not important */ }
  }, seed ? 0 : 250);
}

export async function startVideo(params) {
  const res = await rpc("generateVideo", { conversation_id: state.current.id, ...params });
  const gen = state.videos.generators.find((g) => g.name === res.job?.backend);
  const secs = params.seconds || clipSecondsIn(params.prompt || "", gen) || gen?.seconds;
  toast(`Making your video${secs ? ` (${secs} s)` : ""}. It takes a few minutes and shows up here when it's ready.`);
  return res;
}

// clipSecondsIn mirrors the server's reading of "a 10 second video" (whole
// numbers only, for the toast), kept within what the generator allows.
export function clipSecondsIn(text, gen) {
  const m = /\b(\d{1,2})[\s-]*(seconds?|secs?|s)\b/i.exec(text);
  if (!m || !gen) return 0;
  return Math.max(1, Math.min(Number(m[1]), gen.max_seconds || gen.seconds));
}

// createVideo asks for a clip: from words, or (prefill.from) by animating a picture.
export function createVideo(prefill = {}) {
  if (!state.current) return;
  const from = prefill.from;
  const gens = state.videos.generators.filter((g) => (from ? g.can_animate : g.can_imagine));
  if (!gens.length) { toast(from ? "No video generator here can animate pictures." : "No video generator is set up yet.", true); return; }
  const prompt = h("textarea", { rows: "3", maxlength: "1000",
    placeholder: from ? "She turns toward the camera and smiles, hair moving in the breeze, slow push-in" : "Waves crash against a lighthouse at dusk, spray in the wind, the camera slowly circles" },
    prefill.prompt || "");
  const negative = h("input", { id: "pic-negative", maxlength: "1000", value: prefill.negative || "", placeholder: "blurry, distorted, text" });
  const gen = gens.length > 1 ? h("select", {}, az(gens, (g) => g.name).map((g) => h("option", { value: g.name, selected: g.name === prefill.backend }, `${g.name}: ${g.label}`))) : null;
  const chosen = () => gens.find((g) => g.name === (gen?.value || gens[0].name)) || gens[0];
  const secs = h("select", { "aria-label": "Length" });
  const fillLengths = () => {
    const g = chosen(), max = g.max_seconds || g.seconds, keep = Number(secs.value) || 0;
    const opts = [...new Set([g.seconds, 3, 5, 8, 10, 15, 20].filter((n) => n >= 1 && n <= max))].sort((a, b) => a - b);
    secs.replaceChildren(...opts.map((n) => h("option", { value: n === g.seconds ? "0" : String(n), selected: keep ? n === keep : n === g.seconds },
      `${n} seconds${n === g.seconds ? " (usual)" : ""}`)));
  };
  const note = h("p", { class: "subtle" });
  const syncNote = () => {
    const n = Number(secs.value) || chosen().seconds;
    note.textContent = `Makes a silent clip of about ${n} seconds. It takes a few minutes${n > chosen().seconds ? " (longer clips take longer)" : ""}; you can keep chatting, and it appears here when it's ready.`;
  };
  gen?.addEventListener("change", () => { fillLengths(); syncNote(); });
  secs.addEventListener("change", syncNote);
  fillLengths();
  syncNote();
  dialog({
    form: true,
    title: from ? "Animate this picture" : "Make a video",
    body: h("div", { class: "stack" },
      from ? h("div", { class: "animate-from" }, h("img", { src: mediaURL(from.conv, from.img), alt: pictureLabel(from.img) })) : null,
      h("label", {}, from ? h("span", {}, "How should it move? ", h("span", { class: "sub" }, "optional")) : "Describe what happens", prompt),
      from ? null : h("div", { class: "fieldset" }, h("span", { class: "field-label" }, "Shape"), segmented("vshape", VIDEO_SHAPES, prefill.shape || "landscape")),
      h("label", {}, "Length", secs),
      h("details", { class: "more", open: !!prefill.negative },
        h("summary", {}, "More options"),
        h("div", { class: "stack", style: "margin-top:12px" },
          h("label", {}, h("span", {}, "Leave out ", h("span", { class: "sub" }, "things you don't want in the video")), negative),
          gen ? h("label", {}, "Generator", gen) : null)),
      note),
    actions: [action(from ? "Animate" : "Make video", async () => {
      if (!from && !prompt.value.trim()) return dialogError("Describe the video you want.");
      await startVideo({
        prompt: prompt.value.trim(), negative_prompt: negative.value.trim(), backend: gen?.value || "", seconds: Number(secs.value) || 0,
        shape: from ? "" : ($("#dialog input[name=vshape]:checked")?.value || "landscape"), from_image: from ? from.img.id : "",
      });
      closeDialog();
    }, "btn btn-primary")],
  });
  prompt.focus();
}

// videoFields is the bot editor's "Videos" section.
export function videoFields(b) {
  const keep = () => ({ video_backend: b.video_backend, video_mode: b.video_mode, video_style: b.video_style, video_still: b.video_still });
  if (!state.videos.enabled || !state.videos.generators.length) return { el: null, read: keep };
  const gen = h("select", {},
    h("option", { value: "" }, "No videos"),
    az(state.videos.generators, (g) => g.name).map((g) => h("option", { value: g.name, selected: g.name === b.video_backend }, `${g.name}: ${g.label}`)));
  const mode = h("select", {},
    [["requests", "When someone asks for one"], ["inline", "When asked, or when the bot decides to"]]
      .map(([v, l]) => h("option", { value: v, selected: v === (b.video_mode || "requests") }, l)));
  const style = h("input", { value: b.video_style || "", maxlength: "500", placeholder: "cinematic, soft natural light, shallow depth of field" });
  const still = h("input", { type: "checkbox", checked: !!b.video_still });
  const stillRow = h("label", { class: "pick-check" }, still, h("span", {}, "Paint a still first, then animate it ",
    h("span", { class: "subtle" }, "uses the bot's picture generator and Appearance, so it looks the same as in its pictures; takes a little longer")));
  const help = h("p", { class: "subtle" });
  const details = h("div", { class: "stack" }, h("label", {}, "Makes a video", mode), help,
    h("label", {}, h("span", {}, "Video style ", h("span", { class: "sub" }, "added to every video it makes")), style), stillRow);
  const sync = () => {
    details.hidden = !gen.value;
    const g = state.videos.generators.find((x) => x.name === gen.value);
    stillRow.hidden = !(g?.can_animate);
    help.textContent = {
      requests: "After it replies, the bot sends a short clip whenever someone asks for one, like \"send me a video\" or \"make a clip of…\". Works with any model.",
      inline: "Also lets the model share a clip on its own by writing [video: …] in its reply.",
    }[mode.value] + " Clips take a few minutes, so the reply comes first and the video follows.";
  };
  gen.addEventListener("change", sync);
  mode.addEventListener("change", sync);
  sync();
  return {
    el: h("div", { class: "stack" }, h("p", { class: "section-label" }, "Videos"), h("label", {}, "Video generator", gen), details),
    read: () => ({ video_backend: gen.value, video_mode: gen.value ? mode.value : "", video_style: style.value.trim(), video_still: gen.value ? still.checked : false }),
  };
}

// --- admin: video generators

export async function showVideoGens() {
  const res = await rpc("listVideoBackends");
  const list = res.backends || [];
  state.videoPresets = res.presets || [];
  state.videoPlaceholders = res.placeholders || [];
  dialog({
    title: "Video generators",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "ComfyUI servers that make short clips, usually on another machine with a big graphics card. Start ComfyUI with --listen so this server can reach it."),
      list.length ? h("div", { class: "pick-list" }, list.map((g) => h("button", { class: "pick", type: "button", onclick: () => editVideoGen(g) },
        h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, "▶"),
        h("span", { class: "who" }, h("strong", {}, g.name), h("small", {}, `${g.url}, ${g.label}, ${g.width}×${g.height}, ${g.seconds} s (up to ${g.max_seconds || g.seconds} s)`)))))
        : h("p", {}, "No video generators yet.")),
    actions: [action("Add video generator", async () => editVideoGen(null), "btn btn-primary")],
  });
}

export function editVideoGen(g) {
  const isNew = !g;
  const presets = state.videoPresets || [];
  const presetOf = (id) => presets.find((p) => p.id === id) || {};
  g = g || { preset: "ltxv", ...presetOf("ltxv") };
  const num = (v, min, max, step = "1") => h("input", { type: "number", min, max, step, value: v ?? "" });
  const f = {
    name: h("input", { value: g.name || "", disabled: !isNew, placeholder: "gpu-box", spellcheck: "false" }),
    url: h("input", { value: g.url || "", placeholder: "http://172.21.5.90:8188", spellcheck: "false" }),
    user: h("input", { value: g.username || "", autocomplete: "off", placeholder: "only behind a login proxy" }),
    pass: h("input", { type: "password", autocomplete: "new-password", placeholder: g.has_password ? "unchanged" : "" }),
    key: h("input", { type: "password", autocomplete: "off", placeholder: g.has_api_key ? "unchanged" : "only behind a proxy that needs one" }),
    preset: h("select", {}, [...az(presets, (p) => p.label).map((p) => [p.id, p.label]), ["custom", "Custom workflow"]]
      .map(([v, l]) => h("option", { value: v, selected: v === g.preset }, l))),
    checkpoint: comfyFilePicker("checkpoints", g.checkpoint, { label: "Checkpoint", optional: true }),
    model: comfyFilePicker(modelKindFor(g.preset), g.model, { label: "Model" }),
    encoder: comfyFilePicker("text_encoders", g.text_encoder, { label: "Text encoder", optional: true }),
    vae: comfyFilePicker("vae", g.vae, { label: "VAE", optional: true }),
    upscale: comfyFilePicker("upscale_models", g.upscale_model, { label: "Upscale model", optional: true }),
    upscaleFactor: num(g.upscale_factor || 2, 1.25, 4, "0.25"),
    latentUpscale: comfyFilePicker("latent_upscale_models", g.latent_upscale_model, { label: "Latent upscale model", optional: true }),
    audioEncoder: comfyFilePicker("audio_encoders", g.audio_encoder, { label: "Audio encoder", optional: true }),
    clipVision: comfyFilePicker("clip_vision", g.clip_vision, { label: "CLIP vision", optional: true }),
    controlnet: comfyFilePicker("controlnet", g.controlnet, { label: "ControlNet", optional: true }),
    width: num(g.width, 256, 1920, "32"), height: num(g.height, 256, 1920, "32"),
    seconds: num(g.seconds, 1, 20, "0.5"), maxSeconds: num(g.max_seconds, 1, 20, "0.5"), fps: num(g.fps, 8, 60),
    steps: num(g.steps, 1, 100), cfg: num(g.cfg, 1, 20, "0.5"),
    prefix: h("input", { value: g.prompt_prefix || "", placeholder: "cinematic, high detail" }),
    negative: h("textarea", { rows: "2" }, g.negative_prompt || ""),
    workflow: h("textarea", { rows: "5", class: "mono", spellcheck: "false", placeholder: '{"6": {"class_type": "CLIPTextEncode", "inputs": {"text": "{{prompt}}", ...}}, ...}' }, g.workflow || ""),
    imageWorkflow: h("textarea", { rows: "5", class: "mono", spellcheck: "false", placeholder: '... "inputs": {"image": "{{image}}"} ...' }, g.image_workflow || ""),
    free: h("input", { type: "checkbox", checked: !!g.free_memory }),
    timeout: num(g.timeout_seconds || 900, 60, 3600),
  };
  const status = h("div", { class: "subtle probe", role: "status" });

  // Model files: drop-downs filled from the ComfyUI machine. They refresh
  // when the dialog opens, when the address or login changes, when you come
  // back to this window (after copying files over, say), and with Refresh.
  let files = null; // kind → [file names]; null until listed
  const pickers = () => [f.checkpoint, f.model, f.encoder, f.vae, f.upscale, f.latentUpscale, f.audioEncoder, f.clipVision, f.controlnet, ...loraRows.map((r) => r.pick)];
  const listStatus = h("span", { class: "subtle", role: "status" });
  let listedAt = 0, listing = null;
  const loadModels = async () => {
    if (!f.url.value.trim()) { listStatus.textContent = "Enter the ComfyUI address to list its model files."; return; }
    if (listing) return listing;
    listStatus.textContent = "Looking for model files…";
    listing = (async () => {
      try {
        const res = await rpc("listVideoModels", read());
        if (!res.ok) { listStatus.textContent = "Couldn't list the model files: " + res.error; return; }
        files = res.files || {};
        listedAt = Date.now();
        for (const p of pickers()) p.fill(files);
        const n = Object.values(files).reduce((a, l) => a + l.length, 0);
        listStatus.textContent = `${n} model file${n === 1 ? "" : "s"} on ComfyUI · listed ${new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`;
      } catch (x) {
        listStatus.textContent = "Couldn't list the model files: " + x.message;
      } finally { listing = null; }
    })();
    return listing;
  };
  const refresh = h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "List the model files on the ComfyUI machine again", onclick: () => loadModels() }, "↻ Refresh");
  for (const el of [f.url, f.user, f.pass, f.key]) el.addEventListener("change", () => loadModels());
  const onFocus = () => {
    if (!refresh.isConnected) { window.removeEventListener("focus", onFocus); return; }
    if (Date.now() - listedAt > 5000) loadModels();
  };
  window.addEventListener("focus", onFocus);

  // LoRAs: up to 4, in order, each with a strength.
  const loraBox = h("div", { class: "stack-tight" });
  const loraRows = [];
  const addLora = (l = { name: "", strength: 1 }) => {
    const pick = comfyFilePicker("loras", l.name, { label: "LoRA" });
    if (files) pick.fill(files);
    const strength = h("input", { type: "number", min: "-4", max: "4", step: "0.05", value: l.strength ?? 1, "aria-label": "Strength", class: "lora-strength" });
    const row = { pick, strength, el: null };
    row.el = h("div", { class: "lora-row" }, pick, strength,
      h("button", { type: "button", class: "btn btn-quiet btn-sm", "aria-label": "Remove this LoRA", onclick: () => {
        loraRows.splice(loraRows.indexOf(row), 1); row.el.remove(); addLoraBtn.hidden = false;
      } }, "Remove"));
    loraRows.push(row);
    loraBox.append(row.el);
    addLoraBtn.hidden = loraRows.length >= 4;
  };
  const addLoraBtn = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => addLora() }, "Add a LoRA");
  (g.loras || []).forEach(addLora);

  const builtin = h("div", { class: "stack" },
    h("label", { class: "checkpoint-row" }, h("span", {}, "Checkpoint ", h("span", { class: "sub" })), f.checkpoint),
    h("label", {}, h("span", { class: "model-label" }, h("span", { class: "name" }, "Model"), " ", h("span", { class: "sub" })), f.model),
    h("div", { class: "grid-2" }, h("label", {}, "Text encoder", f.encoder), h("label", { class: "vae-row" }, "VAE", f.vae)));
  const extras = h("div", { class: "stack" },
    h("div", { class: "fieldset" }, h("span", { class: "field-label" }, "LoRAs ", h("span", { class: "sub" }, "applied to the video model, in order; strength 1 = as trained")),
      loraBox, h("div", {}, addLoraBtn)),
    h("div", { class: "grid-2" },
      h("label", {}, h("span", {}, "Upscale model ", h("span", { class: "sub" }, "enlarges every frame; slower")), f.upscale),
      h("label", { class: "upscale-factor" }, h("span", {}, "Upscale to ", h("span", { class: "sub" }, "× the size")), f.upscaleFactor)));
  const customFiles = h("div", { class: "stack" },
    h("p", { class: "subtle" }, "Files for your workflow: each goes where you put its placeholder (", h("code", {}, "{{checkpoint}} {{model}} {{text_encoder}} {{vae}} {{lora}} {{lora_strength}} {{upscale_model}} {{latent_upscale_model}} {{audio_encoder}} {{clip_vision}} {{controlnet}}"), ")."),
    h("div", { class: "grid-2" }, h("label", {}, "Latent upscale model", f.latentUpscale), h("label", {}, "Audio encoder", f.audioEncoder)),
    h("div", { class: "grid-2" }, h("label", {}, "CLIP vision", f.clipVision), h("label", {}, "ControlNet", f.controlnet)));
  const syncUpscale = () => { extras.querySelector(".upscale-factor").hidden = !f.upscale.value || f.preset.value === "custom"; };
  f.upscale.addEventListener("change", syncUpscale);
  const custom = h("div", { class: "stack" },
    h("p", { class: "subtle" }, "Build the workflow in ComfyUI, then use Workflow → Export (API) and paste it here. Put these where values go: ",
      h("code", {}, (state.videoPlaceholders || []).join(" ")), ". Numbers like \"{{seed}}\" become numbers."),
    h("label", {}, h("span", {}, "Text to video ", h("span", { class: "sub" }, "uses {{prompt}}")), f.workflow),
    h("label", {}, h("span", {}, "Animate a picture ", h("span", { class: "sub" }, "uses {{prompt}} and {{image}} in a LoadImage node")), f.imageWorkflow));
  const negHint = h("span", { class: "sub" });
  const sync = (fromChange) => {
    const pid = f.preset.value;
    custom.hidden = pid !== "custom";
    customFiles.hidden = pid !== "custom";
    builtin.querySelector(".vae-row").hidden = pid === "ltxv";
    // LTX's model is a checkpoint; Wan and custom workflows can take an
    // all-in-one checkpoint, and then the separate files are optional.
    builtin.querySelector(".checkpoint-row").hidden = pid === "ltxv";
    builtin.querySelector(".checkpoint-row .sub").textContent = pid === "custom" ? "as {{checkpoint}}" : "optional: one file with the model, text encoder and VAE";
    builtin.querySelector(".model-label .name").textContent = pid === "ltxv" ? "Checkpoint" : pid === "wan22_5b" ? "Diffusion model" : "Model";
    builtin.querySelector(".model-label .sub").textContent = { ltxv: "", wan22_5b: "" }[pid] ?? "a checkpoint or diffusion model, as {{model}}";
    f.model.setKind(modelKindFor(pid), files);
    const fromCkpt = pid === "wan22_5b" && !!f.checkpoint.value;
    const emptyLabel = fromCkpt ? "(from the checkpoint)" : "(none)";
    f.model.setOptional(pid === "custom" || fromCkpt, emptyLabel);
    f.encoder.setOptional(pid === "custom" || fromCkpt, emptyLabel);
    f.vae.setOptional(pid === "custom" || fromCkpt, emptyLabel);
    syncUpscale();
    const p = presetOf(pid);
    if (fromChange && p.id) {
      f.model.set(p.model, files); f.encoder.set(p.text_encoder, files); f.vae.set(p.vae || "", files);
      f.width.value = p.width; f.height.value = p.height; f.seconds.value = p.seconds; f.fps.value = p.fps;
      f.steps.value = p.steps; f.cfg.value = p.cfg;
    }
    f.negative.placeholder = p.negative_prompt || "blurry, distorted, watermark, text";
    negHint.textContent = p.id ? "empty = the model's usual list" : "negative prompt";
  };
  f.preset.addEventListener("change", () => sync(true));
  f.checkpoint.addEventListener("change", () => {
    if (f.preset.value === "wan22_5b") { // the checkpoint has them all; pick separate files only to replace a part
      const p = presetOf("wan22_5b");
      const parts = f.checkpoint.value ? ["", "", ""] : [p.model, p.text_encoder, p.vae || ""];
      f.model.set(parts[0], files); f.encoder.set(parts[1], files); f.vae.set(parts[2], files);
    }
    sync(false);
  });
  sync(false);
  const read = () => ({
    name: f.name.value.trim(), url: f.url.value.trim(), username: f.user.value.trim(), password: f.pass.value, api_key: f.key.value,
    preset: f.preset.value, model: f.model.value, text_encoder: f.encoder.value, vae: f.vae.value,
    checkpoint: f.preset.value === "ltxv" ? "" : f.checkpoint.value,
    loras: loraRows.filter((r) => r.pick.value).map((r) => ({ name: r.pick.value, strength: Number(r.strength.value) || 1 })),
    upscale_model: f.upscale.value, upscale_factor: f.upscale.value ? Number(f.upscaleFactor.value) || 2 : 0,
    latent_upscale_model: f.latentUpscale.value, audio_encoder: f.audioEncoder.value, clip_vision: f.clipVision.value, controlnet: f.controlnet.value,
    width: Number(f.width.value) || 0, height: Number(f.height.value) || 0, seconds: Number(f.seconds.value) || 0, max_seconds: Number(f.maxSeconds.value) || 0, fps: Number(f.fps.value) || 0,
    steps: Number(f.steps.value) || 0, cfg: Number(f.cfg.value) || 0, prompt_prefix: f.prefix.value.trim(), negative_prompt: f.negative.value.trim(),
    workflow: f.workflow.value.trim(), image_workflow: f.imageWorkflow.value.trim(), free_memory: f.free.checked,
    timeout_seconds: Number(f.timeout.value) || 900,
  });
  const check = async () => {
    status.replaceChildren("Checking…");
    const res = await rpc("probeVideoBackend", read());
    if (res.error) { status.replaceChildren("Couldn't connect: " + res.error); return; }
    const r = res.result || {};
    if (r.files) {
      files = r.files; listedAt = Date.now();
      for (const p of pickers()) p.fill(files);
    }
    const gpu = r.gpu ? `${r.gpu.replace(/^cuda:\d+\s*/, "")}${r.vram_gb ? `, ${r.vram_gb} GB (${r.vram_free_gb} GB free)` : ""}` : "";
    fill(status, 
      h("p", {}, `Connected to ComfyUI${r.version ? " " + r.version : ""}${gpu ? " on " + gpu : ""}.`),
      ...(r.problems || []).map((x) => h("p", { class: "warn" }, "⚠ " + sentence(x))),
      res.ok ? h("p", {}, "All the model files it uses are there.") : null);
  };
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("deleteVideoBackend", { name: g.name });
    await refreshDirectory(); toast("Video generator deleted"); await showVideoGens();
  }, "btn btn-danger-quiet"), action("Free GPU memory", async () => {
    await rpc("freeVideoBackend", { name: g.name });
    toast("Asked ComfyUI to unload its models");
  }, "btn btn-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Check connection", check), action(isNew ? "Add video generator" : "Save", async () => {
    await rpc("saveVideoBackend", read());
    ed.dirty.clean();
    await refreshDirectory(); toast(isNew ? "Video generator added" : "Video generator saved"); await showVideoGens();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add a video generator" : `Edit ${g.name}`,
    actions: acts,
    sections: [
      { id: "connection", label: "Connection", hint: "The ComfyUI machine and how to sign in.", summary: () => f.name.value.trim(),
        els: [h("div", { class: "grid-2" }, h("label", {}, "Name", f.name), h("label", {}, "ComfyUI address", f.url)),
          h("div", { class: "grid-2" }, h("label", {}, "Username", f.user), h("label", {}, "Password", f.pass)),
          h("label", {}, "API key", f.key), status,
          h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds per video, including waiting in ComfyUI's queue")), f.timeout),
          h("label", { class: "pick-check" }, f.free, h("span", {}, "Free GPU memory after each video ",
            h("span", { class: "subtle" }, "unloads the models so the machine can do other work; the next video loads them again")))] },
      { id: "model", label: "Model", hint: "The workflow, and the model files it loads.", summary: () => f.preset.selectedOptions?.[0]?.textContent || "",
        els: [h("label", {}, "Workflow", f.preset), custom,
          h("div", { class: "row-between" }, h("p", { class: "section-label" }, "Model files"), refresh),
          listStatus, builtin, extras, customFiles] },
      { id: "clips", label: "Clips", hint: "Size, length and the defaults every clip starts from.",
        els: [
      h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Width ", h("span", { class: "sub" }, "landscape; portrait swaps")), f.width), h("label", {}, "Height", f.height)),
      h("div", { class: "grid-2" }, h("label", {}, h("span", {}, "Usual length ", h("span", { class: "sub" }, "seconds")), f.seconds),
        h("label", {}, h("span", {}, "Longest people can ask for ", h("span", { class: "sub" }, "seconds, up to 20")), f.maxSeconds)),
      h("div", { class: "grid-2" }, h("label", {}, "Frames per second", f.fps), h("span")),
      h("div", { class: "grid-2" }, h("label", {}, "Steps", f.steps), h("label", {}, "Guidance (CFG)", f.cfg)),
      h("label", {}, h("span", {}, "Added to every prompt ", h("span", { class: "sub" }, "e.g. a style")), f.prefix),
      h("label", {}, h("span", {}, "Always leave out ", negHint), f.negative)] },
    ],
  });
  loadModels();
}

// modelKindFor: which folder a workflow's main model comes from.
export function modelKindFor(preset) {
  return { ltxv: "checkpoints", wan22_5b: "diffusion_models" }[preset || "ltxv"] || "model";
}

// comfyFilePicker is a drop-down of one kind of model file on a ComfyUI machine
// ("model" = checkpoints and diffusion models together). It keeps the
// current choice even when it isn't (or isn't yet known to be) there.
export function comfyFilePicker(kind, value, { label = "", optional = false } = {}) {
  const sel = h("select", { "aria-label": label, class: "model-pick" });
  let current = value || "", lists = null, emptyLabel = "(none)";
  const draw = () => {
    const opt = (v, text) => h("option", { value: v, selected: v === current }, text || v);
    const groups = kind === "model" ? [["Checkpoints", lists?.checkpoints], ["Diffusion models", lists?.diffusion_models]] : [[null, lists?.[kind]]];
    const all = groups.flatMap(([, l]) => l || []);
    const out = [];
    if (optional || !current) out.push(opt("", optional ? emptyLabel : "Choose a file…"));
    if (current && !all.includes(current)) out.push(opt(current, lists ? `${current} (not found on ComfyUI)` : current));
    for (const [name, l] of groups) {
      if (!l?.length) continue;
      const items = az(l).map((x) => opt(x));
      out.push(name ? h("optgroup", { label: name }, items) : items);
    }
    if (lists && !all.length) out.push(h("option", { disabled: true }, "No files of this kind on ComfyUI"));
    sel.replaceChildren(...out.flat());
    sel.value = current;
  };
  sel.addEventListener("change", () => { current = sel.value; });
  sel.fill = (files) => { lists = files; draw(); };
  sel.set = (v, files) => { current = v || ""; if (files) lists = files; draw(); };
  sel.setKind = (k, files) => { if (k !== kind) { kind = k; if (files) lists = files; draw(); } };
  sel.setOptional = (o, empty = "(none)") => { if (o !== optional || empty !== emptyLabel) { optional = o; emptyLabel = empty; draw(); } };
  draw();
  return sel;
}

// ---------------------------------------------------------------- reading aloud

export function voiceOf(kind, id) {
  const raw = profileOf(kind, id).raw;
  return raw?.voice_backend && raw?.voice_speaker ? raw : null;
}

export function canSpeak(m) {
  return featureOn("voice") && state.voices.enabled && m.kind === "message" && (m.content || "").trim() !== "" &&
    (m.author_kind === "bot" || m.author_kind === "user") && !!voiceOf(m.author_kind, m.author_id);
}

export function listenButton(m) {
  return h("button", {
    class: "listen", type: "button", "aria-label": `Listen to ${profileOf(m.author_kind, m.author_id).name}`, title: "Listen",
    dataset: { msg: m.id }, onclick: (e) => { state.audio.queue = []; playMessage(m, e.currentTarget); },
  }, svgIcon(`<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><path d="M4 9v6h4l5 4V5L8 9H4z" fill="currentColor"/><path d="M16 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>`));
}

export function svgIcon(markup) {
  const t = document.createElement("template");
  t.innerHTML = markup; // trusted, static markup only
  return t.content.firstChild;
}

export function audioURL(m) {
  return `/ui/audio/${encodeURIComponent(m.conversation_id)}/${encodeURIComponent(m.id)}`;
}

// One shared <audio> element plays everything. Safari only lets a page play
// sound from an element that has already played during a click or key press,
// so the first interaction "unlocks" it with a moment of silence. Audio is
// fetched before playing, so a server error shows as a readable message.
export function audioEl() {
  const a = state.audio;
  if (a.el) return a.el;
  a.el = new Audio();
  a.el.addEventListener("playing", () => { if (!a.msgId) return; a.btn?.classList.remove("loading"); a.btn?.classList.add("playing"); a.opts?.onStart?.(); });
  a.el.addEventListener("ended", () => { if (!a.msgId) return; const done = a.opts?.onEnd; stopAudio(); done?.(); playNext(); });
  a.el.addEventListener("error", () => {
    if (!a.msgId || !a.el.getAttribute("src")) return;
    const report = a.opts?.onError || ((msg) => toast(msg, true));
    stopAudio(); report("Your browser couldn't play that audio."); playNext();
  });
  return a.el;
}

export function unlockAudio() {
  const a = state.audio;
  if (a.unlocked && !a.blocked) return;
  if (!a.unlocked && !a.msgId) {
    const el = audioEl();
    el.src = "/static/silence.wav";
    el.play().then(() => { a.unlocked = true; }).catch(() => {});
  }
  if (a.blocked) { a.blocked = false; playNext(); } // play what was waiting for permission
}

export function stopAudio(clearQueue = false) {
  const a = state.audio;
  a.token = (a.token || 0) + 1; // anything still loading is now stale
  a.abort?.abort(); a.abort = null;
  if (a.el) { a.el.pause(); a.el.removeAttribute("src"); a.el.load(); }
  if (a.blobURL) { URL.revokeObjectURL(a.blobURL); a.blobURL = null; }
  a.btn?.classList.remove("loading", "playing");
  a.btn = null; a.msgId = null; a.opts = null;
  if (clearQueue) { a.queue = []; a.blocked = false; }
}

// playAudio plays one clip by id; asking for the same id again stops it.
// opts: { onStart, onEnd, onError(message) } for callers with their own status line.
export async function playAudio(id, url, btn, opts = {}) {
  const a = state.audio;
  if (a.msgId === id) { stopAudio(true); return; }
  stopAudio();
  const token = a.token;
  a.btn = btn; a.msgId = id; a.opts = opts;
  btn?.classList.add("loading");
  const report = opts.onError || ((msg) => toast(msg, true));
  let blob;
  try {
    a.abort = new AbortController();
    const r = await fetch(url, { signal: a.abort.signal });
    if (!r.ok) {
      const why = (await r.text().catch(() => "")).trim();
      throw new Error(why && why.length < 400 ? sentence(why.replace(/\.?$/, ".")) : `Couldn't make the audio (error ${r.status}).`);
    }
    blob = await r.blob();
  } catch (err) {
    if (token !== a.token) return; // stopped or replaced meanwhile
    stopAudio();
    report(err.name === "TypeError" ? "Couldn't reach the server for audio." : err.message);
    playNext();
    return;
  }
  if (token !== a.token) return;
  const el = audioEl();
  a.blobURL = URL.createObjectURL(blob);
  el.src = a.blobURL;
  try {
    await el.play();
  } catch (err) {
    if (token !== a.token || err.name === "AbortError") return;
    if (err.name === "NotAllowedError") {
      // The browser wants a click first. Keep the clip; the next click plays it.
      const item = a.current?.id === id ? a.current : null; // previews aren't retried
      stopAudio();
      if (item) a.queue.unshift(item);
      a.blocked = true;
      report("Your browser is holding the sound back. Click anywhere on the page to hear it.");
      return;
    }
    stopAudio();
    report("Your browser couldn't play that audio.");
    playNext();
  }
}

export function playMessage(m, btn) {
  btn = btn || document.querySelector(`.listen[data-msg="${CSS.escape(m.id)}"]`);
  state.audio.current = m;
  return playAudio(m.id, audioURL(m), btn);
}

export function enqueueSpeech(m) {
  const a = state.audio;
  if (a.msgId || a.blocked) a.queue.push(m); else playMessage(m);
}

export function playNext() {
  const a = state.audio;
  while (a.queue.length) {
    const next = a.queue.shift();
    if (state.current?.id === next.conversation_id) { playMessage(next); return; }
  }
}

export function readAloudOn(convId) {
  try { return localStorage.getItem("lounge.readAloud." + convId) === "1"; } catch { return false; }
}
export function setReadAloud(convId, on) {
  try { on ? localStorage.setItem("lounge.readAloud." + convId, "1") : localStorage.removeItem("lounge.readAloud." + convId); } catch { /* private mode */ }
}

// voiceFields is the voice picker for profiles and bots, with a preview.
export function voiceFields(p, label, hint) {
  if (!state.voices.enabled || !state.voices.servers.length) {
    return { el: null, read: () => ({ voice_backend: p.voice_backend || "", voice_speaker: p.voice_speaker || "" }) };
  }
  const server = h("select", {},
    h("option", { value: "" }, "No voice"),
    az(state.voices.servers, (v) => v.name).map((v) => h("option", { value: v.name, selected: v.name === p.voice_backend }, v.name)));
  const speaker = h("select", { "aria-label": "Voice" });
  const preview = h("button", { type: "button", class: "btn" }, "Preview");
  const status = h("small", { class: "subtle", role: "status" });
  let details = [];
  const langNote = () => {
    const d = details.find((x) => x.id === speaker.value);
    status.textContent = d && d.language && d.language !== "en" ? `${d.language_name} voice: it reads ${d.language_name} text only.` : "";
  };
  let loadToken = 0;
  const load = async () => {
    const token = ++loadToken; // a slower, older answer must not overwrite a newer one
    speaker.replaceChildren();
    const on = !!server.value;
    speaker.disabled = preview.disabled = !on;
    if (!on) { status.textContent = ""; return; }
    status.textContent = "Loading voices…";
    try {
      const res = await rpc("listVoices", { backend: server.value });
      if (token !== loadToken) return;
      details = res.details || (res.voices || []).map((id) => ({ id, language: "", language_name: "" }));
      const groups = new Map();
      for (const d of details) {
        const g = d.language_name || "Other";
        if (!groups.has(g)) groups.set(g, []);
        groups.get(g).push(d);
      }
      const option = (d) => h("option", { value: d.id, selected: d.id === p.voice_speaker }, voiceLabel(d.id));
      speaker.replaceChildren(...(groups.size > 1
        ? az([...groups], ([g]) => g).map(([g, list]) => h("optgroup", { label: g }, az(list, (d) => voiceLabel(d.id)).map(option)))
        : az(details, (d) => voiceLabel(d.id)).map(option)));
      langNote();
      if (!status.textContent) status.textContent = `${details.length} voice${details.length === 1 ? "" : "s"}`;
    } catch (err) { if (token === loadToken) status.textContent = sentence(err.message); }
  };
  server.addEventListener("change", load);
  speaker.addEventListener("change", langNote);
  preview.addEventListener("click", () => {
    if (!server.value || !speaker.value) return;
    status.textContent = "Making a sample…";
    playAudio("preview:" + server.value + ":" + speaker.value,
      `/ui/voice-preview?backend=${encodeURIComponent(server.value)}&speaker=${encodeURIComponent(speaker.value)}`, preview, {
        onStart: () => (status.textContent = "Playing sample…"),
        onEnd: () => langNote(),
        onError: (msg) => (status.textContent = msg),
      });
  });
  load();
  return {
    el: h("div", { class: "stack" },
      h("p", { class: "section-label" }, label),
      h("p", { class: "subtle" }, hint),
      h("div", { class: "grid-2" }, h("label", {}, "Voice server", server), h("label", {}, "Voice", speaker)),
      h("div", { class: "row voice-row" }, preview, status)),
    read: () => ({ voice_backend: server.value, voice_speaker: server.value ? speaker.value : "" }),
  };
}

// voiceLabel: VibeVoice names its voices "en-Carter_man"; show "Carter (man)".
export function voiceLabel(id) {
  const m = /^[a-z]{2}-([A-Za-z0-9]+)_(man|woman)$/.exec(id);
  return m ? `${m[1]} (${m[2]})` : id;
}

// --- admin: voice servers

export async function showVoiceServers() {
  const res = await rpc("listTTSBackends");
  const list = res.backends || [];
  const kindLabel = { silero_api: "silero-api-server", silero_tts_api: "silero-tts-api-server", vibevoice: "VibeVoice realtime", openai_speech: "OpenAI-compatible" };
  dialog({
    title: "Voices",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Text-to-speech servers (Silero, VibeVoice, or anything with an OpenAI-compatible speech API). People and bots pick a voice from these in their profiles."),
      list.length ? h("div", { class: "pick-list" }, list.map((v) => h("button", { class: "pick", type: "button", onclick: () => editVoiceServer(v) },
        h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, "♪"),
        h("span", { class: "who" }, h("strong", {}, v.name), h("small", {}, `${v.url}, ${kindLabel[v.kind] || v.kind}`)))))
        : h("p", {}, "No voice servers yet.")),
    actions: [action("Add voice server", async () => editVoiceServer(null), "btn btn-primary")],
  });
}

export function editVoiceServer(v) {
  const isNew = !v;
  v = v || { kind: "silero_api", sample_rate: 48000, chunk_chars: 500, timeout_seconds: 120 };
  const f = {
    name: h("input", { value: v.name || "", disabled: !isNew, placeholder: "silero", spellcheck: "false" }),
    kind: h("select", {},
      h("option", { value: "silero_api", selected: v.kind === "silero_api" }, "silero-api-server (pip, :8001)"),
      h("option", { value: "silero_tts_api", selected: v.kind === "silero_tts_api" }, "silero-tts-api-server (:8000)"),
      h("option", { value: "vibevoice", selected: v.kind === "vibevoice" }, "VibeVoice realtime (:8765)"),
      h("option", { value: "openai_speech", selected: v.kind === "openai_speech" }, "OpenAI-compatible (:8880)")),
    url: h("input", { value: v.url || "", placeholder: "http://172.21.5.92:8000", spellcheck: "false" }),
    rate: h("select", {}, [48000, 24000, 8000].map((r) => h("option", { value: r, selected: r === (v.sample_rate || 48000) }, `${r / 1000} kHz`))),
    chunk: h("input", { type: "number", min: "100", max: "4000", value: v.chunk_chars || 800 }),
    timeout: h("input", { type: "number", min: "10", max: "600", value: v.timeout_seconds || 120 }),
    model: h("input", { value: v.model || "", placeholder: "tts-1", spellcheck: "false" }),
    key: h("input", { type: "password", autocomplete: "new-password", placeholder: v.has_api_key ? "Saved; leave empty to keep it" : "Only if the server needs one" }),
    cfg: h("input", { type: "number", min: "1", max: "3", step: "0.1", value: v.cfg_scale || "", placeholder: "1.5" }),
    steps: h("input", { type: "number", min: "1", max: "20", step: "1", value: v.steps || "", placeholder: "5" }),
  };
  const rateRow = h("label", {}, "Sample rate", f.rate);
  const apiRow = h("div", { class: "grid-2" },
    h("label", {}, h("span", {}, "Model ", h("span", { class: "sub" }, "what the server calls it")), f.model),
    h("label", {}, "API key", f.key));
  const vibeRow = h("div", { class: "grid-2" },
    h("label", {}, h("span", {}, "Guidance ", h("span", { class: "sub" }, "1–3; higher follows the voice more closely")), f.cfg),
    h("label", {}, h("span", {}, "Steps ", h("span", { class: "sub" }, "1–20; more is cleaner but slower")), f.steps));
  const kindNote = h("p", { class: "subtle" });
  // Per kind: address example, most characters per request, the default, and the time limit.
  const kinds = {
    silero_api: ["http://192.168.1.20:8001", 590, 500, 120, ""],
    silero_tts_api: ["http://192.168.1.20:8000", 900, 800, 120, ""],
    vibevoice: ["http://192.168.1.20:8765", 1500, 1000, 300,
      "Microsoft VibeVoice's realtime server (VibeVoice-Realtime-0.5B): use the address of its web page. Its voices are named like en-Carter_man; more languages come with its experimental voice pack. A GPU makes it fast enough to keep up."],
    openai_speech: ["http://192.168.1.20:8880", 4000, 1500, 300,
      "For VibeVoice behind an OpenAI-compatible server (such as vibevoice-realtime-openai-api), or any other server with /v1/audio/speech. Use the address without /v1."],
  };
  let lastKind = v.kind || "silero_api";
  const syncKind = () => {
    const k = f.kind.value, [eg, max, def, timeout, note] = kinds[k];
    rateRow.hidden = k !== "silero_tts_api";
    apiRow.hidden = k !== "openai_speech";
    vibeRow.hidden = k !== "vibevoice";
    kindNote.textContent = note;
    kindNote.hidden = !note;
    f.url.placeholder = eg;
    f.chunk.max = String(max);
    if (k !== lastKind) { // switching kinds: start from that kind's defaults
      f.chunk.value = def;
      f.timeout.value = timeout;
      lastKind = k;
    }
    if (Number(f.chunk.value) > max) f.chunk.value = def;
  };
  f.kind.addEventListener("change", syncKind);
  syncKind();
  const status = h("p", { class: "subtle", role: "status" });
  const read = () => ({
    name: f.name.value.trim(), kind: f.kind.value, url: f.url.value.trim(), sample_rate: Number(f.rate.value),
    chunk_chars: Number(f.chunk.value) || 800, timeout_seconds: Number(f.timeout.value) || 120,
    model: f.model.value.trim(), api_key: f.key.value, cfg_scale: Number(f.cfg.value) || 0, steps: Number(f.steps.value) || 0,
  });
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("deleteTTSBackend", { name: v.name });
    await refreshDirectory(); toast("Voice server deleted"); await showVoiceServers();
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Check connection", async () => {
    status.textContent = "Checking…";
    status.textContent = "Checking… (making a test sentence, this can take a while on a slow server)";
    const res = await rpc("probeTTSBackend", read());
    if (!res.ok) { status.textContent = "Couldn't connect: " + res.error; return; }
    const langs = [...new Set((res.details || []).map((d) => d.language_name).filter(Boolean))];
    let msg = `Connected. ${res.voices.length} voices` + (langs.length ? ` (${langs.join(", ")})` : "") + ".";
    if (res.sample_error) msg += ` But the test sentence failed: ${sentence(res.sample_error)}`;
    else if (res.sample_seconds) {
      const speed = res.took_seconds / res.sample_seconds;
      msg += ` A ${res.sample_seconds.toFixed(1)}-second test sentence (${res.test_voice}) took ${res.took_seconds.toFixed(1)} s to make.`;
      const silero = f.kind.value.startsWith("silero");
      msg += speed <= 1 ? " Fast enough to keep up." : speed <= 3 ? " A bit slow: long replies will take a while to start." :
        silero ? " Too slow for reading replies aloud. If it runs in Docker on an Apple Silicon Mac, it's being emulated; install silero-api-server natively instead (see the README)."
          : " Too slow for reading replies aloud. VibeVoice needs a GPU (CUDA, or Apple Silicon's MPS) to keep up; fewer steps also help.";
    }
    status.textContent = msg;
  }), action(isNew ? "Add voice server" : "Save", async () => {
    await rpc("saveTTSBackend", read());
    ed.dirty.clean();
    await refreshDirectory(); toast(isNew ? "Voice server added" : "Voice server saved"); await showVoiceServers();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add a voice server" : `Edit ${v.name}`,
    actions: acts,
    sections: [{ id: "server", label: "Voice server", hint: "A text-to-speech server for reading messages aloud.",
      els: [h("div", { class: "grid-2" }, h("label", {}, "Name", f.name), h("label", {}, "Server type", f.kind)),
        h("label", {}, "Address", f.url), kindNote, status, apiRow, vibeRow,
        h("div", { class: "grid-2" }, rateRow, h("label", {}, h("span", {}, "Characters per request ", h("span", { class: "sub" }, "longer text is split")), f.chunk)),
        h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds")), f.timeout)] }],
  });
}

// ---------------------------------------------------------------- sharing pictures

export const ATTACH_MAX = 10, ATTACH_BYTES = 20 * 1024 * 1024;
export const ATTACH_TYPES = ["image/jpeg", "image/png", "image/gif", "image/webp"];
export const DOC_EXTS = ["pdf", "docx", "xlsx", "pptx", "odt", "txt", "md", "markdown", "csv", "tsv", "json", "html", "htm", "xml", "log", "yaml", "yml",
  "text", "ini", "toml", "conf", "cfg", "sql", "py", "js", "ts", "go", "java", "c", "h", "cpp", "cs", "rb", "php", "sh", "ps1", "css", "rs", "kt", "swift", "srt", "vtt", // read as text (docs/docs.go)
  "epub", "eml", "msg", "doc", "xls", "ppt", "rtf"]; // the last five need a document reader (Admin → Document readers)
// READER_EXTS: pictures of pages, read as documents in a bot's library when there's a document reader.
export const READER_EXTS = ["png", "jpg", "jpeg", "tif", "tiff", "webp", "heic", "heif"];

// Names that say "picture": checked as one by the server, never shared as a
// file to download (web/uploads.go).
const PIC_EXTS = ["jpg", "jpeg", "png", "gif", "webp", "tif", "tiff", "bmp", "heic", "heif", "avif"];

// fileKindOf: the kind of a file that isn't a picture or a document, shared
// for people to download (chat/sharedfiles.go): programs, compressed files
// or other, as admins allow them in Document types.
export function fileKindOf(name) {
  const ext = name.includes(".") ? name.split(".").pop().toLowerCase() : "";
  const kinds = state.documents?.files || [];
  const by = (key) => kinds.find((k) => k.key === key && (k.exts || []).includes(ext));
  return by("programs") || by("archives") || kinds.find((k) => k.key === "other") || null;
}

const anyFileKind = () => (state.documents?.files || []).some((k) => k.on);
export const programsOn = () => !!(state.documents?.files || []).find((k) => k.key === "programs")?.on;

// PROGRAM_MAGIC: the first bytes of programs (chat/sharedfiles.go), checked
// here for files in encrypted chats, which the server can't read.
const PROGRAM_MAGIC = ["4d5a", "7f454c46", "feedface", "feedfacf", "cefaedfe", "cffaedfe", "cafebabe", "6465780a", "4c00000001140200", "2321"];
export function looksLikeProgram(bytes) {
  const hex = [...new Uint8Array(bytes.slice(0, 8))].map((b) => b.toString(16).padStart(2, "0")).join("");
  return PROGRAM_MAGIC.some((m) => hex.startsWith(m));
}

export function attachReady() { return featureOn("uploads") && state.images.enabled && !!state.current && isMember(state.current); }

export function addAttachments(files) {
  if (!attachReady() || state.attach.xhr) return;
  const a = state.attach;
  const problems = [];
  for (const f of files) {
    const ext = (f.name.split(".").pop() || "").toLowerCase();
    const isDoc = DOC_EXTS.includes(ext);
    const converted = ["tif", "tiff", "bmp"].includes(ext) || (state.documents?.heic && ["heic", "heif"].includes(ext)); // the server converts these (media/convert.go)
    const typeOK = isDoc || converted || ATTACH_TYPES.includes(f.type) || (!f.type && ["jpg", "jpeg", "png", "gif", "webp"].includes(ext));
    // Anything else is a file to download (chat/sharedfiles.go), of a kind admins allow.
    const kind = typeOK || PIC_EXTS.includes(ext) ? null : fileKindOf(f.name);
    if (!typeOK && !kind?.on) {
      problems.push(/hei[cf]/i.test(f.type + ext) ? `${f.name}: iPhone HEIC photos need to be JPG. On iPhone, set Camera > Formats to "Most Compatible", or share the photo as JPG.`
        : kind?.key === "programs" ? `${f.name}: programs and installers can't be shared here.`
        : kind?.key === "archives" ? `${f.name}: compressed files can't be shared here.`
        : `${f.name} isn't a picture (JPG, PNG, GIF, WebP) or a document (PDF, Word, Excel, PowerPoint, OpenDocument, web page or text).`);
      continue;
    }
    if (f.size > ATTACH_BYTES) { problems.push(`${f.name} is over 20 MB.`); continue; }
    if (kind && f.size > kind.max_mb * 1024 * 1024) { problems.push(`${f.name} is over ${kind.max_mb} MB, the most for this kind of file here.`); continue; }
    if (a.items.length >= ATTACH_MAX) { problems.push(`You can share up to ${ATTACH_MAX} files at a time.`); break; }
    if (a.items.some((x) => x.file.name === f.name && x.file.size === f.size && x.file.lastModified === f.lastModified)) continue;
    a.items.push({ file: f, url: isDoc || converted || kind ? "" : URL.createObjectURL(f), doc: isDoc, noPreview: converted || !!kind, other: kind?.key || "" });
  }
  if (problems.length) toast(problems[0] + (problems.length > 1 ? ` (and ${problems.length - 1} more)` : ""), true);
  renderAttachments();
  $("#input").focus();
}

export function clearAttachments() {
  const a = state.attach;
  a.cloud = false;
  a.xhr?.abort(); a.xhr = null;
  for (const it of a.items) if (it.url) URL.revokeObjectURL(it.url);
  a.items = [];
  renderAttachments();
}

export function renderAttachments(progress) {
  const a = state.attach, tray = $("#attach-tray");
  tray.hidden = !a.items.length;
  if (!a.items.length) { tray.replaceChildren(); return; }
  const busy = !!a.xhr;
  tray.replaceChildren(
    h("div", { class: "attach-list" }, a.items.map((it, i) => h("div", { class: "attach-item" + (it.doc || it.other ? " attach-doc" : ""), title: it.file.name },
      it.doc || it.noPreview ? h("span", { class: "doc-thumb" }, h("span", { class: "doc-ext" }, docExt(it.file.name)), h("span", { class: "doc-name" }, it.file.name))
        : h("img", { src: it.url, alt: it.file.name }),
      busy ? null : h("button", { type: "button", class: "attach-remove", "aria-label": `Remove ${it.file.name}`,
        onclick: () => { if (it.url) URL.revokeObjectURL(it.url); a.items.splice(i, 1); renderAttachments(); } }, "×")))),
    h("div", { class: "attach-status" },
      busy
        ? [h("span", {}, progress == null ? "Sending…" : progress >= 1 ? "Finishing…" : `Sending… ${Math.round(progress * 100)}%`),
          h("span", { class: "attach-bar" }, h("span", { style: `width:${Math.round((progress || 0) * 100)}%` })),
          h("button", { type: "button", class: "btn btn-quiet", onclick: () => { a.xhr?.abort(); } }, "Cancel")]
        : [h("span", {}, `${a.items.length} ${a.items.every((x) => x.doc) ? "document" : a.items.some((x) => x.doc || x.other) ? "file" : "picture"}${a.items.length === 1 ? "" : "s"} ready. ${a.items.some((x) => x.doc) ? `Ask about ${a.items.length === 1 ? "it" : "them"} if you like` : "Add a caption if you like"}, then send.`),
          state.documents?.marks && a.items.some((x) => !x.other) ? cloudTick(a) : null, // files to download never go to bots
          h("button", { type: "button", class: "btn btn-quiet", onclick: clearAttachments }, "Remove all")]));
  $("#composer .send").disabled = busy;
}

// cloudTick: documents are for models on your network only unless this is
// ticked (chat/ingest.go).
function cloudTick(a) {
  const box = h("input", { type: "checkbox", checked: !!a.cloud });
  box.addEventListener("change", () => { a.cloud = box.checked; });
  return h("label", { class: "pick-check attach-cloud", title: "Unticked, bots on cloud models can't see these files" }, box, h("span", {}, "OK for cloud models"));
}

// sendPictures uploads the tray's pictures with the message box text as caption.
export function sendPictures(caption) {
  const a = state.attach, c = state.current, input = $("#input");
  if (a.xhr || !a.items.length) return;
  const form = new FormData();
  form.append("conversation_id", c.id);
  form.append("content", caption);
  if (state.replyTo?.conversation_id === c.id) form.append("reply_to", state.replyTo.id);
  for (const it of a.items) form.append("files", it.file, it.file.name);
  if (a.cloud) form.append("cloud", "1");
  const xhr = new XMLHttpRequest();
  a.xhr = xhr;
  xhr.open("POST", "/ui/upload");
  xhr.setRequestHeader("X-Lounge", "1");
  xhr.upload.onprogress = (e) => { if (e.lengthComputable) renderAttachments(e.loaded / e.total); };
  const done = () => { a.xhr = null; $("#composer .send").disabled = false; };
  xhr.onload = () => {
    done();
    let data = {};
    try { data = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
    if (xhr.status === 200) {
      clearAttachments();
      clearReply();
      if (state.archivedMine[c.id]) { delete state.archivedMine[c.id]; renderSidebar(); if (state.current?.id === c.id) { renderHeader(); renderMembers(); } }
      if (input.value.trim() === caption) { input.value = ""; input.dispatchEvent(new Event("input")); }
      scrollToBottom(true);
    } else if (xhr.status === 401) {
      showAuth();
    } else {
      renderAttachments();
      toast(data.error || `Couldn't share the files (error ${xhr.status}).`, true);
    }
  };
  xhr.onerror = () => { done(); renderAttachments(); toast("Couldn't reach the server. Your files are still here; try again.", true); };
  xhr.onabort = () => { done(); renderAttachments(); };
  xhr.send(form);
  renderAttachments(0);
}

export function wireAttachments() {
  const picker = $("#attach-input"), onlyPicsAndDocs = picker.accept;
  // Any file, when some kind of file to download is allowed.
  $("#btn-attach").addEventListener("click", () => { picker.accept = anyFileKind() ? "" : onlyPicsAndDocs; picker.click(); });
  $("#btn-files").addEventListener("click", addFiles);
  picker.addEventListener("change", () => { addAttachments([...picker.files]); picker.value = ""; });
  // Paste a picture (e.g. a screenshot) into the message box.
  $("#input").addEventListener("paste", (e) => {
    const files = [...(e.clipboardData?.files || [])].filter((f) => f.type.startsWith("image/"));
    if (!files.length || !attachReady()) return;
    e.preventDefault();
    addAttachments(files.map((f, i) => f.name && f.name !== "image.png" ? f : new File([f], `pasted-${Date.now()}${i ? "-" + i : ""}.${(f.type.split("/")[1] || "png").replace("jpeg", "jpg")}`, { type: f.type })));
  });
  // Drag pictures anywhere onto the conversation.
  const main = $("#room");
  let depth = 0;
  const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes("Files");
  main.addEventListener("dragenter", (e) => { if (!hasFiles(e) || !attachReady()) return; e.preventDefault(); depth++; main.classList.add("dropping"); });
  main.addEventListener("dragover", (e) => { if (hasFiles(e) && attachReady()) { e.preventDefault(); e.dataTransfer.dropEffect = "copy"; } });
  main.addEventListener("dragleave", () => { if (--depth <= 0) { depth = 0; main.classList.remove("dropping"); } });
  main.addEventListener("drop", (e) => {
    depth = 0; main.classList.remove("dropping");
    if (!hasFiles(e) || !attachReady()) return;
    e.preventDefault();
    addAttachments([...e.dataTransfer.files]);
  });
}

// ---------------------------------------------------------------- dictation

export const SPEECH_LANGS = [["", "Server default"], ["auto", "Detect automatically"], ["en", "English"], ["es", "Spanish"], ["fr", "French"],
  ["de", "German"], ["it", "Italian"], ["pt", "Portuguese"], ["nl", "Dutch"], ["ru", "Russian"], ["uk", "Ukrainian"], ["pl", "Polish"],
  ["tr", "Turkish"], ["ar", "Arabic"], ["hi", "Hindi"], ["ja", "Japanese"], ["ko", "Korean"], ["zh", "Chinese"]];
export const REC_MAX_SECONDS = 300, REC_RATE = 16000;

export function dictationFields(me) {
  const keep = () => ({ speech_backend: me.speech_backend || "", speech_language: me.speech_language || "", speech_auto_send: !!me.speech_auto_send });
  if (!dictationEngine()) return { el: null, read: keep };
  const server = h("select", {}, h("option", { value: "" }, "Default"),
    az(state.speech.servers, (s) => s.name).map((s) => h("option", { value: s.name, selected: s.name === me.speech_backend }, s.name)));
  const lang = h("select", {}, az(SPEECH_LANGS, ([, l]) => l, ([v]) => v === "" || v === "auto").map(([v, l]) => h("option", { value: v, selected: v === (me.speech_language || "") }, l)));
  const auto = h("input", { type: "checkbox", checked: !!me.speech_auto_send });
  return {
    el: h("div", { class: "stack" },
      h("p", { class: "section-label" }, "Dictation"),
      h("p", { class: "subtle" }, "Press the microphone in the message box and speak: your words show as you say them, for you to check before sending. Or hold the microphone (or Ctrl+Space in the message box) while you talk, and let go to stop."),
      dictationEngine() === "browser" ? h("p", { class: "subtle" }, "This server uses your browser's speech recognition: Chrome and Edge send what you say to Google, Safari to Apple.") : null,
      h("div", { class: "grid-2" },
        state.speech.servers.length > 1 ? h("label", {}, "Speech recognition server", server) : null,
        h("label", {}, "Language you speak", lang)),
      h("label", { class: "pick-check" }, auto, h("span", {}, "Send right away ", h("span", { class: "subtle" }, "instead of letting me check it first")))),
    read: () => ({ speech_backend: server.value, speech_language: lang.value, speech_auto_send: auto.checked }),
  };
}

// The browser's own speech recognition (Chrome, Edge, Safari): used only when
// there's no server and an admin allowed it (Settings → Dictation by the
// browser), since the browser sends the audio to its maker.
const BrowserSR = window.SpeechRecognition || window.webkitSpeechRecognition;

// dictationEngine: "server", "browser", or "" (no microphone).
export function dictationEngine() {
  if (!featureOn("dictation")) return "";
  if (state.speech.servers.length) return "server";
  if (featureOn("browser_dictation") && BrowserSR) return "browser";
  return "";
}

const PEEK_EVERY = 2500, PEEK_MAX_SECONDS = 58; // live words from a server: a look every 2.5 s, for the first minute
const SILENCE_MS = 1400, LOUD = 10;             // voice mode: this long quiet after speaking ends a turn

function speechLang() {
  const me = state.users.get(state.me.id) || state.me;
  const l = me.speech_language && me.speech_language !== "auto" ? me.speech_language : "";
  return l || navigator.language || "en-US";
}

// browserSpeechOK: the first time, say where the audio goes.
function browserSpeechOK() {
  try { if (localStorage.getItem("lounge.browserSpeech") === "1") return Promise.resolve(true); } catch { /* ask */ }
  return new Promise((resolve) => {
    dialog({
      title: "Dictation by your browser",
      body: h("div", { class: "stack" },
        h("p", {}, "This server has no speech recognition of its own, so your browser turns your speech into text."),
        h("p", { class: "subtle" }, "Chrome and Edge send what you say to Google, Safari to Apple, under their own privacy terms. Nothing is kept by the Lounge.")),
      actions: [h("span", { class: "spacer" }),
        action("Not now", async () => { closeDialog(); resolve(false); }, "btn btn-quiet"),
        action("Use my browser's", async () => { try { localStorage.setItem("lounge.browserSpeech", "1"); } catch { /* ask again */ } closeDialog(); resolve(true); }, "btn btn-primary")],
      onClose: () => resolve(false),
    });
  });
}

// startRecording: the microphone in the message box (or voice mode, with
// opts.voice: it stops by itself when you stop talking, and hands the text
// to opts.onText instead of the box). opts.canvas: where to draw the wave.
export async function startRecording(opts = {}) {
  if (state.rec || !state.current) return;
  const engine = dictationEngine();
  if (!engine) return;
  if (!window.isSecureContext || !navigator.mediaDevices?.getUserMedia) {
    dialog({ title: "The microphone needs HTTPS", body: h("div", { class: "stack" },
      h("p", {}, "Browsers only let a page use the microphone when it's opened with https:// (or as localhost)."),
      h("p", { class: "subtle" }, "Ask your admin to start the server with -tls-auto (or with their own certificate), then open the Lounge's https:// address. The README's HTTPS section explains it.")),
      actions: [action("OK", async () => closeDialog(), "btn btn-primary")] });
    return;
  }
  if (engine === "browser" && !(await browserSpeechOK())) return;
  let stream;
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
  } catch (err) {
    toast(err.name === "NotAllowedError" ? "The microphone is blocked for this site. Allow it in the browser's address bar, then try again." :
      err.name === "NotFoundError" ? "No microphone was found." : "Couldn't start the microphone: " + err.message, true);
    return;
  }
  const ctx = new AudioContext();
  const source = ctx.createMediaStreamSource(stream);
  const analyser = ctx.createAnalyser();
  analyser.fftSize = 512;
  source.connect(analyser);
  const input = $("#input");
  const at = input.selectionStart ?? input.value.length;
  const rec = {
    engine, opts, stream, ctx, analyser, node: null, chunks: [], samples: 0, rate: ctx.sampleRate, started: Date.now(), timer: null, raf: 0,
    busy: false, original: input.value, before: input.value.slice(0, at), after: input.value.slice(at), live: "", heard: false, lastLoud: 0,
    levels: [], peekBusy: false, lastPeek: 0, sr: null, finals: "", interim: "",
  };
  if (engine === "server") {
    try {
      await ctx.audioWorklet.addModule("/static/recorder-worklet.js");
    } catch (err) {
      stream.getTracks().forEach((t) => t.stop()); ctx.close();
      toast("This browser can't record here: " + err.message, true);
      return;
    }
    const node = new AudioWorkletNode(ctx, "lounge-recorder");
    node.port.onmessage = (e) => { rec.chunks.push(e.data); rec.samples += e.data.length; };
    source.connect(node);
    const mute = ctx.createGain(); // browsers only run nodes that lead to the speakers; this one is silent
    mute.gain.value = 0;
    node.connect(mute).connect(ctx.destination);
    rec.node = node;
  } else {
    const sr = new BrowserSR();
    sr.lang = speechLang();
    sr.continuous = !opts.voice; // voice mode: one utterance, then it ends by itself
    sr.interimResults = true;
    sr.onresult = (e) => {
      let finals = "", interim = "";
      for (const r of e.results) (r.isFinal ? (finals += r[0].transcript) : (interim += r[0].transcript));
      rec.finals = finals; rec.interim = interim;
      showLive(rec, (finals + interim).trim());
    };
    sr.onerror = (e) => {
      if (e.error === "no-speech" || e.error === "aborted") return;
      rec.srError = e.error === "not-allowed" || e.error === "service-not-allowed"
        ? "Speech recognition is blocked in this browser." : e.error === "network" ? "Your browser couldn't reach its speech service." : "Speech recognition stopped: " + e.error;
    };
    sr.onend = () => {
      if (rec.srDone) { rec.srDone(); return; }
      if (state.rec !== rec) return;
      if (opts.voice || rec.srError) { finishRecording(); return; }
      try { sr.start(); } catch { finishRecording(); } // browsers stop after a pause; keep listening until Done
    };
    try { sr.start(); } catch (err) {
      stream.getTracks().forEach((t) => t.stop()); ctx.close();
      toast("Couldn't start speech recognition: " + err.message, true);
      return;
    }
    rec.sr = sr;
  }
  state.rec = rec;
  $("#btn-mic").classList.add("recording");
  $("#btn-mic").setAttribute("aria-label", "Stop and write it down");
  renderRecBar();
  rec.timer = setInterval(() => {
    if ((Date.now() - rec.started) / 1000 >= REC_MAX_SECONDS) { finishRecording(); return; }
    renderRecBar();
    if (rec.engine === "server" && !opts.voice) peek(rec);
  }, 250);
  const level = new Uint8Array(analyser.fftSize);
  let lastBar = 0;
  const meter = (now) => {
    if (state.rec !== rec) return;
    analyser.getByteTimeDomainData(level);
    let peak = 0;
    for (const v of level) peak = Math.max(peak, Math.abs(v - 128));
    if (peak > LOUD) { rec.heard = true; rec.lastLoud = Date.now(); }
    if (opts.voice && !rec.busy && rec.heard && Date.now() - rec.lastLoud > SILENCE_MS) { finishRecording(); return; }
    if (now - lastBar > 60) { lastBar = now; rec.levels.push(Math.min(1, peak / 64)); if (rec.levels.length > 400) rec.levels.shift(); }
    drawWave(rec.opts.canvas || document.querySelector("#composer .dictate-wave"), rec.levels);
    opts.onLevel?.(peak);
    rec.raf = requestAnimationFrame(meter);
  };
  rec.raf = requestAnimationFrame(meter);
  document.addEventListener("keydown", recKeys);
}

// showLive writes the words so far into the message box (greyed until done).
function showLive(rec, text) {
  if (state.rec !== rec || rec.opts.voice) { rec.live = text; rec.opts.onLive?.(text); return; }
  rec.live = text;
  const input = $("#input");
  const sep = rec.before && text && !/\s$/.test(rec.before) ? " " : "";
  input.value = rec.before + sep + text + (rec.after && text && !/^\s/.test(rec.after) ? " " : "") + rec.after;
  input.classList.toggle("live", !!text);
  input.dispatchEvent(new Event("input"));
}

// peek: a server's look at the recording so far, for live words.
async function peek(rec) {
  const secs = rec.samples / rec.rate;
  if (rec.peekBusy || rec.busy || secs < 1 || secs > PEEK_MAX_SECONDS || Date.now() - rec.lastPeek < PEEK_EVERY) return;
  rec.peekBusy = true; rec.lastPeek = Date.now();
  try {
    const wav = encodeWAV(downsample(joinChunks(rec.chunks, rec.samples), rec.rate, REC_RATE), REC_RATE);
    const res = await fetch("/ui/transcribe?partial=1", { method: "POST", headers: { "Content-Type": "audio/wav", "X-Lounge": "1" }, body: wav });
    const data = await res.json().catch(() => ({}));
    if (res.ok && data.text && state.rec === rec && !rec.busy) showLive(rec, data.text.trim());
  } catch { /* the final one counts */ } finally { rec.peekBusy = false; }
}

// drawWave: recent loudness as bars, newest on the right.
function drawWave(canvas, levels) {
  if (!canvas) return;
  const dpr = window.devicePixelRatio || 1, w = canvas.clientWidth, hgt = canvas.clientHeight;
  if (!w || !hgt) return;
  if (canvas.width !== Math.round(w * dpr)) { canvas.width = Math.round(w * dpr); canvas.height = Math.round(hgt * dpr); }
  const g = canvas.getContext("2d");
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, w, hgt);
  g.fillStyle = getComputedStyle(canvas).color;
  const step = 4, n = Math.floor(w / step);
  const recent = levels.slice(-n);
  for (let i = 0; i < recent.length; i++) {
    const bar = Math.max(2, recent[i] * hgt * 0.9);
    const x = w - (recent.length - i) * step;
    g.fillRect(x, (hgt - bar) / 2, 2, bar);
  }
}

export function recKeys(e) {
  if (!state.rec || state.rec.busy) return;
  if (e.key === "Escape") { e.preventDefault(); cancelRecording(); }
}

// renderRecBar: while dictating, the message box's buttons give way to a
// wave, the time, ✕ and ✓ (voice mode draws its own).
export function renderRecBar(status) {
  const box = $("#composer"), rec = state.rec;
  let bar = box.querySelector(".dictate-bar");
  if (!rec || rec.opts.voice) { bar?.remove(); box.classList.remove("dictating"); return; }
  if (!bar) {
    bar = h("div", { class: "dictate-bar", role: "status", "aria-live": "polite" },
      h("canvas", { class: "dictate-wave", "aria-hidden": "true" }),
      h("span", { class: "dictate-time" }),
      h("button", { type: "button", class: "icon-btn dictate-cancel", "aria-label": "Cancel dictation", title: "Cancel (Esc)", onclick: cancelRecording }, "✕"),
      h("button", { type: "button", class: "icon-btn dictate-done", "aria-label": "Done: write it down", title: "Done", onclick: () => finishRecording() }, "✓"));
    box.querySelector(".send").before(bar);
    box.classList.add("dictating");
  }
  const secs = Math.floor((Date.now() - rec.started) / 1000);
  bar.querySelector(".dictate-time").textContent = rec.busy ? (status || "Writing it down…") : `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`;
  bar.classList.toggle("busy", rec.busy);
  for (const b of bar.querySelectorAll("button")) b.disabled = rec.busy && b.classList.contains("dictate-done");
}

export function stopCapture(rec) {
  clearInterval(rec.timer);
  cancelAnimationFrame(rec.raf);
  if (rec.node) rec.node.port.onmessage = null;
  rec.stream.getTracks().forEach((t) => t.stop());
  rec.ctx.close().catch(() => {});
  document.removeEventListener("keydown", recKeys);
  $("#btn-mic").classList.remove("recording");
  $("#btn-mic").setAttribute("aria-label", "Dictate a message");
}

export function cancelRecording() {
  const rec = state.rec;
  if (!rec) return;
  rec.abort?.abort();
  if (rec.sr) { rec.srDone = () => {}; try { rec.sr.abort(); } catch { /* gone */ } }
  if (!rec.busy) stopCapture(rec);
  state.rec = null;
  if (!rec.opts.voice) { const input = $("#input"); input.value = rec.original; input.classList.remove("live"); input.dispatchEvent(new Event("input")); }
  renderRecBar();
  rec.opts.onCancel?.();
}

export async function finishRecording() {
  const rec = state.rec;
  if (!rec || rec.busy) return;
  rec.busy = true;
  renderRecBar();
  let text = "";
  try {
    if (rec.engine === "browser") {
      await new Promise((resolve) => {
        rec.srDone = resolve;
        try { rec.sr.stop(); } catch { resolve(); }
        setTimeout(resolve, 2500); // some browsers never say they ended
      });
      stopCapture(rec);
      if (rec.srError && !rec.finals && !rec.interim) throw new Error(rec.srError);
      text = (rec.finals + rec.interim).trim();
    } else {
      stopCapture(rec);
      const wav = encodeWAV(downsample(joinChunks(rec.chunks, rec.samples), rec.rate, REC_RATE), REC_RATE);
      rec.abort = new AbortController();
      const res = await fetch("/ui/transcribe", { method: "POST", headers: { "Content-Type": "audio/wav", "X-Lounge": "1" }, body: wav, signal: rec.abort.signal });
      const data = await res.json().catch(() => ({}));
      if (state.rec !== rec) return; // cancelled meanwhile
      if (res.status === 401) { showAuth(); return; }
      if (!res.ok) throw new Error(data.error || `Speech recognition failed (error ${res.status}).`);
      text = (data.text || "").trim();
    }
    if (state.rec !== rec) return;
    if (rec.opts.voice) { state.rec = null; rec.opts.onText?.(text); return; }
    const input = $("#input");
    input.value = rec.before + rec.after; // the live words give way to the final ones
    input.classList.remove("live");
    input.setSelectionRange(rec.before.length, rec.before.length);
    if (!text) { input.value = rec.original; toast("Didn't catch anything. Try again a little closer to the microphone.", true); return; }
    insertDictation(text, !rec.original.trim());
  } catch (err) {
    if (err.name !== "AbortError") {
      toast(err.message, true);
      if (!rec.opts.voice) { const input = $("#input"); input.value = rec.original; input.classList.remove("live"); }
    }
    if (rec.opts.voice && state.rec === rec) { state.rec = null; rec.opts.onText?.(""); }
  } finally {
    if (state.rec === rec) { state.rec = null; }
    renderRecBar();
  }
}

export function insertDictation(text, wasEmpty = !$("#input").value.trim()) {
  const input = $("#input");
  const at = input.selectionStart ?? input.value.length;
  const before = input.value.slice(0, at), after = input.value.slice(at);
  const sep = before && !/\s$/.test(before) ? " " : "";
  input.value = before + sep + text + (after && !/^\s/.test(after) ? " " : "") + after;
  const pos = (before + sep + text).length;
  input.setSelectionRange(pos, pos);
  input.dispatchEvent(new Event("input"));
  const me = state.users.get(state.me.id) || state.me;
  if (me.speech_auto_send && wasEmpty && !state.attach.items.length) $("#composer").requestSubmit();
  else input.focus();
}

// wireDictation: click the microphone to start and again to stop, or hold it
// (or Ctrl+Space in the message box) and let go to stop.
export function wireDictation() {
  const mic = $("#btn-mic");
  let downAt = 0, startedHere = false;
  mic.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    downAt = Date.now();
    startedHere = !state.rec;
    if (state.rec) finishRecording(); else startRecording();
  });
  mic.addEventListener("pointerup", () => {
    if (startedHere && state.rec && !state.rec.busy && Date.now() - downAt > 450) finishRecording(); // held: let go to stop
    startedHere = false;
  });
  mic.addEventListener("click", (e) => { if (e.detail === 0) (state.rec ? finishRecording() : startRecording()); }); // keyboard
  let held = false;
  $("#input").addEventListener("keydown", (e) => {
    if (e.code !== "Space" || !e.ctrlKey || e.repeat || mic.hidden) return;
    e.preventDefault();
    if (!state.rec) { held = true; startRecording(); }
  });
  document.addEventListener("keyup", (e) => {
    if (!held || (e.code !== "Space" && e.key !== "Control")) return;
    held = false;
    if (state.rec && !state.rec.busy) finishRecording();
  });
}

export function joinChunks(chunks, total) {
  const out = new Float32Array(total);
  let o = 0;
  for (const c of chunks) { out.set(c, o); o += c.length; }
  return out;
}

// downsample averages the samples that fall into each output sample.
export function downsample(input, from, to) {
  if (from === to) return input;
  const ratio = from / to, n = Math.floor(input.length / ratio), out = new Float32Array(n);
  for (let i = 0; i < n; i++) {
    const start = Math.floor(i * ratio), end = Math.min(input.length, Math.floor((i + 1) * ratio));
    let sum = 0;
    for (let j = start; j < end; j++) sum += input[j];
    out[i] = end > start ? sum / (end - start) : 0;
  }
  return out;
}

export function encodeWAV(samples, rate) {
  const buf = new ArrayBuffer(44 + samples.length * 2), v = new DataView(buf);
  const str = (o, s) => { for (let i = 0; i < s.length; i++) v.setUint8(o + i, s.charCodeAt(i)); };
  str(0, "RIFF"); v.setUint32(4, 36 + samples.length * 2, true); str(8, "WAVE");
  str(12, "fmt "); v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
  v.setUint32(24, rate, true); v.setUint32(28, rate * 2, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true);
  str(36, "data"); v.setUint32(40, samples.length * 2, true);
  for (let i = 0; i < samples.length; i++) {
    const x = Math.max(-1, Math.min(1, samples[i]));
    v.setInt16(44 + i * 2, x < 0 ? x * 0x8000 : x * 0x7fff, true);
  }
  return new Blob([buf], { type: "audio/wav" });
}

// --- admin: speech recognition servers

export async function showSpeechServers() {
  const res = await rpc("listSTTBackends");
  const list = res.backends || [];
  const kindLabel = { openai: "OpenAI-compatible", whisper_cpp: "whisper.cpp", nvidia: "NVIDIA NIM", vosk: "Vosk" };
  dialog({
    title: "Speech recognition",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "Servers that turn people's dictation into text: Whisper and Distil-Whisper, NVIDIA Parakeet and Canary, Qwen3-ASR, Moonshine or Vosk. Recordings and transcripts aren't stored."),
      list.length ? h("div", { class: "pick-list" }, list.map((v) => h("button", { class: "pick", type: "button", onclick: () => editSpeechServer(v) },
        h("span", { class: "room-glyph", style: "background:var(--felt);color:var(--felt-ink)" }, "🎙"),
        h("span", { class: "who" }, h("strong", {}, v.name), h("small", {}, `${v.url}, ${kindLabel[v.kind] || v.kind}${v.model ? ", " + v.model : ""}`)))))
        : h("p", {}, "No speech recognition servers yet.")),
    actions: [action("Add server", async () => editSpeechServer(null), "btn btn-primary")],
  });
}

export function editSpeechServer(v) {
  const isNew = !v;
  v = v || { kind: "openai", timeout_seconds: 120 };
  const f = {
    name: h("input", { value: v.name || "", disabled: !isNew, placeholder: "whisper", spellcheck: "false" }),
    kind: h("select", {},
      h("option", { value: "openai", selected: v.kind === "openai" }, "OpenAI-compatible"),
      h("option", { value: "whisper_cpp", selected: v.kind === "whisper_cpp" }, "whisper.cpp server"),
      h("option", { value: "nvidia", selected: v.kind === "nvidia" }, "NVIDIA NIM (Parakeet, Canary)"),
      h("option", { value: "vosk", selected: v.kind === "vosk" }, "Vosk server")),
    url: h("input", { value: v.url || "", spellcheck: "false" }),
    model: h("input", { value: v.model || "", spellcheck: "false", list: "stt-models" }),
    key: h("input", { type: "password", autocomplete: "new-password", placeholder: v.has_api_key ? "Saved; leave empty to keep it" : "Only if the server needs one" }),
    lang: h("select", {}, az(SPEECH_LANGS.filter(([c]) => c !== ""), ([, l]) => l, ([c]) => c === "auto").map(([c, l]) => h("option", { value: c === "auto" ? "" : c, selected: (v.language || "") === (c === "auto" ? "" : c) }, l))),
    timeout: h("input", { type: "number", min: "10", max: "600", value: v.timeout_seconds || 120 }),
  };
  // Names servers commonly use; any name the server lists works.
  const models = h("datalist", { id: "stt-models" }, az(["Systran/faster-whisper-large-v3", "Systran/faster-distil-whisper-large-v3",
    "distil-whisper/distil-large-v3.5", "nvidia/parakeet-tdt-0.6b-v3", "nvidia/canary-1b-v2", "Qwen/Qwen3-ASR-1.7B", "Qwen/Qwen3-ASR-0.6B",
    "UsefulSensors/moonshine-base", "whisper-1"]).map((m) => h("option", { value: m })));
  const modelHint = h("span", { class: "sub" });
  const modelRow = h("label", {}, h("span", {}, "Model ", modelHint), f.model, models);
  const keyRow = h("label", {}, "API key", f.key);
  const help = h("p", { class: "subtle" });
  const HELP = {
    openai: ["http://172.21.5.92:8000", "Systran/faster-whisper-large-v3", "as the server names it",
      "Speaches (Whisper, Distil-Whisper), LocalAI (Whisper, Distil-Whisper, Moonshine, Parakeet, Qwen3-ASR), vLLM serving Qwen3-ASR, or a hosted API like OpenAI or Groq."],
    whisper_cpp: ["http://192.168.1.20:8080", "", "",
      "whisper.cpp's whisper-server, with a Whisper or Distil-Whisper ggml model."],
    nvidia: ["http://192.168.1.20:9000", "optional", "optional; otherwise the language picks it",
      "An NVIDIA speech NIM running Parakeet or Canary (port 9000). Languages are sent as en-US, de-DE and so on; with no default language, English."],
    vosk: ["ws://192.168.1.20:2700", "", "",
      "vosk-server (WebSocket, port 2700). It uses the language of the model it loaded, so the language setting doesn't apply."],
  };
  const sync = () => {
    const [url, ph, hint, text] = HELP[f.kind.value];
    modelRow.hidden = !hint;
    keyRow.hidden = f.kind.value === "whisper_cpp" || f.kind.value === "vosk";
    f.url.placeholder = url;
    f.model.placeholder = ph;
    modelHint.textContent = hint;
    help.textContent = text;
  };
  f.kind.addEventListener("change", sync);
  sync();
  const status = h("p", { class: "subtle", role: "status" });
  const read = () => ({
    name: f.name.value.trim(), kind: f.kind.value, url: f.url.value.trim(), model: modelRow.hidden ? "" : f.model.value.trim(),
    api_key: keyRow.hidden ? "" : f.key.value, language: f.lang.value, timeout_seconds: Number(f.timeout.value) || 120,
  });
  const acts = [];
  if (!isNew) acts.push(action("Delete", async () => {
    if (!confirmInline(acts[0], "Click again to delete")) return;
    await rpc("deleteSTTBackend", { name: v.name });
    await refreshDirectory(); toast("Server deleted"); await showSpeechServers();
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Check connection", async () => {
    status.textContent = "Checking… (sending a 2-second test sound)";
    const res = await rpc("probeSTTBackend", read());
    if (!res.ok) { status.textContent = "Couldn't connect: " + sentence(res.error); return; }
    const t = res.took_seconds;
    status.textContent = `Connected. A ${res.sample_seconds}-second test sound took ${t.toFixed(1)} s to transcribe. ` +
      (t < 2 ? "Fast enough for comfortable dictation." : t < 6 ? "Usable; a smaller model would be quicker." : "Slow: try a smaller model or a GPU.");
  }), action(isNew ? "Add server" : "Save", async () => {
    await rpc("saveSTTBackend", read());
    ed.dirty.clean();
    await refreshDirectory(); toast(isNew ? "Server added" : "Server saved"); await showSpeechServers();
  }, "btn btn-primary"));
  const ed = editorDialog({
    title: isNew ? "Add a speech recognition server" : `Edit ${v.name}`,
    actions: acts,
    sections: [{ id: "server", label: "Speech recognition", hint: "A speech-to-text server for dictation and voice messages.",
      els: [h("div", { class: "grid-2" }, h("label", {}, "Name", f.name), h("label", {}, "Server type", f.kind)),
        help, h("label", {}, "Address", f.url), h("div", { class: "grid-2" }, modelRow, keyRow), status,
        h("div", { class: "grid-2" }, h("label", {}, "Default language", f.lang), h("label", {}, h("span", {}, "Time limit ", h("span", { class: "sub" }, "seconds")), f.timeout))] }],
  });
}

// ---------------------------------------------------------------- profile picture viewer

// avatarButton is an avatar you can click: with a picture or clip it opens a
// large view; otherwise it opens the profile (unless we're already on it).
export function avatarButton(kind, id, size = "", onProfile = false) {
  const p = profileOf(kind, id);
  const a = avatar(kind, id, size);
  if ((!p.picture && onProfile) || (kind === "bot" && id === "console")) return a; // the console's model has no profile
  return h("button", {
    type: "button", class: "avatar-btn" + (p.picture ? " has-pic" : "") + (kind === "bot" ? " is-bot" : ""),
    "aria-label": p.picture ? `View ${p.name}'s picture` : `View ${p.name}'s profile`,
    title: p.picture ? "View picture" : p.name,
    onclick: (e) => { e.stopPropagation(); p.picture ? viewAvatar(kind, id) : showProfile(kind, id); },
  }, a);
}

export function viewAvatar(kind, id) {
  const p = profileOf(kind, id);
  if (!p.picture) return;
  const src = "/ui/avatars/" + encodeURIComponent(p.picture);
  const isClip = /\.(mp4|webm)$/.test(p.picture);
  const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
  let media;
  if (isClip) {
    media = h("video", { src, loop: true, muted: true, playsinline: true, controls: true, autoplay: !reduce, preload: "auto",
      disablepictureinpicture: true, "aria-label": `${p.name}'s profile clip` });
    media.muted = true;
  } else {
    media = h("img", { src, alt: `${p.name}'s profile picture` });
  }
  const root = h("dialog", { class: "avatar-viewer", "aria-label": `${p.name}'s picture` },
    h("div", { class: "av-frame" + (kind === "bot" ? " is-bot" : "") }, media),
    h("div", { class: "av-caption" },
      h("strong", {}, p.name), kind === "bot" ? h("span", { class: "bot-tag" }, "bot") : null,
      h("span", { class: "spacer" }),
      isClip ? h("span", { class: "av-hint" }, "Muted; use the controls to hear it") : null,
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => { root.close(); showProfile(kind, id); } }, "View profile"),
      h("button", { type: "button", class: "btn btn-quiet", "aria-label": "Close", onclick: () => root.close() }, "Close")));
  // Clicking the dark area around the picture closes it.
  root.addEventListener("click", (e) => { if (e.target === root) root.close(); });
  root.addEventListener("close", () => { if (isClip) media.pause(); root.remove(); });
  document.body.append(root);
  root.showModal();
  if (isClip && !reduce) media.play().catch(() => {});
}

// ---------------------------------------------------------------- slideshow

export const SLIDE_SPEEDS = [3, 5, 8, 15];

// ---- full screen helpers (standard API, with Safari's webkit names as a fallback)

export function fullscreenSupported() {
  return !!(document.fullscreenEnabled || document.webkitFullscreenEnabled);
}
export function fullscreenElement() {
  return document.fullscreenElement || document.webkitFullscreenElement || null;
}
export function enterFullscreen(el) {
  if (el.requestFullscreen) return el.requestFullscreen({ navigationUI: "hide" });
  if (el.webkitRequestFullscreen) { el.webkitRequestFullscreen(); return Promise.resolve(); }
  return Promise.reject(new Error("this browser doesn't support it"));
}
export function exitFullscreen() {
  if (document.exitFullscreen) document.exitFullscreen().catch(() => {});
  else document.webkitExitFullscreen?.();
}

// openSlideshow shows every picture in the current conversation, full screen.
// startAt: an image id to begin with (default: the first picture).
export async function openSlideshow(startAt, autoplay = !startAt) {
  const c = state.current;
  if (!c) return;
  const res = await rpc("listImages", { conversation_id: c.id });
  const items = res.images || [];
  if (!items.length) { toast("No pictures or videos in this conversation yet."); return; }
  closeDialog();

  let index = Math.max(0, items.findIndex((x) => x.image.id === startAt));
  let playing = autoplay; // from the header or the chat link: play; from a picture's viewer: look first
  let seconds = (() => { try { return Number(localStorage.getItem("lounge.slideSeconds")) || 5; } catch { return 5; } })();
  let timer = null, started = 0;
  const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;

  const urlOf = (it, dl) => mediaURL(c.id, it.image, dl);
  const icon = (d, fill = false) => svgIcon(`<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true"><path d="${d}" ${fill ? 'fill="currentColor"' : 'fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"'}/></svg>`);
  const btn = (label, d, onclick, fill) => h("button", { type: "button", class: "ss-btn", "aria-label": label, title: label, onclick }, icon(d, fill));

  const imgA = h("img", { class: "ss-img on", alt: "" });
  const imgB = h("img", { class: "ss-img", alt: "" });
  const vid = h("video", { class: "ss-img ss-vid", muted: true, playsinline: true, controls: true });
  vid.muted = true;
  vid.addEventListener("ended", () => { if (playing && items.length > 1) go(index + 1); });
  const thumbOf = (it) => isClip(it.image)
    ? h("video", { src: urlOf(it) + "#t=0.5", muted: true, preload: "metadata", playsinline: true, "aria-hidden": "true" })
    : h("img", { src: urlOf(it), alt: "", loading: "lazy", decoding: "async" });
  const counter = h("span", { class: "ss-count", "aria-live": "polite" });
  const who = h("span", { class: "ss-who" });
  const caption = h("p", { class: "ss-caption" });
  const bar = h("div", { class: "ss-progress" }, h("span", {}));
  const thumbs = h("div", { class: "ss-thumbs", role: "list" });
  const playBtn = h("button", { type: "button", class: "ss-btn", onclick: () => setPlaying(!playing) });
  const speed = h("select", { class: "ss-speed", "aria-label": "Seconds per picture", title: "Seconds per picture" },
    SLIDE_SPEEDS.map((n) => h("option", { value: n, selected: n === seconds }, `${n} s`)));
  const download = h("a", { class: "ss-btn", "aria-label": "Download", title: "Download", download: "" },
    icon("M12 4v11m0 0-4-4m4 4 4-4M5 20h14"));
  const fullBtn = btn("Full screen", "M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5", () => toggleFull());

  const stage = h("div", { class: "ss-stage" }, imgA, imgB, vid,
    h("button", { type: "button", class: "ss-nav prev", "aria-label": "Previous picture", onclick: () => go(index - 1) }, icon("M15 5l-7 7 7 7")),
    h("button", { type: "button", class: "ss-nav next", "aria-label": "Next picture", onclick: () => go(index + 1) }, icon("M9 5l7 7-7 7")));
  const root = h("dialog", { class: "slideshow", "aria-label": `Pictures in ${convName(c)}` },
    bar,
    h("div", { class: "ss-top" },
      h("div", { class: "ss-title" }, h("strong", {}, convName(c)), counter),
      h("div", { class: "ss-tools" }, playBtn, speed, download, fullBtn,
        btn("Close", "M6 6l12 12M18 6 6 18", () => root.close()))),
    stage,
    h("div", { class: "ss-bottom" }, h("div", { class: "ss-meta" }, who, caption), thumbs));

  items.forEach((it, i) => thumbs.append(h("button", {
    type: "button", class: "ss-thumb", role: "listitem", "aria-label": `Picture ${i + 1}`, onclick: () => go(i),
  }, thumbOf(it))));

  function show(first = false) {
    const it = items[index];
    if (isClip(it.image)) {
      imgA.classList.remove("on"); imgB.classList.remove("on");
      vid.loop = !playing || items.length < 2;
      vid.src = urlOf(it);
      vid.setAttribute("aria-label", pictureLabel(it.image));
      vid.classList.add("on");
      vid.play().catch(() => {});
    } else {
      if (vid.classList.contains("on")) { vid.pause(); vid.classList.remove("on"); vid.removeAttribute("src"); vid.load(); }
      showPicture(it, first);
    }
    counter.textContent = `${index + 1} of ${items.length}`;
    const name = profileOf(it.author_kind, it.author_id).name || it.author_name;
    who.textContent = `${name}, ${dayLabel(new Date(it.created_at))} ${timeFmt.format(new Date(it.created_at))}`;
    caption.textContent = it.image.prompt || it.caption || (it.image.source === "upload" ? it.image.name || "" : "");
    download.href = urlOf(it, true);
    [...thumbs.children].forEach((t, i) => t.toggleAttribute("aria-current", i === index));
    thumbs.children[index]?.scrollIntoView({ block: "nearest", inline: "center", behavior: reduce ? "auto" : "smooth" });
    const following = items[(index + 1) % items.length];
    if (!isClip(following.image)) { const ahead = new Image(); ahead.src = urlOf(following); } // warm the cache
    restartTimer();
  }
  function showPicture(it, first) {
    const [cur, next] = imgA.classList.contains("on") ? [imgA, imgB] : [imgB, imgA];
    const swap = () => {
      if (reduce || first) { cur.classList.remove("on"); next.classList.add("on"); return; }
      requestAnimationFrame(() => { next.classList.add("on"); cur.classList.remove("on"); });
    };
    next.alt = pictureLabel(it.image);
    next.onload = swap;
    next.onerror = swap;
    next.src = urlOf(it);
    if (next.complete && next.naturalWidth) swap();
  }
  function go(i) {
    index = (i + items.length) % items.length;
    show();
  }
  function restartTimer() {
    clearTimeout(timer);
    bar.firstChild.style.animation = "none";
    void bar.offsetWidth; // restart the CSS animation
    if (!playing || items.length < 2 || isClip(items[index].image)) { bar.hidden = true; return; } // a clip moves on when it ends
    bar.hidden = false;
    bar.firstChild.style.animation = reduce ? "none" : `ss-fill ${seconds}s linear forwards`;
    started = Date.now();
    timer = setTimeout(() => go(index + 1), seconds * 1000);
  }
  function setPlaying(on) {
    playing = on && items.length > 1;
    playBtn.replaceChildren(icon(playing ? "M7 5h3v14H7zM14 5h3v14h-3z" : "M7 4.5v15l12-7.5z", true));
    playBtn.setAttribute("aria-label", playing ? "Pause" : "Play");
    playBtn.title = playing ? "Pause (space)" : "Play (space)";
    vid.loop = !playing || items.length < 2;
    restartTimer();
  }
  // Full screen: browsers won't make a <dialog> itself full screen, so the
  // whole page goes full screen and the slideshow (which covers the page)
  // fills it. Safari uses webkit-prefixed names.
  function toggleFull() {
    if (fullscreenElement()) exitFullscreen();
    else enterFullscreen(document.documentElement).catch((err) => toast("Full screen isn't available here: " + err.message, true));
  }
  const syncFull = () => {
    const on = !!fullscreenElement();
    fullBtn.replaceChildren(icon(on ? "M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5" : "M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"));
    fullBtn.setAttribute("aria-label", on ? "Exit full screen" : "Full screen");
    fullBtn.title = on ? "Exit full screen (F)" : "Full screen (F)";
  };
  fullBtn.hidden = !fullscreenSupported();
  for (const ev of ["fullscreenchange", "webkitfullscreenchange"]) document.addEventListener(ev, syncFull);
  syncFull();
  speed.addEventListener("change", () => {
    seconds = Number(speed.value);
    try { localStorage.setItem("lounge.slideSeconds", String(seconds)); } catch { /* private mode */ }
    restartTimer();
  });
  root.addEventListener("keydown", (e) => {
    if (e.target === speed || (e.target === vid && e.key === " ")) return;
    const keys = { ArrowLeft: () => go(index - 1), ArrowRight: () => go(index + 1), " ": () => setPlaying(!playing),
      Home: () => go(0), End: () => go(items.length - 1), f: toggleFull, F: toggleFull };
    if (keys[e.key]) { e.preventDefault(); keys[e.key](); }
  });
  let touchX = null;
  stage.addEventListener("touchstart", (e) => { touchX = e.touches[0].clientX; }, { passive: true });
  stage.addEventListener("touchend", (e) => {
    if (touchX === null) return;
    const dx = e.changedTouches[0].clientX - touchX;
    touchX = null;
    if (Math.abs(dx) > 40) go(index + (dx < 0 ? 1 : -1));
  });
  const onVisibility = () => { if (document.hidden) clearTimeout(timer); else restartTimer(); };
  document.addEventListener("visibilitychange", onVisibility);
  root.addEventListener("close", () => {
    clearTimeout(timer);
    vid.pause();
    document.removeEventListener("visibilitychange", onVisibility);
    for (const ev of ["fullscreenchange", "webkitfullscreenchange"]) document.removeEventListener(ev, syncFull);
    if (fullscreenElement()) exitFullscreen();
    state.slideshow = null;
    root.remove();
  });

  // New pictures posted while it's open join the end of the show.
  state.slideshow = {
    convId: c.id,
    add(m) {
      for (const img of m.data?.images || []) {
        if (items.some((x) => x.image.id === img.id)) continue;
        const it = { message_id: m.id, seq: m.seq, author_kind: m.author_kind, author_id: m.author_id, author_name: m.author_name, created_at: m.created_at, caption: m.content, image: img };
        items.push(it);
        const i = items.length - 1;
        thumbs.append(h("button", { type: "button", class: "ss-thumb", role: "listitem", "aria-label": `Picture ${i + 1}`, onclick: () => go(i) },
          thumbOf(it)));
      }
      counter.textContent = `${index + 1} of ${items.length}`;
      if (items.length > 1 && playBtn.disabled) { playBtn.disabled = false; }
    },
  };

  document.body.append(root);
  root.showModal();
  playBtn.disabled = items.length < 2;
  setPlaying(playing);
  show(true);
  root.focus();
}
