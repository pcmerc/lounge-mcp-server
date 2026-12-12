// Lounge — Admin → People & access → Data controls (web/datacontrols.go):
// retention, legal holds and exports.

import { az,
  h, profileOf, rpc, toast
} from "./app.js";
import {
  action, confirmInline, dialog, sectioned
} from "./dialogs.js";
import { downloadData } from "./chat.js";

const days = (d) => d === 0 ? "For good" : d % 365 === 0 ? `${d / 365} year${d === 365 ? "" : "s"}` : `${d} days`;

export async function showDataControls(open = "") {
  const r = await rpc("adminDataControls");
  const msg = h("select", { "aria-label": "Keep messages for" }, r.message_choices.map((d) => h("option", { value: d, selected: d === r.retention.message_days }, days(d))));
  const act = h("select", { "aria-label": "Keep the activity log for", disabled: !r.activity_log },
    r.activity_choices.map((d) => h("option", { value: d, selected: d === r.retention.activity_days }, d === 0 ? "Until it's rotated out" : days(d))));
  const mem = h("select", { "aria-label": "Keep people's memory for" }, r.message_choices.map((d) => h("option", { value: d, selected: d === (r.retention.memory_days || 0) }, d === 0 ? "Until they delete it" : days(d))));
  const retention = [
    h("label", {}, h("span", {}, "Keep messages for ", h("span", { class: "sub" }, "in every conversation; a room's own auto-delete can be shorter")), msg),
    h("label", {}, h("span", {}, "Keep the activity log for ", h("span", { class: "sub" }, "sign-ins and admin changes")), act),
    h("label", {}, h("span", {}, "Keep people's memory for ", h("span", { class: "sub" }, "notes not changed for this long are deleted; suggestions nobody approved go after 30 days")), mem),
    h("p", { class: "subtle" }, "Older messages are deleted for everyone within the hour, with their pictures and documents, except where a legal hold applies. Backups keep what they had until they're replaced."),
    h("div", {}, action("Save retention", async () => {
      const m = Number(msg.value);
      await rpc("adminSaveRetention", { message_days: m, activity_days: Number(act.value), memory_days: Number(mem.value) });
      toast(m ? `Messages older than ${days(m).toLowerCase()} will be deleted` : "Messages are kept for good");
      await showDataControls("retention");
    }, "btn btn-primary")),
  ];

  // Legal holds
  const holdRow = (x) => {
    const rel = action("Release", async () => {
      if (!confirmInline(rel, "Release it? What only it kept is deleted. Click again")) return;
      await rpc("adminReleaseHold", { id: x.id });
      toast(`Released "${x.name}"`);
      await showDataControls("holds");
    }, "btn btn-quiet btn-sm danger");
    const exp = action("Export", async () => {
      const { url } = await rpc("adminHoldExportLink", { id: x.id });
      const a = h("a", { href: url, download: "" });
      document.body.append(a); a.click(); a.remove();
      toast("The export is starting. A big one can take a minute.");
    }, "btn btn-quiet btn-sm");
    const kept = x.kind === "conversation" ? r.archived[x.target] || 0 : 0;
    return h("div", { class: "mfa-row" }, h("div", { class: "stack-tight" },
      h("strong", {}, x.name, " ", h("span", { class: "subtle" }, `· ${x.kind === "user" ? "person" : "conversation"}: ${x.label || x.target}`)),
      h("small", { class: "subtle" }, `placed ${new Date(x.created).toLocaleDateString()} by ${profileOf("user", x.by).name}${kept ? ` · ${kept} deleted or edited message${kept === 1 ? "" : "s"} kept` : ""}${x.note ? " · " + x.note : ""}`)),
      h("span", { class: "row" }, exp, rel));
  };
  const name = h("input", { maxlength: "120", placeholder: "Smith v. Example", "aria-label": "Matter" });
  const note = h("input", { maxlength: "2000", placeholder: "Optional: why, who asked, a case number", "aria-label": "Note" });
  const kind = h("select", { "aria-label": "Hold" }, h("option", { value: "user" }, "A person (every conversation they're in)"), h("option", { value: "conversation" }, "A conversation"));
  const users = h("select", { "aria-label": "Person" });
  rpc("adminUsers").then(({ users: list }) => users.replaceChildren(...az(list, (u) => u.display_name || u.id).map((u) => h("option", { value: u.id }, `${u.display_name || u.id} (@${u.id})`)))).catch(() => {});
  const find = h("input", { type: "search", placeholder: "Find a conversation by title or who's in it", "aria-label": "Find a conversation" });
  const convs = h("select", { "aria-label": "Conversation", size: "6" });
  let timer;
  const search = () => rpc("adminFindConversations", { query: find.value }).then(({ conversations }) => convs.replaceChildren(...az(conversations, (c) => c.title || "Direct chat").map((c) =>
    h("option", { value: c.id }, `${c.title || "Direct chat"} · ${c.people.slice(0, 4).join(", ")}${c.people.length > 4 ? "…" : ""}`)))).catch(() => {});
  find.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(search, 250); });
  const pickConv = h("div", { class: "stack-tight", hidden: true }, find, convs);
  const pickUser = h("label", {}, "Person", users);
  kind.onchange = () => { pickConv.hidden = kind.value !== "conversation"; pickUser.hidden = kind.value !== "user"; if (!pickConv.hidden && !convs.options.length) search(); };
  const holds = [
    h("p", { class: "subtle" }, "A legal hold keeps everything in a conversation, or everything a person is part of, for as long as it's on: retention and auto-delete skip it, and messages people delete or edit stay in the hold's archive (with their files), so an export has them. People aren't told; they just can't delete the conversation or the account."),
    ...(r.holds.length ? r.holds.map(holdRow) : [h("p", { class: "subtle" }, "No holds.")]),
    h("p", { class: "section-label" }, "Place a hold"),
    h("label", {}, "Matter", name), h("label", {}, "On", kind), pickUser, pickConv, h("label", {}, "Note", note),
    h("div", {}, action("Place the hold", async () => {
      const target = kind.value === "user" ? users.value : convs.value;
      if (!target) throw new Error(kind.value === "user" ? "Choose a person." : "Choose a conversation.");
      await rpc("adminPlaceHold", { name: name.value, note: note.value, kind: kind.value, target });
      toast("Hold placed");
      await showDataControls("holds");
    }, "btn btn-primary")),
  ];

  // Exports
  const who = h("select", { "aria-label": "Person to export" });
  rpc("adminUsers").then(({ users: list }) => who.replaceChildren(...az(list, (u) => u.display_name || u.id).map((u) => h("option", { value: u.id }, `${u.display_name || u.id} (@${u.id})`)))).catch(() => {});
  const exports = [
    h("p", { class: "subtle" }, "Everything the Lounge keeps about a person, as a zip: their profile, every conversation they're in (with pictures and documents), saved messages, bots and scheduled posts. For a request to see or move someone's data. It's in the activity log."),
    h("label", {}, "Person", who),
    h("div", {}, action("Download their data", async () => downloadData(who.value), "btn btn-quiet")),
    h("p", { class: "subtle" }, "To delete someone's data, delete their account under Users (not possible while a hold is on them). Encrypted chats are exported as ciphertext only."),
  ];
  const sect = sectioned([
    { id: "retention", label: "Retention", summary: () => `Messages: ${days(Number(msg.value)).toLowerCase()}`, hint: "How long the Lounge keeps things.", els: retention },
    { id: "holds", label: "Legal holds", summary: () => `${r.holds.length} on`, hint: "", els: holds },
    { id: "exports", label: "Exports", summary: () => "A person's data", hint: "", els: exports },
  ], { remember: "data" });
  if (open) sect.show(open);
  dialog({ title: "Data controls", sheet: true, body: sect.el });
}
