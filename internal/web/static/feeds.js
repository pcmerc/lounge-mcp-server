// Lounge — feeds and watched pages for a room (web/watchers.go), and
// keyword alerts for yourself.

import { az,
  h, profileOf, rpc, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog, editorDialog
} from "./dialogs.js";

// Whole phrases, so each can be translated (i18n.js).
const EVERY = { 15: "Every 15 minutes", 30: "Every 30 minutes", 60: "Every hour", 180: "Every 3 hours", 360: "Every 6 hours", 720: "Every 12 hours", 1440: "Every day" };
const everyText = (m) => EVERY[m] || `Every ${m} minutes`;
const when = (t) => t && !t.startsWith("0001") ? new Date(t).toLocaleString() : "not yet";

export async function showFeeds() {
  const c = state.current;
  if (!c) return;
  const r = await rpc("watches", { conversation_id: c.id });
  const row = (w) => {
    const del = action("Delete", async () => {
      if (!confirmInline(del, "Delete it? Click again")) return;
      await rpc("deleteWatch", { id: w.id });
      showFeeds();
    }, "btn btn-quiet btn-sm danger");
    const what = w.kind === "feed" ? "Feed" : w.mode === "words" ? `Page, for: ${w.words.join(", ")}` : "Page, any change";
    const sep = () => " · ";
    return h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" },
      h("strong", {}, h("span", { translate: "no" }, w.title || w.url), " ", h("span", { class: "subtle" }, sep(), h("span", {}, what))),
      h("small", { class: w.last_error ? "form-error" : "subtle" }, w.paused ? [h("span", {}, "Paused"), sep()] : null,
        w.last_error ? h("span", { translate: "no" }, w.last_error)
          : [h("span", {}, everyText(w.every)), sep(), h("span", {}, `posted by ${profileOf("bot", w.bot).name}`), sep(),
            h("span", {}, `checked ${when(w.last_check)}`), sep(), h("span", {}, `${w.posts || 0} posts`)])),
      r.can_edit ? h("span", { class: "row" },
        action("Check now", async () => {
          const res = await rpc("checkWatchNow", { id: w.id });
          toast(res.error ? res.error : "Checked.", !!res.error);
          showFeeds();
        }, "btn btn-quiet btn-sm"),
        h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => editWatch(w, r.every) }, "Edit"), del) : null);
  };
  dialog({
    title: "Feeds and watched pages",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "A bot in this room posts new items from news feeds (RSS or Atom), and changes on web pages, as they happen."),
      r.on ? null : h("p", { class: "notice warn" }, "Feeds are switched off on this server."),
      ...(r.watches.length ? r.watches.map(row) : [h("p", { class: "subtle" }, "Nothing followed here yet.")])),
    actions: r.can_edit && r.on ? [h("span", { class: "spacer" }),
      h("button", { type: "button", class: "btn btn-quiet", onclick: () => editWatch({ kind: "page" }, r.every) }, "Watch a page"),
      h("button", { type: "button", class: "btn btn-primary", onclick: () => editWatch({ kind: "feed" }, r.every) }, "Add a feed")] : [],
  });
}

function editWatch(w, every) {
  const c = state.current;
  const isNew = !w.id;
  const bots = c.participants.filter((p) => p.kind === "bot");
  const url = h("input", { type: "url", value: w.url || "", placeholder: w.kind === "feed" ? "https://example.com/feed.xml" : "https://example.com/status", required: true, spellcheck: "false" });
  const title = h("input", { value: w.title || "", maxlength: "120", placeholder: "Its own title" });
  const bot = h("select", { "aria-label": "Posted by" }, az(bots, (b) => profileOf("bot", b.id).name).map((b) => h("option", { value: b.id, selected: b.id === w.bot }, profileOf("bot", b.id).name)));
  const often = h("select", { "aria-label": "Check every" }, every.map((m) => h("option", { value: m, selected: m === (w.every || 60) }, everyText(m))));
  const summarize = h("input", { type: "checkbox", checked: !!w.summarize });
  const mode = h("select", { "aria-label": "Post when" }, h("option", { value: "change", selected: w.mode !== "words" }, "The page changes"), h("option", { value: "words", selected: w.mode === "words" }, "It mentions words"));
  const words = h("input", { value: (w.words || []).join(", "), placeholder: "outage, recall, new release" });
  const wordsRow = h("label", { hidden: w.mode !== "words" }, "Words or phrases (commas between)", words);
  mode.onchange = () => { wordsRow.hidden = mode.value !== "words"; };
  const paused = h("input", { type: "checkbox", checked: !!w.paused });
  const els = [h("label", {}, w.kind === "feed" ? "Feed address" : "Page address", url), h("label", {}, "Name", title),
    h("div", { class: "grid-2" }, h("label", {}, "Posted by", bot), h("label", {}, "Check", often))];
  if (w.kind === "feed") els.push(h("label", { class: "pick-check" }, summarize, h("span", {}, h("strong", {}, "Summarise each item"), " ", h("span", { class: "subtle" }, "the bot's model writes a short summary (otherwise the feed's own text is posted)"))));
  else els.push(h("label", {}, "Post when", mode), wordsRow);
  if (!isNew) els.push(h("label", { class: "pick-check" }, paused, h("span", {}, h("strong", {}, "Paused"))));
  if (!bots.length) els.unshift(h("p", { class: "notice warn" }, "Add a bot to this room first: it posts the news."));
  const ed = editorDialog({
    title: isNew ? (w.kind === "feed" ? "Add a feed" : "Watch a page") : "Edit " + (w.title || w.url),
    what: "this feed",
    sections: [{ id: "watch", label: w.kind === "feed" ? "Feed" : "Page", hint: "The server checks it (public addresses only, unless an admin allows your network).", els }],
    actions: [h("button", { type: "button", class: "btn btn-quiet", onclick: () => showFeeds() }, "Back"), h("span", { class: "spacer" }), action("Save", async () => {
      await rpc("saveWatch", { watch: { id: w.id, kind: w.kind, conversation_id: c.id, url: url.value.trim(), title: title.value.trim(), bot: bot.value, every: Number(often.value),
        summarize: summarize.checked, mode: w.kind === "page" ? mode.value : "", words: words.value.split(",").map((x) => x.trim()).filter(Boolean), paused: paused.checked } });
      ed.dirty.clean(); closeDialog(true);
      toast(isNew ? "Added. The first check is within a minute." : "Saved");
      showFeeds();
    }, "btn btn-primary")],
  });
}

// alertFields: Your profile → Notifications: words to watch for.
export function alertFields() {
  const box = h("textarea", { rows: "2", placeholder: "launch date, outage, your project's name", "aria-label": "Words to watch for" });
  const status = h("small", { class: "subtle", role: "status" });
  rpc("myAlerts").then((r) => { box.value = r.words.join(", "); }).catch(() => {});
  const save = action("Save words", async () => {
    const r = await rpc("saveAlerts", { words: box.value.split(/[,\n]/).map((x) => x.trim()).filter(Boolean) });
    box.value = r.words.join(", ");
    status.textContent = r.words.length ? "Saved." : "Saved: no words.";
  }, "btn btn-quiet btn-sm");
  return h("div", { class: "stack" }, h("p", { class: "section-label" }, "Words to watch for"),
    h("p", { class: "subtle" }, "Messages with these words, in conversations you're in, show up in Mentions & replies. Up to 20, separated by commas. Never in encrypted chats."),
    box, h("div", { class: "row" }, save, status));
}
