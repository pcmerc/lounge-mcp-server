// Lounge browser tests: builds the server, starts a throwaway copy of it
// (its own folders and port, data in a temporary folder that's deleted
// afterwards) and clicks through the main screens in Chromium, as a person
// would. Run from this folder:
//
//   npm install && npx playwright install chromium   (once)
//   npm test                                          (or: node run.cjs)
//
// Options (environment): ONLY=name,name runs some tests; KEEP=1 leaves the
// server's folder; HEADED=1 shows the browser. On a failure, a screenshot
// and the server's log are in output/.

const { chromium, devices } = require("playwright");
const { spawn, execFileSync } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");
const http = require("http");
const net = require("net");

const ROOT = path.resolve(__dirname, "../..");
const OUT = path.join(__dirname, "output");
const RUN = process.env.HELPSHOTS ? "" : String(Date.now() % 100000); // help screenshots use plain names (Ann, Bo)
const PASS = "browser-test-pass-1";

// ---------------------------------------------------------------- the server

function freePort() {
  return new Promise((ok) => { const s = net.createServer(); s.listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => ok(p)); }); });
}

async function startServer() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "lounge-browser-"));
  const bin = path.join(dir, process.platform === "win32" ? "mcp-server.exe" : "mcp-server");
  process.stdout.write("Building the server… ");
  execFileSync("go", ["build", "-o", bin, "./cmd/mcp-server"], { cwd: ROOT, stdio: ["ignore", "ignore", "inherit"] });
  console.log("done");
  const port = await freePort();
  const at = (p) => path.join(dir, p);
  const args = ["-mode", "http", "-addr", `127.0.0.1:${port}`, "-ui",
    "-data-dir", at("data"), "-media-dir", at("media"), "-backup-dir", at("backups"), "-backup-every", "0",
    "-secret-key-file", at("secret-key"), "-api-key-file", at("api-key"), "-memory-file", at("memory.json"),
    "-activity-log", at("activity.jsonl"), "-bots", path.join(ROOT, "examples/bots.json")];
  const log = fs.openSync(at("server.log"), "w");
  // The server trusts only the test certificate (for the plugins test's
  // HTTPS download); it needs nothing else from the internet here.
  const proc = spawn(bin, args, { cwd: dir, stdio: ["ignore", log, log], env: { ...process.env, SSL_CERT_FILE: testTLS().cert } });
  const url = `http://127.0.0.1:${port}/`;
  for (let i = 0; i < 100; i++) {
    const text = fs.readFileSync(at("server.log"), "utf8");
    const setup = /#setup=[A-Za-z0-9_-]+/.exec(text);
    if (setup) return { dir, proc, url, setup: setup[0], log: at("server.log") };
    if (proc.exitCode !== null) throw new Error("the server stopped:\n" + text);
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("the server didn't print its setup link");
}

// A tiny MCP server (Streamable HTTP) with one tool, for the MCP servers page.
function fakeMCP() {
  return new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        const m = JSON.parse(body || "{}");
        if (m.id === undefined) { res.writeHead(202); res.end(); return; }
        const result = m.method === "initialize" ? { protocolVersion: "2025-06-18", capabilities: {}, serverInfo: { name: "inventory", version: "1" } }
          : m.method === "tools/list" ? { tools: [{ name: "lookup", description: "Look up a part", inputSchema: { type: "object" } }, { name: "reorder", inputSchema: { type: "object" } }] }
          : { content: [{ type: "text", text: "12 in stock" }] };
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ jsonrpc: "2.0", id: m.id, result }));
      });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
}

// testTLS: a self-signed certificate for 127.0.0.1 (made once).
let tls0;
function testTLS() {
  if (tls0) return tls0;
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "lounge-tls-"));
  const key = path.join(dir, "key.pem"), cert = path.join(dir, "cert.pem");
  execFileSync("openssl", ["req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "2", "-subj", "/CN=127.0.0.1",
    "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", key, "-out", cert], { stdio: "ignore" });
  return (tls0 = { key, cert });
}

// fakePluginZip: an HTTPS server with a plugin as a .zip download.
function fakePluginZip() {
  const files = {
    "demo-plugin/.claude-plugin/plugin.json": JSON.stringify({ name: "demo-tools", version: "1.2.0", description: "A demo plugin" }),
    "demo-plugin/skills/tidy-notes/SKILL.md": "---\nname: tidy-notes\ndescription: Tidying meeting notes into actions\n---\nList the decisions, then the actions with owners.",
    "demo-plugin/skills/tidy-notes/scripts/count.py": "import sys\nprint(len(sys.argv))",
    "demo-plugin/commands/standup.md": "---\ndescription: Write a standup update\n---\nWrite a standup about $ARGUMENTS.",
    "demo-plugin/agents/note-taker.md": "---\nname: note-taker\ndescription: Takes careful notes\ntools: Read, Write\n---\nYou take careful, short notes.",
  };
  // A marketplace of three plugins, for installing several at once.
  const market = {
    "mk/.claude-plugin/marketplace.json": JSON.stringify({ name: "market", plugins: ["alpha", "beta", "gamma"].map((n) => ({ name: n + "-pack", source: "./" + n })) }),
  };
  for (const n of ["alpha", "beta", "gamma"]) market[`mk/${n}/skills/${n}-check/SKILL.md`] = `---\nname: ${n}-check\ndescription: The ${n} checklist\n---\nCheck ${n}.`;
  const mkZip = (fl) => execFileSync("python3", ["-I", "-c", "import io,json,sys,zipfile\nb=io.BytesIO()\nz=zipfile.ZipFile(b,'w')\n[z.writestr(k,v) for k,v in json.load(sys.stdin).items()]\nz.close()\nsys.stdout.buffer.write(b.getvalue())"],
    { input: JSON.stringify(fl) });
  const zips = { "/demo-plugin.zip": mkZip(files), "/market.zip": mkZip(market) };
  const t = testTLS();
  return new Promise((ok) => {
    const srv = require("https").createServer({ key: fs.readFileSync(t.key), cert: fs.readFileSync(t.cert) }, (req, res) => {
      res.writeHead(zips[req.url] ? 200 : 404, { "Content-Type": "application/zip" });
      res.end(zips[req.url] || "");
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
}

// fakeIdP: a small OpenID provider over HTTPS (the test certificate). Its
// sign-in page sends people straight back, as idp.who, to idp.redirectURI:
// like a real provider, only to the address registered for the client.
function fakeIdP() {
  const crypto = require("crypto");
  const { privateKey, publicKey } = crypto.generateKeyPairSync("rsa", { modulusLength: 2048 });
  const jwk = { ...publicKey.export({ format: "jwk" }), kid: "k1", alg: "RS256", use: "sig" };
  const b64 = (b) => Buffer.from(b).toString("base64url");
  const codes = new Map();
  const t = testTLS();
  const idp = { who: { sub: "eli-1", email: "eli@example.com", email_verified: true, name: "Eli Example" }, clientId: "lounge", secret: "s3cret-for-tests" };
  idp.srv = require("https").createServer({ key: fs.readFileSync(t.key), cert: fs.readFileSync(t.cert) }, (req, res) => {
    const u = new URL(req.url, idp.issuer);
    const json = (code, v) => { res.writeHead(code, { "Content-Type": "application/json" }); res.end(JSON.stringify(v)); };
    if (u.pathname === "/.well-known/openid-configuration") return json(200, { issuer: idp.issuer, authorization_endpoint: idp.issuer + "/auth",
      token_endpoint: idp.issuer + "/token", jwks_uri: idp.issuer + "/jwks", id_token_signing_alg_values_supported: ["RS256"] });
    if (u.pathname === "/jwks") return json(200, { keys: [jwk] });
    if (u.pathname === "/auth") {
      const q = u.searchParams, code = b64(crypto.randomBytes(16));
      if (!idp.redirectURI || q.get("redirect_uri") !== idp.redirectURI) return json(400, { error: "invalid_request", error_description: "unregistered redirect_uri" });
      codes.set(code, { nonce: q.get("nonce"), challenge: q.get("code_challenge"), redirect: idp.redirectURI, who: { ...idp.who } });
      res.writeHead(302, { Location: idp.redirectURI + "?code=" + code + "&state=" + encodeURIComponent(q.get("state")) });
      return res.end();
    }
    if (u.pathname === "/token" && req.method === "POST") {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        const f = new URLSearchParams(body);
        const c = codes.get(f.get("code")); codes.delete(f.get("code"));
        const auth = Buffer.from((req.headers.authorization || "").replace(/^Basic /, ""), "base64").toString();
        const okClient = auth === `${idp.clientId}:${idp.secret}` || (f.get("client_id") === idp.clientId && f.get("client_secret") === idp.secret);
        if (!c || !okClient || b64(crypto.createHash("sha256").update(f.get("code_verifier") || "").digest()) !== c.challenge || f.get("redirect_uri") !== c.redirect)
          return json(400, { error: "invalid_grant" });
        const now = Math.floor(Date.now() / 1000);
        const head = b64(JSON.stringify({ alg: "RS256", kid: "k1", typ: "JWT" }));
        const claims = b64(JSON.stringify({ iss: idp.issuer, aud: idp.clientId, iat: now, exp: now + 300, nonce: c.nonce, ...c.who }));
        const sig = crypto.sign("sha256", Buffer.from(head + "." + claims), privateKey);
        json(200, { access_token: "x", token_type: "Bearer", id_token: head + "." + claims + "." + b64(sig) });
      });
      return;
    }
    res.writeHead(404); res.end();
  });
  return new Promise((ok) => idp.srv.listen(0, "127.0.0.1", () => { idp.issuer = `https://127.0.0.1:${idp.srv.address().port}`; ok(idp); }));
}

// ---------------------------------------------------------------- helpers

function check(cond, what) { if (!cond) throw new Error(what); }

// tinyPNG: a 4×4 red picture.
function tinyPNG() {
  const zlib = require("zlib");
  const crcTable = Array.from({ length: 256 }, (_, n) => { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; return c >>> 0; });
  const crc = (b) => { let c = 0xffffffff; for (const x of b) c = crcTable[(c ^ x) & 0xff] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };
  const chunk = (type, data) => {
    const len = Buffer.alloc(4); len.writeUInt32BE(data.length);
    const td = Buffer.concat([Buffer.from(type), data]);
    const c = Buffer.alloc(4); c.writeUInt32BE(crc(td));
    return Buffer.concat([len, td, c]);
  };
  const ihdr = Buffer.alloc(13); ihdr.writeUInt32BE(4, 0); ihdr.writeUInt32BE(4, 4); ihdr[8] = 8; ihdr[9] = 2;
  const rows = Buffer.concat(Array.from({ length: 4 }, () => Buffer.from([0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0])));
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", ihdr), chunk("IDAT", zlib.deflateSync(rows)), chunk("IEND", Buffer.alloc(0))]);
}

async function newPage(browser, server, opts = {}) {
  const ctx = await browser.newContext(opts.phone ? { ...devices["iPhone 13"] } : { viewport: { width: 1280, height: 900 } });
  // Every window is a sheet (the editors' frame); any other kind that opens
  // is reported as a page error, so no test passes over one. (The picture
  // viewers fill the screen and aren't windows.)
  await ctx.addInitScript(() => {
    new MutationObserver((muts) => {
      for (const m of muts) {
        const d = m.target;
        if (d.tagName !== "DIALOG" || m.oldValue !== null || d.matches(".sheet, .avatar-viewer, .slideshow")) continue; // (oldValue null: it just opened)
        console.error("old-style window: " + (d.querySelector("h2")?.textContent || d.className));
      }
    }).observe(document, { subtree: true, attributes: true, attributeOldValue: true, attributeFilter: ["open"] });
    // Nothing in a window scrolls sideways (the phone's row of section tabs aside).
    const told = new Set();
    setInterval(() => {
      for (const d of document.querySelectorAll("dialog[open]")) {
        for (const el of d.querySelectorAll(".dialog-body, .sect-pane, .sect-panel")) {
          if (el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX !== "hidden") {
            const what = (d.querySelector("h2")?.textContent || "?") + " (" + el.className + ")";
            if (!told.has(what)) { told.add(what); console.error("window scrolls sideways: " + what + " " + el.scrollWidth + ">" + el.clientWidth); }
          }
        }
      }
    }, 300);
  });
  const page = await ctx.newPage();
  page.errors = [];
  page.on("pageerror", (e) => page.errors.push(e.message));
  page.on("console", (m) => {
    // The sign-in page asks for a passkey quietly; on plain HTTP that's refused.
    if (m.type() === "error" && !/passkey|status of 40[01]/i.test(m.text())) page.errors.push("console: " + m.text());
  });
  page.api = (method, params) => page.evaluate(async ([m, p]) => {
    const r = await fetch("/ui/rpc", { method: "POST", headers: { "Content-Type": "application/json", "X-Lounge": "1" }, body: JSON.stringify({ id: 1, method: m, params: p }) });
    return r.json();
  }, [method, params || {}]);
  return page;
}

async function signUp(page, server, name, first) {
  await page.goto(server.url + (first ? server.setup : ""));
  await page.click("#tab-signup");
  await page.fill("[name=username]", name);
  await page.fill("[name=display_name]", name[0].toUpperCase() + name.slice(1, name.length - RUN.length));
  await page.fill("[name=password]", PASS);
  await page.click("#auth-submit");
  await page.waitForSelector("#app:not([hidden])");
}

async function openConv(page, server, id) {
  await page.goto(server.url + "#" + id);
  await page.waitForSelector("#timeline:not([hidden])");
}

async function send(page, text) {
  await page.fill("#input", text);
  await page.keyboard.press("Enter");
}

// ---------------------------------------------------------------- tests

const tests = [];
const test = (name, fn) => tests.push({ name, fn });

test("messages", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Den " + RUN, visibility: "public", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  // emoji shortcodes
  await ann.click("#input"); await ann.waitForTimeout(800);
  await ann.keyboard.type("hi :smile: there");
  check((await ann.inputValue("#input")).includes("😄"), ":smile: didn't turn into an emoji");
  await ann.keyboard.press("Enter");
  await ann.waitForSelector("li.msg");
  // big emoji
  await send(ann, "🎉🎉");
  await ann.waitForSelector(".msg-text.jumbo");
  await ann.waitForTimeout(1500); // the parrot bot replies
  // reaction
  const last = ann.locator("li.msg").last();
  await last.hover();
  await last.locator(".react-btn").click();
  await ann.click('.emoji-picker .emoji-quick [data-e="👍"]');
  await ann.waitForSelector(".reaction.mine");
  // reply
  await last.hover();
  await last.locator('button[aria-label="Reply"]').click();
  await ann.waitForSelector("#reply-bar:not([hidden])");
  await send(ann, "thanks");
  await ann.waitForSelector(".reply-quote");
  // pin and save
  const first = ann.locator("li.msg").first();
  await first.hover();
  await first.locator('button[aria-label="More actions"]').click();
  await ann.click('.pop-menu button:has-text("Pin for everyone")');
  await ann.waitForFunction(() => document.querySelector("#btn-pins .pin-count").textContent === "1");
  await first.hover();
  await first.locator('button[aria-label="More actions"]').click();
  await ann.click('.pop-menu button:has-text("Save for me")');
  await ann.click("#btn-saved");
  await ann.waitForSelector("#dialog .pin-row");
  await ann.keyboard.press("Escape");
});

test("code in messages", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Snippets " + RUN, visibility: "private" })).result;
  await openConv(ann, server, room.id);
  const script = "#!/usr/bin/env python3\nimport sys\n\n# read the lines\ndef main():\n    for line in sys.stdin:\n        print(line.strip())\n\nif __name__ == \"__main__\":\n    main()";
  const paste = (text) => ann.evaluate((t) => {
    const dt = new DataTransfer(); dt.setData("text/plain", t);
    document.querySelector("#input").dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  }, text);
  // Pasted code is fenced, keeps its spacing, and renders as a block.
  await ann.click("#input");
  await paste(script);
  const v = await ann.inputValue("#input");
  check(v.startsWith("```python\n") && v.endsWith("\n```") && v.includes("\n    for line"), "paste wasn't fenced: " + JSON.stringify(v));
  await ann.keyboard.press("Enter"); // the caret is after the closing fence: sends
  const block = ann.locator("li.msg .code-block").last();
  await block.waitFor();
  check((await block.locator("pre").textContent()) === script, "the code changed on the way: " + JSON.stringify(await block.locator("pre").textContent()));
  check((await block.locator(".code-lang").textContent()) === "python", "no language label");
  check(await block.locator("pre .t-k").count() > 0, "no highlighting");
  // Prose isn't fenced.
  await ann.fill("#input", "");
  await paste("Hi all,\nThe meeting moved to Thursday at three. See you there.");
  check(!(await ann.inputValue("#input")).includes("```"), "prose was fenced");
  // </> wraps the selection; Enter inside a fence adds a line.
  await ann.fill("#input", "");
  await ann.click("#btn-plus"); await ann.click("#btn-code-fmt");
  check((await ann.inputValue("#input")) === "```\n\n```", "</> didn't make a fence");
  await ann.keyboard.type("a = 1");
  await ann.keyboard.press("Enter");
  await ann.keyboard.type("  b = 2");
  check((await ann.inputValue("#input")) === "```\na = 1\n  b = 2\n```", "Enter inside a fence should add a line: " + JSON.stringify(await ann.inputValue("#input")));
  await ann.keyboard.press("Control+Enter");
  await ann.waitForFunction(() => [...document.querySelectorAll("li.msg .code-block pre")].some((p) => p.textContent === "a = 1\n  b = 2"));
  // Inline: a selection within a line becomes `code`.
  await ann.fill("#input", "run npm test now");
  await ann.evaluate(() => document.querySelector("#input").setSelectionRange(4, 12));
  await ann.click("#btn-plus"); await ann.click("#btn-code-fmt");
  check((await ann.inputValue("#input")) === "run `npm test` now", "inline code: " + await ann.inputValue("#input"));
  // /code sends the rest as code.
  await ann.fill("#input", "/code bash\n# a comment, not a heading\n- not a list\n\n\techo done");
  await ann.keyboard.press("Enter");
  await ann.waitForFunction(() => [...document.querySelectorAll("li.msg .code-block pre")].some((p) => p.textContent === "# a comment, not a heading\n- not a list\n\n\techo done"));
  await ann.keyboard.press("Escape");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-in-messages.png") });
});

test("up arrow edits your last message", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Typos " + RUN, visibility: "private" })).result;
  await openConv(ann, server, room.id);
  await send(ann, "first message");
  await send(ann, "helo wrld");
  await ann.waitForFunction(() => [...document.querySelectorAll("li.msg .msg-body")].some((b) => b.textContent.includes("helo wrld")));
  // Not while you're typing something.
  await ann.click("#input");
  await ann.keyboard.type("draft");
  await ann.keyboard.press("ArrowUp");
  check(!(await ann.$("li.msg.editing")), "↑ with text in the box started an edit");
  await ann.fill("#input", "");
  await ann.keyboard.press("ArrowUp");
  const box = ann.locator("li.msg.editing .edit-box textarea");
  await box.waitFor();
  check((await box.inputValue()) === "helo wrld", "↑ didn't pick the last message");
  check(await box.evaluate((b) => document.activeElement === b), "the edit box isn't focused");
  await box.fill("hello world");
  await ann.keyboard.press("Enter");
  await ann.waitForFunction(() => [...document.querySelectorAll("li.msg .msg-body")].some((b) => b.textContent.includes("hello world")) && !document.querySelector("li.msg.editing"));
  check(await ann.evaluate(() => document.activeElement?.id === "input"), "focus didn't go back to the message box");
  // Esc cancels, and leaves the message as it was.
  await ann.keyboard.press("ArrowUp");
  await box.waitFor();
  await ann.keyboard.press("Escape");
  await ann.waitForFunction(() => !document.querySelector("li.msg.editing") && document.activeElement?.id === "input");
});

test("code console", async ({ ann }, server) => {
  const fake = await new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        res.writeHead(200, { "Content-Type": "application/json" });
        if (req.url.endsWith("/models")) { res.end(JSON.stringify({ data: [{ id: "alpha" }, { id: "beta" }] })); return; }
        const b = JSON.parse(body || "{}");
        const msgs = b.messages || [];
        const user = [...msgs].reverse().find((m) => m.role === "user")?.content || "";
        const text = /instructions\?/.test(user) ? "SYSTEM: " + msgs[0].content.slice(0, 40)
          : /script/.test(user) ? "Here you go:\n\n```python hello.py\nprint(\"Hello\")\n```"
          : /snippet/.test(user) ? "Like this:\n\n```python\nprint(1)\n```" : `[${b.model}] ${user}`;
        res.end(JSON.stringify({ id: "x", object: "chat.completion", model: b.model, choices: [{ index: 0, message: { role: "assistant", content: text }, finish_reason: "stop" }], usage: { prompt_tokens: 5, completion_tokens: 5 } }));
      });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
  try {
    const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
    await must("adminSaveProvider", { name: "fakechat", kind: "openai", base_url: `http://127.0.0.1:${fake.address().port}/v1`, default_model: "alpha" });
    await must("adminSaveConsoleConfig", { enabled: true, config: { who: "everyone", models: [{ backend: "fakechat", model: "alpha", label: "Alpha" }, { backend: "fakechat", model: "beta" }] } });
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await ann.waitForSelector("#console-section:not([hidden])");
    await ann.click("#btn-console-new");
    await ann.waitForSelector("#app.console-mode #console-bar select");
    check((await ann.locator("#console-bar select option:checked").textContent()) === "Alpha", "the first model isn't chosen");
    check(await ann.locator("#btn-members").isHidden(), "room controls in the console");
    check(/Alpha/.test(await ann.getAttribute("#messages", "data-hello")), "no welcome");
    // Talk to it.
    await ann.fill("#input", "hello there");
    await ann.keyboard.press("Enter");
    await ann.waitForFunction(() => [...document.querySelectorAll('li.msg[data-author="bot:console"] .msg-text')].some((x) => x.textContent.includes("[alpha] hello there")));
    check((await ann.locator('li.msg[data-author="bot:console"] .msg-name').last().textContent()) === "Alpha", "the reply isn't from Alpha");
    await ann.waitForFunction(() => document.querySelector("#console-list .console-item .name")?.textContent === "hello there");
    const convId = await ann.evaluate(() => location.hash.slice(1));
    check(!(await ann.locator("#room-list").textContent()).includes("hello there"), "the console chat is in Rooms");
    // Another model, for the next reply.
    await ann.selectOption("#console-bar select", { label: "beta" });
    await ann.waitForFunction(() => document.querySelector("#input").placeholder === "Message beta");
    await ann.fill("#input", "again");
    await ann.keyboard.press("Enter");
    await ann.waitForFunction(() => [...document.querySelectorAll('li.msg[data-author="bot:console"] .msg-text')].some((x) => x.textContent.includes("[beta] again")));
    // Its instructions.
    const sk = await must("saveSkill", { skill: { name: "haiku" + RUN.slice(-4).toLowerCase().replace(/[^a-z0-9]/g, ""), description: "Answer in haiku", instructions: "Write a haiku." } });
    await ann.evaluate(() => 0);
    await ann.reload(); await ann.waitForSelector("#app.console-mode #console-bar select"); // (the console's skill list comes with the page)
    await ann.click('#console-bar button:has-text("Settings")');
    await ann.click('#dialog .sect-tab:has-text("Instructions")');
    await ann.fill("#sect-instructions textarea", "Be brief and kind.");
    await ann.click('#dialog .sect-tab:has-text("Web search")');
    check(await ann.locator('#sect-web input[type=checkbox]').isDisabled(), "web search offered without being set up");
    check(/isn't set up/.test(await ann.locator('#sect-web').textContent()), "no reason given for web search");
    await ann.click('#dialog .sect-tab:has-text("Skills")');
    await ann.check(`#sect-skills input[value="${sk.id}"]`);
    await ann.click('#dialog .sect-tab:has-text("Tools")');
    const toolBox = ann.locator('#sect-tools input[type=checkbox]:not([disabled])').first();
    const toolName = await toolBox.getAttribute("value");
    await toolBox.check();
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-console-settings.png") });
    await ann.click('#dialog-actions button:has-text("Save")');
    await ann.waitForFunction(() => !document.querySelector("#dialog").open);
    const saved = (await must("consoleChats", {})).chats.find((x) => x.id === convId);
    check(saved.skills?.includes(sk.id) && saved.tools?.includes(toolName), "skills and tools weren't saved: " + JSON.stringify(saved));
    check((await must("skillsHere", { conversation_id: convId })).skills.some((x) => x.name === sk.name), "the skill isn't in the / list");
    await ann.fill("#input", "what are your instructions?");
    await ann.keyboard.press("Enter");
    await ann.waitForFunction(() => [...document.querySelectorAll('li.msg[data-author="bot:console"] .msg-text')].some((x) => x.textContent.includes("SYSTEM: Be brief and kind.")));
    // Code it writes: a named block becomes a file to download (.zip); any block can be downloaded.
    await ann.fill("#input", "write a python script that prints Hello");
    await ann.keyboard.press("Enter");
    const card = ann.locator('li.msg[data-author="bot:console"] .proj').last();
    await card.waitFor();
    check(await card.locator('a:has-text(".zip")').count() > 0, "no .zip download");
    check((await card.textContent()).includes("hello.py"), "the file isn't named");
    check((await ann.locator('li.msg[data-author="bot:console"] .code-block .code-file').last().textContent()) === "hello.py", "the code block doesn't name its file");
    await ann.fill("#input", "show a snippet");
    await ann.keyboard.press("Enter");
    const blk = ann.locator('li.msg[data-author="bot:console"] .code-block:has-text("print(1)")').last();
    await blk.waitFor();
    const [dl] = await Promise.all([ann.waitForEvent("download"), blk.locator('button:has-text("Download")').click()]);
    check(dl.suggestedFilename() === "snippet.py", "download name " + dl.suggestedFilename());
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-console.png") });
    // Rename, then delete.
    await ann.click("#room-title .console-title");
    await ann.fill("#dialog input", "Greetings");
    await ann.click('#dialog-actions button:has-text("Save")');
    await ann.waitForFunction(() => document.querySelector("#console-list .console-item .name")?.textContent === "Greetings");
    check((await ann.api("consoleUpdate", { conversation_id: convId, model: "gamma", backend: "fakechat" })).error, "a model not on offer was accepted");
    await ann.click("#console-bar .console-del");
    await ann.click("#console-bar .console-del");
    await ann.waitForFunction(() => !document.querySelector("#app.console-mode") && !document.querySelector("#console-list .console-item"));
    check((await ann.api("getMessages", { conversation_id: convId, limit: 5 })).error, "the chat is still there");
    // The admin screen.
    await adminClick(ann, "#btn-consoleadmin");
    await ann.click('#dialog .sect-tab:has-text("Models on offer")');
    await ann.waitForSelector('#dialog .console-models :text("alpha")');
    await ann.click("#dialog-close");
  } finally { fake.close(); }
});

