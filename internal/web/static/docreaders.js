// Admin → Document readers: the servers and vision models that read scanned
// pages, pictures of pages and the formats the Lounge doesn't read itself
// (chat/docreaders.go). Tried in order; the first that works wins.

import { az, h, rpc, state, toast } from "./app.js";
import { modelPicker } from "./code.js";

const KINDS = {
  docling: { label: "Docling Serve", url: "http://docling:5001", hint: "Reads PDFs (with OCR for scans), Office files, pictures and more; keeps tables. Runs on your network." },
  tika: { label: "Apache Tika", url: "http://tika:9998", hint: "Reads almost any format, including old .doc/.xls/.ppt, RTF and Outlook .msg; the -full image does OCR on scans. Runs on your network." },
  vision: { label: "Vision model", url: "", hint: "A model that can see pictures reads scanned pages one at a time. Pages with text keep their own text." },
};

export async function showDocReadersAdmin() {
  const { action, closeDialog, editorDialog } = await import("./dialogs.js");
  const { backendInfo } = await import("./admin.js");
  const r = await rpc("adminDocReaders");
  const rows = [];
  const list = h("div", { class: "stack" });
  const isCloud = (b) => !!backendInfo(b)?.cloud;

  const addRow = (d) => {
    const kind = h("select", { "aria-label": "Kind" }, az(Object.entries(KINDS), ([, v]) => v.label).map(([k, v]) => h("option", { value: k, selected: k === d.kind }, v.label)));
    const name = h("input", { "aria-label": "Name", value: d.name || "", placeholder: "e.g. docling", spellcheck: "false", maxlength: 30, translate: "no" });
    const url = h("input", { value: d.url || "", spellcheck: "false", translate: "no" });
    const key = h("input", { type: "password", autocomplete: "new-password", placeholder: d.has_key ? "Saved: leave empty to keep it" : "None" });
    const lang = h("input", { value: d.language || "", placeholder: "eng", spellcheck: "false", maxlength: 60 });
    const timeout = h("input", { type: "number", min: 0, max: 3600, value: d.timeout_seconds || "", placeholder: "Default" });
    const be = h("select", { "aria-label": "Backend" }, h("option", { value: "" }, "Choose…"),
      az(state.models).map((m) => { const info = backendInfo(m); return h("option", { value: m, selected: m === d.backend }, info ? `${m} · ${info.label}${info.cloud ? " (cloud)" : ""}` : m); }));
    const model = h("input", { value: d.model || "", placeholder: "A vision model, e.g. qwen2.5-vl", spellcheck: "false" });
    const pages = h("input", { type: "number", min: 0, max: 200, value: d.max_pages || "", placeholder: "30" });
    const on = h("input", { type: "checkbox", checked: !d.off });
    const hint = h("p", { class: "subtle" });
    const cloudNote = h("p", { class: "notice warn", hidden: true });
    const result = h("p", { class: "subtle", role: "status" });
    const server = h("div", { class: "grid-2 align-start" }, h("label", {}, "Address", url), h("label", {}, "API key (Docling, optional)", key));
    const vision = h("div", { class: "grid-2 align-start" }, h("label", {}, "Backend", be),
      h("div", { class: "field" }, h("span", { class: "field-title" }, "Model"), modelPicker(be, model).el),
      h("label", {}, "Most pages per document", pages));
    const sync = () => {
      const k = kind.value;
      hint.textContent = KINDS[k].hint;
      server.hidden = k === "vision";
      vision.hidden = k !== "vision";
      key.closest("label").hidden = k !== "docling";
      lang.closest("label").hidden = k === "vision";
      url.placeholder = KINDS[k].url;
      const cloud = k === "vision" && isCloud(be.value);
      cloudNote.hidden = !cloud;
      cloudNote.textContent = r.cloud_ok
        ? "This is a cloud service: scanned pages are sent to it, because Settings → Cloud models may read documents is on."
        : "This is a cloud service, so it's skipped until Settings → Cloud models may read documents is on.";
    };
    const value = () => ({
      name: name.value.trim(), kind: kind.value, url: url.value.trim(), api_key: key.value,
      language: lang.value.trim(), timeout_seconds: Number(timeout.value) || 0,
      backend: be.value, model: model.value.trim(), max_pages: Number(pages.value) || 0, off: !on.checked,
    });
    const card = h("div", { class: "card stack-tight docreader-row" });
    const move = (dir) => {
      const i = rows.indexOf(row), j = i + dir;
      if (j < 0 || j >= rows.length) return;
      [rows[i], rows[j]] = [rows[j], rows[i]];
      list.replaceChildren(...rows.map((x) => x.card));
    };
    const test = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Test");
    test.addEventListener("click", async () => {
      result.textContent = "Checking…";
      test.disabled = true;
      try {
        const t = await rpc("adminProbeDocReader", value());
        result.textContent = t.ok ? "✓ " + t.message : "✗ " + t.error;
      } catch (err) { result.textContent = "✗ " + err.message; } finally { test.disabled = false; }
    });
    card.append(
      h("div", { class: "row" }, h("label", { class: "pick-check" }, on, h("span", {}, "On")), h("span", { class: "spacer" }),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", "aria-label": "Try earlier", onclick: () => move(-1) }, "↑"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", "aria-label": "Try later", onclick: () => move(1) }, "↓"),
        test,
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { rows.splice(rows.indexOf(row), 1); card.remove(); } }, "Remove")),
      h("div", { class: "grid-2 align-start" }, h("label", {}, "Name", name), h("label", {}, "Kind", kind)),
      hint, server, vision,
      h("div", { class: "grid-2 align-start" }, h("label", {}, "OCR languages", lang), h("label", {}, "Time limit (seconds)", timeout)),
      cloudNote, result);
    kind.addEventListener("change", sync);
    be.addEventListener("change", sync);
    sync();
    const row = { card, value };
    rows.push(row);
    list.append(card);
  };
  (r.readers || []).forEach(addRow);
  const add = h("button", { type: "button", class: "btn btn-quiet" }, "Add a reader");
  add.addEventListener("click", () => {
    if (rows.length >= 6) { toast("Up to 6 document readers."); return; }
    const used = new Set(rows.map((x) => x.value().name));
    const k = used.has("docling") ? (used.has("tika") ? "vision" : "tika") : "docling";
    addRow({ kind: k, name: used.has(k) ? "" : k, url: KINDS[k].url });
  });

  const ed = editorDialog({
    title: "Document readers",
    what: "document readers",
    sections: [{ id: "readers", label: "Readers", summary: () => rows.length ? rows.map((x) => x.value().name).filter(Boolean).join(", ") : "None",
      hint: "Scanned PDFs, pictures of pages and old Office, RTF and Outlook files are read by these, tried in order. PDFs whose pages all have text are read by the Lounge itself and never sent.",
      els: [list, h("div", { class: "row" }, add),
        r.can_render ? null : h("p", { class: "notice warn" }, "pdftoppm (poppler-utils) isn't installed on this server, so a vision model can read pictures but not scanned PDF pages."),
        h("p", { class: "subtle" }, "Docling and Tika run as containers next to the Lounge (docker compose --profile docling, or --profile tika); keep them on your own network: what they read isn't encrypted on the way unless the address is https.")] }],
    actions: [h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("adminSaveDocReaders", { readers: rows.map((x) => x.value()) });
      ed.dirty.clean(); closeDialog(true); toast("Document readers saved.");
    }, "btn btn-primary")],
  });
}
