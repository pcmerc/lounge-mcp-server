// Screenshots for the help (docs/help) and the PDF manuals, taken from a
// fresh test server with made-up people (Ann, Bo) and a canned model, so no
// real data can appear in them.
//
//   HELPSHOTS=1 node run.cjs        (from tests/browser)
//
// Help's pictures go to internal/web/static/help/ (public, like Help);
// Admin help's to internal/web/adminhelp-img/ (served only to admins).
// Check every picture by eye before committing: nothing secret should show.

const fs = require("fs");
const os = require("os");
const path = require("path");
const http = require("http");
const { execFileSync } = require("child_process");

const ROOT = path.join(__dirname, "..", "..");
const USER_DIR = path.join(ROOT, "internal/web/static/help");
const ADMIN_DIR = path.join(ROOT, "internal/web/adminhelp-img");

// The canned model: an OpenAI-style server whose answers read like a real
// assistant's, chosen by what it's asked.
function cannedModel() {
  const answer = (sys, user) => {
    if (/running summary/.test(sys)) return "Planning the spring launch, set for Thursday 14 May.\n- Ann leads; Bo owns the QA checklist and the release notes.\n- Agreed: a soft launch to existing customers on Tuesday, then the public post on Thursday.\n- The launch party vote is running (Friday is ahead).\n- Open: who writes the customer email, and whether the pricing page changes go out the same day.";
    if (/plan|launch week/i.test(user)) return "Here's a plan for launch week:\n\n1. **Monday**: final QA pass and sign-off on the release notes.\n2. **Tuesday**: soft launch to existing customers; watch the support queue.\n3. **Wednesday**: fix anything urgent; prepare the announcement.\n4. **Thursday**: public launch, blog post and newsletter.\n5. **Friday**: review the numbers and celebrate.\n\nWant me to turn this into a checklist with owners?";
    if (/^\(/.test(user)) return "Happy to help with anything else for the launch.";
    if (/android|tablet/i.test(user)) return "Good call: the two most common Android tablets cover most of our tablet users. I've added them to the checklist.";
    if (/common ones/i.test(user)) return "Done. The checklist now has both tablets under \"Devices\".";
    if (/release notes too/i.test(user)) return "Draft release notes:\n\n**New**: shared workspaces, faster search.\n**Improved**: the mobile layout.\n**Fixed**: export sometimes skipped attachments.";
    if (/checklist/i.test(user)) return "Sure. QA checklist:\n\n- [ ] Sign-up and sign-in on phone and desktop\n- [ ] Payment with a test card\n- [ ] Emails arrive and links work\n- [ ] The pricing page matches the plan names";
    if (/notes|release/i.test(user)) return "Draft release notes:\n\n**New**: shared workspaces, faster search.\n**Improved**: the mobile layout.\n**Fixed**: export sometimes skipped attachments.";
    const said = user.replace(/^\w+:\s*/, "").replace(/@\w+\s*/g, "").trim();
    return `Noted: ${said.charAt(0).toLowerCase() + said.slice(1)}. I'll keep that in mind, and flag anything that conflicts with it.`;
  };
  return new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        res.writeHead(200, { "Content-Type": "application/json" });
        if (req.url.endsWith("/models")) { res.end(JSON.stringify({ data: [{ id: "assistant-8b" }, { id: "assistant-70b" }] })); return; }
        const b = JSON.parse(body || "{}");
        const msgs = b.messages || [];
        const sys = msgs.filter((m) => m.role === "system").map((m) => String(m.content)).join("\n");
        const user = String([...msgs].reverse().find((m) => m.role === "user")?.content || "");
        const text = answer(sys, typeof user === "string" ? user : JSON.stringify(user));
        res.end(JSON.stringify({ id: "x", object: "chat.completion", model: b.model || "assistant-8b",
          choices: [{ index: 0, message: { role: "assistant", content: text }, finish_reason: "stop" }], usage: { prompt_tokens: 120, completion_tokens: 80 } }));
      });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
}