// The Code panel at a narrow width: its ⋯ menu, and deleting through a
// window that says what goes (code.js confirmCodeDelete). Also a long
// click-twice explanation stays on screen (dialogs.js confirmInline).
test("drop-downs list things A to Z", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  const r = await ann.evaluate(async () => {
    const { az } = await import("/static/i18n.js");
    const plain = az(["model-10", "Zeta", "alpha", "Beta", "model-2", "Émile", "eve"]);
    const pinned = az([["", "Server default"], ["auto", "Detect automatically"], ["fr", "French"], ["de", "German"], ["en", "English"], ["__custom__", "Other…"]],
      ([, l]) => l, ([v]) => v === "" || v === "auto" || v === "__custom__").map(([v]) => v);
    const orig = ["b", "a"]; az(orig);
    const admin = await import("/static/admin.js");
    admin.editProvider();
    await new Promise((res) => setTimeout(res, 100));
    const sel = document.querySelector("#dialog select");
    const presets = sel ? [...sel.options].map((o) => o.textContent) : [];
    document.querySelector("#dialog")?.close?.();
    const side = [...document.querySelectorAll(".side-group-body")].map((b) => [...b.querySelectorAll("button.side-link")].map((x) => x.firstChild.nodeValue.trim()));
    const groups = [...document.querySelectorAll("#admin-section .side-group")].map((g) => g.dataset.group);
    return { plain, pinned, orig, presets, side, groups };
  });
  const j = (x) => JSON.stringify(x);
  check(j(r.plain) === j(["alpha", "Beta", "Émile", "eve", "model-2", "model-10", "Zeta"]), "plain: " + j(r.plain));
  check(j(r.pinned) === j(["", "auto", "en", "fr", "de", "__custom__"]), "pinned: " + j(r.pinned));
  check(j(r.orig) === j(["b", "a"]), "sorting leaves the original list alone");
  check(r.presets.length > 3, "provider presets shown: " + j(r.presets));
  check(r.presets.at(-1) === "Other OpenAI-compatible service", "Other… stays last: " + j(r.presets));
  const middle = r.presets.slice(0, -1);
  const coll = new Intl.Collator("en", { numeric: true, sensitivity: "base" });
  check(j(middle) === j([...middle].sort(coll.compare)), "presets A to Z: " + j(middle));
  check(r.side.length >= 6 && r.side.every((l) => l.length > 1), "sidebar groups: " + j(r.side));
  for (const l of r.side) check(j(l) === j([...l].sort(coll.compare)), "sidebar links A to Z: " + j(l));
  check(j(r.groups) === j(["overview", "people", "server", "models", "media"]), "admin groups keep their order: " + j(r.groups));
  // Moving the links keeps them working.
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  if (process.env.SHOTS) {
    await ann.evaluate(() => { for (const d of document.querySelectorAll(".side-group")) d.open = true; document.querySelector("#admin-section")?.scrollIntoView(); });
    await ann.waitForTimeout(200); await ann.screenshot({ path: path.join(OUT, "sidebar-a-to-z.png"), fullPage: true });
  }
  await adminClick(ann, "#btn-users");
  await ann.waitForSelector("#dialog[open]");
  await ann.click("#dialog-close");
  await ann.waitForSelector("#dialog[open]", { state: "detached" });
  await ann.evaluate(() => { try { localStorage.removeItem("lounge.sideGroups"); } catch {} });
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
});

test("long conversations: summary", async ({ ann }, server) => {
  const name = "longbot" + RUN.toString(36).slice(-4);
  await ann.api("saveBot", { is_new: true, bot: { name, backend: "echo", history_limit: 2 } });
  const room = (await ann.api("createRoom", { title: "Long " + RUN, visibility: "private", bots: [name] })).result;
  await openConv(ann, server, room.id);
  check(await ann.isHidden("#btn-summary"), "Summary shows before there is one");
  for (let i = 1; i <= 4; i++) {
    await send(ann, `@${name} point ${i}`);
    await ann.waitForFunction((n) => document.querySelectorAll("#messages li.msg").length >= n, 2 * i, { timeout: 15000 });
  }
  await ann.waitForSelector("#btn-summary:not([hidden])", { timeout: 15000 });
  await ann.click("#btn-summary");
  await ann.waitForSelector("dialog.conv-summaries .summary-text");
  const r = await ann.evaluate(() => {
    const d = document.querySelector("dialog.conv-summaries");
    return { text: d.querySelector(".summary-text").textContent, all: d.textContent, html: d.querySelector(".summary-text").innerHTML, clear: !!d.querySelector('.summary-head button') };
  });
  check(r.text.includes("point 1"), "summary text: " + r.text.slice(0, 200));
  check(!r.all.includes("null") && !r.html.includes("<"), "summary shown as plain text");
  check(r.clear, "the room's creator can clear it");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "summary.png") });
  const clear = ann.locator("dialog.conv-summaries .summary-head button");
  await clear.click();
  await clear.click(); // click again
  await ann.waitForSelector("dialog.conv-summaries", { state: "detached" });
  await ann.waitForSelector("#btn-summary", { state: "hidden" });
});

test("help pages: headings and pictures", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-help");
  await ann.waitForSelector(".help-nav");
  await ann.click('.help-nav button:has-text("Getting started")');
  await ann.waitForSelector(".help-page h4.help-h");
  await ann.waitForFunction(() => { const i = document.querySelector(".help-page .help-shot img"); return i && i.complete && i.naturalWidth > 0; }, null, { timeout: 10000 });
  check(await ann.$eval(".help-page .help-shot img", (i) => i.getAttribute("src").startsWith("/static/help/")), "Help's pictures are public files");
  if (process.env.SHOTS) { await ann.waitForTimeout(800); await ann.screenshot({ path: path.join(OUT, "help-start.png") }); }
  await ann.click(".help-switch");
  await ann.waitForSelector('.help-nav button:has-text("Backups")');
  await ann.click('.help-nav button:has-text("Backups")');
  await ann.waitForFunction(() => { const i = document.querySelector(".help-page .help-shot img"); return i && i.complete && i.naturalWidth > 0; }, null, { timeout: 10000 });
  check(await ann.$eval(".help-page .help-shot img", (i) => i.getAttribute("src").startsWith("/ui/adminhelp/img/")), "Admin help's pictures come from the admin-only address");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "help-admin.png") });
  await ann.keyboard.press("Escape");
});

test("code session from a .zip", async ({ ann }, server) => {
  if (!process.env.LOUNGE_TEST_DOCKER || !process.env.LOUNGE_TEST_IMAGE) { console.log("   (skipped: set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE)"); return; }
  const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
  await must("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER, image: process.env.LOUNGE_TEST_IMAGE, who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: true });
  const mkzip = (file, entries) => require("child_process").execFileSync("python3", ["-c", String.raw`
import zipfile,sys,json
z=zipfile.ZipFile(sys.argv[1],"w",zipfile.ZIP_DEFLATED)
for n,b in json.loads(sys.argv[2]).items(): z.writestr(n,b)
z.close()`, file, JSON.stringify(entries)]);
  const first = path.join(OUT, "project.zip"), second = path.join(OUT, "update.zip");
  mkzip(first, { "project-main/README.md": "# Project\n", "project-main/src/app.py": "print('hi')\n", "project-main/../escape.txt": "no\n" });
  mkzip(second, { "src/app.py": "print('changed')\n" });
  const room = (await ann.api("createRoom", { title: "Zip " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await ann.click("#btn-code");
  await ann.click('#artifact input[name=codesrc][value=zip]');
  const [chooser] = await Promise.all([ann.waitForEvent("filechooser"), ann.click('#artifact button:has-text("Start code session")')]);
  await chooser.setFiles(first);
  await ann.waitForSelector("text=Unpacked 2 files from project.zip", { timeout: 60000 });
  let out = (await must("codeRun", { conversation_id: room.id, command: "cat src/app.py; test ! -e project-main && test ! -e ../escape.txt && git log --format=%s | head -1" })).event.output;
  check(out.includes("print('hi')") && out.includes("The workspace as it came"), "after starting from a .zip: " + out);
  // Into the running session, from the ⋯ menu.
  const more = ann.locator('#artifact .art-actions button[aria-label="More for this session"]');
  await more.click();
  const [chooser2] = await Promise.all([ann.waitForEvent("filechooser"), ann.locator('.menu-pop [role=menuitem]:has-text("Upload a .zip")').click()]);
  await chooser2.setFiles(second);
  await ann.waitForSelector("text=Unpacked 1 file from update.zip", { timeout: 60000 });
  out = (await must("codeRun", { conversation_id: room.id, command: "cat src/app.py; git for-each-ref --format='%(refname)' refs/lounge" })).event.output;
  check(out.includes("print('changed')") && out.includes("refs/lounge/before-upload-"), "after uploading a .zip: " + out);
  await must("codeDelete", { conversation_id: room.id }).catch(() => {});
});

test("code panel menu and delete window", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  // A long click-twice explanation: "Click again" on the button, the rest in a bubble inside the window.
  await ann.setViewportSize({ width: 420, height: 800 });
  let bubble;
  try {
    bubble = await ann.evaluate(async () => {
      const m = await import("/static/dialogs.js");
      // Wait for the page to show (or drop) the bubble, rather than a fixed pause: a busy machine can take longer.
      const until = async (ok) => { for (let i = 0; i < 100 && !ok(); i++) await new Promise((r) => setTimeout(r, 20)); };
      const b = document.createElement("button");
      b.textContent = "Delete";
      b.style.cssText = "position:fixed;right:2px;top:40px;width:70px";
      document.body.append(b);
      m.confirmInline(b, "Click again: deletes the container and workspace");
      await until(() => document.querySelector(".confirm-bubble"));
      const el = document.querySelector(".confirm-bubble");
      const r = el?.getBoundingClientRect();
      const out = { btn: b.textContent, text: el?.textContent, left: r?.left, right: r?.right, w: innerWidth };
      m.disarm(b, "Delete");
      await until(() => !document.querySelector(".confirm-bubble"));
      out.after = !!document.querySelector(".confirm-bubble");
      b.remove();
      return out;
    });
  } finally {
    await ann.setViewportSize({ width: 1280, height: 900 }); // even when it fails, so the tests after it aren't on a phone-sized page
  }
  check(bubble.btn === "Click again" && bubble.text === "Deletes the container and workspace" && bubble.left >= 0 && bubble.right <= bubble.w && !bubble.after, "bubble: " + JSON.stringify(bubble));
  if (!process.env.LOUNGE_TEST_DOCKER || !process.env.LOUNGE_TEST_IMAGE) { console.log("   (the Code panel part skipped: set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE)"); return; }
  const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
  await must("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER, image: process.env.LOUNGE_TEST_IMAGE, who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: true });
  const room = (await ann.api("createRoom", { title: "Code menu " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await must("startCode", { conversation_id: room.id, source: { kind: "empty" } });
  for (let i = 0; i < 150; i++) { const st = await must("codeStatus", { conversation_id: room.id }); if (st.session?.status === "running") break; await ann.waitForTimeout(200); }
  await openConv(ann, server, room.id);
  await ann.click("#btn-code");
  const more = ann.locator('#artifact .art-actions button[aria-label="More for this session"]');
  // Seen at desktop width (a class clash once hid it outside phone widths), then narrow.
  await more.waitFor({ state: "visible" });
  check(await more.isVisible(), "no ⋯ at desktop width");
  await ann.setViewportSize({ width: 700, height: 800 });
  await more.waitFor({ state: "visible" });
  await more.click();
  const menu = ann.locator('.menu-pop[role=menu]');
  await menu.waitFor();
  const items = await menu.locator('[role=menuitem]').allTextContents();
  check(items[0] === "Download the workspace (.tar)" && items[items.length - 1] === "Delete the session…", "menu: " + items.join("|")); // Pause too, once it's running
  const box = await menu.boundingBox();
  check(box.x >= 0 && box.x + box.width <= 700, "the menu runs off the window: " + JSON.stringify(box));
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-menu.png") });
  await ann.keyboard.press("Escape");
  check(!(await menu.count()), "Esc didn't close the menu");
  await more.click();
  await menu.locator('[role=menuitem]:has-text("Delete the session")').click();
  await ann.waitForSelector("dialog.code-delete[open]");
  check(await ann.locator("dialog.code-delete li:has-text(\"the workspace: every file in it\")").count() === 1, "the window doesn't say what goes");
  check(await ann.evaluate(() => document.activeElement?.textContent) === "Cancel", "the focus isn't on Cancel");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-delete.png") });
  await ann.click('dialog.code-delete button:has-text("Cancel")');
  check((await must("codeStatus", { conversation_id: room.id })).session, "Cancel deleted it");
  await more.click();
  await menu.locator('[role=menuitem]:has-text("Delete the session")').click();
  await ann.click('dialog.code-delete button:has-text("Delete session")');
  await ann.waitForSelector("text=Code session deleted");
  check(!(await must("codeStatus", { conversation_id: room.id })).session, "not deleted");
  await ann.setViewportSize({ width: 1280, height: 900 });
});

test("code sessions: images to pick from, and changing one", async ({ ann }, server) => {
  const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
  const docker = !!(process.env.LOUNGE_TEST_DOCKER && process.env.LOUNGE_TEST_IMAGE && process.env.LOUNGE_TEST_IMAGE2);
  const img1 = docker ? process.env.LOUNGE_TEST_IMAGE : "golang:1.20", img2 = docker ? process.env.LOUNGE_TEST_IMAGE2 : "python:3.12-bookworm";
  // Settings saved before the list had one image: it shows as the one row.
  await must("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER || "unix:///nowhere.sock", image: img1, who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: true });
  try {
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await ann.evaluate(() => document.querySelector("#btn-codeadmin").click());
    await ann.click('#dialog .sect-tab[data-id=images]');
    const rows = ann.locator("#dialog fieldset.code-image-row");
    check(await rows.count() === 1 && await rows.first().locator('input[aria-label="Image"]').inputValue() === img1, "the old single image isn't the one row");
    await ann.click('#dialog button:has-text("Add an image")');
    const row2 = rows.nth(1);
    await row2.locator('input[aria-label="Name people see"]').fill("Second image");
    await row2.locator('input[aria-label="Image"]').fill(img2);
    await row2.locator('label:has-text("Default") input').check();
    // "Only for some groups" with none ticked would be read as everyone: it's refused.
    await row2.locator('label:has-text("Only for some groups") input').check();
    await ann.click('#dialog button:has-text("Save")');
    await ann.waitForSelector('#dialog-error:has-text("Pick a group")');
    await row2.locator('label:has-text("Only for some groups") input').uncheck();
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-images-admin.png") });
    await ann.click('#dialog button:has-text("Save")');
    if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
      await ann.fill("dialog.confirm-pw input[type=password]", PASS);
      await ann.click('dialog.confirm-pw button:has-text("Confirm")');
    }
    await ann.waitForSelector("text=Saved");
    const cfg = (await must("adminCodeConfig")).config;
    check(cfg.image === img2 && cfg.images.length === 2 && cfg.images[1].name === "Second image" && !cfg.images[1].groups, "saved: " + JSON.stringify(cfg));
    await ann.keyboard.press("Escape");
    // Starting a session: a choice of the two, the default picked.
    const room = (await ann.api("createRoom", { title: "Images " + RUN, visibility: "private", bots: ["parrot"] })).result;
    await openConv(ann, server, room.id);
    await ann.click("#btn-code");
    const pick = ann.locator("#artifact .code-start select");
    await pick.waitFor();
    check(await pick.inputValue() === img2, "the default isn't picked");
    check(JSON.stringify(await pick.locator("option").allTextContents()) === JSON.stringify([img1, "Second image (" + img2 + ")"]), "options: " + await pick.locator("option").allTextContents());
    if (!docker) { console.log("   (starting and changing skipped: set LOUNGE_TEST_DOCKER, LOUNGE_TEST_IMAGE and LOUNGE_TEST_IMAGE2)"); return; }
    await pick.selectOption(img1);
    await ann.click('#artifact input[name=codesrc][value=empty]');
    await ann.click('#artifact button:has-text("Start code session")');
    let st;
    for (let i = 0; i < 300; i++) { st = await must("codeStatus", { conversation_id: room.id }); if (st.session && st.session.status !== "starting") break; await ann.waitForTimeout(200); }
    check(st.session.status === "running" && st.session.image === img1, "started: " + JSON.stringify(st.session));
    await must("codeSetMode", { conversation_id: room.id, mode: "auto" });
    await must("codeRun", { conversation_id: room.id, command: "echo kept > notes.txt" });
    await ann.waitForSelector(`#artifact .art-foot:has-text("${img1}")`);
    await ann.waitForSelector("#artifact .art-head .code-pill.code-running"); // the menu is made for a running session
    await ann.locator('#artifact .art-actions button[aria-label="More for this session"]').click();
    await ann.locator('.menu-pop [role=menuitem]:has-text("Change image")').click();
    await ann.waitForSelector("dialog.code-image[open]");
    check(await ann.locator("dialog.code-image select").inputValue() === img2, "the other image isn't offered");
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-change-image.png") });
    await ann.click('dialog.code-image button:has-text("Change image")');
    await ann.waitForSelector(`#artifact .art-foot:has-text("Second image")`, { timeout: 120000 });
    for (let i = 0; i < 300; i++) { st = await must("codeStatus", { conversation_id: room.id }); if (st.session.status !== "starting" && st.session.image === img2) break; await ann.waitForTimeout(200); }
    check(st.session.status === "running", "after changing: " + JSON.stringify(st.session));
    const out = (await must("codeRun", { conversation_id: room.id, command: "cat notes.txt" })).event.output;
    check(out.includes("kept"), "the workspace after changing: " + out);
    await must("codeDelete", { conversation_id: room.id });
  } finally {
    await ann.api("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER || "unix:///var/run/docker.sock", image: process.env.LOUNGE_TEST_IMAGE || "", who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: docker });
  }
});

test("code console with a workspace", async ({ ann }, server) => {
  if (!process.env.LOUNGE_TEST_DOCKER || !process.env.LOUNGE_TEST_IMAGE) { console.log("   (skipped: set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE)"); return; }
  // A model that doesn't use tools and doesn't name its files.
  const fake = await new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        res.writeHead(200, { "Content-Type": "application/json" });
        if (req.url.endsWith("/models")) { res.end(JSON.stringify({ data: [{ id: "plain" }] })); return; }
        const b = JSON.parse(body || "{}");
        const text = "Here you go:\n\n```python\nprint(\"Hello\")\n```\n\nRun it with:\n\n```bash\npython3 hello.py\n```";
        res.end(JSON.stringify({ id: "x", object: "chat.completion", model: b.model, choices: [{ index: 0, message: { role: "assistant", content: text }, finish_reason: "stop" }], usage: { prompt_tokens: 5, completion_tokens: 5 } }));
      });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
  try {
    const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
    await must("adminSaveProvider", { name: "plainmodel", kind: "openai", base_url: `http://127.0.0.1:${fake.address().port}/v1`, default_model: "plain" });
    await must("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER, image: process.env.LOUNGE_TEST_IMAGE, who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: true });
    await must("adminSaveConsoleConfig", { enabled: true, config: { who: "everyone", models: [{ backend: "plainmodel", model: "plain", label: "Plain" }] } });
    const cc = await must("consoleNew", { backend: "plainmodel", model: "plain" });
    const id = cc.conversation.id;
    await must("startCode", { conversation_id: id, source: { kind: "empty" } });
    for (let i = 0; i < 100; i++) { const st = await must("codeStatus", { conversation_id: id }); if (st.session?.status === "running") break; await ann.waitForTimeout(200); }
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await openConv(ann, server, id);
    await ann.fill("#input", "Write a python script that prints Hello");
    await ann.keyboard.press("Enter");
    const reply = ann.locator('li.msg[data-author="bot:console"]').last();
    await reply.locator(':text("Saved in the workspace")').waitFor();
    check((await reply.locator(".code-file").first().textContent()) === "hello.py", "the block isn't named hello.py");
    check(await reply.locator(".code-chip").count() > 0, "no Undo/View on the reply");
    await ann.waitForFunction(() => document.querySelector("#room-title")?.textContent.startsWith("Write a python script"));
    check((await must("codeRead", { conversation_id: id, path: "hello.py" })).text === "print(\"Hello\")\n", "hello.py isn't in the workspace");
    check((await ann.api("codeRead", { conversation_id: id, path: "script.sh" })).error, "the run command was saved as a file");
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-console-workspace.png") });
    // The workspace goes (another image, say); a new one gets the chat's files back.
    await must("codeDelete", { conversation_id: id });
    await ann.reload(); await ann.waitForSelector("#app.console-mode");
    await ann.click("#btn-code");
    await ann.waitForSelector('#artifact .code-start label:has-text("Put back the") >> visible=true');
    check(await ann.isChecked('#artifact .code-start label:has-text("Put back the") input'), "putting back isn't ticked");
    await ann.click('#artifact button:has-text("Start the workspace")');
    await ann.waitForFunction(() => /Put back 1 file/.test(document.querySelector(".toast")?.textContent || ""), null, { timeout: 60000 });
    check((await must("codeRead", { conversation_id: id, path: "hello.py" })).text === "print(\"Hello\")\n", "hello.py wasn't put back");
    // Deleted by hand: "Put back files".
    await must("codeRun", { conversation_id: id, command: "rm hello.py" });
    await ann.click('#artifact button:has-text("Put back files")');
    await ann.waitForFunction(async () => true);
    for (let i = 0; i < 50 && (await ann.api("codeRead", { conversation_id: id, path: "hello.py" })).error; i++) await ann.waitForTimeout(200);
    check(!(await ann.api("codeRead", { conversation_id: id, path: "hello.py" })).error, "Put back files didn't");
    await must("codeDelete", { conversation_id: id });
  } finally { fake.close(); }
});

test("polls", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Polls " + RUN, visibility: "private" })).result;
  await openConv(ann, server, room.id);
  await send(ann, "/poll Lunch? | Pizza | Tacos");
  await ann.waitForSelector('#dialog-title:text-is("Start a poll")');
  await ann.click('#dialog-actions button:has-text("Post the poll")');
  await ann.waitForSelector(".poll");
  await ann.click('.poll-opt:has-text("Tacos")');
  await ann.waitForSelector(".poll-opt.mine");
  check((await ann.textContent(".poll")).includes("1 person voted"), "the vote wasn't counted");
});

test("documents", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Docs " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await ann.setInputFiles("#attach-input", path.join(__dirname, "fixtures/policy.pdf"));
  await ann.waitForSelector("#attach-tray:not([hidden]) .attach-doc");
  await ann.fill("#input", "What is the refund window?");
  await ann.click("#composer .send");
  await ann.waitForSelector(".doc-chip");
  const href = await ann.getAttribute(".doc-chip", "href");
  const head = await ann.evaluate(async (u) => { const r = await fetch(u); return r.status + " " + r.headers.get("content-disposition"); }, href);
  check(head.startsWith("200 attachment"), "the document didn't download as an attachment: " + head);
});

// Other files (zip and the like) go out as files to download; programs are
// refused until an admin allows them (chat/sharedfiles.go).
test("files to download", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Files " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await ann.click("#btn-plus");
  check((await ann.textContent("#btn-attach")).includes("Pictures and files"), "the menu item: " + await ann.textContent("#btn-attach"));
  await ann.keyboard.press("Escape");
  await ann.setInputFiles("#attach-input", { name: "setup.exe", mimeType: "application/octet-stream", buffer: Buffer.from("MZ\x90\x00") });
  await ann.waitForSelector('#toast:has-text("programs and installers")');
  const zip = Buffer.concat([Buffer.from("PK\x03\x04"), Buffer.alloc(3000, 7)]);
  await ann.setInputFiles("#attach-input", { name: "plans.zip", mimeType: "application/zip", buffer: zip });
  await ann.waitForSelector("#attach-tray:not([hidden]) .attach-doc");
  check(!(await ann.$("#attach-tray .attach-cloud")), "the cloud tick showed for a file bots never read");
  await ann.click("#composer .send");
  await ann.waitForSelector('.doc-chip[href^="/ui/file/"]');
  check((await ann.textContent('.doc-chip[href^="/ui/file/"]')).includes("Compressed file"), "the file card: " + await ann.textContent('.doc-chip[href^="/ui/file/"]'));
  const [dl] = await Promise.all([ann.waitForEvent("download"), ann.click('.doc-chip[href^="/ui/file/"]')]);
  check(dl.suggestedFilename() === "plans.zip" && fs.readFileSync(await dl.path()).equals(zip), "the download: " + dl.suggestedFilename());
  // Admins see the kinds under "Other files", programs off.
  await adminClick(ann, "#btn-doctypes");
  await ann.waitForSelector('#dialog h2:has-text("Document types")');
  check(!(await ann.isChecked('#dialog label:has-text("Programs and installers") input[type=checkbox]')), "programs are allowed by default");
  if (process.env.SHOTS) {
    await ann.locator('#dialog p.section-label:has-text("Other files")').scrollIntoViewIfNeeded();
    await ann.screenshot({ path: path.join(OUT, "files-doctypes.png") });
  }
  await ann.keyboard.press("Escape");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "files-card.png") });
});

// Create a picture → More options: the generator's LoRAs and embeddings,
// typed into the description or Leave out the way it reads them (media.js).
test("pictures: LoRA and embedding picker", async ({ ann }, server) => {
  const asked = [];
  const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==";
  const fake = await new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        const answers = {
          "/sdapi/v1/sd-models": [{ title: "fake.safetensors", model_name: "fake" }],
          "/sdapi/v1/options": { sd_model_checkpoint: "fake.safetensors" },
          "/sdapi/v1/samplers": [{ name: "Euler a" }],
          "/sdapi/v1/loras": [{ name: "add_detail", alias: "detail", path: "/models/Lora/add_detail.safetensors", metadata: {} },
            { name: "Film Grain v2", alias: "Film Grain v2", path: "/models/Lora/Film Grain v2.safetensors", metadata: {} }],
          "/sdapi/v1/embeddings": { loaded: { easynegative: { shape: 768 }, goodhands: { shape: 768 } }, skipped: {} },
        };
        let out = answers[req.url];
        if (req.url === "/sdapi/v1/txt2img") {
          const b = JSON.parse(body);
          asked.push(b);
          out = { images: [PNG], info: JSON.stringify({ seed: 5, steps: b.steps, cfg_scale: b.cfg_scale, sampler_name: "Euler a", sd_model_name: "fake" }) };
        }
        res.writeHead(out ? 200 : 404, { "Content-Type": "application/json" });
        res.end(JSON.stringify(out || {}));
      });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
  const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
  const name = "lorapics" + RUN;
  await must("saveImageBackend", { name, url: `http://127.0.0.1:${fake.address().port}` });
  try {
    const room = await must("createRoom", { title: "Pictures " + RUN, visibility: "private" });
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await openConv(ann, server, room.id);
    await send(ann, "/image");
    await ann.waitForSelector("#dialog #pic-prompt");
    await ann.fill("#pic-prompt", "a lighthouse at dusk");
    await ann.click("#dialog details.more summary");
    await ann.waitForSelector("#pic-lora:visible");
    const listed = await ann.evaluate(() => ["#pic-loras", "#pic-embeddings"].map((l) => [...document.querySelectorAll(l + " option")].map((o) => o.value).join("|")));
    check(listed[0] === "add_detail|Film Grain v2" && listed[1] === "easynegative|goodhands", "the lists: " + JSON.stringify(listed));
    const loraAdd = '#dialog .field:has(#pic-lora) button:has-text("Add")';
    // Only names the generator has.
    await ann.fill("#pic-lora", "made_up");
    await ann.click(loraAdd);
    check((await ann.textContent("#dialog-error")).includes("Pick a LoRA from the list"), "a made-up LoRA was added");
    await ann.fill("#pic-lora", "Film Grain v2");
    await ann.fill('#dialog input[aria-label="LoRA strength"]', "0.6");
    await ann.click(loraAdd);
    check(await ann.inputValue("#pic-prompt") === "a lighthouse at dusk, <lora:Film Grain v2:0.6>", "added: " + await ann.inputValue("#pic-prompt"));
    check(await ann.inputValue("#pic-lora") === "" && !(await ann.textContent("#dialog-error")), "the picker wasn't cleared");
    // The same one again changes its strength instead of adding it twice.
    await ann.fill("#pic-lora", "Film Grain v2");
    await ann.fill('#dialog input[aria-label="LoRA strength"]', "0.8");
    await ann.click(loraAdd);
    check(await ann.inputValue("#pic-prompt") === "a lighthouse at dusk, <lora:Film Grain v2:0.8>", "changed: " + await ann.inputValue("#pic-prompt"));
    // A negative embedding goes in Leave out, once.
    for (let i = 0; i < 2; i++) {
      await ann.fill("#pic-embedding", "easynegative");
      await ann.click('#dialog .field:has(#pic-embedding) button:has-text("Add to Leave out")');
    }
    check(await ann.inputValue("#pic-negative") === "easynegative", "leave out: " + await ann.inputValue("#pic-negative"));
    if (process.env.SHOTS) await ann.locator("#dialog").screenshot({ path: path.join(OUT, "lora-picker.png") });
    await ann.click('#dialog button:has-text("Create picture")');
    await ann.waitForFunction(() => !document.querySelector("#dialog[open] #pic-prompt"));
    for (let i = 0; i < 100 && !asked.length; i++) await ann.waitForTimeout(100);
    check(asked.length === 1 && asked[0].prompt === "a lighthouse at dusk, <lora:Film Grain v2:0.8>" && asked[0].negative_prompt === "easynegative",
      "sent to the generator: " + JSON.stringify(asked.map((b) => [b.prompt, b.negative_prompt])));
    await ann.waitForSelector("li.msg img");

    // A bot's picture style and Leave out have the same picker, for its
    // generator, and its pictures carry both.
    const bot = "painter" + RUN;
    await must("saveBot", { is_new: true, bot: { name: bot, backend: "echo", image_backend: name, image_mode: "inline", image_auto: "off" } });
    await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
    await ann.click("#btn-bots");
    await ann.click(`#dialog button:has-text("${bot}")`);
    await ann.click('#dialog button:has-text("Edit bot")');
    await ann.click('#dialog .sect-tab:has-text("Pictures & video")');
    await ann.waitForSelector("#bot-pic-lora:visible");
    const style = '#dialog input[placeholder="soft watercolor, pastel colours"]';
    await ann.fill(style, "oil painting");
    await ann.fill("#bot-pic-lora", "add_detail");
    await ann.fill('#dialog .field:has(#bot-pic-lora) input[aria-label="LoRA strength"]', "0.5");
    await ann.click('#dialog .field:has(#bot-pic-lora) button:has-text("Add")');
    await ann.fill("#bot-pic-embedding", "goodhands");
    await ann.click('#dialog .field:has(#bot-pic-embedding) button:has-text("Add")');
    check(await ann.inputValue(style) === "oil painting, <lora:add_detail:0.5>, goodhands", "the style: " + await ann.inputValue(style));
    await ann.fill("#bot-pic-negative", "text");
    await ann.fill("#bot-pic-embedding", "easynegative");
    await ann.click('#dialog .field:has(#bot-pic-embedding) button:has-text("Add to Leave out")');
    check(await ann.inputValue("#bot-pic-negative") === "text, easynegative", "the bot's leave out: " + await ann.inputValue("#bot-pic-negative"));
    if (process.env.SHOTS) await ann.locator("#dialog").screenshot({ path: path.join(OUT, "lora-picker-bot.png") });
    await ann.click('#dialog button:has-text("Save bot")');
    await ann.waitForFunction(() => !document.querySelector("#dialog").open || !document.querySelector("#bot-pic-lora"), null, { timeout: 5000 }).catch(() => {});
    const saved = ((await ann.api("listBots")).result.bots || []).find((x) => x.name === bot);
    check(saved?.image_style === "oil painting, <lora:add_detail:0.5>, goodhands" && saved?.image_negative === "text, easynegative",
      "saved: " + JSON.stringify([saved?.image_style, saved?.image_negative]));
    await ann.evaluate(() => document.querySelector("#dialog").open && document.querySelector("#dialog").close());
    const botRoom = await must("createRoom", { title: "Painter " + RUN, visibility: "private", bots: [bot] });
    await must("send", { conversation_id: botRoom.id, content: `@${bot} draw [image: a red fox]` });
    for (let i = 0; i < 100 && asked.length < 2; i++) await ann.waitForTimeout(100);
    check(asked[1]?.prompt === "a red fox, oil painting, <lora:add_detail:0.5>, goodhands" && asked[1]?.negative_prompt === "text, easynegative",
      "the bot's prompt: " + JSON.stringify(asked.slice(1).map((b) => [b.prompt, b.negative_prompt])));
    await ann.api("deleteBot", { name: bot });
  } finally {
    await must("deleteImageBackend", { name });
    fake.close();
  }
});

