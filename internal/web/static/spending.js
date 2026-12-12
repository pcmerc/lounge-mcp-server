// Spending (web/spending.go): your own transactions, locked with your
// passphrase: monthly totals by category, a forecast, recurring bills,
// imports and categories.

import { az, fail, h, rpc, state, toast } from "./app.js";
import { confirmInline } from "./dialogs.js";
import { overlay } from "./library.js";

const ACCEPT = ".csv,.tsv,.txt,.xlsx,.xls,.ods,.ofx,.qfx,.pdf,.png,.jpg,.jpeg,.webp,.tif,.tiff,.heic,.heif";
const LOCKED = /locked/i;
const NO_CAT = "";

let money = (c) => (c / 100).toFixed(2);
const setCurrency = (cur) => {
  try {
    const f = new Intl.NumberFormat(undefined, { style: "currency", currency: cur || "USD" });
    money = (c) => f.format(c / 100);
  } catch { money = (c) => (c / 100).toFixed(2); }
};
const monthName = (m) => {
  const [y, mo] = m.split("-").map(Number);
  return new Date(Date.UTC(y, mo - 1, 1)).toLocaleDateString(undefined, { month: "short", year: "numeric", timeZone: "UTC" });
};
const parseMoney = (s) => {
  const v = Number(String(s).replace(/[^\d.,-]/g, "").replace(/,(?=\d{3}\b)/g, "").replace(",", "."));
  return Number.isFinite(v) ? Math.round(v * 100) : NaN;
};