module.exports = function register({ test, check, openConv, send, adminClick, PASS }) {
  let model = null;
  const ids = {};

  async function save(page, name, admin, el) {
    await page.waitForTimeout(500);
    for (const t of await page.$$(".toast")) await t.evaluate((n) => n.remove()).catch(() => {});
    const tmp = path.join(os.tmpdir(), `helpshot-${name}.png`);
    if (el) await page.locator(el).first().screenshot({ path: tmp });
    else await page.screenshot({ path: tmp });
    const out = path.join(admin ? ADMIN_DIR : USER_DIR, name + ".webp");
    execFileSync("python3", [path.join(ROOT, "tools/help/towebp.py"), tmp, out]);
    fs.rmSync(tmp, { force: true });
  }
  const shot = (page, name, el) => save(page, name, false, el);
  const adminShot = (page, name, el) => save(page, name, true, el);
  const must = async (page, m, p) => { const r = await page.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
  const reauth = async (page) => {
    const pw = await page.$("dialog.confirm-pw[open] input[type=password]");
    if (pw) { await pw.fill(PASS); await page.keyboard.press("Enter"); await page.waitForSelector("dialog.confirm-pw[open]", { state: "detached" }).catch(() => {}); }
  };
  const closeDialog = async (page) => {
    await page.keyboard.press("Escape");
    await page.waitForTimeout(250);
    if (await page.$("#dialog[open]")) { await page.keyboard.press("Escape"); await page.waitForTimeout(250); }
  };
  const waitMsgs = (page, n) => page.waitForFunction((k) => document.querySelectorAll("#messages li.msg").length >= k, n, { timeout: 20000 });

  test("help shots: sample data", async ({ ann, bo }, server) => {
    ann.setDefaultTimeout(10000); bo.setDefaultTimeout(10000);
    for (const d of [USER_DIR, ADMIN_DIR]) for (const f of fs.readdirSync(d)) if (f.endsWith(".webp") && f !== "test-pixel.webp") fs.rmSync(path.join(d, f));
    model = await cannedModel();
    const base = `http://127.0.0.1:${model.address().port}/v1`;
    await must(ann, "adminSaveProvider", { name: "local", kind: "openai", base_url: base, default_model: "assistant-8b" });
    await must(ann, "saveBot", { is_new: true, bot: { name: "sage", display_name: "Sage", backend: "local", model: "assistant-8b", emoji: "🦉", bio: "Helps the team plan, write and check things.", persona: "A calm, practical assistant.", access: { restricted: false } } });
    await must(ann, "saveBot", { is_new: true, bot: { name: "scribe", display_name: "Scribe", backend: "local", model: "assistant-8b", emoji: "📝", bio: "Keeps notes of long discussions.", history_limit: 2, access: { restricted: false } } });
    await must(ann, "adminSaveSettings", { values: { api: true } });
    const room = await must(ann, "createRoom", { title: "Spring launch", topic: "Planning the spring launch: dates, owners, and what's left to do.", visibility: "private", users: [bo.userId], bots: ["sage"] });
    ids.room = room.id;
    await must(ann, "createRoom", { title: "Design reviews", visibility: "public", users: [bo.userId] });
    await must(ann, "createRoom", { title: "General", visibility: "public", users: [bo.userId], bots: ["sage"] });
    const sync = await must(ann, "createRoom", { title: "Weekly sync", visibility: "private", users: [bo.userId], bots: ["scribe"] });
    ids.sync = sync.id;
    await openConv(ann, server, room.id);
    await send(ann, "@sage can you draft a plan for launch week?");
    await waitMsgs(ann, 2);
    const first = await must(bo, "send", { conversation_id: room.id, content: "Looks good. I'll take the QA checklist and the release notes.", reply: false });
    ids.boMsg = first.message.id;
    await must(bo, "send", { conversation_id: room.id, thread: ids.boMsg, content: "Do we test on Android tablets too?", reply: false });
    await must(ann, "send", { conversation_id: room.id, thread: ids.boMsg, content: "Yes, the two most common ones. I'll add them to the list.", reply: false });
    await must(ann, "pinMessage", { conversation_id: room.id, message_id: ids.boMsg, on: true });
    const poll = await must(ann, "createPoll", { conversation_id: room.id, question: "Which day for the launch party?", options: ["Thursday", "Friday", "Next Monday"] });
    const pm = poll.message;
    const opt = (t) => (pm.data?.poll?.options || []).find((o) => o.text === t)?.id;
    await must(bo, "votePoll", { conversation_id: room.id, message_id: pm.id, options: [opt("Friday")] });
    await must(ann, "votePoll", { conversation_id: room.id, message_id: pm.id, options: [opt("Friday")] });
    await send(ann, "@sage could you draft the release notes too?");
    await waitMsgs(ann, 6);
    // A long conversation for the summary.
    await openConv(ann, server, sync.id);
    const lines = ["@scribe let's sync on the launch", "@scribe soft launch Tuesday, public Thursday", "@scribe Bo owns QA and the release notes", "@scribe the pricing page is still open"];
    for (const [i, l] of lines.entries()) { await send(ann, l); await waitMsgs(ann, 2 * (i + 1)); }
    await ann.waitForSelector("#btn-summary:not([hidden])", { timeout: 20000 });
  });

  test("help shots: chatting", async ({ ann }, server) => {
    await openConv(ann, server, ids.room);
    await ann.waitForSelector("#sidebar :text('Weekly sync'), nav :text('Weekly sync')", { timeout: 10000 }).catch(() => {});
    await ann.waitForTimeout(1500);
    await shot(ann, "start-home");
    await shot(ann, "polls-message", "#messages li.msg:has(.poll)");
    await ann.click("#btn-plus");
    await ann.waitForTimeout(300);
    await shot(ann, "messages-compose");
    await ann.keyboard.press("Escape");
    await ann.click("#btn-members");
    await ann.waitForTimeout(400);
    await shot(ann, "rooms-members");
    await ann.click("#btn-close-members").catch(() => {});
    await ann.click("#btn-new-room");
    await ann.waitForSelector("#dialog[open]");
    await ann.fill("#dialog input >> nth=0", "Customer feedback");
    await ann.fill("#dialog textarea >> nth=0", "Collecting and answering what customers tell us after the launch.").catch(() => {});
    await shot(ann, "rooms-create", "#dialog");
    await closeDialog(ann);
    await ann.click("#btn-search");
    await ann.waitForSelector("#dialog[open]");
    await ann.fill("#dialog input[type=search] >> nth=0", "checklist");
    await ann.click('#dialog button:has-text("Filters")').catch(() => {});
    await ann.keyboard.press("Enter");
    await ann.waitForTimeout(700);
    await shot(ann, "search-window", "#dialog");
    await closeDialog(ann);
    await ann.click("#messages li.msg .thread-count, #messages li.msg button:has-text('replies')").catch(() => {});
    await ann.waitForTimeout(700);
    await shot(ann, "threads-open");
    await ann.keyboard.press("Escape");
    await openConv(ann, server, ids.sync);
    await ann.click("#btn-summary");
    await ann.waitForSelector("dialog.conv-summaries .summary-text");
    await shot(ann, "summaries-window", "dialog.conv-summaries");
    await ann.keyboard.press("Escape");
  });

  test("help shots: sharing and schedules", async ({ ann }, server) => {
    await openConv(ann, server, ids.room);
    const pdf = path.join(os.tmpdir(), "Launch plan.txt");
    fs.writeFileSync(pdf, "Launch plan\n\nSoft launch Tuesday. Public launch Thursday.\n");
    const input = await ann.$("input[type=file]:not([webkitdirectory])");
    if (input) { await input.setInputFiles(pdf); await ann.waitForTimeout(800); await ann.fill("#input", "@sage what are the dates in this plan?"); await shot(ann, "sharing-upload"); }
    await ann.click('button:has-text("Remove all")').catch(() => {});
    await ann.fill("#input", "");
    await ann.click("#btn-schedule");
    await ann.waitForSelector("#dialog[open]");
    await ann.click('#dialog button:has-text("Add a scheduled post")');
    await ann.waitForTimeout(400);
    await ann.fill("#dialog textarea >> nth=0", "Every weekday morning, list what people said they'd do yesterday and ask for updates.").catch(() => {});
    await shot(ann, "schedules-edit", "#dialog");
    await closeDialog(ann);
    await ann.click("#btn-members");
    await ann.click("#btn-feeds");
    await ann.waitForSelector("#dialog[open]");
    await shot(ann, "feeds-room", "#dialog");
    await closeDialog(ann);
    await ann.click("#btn-close-members").catch(() => {});
  });

  test("help shots: bots", async ({ ann }, server) => {
    await ann.click("#btn-bots");
    await ann.waitForSelector("#dialog[open]");
    await ann.waitForTimeout(400);
    await shot(ann, "bots-directory", "#dialog");
    await ann.click('#dialog button:has-text("Create a bot")');
    await ann.waitForTimeout(500);
    await ann.fill("#dialog textarea >> nth=0", "A patient tutor who explains maths to teenagers step by step.").catch(() => {});
    await shot(ann, "makebot-editor", "#dialog");
    await closeDialog(ann);
    await ann.keyboard.press("Escape").catch(() => {});
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await ann.click("#btn-skills");
    await ann.waitForSelector("#dialog[open]");
    await shot(ann, "skills-list", "#dialog");
    await closeDialog(ann);
    await ann.click("#btn-mydocs");
    await ann.waitForSelector("#dialog[open], dialog[open]");
    const up = await ann.$("dialog[open] input[type=file]");
    if (up) {
      const f = path.join(os.tmpdir(), "Travel policy 2026.txt");
      fs.writeFileSync(f, "Travel policy\n\nBook economy for flights under six hours. Submit receipts within 30 days.\n");
      await up.setInputFiles(f);
      await ann.waitForTimeout(1500);
    }
    await shot(ann, "mydocs-window", "dialog[open]");
    await closeDialog(ann);
    await ann.click("#btn-doclab");
    await ann.waitForSelector("dialog[open]");
    await shot(ann, "doclab-compare", "dialog[open]");
    await closeDialog(ann);
  });

  test("help shots: profile", async ({ ann }, server) => {
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    const openSection = async (label) => {
      await ann.click("#dialog .sect-tab:has-text('" + label + "')");
      await ann.waitForTimeout(400);
    };
    await ann.click(".me-btn, #btn-me, .side-me").catch(async () => { await ann.click("text=Ann"); });
    await ann.waitForSelector("#dialog[open]");
    await shot(ann, "profile-window", "#dialog");
    await openSection("Sign-in & security"); await shot(ann, "security-section", "#dialog");
    await openSection("Notifications"); await shot(ann, "notifications-settings", "#dialog");
    await openSection("Memory").catch(() => {});
    await ann.fill("#dialog textarea >> nth=0", "I prefer short answers with bullet points.").catch(() => {});
    await shot(ann, "memory-notes", "#dialog");
    await openSection("API access");
    await ann.click('#dialog button:has-text("New token")').catch(() => {});
    await ann.waitForTimeout(400);
    await ann.fill("#dialog input >> nth=0", "Hermes on my laptop").catch(() => {});
    await shot(ann, "api-token", "#dialog");
    await closeDialog(ann);
  });

  test("help shots: admin", async ({ ann }, server) => {
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await ann.evaluate(() => { for (const d of document.querySelectorAll("#admin-section .side-group")) d.open = true; });
    await ann.waitForTimeout(300);
    await adminShot(ann, "admin-sidebar", "#admin-section");
    const screens = [
      ["#btn-dashboard", "admin-dashboard"], ["#btn-settings", "admin-settings"], ["#btn-users", "admin-users"],
      ["#btn-email", "admin-email"], ["#btn-activity", "admin-activity"], ["#btn-sso-admin", "admin-sso"],
      ["#btn-providers", "admin-providers"], ["#btn-websearch", "admin-web"], ["#btn-published", "admin-links"],
      ["#btn-codeadmin", "admin-code"], ["#btn-consoleadmin", "admin-console"], ["#btn-data", "admin-data"],
      ["#btn-backups", "admin-backups"], ["#btn-evals", "admin-evals"], ["#btn-connectors", "admin-connectors"],
      ["#btn-docreaders", "admin-docreaders"], ["#btn-apiaccess", "admin-api"]
    ];
    for (const [btn, name] of screens) {
      await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
      await adminClick(ann, btn);
      await reauth(ann);
      await ann.waitForSelector("#dialog[open]", { timeout: 10000 });
      await ann.waitForTimeout(700);
      await adminShot(ann, name, "#dialog");
      await closeDialog(ann);
    }
    const adding = [
      ["#btn-mcpservers", "admin-mcp", "Add"], ["#btn-generators", "admin-pictures", "Add generator"],
      ["#btn-admincollections", "admin-collections", "New collection"], ["#btn-netshares", "admin-netshares", "Add a share"],
    ];
    for (const [btn, name, label] of adding) {
      await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
      await adminClick(ann, btn);
      await reauth(ann);
      await ann.waitForSelector("#dialog[open]", { timeout: 10000 });
      await ann.click(`#dialog button:has-text("${label}") >> nth=0`).catch(() => {});
      await ann.waitForTimeout(600);
      await adminShot(ann, name, "#dialog");
      await closeDialog(ann);
    }
    model?.close();
  });
};