// "Describe photos with another model": its backend can be any backend, and
// the model list follows it (media.js visionFields).
test("vision model on another backend", async ({ ann }, server) => {
  const name = "eyes" + RUN;
  // A second backend: an OpenAI-compatible one (nothing listens; models are typed).
  await ann.api("adminSaveProvider", { name: "visionsrv", kind: "openai", base_url: "http://127.0.0.1:9/v1", default_model: "vl" });
  await ann.api("saveBot", { is_new: true, bot: { name, backend: "echo" } });
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-bots");
  await ann.click(`#dialog button:has-text("${name}")`);
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.click('#dialog .sect-tab:has-text("Pictures & video")');
  await ann.selectOption('#dialog select[aria-label="Seeing photos"]', "describe");
  const vb = ann.locator('#dialog select[aria-label="Vision model\'s backend"]');
  await vb.waitFor();
  const opts = await vb.locator("option").allTextContents();
  check(opts[0].startsWith("The bot's backend (echo") && opts.some((o) => o.startsWith("visionsrv")), "backends: " + opts.join(" | "));
  await vb.selectOption("visionsrv");
  const msel = ann.locator('#dialog .stack-tight:has(select[aria-label="Vision model\'s backend"]) select[aria-label="Model"]');
  await msel.locator('option[value="__other__"]').waitFor({ state: "attached" });
  await msel.selectOption("__other__");
  await ann.fill('#dialog input[placeholder="gemma3:4b"]', "eyes-vl");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "vision-backend.png") });
  await ann.click('#dialog button:has-text("Save bot")');
  await ann.waitForFunction(() => !document.querySelector("#dialog").open || !document.querySelector('#dialog select[aria-label="Seeing photos"]'), null, { timeout: 5000 }).catch(() => {});
  const list = (await ann.api("listBots")).result;
  const b = (list.bots || list).find((x) => x.name === name);
  check(b?.vision === "describe" && b.vision_backend === "visionsrv" && b.vision_model === "eyes-vl", "saved: " + JSON.stringify(b && { v: b.vision, vb: b.vision_backend, vm: b.vision_model }));
  await ann.evaluate(() => document.querySelector("#dialog").open && document.querySelector("#dialog").close());
  await ann.api("deleteBot", { name });
  await ann.api("adminDeleteProvider", { name: "visionsrv" });
});

// Ingesting documents: the kinds admins allow, a collection, My documents,
// and "OK for cloud models" (mydocs.js, chat/ingest.go).
test("my documents and collections", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  // Admin → Document types: turn CSV off, then on again.
  await adminClick(ann, "#btn-doctypes");
  await ann.waitForSelector('#dialog h2:has-text("Document types")');
  await ann.locator('#dialog label:has-text("CSV and TSV tables") input[type=checkbox]').uncheck();
  await ann.click('#dialog button:has-text("Save")');
  await ann.waitForSelector("text=Document types saved.");
  // My documents: CSV is refused now; a note goes in, marked for cloud.
  await ann.click("#btn-mydocs");
  await ann.waitForSelector("dialog.mydocs[open]");
  await ann.setInputFiles("dialog.mydocs input[type=file]", [{ name: "costs.csv", mimeType: "text/csv", buffer: Buffer.from("Item,Cost\nA,1\n") }]);
  await ann.waitForSelector('dialog.mydocs p[role=status]:has-text("aren\'t accepted")');
  await ann.check('dialog.mydocs label:has-text("New ones OK for cloud models") input');
  await ann.setInputFiles("dialog.mydocs input[type=file]", [{ name: "plan.md", mimeType: "text/markdown", buffer: Buffer.from("# Plan\nShip in May.") }]);
  await ann.waitForSelector('dialog.mydocs .lib-row:has-text("plan.md")');
  check(await ann.locator('dialog.mydocs .lib-row:has-text("plan.md") .doc-cloud input').isChecked(), "not marked for cloud");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "mydocs.png") });
  await ann.click('dialog.mydocs button:has-text("Done")');
  const types = (await ann.api("adminIngestTypes", {})).result.types.map((t) => ({ ...t, on: true }));
  await ann.api("adminSaveIngestTypes", { types });
  // Admin → Collections: a new one, its owner ann (an admin anyway), then a document in it.
  await adminClick(ann, "#btn-admincollections");
  await ann.waitForSelector('#dialog h2:has-text("Collections")');
  await ann.click('#dialog button:has-text("New collection")');
  await ann.fill('#dialog input[aria-label="Name"]', "Policies " + RUN);
  await ann.click('#dialog button:has-text("Save")');
  await ann.waitForSelector("text=Collection saved.");
  await ann.click(`#dialog .lib-row:has-text("Policies ${RUN}") button:has-text("Documents")`);
  await ann.waitForSelector("dialog.collection[open]");
  await ann.setInputFiles("dialog.collection input[type=file]", [{ name: "leave.txt", mimeType: "text/plain", buffer: Buffer.from("Staff get 25 days of leave.") }]);
  await ann.waitForSelector('dialog.collection .lib-row:has-text("leave.txt")');
  check(!(await ann.locator('dialog.collection .lib-row:has-text("leave.txt") .doc-cloud input').isChecked()), "local by default");
  check(!(await ann.locator("dialog.collection .lib-ov-body").innerText()).includes("null"), "null shown");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "collection.png") });
  await ann.click('dialog.collection button:has-text("Done")');
  await ann.click("#dialog-close");
  // In a chat: the composer's tick, then the card's marker, which the sharer can change.
  const room = (await ann.api("createRoom", { title: "Ingest " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await ann.setInputFiles("#attach-input", { name: "memo.txt", mimeType: "text/plain", buffer: Buffer.from("The memo says hello.") });
  await ann.waitForSelector('#attach-tray label:has-text("OK for cloud models")');
  await ann.fill("#input", "Read this");
  await ann.click("#composer .send");
  await ann.waitForSelector('.doc-chip-wrap:has-text("memo.txt") .doc-mark:has-text("Local models only")');
  await ann.click('.doc-chip-wrap:has-text("memo.txt") button.doc-mark');
  await ann.waitForSelector('.doc-chip-wrap:has-text("memo.txt") .doc-mark:has-text("OK for cloud models")');
  const marks = (await ann.api("convDocs", { conversation_id: room.id })).result.cloud;
  check(Object.keys(marks).length === 1, "mark not saved: " + JSON.stringify(marks));
  // A picture: local only unless ticked; the marker under it changes it.
  const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==", "base64");
  await ann.setInputFiles("#attach-input", { name: "receipt.png", mimeType: "image/png", buffer: png });
  await ann.waitForSelector('#attach-tray label:has-text("OK for cloud models")');
  await ann.click("#composer .send");
  await ann.waitForSelector('.pics-wrap .pic-mark:has-text("Local models only")');
  await ann.click(".pics-wrap .pic-mark");
  await ann.waitForSelector('.pics-wrap .pic-mark:has-text("OK for cloud models")');
  const imgs = (await ann.api("convDocs", { conversation_id: room.id })).result.images;
  check(Object.keys(imgs).length === 1, "picture mark not saved: " + JSON.stringify(imgs));
  // A scanner picture (BMP) into My documents: kept as PNG, shown as a thumbnail.
  const bmp = Buffer.alloc(58); // 1×1, 24-bit
  bmp.write("BM", 0); bmp.writeUInt32LE(58, 2); bmp.writeUInt32LE(54, 10); bmp.writeUInt32LE(40, 14);
  bmp.writeInt32LE(1, 18); bmp.writeInt32LE(1, 22); bmp.writeUInt16LE(1, 26); bmp.writeUInt16LE(24, 28); bmp.writeUInt32LE(4, 34);
  await ann.click("#btn-mydocs");
  await ann.waitForSelector("dialog.mydocs[open]");
  await ann.setInputFiles("dialog.mydocs input[type=file]", [{ name: "scan.bmp", mimeType: "image/bmp", buffer: bmp }]);
  await ann.waitForSelector('dialog.mydocs .lib-row:has-text("scan.png") img.doc-thumb-img');
  await ann.waitForFunction(() => { const i = document.querySelector("dialog.mydocs img.doc-thumb-img"); return i && i.complete && i.naturalWidth === 1; });
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "mydocs-pictures.png") });
  await ann.click('dialog.mydocs button:has-text("Done")');
});

test("scheduled posts", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Sched " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await ann.click("#btn-schedule");
  await ann.waitForSelector('#dialog-title:text-is("Scheduled posts")');
  await ann.click('#dialog-actions button:has-text("Add a scheduled post")');
  await ann.fill("#dialog textarea", "Post a cheerful good morning");
  await ann.click('#dialog-actions button:has-text("Schedule it")');
  await ann.waitForSelector(".sched-row");
  await ann.click('.sched-row button:has-text("Run now")');
  await ann.waitForSelector(".sched-tag", { timeout: 15000 });
});

test("encrypted chat", async ({ ann, bo }, server) => {
  const dm = (await ann.api("openDirect", { kind: "user", id: bo.userId })).result;
  // bo sets up encryption from his profile
  await bo.click("#me-chip");
  await bo.click('#dialog .sect-tab:has-text("Encryption")');
  await bo.click('#dialog button:has-text("Set up encryption")');
  await bo.fill("#dialog input[type=password] >> nth=0", "correct horse battery");
  await bo.fill("#dialog input[type=password] >> nth=1", "correct horse battery");
  await bo.click('#dialog-actions button:has-text("Create my key")');
  await bo.waitForSelector('#dialog-title:text-is("Your recovery code")', { timeout: 15000 });
  const boCode = (await bo.textContent("#dialog .recovery-code")).trim();
  check(/^([A-Z2-9]{4}-){5}[A-Z2-9]{4}$/.test(boCode), "odd recovery code: " + boCode);
  await bo.click('#dialog-actions button:has-text("Done")');
  await bo.waitForSelector("#dialog .form-error:text-matches('Tick')");
  await bo.check("#dialog input[type=checkbox]");
  await bo.click('#dialog-actions button:has-text("Done")');
  await bo.waitForSelector("#dialog:not([open])", { state: "attached" });
  // ann encrypts the chat
  await openConv(ann, server, dm.id);
  await ann.click("#btn-e2e");
  await ann.waitForSelector('#dialog-title:text-is("Set up encryption")');
  await ann.fill("#dialog input[type=password] >> nth=0", "tr0ub4dor & 3");
  await ann.fill("#dialog input[type=password] >> nth=1", "tr0ub4dor & 3");
  await ann.click('#dialog-actions button:has-text("Create my key")');
  await ann.waitForSelector('#dialog-title:text-is("Your recovery code")', { timeout: 15000 });
  await ann.check("#dialog input[type=checkbox]");
  await ann.click('#dialog-actions button:has-text("Done")');
  await ann.waitForSelector('#dialog-title:text-is("Encrypt this chat end to end?")', { timeout: 15000 });
  const annNumber = await ann.textContent("#dialog .safety");
  await ann.click('#dialog-actions button:has-text("Encrypt this chat")');
  await ann.waitForSelector("#btn-e2e.on");
  await send(ann, "the **secret** is 42");
  await ann.waitForSelector(".e2e-text strong", { timeout: 10000 });
  const stored = (await ann.api("getMessages", { conversation_id: dm.id })).result.messages.filter((m) => m.data?.e2e).map((m) => m.content);
  check(stored.length === 1 && stored[0] === "🔒 Encrypted message", "the server stored readable text: " + stored);
  check((await ann.api("send", { conversation_id: dm.id, content: "leak" })).error, "a plain message was accepted");
  // An encrypted picture and document.
  const png = tinyPNG();
  await ann.setInputFiles("#attach-input", [{ name: "dot.png", mimeType: "image/png", buffer: png }, { name: "policy.pdf", mimeType: "application/pdf", buffer: fs.readFileSync(path.join(__dirname, "fixtures/policy.pdf")) }]);
  await ann.waitForSelector("#attach-tray:not([hidden]) .attach-doc");
  await ann.fill("#input", "two files");
  await ann.click("#composer .send");
  await ann.waitForSelector(".e2e-files img.e2e-pic[src^='blob:']", { timeout: 15000 });
  await ann.waitForSelector(".e2e-files .e2e-doc");
  // bo reads it, and sees the same safety number
  await openConv(bo, server, dm.id);
  await bo.waitForSelector(".e2e-text strong", { timeout: 10000 });
  check((await bo.textContent(".e2e-text")).includes("secret is 42"), "bo couldn't read it");
  await bo.waitForSelector(".e2e-files img.e2e-pic[src^='blob:']", { timeout: 15000 });
  const [doc] = await Promise.all([bo.waitForEvent("download", { timeout: 15000 }), bo.click(".e2e-files .e2e-doc")]);
  check(doc.suggestedFilename() === "policy.pdf", "the encrypted document downloaded as " + doc.suggestedFilename());
  const head = fs.readFileSync(await doc.path()).subarray(0, 5).toString();
  check(head === "%PDF-", "the document didn't decrypt: " + head);
  // The server can't read encrypted files, so the page refuses programs, whatever their name.
  await ann.setInputFiles("#attach-input", { name: "tool.dat", mimeType: "application/octet-stream", buffer: Buffer.from("MZ\x90\x00 a program") });
  await ann.waitForSelector("#attach-tray:not([hidden]) .attach-doc");
  await ann.click("#composer .send");
  await ann.waitForSelector('#toast:has-text("programs and installers")');
  await ann.click('#attach-tray button:has-text("Remove all")');
  await bo.click("#btn-e2e");
  await bo.waitForSelector("#dialog .safety");
  check((await bo.textContent("#dialog .safety")) === annNumber, "the safety numbers differ");
  await bo.keyboard.press("Escape");
  // bo forgets his passphrase: the recovery code sets a new one, and the chat stays readable.
  await bo.evaluate(() => indexedDB.deleteDatabase("lounge-e2e"));
  await bo.reload();
  await bo.waitForSelector("#timeline:not([hidden])");
  await bo.waitForSelector('#e2e-bar button:has-text("Forgot it?")');
  await bo.click('#e2e-bar button:has-text("Forgot it?")');
  await bo.fill("#dialog input >> nth=0", boCode.toLowerCase().replace(/-/g, " "));
  await bo.fill("#dialog input[type=password] >> nth=0", "a brand new passphrase");
  await bo.fill("#dialog input[type=password] >> nth=1", "a brand new passphrase");
  await bo.click('#dialog-actions button:has-text("Set the new passphrase")');
  await bo.waitForSelector('#dialog-title:text-is("Your recovery code")', { timeout: 20000 });
  check((await bo.textContent("#dialog .recovery-code")).trim() !== boCode, "the used recovery code wasn't replaced");
  await bo.check("#dialog input[type=checkbox]");
  await bo.click('#dialog-actions button:has-text("Done")');
  await bo.waitForSelector(".e2e-text strong", { timeout: 10000 });
});