export async function showSpending() {
  const { root, body, foot } = overlay("Spending", "spending");
  const view = { tab: "overview", data: null, report: null, filter: { month: "", cat: "*", q: "" } };
  const lockLine = h("span", { class: "subtle" });
  const lockBtn = h("button", { type: "button", class: "btn btn-quiet" }, "Lock");
  lockBtn.addEventListener("click", async () => { await rpc("spendLock"); show(); });
  foot.append(lockBtn, lockLine, h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-primary", onclick: () => root.close() }, "Done"));

  const handle = (err) => { if (LOCKED.test(err.message)) show(); else fail(err); };

  // ------------------------------------------------ locked
  const lockedView = (st) => {
    lockBtn.hidden = true; lockLine.textContent = "";
    const pass = h("input", { type: "password", autocomplete: st.set_up ? "current-password" : "new-password", "aria-label": "Passphrase", minlength: 10 });
    const err = h("p", { class: "form-error", role: "alert" });
    if (!st.set_up) {
      const again = h("input", { type: "password", autocomplete: "new-password", "aria-label": "Passphrase again" });
      const ok = h("input", { type: "checkbox" });
      const go = h("button", { type: "submit", class: "btn btn-primary" }, "Set up");
      const form = h("form", { class: "stack", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = "";
        if (pass.value !== again.value) { err.textContent = "The two passphrases aren't the same."; return; }
        if (!ok.checked) { err.textContent = "Tick the box to say you understand."; return; }
        go.disabled = true;
        try { await rpc("spendSetUp", { passphrase: pass.value }); show(); } catch (x) { err.textContent = x.message; go.disabled = false; }
      } },
      h("p", {}, "See where your money goes: import bank and card exports, statements and receipts, and get monthly totals by category, your recurring bills and a forecast of the next three months."),
      h("p", { class: "subtle" }, "It's private to you and locked with a passphrase only you know: not even the server's admins can open it. Statements and receipts are only read on this server or by models on its own network, never by a cloud service, and the files themselves aren't kept. While it's open, it locks itself after 15 minutes without use, and when you sign out."),
      h("label", {}, "Passphrase (at least 10 characters: a few words is easiest)", pass),
      h("label", {}, "The same again", again),
      h("label", { class: "pick-check" }, ok, h("span", {}, "I understand that a forgotten passphrase can't be recovered: the only way back is to delete everything and start again.")),
      err, h("div", { class: "row" }, go));
      body.replaceChildren(form);
      pass.focus();
      return;
    }
    const go = h("button", { type: "submit", class: "btn btn-primary" }, "Unlock");
    const form = h("form", { class: "stack", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = ""; go.disabled = true;
      try { await rpc("spendUnlock", { passphrase: pass.value }); show(); } catch (x) { err.textContent = x.message; go.disabled = false; pass.select(); }
    } },
    h("p", {}, "Your spending is locked."), h("label", {}, "Passphrase", pass), err, h("div", { class: "row" }, go));
    const forgot = h("details", { class: "subtle" }, h("summary", {}, "Forgot it?"),
      h("p", {}, "It can't be recovered. You can delete all your spending and start again: type DELETE to confirm."),
      (() => {
        const conf = h("input", { "aria-label": "Type DELETE" });
        return h("div", { class: "row" }, conf, h("button", { type: "button", class: "btn btn-danger-quiet", onclick: async () => {
          try { await rpc("spendDelete", { confirm: conf.value.trim() }); toast("Your spending was deleted."); show(); } catch (x) { fail(x); }
        } }, "Delete everything"));
      })());
    body.replaceChildren(form, forgot);
    pass.focus();
  };

  // ------------------------------------------------ open
  const tabs = h("div", { class: "row spend-tabs", role: "tablist" });
  const pane = h("div", { class: "stack" });
  const TABS = [["overview", "Overview"], ["forecast", "Forecast"], ["txns", "Transactions"], ["import", "Import"], ["settings", "Settings"]];
  const drawTabs = () => tabs.replaceChildren(...TABS.map(([id, label]) => h("button", {
    type: "button", role: "tab", class: "spend-tab" + (view.tab === id ? " active" : ""), "aria-selected": String(view.tab === id),
    onclick: () => { view.tab = id; drawTabs(); drawPane(); },
  }, label, id === "txns" && view.report?.needs_you ? h("span", { class: "spend-badge" }, String(view.report.needs_you)) : null)));

  const reload = async () => {
    const [d, r] = await Promise.all([rpc("spendData"), rpc("spendReport")]);
    view.data = d; view.report = r;
    setCurrency(d.settings.currency);
    const mins = Math.max(1, Math.round((new Date(d.status.locks_at) - Date.now()) / 60000));
    lockLine.textContent = d.status.busy || `Locks itself after ${mins} minutes without use`;
  };
  const show = async () => {
    try {
      const st = await rpc("spendStatus");
      if (!st.unlocked) { lockedView(st); return; }
      lockBtn.hidden = false;
      await reload();
      body.replaceChildren(tabs, pane);
      drawTabs(); drawPane();
      if (view.data.status.busy) pollBusy();
    } catch (err) { fail(err); }
  };
  let busyTimer = null;
  const pollBusy = () => {
    clearTimeout(busyTimer);
    busyTimer = setTimeout(async () => {
      if (!root.open) return;
      try { await reload(); drawTabs(); drawPane(); if (view.data.status.busy) pollBusy(); } catch (err) { handle(err); }
    }, 2000);
  };
  root.addEventListener("close", () => clearTimeout(busyTimer));

  const drawPane = () => {
    const fn = { overview: overviewPane, forecast: forecastPane, txns: txnsPane, import: importPane, settings: settingsPane }[view.tab];
    pane.replaceChildren(...[fn()].flat().filter(Boolean));
  };
  const refresh = async () => { try { await reload(); drawTabs(); drawPane(); } catch (err) { handle(err); } };

  // ------------------------------------------------ overview
  const overviewPane = () => {
    const r = view.report;
    if (!r.months.length) return [h("p", {}, "Nothing here yet."), h("p", { class: "subtle" }, "Start with Import: a CSV or Excel export from your bank or card, an OFX/QFX download, a statement PDF, or receipts.")];
    const months = r.months.slice(-12);
    const sel = h("select", { "aria-label": "Month" }, [...months].reverse().map((m) => h("option", { value: m.month }, monthName(m.month))));
    const box = h("div", { class: "stack-tight" });
    const drawMonth = () => {
      const m = months.find((x) => x.month === sel.value);
      const cats = Object.entries(m.by_category).filter(([, v]) => v !== 0).sort((a, b) => b[1] - a[1]);
      const top = Math.max(1, ...cats.map(([c, v]) => Math.max(v, r.budgets?.[c] || 0)));
      box.replaceChildren(
        h("p", {}, h("strong", {}, money(m.spending)), " ", h("span", { class: "subtle" }, "spent"), " · ",
          h("strong", {}, money(m.income)), " ", h("span", { class: "subtle" }, "came in"), " · ",
          h("span", { class: m.income - m.spending >= 0 ? "spend-up" : "spend-down" }, money(m.income - m.spending)), " ", h("span", { class: "subtle" }, "left over")),
        ...cats.map(([c, v]) => {
          const b = r.budgets?.[c];
          return h("div", { class: "spend-bar-row" },
            h("span", { class: "spend-cat" }, c),
            h("span", { class: "spend-bar" }, h("span", { class: "spend-fill" + (b && v > b ? " over" : ""), style: `width:${Math.max(1, (v / top) * 100)}%` }),
              b ? h("span", { class: "spend-budget", style: `left:${(b / top) * 100}%`, title: `Budget ${money(b)}` }) : null),
            h("span", { class: "spend-amt" }, money(v), b ? h("span", { class: "subtle" }, ` / ${money(b)}`) : null));
        }));
    };
    sel.addEventListener("change", drawMonth);
    drawMonth();
    const needs = r.needs_you || r.unsorted;
    return [
      needs ? h("p", { class: "notice" }, h("span", {}, `${r.needs_you} transactions need you, ${r.unsorted} aren't sorted yet.`), " ",
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => { view.filter = { month: "", cat: r.needs_you ? "?" : NO_CAT, q: "" }; view.tab = "txns"; drawTabs(); drawPane(); } }, "Sort them")) : null,
      h("div", { class: "row" }, h("p", { class: "section-label" }, "By category"), sel), box,
      h("p", { class: "section-label" }, "Month by month"),
      h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
        h("thead", {}, h("tr", {}, ...["Month", "Came in", "Spent", "Left over"].map((t) => h("th", {}, t)))),
        h("tbody", {}, [...months].reverse().map((m) => h("tr", {}, h("td", {}, monthName(m.month)), h("td", {}, money(m.income)), h("td", {}, money(m.spending)),
          h("td", { class: m.income - m.spending >= 0 ? "spend-up" : "spend-down" }, money(m.income - m.spending)))))))];
  };

  // ------------------------------------------------ forecast
  const forecastPane = () => {
    const r = view.report;
    if (!r.months.length) return h("p", { class: "subtle" }, "Import a few months of transactions first: the forecast builds on them.");
    const out = [h("p", { class: "subtle" }, "Bills that come on a schedule, plus each category's typical spending: the average of your last six months, blended with the same month last year when there is one (holidays, yearly insurance). Your budgets are beside them."),
      r.through ? h("p", { class: "subtle" }, h("span", {}, "Your transactions go up to"), " ", h("span", {}, r.through), ".") : null];
    for (const fm of r.forecast) {
      out.push(h("p", { class: "section-label" }, monthName(fm.month)),
        h("p", {}, h("strong", {}, money(fm.spending)), " ", h("span", { class: "subtle" }, "expected to be spent"), " · ", h("strong", {}, money(fm.income)), " ", h("span", { class: "subtle" }, "to come in"),
          fm.budget ? h("span", {}, " · ", h("span", { class: "subtle" }, "budget"), " ", h("strong", {}, money(fm.budget))) : null),
        h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
          h("thead", {}, h("tr", {}, ...["Category", "Bills", "Typical", "Last year", "Forecast", "Budget", ""].map((t) => h("th", {}, t)))),
          h("tbody", {}, fm.categories.map((p) => {
            const over = p.budget != null && p.total > p.budget;
            return h("tr", {}, h("td", {}, p.category), h("td", {}, p.recurring ? money(p.recurring) : "–"), h("td", {}, money(p.typical)),
              h("td", {}, p.last_year != null ? money(p.last_year) : "–"), h("td", {}, h("strong", {}, money(p.total))),
              h("td", {}, p.budget != null ? money(p.budget) : "–"),
              h("td", { class: over ? "spend-down" : "spend-up" }, p.budget == null ? "" : over ? `${money(p.total - p.budget)} over` : `${money(p.budget - p.total)} under`));
          })))));
    }
    out.push(h("p", { class: "section-label" }, "Recurring"),
      r.recurring.length ? h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
        h("thead", {}, h("tr", {}, ...["What", "Every", "Amount", "Category", "Next"].map((t) => h("th", {}, t)))),
        h("tbody", {}, r.recurring.map((x) => h("tr", {}, h("td", { translate: "no" }, x.desc), h("td", {}, { week: "Week", month: "Month", year: "Year" }[x.every]),
          h("td", { class: x.amount < 0 ? "" : "spend-up" }, money(x.amount)), h("td", {}, x.category || "–"), h("td", {}, x.next)))))) :
        h("p", { class: "subtle" }, "None found yet: a bill needs to show up three months in a row (or two years running) to count."));
    return out;
  };

  // ------------------------------------------------ transactions
  const txnsPane = () => {
    const { settings, txns } = view.data;
    const f = view.filter;
    const months = [...new Set(txns.map((t) => t.date.slice(0, 7)))].sort().reverse();
    const monthSel = h("select", { "aria-label": "Month" }, h("option", { value: "" }, "All months"), months.map((m) => h("option", { value: m, selected: m === f.month }, monthName(m))));
    const catSel = h("select", { "aria-label": "Category" }, h("option", { value: "*" }, "All categories"), h("option", { value: "?", selected: f.cat === "?" }, "Needs you"),
      h("option", { value: NO_CAT, selected: f.cat === NO_CAT }, "Not sorted"), az(settings.categories).map((c) => h("option", { value: c, selected: c === f.cat }, c)));
    catSel.value = f.cat;
    const q = h("input", { type: "search", placeholder: "Search", value: f.q, "aria-label": "Search" });
    const list = h("div", { class: "table-wrap" });
    const picked = new Set();
    const bulkCat = h("select", { "aria-label": "Set category" }, h("option", { value: "" }, "Category…"), az(settings.categories).map((c) => h("option", { value: c }, c)));
    const remember = h("input", { type: "checkbox", checked: true });
    const shown = () => txns.filter((t) => (!f.month || t.date.startsWith(f.month)) &&
      (f.cat === "*" || (f.cat === "?" ? t.unsure : t.category === f.cat || (f.cat === NO_CAT && !t.category))) &&
      (!f.q || (t.desc + " " + (t.account || "") + " " + (t.note || "")).toLowerCase().includes(f.q.toLowerCase()))).reverse();
    const setCat = async (ids, cat, rem) => {
      try { await rpc("spendSetCategory", { ids, category: cat, remember: rem }); await refresh(); } catch (err) { handle(err); }
    };
    const draw = () => {
      const rows = shown();
      const total = rows.reduce((a, t) => a + t.amount, 0);
      list.replaceChildren(h("p", { class: "subtle" }, `${rows.length} transactions · ${money(total)}` + (rows.length > 500 ? " · showing the newest 500" : "")),
        h("table", { class: "report-table spend-txns" },
          h("thead", {}, h("tr", {}, h("th", {}, ""), ...["Date", "Description", "Account", "Amount", "Category"].map((t) => h("th", {}, t)))),
          h("tbody", {}, rows.slice(0, 500).map((t) => {
            const box = h("input", { type: "checkbox", "aria-label": "Select", checked: picked.has(t.id), onchange: (e) => e.target.checked ? picked.add(t.id) : picked.delete(t.id) });
            const sel = h("select", { "aria-label": "Category", class: t.unsure ? "unsure" : "" }, h("option", { value: "" }, "–"),
              az(settings.categories).map((c) => h("option", { value: c, selected: c === t.category }, c)));
            sel.addEventListener("change", () => setCat([t.id], sel.value, remember.checked));
            return h("tr", { class: t.unsure ? "unsure" : "" }, h("td", {}, box), h("td", {}, t.date), h("td", { translate: "no" }, t.desc, t.note ? h("div", { class: "subtle" }, t.note) : null),
              h("td", { class: "subtle", translate: "no" }, t.account || ""), h("td", { class: t.amount > 0 ? "spend-up" : "" }, money(t.amount)),
              h("td", {}, sel, t.unsure ? h("button", { type: "button", class: "btn btn-quiet btn-sm", title: "The suggestion is right", onclick: () => setCat([t.id], t.category, remember.checked) }, "✓") : null,
                h("div", { class: "subtle" }, { rule: "by a rule", model: t.unsure ? "suggested: check it" : "by the bot", you: "by you" }[t.how] || "")));
          }))));
    };
    for (const [el, key] of [[monthSel, "month"], [catSel, "cat"], [q, "q"]]) {
      el.addEventListener(el === q ? "input" : "change", () => { f[key] = el.value; draw(); });
    }
    // Adding one by hand.
    const nd = h("input", { type: "date", "aria-label": "Date", value: new Date().toISOString().slice(0, 10) });
    const ndesc = h("input", { placeholder: "Description", "aria-label": "Description", maxlength: 200 });
    const namt = h("input", { placeholder: "-12.50", "aria-label": "Amount (minus for money out)", inputmode: "decimal" });
    const ncat = h("select", { "aria-label": "Category" }, h("option", { value: "" }, "Category…"), az(settings.categories).map((c) => h("option", { value: c }, c)));
    const exportCsv = () => {
      const qv = (v) => `"${String(v ?? "").replaceAll('"', '""')}"`.replace(/^"([=+\-@])/, "\"'$1");
      const lines = [["date", "description", "amount", "category", "account", "sorted_by", "note"].join(",")];
      for (const t of shown()) lines.push([t.date, t.desc, (t.amount / 100).toFixed(2), t.category, t.account, t.how, t.note].map(qv).join(","));
      const a = h("a", { href: URL.createObjectURL(new Blob([lines.join("\r\n") + "\r\n"], { type: "text/csv" })), download: "spending.csv" });
      document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(a.href), 5000);
    };
    draw();
    return [
      h("div", { class: "row spend-filters" }, monthSel, catSel, q, h("span", { class: "spacer" }),
        h("button", { type: "button", class: "btn btn-quiet", onclick: exportCsv }, "Download as CSV"),
        settings.bot ? h("button", { type: "button", class: "btn btn-quiet", onclick: async () => {
          try { await rpc("spendSort"); toast("Sorting in the background…"); await reload(); pollBusy(); } catch (err) { handle(err); }
        } }, "Sort with the bot") : null),
      h("div", { class: "row spend-filters" }, h("span", { class: "subtle" }, "Selected:"), bulkCat,
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => picked.size && bulkCat.value && setCat([...picked], bulkCat.value, remember.checked) }, "Set"),
        h("label", { class: "pick-check" }, remember, h("span", {}, "Remember for the same merchant")),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
          if (!picked.size || !confirmInline(e.currentTarget, `Delete ${picked.size}?`)) return;
          try { await rpc("spendDeleteTxns", { ids: [...picked] }); await refresh(); } catch (err) { handle(err); }
        } }, "Delete")),
      list,
      h("p", { class: "section-label" }, "Add one by hand"),
      h("div", { class: "row spend-filters" }, nd, ndesc, namt, ncat, h("button", { type: "button", class: "btn btn-quiet", onclick: async () => {
        const amt = parseMoney(namt.value);
        if (!Number.isFinite(amt) || !amt) { toast("Enter an amount: minus for money out.", true); return; }
        try { await rpc("spendAddTxn", { date: nd.value, desc: ndesc.value, amount: amt, category: ncat.value }); await refresh(); } catch (err) { handle(err); }
      } }, "Add"))];
  };

  // ------------------------------------------------ import
  let preview = null;
  const importPane = () => {
    const { settings } = view.data;
    const file = h("input", { type: "file", accept: ACCEPT, "aria-label": "File" });
    const kind = h("select", { "aria-label": "Kind of file" }, h("option", { value: "auto" }, "Statement or export"), h("option", { value: "receipt" }, "Receipt or invoice"), h("option", { value: "budget" }, "Budget"));
    const account = h("input", { placeholder: "e.g. Checking, Visa", "aria-label": "Account", maxlength: 60, list: "spend-accounts" });
    const accounts = h("datalist", { id: "spend-accounts" }, az([...new Set(view.data.txns.map((t) => t.account).filter(Boolean))]).map((a) => h("option", { value: a })));
    const flip = h("input", { type: "checkbox" });
    const status = h("p", { class: "subtle", role: "status" });
    const pv = h("div", { class: "stack" });
    const read = h("button", { type: "button", class: "btn btn-primary" }, "Read it");
    read.addEventListener("click", async () => {
      if (!file.files[0]) { toast("Choose a file.", true); return; }
      const form = new FormData();
      form.append("file", file.files[0], file.files[0].name);
      form.append("kind", kind.value); form.append("account", account.value); form.append("flip", flip.checked ? "1" : "");
      read.disabled = true; status.textContent = "Reading…";
      try {
        const r = await fetch("/ui/spend/read", { method: "POST", headers: { "X-Lounge": "1" }, body: form });
        const d = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(d.error || `error ${r.status}`);
        preview = d.preview; status.textContent = ""; drawPreview();
      } catch (err) { status.textContent = err.message; if (LOCKED.test(err.message)) show(); }
      read.disabled = false;
    });
    const drawPreview = () => {
      if (!preview) { pv.replaceChildren(); return; }
      const p = preview;
      const els = [h("p", { class: "section-label" }, p.name)];
      for (const n of p.notes || []) els.push(h("p", { class: "notice" }, n));
      if (p.kind === "budget") {
        els.push(h("table", { class: "report-table" }, h("tbody", {}, Object.entries(p.budgets).map(([c, v]) => h("tr", {}, h("td", {}, c), h("td", {}, money(v)))))),
          h("button", { type: "button", class: "btn btn-primary", onclick: async () => {
            try { await rpc("spendAddFile", { id: p.id }); preview = null; toast("Budget saved."); await refresh(); } catch (err) { handle(err); }
          } }, "Use this budget"));
        pv.replaceChildren(...els);
        return;
      }
      if (p.kind === "table") {
        const col = (label, key) => {
          const s = h("select", { "aria-label": label }, h("option", { value: -1 }, "–"), p.header.map((x, i) => h("option", { value: i, selected: p.mapping[key] === i }, x || `Column ${i + 1}`)));
          s.dataset.key = key;
          return h("label", {}, label, s);
        };
        const order = h("select", { "aria-label": "Dates" }, h("option", { value: "mdy", selected: p.mapping.order === "mdy" }, "Month first (03/25)"), h("option", { value: "dmy", selected: p.mapping.order === "dmy" }, "Day first (25/03)"));
        const flipT = h("input", { type: "checkbox", checked: p.mapping.flip });
        const grid = h("div", { class: "grid-3 align-start" }, col("Date", "date"), col("Description", "desc"), col("Amount", "amount"), col("Money out", "debit"), col("Money in", "credit"), h("label", {}, "Dates", order));
        const apply = h("button", { type: "button", class: "btn btn-quiet" }, "Read it again");
        apply.addEventListener("click", async () => {
          const m = { ...p.mapping, order: order.value, flip: flipT.checked };
          for (const s of grid.querySelectorAll("select[data-key]")) m[s.dataset.key] = Number(s.value);
          try { preview = (await rpc("spendRemap", { id: p.id, mapping: m, flip: flipT.checked })).preview; drawPreview(); } catch (err) { handle(err); }
        });
        els.push(h("p", { class: "subtle" }, "Check which columns hold what."), grid,
          h("label", { class: "pick-check" }, flipT, h("span", {}, "Amounts are the other way round (purchases shown as positive)")), h("div", { class: "row" }, apply));
      } else {
        const flipS = h("input", { type: "checkbox", checked: p.mapping.flip });
        flipS.addEventListener("change", async () => {
          try { preview = (await rpc("spendRemap", { id: p.id, mapping: { ...p.mapping, order: p.mapping.order || "mdy" }, flip: flipS.checked })).preview; drawPreview(); } catch (err) { handle(err); }
        });
        els.push(h("label", { class: "pick-check" }, flipS, h("span", {}, "Purchases are shown as positive (most card statements): turn them into money out")));
      }
      const fresh = p.total - p.duplicates;
      els.push(h("p", {}, `${p.total} transactions found`, p.duplicates ? ` · ${p.duplicates} already here (left out)` : "", p.bad ? ` · ${p.bad} rows couldn't be read` : ""),
        h("div", { class: "table-wrap" }, h("table", { class: "report-table" },
          h("thead", {}, h("tr", {}, ...["Date", "Description", "Amount", ""].map((t) => h("th", {}, t)))),
          h("tbody", {}, p.txns.slice(0, 50).map((t) => h("tr", { class: t.note === "duplicate" ? "dup" : "" }, h("td", {}, t.date), h("td", { translate: "no" }, t.desc),
            h("td", { class: t.amount > 0 ? "spend-up" : "" }, money(t.amount)), h("td", { class: "subtle" }, t.note === "duplicate" ? "Already here" : "")))))),
        p.total > 50 ? h("p", { class: "subtle" }, `And ${p.total - 50} more.`) : null,
        h("div", { class: "row" }, h("button", { type: "button", class: "btn btn-primary", disabled: !fresh, onclick: async () => {
          try {
            const r = await rpc("spendAddFile", { id: p.id });
            preview = null; toast(`Added ${r.added}.`); await refresh();
            if (r.status?.busy) pollBusy();
          } catch (err) { handle(err); }
        } }, `Add ${fresh}`), h("button", { type: "button", class: "btn btn-quiet", onclick: () => { preview = null; drawPreview(); } }, "Cancel")));
      pv.replaceChildren(...els.filter(Boolean));
    };
    drawPreview();
    const imports = [...(settings.imports || [])].reverse();
    return [
      h("p", { class: "subtle" }, "CSV or Excel exports and OFX/QFX downloads from your bank or card work best. Statement PDFs and receipts (PDFs or photos) are read on this server, or by readers on its own network. The file isn't kept: only the transactions, after you check them. Transactions already here are left out."),
      h("div", { class: "grid-2 align-start" }, h("label", {}, "File", file), h("label", {}, "What it is", kind), h("label", {}, "Account (optional)", account, accounts),
        h("label", { class: "pick-check" }, flip, h("span", {}, "A card statement: purchases shown as positive"))),
      h("div", { class: "row" }, read), status, pv,
      h("p", { class: "section-label" }, "Imported"),
      imports.length ? h("div", { class: "stack-tight" }, imports.map((im) => h("div", { class: "lib-row" },
        h("span", {}, h("span", { translate: "no" }, im.name), h("span", { class: "subtle" }, ` · ${new Date(im.at).toLocaleDateString()} · ${im.count} transactions` + (im.account ? ` · ${im.account}` : ""))),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
          if (!confirmInline(e.currentTarget, "Remove its transactions?")) return;
          try { await rpc("spendDeleteTxns", { import: im.id }); await refresh(); } catch (err) { handle(err); }
        } }, "Undo")))) : h("p", { class: "subtle" }, "Nothing imported yet.")];
  };

  // ------------------------------------------------ settings
  const settingsPane = () => {
    const s = view.data.settings;
    const cur = h("input", { value: s.currency, maxlength: 3, "aria-label": "Currency", class: "page-num" });
    const bot = h("select", { "aria-label": "Bot" }, h("option", { value: "" }, "None: rules only, and you"),
      az([...state.bots.keys()]).map((b) => h("option", { value: b, selected: b === s.bot }, b)));
    const cats = h("textarea", { rows: 8, "aria-label": "Categories" }, s.categories.join("\n"));
    const budgetBox = h("div", { class: "grid-3 align-start" });
    const drawBudgets = () => budgetBox.replaceChildren(...cats.value.split("\n").map((c) => c.trim()).filter(Boolean).map((c) =>
      h("label", {}, c, h("input", { inputmode: "decimal", "data-cat": c, value: s.budgets?.[c] ? (s.budgets[c] / 100).toFixed(2) : "", placeholder: "No budget" }))));
    cats.addEventListener("change", drawBudgets);
    drawBudgets();
    const rulesBox = h("div", { class: "stack-tight" });
    const ruleRow = (r) => {
      const m = h("input", { value: r.match, placeholder: "Words in the description", "aria-label": "Match", maxlength: 100 });
      const c = h("select", { "aria-label": "Category" }, az(s.categories).map((x) => h("option", { value: x, selected: x === r.category }, x)));
      const sign = h("select", { "aria-label": "Which way" }, h("option", { value: "" }, "In or out"), h("option", { value: "out", selected: r.sign === "out" }, "Money out"), h("option", { value: "in", selected: r.sign === "in" }, "Money in"));
      const el = h("div", { class: "row spend-rule" }, m, h("span", { class: "subtle" }, "→"), c, sign,
        h("button", { type: "button", class: "btn btn-quiet btn-sm", "aria-label": "Remove", onclick: () => el.remove() }, "×"));
      el.value = () => ({ match: m.value, category: c.value, sign: sign.value });
      return el;
    };
    rulesBox.append(...(s.rules || []).map(ruleRow));
    const save = h("button", { type: "button", class: "btn btn-primary" }, "Save");
    save.addEventListener("click", async () => {
      const budgets = {};
      for (const i of budgetBox.querySelectorAll("input[data-cat]")) {
        if (i.value.trim()) { const v = parseMoney(i.value); if (Number.isFinite(v)) budgets[i.dataset.cat] = Math.abs(v); }
      }
      try {
        await rpc("spendSaveSettings", { categories: cats.value.split("\n"), rules: [...rulesBox.children].map((el) => el.value()), budgets, currency: cur.value, bot: bot.value });
        toast("Saved."); await refresh();
      } catch (err) { handle(err); }
    });
    const oldP = h("input", { type: "password", autocomplete: "current-password", "aria-label": "Current passphrase" });
    const newP = h("input", { type: "password", autocomplete: "new-password", "aria-label": "New passphrase" });
    const del = h("input", { "aria-label": "Type DELETE" });
    return [
      h("div", { class: "grid-2 align-start" }, h("label", {}, "Currency (USD, EUR…)", cur),
        h("label", {}, "Bot that suggests categories", bot, h("span", { class: "subtle" }, "Only bots whose model is on your own network can be used. Ones it isn't sure about wait for you under Needs you."))),
      h("p", { class: "section-label" }, "Categories"), h("p", { class: "subtle" }, "One per line. Income and Transfers aren't counted as spending."), cats,
      h("p", { class: "section-label" }, "Monthly budget"), budgetBox,
      h("p", { class: "section-label" }, "Rules"), h("p", { class: "subtle" }, "Tried in order: the first that matches a transaction's description sorts it. Sorting a transaction by hand with Remember adds one."),
      rulesBox, h("div", { class: "row" }, h("button", { type: "button", class: "btn btn-quiet", onclick: () => rulesBox.append(ruleRow({ match: "", category: s.categories[0], sign: "" })) }, "Add a rule")),
      h("div", { class: "row" }, save),
      h("p", { class: "section-label" }, "Passphrase"),
      h("div", { class: "grid-2 align-start" }, h("label", {}, "Current passphrase", oldP), h("label", {}, "New passphrase", newP)),
      h("div", { class: "row" }, h("button", { type: "button", class: "btn btn-quiet", onclick: async () => {
        try { await rpc("spendChangePassphrase", { passphrase: oldP.value, new: newP.value }); oldP.value = newP.value = ""; toast("Passphrase changed."); } catch (err) { fail(err); }
      } }, "Change passphrase")),
      h("p", { class: "section-label" }, "Delete everything"),
      h("p", { class: "subtle" }, "Deletes all your transactions, rules, budgets and the passphrase. It can't be undone. Type DELETE to confirm."),
      h("div", { class: "row" }, del, h("button", { type: "button", class: "btn btn-danger-quiet", onclick: async () => {
        try { await rpc("spendDelete", { confirm: del.value.trim() }); toast("Your spending was deleted."); show(); } catch (err) { fail(err); }
      } }, "Delete everything"))];
  };

  await show();
}