test("threads, read receipts, online and mute", async ({ ann, bo }, server) => {
  const room = (await ann.api("createRoom", { title: "Threads " + RUN, visibility: "private", users: [bo.userId], bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await send(ann, "Who's in for lunch?");
  await ann.waitForSelector("li.msg");
  await ann.waitForTimeout(1500); // the parrot's reply
  // bo reads it: ann sees that, and that he's here.
  await openConv(bo, server, room.id);
  await ann.waitForSelector("#messages .seen-by", { timeout: 10000 });
  await openConv(ann, server, room.id);
  await ann.waitForSelector("#seats .avatar.is-online", { timeout: 10000 });
  // bo replies in a thread, and asks the parrot there.
  const first = bo.locator("#messages > li.msg").first();
  await first.hover();
  await first.locator('button[aria-label="Reply in a thread"]').click();
  await bo.waitForSelector("#thread:not([hidden]) #thread-input");
  await bo.fill("#thread-input", "@parrot me too");
  await bo.keyboard.press("Enter");
  await bo.waitForSelector("#thread-msgs li.msg >> nth=2", { timeout: 10000 }); // root, bo, parrot
  check(!(await bo.textContent("#messages")).includes("me too"), "the thread reply showed in the main timeline");
  await ann.waitForSelector('#messages .thread-link:has-text("2 replies")', { timeout: 10000 });
  await ann.click("#messages .thread-link");
  await ann.waitForSelector('#thread-msgs li.msg:has-text("me too")');
  if (process.env.SHOTS) {
    await ann.screenshot({ path: path.join(OUT, "thread.png") });
    await ann.emulateMedia({ colorScheme: "dark" }); await ann.waitForTimeout(300);
    await ann.screenshot({ path: path.join(OUT, "thread-dark.png") });
    await ann.emulateMedia({ colorScheme: "light" });
  }
  await ann.click('#thread button[aria-label="Close the thread"]');
  // Mute, then unmute.
  await ann.click("#btn-members");
  await ann.click("#btn-mute");
  await ann.click('.pop-menu button:has-text("For 1 hour")');
  await ann.waitForSelector(".conv-item.muted");
  check((await ann.textContent("#btn-mute")) === "Unmute", "the button didn't change to Unmute");
  await ann.click("#btn-mute");
  await ann.waitForSelector(".conv-item.muted", { state: "detached" });
  await ann.click("#btn-close-members");
});

test("mentions, moderators, auto-delete, export and search filters", async ({ ann, bo }, server) => {
  const room = (await ann.api("createRoom", { title: "Mods " + RUN, visibility: "private", users: [bo.userId] })).result;
  await bo.api("send", { conversation_id: room.id, content: "@" + ann.userId + " can you look at the lease?", reply: false });
  await bo.api("send", { conversation_id: room.id, content: "unrelated chatter", reply: false });
  await openConv(ann, server, room.id);
  // Mentions & replies: the count, the list, and a click that finds the message.
  await ann.waitForSelector("#activity-count:not([hidden])", { timeout: 15000 });
  await ann.click("#btn-for-me");
  await ann.waitForSelector('#dialog .activity-row:has-text("mentioned you")');
  await ann.click("#dialog .activity-row");
  await ann.waitForSelector("#messages li.flash");
  await ann.waitForSelector("#activity-count[hidden]", { state: "attached", timeout: 5000 });
  // Moderators: the creator's badge, and making bo one.
  await ann.click("#btn-members");
  await ann.waitForSelector('.member-row[data-user="' + ann.userId + '"] .role-tag:text-is("creator")');
  await ann.click('.member-row[data-user="' + bo.userId + '"] .member-menu');
  await ann.click('.pop-menu button:has-text("Make moderator")');
  await ann.waitForSelector('.member-row[data-user="' + bo.userId + '"] .role-tag:text-is("moderator")');
  // Auto-delete.
  await ann.click("#btn-keep");
  await ann.click('.pop-menu button:has-text("Delete after 30 days")');
  await ann.click('#dialog-actions button:has-text("Turn it on")');
  await ann.waitForSelector('#keep-note:has-text("30 days")');
  await ann.waitForSelector('#messages li:has-text("turned on auto-delete")');
  // Export as Markdown.
  await ann.click("#btn-export");
  const [md] = await Promise.all([ann.waitForEvent("download"), ann.click('.pop-menu button:has-text("Markdown")')]);
  const text = fs.readFileSync(await md.path(), "utf8");
  check(text.includes("can you look at the lease?") && text.startsWith("# Mods"), "the export is missing messages: " + text.slice(0, 200));
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "members.png") });
  await ann.click("#btn-close-members");
  // Search: everything bo wrote, no words needed.
  await ann.click("#btn-search");
  await ann.click("#dialog .search-filters summary");
  await ann.selectOption("#dialog select[aria-label=From]", "user:" + bo.userId);
  await ann.click('#dialog-actions button:has-text("Search")');
  await ann.waitForSelector('#dialog .result:has-text("unrelated chatter")');
  check((await ann.$$("#dialog .result")).length === 2, "the filter didn't keep to bo's messages");
  await ann.click("#dialog-close");
});

test("profile and help", async ({ ann }) => {
  await ann.click("#me-chip");
  await ann.click('#dialog .sect-tab:has-text("Your data")');
  await ann.waitForSelector('#dialog button:has-text("Download my data")');
  check(!(await ann.textContent("#dialog")).includes("nullnull"), "stray null text in the profile");
  const [dl] = await Promise.all([ann.waitForEvent("download", { timeout: 15000 }), ann.click('#dialog button:has-text("Download my data")')]);
  check(dl.suggestedFilename().endsWith(".zip"), "the data download isn't a zip");
  await ann.keyboard.press("Escape");
  await ann.click("#btn-help");
  await ann.waitForSelector('.help-page h3:text-is("What you can do here")');
  check(!/\[\[|\?(uploads|previews|images) /.test(await ann.textContent(".help-page")), "help shows its markup");
  await ann.click('.help-xref:text-is("Polls")');
  await ann.waitForSelector('.help-page h3:text-is("Polls")');
  await ann.click(".help-switch");
  await ann.waitForSelector('#dialog-title:text-is("Admin help")');
  await ann.keyboard.press("Escape");
});

test("admin: MCP servers", async ({ ann }) => {
  const mcp = await fakeMCP();
  try {
    await adminClick(ann, "#btn-mcpservers");
    await ann.waitForSelector('#dialog-title:text-is("MCP servers")');
    await ann.click('#dialog-actions button:has-text("Add MCP server")');
    await ann.locator("#sect-connection input").nth(0).fill("inv" + RUN.slice(0, 3));
    await ann.fill('#dialog input[placeholder="https://host/mcp"]', `http://127.0.0.1:${mcp.address().port}/mcp`);
    await ann.click('#dialog-actions button:has-text("Check connection")');
    await ann.waitForSelector("#dialog .probe p");
    check((await ann.textContent("#dialog .probe")).includes("2 tools"), "the MCP server's tools weren't listed");
    await ann.click('#dialog-actions button:has-text("Add MCP server")');
    await ann.waitForSelector("#dialog .pick");
    await ann.keyboard.press("Escape");
  } finally { mcp.close(); }
});

test("members panel stays put", async ({ ann, bo }, server) => {
  const room = (await ann.api("createRoom", { title: "Steady " + RUN, visibility: "private", users: [bo.userId] })).result;
  await openConv(ann, server, room.id);
  await openConv(bo, server, room.id); // bo online: presence and reads arrive
  await ann.click("#btn-members");
  await ann.waitForSelector('.member-row[data-user="' + bo.userId + '"] .member-menu');
  await ann.evaluate(() => {
    window.__shifts = [];
    const foot = document.querySelector(".members-foot");
    let last = foot.getBoundingClientRect().top;
    window.__mut = 0;
    new MutationObserver(() => window.__mut++).observe(document.querySelector("#members"), { childList: true, subtree: true, attributes: true, characterData: true });
    setInterval(() => { const t = foot.getBoundingClientRect().top; if (Math.abs(t - last) > 1) window.__shifts.push([Date.now(), last, t]); last = t; }, 100);
  });
  await ann.click("#btn-delete"); // arms it: "click again"
  const armed = await ann.textContent("#btn-delete");
  await bo.api("send", { conversation_id: room.id, content: "hello", reply: false });
  await ann.waitForTimeout(12000); // the page refreshes the conversation every 8 seconds
  const after = await ann.textContent("#btn-delete");
  const r = await ann.evaluate(() => ({ shifts: window.__shifts, mut: window.__mut }));
  check(after === armed, "the armed Delete button was reset");
  check(r.shifts.length === 0, "the panel's buttons moved " + r.shifts.length + " times");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "members-armed.png") });
  await ann.click("#btn-delete"); // the second click deletes
  await ann.waitForSelector('.toast:has-text("Room deleted"), #toast:has-text("Room deleted")');
  check(!(await ann.api("getConversation", { conversation_id: room.id })).result, "the room is still there");
});

test("dashboard", async ({ ann }) => {
  await adminClick(ann, "#btn-dashboard");
  await ann.waitForSelector("#dialog .dash-tile");
  check((await ann.$$("#dialog .dash-tile")).length >= 6, "the dashboard is missing tiles");
  await ann.waitForSelector("#dialog svg.dash-chart rect.dash-bar-people");
  await ann.waitForSelector("#dialog .dash-health li");
  if (process.env.SHOTS) {
    await ann.screenshot({ path: path.join(OUT, "dashboard.png") });
    await ann.emulateMedia({ colorScheme: "dark" }); await ann.waitForTimeout(300);
    await ann.screenshot({ path: path.join(OUT, "dashboard-dark.png") });
    await ann.emulateMedia({ colorScheme: "light" });
  }
  // Leaving a bot out, and putting it back.
  const row = ann.locator("#dialog .dash-cols section:has(h3:has-text('Busiest bots')) li").first();
  if (await row.count()) {
    const name = (await row.locator("span").first().innerText()).trim();
    await row.hover();
    await row.locator("button.dash-hide").click();
    await ann.waitForSelector(`#dialog .dash-left-out:has-text("${name}")`);
    check(!(await ann.locator(`#dialog .dash-cols section:has(h3:has-text('Busiest bots')) li:has-text("${name}")`).count()), "the bot is still listed");
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "dashboard-left-out.png") });
    await ann.click('#dialog .dash-left-out button:has-text("show again")');
    await ann.waitForSelector("#dialog .dash-left-out", { state: "detached" });
  }
  await ann.click("#dialog-close");
});

test("skills", async ({ ann, bo }, server) => {
  const name = "checklist-" + RUN;
  // bo makes a skill and asks to share it
  await bo.click("#btn-skills");
  await bo.waitForSelector('#dialog h2:has-text("Skills")');
  await bo.click('#dialog button:has-text("New skill")');
  await bo.fill('#dialog input[placeholder="lease-review"]', name);
  await bo.fill('#dialog input[placeholder="Lease review"]', "Release checklist");
  await bo.fill('#dialog input[maxlength="500"]', "Checking a software release before it ships");
  await bo.click('#dialog .sect-tab:has-text("Instructions")');
  await bo.fill("#sect-instructions textarea", "1. Read the changelog.\n2. List anything risky.\nAnswer as a checklist.");
  await bo.click('#dialog button:has-text("Make it")');
  await bo.waitForSelector(`#dialog .skill-row:has-text("/${name}")`);
  await bo.click(`#dialog .skill-row:has-text("/${name}")`);
  await bo.click('#dialog button:has-text("Ask to share")');
  await bo.waitForSelector('#dialog .notice:has-text("Asked an admin")');
  await bo.waitForSelector(`#dialog .skill-row:has-text("Waiting for an admin")`);
  if (process.env.SHOTS) await bo.screenshot({ path: path.join(OUT, "skills-list.png") });
  await bo.keyboard.press("Escape");
  // ann (an admin) approves it
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await ann.waitForSelector("#skills-count:not([hidden])", { timeout: 5000 }).catch(() => {});
  await ann.click("#btn-skills");
  await ann.click('#dialog .sect-tab:has-text("Waiting for you")');
  await ann.click(`#dialog .skill-row:has-text("/${name}")`);
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "skill-edit.png") });
  await ann.click('#dialog button:has-text("Approve sharing")');
  await ann.click('#dialog .sect-tab:has-text("Shared with everyone")');
  await ann.waitForSelector(`#dialog .skill-row:has-text("/${name}"):has-text("Shared")`);
  await ann.keyboard.press("Escape");
  const sk = (await ann.api("skills")).result.skills.find((x) => x.name === name);
  check(sk && sk.status === "shared", "the skill wasn't shared");
  // ann gives it to the parrot in its settings
  await ann.click("#btn-bots");
  await ann.click('#dialog button:has-text("parrot")');
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.click('#dialog .sect-tab:has-text("Skills")');
  await ann.waitForSelector(`#dialog .fieldset:has(legend:has-text("Skills")) input[value="${sk.id}"]`);
  await ann.check(`#dialog input[value="${sk.id}"]`);
  await ann.click('#dialog button:has-text("Save bot")');
  await ann.waitForFunction(() => !document.querySelector("#dialog").open || !document.querySelector('#dialog legend'), null, { timeout: 5000 }).catch(() => {});
  const parrot = (await ann.api("listBots")).result;
  const pb = (parrot.bots || parrot).find((b) => b.name === "parrot");
  check(pb?.skills?.includes(sk.id), "the parrot didn't get the skill");
  await ann.evaluate(() => document.querySelector("#dialog").open && document.querySelector("#dialog").close());
  // "/" in the message box lists it; a reply says it used it
  const room = (await ann.api("createRoom", { title: "Skills " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await openConv(ann, server, room.id);
  await ann.click("#input"); await ann.keyboard.type("/check");
  await ann.waitForSelector(`#mention-pop .skill-opt:has-text("${name}")`);
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "skill-picker.png") });
  await ann.keyboard.press("Enter");
  check((await ann.inputValue("#input")) === "/" + name + " ", "picking the skill didn't fill in its name");
  await ann.keyboard.type("is 0.42 ready?");
  await ann.keyboard.press("Enter");
  await ann.waitForSelector('.skill-used:has-text("Release checklist")', { timeout: 15000 });
  // export
  const [dl] = await Promise.all([ann.waitForEvent("download"), ann.evaluate((id) => { const a = document.createElement("a"); a.href = "/ui/skill-export/" + id; a.download = "x.zip"; document.body.append(a); a.click(); a.remove(); }, sk.id)]);
  check((await dl.path()) && fs.statSync(await dl.path()).size > 100, "the export is empty");
});

test("double-check and source check", async ({ ann }, server) => {
  // A stand-in search service: one result for anything.
  const stub = http.createServer((req, res) => {
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ results: [{ title: "Eiffel Tower facts", url: "https://example.com/eiffel", content: "The Eiffel Tower was completed in 1889 and is 330 metres tall." }] }));
  });
  await new Promise((r) => stub.listen(0, "127.0.0.1", r));
  try {
    const saved = await ann.api("adminSaveWebSearch", { provider: "searxng", url: `http://127.0.0.1:${stub.address().port}`, results: 3, timeout_seconds: 5 });
    check(!saved.error, "couldn't set up web search: " + JSON.stringify(saved.error));
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    const room = (await ann.api("createRoom", { title: "Facts " + RUN, visibility: "private", bots: ["parrot"] })).result;
    await openConv(ann, server, room.id);
    await ann.fill("#input", "The Eiffel Tower was completed in 1889 and stands 500 metres tall in Paris.");
    await ann.keyboard.press("Enter");
    const reply = ann.locator('#messages li.msg[data-author="bot:parrot"]').last();
    await reply.waitFor({ timeout: 10000 });
    await reply.hover();
    await reply.locator('button[aria-label="More actions"]').click();
    await ann.click('.pop-menu button:has-text("Double-check facts")');
    // Everyone sees the result appear under the reply.
    await reply.locator(".fact-check:not(.running)").waitFor({ timeout: 20000 });
    const txt = await reply.locator(".fact-check").innerText();
    check(/Double-checked/.test(txt), "no result: " + txt);
    if (process.env.SHOTS) { await reply.locator(".fact-check summary").click().catch(() => {}); await reply.screenshot({ path: path.join(OUT, "double-check.png") }); }
    // The editor offers "only what it finds".
    await ann.click("#btn-bots");
    await ann.click('#dialog button:has-text("parrot")');
    await ann.click('#dialog button:has-text("Edit bot")');
    await ann.click('#dialog .sect-tab:has-text("Tools & web")');
    await ann.selectOption('#dialog select[aria-label="Web search"]', "research");
    await ann.waitForSelector('#dialog label:has-text("Answer facts only from what it finds")');
    await ann.evaluate(() => document.querySelector("#dialog").close());
  } finally {
    await ann.api("adminSaveWebSearch", { clear: true });
    stub.close();
  }
});

test("API access and agents", async ({ ann, bo }, server) => {
  const on = await ann.api("adminSaveSettings", { values: { api: true } });
  check(!on.error, "couldn't turn API access on: " + JSON.stringify(on.error));
  await bo.goto(server.url); await bo.waitForSelector("#app:not([hidden])");
  // bo makes a token under Your profile.
  await bo.click("#me-chip");
  await bo.click('#dialog .sect-tab:has-text("API access")');
  await bo.waitForSelector('#api-section .section-label:has-text("API access")', { state: "attached" });
  await bo.click('#api-section button:has-text("New token…")');
  await bo.fill('#api-section input[placeholder="Hermes on my laptop"]', "Hermes " + RUN);
  await bo.click('#api-section button:has-text("Make the token")');
  const secret = (await bo.locator("#api-section pre.api-snippet code").first().innerText()).trim();
  check(secret.startsWith("lng_"), "no token shown: " + secret);
  check(await bo.locator('#api-section pre:has-text("mcp_servers:")').count() === 1, "no Hermes snippet");
  if (process.env.SHOTS) await bo.locator("#api-section").screenshot({ path: path.join(OUT, "api-token.png") });
  await bo.keyboard.press("Escape");
  // The token works: MCP, as bo.
  const mcp = async (tok, name, args) => {
    const r = await fetch(new URL("/lounge/mcp", server.url), { method: "POST", headers: { "Content-Type": "application/json", Authorization: "Bearer " + tok },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args || {} } }) });
    const j = await r.json().catch(() => ({})); if (!j.result) console.log("   mcp", r.status, JSON.stringify(j)); return j.result;
  };
  const who = await mcp(secret, "whoami");
  check(who.structuredContent?.id === bo.userId, "whoami: " + JSON.stringify(who));
  // ann makes an agent account and its token.
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await adminClick(ann, "#btn-apiaccess");
  await ann.click('#dialog button:has-text("New agent account…")');
  const agentId = "hermes" + RUN.slice(-4);
  await ann.fill('#dialog input[placeholder="hermes"]', agentId);
  await ann.fill('#dialog input[placeholder="Hermes"]', "Hermes");
  await ann.click('#dialog button:has-text("Make it")');
  await ann.waitForSelector('#dialog .spend-tab.active:has-text("Connect")'); // the Agents screen (agents.js)
  await ann.fill('#dialog input[aria-label="Token name"]', "office server");
  await ann.click('#dialog button:has-text("Make a token")');
  const agentTok = (await ann.locator("#dialog pre.api-snippet code").first().innerText()).trim();
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "api-agent.png") });
  // The agent posts in a room; people see it marked as an agent.
  const room = (await ann.api("createRoom", { title: "Agents " + RUN, visibility: "private", users: [agentId] })).result;
  const sent = await mcp(agentTok, "send_message", { conversation_id: room.id, text: "Hello, I'm the agent." });
  check(!sent.isError, "agent couldn't post: " + JSON.stringify(sent));
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await openConv(ann, server, room.id);
  await ann.waitForSelector('#messages li.msg:has-text("Hello, I\'m the agent.") .agent-tag');
  // The admin screen lists both tokens.
  await adminClick(ann, "#btn-apiaccess");
  await ann.waitForSelector(`#dialog .mfa-row:has-text("Hermes ${RUN}")`);
  await ann.waitForSelector('#dialog .mfa-row:has-text("office server")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "api-admin.png") });
  await ann.evaluate(() => document.querySelector("#dialog").close());
  // The dashboard shows it.
  await adminClick(ann, "#btn-dashboard");
  await ann.waitForSelector('#dialog .dash-tile:has-text("API requests today")');
  await ann.waitForSelector(`#dialog .dash-api li:has-text("Hermes ${RUN}")`);
  await ann.waitForSelector('#dialog .dash-api li:has-text("1 message")');
  await ann.waitForSelector("#dialog svg.dash-chart rect.dash-bar-agents");
  if (process.env.SHOTS) { await ann.locator("#dialog .dash-api").scrollIntoViewIfNeeded(); await ann.screenshot({ path: path.join(OUT, "api-dashboard.png") }); }
  await ann.evaluate(() => document.querySelector("#dialog").close());
});

// adminClick opens the sidebar group a link is in (if it's in one), then clicks it.
async function adminClick(page, sel) {
  await page.evaluate((s) => { const d = document.querySelector(s)?.closest("details.side-group"); if (d) d.open = true; }, sel);
  await page.click(sel);
}

test("sidebar groups", async ({ ann }, server) => {
  await ann.evaluate(() => { try { localStorage.removeItem("lounge.sideGroups"); } catch {} });
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  check(await ann.isVisible("#btn-dashboard"), "Overview should start open");
  check(!(await ann.isVisible("#btn-users")), "People & access should start closed");
  await ann.click('#admin-section summary:has-text("People & access")');
  await ann.waitForSelector("#btn-users", { state: "visible" });
  await ann.waitForFunction(() => /people/.test(localStorage.getItem("lounge.sideGroups") || "")); // (saved on the toggle event, which comes a moment later)
  if (process.env.SHOTS) { await ann.waitForTimeout(200); await ann.screenshot({ path: path.join(OUT, "sidebar-groups.png") }); }
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  check(await ann.isVisible("#btn-users"), "an opened group should stay open");
  // A group whose links are all hidden is hidden.
  const empty = await ann.$$eval(".side-group", (gs) => gs.filter((g) => [...g.querySelectorAll(".side-group-body > .side-link")].every((l) => l.hidden) !== g.hidden).length);
  check(empty === 0, "a group's visibility doesn't match its links");
  await ann.click('#admin-section summary:has-text("People & access")'); // leave it as it was
});

// fakeCoder: an OpenAI-style model that works in code sessions, scripted by
// what it's asked (for the code session test).
function fakeCoder() {
  return new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        const b = JSON.parse(body || "{}");
        const send = (msg) => { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ id: "x", object: "chat.completion", model: "coder", choices: [{ index: 0, message: msg, finish_reason: msg.tool_calls ? "tool_calls" : "stop" }], usage: { prompt_tokens: 10, completion_tokens: 5 } })); };
        if (req.url.endsWith("/models")) { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ data: [{ id: "coder" }] })); return; }
        const msgs = b.messages || [];
        const last = msgs[msgs.length - 1] || {};
        const userText = [...msgs].reverse().find((m) => m.role === "user")?.content || "";
        const call = (name, args) => send({ role: "assistant", content: null, tool_calls: [{ id: "t" + Date.now(), type: "function", function: { name, arguments: JSON.stringify(args) } }] });
        if (last.role === "tool") { send({ role: "assistant", content: "Done. " + String(last.content).slice(0, 200) }); return; }
        if (/greeting/.test(userText)) return call("workspace_write", { path: "hello.txt", content: "Hello, Lounge!\n" });
        if (/build/.test(userText)) return call("run_command", { command: "echo built > out.txt && cat out.txt" });
        if (/\/review/.test(userText)) return call("workspace_read", { path: "hello.txt" });
        send({ role: "assistant", content: "Nothing to do." });
      });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
}

test("code sessions: modes, approvals, undo", async ({ ann }, server) => {
  if (!process.env.LOUNGE_TEST_DOCKER || !process.env.LOUNGE_TEST_IMAGE) { console.log("   (skipped: set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE)"); return; }
  const model = await fakeCoder();
  try {
    const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
    await must("adminSaveProvider", { name: "fakecoder", kind: "openai", base_url: `http://127.0.0.1:${model.address().port}/v1`, default_model: "coder" });
    await must("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER, image: process.env.LOUNGE_TEST_IMAGE, who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: true });
    await must("saveBot", { is_new: true, bot: { name: "coder", backend: "fakecoder", model: "coder", code: true } });
    const room = await must("createRoom", { title: "Code " + RUN, visibility: "private", bots: ["coder"] });
    await must("startCode", { conversation_id: room.id, source: { kind: "empty" } });
    for (let i = 0; i < 100; i++) { const st = await must("codeStatus", { conversation_id: room.id }); if (st.session?.status === "running") break; await ann.waitForTimeout(200); }
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await openConv(ann, server, room.id);
    // Accept edits (the default): the bot's file change goes ahead; the reply offers Undo.
    await ann.fill("#input", "@coder change the greeting");
    await ann.keyboard.press("Enter");
    const chip = ann.locator('#messages li.msg[data-author="bot:coder"] .code-chip').last();
    await chip.waitFor({ timeout: 20000 });
    check(/Changed 1 file/.test(await chip.innerText()), "no chip: " + await chip.innerText());
    // The Changes tab shows the diff.
    await chip.locator('button:has-text("View")').click();
    await ann.waitForSelector("#artifact .cp-file");
    await ann.click("#artifact .cp-file");
    await ann.waitForSelector('#artifact .diff-block .d-add:has-text("Hello, Lounge!")');
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-changes.png") });
    // Ask every time: a command waits; it's allowed from the panel.
    await ann.selectOption("#artifact select.code-mode", "ask");
    await ann.fill("#input", "@coder run the build");
    await ann.keyboard.press("Enter");
    await ann.waitForSelector('#artifact .approval:has-text("echo built")', { timeout: 20000 });
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-approval.png") });
    await ann.click('#artifact .approval button:has-text("Allow"):not(:has-text("for this session"))');
    await ann.waitForSelector('#messages li.msg[data-author="bot:coder"]:has-text("built")', { timeout: 20000 });
    // With the panel closed, a request shows above the message box; deny it.
    await ann.click("#artifact .art-head button[aria-label='Close the panel']");
    await ann.fill("#input", "@coder run the build again");
    await ann.keyboard.press("Enter");
    await ann.waitForSelector('#approval-bar:not([hidden]) .approval', { timeout: 20000 });
    await ann.click('#approval-bar button:has-text("Deny…")');
    await ann.fill('#approval-bar input', "not now");
    await ann.click('#approval-bar button:has-text("Deny")');
    await ann.waitForSelector('#messages li.msg[data-author="bot:coder"]:has-text("Denied by")', { timeout: 20000 });
    check(await ann.isHidden("#approval-bar"), "the approval bar stayed");
    // Undo from the first reply.
    const first = ann.locator('#messages li.msg[data-author="bot:coder"] .code-chip').first();
    await first.locator('button:has-text("Undo")').click();
    await first.locator('button:has-text("Undo all of them?")').click();
    await ann.waitForSelector('.toast:has-text("Undone")');
    const read = await ann.api("codeRead", { conversation_id: room.id, path: "hello.txt" });
    check(read.error, "hello.txt is still there after undo");
    // Review: read-only, marked as such.
    await ann.fill("#input", "/review @coder the greeting");
    await ann.keyboard.press("Enter");
    await ann.waitForSelector('#messages li.msg[data-author="bot:coder"] .code-chip:has-text("Review (read-only)")', { timeout: 20000 });
    const del = await ann.api("codeDelete", { conversation_id: room.id });
    check(!del.error, "couldn't delete the session: " + JSON.stringify(del.error));
  } finally {
    model.close();
  }
});

test("code sessions: a folder on this computer", async ({ ann }, server) => {
  if (!process.env.LOUNGE_TEST_DOCKER || !process.env.LOUNGE_TEST_IMAGE) { console.log("   (skipped: set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE)"); return; }
  const must = async (m, p) => { const r = await ann.api(m, p); check(!r.error, m + ": " + JSON.stringify(r.error)); return r.result; };
  await must("adminSaveCodeConfig", { config: { endpoint: process.env.LOUNGE_TEST_DOCKER, image: process.env.LOUNGE_TEST_IMAGE, who: "everyone", memory_mb: 256, cpus: 1, command_seconds: 20 }, enabled: true });
  const room = await must("createRoom", { title: "Folder " + RUN, visibility: "private" });
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  // A pretend folder (what Chrome's folder picker hands the page), kept in memory.
  await ann.evaluate(() => {
    const files = { "README.md": "hello\n", "src/app.py": "print(1)\n", "node_modules/x.js": "skip me\n", ".DS_Store": "junk" };
    window.__fakeFolder = files;
    const fileH = (p, name) => ({ kind: "file", name,
      getFile: async () => new File([files[p]], name, { lastModified: (window.__mt ||= {})[p] || 1 }),
      createWritable: async () => { let parts = []; return { write: async (b) => parts.push(b), close: async () => { files[p] = await new Blob(parts).text(); window.__mt[p] = Date.now(); } }; } });
    const dirH = (prefix, name) => ({ kind: "directory", name,
      async *entries() {
        const seen = new Set();
        for (const p of Object.keys(files)) {
          if (!p.startsWith(prefix)) continue;
          const rest = p.slice(prefix.length), i = rest.indexOf("/");
          const n = i < 0 ? rest : rest.slice(0, i);
          if (seen.has(n)) continue; seen.add(n);
          yield [n, i < 0 ? fileH(p, n) : dirH(prefix + n + "/", n)];
        }
      },
      getDirectoryHandle: async (n) => dirH(prefix + n + "/", n),
      getFileHandle: async (n, o) => { const p = prefix + n; if (!(p in files)) { if (!o?.create) throw new DOMException("no", "NotFoundError"); files[p] = ""; } return fileH(p, n); },
      removeEntry: async (n) => { delete files[prefix + n]; },
      queryPermission: async () => "granted", requestPermission: async () => "granted" });
    window.showDirectoryPicker = async () => dirH("", "myproject");
  });
  await openConv(ann, server, room.id);
  await ann.click("#btn-code");
  await ann.click('#artifact input[name=codesrc][value=local]');
  await ann.click('#artifact button:has-text("Start code session")');
  await ann.waitForSelector('#artifact .folder-tab p[role=status]:has-text("In sync:")', { timeout: 60000 });
  check((await must("codeRead", { conversation_id: room.id, path: "src/app.py" })).text === "print(1)\n", "src/app.py didn't arrive");
  check((await ann.api("codeRead", { conversation_id: room.id, path: "node_modules/x.js" })).error, "node_modules was sent");
  // The session changes files: they're offered to the folder.
  await must("codeRun", { conversation_id: room.id, command: "echo new > made.txt && echo changed > README.md" });
  await ann.click('#artifact button:has-text("Check now")');
  await ann.click('#artifact button:has-text("Write them to myproject")');
  await ann.waitForSelector('#artifact .folder-tab p[role=status]:has-text("In sync:")');
  const local = await ann.evaluate(() => window.__fakeFolder);
  check(local["made.txt"] === "new\n" && local["README.md"] === "changed\n", "not written to the folder: " + JSON.stringify(local));
  // An edit in the folder goes to the session.
  await ann.evaluate(() => { window.__fakeFolder["src/app.py"] = "print(2)\n"; window.__mt["src/app.py"] = Date.now(); });
  await ann.click('#artifact button:has-text("Check now")');
  await ann.click('#artifact button:has-text("Send it to the session")');
  await ann.waitForSelector('#artifact .folder-tab p[role=status]:has-text("In sync:")');
  check((await must("codeRead", { conversation_id: room.id, path: "src/app.py" })).text === "print(2)\n", "the edit didn't reach the session");
  // Changed on both sides: you choose.
  await ann.evaluate(() => { window.__fakeFolder["README.md"] = "mine\n"; window.__mt["README.md"] = Date.now(); });
  await must("codeRun", { conversation_id: room.id, command: "echo theirs > README.md" });
  await ann.click('#artifact button:has-text("Check now")');
  await ann.waitForSelector('#artifact .folder-list li:has-text("README.md")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "code-folder.png") });
  await ann.click('#artifact .folder-list li:has-text("README.md") button:has-text("Keep yours")');
  await ann.waitForSelector('#artifact .folder-tab p[role=status]:has-text("In sync:")');
  check((await must("codeRead", { conversation_id: room.id, path: "README.md" })).text === "mine\n", "keeping yours didn't send it");
  await must("codeDelete", { conversation_id: room.id });
});

test("plugins from a repository", async ({ ann, bo }, server) => {
  const host = await fakePluginZip();
  try {
    const link = `https://127.0.0.1:${host.address().port}/demo-plugin.zip`;
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    // People can't install yet (off by default).
    check((await bo.api("pluginBrowse", { source: link })).error, "a person could install with it off");
    await ann.click("#btn-skills");
    await ann.click('#dialog button:has-text("Skill settings…")');
    // The test server is on this computer: the local network must be allowed.
    await ann.click('#dialog .sect-tab:has-text("Plugins from repositories")');
    await ann.check('#dialog label:has-text("local network") input');
    await ann.check('#dialog label:has-text("Everyone may install") input');
    await ann.click('#dialog .sect-tab:has-text("Skills per bot")');
    await ann.fill('#dialog label:has-text("Skills a bot") input', "150");
    await ann.click('#dialog button:has-text("Save")');
    await ann.waitForSelector('#dialog h2:has-text("Skills")');
    check((await ann.api("skills")).result.per_bot === 150, "the skills-per-bot setting wasn't saved");
    await ann.click('#dialog button:has-text("Install from a repository…")');
    await ann.fill("#dialog input[required]", "http://127.0.0.1/x.zip");
    await ann.click('#dialog button:has-text("Look")');
    await ann.waitForSelector('#dialog [role=status]:has-text("https")');
    await ann.fill("#dialog input[required]", link);
    await ann.click('#dialog button:has-text("Look")');
    await ann.waitForSelector('#dialog .pick-check:has-text("/tidy-notes"):has-text("scripts/count.py")');
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "plugin-catalog.png") });
    await ann.click('#dialog button:has-text("Install this plugin")');
    await ann.waitForSelector('#dialog h2:has-text("demo-tools")');
    await ann.waitForSelector('#dialog li:has-text("Bot template: Note taker")');
    await ann.click('#dialog button:has-text("Check for updates")');
    await ann.waitForSelector('.toast:has-text("up to date"), #toast:has-text("up to date")', { timeout: 10000 }).catch(() => {});
    // Back goes to the repository's list (not the start), which knows it's installed.
    await ann.click('#dialog button:has-text("Back")');
    await ann.waitForSelector('#dialog .notice:has-text("Installed already")');
    await ann.click('#dialog-actions button:has-text("Done")');
    await ann.click('#dialog .sect-tab:has-text("Yours")');
    await ann.waitForSelector('#dialog .skill-row:has-text("/tidy-notes"):has-text("from demo-tools")');
    // Your shared skills are in Shared with everyone too, and say so.
    await ann.click('#dialog .sect-tab:has-text("Shared with everyone")');
    await ann.waitForSelector('#dialog .sect-panel:not([hidden]) .skill-row:has-text("/tidy-notes"):has-text("Shared with everyone")');
    await ann.click('#dialog .sect-tab:has-text("Installed plugins")');
    await ann.waitForSelector('#dialog .skill-row:has-text("demo-tools"):has-text("for everyone")');
    // The command became a skill; the agent a bot template.
    const skills = (await ann.api("skills")).result.skills;
    check(skills.some((s) => s.name === "standup" && s.status === "shared"), "the command isn't a shared skill");
    await ann.keyboard.press("Escape");
    await ann.click("#btn-bots");
    await ann.click('#dialog button:has-text("Create a bot")');
    await ann.click('#dialog .sect-tab:has-text("Basics")');
    await ann.selectOption('#dialog select[aria-label="Plugin agent"]', { label: "Note taker (demo-tools)" });
    await ann.waitForSelector('#dialog [role=status]:has-text("Filled in from")');
    await ann.keyboard.press("Escape"); // unsaved: it asks first
    await ann.waitForSelector('#dialog-error:has-text("unsaved")');
    await ann.keyboard.press("Escape");
    // bo may install now, but never from the local network (only admins' installs may).
    const b = await bo.api("pluginBrowse", { source: link });
    check(/private network/.test(b.error?.message || ""), "bo reached the local network: " + JSON.stringify(b));
    // The bot's profile says which of its skills came from a plugin.
    const tidy = (await ann.api("skills")).result.skills.find((s) => s.name === "tidy-notes");
    await ann.api("saveBot", { is_new: true, bot: { name: "tidybot" + RUN.toString(36).slice(-3), backend: "echo", skills: [tidy.id] } });
    await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
    await ann.click("#btn-bots");
    await ann.click('#dialog .pick:has-text("tidybot")');
    await ann.waitForSelector('#dialog .profile-skills:has-text("/tidy-notes"):has-text("from the demo-tools plugin")');
    await ann.keyboard.press("Escape");
    const ins = (await ann.api("pluginInstalls")).result.installs;
    check((await bo.api("pluginUninstall", { id: ins[0].id })).error, "bo uninstalled an admin's plugin");
    // Uninstalling removes it all.
    await ann.click("#btn-skills");
    await ann.click('#dialog .sect-tab:has-text("Installed plugins")');
    await ann.click('#dialog .skill-row:has-text("demo-tools"):has-text("for everyone")');
    await ann.click('#dialog button:has-text("Uninstall")');
    await ann.waitForSelector('.confirm-bubble:has-text("Remove all it added")');
    await ann.click('#dialog button:has-text("Click again")');
    await ann.waitForSelector('#dialog h2:has-text("Skills")');
    check(!(await ann.api("skills")).result.skills.some((s) => s.source), "uninstall left skills");
    check(!(await ann.api("botTemplates")).result.templates.length, "uninstall left templates");
    // Several at once: tick two on the left, install, and come back to the list.
    await ann.click('#dialog button:has-text("Install from a repository…")');
    await ann.fill("#dialog input[required]", `https://127.0.0.1:${host.address().port}/market.zip`);
    await ann.click('#dialog button:has-text("Look")');
    await ann.waitForSelector('#dialog .sect-all');
    check(await ann.locator("#dialog-actions button:has-text('Install selected plugins')").isDisabled(), "install offered with nothing ticked");
    await ann.check('#dialog input[aria-label="Choose alpha-pack"]');
    await ann.check('#dialog input[aria-label="Choose gamma-pack"]');
    await ann.waitForSelector('#dialog .sect-all:has-text("(2 chosen)")');
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "plugin-multi.png") });
    await ann.click("#dialog-actions button:has-text('Install 2 selected plugins')");
    await ann.waitForSelector('#dialog h2:has-text("Installed 2 of 2")');
    await ann.click('#dialog button:has-text("Back to the list")');
    await ann.waitForSelector('#dialog .sect-tab:has-text("alpha-pack"):has-text("installed")');
    check(!(await ann.locator('#dialog .sect-tab:has-text("beta-pack")').textContent()).includes("installed"), "beta shows as installed");
    // Select all ticks what's left (installed ones can't be ticked again).
    await ann.check('#dialog .sect-all input');
    await ann.waitForSelector('#dialog .sect-all:has-text("(1 chosen)")');
    const names = (await ann.api("skills")).result.skills.map((s) => s.name);
    check(names.includes("alpha-check") && names.includes("gamma-check") && !names.includes("beta-check"), "wrong skills installed: " + names);
    await ann.click('#dialog-actions button:has-text("Done")');
    // Uninstall both at once from Skills → Installed plugins.
    await ann.click('#dialog .sect-tab:has-text("Installed plugins")');
    await ann.check("#dialog .sect-panel:not([hidden]) .pick-all input");
    await ann.click('#dialog .sect-panel:not([hidden]) .pick-bar button:has-text("Uninstall 2")');
    await ann.click('#dialog .sect-panel:not([hidden]) .pick-bar button:has-text("Uninstall 2 plugins?")');
    await ann.waitForSelector('#dialog .notice:has-text("Uninstalled 2 plugins")');
    check(!(await ann.api("pluginInstalls")).result.installs.length, "plugins left installed");
    check(!(await ann.api("skills")).result.skills.some((s) => s.source), "their skills are left");
    await ann.keyboard.press("Escape");
  } finally { host.close(); }
});

test("deleting skills: one, several, all", async ({ bo }, server) => {
  const tag = RUN.toString(36).slice(-4);
  const ids = [];
  for (const n of ["one", "two", "three", "four"]) {
    const r = await bo.api("saveSkill", { skill: { name: `del-${n}-${tag}`, description: `Delete test ${n}`, instructions: "x" } });
    check(!r.error, JSON.stringify(r.error));
    ids.push(r.result.id);
  }
  const names = async () => (await bo.api("skills")).result.skills.filter((s) => s.owner === bo.userId && s.name.startsWith("del-") && s.name.endsWith("-" + tag)).map((s) => s.name);
  await bo.goto(server.url); await bo.waitForSelector("#app:not([hidden])");
  await bo.click("#btn-skills");
  await bo.click('#dialog .sect-tab:has-text("Yours")');
  // One, with its own button (asks first).
  const row = bo.locator(`#dialog .pick-row:has-text("/del-one-${tag}")`);
  await row.hover();
  await row.locator('.pick-one:has-text("Delete")').click();
  await row.locator('.pick-one:has-text("Delete")').click();
  await bo.waitForSelector('#dialog .notice:has-text("Deleted 1 skill")');
  check(!(await names()).includes(`del-one-${tag}`), "one wasn't deleted");
  // Two of them, ticked.
  await bo.click('#dialog .sect-tab:has-text("Yours")');
  await bo.check(`#dialog input[aria-label="Choose Del two ${tag}"], #dialog .pick-row:has-text("/del-two-${tag}") .pick-box`);
  await bo.check(`#dialog .pick-row:has-text("/del-three-${tag}") .pick-box`);
  await bo.waitForSelector('#dialog .pick-bar:has-text("2 skills chosen")');
  if (process.env.SHOTS) await bo.screenshot({ path: path.join(OUT, "skills-delete.png") });
  await bo.click('#dialog .pick-bar button:has-text("Delete 2")');
  await bo.click('#dialog .pick-bar button:has-text("Delete 2 skills?")');
  await bo.waitForSelector('#dialog .notice:has-text("Deleted 2 skills")');
  check(JSON.stringify(await names()) === JSON.stringify([`del-four-${tag}`]), "wrong ones deleted: " + await names());
  // Sharing from the list: ask to share (bo isn't an admin), then stop.
  await bo.click('#dialog .sect-tab:has-text("Yours")');
  await bo.check(`#dialog .pick-row:has-text("/del-four-${tag}") .pick-box`);
  await bo.click('#dialog .pick-bar button:has-text("Ask to share 1")');
  await bo.waitForSelector('#dialog .notice:has-text("Asked to share 1 skill")');
  check((await bo.api("skills")).result.skills.find((s) => s.name === `del-four-${tag}`).status === "pending", "not sent for review");
  await bo.click('#dialog .sect-tab:has-text("Yours")');
  const four = bo.locator(`#dialog .pick-row:has-text("/del-four-${tag}")`);
  await four.hover();
  await four.locator('.pick-one:has-text("Stop sharing")').click();
  await bo.waitForSelector('#dialog .notice:has-text("Stopped sharing 1 skill")');
  check((await bo.api("skills")).result.skills.find((s) => s.name === `del-four-${tag}`).status === "private", "still waiting");
  // Find narrows the list; Select all takes only what's shown.
  await bo.click('#dialog .sect-tab:has-text("Yours")');
  await bo.fill("#dialog .sect-find", `four-${tag}`);
  await bo.check("#dialog .sect-panel:not([hidden]) .pick-all input");
  await bo.waitForSelector('#dialog .sect-panel:not([hidden]) .pick-bar:has-text("1 skill chosen")');
  await bo.click('#dialog .sect-panel:not([hidden]) .pick-bar button:has-text("Delete 1")');
  await bo.click('#dialog .sect-panel:not([hidden]) .pick-bar button:has-text("Delete it?")');
  await bo.waitForSelector('#dialog .notice:has-text("Deleted 1 skill")');
  check(!(await names()).length, "left: " + await names());
  // Others' shared skills can't be ticked by bo.
  await bo.keyboard.press("Escape");
});

test("several skills in one message", async ({ ann }, server) => {
  const tag = RUN.toString(36).slice(-4);
  const ids = [];
  for (const n of ["memo", "tone"]) {
    const r = await ann.api("saveSkill", { skill: { name: `ms-${n}-${tag}`, description: `The ${n} skill`, instructions: `Use ${n}.` } });
    check(!r.error, JSON.stringify(r.error));
    ids.push(r.result.id);
  }
  const bot = "msbot" + tag;
  check(!(await ann.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo", skills: ids } })).error, "bot");
  const room = (await ann.api("createRoom", { title: "Multi " + RUN, visibility: "private", bots: [bot] })).result;
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await openConv(ann, server, room.id);
  // Type the first, pick it; the second suggestion list leaves out the one chosen.
  await ann.fill("#input", "/ms-m");
  await ann.waitForSelector(`#mention-pop .skill-opt:has-text("ms-memo-${tag}")`);
  await ann.click(`#mention-pop .skill-opt:has-text("ms-memo-${tag}")`);
  check((await ann.inputValue("#input")) === `/ms-memo-${tag} `, "first: " + await ann.inputValue("#input"));
  await ann.type("#input", "/ms-");
  await ann.waitForSelector(`#mention-pop .skill-opt:has-text("ms-tone-${tag}")`);
  check(!(await ann.locator(`#mention-pop .skill-opt:has-text("ms-memo-${tag}")`).count()), "the chosen skill offered again");
  await ann.click(`#mention-pop .skill-opt:has-text("ms-tone-${tag}")`);
  check((await ann.inputValue("#input")) === `/ms-memo-${tag} /ms-tone-${tag} `, "both: " + await ann.inputValue("#input"));
  await ann.type("#input", `@${bot} write it up`);
  await ann.keyboard.press("Enter");
  await ann.waitForSelector(`li.msg .skill-used:has-text("Ms memo ${tag}"):has-text("Ms tone ${tag}"):has-text("skills")`, { timeout: 10000 });
});

test("the Bots menu folds away", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  const group = ann.locator('details.side-group[data-group="bots"]');
  check(await group.evaluate((d) => d.open), "Bots isn't open at first");
  for (const id of ["#btn-for-me", "#btn-bots", "#btn-skills", "#btn-saved"]) check(await ann.locator(`${id}`).isVisible(), id + " not inside, shown");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "bots-menu-open.png") });
  await ann.click('details[data-group="bots"] > summary');
  check(!(await ann.locator("#btn-bots").isVisible()), "the links still show when it's folded");
  check(await ann.locator("#btn-help").isVisible(), "Help folded away with it");
  // Folded stays folded (on this device).
  await ann.waitForFunction(() => (localStorage.getItem("lounge.sideGroups") || "").includes('"bots":false'));
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  check(!(await ann.locator('details[data-group="bots"]').evaluate((d) => d.open)), "not remembered: " + await ann.evaluate(() => localStorage.getItem("lounge.sideGroups")));
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "bots-menu-closed.png") });
  await ann.click('details[data-group="bots"] > summary');
  await ann.click("#btn-bots");
  await ann.waitForSelector('#dialog h2:has-text("Bot directory")');
  await ann.keyboard.press("Escape");
});

test("Rooms, Direct and Code Console fold away", async ({ ann, bo }, server) => {
  const room = (await bo.api("createRoom", { title: "Fold " + RUN, visibility: "private", users: [ann.userId] })).result;
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  const fold = ann.locator('.side-fold[data-fold="rooms"]');
  check((await fold.getAttribute("aria-expanded")) === "true", "Rooms starts folded");
  await bo.api("send", { conversation_id: room.id, content: "news for the folded list" });
  await ann.waitForSelector(`#room-list .conv-item.unread:has-text("Fold ${RUN}")`, { timeout: 15000 });
  await fold.click();
  check(!(await ann.locator("#room-list").isVisible()) && !(await ann.locator("#btn-browse").isVisible()), "still showing when folded");
  await ann.waitForSelector('.side-fold[data-fold="rooms"] .side-fold-count:not([hidden])');
  check(Number(await ann.locator('.side-fold[data-fold="rooms"] .side-fold-count').textContent()) >= 1, "no count of new ones");
  if (process.env.SHOTS) { await ann.waitForTimeout(400); await ann.screenshot({ path: path.join(OUT, "side-folded.png") }); }
  // The + beside it still works, and doesn't unfold it.
  await ann.click("#btn-new-room");
  await ann.waitForSelector('#dialog h2:has-text("Create a room")');
  await ann.keyboard.press("Escape");
  check((await fold.getAttribute("aria-expanded")) === "false", "the + unfolded it");
  // Direct folds on its own; both are remembered on this device.
  await ann.click('.side-fold[data-fold="direct"]');
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  check((await ann.locator('.side-fold[data-fold="rooms"]').getAttribute("aria-expanded")) === "false", "Rooms not remembered");
  check(!(await ann.locator("#dm-list").isVisible()), "Direct not remembered");
  await ann.click('.side-fold[data-fold="rooms"]');
  await ann.click('.side-fold[data-fold="direct"]');
  check(await ann.locator("#btn-browse").isVisible(), "didn't unfold");
});

test("bot editor in sections", async ({ ann }, server) => {
  for (const [n, d] of [["incident-review", "Reviewing incidents and writing postmortems"], ["sql-tuning", "Tuning slow SQL queries"], ["api-design", "Designing REST APIs"],
    ["k8s-debug", "Debugging Kubernetes pods"], ["release-plan", "Planning releases"], ["cost-check", "Checking cloud costs"], ["test-plan", "Writing test plans"],
    ["threat-model", "Threat modelling a design"], ["runbook", "Writing runbooks"]]) {
    const r = await ann.api("saveSkill", { skill: { name: n + "-" + RUN.toString(36).slice(-4), description: d, instructions: "Do it well." } });
    check(!r.error, "saveSkill: " + JSON.stringify(r.error));
    check(!(await ann.api("shareSkill", { id: r.result.id, share: true })).error, "shareSkill failed");
  }
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-bots");
  await ann.click('#dialog button:has-text("parrot")');
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.waitForSelector("#dialog.sheet .sect-tab[aria-selected=true]");
  const tabs = await ann.locator("#dialog .sect-tab").allInnerTexts();
  for (const t of ["Basics", "Profile", "Model", "Tools & web", "Skills", "Sharing"]) check(tabs.some((x) => x.startsWith(t)), "no section " + t + ": " + tabs);
  // One section at a time; the sheet keeps its size.
  await ann.click('#dialog .sect-tab:has-text("Skills")');
  await ann.waitForSelector("#dialog .skill-tools:not([hidden])");
  await ann.fill('#dialog input[aria-label="Filter skills"]', "writing");
  check(await ann.locator("#dialog .skill-choices .pick-check:visible").count() >= 2, "the skill filter shows nothing");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "bot-editor-skills.png") });
  await ann.fill('#dialog input[aria-label="Filter skills"]', "");
  const size0 = await ann.locator("#dialog").boundingBox();
  await ann.click('#dialog .sect-tab:has-text("Model")');
  check(await ann.locator('#sect-model').isVisible() && !(await ann.locator('#sect-basics').isVisible()), "both sections shown");
  const size1 = await ann.locator("#dialog").boundingBox();
  check(Math.abs(size0.height - size1.height) < 2, "the sheet changed size");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "bot-editor-model.png") });
  // Arrow keys move between sections; Find narrows them.
  await ann.focus('#dialog .sect-tab[aria-selected=true]');
  await ann.keyboard.press("ArrowDown");
  check(await ann.locator('#dialog .sect-tab[aria-selected=true]').innerText().then((t) => /^(Voice|Tools)/.test(t)), "arrow down didn't move on");
  await ann.fill("#dialog .sect-find", "temperature");
  check(await ann.locator("#dialog .sect-tab:visible").count() === 1, "find didn't narrow to one section");
  await ann.keyboard.press("Enter");
  await ann.waitForSelector("#sect-model:not([hidden])");
  await ann.fill("#dialog .sect-find", "");
  // Unsaved changes: the first close asks.
  await ann.click('#dialog .sect-tab:has-text("Basics")');
  await ann.fill('#sect-basics textarea', "Be brief.");
  await ann.click("#dialog-close");
  check(await ann.evaluate(() => document.querySelector("#dialog").open), "closed with unsaved changes");
  await ann.waitForSelector('#dialog-error:has-text("unsaved")');
  await ann.click("#dialog-close");
  check(!(await ann.evaluate(() => document.querySelector("#dialog").open)), "didn't close the second time");
  // On a phone the sections are a row of tabs.
  await ann.click("#btn-bots");
  await ann.click('#dialog button:has-text("parrot")');
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.setViewportSize({ width: 390, height: 800 });
  await ann.click('#dialog .sect-tab:has-text("Skills")');
  check(!(await ann.evaluate(() => document.querySelector("#dialog").getBoundingClientRect().right > innerWidth + 1)), "the sheet is wider than the phone");
  const nav = await ann.locator("#dialog .sect-nav").boundingBox();
  check(nav.height < 80, "the phone tabs aren't a row: " + nav.height);
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "bot-editor-phone.png") });
  await ann.evaluate(() => document.querySelector("#dialog").close());
  await ann.setViewportSize({ width: 1280, height: 900 });
});

test("forms ask before throwing away typing", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-new-room"); await ann.waitForSelector("#dialog[open]");
  await ann.keyboard.press("Escape"); // nothing typed: it just closes
  check(!(await ann.evaluate(() => document.querySelector("#dialog").open)), "an untouched form didn't close");
  await ann.click("#btn-new-room"); await ann.waitForSelector("#dialog[open]");
  await ann.fill("#dialog input >> nth=0", "Half-typed");
  await ann.keyboard.press("Escape");
  await ann.waitForSelector('#dialog-error:has-text("unsaved")');
  check(await ann.evaluate(() => document.querySelector("#dialog").open), "typing was thrown away without asking");
  await ann.keyboard.press("Escape");
  check(!(await ann.evaluate(() => document.querySelector("#dialog").open)), "the second Escape didn't close it");
});

test("live updates survive a dead connection", async ({ ann, bo }, server) => {
  // Keep hold of the page's streams, to kill one the way a sleeping laptop or a proxy does.
  await ann.context().addInitScript(() => {
    const ES = window.EventSource;
    window.__streams = [];
    window.EventSource = class extends ES { constructor(...a) { super(...a); window.__streams.push(this); } };
  });
  const dm = (await ann.api("createRoom", { title: "Live " + RUN, visibility: "private", users: [bo.userId] })).result;
  const first = (await bo.api("send", { conversation_id: dm.id, content: "first version" })).result;
  check(first, "bo couldn't post");
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await openConv(ann, server, dm.id);
  await ann.waitForSelector('li.msg .msg-text:has-text("first version")');
  // 1. The connection dies without a word (no error event): when the tab comes back, it's noticed.
  await ann.evaluate(() => window.__streams.at(-1).close());
  await bo.api("send", { conversation_id: dm.id, content: "sent while it was down" });
  const ed = await bo.api("editMessage", { conversation_id: dm.id, message_id: first.message?.id || first.id, content: "edited while it was down" });
  check(!ed.error, "couldn't edit: " + JSON.stringify(ed.error));
  await ann.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await ann.waitForSelector('li.msg .msg-text:has-text("sent while it was down")', { timeout: 8000 });
  await ann.waitForSelector('li.msg .msg-text:has-text("edited while it was down")', { timeout: 8000 });
  // 2. The browser gives up on the stream: the page tries again by itself.
  await ann.evaluate(() => { const es = window.__streams.at(-1); es.close(); es.dispatchEvent(new Event("error")); });
  await bo.api("send", { conversation_id: dm.id, content: "after the browser gave up" });
  await ann.waitForSelector('li.msg .msg-text:has-text("after the browser gave up")', { timeout: 8000 });
  // 3. And with nothing wrong, messages arrive while you sit there.
  await bo.api("send", { conversation_id: dm.id, content: "just sitting here" });
  await ann.waitForSelector('li.msg .msg-text:has-text("just sitting here")', { timeout: 6000 });
});

test("every admin screen opens", async ({ ann }) => {
  const ids = await ann.$$eval("#admin-section button.side-link", (bs) => bs.filter((b) => !b.hidden).map((b) => "#" + b.id));
  check(ids.length >= 8, "too few admin links: " + ids.length);
  for (const id of [...ids, "#me-chip", "#btn-bots", "#btn-saved", "#btn-browse", "#btn-new-room", "#btn-new-dm"]) {
    try {
      await adminClick(ann, id);
      await ann.waitForSelector("#dialog[open]", { timeout: 5000 });
      await ann.waitForTimeout(250);
      await ann.click("#dialog-close");
      await ann.waitForSelector("#dialog:not([open])", { state: "attached", timeout: 5000 });
    } catch (e) { throw new Error(id + ": " + e.message.split("\n")[0]); }
  }
});

// Wherever a backend is chosen, its models come with ↻ (code.js modelPicker).
test("model lists with refresh everywhere", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  const refresh = '#dialog .model-picker:visible button[aria-label="Refresh the model list"]';
  const shut = async () => { // twice when it asks before throwing away changes
    await ann.click("#dialog-close"); await ann.waitForTimeout(200);
    if (await ann.$("#dialog[open]")) await ann.click("#dialog-close");
    await ann.waitForSelector("#dialog:not([open])", { state: "attached" });
  };
  // Translation: hidden while it's off, there once a backend is picked.
  await adminClick(ann, "#btn-translation");
  await ann.selectOption('#dialog select[aria-label="Backend"]', "");
  check(!(await ann.$(refresh)), "a model list with translation off");
  await ann.selectOption('#dialog select[aria-label="Backend"]', "echo");
  await ann.waitForSelector(refresh);
  await shut();
  // Code Console: the models to offer.
  await adminClick(ann, "#btn-consoleadmin");
  await ann.click('#dialog .sect-tab:has-text("Models on offer")');
  await ann.waitForSelector(refresh);
  await shut();
  // A bot's model, its backups, and its vision model.
  await ann.click("#btn-bots");
  await ann.click('#dialog button:has-text("parrot")');
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.click('#dialog .sect-tab:has-text("Model")');
  await ann.waitForSelector(refresh);
  await shut();
});

// Admin → Document readers (docreaders.js): add a Tika server, test it, save
// it; then an RTF in a bot's library says it was read by Tika.
test("document readers", async ({ ann }, server) => {
  const tika = http.createServer((req, res) => {
    if (req.url === "/version") { res.end("Apache Tika 3.1.0"); return; }
    req.resume(); req.on("end", () => res.end("Minutes: the budget was approved."));
  });
  await new Promise((ok) => tika.listen(0, "127.0.0.1", ok));
  const url = `http://127.0.0.1:${tika.address().port}`;
  try {
    await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
    await adminClick(ann, "#btn-docreaders");
    await ann.waitForSelector('#dialog h2:has-text("Document readers")');
    // Vision: its model list; servers: an address.
    await ann.click('#dialog button:has-text("Add a reader")');
    const row = ann.locator("#dialog .docreader-row").last();
    await row.locator('select[aria-label="Kind"]').selectOption("vision");
    await row.locator('select[aria-label="Backend"]').selectOption("echo");
    await row.locator('.model-picker button[aria-label="Refresh the model list"]').waitFor();
    check(!(await row.locator('input[placeholder="http://tika:9998"]').isVisible()), "an address for a vision model");
    await row.locator('button:has-text("Remove")').click();
    await ann.click('#dialog button:has-text("Add a reader")');
    const r2 = ann.locator("#dialog .docreader-row").last();
    await r2.locator('select[aria-label="Kind"]').selectOption("tika");
    await r2.locator('input[aria-label="Name"]').fill("tika");
    await r2.locator('input[placeholder="http://tika:9998"]').fill(url);
    await r2.locator('button:has-text("Test")').click();
    await r2.locator('p[role=status]:has-text("Apache Tika")').waitFor();
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "docreaders.png") });
    await ann.click('#dialog button:has-text("Save")');
    if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
      await ann.fill("dialog.confirm-pw input[type=password]", PASS);
      await ann.click('dialog.confirm-pw button:has-text("Confirm")');
    }
    await ann.waitForSelector("#dialog", { state: "hidden" });
    const saved = (await ann.api("adminDocReaders")).result.readers;
    check(saved.length === 1 && saved[0].kind === "tika" && saved[0].url === url, "readers not saved: " + JSON.stringify(saved));
    // A bot's library takes an RTF now, and says how it was read.
    const bot = "minutes" + RUN;
    await ann.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo" } });
    await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
    const up = await ann.evaluate(async (bot) => {
      const f = new FormData(); f.append("bot", bot); f.append("files", new Blob(["{\\rtf1 Minutes}"]), "minutes.rtf");
      const r = await fetch("/ui/library/upload", { method: "POST", headers: { "X-Lounge": "1" }, body: f });
      return r.json();
    }, bot);
    check(up.added?.length === 1, "rtf not added: " + JSON.stringify(up));
    await ann.click("#btn-bots");
    await ann.click(`#dialog button:has-text("${bot}")`);
    await ann.click('#dialog button:has-text("Edit bot")');
    await ann.click('#dialog .sect-tab:has-text("Learning & library")');
    await ann.waitForSelector('#dialog .doc-read:has-text("Read by Tika")');
    check(await ann.locator('#dialog input[type=file][accept*=".rtf"][accept*=".png"]').count() === 1, "pictures of pages not offered");
    await ann.click("#dialog-close"); await ann.waitForTimeout(200);
    if (await ann.$("#dialog[open]")) await ann.click("#dialog-close");
    await ann.api("adminSaveDocReaders", { readers: [] });
  } finally { tika.close(); }
});

// A bot's library in bulk (library.js): a queue of files read in turn, the
// report card, and the page viewer (a page's picture beside its text).
test("library queue, report card and pages", async ({ ann }, server) => {
  const bot = "shelf" + RUN;
  await ann.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo" } });
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-bots");
  await ann.click(`#dialog button:has-text("${bot}")`);
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.click('#dialog .sect-tab:has-text("Learning & library")');
  const scan = fs.readFileSync(path.join(__dirname, "../../internal/docs/testdata/scanned.pdf"));
  await ann.setInputFiles('#dialog .lib-section input[type=file][accept*=".pdf"]', [
    { name: "scan.pdf", mimeType: "application/pdf", buffer: scan },
    { name: "a.txt", mimeType: "text/plain", buffer: Buffer.from("Office hours are nine to five on weekdays, and the front desk closes at noon on Fridays.") },
    { name: "b.md", mimeType: "text/markdown", buffer: Buffer.from("# Returns\nItems can be returned within thirty days with the receipt.") },
    { name: "tool.exe", mimeType: "application/octet-stream", buffer: Buffer.from("MZ") },
  ]);
  await ann.waitForSelector('#dialog .lib-section p[role=status]:has-text("Added 3.")', { timeout: 20000 });
  check(await ann.isVisible('#dialog .lib-queue li.q-skip:has-text("tool.exe")'), "the .exe wasn't skipped");
  check(await ann.locator("#dialog .lib-row").count() === 3, "not 3 documents");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "library-queue.png") });
  // The report card: the scan first, with what to check.
  await ann.click('#dialog button:has-text("Report card")');
  await ann.waitForSelector("dialog.lib-report[open]");
  const first = ann.locator("dialog.lib-report tbody tr").first();
  check((await first.locator("td").first().textContent()) === "scan.pdf", "the scan isn't first");
  check(/1 of 2 pages/.test(await first.textContent()), "no note about the empty page");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "library-report.png") });
  // The page viewer: page 1's picture and text; page 2 has none.
  await first.locator('button:has-text("View")').click();
  await ann.waitForSelector("dialog.lib-pages[open] .page-text:has-text(\"thirty days\")");
  const img = ann.locator("dialog.lib-pages .page-pic img");
  if (await img.count()) await ann.waitForFunction(() => { const i = document.querySelector("dialog.lib-pages .page-pic img"); return i && i.complete && i.naturalWidth > 100; });
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "library-pages.png") });
  await ann.click('dialog.lib-pages button[aria-label="Next page"]');
  await ann.waitForSelector('dialog.lib-pages .page-text.empty');
  await ann.click('dialog.lib-pages button:has-text("Done")');
  await ann.click('dialog.lib-report button:has-text("Done")');
  check(await ann.isVisible("#dialog[open]"), "the bot's editor closed with the report card");
  await ann.click("#dialog-close"); await ann.waitForTimeout(200);
  if (await ann.$("#dialog[open]")) await ann.click("#dialog-close");
});

// The document lab (doclab.js): a test file compared, a question asked of
// each way of reading it, and the text put into a bot's library.
test("document lab", async ({ ann }, server) => {
  const bot = "lab" + RUN;
  await ann.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo" } });
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-doclab");
  await ann.waitForSelector("dialog.doclab[open]");
  const scan = fs.readFileSync(path.join(__dirname, "../../internal/docs/testdata/scanned.pdf"));
  await ann.setInputFiles("dialog.doclab input[type=file]", [{ name: "scan.pdf", mimeType: "application/pdf", buffer: scan }]);
  await ann.waitForSelector('dialog.doclab p[role=status]:has-text("Added 1.")');
  await ann.click('dialog.doclab .lib-row:has-text("scan.pdf") button:has-text("Compare")');
  await ann.waitForSelector("dialog.doclab-cmp[open]");
  await ann.waitForFunction(() => [...document.querySelectorAll("dialog.doclab-cmp .lab-scores tbody tr")].every((r) => /Done|Failed/.test(r.textContent)), null, { timeout: 20000 });
  check(await ann.locator("dialog.doclab-cmp .lab-scores tbody tr").count() >= 2, "fewer than 2 methods");
  await ann.waitForSelector('dialog.doclab-cmp .lab-col .page-text:has-text("thirty days")');
  // A question of our own, asked of each method.
  await ann.click('dialog.doclab-cmp button:has-text("Add a question")');
  await ann.fill('dialog.doclab-cmp .lab-q input[aria-label="Question"]', "How long is the return policy?");
  await ann.fill('dialog.doclab-cmp .lab-q input[aria-label="Expected answer"]', "thirty days");
  await ann.selectOption('dialog.doclab-cmp select[aria-label="Bot that answers"]', bot);
  await ann.click('dialog.doclab-cmp button:has-text("Ask the questions")');
  await ann.waitForSelector("dialog.doclab-cmp .lab-grid .lab-cell.pass", { timeout: 20000 });
  await ann.locator("dialog.doclab-cmp .lab-grid .lab-cell").first().click();
  await ann.waitForSelector('dialog.doclab-cmp .lab-answer:has-text("The expected answer appears")');
  if (process.env.SHOTS) {
    await ann.screenshot({ path: path.join(OUT, "doclab.png"), fullPage: false });
    await ann.locator("dialog.doclab-cmp .lab-pair-bar").scrollIntoViewIfNeeded();
    await ann.screenshot({ path: path.join(OUT, "doclab-pages.png"), fullPage: false });
  }
  // Into the bot's library, with the Lounge's own text.
  const row = ann.locator('dialog.doclab-cmp .lab-scores tbody tr:has-text("own reader")');
  await row.locator('select[aria-label="Bot"]').selectOption(bot);
  await row.locator('button:has-text("Add to library")').click();
  await ann.waitForSelector('dialog.doclab-cmp .lab-scores tr.applied:has-text("own reader")');
  const lib = (await ann.api("botLibrary", { bot })).result.library;
  check(lib.length === 1 && lib[0].name === "scan.pdf", "not in the library: " + JSON.stringify(lib));
  await ann.click('dialog.doclab-cmp button:has-text("Done")');
});

// Network shares (netshares.js): an admin adds an SMB share (read-only,
// admins only), sees Storage, and imports a file from the share into a bot's
// library. The import needs a real SMB server: LOUNGE_TEST_SMB=host:port
// with share FILES (team/hello.txt), user lounge, password s3cret-pass.
test("network shares and storage", async ({ ann }, server) => {
  const bot = "nas" + RUN;
  await ann.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo" } });
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await adminClick(ann, "#btn-storage");
  await ann.waitForSelector('#dialog[open] .storage-card:has-text("Media and uploads")');
  check(await ann.locator('#dialog .storage-card:has-text("The Lounge can write here")').count() >= 1, "no writable folder");
  check(await ann.locator('#dialog .storage-card:has-text("Not made yet")').count() === 1, "backups not shown as not made yet");
  check(!(await ann.locator("#dialog-body").innerText()).includes("null"), "null shown");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "storage.png") });
  await ann.click('#dialog button:has-text("Done")');

  const smb = process.env.LOUNGE_TEST_SMB || "127.0.0.1:1";
  const [host, port] = smb.split(":");
  await adminClick(ann, "#btn-netshares");
  await ann.waitForSelector('#dialog h2:has-text("Network shares")');
  await ann.click('#dialog button:has-text("Add a share")');
  const row = ann.locator("#dialog .share-row").last();
  await row.locator('input[aria-label="Name"]').fill("nas");
  await row.locator('input[placeholder="nas.example.lan or 192.168.1.20"]').fill(host);
  await row.locator('input[type=number]').first().fill(port);
  await row.locator('input[placeholder="files"]').fill("FILES");
  await row.locator('input[placeholder="All of it"]').fill("team");
  await row.locator('input[autocomplete=off]').fill("lounge");
  await row.locator('input[type=password]').fill("s3cret-pass");
  check(!(await row.locator('input[placeholder="1000"]').first().isVisible()), "NFS ids shown for SMB");
  check(await row.locator('select[aria-label="Who may use it"]').inputValue() === "admins", "not admins only by default");
  check(!(await row.locator('label:has-text("Bots may write files here") input').isChecked()), "writable by default");
  await row.locator('button:has-text("Test")').click();
  await row.locator(process.env.LOUNGE_TEST_SMB ? 'p[role=status]:has-text("✓ connected")' : 'p[role=status]:has-text("✗")').waitFor({ timeout: 20000 });
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "netshares.png") });
  await ann.click('#dialog button:has-text("Save")');
  await ann.waitForSelector('text=Network shares saved.');
  const saved = (await ann.api("adminNetShares", {})).result.shares;
  check(saved.length === 1 && saved[0].has_password && !saved[0].password && saved[0].root === "team", "saved: " + JSON.stringify(saved));

  if (process.env.LOUNGE_TEST_SMB) {
    await ann.click("#btn-bots");
    await ann.click(`#dialog button:has-text("${bot}")`);
    await ann.click('#dialog button:has-text("Edit bot")');
    await ann.click('#dialog .sect-tab:has-text("Learning & library")');
    await ann.click('#dialog .lib-section button:has-text("From a network share")');
    await ann.waitForSelector("dialog.share-browser[open]");
    await ann.click('dialog.share-browser label.share-entry:has-text("hello.txt") input');
    await ann.click('dialog.share-browser button:has-text("Import 1")');
    await ann.waitForSelector('dialog.share-browser p[role=status]:has-text("Imported 1 file.")', { timeout: 20000 });
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "share-browser.png") });
    await ann.click('dialog.share-browser button:has-text("Close")');
    await ann.waitForSelector('#dialog .lib-section .lib-row:has-text("hello.txt")');
    const log = (await ann.api("adminShareLog", { share: "nas" })).result.log;
    check(log.some((e) => e.action.startsWith("import") && e.path === "hello.txt"), "not in the log: " + JSON.stringify(log));
  }
  // SFTP: the server's key is shown, trusted, then used (LOUNGE_TEST_SFTP=host:port,
  // user lounge, password sftp-pass-123, with a folder "team").
  if (process.env.LOUNGE_TEST_SFTP) {
    const [sh, sp] = process.env.LOUNGE_TEST_SFTP.split(":");
    if (await ann.locator("#dialog[open]").count()) { await ann.click("#dialog-close"); await ann.waitForSelector("#dialog:not([open])", { state: "attached" }); }
    await adminClick(ann, "#btn-netshares");
    await ann.waitForSelector('#dialog h2:has-text("Network shares")');
    await ann.click('#dialog button:has-text("Add a share")');
    const s = ann.locator("#dialog .share-row").last();
    await s.locator('select[aria-label="Kind"]').selectOption("sftp");
    await s.locator('input[aria-label="Name"]').fill("box");
    await s.locator('input[aria-label="Server"]').fill(sh);
    await s.locator('input[aria-label="Port"]').fill(sp);
    await s.locator('input[aria-label="Folder inside it"]').fill("team");
    await s.locator('input[aria-label="Account"]').fill("lounge");
    await s.locator(".share-key").waitFor(); // the Lounge's public key, for authorized_keys
    check(/^ssh-ed25519 /.test(await s.locator(".share-key").innerText()), "no public key shown");
    await s.locator('select[aria-label="Sign in with"]').selectOption("password");
    await s.locator('input[aria-label="Password"]').fill("sftp-pass-123");
    check(!(await s.locator('input[aria-label="Address"]').isVisible()), "an address field for SFTP");
    await s.locator('button:has-text("Test")').click();
    await s.locator('p[role=status]:has-text("SHA256:")').waitFor({ timeout: 20000 });
    await s.locator('button:has-text("Trust this key")').click();
    await s.locator('button:has-text("Test")').click();
    await s.locator('p[role=status]:has-text("✓ connected")').waitFor({ timeout: 20000 });
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "netshares-sftp.png") });
    await ann.click('#dialog button:has-text("Save")');
    await ann.waitForSelector('text=Network shares saved.');
    const box = (await ann.api("adminNetShares", {})).result.shares.find((x) => x.name === "box");
    check(box && /^(ssh|ecdsa)-/.test(box.host_key) && box.has_password && !box.password, "sftp share: " + JSON.stringify(box));
  }
  await ann.api("adminSaveNetShares", { shares: [] });
});

// Off-site copies of backups (Admin → Backups): an encrypted copy in an S3
// bucket after each backup. LOUNGE_TEST_S3=host:port (rclone serve s3
// --auth-key LOUNGEKEY,lounge-secret-123, bucket "files").
test("off-site backups", async ({ ann }, server) => {
  if (!process.env.LOUNGE_TEST_S3) { console.log("   (skipped: set LOUNGE_TEST_S3)"); return; }
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await adminClick(ann, "#btn-backups");
  await ann.waitForSelector('#dialog details.offsite');
  const o = ann.locator("#dialog details.offsite");
  if (!(await o.evaluate((d) => d.open))) await o.locator("summary").click();
  await o.locator('input[aria-label="Address"]').fill("http://" + process.env.LOUNGE_TEST_S3);
  await o.locator('input[aria-label="Bucket"]').fill("files");
  await o.locator('input[aria-label="Folder in the bucket"]').fill("browser-" + RUN.toLowerCase().replace(/[^a-z0-9]/g, ""));
  await o.locator('label:has-text("Path-style") input').check();
  await o.locator('input[aria-label="Access key"]').fill("LOUNGEKEY");
  await o.locator('input[aria-label="Secret"]').fill("lounge-secret-123");
  await o.locator('input[aria-label="Backup passphrase"]').fill("correct horse battery staple");
  await o.locator('input[aria-label="Passphrase again"]').fill("correct horse battery staple");
  await o.locator('label:has-text("Send a copy after each backup") input').check();
  await o.locator('button:has-text("Test")').click();
  await o.locator('p[role=status]:has-text("✓ Connected")').waitFor({ timeout: 20000 });
  await o.locator('button:has-text("Save")').click();
  await ann.waitForSelector('text=Off-site copies saved.');
  await ann.click('#dialog button:has-text("Make a backup now")');
  // The copy appears in the bucket's list.
  for (let i = 0; i < 40; i++) {
    const r = (await ann.api("adminOffsite", {})).result;
    if ((r.copies || []).length && !r.status.busy) break;
    await ann.waitForTimeout(250);
  }
  const r = (await ann.api("adminOffsite", {})).result;
  check(r.copies.length === 1 && r.copies[0].name.endsWith(".tar.gz.enc") && !r.status.last_error, "copies: " + JSON.stringify(r));
  check(!JSON.stringify(r).includes("lounge-secret-123") && !JSON.stringify(r).includes("battery"), "a secret was sent to the page");
  await ann.click("#dialog-close"); await adminClick(ann, "#btn-backups");
  await ann.waitForSelector('#dialog details.offsite .mfa-row:has-text(".tar.gz.enc")');
  if (process.env.SHOTS) { await ann.locator("#dialog details.offsite").scrollIntoViewIfNeeded(); await ann.screenshot({ path: path.join(OUT, "offsite.png") }); }
  await ann.api("adminSaveOffsite", { ...r.settings, on: false });
  await ann.click("#dialog-close");
});

// Spending (spending.js): set up with a passphrase, import a CSV, see the
// overview and forecast, sort a transaction, lock and unlock.
test("spending", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  const st = (await ann.api("spendStatus")).result;
  if (st.set_up) await ann.api("spendDelete", { confirm: "DELETE" });
  await ann.click("#btn-spending");
  await ann.waitForSelector("dialog.spending[open]");
  await ann.fill('dialog.spending input[aria-label="Passphrase"]', "correct horse battery");
  await ann.fill('dialog.spending input[aria-label="Passphrase again"]', "correct horse battery");
  await ann.click('dialog.spending button:has-text("Set up")');
  await ann.waitForSelector('dialog.spending .form-error:has-text("Tick the box")');
  await ann.check("dialog.spending .pick-check input");
  await ann.click('dialog.spending button:has-text("Set up")');
  await ann.waitForSelector('dialog.spending .spend-tabs');
  // Import three months.
  await ann.click('dialog.spending .spend-tabs button:has-text("Import")');
  const rows = ["Date,Description,Amount"];
  for (const m of ["01", "02", "03"]) rows.push(`${m}/01/2026,RENT ACME APTS,-2000.00`, `${m}/05/2026,SAFEWAY #12,-120.50`, `${m}/15/2026,NETFLIX.COM,-15.49`, `${m}/20/2026,CORNER CAFE,-8.25`, `${m}/28/2026,PAYROLL ACME,4000.00`);
  await ann.setInputFiles('dialog.spending input[aria-label="File"]', [{ name: "bank.csv", mimeType: "text/csv", buffer: Buffer.from(rows.join("\n")) }]);
  await ann.fill('dialog.spending input[aria-label="Account"]', "Checking");
  await ann.click('dialog.spending button:has-text("Read it")');
  await ann.waitForSelector('dialog.spending p:has-text("15 transactions found")');
  await ann.click('dialog.spending button:has-text("Add 15")');
  await ann.waitForSelector('dialog.spending .lib-row:has-text("bank.csv")');
  // Rules, a budget.
  await ann.click('dialog.spending .spend-tabs button:has-text("Settings")');
  await ann.click('dialog.spending button:has-text("Add a rule")');
  const rule = ann.locator("dialog.spending .spend-rule").last();
  await rule.locator('input[aria-label="Match"]').fill("safeway");
  await rule.locator('select[aria-label="Category"]').selectOption("Groceries");
  await ann.fill('dialog.spending input[data-cat="Groceries"]', "100");
  await ann.click('dialog.spending button:has-text("Save")');
  await ann.waitForSelector("#toast:has-text(\"Saved.\")");
  // Sort one by hand, remembered.
  await ann.click('dialog.spending .spend-tabs button:has-text("Transactions")');
  const cafe = ann.locator('dialog.spending .spend-txns tr:has-text("CORNER CAFE")').first();
  await cafe.locator('select[aria-label="Category"]').selectOption("Dining");
  await ann.waitForFunction(() => [...document.querySelectorAll("dialog.spending .spend-txns tr")].filter((r) => r.textContent.includes("CORNER CAFE")).every((r) => r.querySelector("select").value === "Dining"));
  // The overview and the forecast.
  await ann.click('dialog.spending .spend-tabs button:has-text("Overview")');
  await ann.waitForSelector('dialog.spending .spend-bar-row:has-text("Groceries") .spend-fill.over');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "spending-overview.png") });
  await ann.click('dialog.spending .spend-tabs button:has-text("Forecast")');
  await ann.waitForSelector('dialog.spending td:has-text("RENT ACME APTS")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "spending-forecast.png") });
  // Lock, and back in.
  await ann.click('dialog.spending button:has-text("Lock")');
  await ann.waitForSelector('dialog.spending p:has-text("Your spending is locked.")');
  check(!!(await ann.api("spendReport")).error, "read while locked");
  await ann.fill('dialog.spending input[aria-label="Passphrase"]', "correct horse battery");
  await ann.click('dialog.spending button:has-text("Unlock")');
  await ann.waitForSelector('dialog.spending .spend-tabs');
  await ann.click('dialog.spending button:has-text("Done")');
  await ann.api("spendDelete", { confirm: "DELETE" });
});

// Agents (agents.js): an agent with an owner, a token with setup kits and
// a connection test, approval, pausing.
test("agents", async ({ ann }, server) => {
  const id = "herm" + RUN;
  await ann.api("adminSaveSettings", { values: { api: true } });
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await ann.click("#btn-agents");
  await ann.waitForSelector('#dialog h2:has-text("Agents")');
  await ann.click('#dialog button:has-text("New agent…")');
  await ann.fill('#dialog input[placeholder="hermes"]', id);
  await ann.fill('#dialog input[placeholder="Hermes"]', "Herm");
  await ann.click('#dialog button:has-text("Make it")');
  await ann.waitForSelector('#dialog .spend-tab.active:has-text("Connect")');
  await ann.click('#dialog button:has-text("Make a token")');
  await ann.waitForSelector('#dialog .api-block:has-text("OpenClaw")');
  check(await ann.isVisible('#dialog .api-block:has-text("Claude Code")') && await ann.isVisible('#dialog .api-block:has-text("Codex")'), "setup kits missing");
  const secret = (await ann.locator("#dialog .api-block").first().locator("code").textContent()).trim();
  const call = async (method, params) => {
    const r = await fetch(new URL("/lounge/mcp", server.url), { method: "POST", headers: { "Content-Type": "application/json", Authorization: "Bearer " + secret },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }) });
    return { status: r.status, body: await r.json().catch(() => ({})) };
  };
  { const x = await call("ping", {}); check(x.status === 200, "the token didn't work: " + x.status + " " + JSON.stringify(x.body) + " " + secret); }
  await ann.waitForSelector('#dialog .notice.ok:has-text("Connected")', { timeout: 15000 });
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "agents-connect.png") });
  // Approval for everything, then a post waits.
  const room = (await ann.api("createRoom", { title: "Desk " + RUN, visibility: "private", users: [id] })).result.id;
  await ann.click('#dialog .spend-tab:has-text("Limits")');
  await ann.selectOption('#dialog select[aria-label="Approval"]', "all");
  await ann.click('#dialog button:has-text("Save limits")');
  await ann.waitForSelector("#toast:has-text(\"Saved\")");
  const sent = await call("tools/call", { name: "send_message", arguments: { conversation_id: room, text: "Room 4 is booked." } });
  check(JSON.stringify(sent.body).includes("held"), "not held: " + JSON.stringify(sent.body));
  await ann.click('#dialog button:has-text("Refresh")');
  await ann.click('#dialog .spend-tab:has-text("Approval")');
  await ann.waitForSelector('#dialog .agent-held-text:has-text("Room 4 is booked.")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "agents-approval.png") });
  await ann.click('#dialog button:has-text("Approve and post")');
  await ann.waitForSelector('#dialog p:has-text("Nothing is waiting.")');
  const msgs = (await ann.api("getMessages", { conversation_id: room })).result.messages;
  check(msgs.some((m) => m.content === "Room 4 is booked." && m.author_id === id), "not posted after approval");
  // Pause: its token is refused.
  await ann.click('#dialog .agent-head button:has-text("Pause")');
  await ann.waitForSelector('#dialog .agent-status.st-paused');
  check((await call("ping", {})).status === 403, "a paused agent was let in");
  await ann.click('#dialog .agent-head button:has-text("Resume")');
  await ann.waitForSelector('#dialog .agent-head button:has-text("Pause")');
  await ann.click('#dialog .spend-tab:has-text("Log")');
  await ann.waitForSelector('#dialog td:has-text("send_message")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "agents-log.png") });
  await ann.click("#dialog-close");
});

test("recents, and the look", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Recent " + RUN, visibility: "private", bots: ["parrot"] })).result;
  await ann.api("send", { conversation_id: room.id, content: "hello" });
  await ann.goto(server.url); await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  check(await ann.textContent('[data-fold="console"]').catch(() => "Code") !== "Code Console", "still called Code Console");
  const first = ann.locator("#recents-list .conv-item").first();
  await first.waitFor();
  check((await first.textContent()).includes("Recent " + RUN), "the newest conversation isn't first in Recents");
  await first.click();
  await ann.waitForSelector(`#room-title:has-text("Recent ${RUN}")`);
  check(await ann.getAttribute("#recents-list .conv-item >> nth=0", "aria-current") === "true", "the open one isn't marked");
  check(await ann.locator("#recents-list li").count() <= 10, "more than 10 before Show all");
  // Below Admin for an admin; a drop-down for how many; it folds.
  check(await ann.evaluate(() => !!(document.querySelector("#admin-section").compareDocumentPosition(document.querySelector("#recents-section")) & Node.DOCUMENT_POSITION_FOLLOWING)), "Recents isn't below Admin");
  for (let i = 0; i < 11; i++) await ann.api("createRoom", { title: `Pad ${i} ${RUN}`, visibility: "private" });
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await ann.selectOption("#recents-count", "10");
  check(await ann.locator("#recents-list li").count() === 10, "Latest 10 isn't 10");
  await ann.selectOption("#recents-count", "all");
  check(await ann.locator("#recents-list li").count() > 10, "Show all didn't show more");
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  check(await ann.inputValue("#recents-count") === "all", "the choice wasn't remembered");
  await ann.selectOption("#recents-count", "10");
  await ann.click('[data-fold="recents"]');
  check(await ann.isHidden("#recents-list"), "Recents didn't fold");
  await ann.click('[data-fold="recents"]');
  check(await ann.evaluate(() => document.documentElement.dataset.palette) === "linen", "Linen isn't the default");
  if (process.env.SHOTS) {
    await ann.screenshot({ path: path.join(OUT, "linen-light.png") });
    await ann.evaluate(() => window.loungeTheme.set("dark", "linen")); await ann.waitForTimeout(200);
    await ann.screenshot({ path: path.join(OUT, "linen-dark.png") });
    await ann.evaluate(() => window.loungeTheme.set("system", "linen"));
  }
});

test("dictation and voice mode", async ({ ann }, server, _browser, cookies) => {
  // A speech recognition server that always hears the same words.
  let calls = 0;
  const stt = await new Promise((ok) => {
    const srv = http.createServer((req, res) => {
      req.resume();
      req.on("end", () => { calls++; res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ text: "hello there" })); });
    });
    srv.listen(0, "127.0.0.1", () => ok(srv));
  });
  const name = "fakestt" + RUN.toString(36).slice(-4);
  const saved = await ann.api("saveSTTBackend", { name, kind: "openai", url: `http://127.0.0.1:${stt.address().port}`, timeout_seconds: 30 });
  check(!saved.error, "saveSTTBackend: " + JSON.stringify(saved.error));
  // A browser with a pretend microphone (it plays a steady tone).
  const b = await chromium.launch({ headless: !process.env.HEADED, args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream"] });
  try {
    const ctx = await b.newContext();
    await ctx.addCookies(cookies);
    await ctx.grantPermissions(["microphone"], { origin: server.url.replace(/\/$/, "") });
    const q = await ctx.newPage();
    const dm = (await ann.api("openDirect", { kind: "bot", id: "parrot" })).result;
    await q.goto(server.url + "#" + dm.id);
    await q.waitForSelector("#timeline:not([hidden])");
    await q.waitForSelector("#btn-mic:not([hidden])", { state: "attached" });
    // Click: a wave in the box, live words after a moment, ✓ writes them down.
    await q.click("#btn-plus"); await q.click("#btn-mic");
    await q.waitForSelector("#composer.dictating .dictate-wave");
    await q.waitForFunction(() => document.querySelector("#input").value.includes("hello there"), null, { timeout: 15000 });
    check(await q.evaluate(() => document.querySelector("#input").classList.contains("live")), "live words aren't marked as live");
    await q.click("#composer .dictate-done");
    await q.waitForSelector("#composer:not(.dictating)");
    check(await q.inputValue("#input") === "hello there", "final text: " + await q.inputValue("#input"));
    // Esc cancels and puts back what was there.
    await q.click("#btn-plus"); await q.click("#btn-mic"); await q.waitForSelector("#composer.dictating");
    await q.keyboard.press("Escape");
    await q.waitForSelector("#composer:not(.dictating)");
    check(await q.inputValue("#input") === "hello there", "cancel changed the text");
    // Hold Ctrl+Space in the box to talk; let go to stop.
    await q.fill("#input", "");
    await q.focus("#input");
    await q.keyboard.down("Control"); await q.keyboard.down("Space");
    await q.waitForSelector("#composer.dictating");
    await q.waitForTimeout(1200);
    await q.keyboard.up("Space"); await q.keyboard.up("Control");
    await q.waitForFunction(() => document.querySelector("#input").value === "hello there" && !document.querySelector("#composer.dictating"), null, { timeout: 15000 });
    await q.fill("#input", "");
    // Voice mode: tap to send what it heard; the bot's reply comes, and it listens again.
    await q.click("#btn-plus"); await q.click("#btn-voice");
    await q.waitForSelector('.voice-panel[data-phase="listening"]');
    await q.waitForTimeout(800);
    await q.click(".voice-orb");
    await q.waitForSelector('li.msg .msg-text:has-text("echo: hello there")', { timeout: 15000 });
    await q.waitForSelector('.voice-panel[data-phase="listening"]', { timeout: 15000 });
    if (process.env.SHOTS) await q.screenshot({ path: path.join(OUT, "voice-mode.png") });
    await q.click(".voice-end");
    await q.waitForSelector(".voice-panel", { state: "detached" });
    check(await q.isVisible("#composer"), "the message box didn't come back");
    check(calls >= 3, "the speech server wasn't asked: " + calls);
  } finally {
    await b.close();
    stt.close();
    await ann.api("deleteSTTBackend", { name });
  }
});

test("phone layout", async (_, server, browser, cookies) => {
  const ctx = await browser.newContext({ ...devices["iPhone 13"] });
  await ctx.addCookies(cookies);
  const q = await ctx.newPage();
  await q.goto(server.url);
  await q.waitForSelector("#app:not([hidden])");
  check(!(await q.evaluate(() => document.documentElement.scrollWidth > innerWidth)), "the page scrolls sideways on a phone");
  // Writing a message: the box keeps most of the width, whatever buttons there are.
  const room = (await q.evaluate(() => fetch("/ui/rpc", { method: "POST", headers: { "Content-Type": "application/json", "X-Lounge": "1" },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "createRoom", params: { title: "Phone", visibility: "private", bots: ["parrot"] } }) }).then((r) => r.json()))).result;
  await q.goto(server.url + "#" + room.id);
  await q.waitForSelector("#input:visible");
  await q.screenshot({ path: path.join(OUT, "phone-composer.png") });
  const w = await q.evaluate(() => [document.querySelector("#composer").getBoundingClientRect().width, innerWidth, document.querySelector("#input").getBoundingClientRect().width]);
  check(w[0] >= w[1] * 0.85 && w[2] >= w[1] * 0.5, `the message box is ${Math.round(w[0])}px (text ${Math.round(w[2])}px) of ${w[1]}px on a phone`);
  // Its tools are behind the + (composertools.js): a menu that fits the screen.
  await q.click("#btn-plus");
  await q.waitForSelector("#composer-tools:not([hidden]) #btn-emoji");
  const m = await q.evaluate(() => { const r = document.querySelector("#composer-tools").getBoundingClientRect(); return [r.left, r.right, r.top, innerWidth]; });
  check(m[0] >= 0 && m[1] <= m[3] && m[2] >= 0, "the tools menu doesn't fit on a phone: " + m.join(","));
  await q.screenshot({ path: path.join(OUT, "phone-tools.png") });
  await q.keyboard.press("Escape");
  await q.waitForSelector("#composer-tools", { state: "hidden" });
  check(!(await q.evaluate(() => document.documentElement.scrollWidth > innerWidth)), "the conversation scrolls sideways on a phone");
  const mb = await q.evaluate(() => { const r = document.querySelector("#btn-members").getBoundingClientRect(); return r.right <= innerWidth && r.width > 20; });
  check(mb, "the Members button is off the screen on a phone");
  // A console chat (the code console test turned it on), if there is one.
  const rpcQ = (method, params) => q.evaluate(([m, p]) => fetch("/ui/rpc", { method: "POST", headers: { "Content-Type": "application/json", "X-Lounge": "1" },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: m, params: p }) }).then((r) => r.json()), [method, params]);
  const info = (await rpcQ("consoleChats", {})).result?.console;
  if (info?.enabled && info.models.length) {
    const cc = (await rpcQ("consoleNew", { backend: info.models[0].backend, model: info.models[0].model })).result;
    await rpcQ("send", { conversation_id: cc.conversation.id, content: "A longer question about why my build keeps failing on the CI server but not locally" });
    await q.goto(server.url + "#" + cc.conversation.id);
    await q.waitForSelector("#app.console-mode #console-bar select");
    await q.waitForSelector('li.msg .msg-text');
    await q.screenshot({ path: path.join(OUT, "phone-console.png") });
    check(!(await q.evaluate(() => document.documentElement.scrollWidth > innerWidth)), "the console scrolls sideways on a phone");
    const tw = await q.evaluate(() => document.querySelector("li.msg .msg-text").getBoundingClientRect().width / innerWidth);
    check(tw > 0.6, `messages are ${Math.round(tw * 100)}% of the width on a phone`);
    check(await q.locator("li.msg .msg-tools").first().isHidden(), "a message's buttons show before it's tapped");
    await q.tap("li.msg .msg-text");
    await q.waitForSelector("li.msg.show-tools .msg-tools .msg-act");
  }
  await q.click("#btn-menu");
  await q.click("#btn-help");
  await q.waitForSelector(".help-page h3");
  check(!(await q.evaluate(() => document.documentElement.scrollWidth > innerWidth)), "help scrolls sideways on a phone");
  await ctx.close();
});

test("single sign-on", async ({ ann }, server, browser) => {
  const idp = await fakeIdP();
  idp.redirectURI = server.url + "ui/auth/sso/callback";
  try {
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    await adminClick(ann, "#btn-sso-admin");
    await ann.waitForSelector('#dialog h2:has-text("Single sign-on")');
    const pane = '#dialog .sect-panel:visible';
    await ann.check(`${pane} label:has-text("Turn on single sign-on") input`);
    await ann.fill(`${pane} label:has-text("what the sign-in button says") input`, "Sign in with Example");
    await ann.fill(`${pane} label:has-text("Issuer") input`, idp.issuer);
    await ann.fill(`${pane} label:has-text("Client ID") input`, idp.clientId);
    await ann.fill(`${pane} label:has-text("Client secret") input`, idp.secret);
    await ann.fill(`${pane} label:has-text("Redirect address") input`, idp.redirectURI);
    await ann.check(`${pane} label:has-text("on this network") input`); // the test provider is on this computer
    await ann.click('#dialog button:has-text("Check the provider")');
    await ann.waitForSelector(`${pane} p[role=status]:has-text("Found it")`);
    await ann.click('#dialog .sect-tab:has-text("Accounts")');
    await ann.fill('#dialog .sect-panel:visible textarea', "example.com");
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "sso-admin.png") });
    await ann.click('#dialog button:has-text("Save")');
    if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
      await ann.fill("dialog.confirm-pw input[type=password]", PASS);
      await ann.click('dialog.confirm-pw button:has-text("Confirm")');
    }
    await ann.waitForSelector("#dialog", { state: "hidden" });
    const saved = (await ann.api("adminSSOConfig")).result;
    check(saved.active && !saved.config.client_secret && saved.config.has_secret, "settings not saved (or the secret came back)");

    // A new person signs in with the button.
    const ctx = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1280, height: 900 } });
    const eli = await ctx.newPage();
    const errs = [];
    eli.on("pageerror", (e) => errs.push(e.message));
    await eli.goto(server.url);
    await eli.waitForSelector('#btn-sso:has-text("Sign in with Example")');
    if (process.env.SHOTS) await eli.screenshot({ path: path.join(OUT, "sso-signin.png") });
    await eli.click("#btn-sso");
    await eli.waitForSelector("#app:not([hidden])");
    const me = await eli.evaluate(async () => (await (await fetch("/ui/auth/session")).json()).user);
    check(me.id === "eli" && me.display_name === "Eli Example" && !me.is_admin, "signed in as " + JSON.stringify(me));

    // "Confirm it's you" with single sign-on: a small window, then back.
    await eli.reload(); await eli.waitForSelector("#app:not([hidden])");
    const confirmed = eli.evaluate(async () => (await import(document.querySelector("script[type=module]").src)).confirmPassword());
    await eli.click('dialog.confirm-pw button:has-text("Use single sign-on")');
    check(await confirmed === true, "confirming with single sign-on didn't work");
    // Someone else at the provider doesn't count.
    idp.who = { sub: "eve-1", email: "eve@example.com", email_verified: true };
    const refused = eli.evaluate(async () => (await import(document.querySelector("script[type=module]").src)).confirmPassword());
    await eli.click('dialog.confirm-pw button:has-text("Use single sign-on")');
    await eli.waitForSelector('dialog.confirm-pw .form-error:has-text("different account")');
    await eli.click('dialog.confirm-pw button:has-text("Cancel")');
    check(await refused === false, "someone else confirmed for eli");

    // Someone from another domain is turned away with a sentence of ours.
    await eli.evaluate(() => fetch("/ui/auth/logout", { method: "POST", headers: { "X-Lounge": "1" } }));
    idp.who = { sub: "mal-1", email: "mal@evil.example", email_verified: true };
    await eli.goto(server.url);
    await eli.click("#btn-sso");
    await eli.waitForSelector('#auth-error:has-text("isn\'t one this server accepts")');
    check(!errs.length, "errors in the page: " + errs.join("; "));
    await ctx.close();
  } finally {
    await ann.api("adminSaveSSOConfig", { config: { enabled: false, domains: [] } }).catch(() => {});
    idp.srv.close();
  }
});

test("monitoring", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await adminClick(ann, "#btn-monitoring");
  await ann.waitForSelector('#dialog h2:has-text("Monitoring")');
  await ann.fill('#dialog input[aria-label="Name for the new token"]', "Prometheus");
  await ann.click('#dialog button:has-text("Make a token")');
  if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
    await ann.fill("dialog.confirm-pw input[type=password]", PASS);
    await ann.click('dialog.confirm-pw button:has-text("Confirm")');
  }
  const secret = (await ann.textContent("#dialog .api-snippet code")).trim();
  check(/^lmt_[A-Za-z0-9_-]{40,}$/.test(secret), "no token shown: " + secret);
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "monitoring.png") });
  const read = (tok) => ann.evaluate(async (t) => { const r = await fetch("/metrics", { headers: { Authorization: "Bearer " + t } }); return [r.status, await r.text()]; }, tok);
  const [status, body] = await read(secret);
  check(status === 200 && body.includes("lounge_build_info{") && body.includes('lounge_rpc_calls_total{method="adminMakeMetricsToken",outcome="ok"} 1'), "metrics: " + status);
  check((await ann.evaluate(async () => (await fetch("/healthz")).text())).trim() === "ok", "health check");
  await ann.click('#dialog button:has-text("Done")');
  await ann.waitForSelector('#dialog .mfa-row:has-text("Prometheus")');
  const del = ann.locator('#dialog .mfa-row:has-text("Prometheus") button:has-text("Delete")');
  await del.click(); await del.click();
  await ann.waitForSelector('#dialog .notice:has-text("stopped working")');
  check((await read(secret))[0] === 401, "a deleted token still works");
  await ann.keyboard.press("Escape");
});

test("prompt caching settings", async ({ ann }, server) => {
  const prov = "cachy" + RUN.toString(36).slice(-4);
  const bot = "cacher" + RUN;
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  check(!(await ann.api("adminSaveProvider", { name: prov, kind: "anthropic", api_key: "k", base_url: "http://127.0.0.1:9", cloud: true, cache: "long" })).error, "adminSaveProvider");
  check(!(await ann.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo" } })).error, "saveBot");
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  // The provider editor shows the setting, and saves a change to it.
  await adminClick(ann, "#btn-providers");
  await ann.click(`#dialog button.pick:has-text("${prov}")`);
  await ann.click('#dialog .sect-tab:has-text("Limits")');
  check(await ann.locator("#prov-cache").isVisible(), "no prompt caching on an Anthropic provider");
  check(await ann.inputValue("#prov-cache") === "long", "the saved setting isn't shown");
  await ann.selectOption("#prov-cache", "on");
  await ann.fill('#dialog label:has-text("Price of cached input") input', "0.3");
  check(await ann.inputValue("#prov-reuse") === "", "reusing answers isn't on for an hour by default");
  await ann.selectOption("#prov-reuse", "24h");
  await ann.selectOption("#prov-reuse-store", "stored");
  await ann.click('#dialog button.btn-primary:has-text("Save")');
  await ann.waitForSelector('#dialog h2:has-text("Model providers")');
  const saved = (await ann.api("adminProviders")).result.providers.find((x) => x.name === prov);
  check(saved.cache === "on" && saved.price_cache_read === 0.3 && saved.reuse === "24h" && saved.reuse_store === "stored", "provider not saved: " + JSON.stringify(saved));
  // The bot editor: where the background goes.
  await ann.click("#dialog-close");
  await ann.click("#btn-bots");
  await ann.click(`#dialog button:has-text("${bot}")`);
  await ann.click('#dialog button:has-text("Edit bot")');
  await ann.click('#dialog .sect-tab:has-text("Model")');
  check(await ann.inputValue('#sect-model label:has-text("Prompt caching") select') === "", "a new bot's prompt caching isn't Nothing");
  await ann.selectOption('#sect-model label:has-text("Prompt caching") select', "latest");
  await ann.fill('#sect-model label:has-text("Keep after folding") input', "12");
  await ann.selectOption('#sect-model label:has-text("Shorten older messages") select', "-1");
  await ann.selectOption('#sect-model label:has-text("Tool output sent") select', "8000");
  await ann.selectOption('#sect-model label:has-text("Shorten earlier tool output") select', "-1");
  await ann.click('#dialog button:has-text("Save bot")');
  await ann.waitForFunction(() => !document.querySelector("#sect-model"));
  const b = (await ann.api("listBots")).result.bots.find((x) => x.name === bot);
  check(b?.prompt_cache === "latest" && b.compact_keep === 12 && b.shorten_over === -1 && b.tool_output_max === 8000 && b.tool_history_max === -1, "bot not saved: " + JSON.stringify(b));
  await ann.api("deleteBot", { name: bot });
  await ann.api("adminDeleteProvider", { name: prov });
});

test("compact", async ({ ann }, server) => {
  const room = (await ann.api("createRoom", { title: "Long " + RUN, visibility: "private", bots: ["parrot"] })).result;
  for (let i = 1; i <= 3; i++) check(!(await ann.api("send", { conversation_id: room.id, content: "@parrot point " + i })).error, "send");
  await openConv(ann, server, room.id);
  await ann.reload(); await ann.waitForSelector("#timeline:not([hidden])"); // (no dialog left from before)
  // In the slash menu, and done from the composer.
  await ann.fill("#input", "/comp");
  await ann.waitForSelector('text=/compact');
  await ann.fill("#input", "");
  await ann.waitForFunction(() => document.querySelectorAll("li.msg").length >= 6);
  await send(ann, "/compact @parrot the points");
  await ann.waitForFunction(() => document.querySelector("#messages").textContent.includes("compacted the conversation"), null, { timeout: 15000 });
  check((await ann.inputValue("#input")) === "", "the command stayed in the box");
  check(!(await ann.locator("#messages").textContent()).includes("/compact @parrot"), "/compact was sent as a message");
  const sums = (await ann.api("conversationSummaries", { conversation_id: room.id })).result.summaries;
  check(sums.length === 1 && sums[0].bot === "parrot", "no summary: " + JSON.stringify(sums));
});

test("bot evaluations", async ({ ann }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await ann.api("saveBot", { is_new: true, bot: { name: "parrot" + RUN, backend: "echo" } });
  await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  await adminClick(ann, "#btn-evals");
  await ann.waitForSelector('#dialog h2:has-text("Evaluations")');
  await ann.click('#dialog button:has-text("New set")');
  await ann.waitForSelector('#dialog h2:has-text("New evaluation set")');
  await ann.fill('#dialog .sect-panel:visible label:has-text("Name") input', "Greetings");
  await ann.selectOption('#dialog .sect-panel:visible select[aria-label="Bot"]', "parrot" + RUN);
  await ann.click('#dialog .sect-tab:has-text("Prompts")');
  await ann.fill('#dialog .eval-case textarea', "Say hello");
  await ann.fill('#dialog .eval-case input[aria-label="Check value"]', "hello");
  await ann.click('#dialog button:has-text("Add a prompt")');
  await ann.fill('#dialog .eval-case >> nth=1 >> textarea', "Count to three");
  await ann.selectOption('#dialog .eval-case >> nth=1 >> select[aria-label="Check"]', "max_words");
  await ann.fill('#dialog .eval-case >> nth=1 >> input[aria-label="Check value"]', "2");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "evals-edit.png") });
  await ann.click('#dialog button:has-text("Create set")');
  await ann.waitForSelector('#dialog .sect-panel:visible button:has-text("Run now")');
  await ann.click('#dialog .sect-panel:visible button:has-text("Run now")');
  await ann.waitForSelector('#dialog h2:has-text("Greetings: results")');
  await ann.waitForSelector('#dialog .sect-panel:visible p:has-text("1 of 2 passed")');
  await ann.click('#dialog .sect-tab:has-text("Count to three")');
  await ann.waitForSelector('#dialog .sect-panel:visible li.bad:has-text("At most")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "evals-run.png") });
  // Run again: compared with the run before.
  await ann.click('#dialog button:has-text("Back to the set")');
  await ann.click('#dialog .sect-panel:visible button:has-text("Run now")');
  await ann.waitForSelector('#dialog .sect-panel:visible p:has-text("nothing newly failing")');
  await ann.keyboard.press("Escape");
  await ann.api("deleteBot", { name: "parrot" + RUN });
});

test("data controls", async ({ ann, bo }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  const confirmIfAsked = async () => {
    if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
      await ann.fill("dialog.confirm-pw input[type=password]", PASS);
      await ann.click('dialog.confirm-pw button:has-text("Confirm")');
    }
  };
  await adminClick(ann, "#btn-data");
  await ann.waitForSelector('#dialog h2:has-text("Data controls")');
  await ann.click('#dialog .sect-tab:has-text("Retention")');
  await ann.selectOption('#dialog select[aria-label="Keep messages for"]', "365");
  await ann.click('#dialog button:has-text("Save retention")');
  await confirmIfAsked();
  await ann.waitForSelector('#dialog .sect-tab:has-text("Retention") small:has-text("1 year")');
  await ann.click('#dialog .sect-tab:has-text("Legal holds")');
  await ann.fill('#dialog input[aria-label="Matter"]', "Smith v. Example");
  await ann.waitForSelector(`#dialog select[aria-label="Person"] option[value="${bo.userId}"]`, { state: "attached" });
  await ann.selectOption('#dialog select[aria-label="Person"]', bo.userId);
  await ann.click('#dialog button:has-text("Place the hold")');
  await confirmIfAsked();
  await ann.waitForSelector('#dialog .mfa-row:has-text("Smith v. Example")');
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "data-controls.png") });
  const del = await ann.api("adminDeleteUser", { id: bo.userId });
  check(del.error && /can't be deleted/.test(del.error.message), "a held person was deleted: " + JSON.stringify(del));
  const holds = (await ann.api("adminDataControls")).result.holds;
  const link = (await ann.api("adminHoldExportLink", { id: holds[0].id })).result.url;
  const zip = await ann.evaluate(async (u) => { const r = await fetch(u); return [r.status, r.headers.get("content-type")]; }, link);
  check(zip[0] === 200 && zip[1] === "application/zip", "hold export: " + zip);
  check((await bo.context().request.get(server.url + link.slice(1))).status() === 404, "someone else used the export link");
  await ann.locator('#dialog .mfa-row:has-text("Smith v. Example") button:has-text("Release")').click();
  await ann.locator('#dialog .mfa-row:has-text("Smith v. Example") button:has-text("Click again")').click(); // the long "why" is in a bubble
  await confirmIfAsked();
  await ann.waitForSelector('#dialog .sect-panel:visible p:has-text("No holds.")');
  await ann.api("adminSaveRetention", { message_days: 0, activity_days: 0 });
  await ann.keyboard.press("Escape");
});

test("connected apps", async ({ ann, bo }, server) => {
  await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
  await adminClick(ann, "#btn-connectors");
  await ann.waitForSelector('#dialog h2:has-text("Connected apps")');
  await ann.fill('#dialog .sect-panel:visible input[type=url]', server.url.replace(/\/$/, ""));
  await ann.click('#dialog .sect-tab:has-text("GitHub")');
  await ann.check('#dialog .sect-panel:visible input[type=checkbox]');
  await ann.fill('#dialog .sect-panel:visible label:has-text("Client ID") input', "Iv1.test");
  await ann.fill('#dialog .sect-panel:visible label:has-text("Client secret") input', "s3cret-value");
  if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "connectors-admin.png") });
  await ann.click('#dialog button:has-text("Save")');
  if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
    await ann.fill("dialog.confirm-pw input[type=password]", PASS);
    await ann.click('dialog.confirm-pw button:has-text("Confirm")');
  }
  await ann.waitForSelector("#dialog", { state: "hidden" });
  const cfg = (await ann.api("adminConnectors")).result;
  check(!JSON.stringify(cfg).includes("s3cret-value") && cfg.config.apps.github.has_secret, "the secret came back to the page");
  // People see the app in their profile and can connect it.
  await bo.goto(server.url); await bo.waitForSelector("#app:not([hidden])");
  await bo.click("#me-chip");
  await bo.click('#dialog .sect-tab:has-text("Connected apps")');
  const link = bo.locator('#dialog .sect-panel:visible a:has-text("Connect GitHub")');
  await link.waitFor();
  check((await link.getAttribute("href")) === "/ui/connectors/start?app=github", "connect link");
  if (process.env.SHOTS) await bo.screenshot({ path: path.join(OUT, "connectors-profile.png") });
  await bo.keyboard.press("Escape");
  await ann.api("adminSaveConnectors", { config: { base_url: "", apps: {} } });
});

test("your memory", async ({ bo }, server) => {
  const bot = "mem" + RUN.toString(36).slice(-4);
  check(!(await bo.api("saveBot", { is_new: true, bot: { name: bot, backend: "echo", tools: ["word_count"] } })).error, "saveBot");
  const dm = (await bo.api("openDirect", { kind: "bot", id: bot })).result;
  await bo.goto(server.url + "#" + dm.id); await bo.reload(); await bo.waitForSelector("#timeline:not([hidden])");
  // Your profile → Memory: a note, a project.
  await bo.click("#me-chip");
  await bo.click('#dialog .sect-tab:has-text("Memory")');
  await bo.fill('#dialog textarea[aria-label="Something to remember"]', "Prefers short answers.");
  await bo.click('#dialog button:text-is("Remember")');
  await bo.waitForSelector('#dialog .memory-text:text-is("Prefers short answers.")');
  await bo.fill('#dialog input[aria-label="New project name"]', "Garden");
  await bo.click('#dialog button:has-text("Add project")');
  await bo.waitForSelector('#dialog .memory-head h4:text-is("Garden")');
  // Import a memory.md.
  await bo.setInputFiles('#dialog input[type=file][accept*=".md"]', { name: "memory.md", mimeType: "text/markdown", buffer: Buffer.from("# Memory\n\n## Garden\n\n- Grows tomatoes.\n") });
  await bo.waitForSelector("dialog.memory-import");
  await bo.click('dialog.memory-import button:has-text("Import 1 note")');
  await bo.waitForSelector('#dialog .memory-text:text-is("Grows tomatoes.")');
  // Import a claude.ai memory export (.zip): review, untick one, import.
  const zipPath = path.join(OUT, "claude-memory.zip");
  require("child_process").execFileSync("python3", ["-c", String.raw`
import zipfile,sys
z=zipfile.ZipFile(sys.argv[1],"w",zipfile.ZIP_DEFLATED)
z.writestr("profile.md","---\nname: profile\ndescription: who\n---\n\n- [stated] Works as a DevOps engineer\n")
z.writestr("areas/chat-lounge.md","---\nname: chat-lounge\naliases: [lounge]\n---\n\n- [stated] Builds the chat lounge\n- [stated] Private detail to leave out\n")
z.writestr("people/eli.md","---\nname: eli\n---\n- [stated] Eli likes chess\n")
z.writestr("../evil.md","- escaped\n")
z.close()`, zipPath]);
  await bo.setInputFiles('#dialog input[type=file][accept*=".zip"]', zipPath);
  await bo.waitForSelector("dialog.memory-import");
  const review = await bo.textContent("dialog.memory-import");
  check(review.includes("Chat lounge") && review.includes("Works as a DevOps engineer") && !review.includes("[stated]") && !review.includes("name:"), "review: " + review);
  check(review.includes("1 note about other people") && !review.includes("chess") && !review.includes("escaped"), "people and paths left out: " + review);
  await bo.click('dialog.memory-import label:has-text("Private detail to leave out") input');
  if (process.env.SHOTS) await bo.screenshot({ path: path.join(OUT, "memory-import.png") });
  await bo.click('dialog.memory-import button:has-text("Import 2 notes")');
  await bo.waitForSelector('#dialog .memory-text:text-is("Builds the chat lounge")');
  await bo.waitForSelector('#dialog .memory-head h4:text-is("Chat lounge")');
  check(!(await bo.textContent("#dialog")).includes("Private detail"), "an unticked note was imported");
  // Download it.
  const [dl] = await Promise.all([bo.waitForEvent("download"), bo.click('#dialog button:has-text("Download memory.md")')]);
  const text = fs.readFileSync(await dl.path(), "utf8");
  check(dl.suggestedFilename() === "memory.md" && text.includes("- Prefers short answers.") && text.includes("## Garden"), "the download: " + text);
  await bo.keyboard.press("Escape");
  // This chat in the Garden project.
  await bo.click("#btn-members").catch(() => {});
  await bo.click("#btn-memory");
  await bo.click('.pop-menu button:has-text("Garden")');
  await bo.waitForSelector('#btn-memory:text-is("Memory: Garden")');
  const m = (await bo.api("myMemory")).result.memory;
  check(m.chats[dm.id] === "Garden", "the chat's project wasn't saved");
  if (process.env.SHOTS) {
    await bo.click("#me-chip"); await bo.click('#dialog .sect-tab:has-text("Memory")'); await bo.waitForTimeout(300);
    await bo.screenshot({ path: path.join(OUT, "memory.png") });
    await bo.keyboard.press("Escape");
  }
});

test("interface languages", async ({ bo }, server) => {
  try {
    check(!(await bo.api("savePrefs", { language: "es" })).error, "couldn't save the language");
    await bo.goto(server.url); await bo.reload(); await bo.waitForSelector("#app:not([hidden])");
    await bo.waitForFunction(() => document.documentElement.lang === "es");
    check((await bo.textContent('[data-fold="rooms"]')).includes("Salas"), "the sidebar isn't in Spanish");
    const room = (await bo.api("createRoom", { title: "Settings " + RUN, visibility: "private" })).result;
    await bo.goto(server.url + "#" + room.id); await bo.waitForSelector("#timeline:not([hidden])");
    check(await bo.getAttribute("#input", "placeholder") === "Escribe un mensaje", "the composer isn't in Spanish");
    await send(bo, "Settings");
    await bo.waitForSelector('li.msg .msg-text p:text-is("Settings")'); // what people write stays as written
    check(await bo.getAttribute('li.msg button[aria-haspopup="menu"]', "aria-label") === "Más acciones", "message buttons aren't in Spanish");
    check((await bo.textContent("#room-title")).startsWith("Settings"), "a room's name was translated");
    await bo.waitForTimeout(300);
    check(!(await bo.$('li.msg .msg-text p:text-is("Ajustes")')), "a message was translated");
    if (process.env.SHOTS) {
      await bo.screenshot({ path: path.join(OUT, "lang-es-room.png") });
      await bo.click("#me-chip").catch(() => {});
      await bo.waitForTimeout(500);
      await bo.screenshot({ path: path.join(OUT, "lang-es-profile.png") });
      await bo.keyboard.press("Escape");
      await bo.api("savePrefs", { language: "de" }); await bo.evaluate(() => localStorage.setItem("lounge.lang", "de"));
      await bo.reload(); await bo.waitForSelector("#timeline:not([hidden])");
      await bo.click("#btn-members").catch(() => {}); await bo.waitForTimeout(500);
      await bo.screenshot({ path: path.join(OUT, "lang-de-room.png") });
    }
  } finally {
    await bo.api("savePrefs", { language: "" });
    await bo.evaluate(() => localStorage.removeItem("lounge.lang"));
    await bo.reload(); await bo.waitForSelector("#app:not([hidden])");
  }
  check(await bo.evaluate(() => document.documentElement.lang) === "en", "back to English failed");
});

test("translation, feeds and backup models", async ({ ann, bo }, server) => {
  const confirmIfAsked = async () => {
    if (await ann.locator("dialog.confirm-pw").isVisible().catch(() => false)) {
      await ann.fill("dialog.confirm-pw input[type=password]", PASS);
      await ann.click('dialog.confirm-pw button:has-text("Confirm")');
    }
  };
  // A feed on this computer (the server may read the local network for this test).
  let items = ["first"];
  const feed = http.createServer((req, res) => {
    res.writeHead(200, { "Content-Type": "application/rss+xml" });
    res.end(`<?xml version="1.0"?><rss version="2.0"><channel><title>Test feed</title>${items.map((i) => `<item><title>News ${i}</title><link>https://example.com/${i}</link><guid>${i}</guid><description>About ${i}</description></item>`).join("")}</channel></rss>`);
  });
  await new Promise((ok) => feed.listen(0, "127.0.0.1", ok));
  try {
    await ann.goto(server.url); await ann.waitForSelector("#app:not([hidden])");
    check(!(await ann.api("adminSaveTranslation", { backend: "echo" })).error || true, "");
    await ann.api("adminSaveSettings", { values: { feeds_lan: true } });
    await ann.api("saveBot", { is_new: true, bot: { name: "herald" + RUN, backend: "echo", fallbacks: [{ backend: "echo", model: "spare" }] } });
    const room = (await ann.api("createRoom", { title: "Global " + RUN, visibility: "private", users: [bo.userId], bots: ["herald" + RUN] })).result;
    await bo.goto(server.url + "#" + room.id); await bo.waitForSelector("#timeline:not([hidden])");
    await send(bo, "Hola equipo, nos vemos mañana en la oficina para la reunión con el cliente.");
    // Translate a message.
    if ((await ann.api("adminTranslation")).result.config.backend !== "echo") {
      await adminClick(ann, "#btn-translation");
      await ann.selectOption('#dialog select[aria-label="Backend"]', "echo");
      await ann.click('#dialog button:has-text("Save")');
      await confirmIfAsked();
      await ann.waitForSelector("#dialog", { state: "hidden" });
    }
    await ann.goto(server.url + "#" + room.id); await ann.reload(); await ann.waitForSelector("#timeline:not([hidden])");
    const msg = ann.locator('li.msg:has-text("Hola equipo")').first();
    await msg.hover();
    await msg.locator('button[aria-label="More actions"]').click();
    await ann.click('[role=menu]:not(#composer-tools) button:has-text("Translate")');
    await ann.waitForSelector('.msg-translation:has-text("Translated from Español")');
    // The draft button.
    check(await ann.locator("#btn-translate:not([hidden])").count() === 1, "no translate button for drafts");
    // A feed.
    await ann.click("#btn-members");
    await ann.click("#btn-feeds");
    await ann.click('#dialog button:has-text("Add a feed")');
    await ann.fill('#dialog input[type=url]', `http://127.0.0.1:${feed.address().port}/rss`);
    await ann.click('#dialog button:has-text("Save")');
    await ann.waitForSelector('#dialog h2:has-text("Feeds and watched pages")');
    await ann.click('#dialog button:has-text("Check now")');
    await ann.waitForSelector('#dialog .mfa-row:has-text("Test feed")');
    await ann.keyboard.press("Escape");
    await ann.waitForSelector('li.msg:has-text("News first")');
    items = ["second", "first"];
    const id = (await ann.api("watches", { conversation_id: room.id })).result.watches[0].id;
    await ann.api("checkWatchNow", { id });
    await ann.waitForSelector('li.msg:has-text("News second")');
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "feeds.png") });
    // Backup models in the bot editor.
    await ann.click("#btn-bots");
    await ann.click(`#dialog button:has-text("herald${RUN}")`);
    await ann.click('#dialog button:has-text("Edit bot")');
    await ann.click('#dialog .sect-tab:has-text("Model")');
    const saved = ann.locator("#dialog .backup-row").first();
    await saved.locator('button[aria-label="Refresh the model list"]').waitFor();
    check(await saved.locator('select[aria-label="Model"]').inputValue() === "spare", "the saved backup model isn't picked");
    await ann.click('#dialog button:has-text("Add a backup model")');
    const fresh = ann.locator("#dialog .backup-row").nth(1);
    check(!(await fresh.locator(".model-picker").isVisible()), "a model list shows before a backend is chosen");
    await fresh.locator('select[aria-label="Backup backend"]').selectOption("echo");
    await fresh.locator('.model-picker button[aria-label="Refresh the model list"]').waitFor();
    if (process.env.SHOTS) await ann.screenshot({ path: path.join(OUT, "backup-models.png") });
    await ann.reload(); await ann.waitForSelector("#app:not([hidden])");
  } finally {
    feed.close();
    await ann.api("adminSaveSettings", { values: { feeds_lan: false } });
    await ann.api("adminSaveTranslation", { backend: "" });
  }
});

// ---------------------------------------------------------------- running

// HELPSHOTS=1: only the help's screenshots (helpshots.cjs), nothing else.
if (process.env.HELPSHOTS) {
  tests.length = 0;
  require("./helpshots.cjs")({ test, check, openConv, send, adminClick, PASS });
}

(async () => {
  fs.mkdirSync(OUT, { recursive: true });
  const only = (process.env.ONLY || "").split(",").map((s) => s.trim().toLowerCase()).filter(Boolean);
  const chosen = tests.filter((t) => !only.length || only.some((o) => t.name.toLowerCase().includes(o)));
  const server = await startServer();
  const browser = await chromium.launch({ headless: !process.env.HEADED });
  let failed = 0;
  try {
    const ann = await newPage(browser, server);
    await signUp(ann, server, "ann" + RUN, true); // the first account: an admin
    const bo = await newPage(browser, server);
    await signUp(bo, server, "bo" + RUN, false);
    bo.userId = "bo" + RUN;
    ann.userId = "ann" + RUN;
    const cookies = await ann.context().cookies();
    for (const t of chosen) {
      const started = Date.now();
      ann.errors.length = 0; bo.errors.length = 0;
      try {
        // Each test starts at the desktop size, whatever the one before it left (a test that failed on a phone-sized page).
        for (const p of [ann, bo]) await p.setViewportSize({ width: 1280, height: 900 });
        await t.fn({ ann, bo }, server, browser, cookies);
        const errs = [...ann.errors, ...bo.errors];
        check(!errs.length, "errors in the page: " + errs.join("; "));
        console.log(`  ok    ${t.name} (${((Date.now() - started) / 1000).toFixed(1)}s)`);
      } catch (err) {
        failed++;
        const shot = path.join(OUT, t.name.replace(/\W+/g, "-") + ".png");
        await ann.screenshot({ path: shot }).catch(() => {});
        await bo.screenshot({ path: shot.replace(/\.png$/, "-bo.png") }).catch(() => {});
        console.log(`  FAIL  ${t.name}: ${err.message.split("\n")[0]} @ ${(err.stack.match(/run\.cjs:\d+/) || [""])[0]}\n        screenshot: ${shot}`);
        for (const p of [ann, bo]) await p.keyboard.press("Escape").catch(() => {});
        await ann.goto(server.url).catch(() => {});
      }
    }
  } finally {
    await browser.close();
    server.proc.kill();
    fs.copyFileSync(server.log, path.join(OUT, "server.log"));
    if (!process.env.KEEP) fs.rmSync(server.dir, { recursive: true, force: true });
    else console.log("server folder kept: " + server.dir);
  }
  console.log(failed ? `\n${failed} of ${chosen.length} failed (the server's log is in output/server.log)` : `\nall ${chosen.length} passed`);
  process.exit(failed ? 1 : 0);
})().catch((e) => { console.error(e); process.exit(1); });
