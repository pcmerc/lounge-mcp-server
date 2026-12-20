// Lounge — your account: email sign-in, two-step sign-in, passkeys, notifications.

import {
  $, authInfo, authMode, closeStream, confirmPassword, fail, fill, h, post, resetAuthMode, rpc,
  setAuthMode, showAuth, start, state, toast
} from "./app.js";
import {
  action, closeDialog, confirmInline, dialog, editorDialog
} from "./dialogs.js";
import {
  showUsers
} from "./admin.js";


// ---------------------------------------------------------------- email: sign-in page and confirming

// authAlt swaps the sign-in form for another small form (forgot, reset, invite, confirm).
export function authAlt(...children) {
  $("#boot").hidden = true;
  $("#app").hidden = true;
  $("#auth").hidden = false;
  $(".auth-tabs").hidden = true;
  $("#auth-form").hidden = true;
  const alt = $("#auth-alt");
  alt.replaceChildren(...children.filter(Boolean));
  alt.hidden = false;
  alt.querySelector("input")?.focus();
}

export function backToSignIn(label = "Back to sign in") {
  return h("button", { type: "button", class: "link-btn", onclick: () => { setAuthMode("signin"); showAuth(); } }, label);
}

// altForm builds a small form whose submit runs fn (errors show under it).
export function altForm(title, intro, fields, submitLabel, fn, extra) {
  const err = h("p", { class: "form-error", role: "alert" });
  const btn = h("button", { class: "btn btn-primary", type: "submit" }, submitLabel);
  const form = h("form", { class: "stack", novalidate: true }, h("h2", { class: "alt-title" }, title), intro ? h("p", { class: "subtle" }, intro) : null, ...fields, err, btn, extra);
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    err.textContent = "";
    btn.disabled = true;
    try { await fn(); } catch (x) { err.textContent = x.message; } finally { btn.disabled = false; }
  });
  return form;
}

export function showForgot() {
  const login = h("input", { autocomplete: "username", autocapitalize: "none", spellcheck: "false", value: $("#auth-form [name=username]").value });
  const form = altForm("Forgot your password?", "Enter your username or email address. If your account has a confirmed email address, we'll send it a link to choose a new password.",
    [h("label", {}, "Username or email", login)], "Send the link", async () => {
      const r = await post("/ui/auth/forgot", { login: login.value.trim() });
      authAlt(h("h2", { class: "alt-title" }, "Check your email"), h("p", {}, r.message), backToSignIn());
    }, backToSignIn());
  authAlt(form);
}

export function showReset(token) {
  const pw = h("input", { type: "password", autocomplete: "new-password", minlength: "8" });
  const again = h("input", { type: "password", autocomplete: "new-password", minlength: "8" });
  authAlt(altForm("Choose a new password", "This also signs you out everywhere else.",
    [h("label", {}, h("span", {}, "New password ", h("span", { class: "sub" }, "at least 8 characters")), pw), h("label", {}, "New password again", again)],
    "Set password", async () => {
      if (pw.value.length < 8) throw new Error("Passwords need at least 8 characters.");
      if (pw.value !== again.value) throw new Error("The passwords don't match.");
      const r = await post("/ui/auth/reset", { token, password: pw.value });
      if (r.sign_in) { // two-step sign-in is on: the link alone doesn't sign in
        setAuthMode("signin"); showAuth();
        $("#auth-note").textContent = "Your new password is set. Sign in with it.";
        return;
      }
      await start();
      toast("Your new password is set");
    }, backToSignIn()));
}

export async function showInvite(token) {
  let info;
  try { info = await post("/ui/auth/invite", { token }); } catch (err) {
    authAlt(h("h2", { class: "alt-title" }, "Invitation"), h("p", { class: "form-error" }, err.message), backToSignIn());
    return;
  }
  const user = h("input", { autocomplete: "username", autocapitalize: "none", spellcheck: "false", placeholder: "lowercase letters, numbers, . - _" });
  const name = h("input", { autocomplete: "nickname", value: info.display_name || "" });
  const pw = h("input", { type: "password", autocomplete: "new-password", minlength: "8" });
  authAlt(altForm("You're invited", `Create your account for ${info.email}. Your email address is already confirmed.`,
    [h("label", {}, "Username", user), h("label", {}, "Display name", name),
      h("label", {}, h("span", {}, "Password ", h("span", { class: "sub" }, "at least 8 characters")), pw)],
    "Create account", async () => {
      await post("/ui/auth/accept", { token, username: user.value.trim(), display_name: name.value.trim(), password: pw.value });
      await start();
    }, backToSignIn("I already have an account")));
}

// showVerifyGate: the server needs a confirmed email before anything else.
export async function showVerifyGate(note = "") {
  if (!$("#auth-alt").hidden && $("#auth-alt").dataset.gate) return;
  closeStream();
  let info = {};
  try { info = await rpc("myEmail"); } catch { /* shown below */ }
  const email = h("input", { type: "email", autocomplete: "email", value: info.email || "", autocapitalize: "none", spellcheck: "false" });
  const status = h("p", { class: "form-note", role: "status" }, note || (info.email ? `We sent a link to ${info.email}. Open it to continue.` : ""));
  const pw = h("input", { type: "password", autocomplete: "current-password" });
  const pwRow = h("label", {}, "Your password", pw);
  const syncPw = () => { pwRow.hidden = email.value.trim().toLowerCase() === (info.email || ""); };
  email.addEventListener("input", syncPw);
  syncPw();
  const form = altForm("Confirm your email", "This Lounge asks everyone to confirm an email address before joining in.",
    [h("label", {}, "Your email address", email), pwRow, status], info.email ? "Send the link again" : "Send the link", async () => {
      const addr = email.value.trim();
      const r = addr && addr.toLowerCase() !== (info.email || "") ? await rpc("setMyEmail", { email: addr, password: pw.value }) : await rpc("resendVerification");
      pw.value = "";
      info.email = addr.toLowerCase();
      status.textContent = r.sent === false ? "Saved, but the email couldn't be sent. Try again in a moment." : `Sent! Check ${info.email} (and the spam folder), then open the link.`;
    },
    h("div", { class: "row-between" },
      h("button", { type: "button", class: "link-btn", onclick: () => start() }, "I've opened the link"),
      h("button", { type: "button", class: "link-btn", onclick: async () => { await post("/ui/auth/logout"); delete $("#auth-alt").dataset.gate; setAuthMode("signin"); showAuth(); } }, "Sign out")));
  authAlt(form);
  $("#auth-alt").dataset.gate = "1";
}

// ---------------------------------------------------------------- two-step sign-in

// showSecondStep asks for the code after a right password. ch is the server's
// challenge: { ticket, methods: ["totp","email","recovery"], email_hint }.
export function showSecondStep(ch, method) {
  const has = (m) => ch.methods.includes(m);
  method = method || (has("totp") ? "totp" : has("email") ? "email" : "recovery");
  const recovery = method === "recovery";
  const code = h("input", recovery
    ? { autocomplete: "off", autocapitalize: "none", spellcheck: "false", placeholder: "xxxx-xxxx-xxxx", "aria-label": "Recovery code" }
    : { inputmode: "numeric", autocomplete: "one-time-code", pattern: "[0-9 ]*", maxlength: "7", placeholder: "123456", class: "otp-input", "aria-label": "Six-digit code" });
  const status = h("p", { class: "form-note", role: "status" });
  const send = async (quiet) => {
    const res = await fetch("/ui/auth/mfa/send", { method: "POST", headers: { "Content-Type": "application/json", "X-Lounge": "1" }, body: JSON.stringify({ ticket: ch.ticket }) });
    const d = await res.json().catch(() => ({}));
    if (d.restart) return restart(d.error);
    if (!res.ok) { if (!quiet) throw new Error(d.error || "Couldn't send the code."); status.textContent = d.error || ""; return; }
    status.textContent = `We sent a code to ${d.email_hint}. It works for 10 minutes.`;
  };
  const restart = (msg) => { setAuthMode("signin"); showAuth(msg); };
  const others = [];
  const swap = (m, label) => { if (m !== method && has(m)) others.push(h("button", { type: "button", class: "link-btn", onclick: () => showSecondStep(ch, m) }, label)); };
  swap("totp", "Use my authenticator app");
  swap("email", "Email me a code instead");
  swap("recovery", "Use a recovery code");
  const intro = {
    totp: "Enter the six-digit code from your authenticator app.",
    email: ch.email_hint ? `We'll email a code to ${ch.email_hint}.` : "We'll email you a code.",
    recovery: "Enter one of the recovery codes you saved when you set this up. Each one works once.",
  }[method];
  const form = altForm("Two-step sign-in", intro, [h("label", {}, recovery ? "Recovery code" : "Code", code), status], "Continue", async () => {
    const res = await fetch("/ui/auth/mfa/verify", { method: "POST", headers: { "Content-Type": "application/json", "X-Lounge": "1" },
      body: JSON.stringify({ ticket: ch.ticket, method, code: code.value.trim() }) });
    const d = await res.json().catch(() => ({}));
    if (res.ok) {
      if (recovery) toast("Signed in with a recovery code. Make new ones under Your profile → Two-step sign-in.");
      return start();
    }
    if (d.restart) return restart(d.error);
    code.select();
    throw new Error(d.error + (d.tries_left ? ` ${d.tries_left} ${d.tries_left === 1 ? "try" : "tries"} left.` : ""));
  }, h("div", { class: "stack-tight" },
    method === "email" ? h("button", { type: "button", class: "link-btn", onclick: () => send(false).catch((x) => (status.textContent = x.message)) }, "Send another code") : null,
    ...others, backToSignIn("Cancel")));
  authAlt(form);
  if (method === "email") send(true);
}

// ---------------------------------------------------------------- passkeys

// The server speaks base64url; the browser's WebAuthn API wants bytes.
export const b64uToBytes = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(s.length / 4) * 4, "=")), (c) => c.charCodeAt(0));
export const bytesToB64u = (b) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
export const passkeysWork = () => !!window.PublicKeyCredential && window.isSecureContext;

export function getOptions(pk) {
  return { ...pk, challenge: b64uToBytes(pk.challenge),
    allowCredentials: (pk.allowCredentials || []).map((c) => ({ ...c, id: b64uToBytes(c.id), transports: c.transports || undefined })) };
}
export function createOptions(pk) {
  return { ...pk, challenge: b64uToBytes(pk.challenge), user: { ...pk.user, id: b64uToBytes(pk.user.id) },
    excludeCredentials: (pk.excludeCredentials || []).map((c) => ({ ...c, id: b64uToBytes(c.id), transports: c.transports || undefined })) };
}
export function assertionJSON(cred) {
  const r = cred.response;
  return { id: bytesToB64u(cred.rawId), type: cred.type, response: { clientDataJSON: bytesToB64u(r.clientDataJSON),
    authenticatorData: bytesToB64u(r.authenticatorData), signature: bytesToB64u(r.signature), userHandle: r.userHandle ? bytesToB64u(r.userHandle) : "" } };
}

// What the browser says when someone backs out or it can't help.
export function passkeyError(x) {
  if (x.name === "NotAllowedError" || x.name === "AbortError") return ""; // cancelled, or timed out
  if (x.name === "InvalidStateError") return "That device already has a passkey for your account here.";
  if (x.name === "SecurityError") return "This browser won't use passkeys at this address. Open the Lounge by its name over HTTPS.";
  return x.message;
}

export function showPasskeyButton() {
  const on = authInfo.passkeys !== false && passkeysWork() && authMode === "signin";
  $("#btn-passkey").hidden = !on;
  $("#passkey-or").hidden = !on;
}

// Passkeys offered in the username field's autofill, while the sign-in form is up.
export let autofill = null;
export function stopPasskeyAutofill() { autofill?.abort(); autofill = null; }
export async function passkeyAutofill() {
  stopPasskeyAutofill();
  if (authInfo.passkeys === false || !passkeysWork() || !(await PublicKeyCredential.isConditionalMediationAvailable?.())) return;
  const ctl = new AbortController();
  autofill = ctl;
  try {
    const { publicKey } = await post("/ui/auth/passkey/options", {});
    const timer = setTimeout(() => { if (autofill === ctl) passkeyAutofill(); }, publicKey.timeout - 15000); // a fresh challenge before this one runs out
    let cred;
    try { cred = await navigator.credentials.get({ publicKey: getOptions(publicKey), mediation: "conditional", signal: ctl.signal }); }
    finally { clearTimeout(timer); }
    if (autofill !== ctl) return;
    autofill = null;
    await finishPasskeySignIn(cred);
  } catch (x) {
    if (autofill === ctl) autofill = null;
    const msg = passkeyError(x);
    if (msg && !ctl.signal.aborted && !$("#auth-error").textContent) $("#auth-error").textContent = msg; // (a quiet try: it doesn't replace a message already there)
  }
}

export async function passkeySignIn() {
  stopPasskeyAutofill();
  $("#auth-error").textContent = "";
  const btn = $("#btn-passkey");
  btn.disabled = true;
  try {
    const { publicKey } = await post("/ui/auth/passkey/options", {});
    const cred = await navigator.credentials.get({ publicKey: getOptions(publicKey) });
    await finishPasskeySignIn(cred);
  } catch (x) {
    $("#auth-error").textContent = passkeyError(x);
    passkeyAutofill();
  } finally {
    btn.disabled = false;
  }
}

export async function finishPasskeySignIn(cred) {
  await post("/ui/auth/passkey/login", { credential: assertionJSON(cred) });
  $("#auth-form").reset();
  resetAuthMode();
  await start();
}

// passkeyConfirm: "confirm it's you" with a passkey instead of the password.
export async function passkeyConfirm() {
  const { publicKey } = await post("/ui/auth/passkey/confirm-options", {});
  const cred = await navigator.credentials.get({ publicKey: getOptions(publicKey) });
  await post("/ui/auth/passkey/confirm", { credential: assertionJSON(cred) });
}

export async function addPasskey(name) {
  let opts;
  try { opts = await post("/ui/auth/passkey/register-options", {}); } catch (x) {
    if (x.code !== 403 || !/password again/.test(x.message) || !(await confirmPassword())) throw x;
    opts = await post("/ui/auth/passkey/register-options", {});
  }
  let cred;
  try { cred = await navigator.credentials.create({ publicKey: createOptions(opts.publicKey) }); } catch (x) {
    const msg = passkeyError(x);
    if (!msg) return false;
    throw new Error(msg);
  }
  const r = cred.response;
  await post("/ui/auth/passkey/register", { name, credential: { id: bytesToB64u(cred.rawId), type: cred.type, response: {
    clientDataJSON: bytesToB64u(r.clientDataJSON), attestationObject: bytesToB64u(r.attestationObject), transports: r.getTransports?.() || [] } } });
  return true;
}

// devicesFields: where you're signed in, with a sign-out for each.
export function devicesFields() {
  const box = h("div", { class: "stack", id: "devices-section" });
  const when = (t) => {
    const s = (Date.now() - new Date(t)) / 1000;
    return s < 120 ? "now" : s < 3600 ? `${Math.round(s / 60)} min ago` : s < 86400 ? `${Math.round(s / 3600)} h ago` : new Date(t).toLocaleDateString(undefined, { month: "short", day: "numeric" });
  };
  const draw = (r) => {
    const rows = r.devices.map((d) => h("div", { class: "mfa-row" },
      h("div", { class: "stack-tight" }, h("strong", {}, d.agent + (d.this ? " (this device)" : "")),
        h("small", { class: "subtle" }, [d.ip, d.how ? "signed in with " + d.how : "", "since " + new Date(d.created_at).toLocaleDateString(undefined, { month: "short", day: "numeric" }), "last used " + when(d.last_seen)].filter(Boolean).join(" · "))),
      d.this ? null : action("Sign out", async () => { draw(await rpc("signOutDevice", { id: d.id })); toast("Signed out of that device"); }, "btn btn-quiet btn-sm")));
    const others = r.devices.filter((d) => !d.this).length;
    fill(box, h("p", { class: "section-label" }, "Where you're signed in"),
      ...(rows.length ? rows : [h("p", { class: "subtle" }, "Only here.")]),
      others > 1 ? h("div", {}, action("Sign out all other devices", async () => {
        const r = await post("/ui/auth/logout-others"); draw(await rpc("myDevices"));
        const n = r.tokens_revoked || 0; // signing out everywhere revokes your API tokens too
        toast(n === 0 ? "Signed out everywhere else" : n === 1 ? "Signed out everywhere else, and your API token was revoked"
          : `Signed out everywhere else, and your ${n} API tokens were revoked`);
      }, "btn btn-quiet btn-sm")) : null);
  };
  rpc("myDevices").then(draw).catch(() => box.remove());
  return box;
}

// passkeyFields is the profile's passkeys section.
export function passkeyFields() {
  const box = h("div", { class: "stack", id: "passkey-section" });
  const when = (t) => new Date(t).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
  const draw = (st) => {
    state.myPasskeys = st.keys.length;
    if (!st.available && !st.keys.length) { box.replaceChildren(); return; }
    const rows = st.keys.map((k) => {
      const name = h("input", { value: k.name, maxlength: "60", "aria-label": "Passkey name", class: "passkey-name" });
      name.addEventListener("change", async () => { try { draw(await rpc("passkeyRename", { id: k.id, name: name.value })); } catch (x) { fail(x); } });
      const del = action("Remove", async () => {
        if (!confirmInline(del, "Click again to remove")) return;
        draw(await rpc("passkeyRemove", { id: k.id }));
        toast("Passkey removed. Also delete it on the device, or it will keep offering it.");
      }, "btn btn-danger-quiet btn-sm");
      const where = location.hostname !== k.rp_id ? ` · for ${k.rp_id}` : "";
      return h("div", { class: "mfa-row" },
        h("div", { class: "stack-tight" }, name,
          h("small", { class: "subtle" }, `Added ${when(k.created_at)}` + (k.last_used ? ` · last used ${when(k.last_used)}` : " · not used yet") + (k.synced ? " · synced" : "") + where)),
        del);
    });
    const add = st.available && passkeysWork() && st.keys.length < st.max ? action("Add a passkey", async () => {
      if (await addPasskey("")) {
        draw(await rpc("passkeyStatus"));
        toast("Passkey added. Next time, choose “Sign in with a passkey”.");
      }
    }, "btn btn-quiet btn-sm") : null;
    box.replaceChildren(...[
      h("p", { class: "section-label" }, "Passkeys"),
      h("p", { class: "subtle" }, "Sign in with your phone, a security key, Windows Hello, Touch ID or a password manager instead of your password. Nothing to type, and nothing a fake site can steal. A passkey counts as two-step sign-in on its own."),
      !st.available ? h("p", { class: "subtle" }, "An admin turned passkeys off on this server for now.") :
        !passkeysWork() ? h("p", { class: "subtle" }, "Passkeys need the Lounge opened by its name over HTTPS, in a browser that supports them.") : null,
      ...rows, add ? h("div", {}, add) : null].filter(Boolean));
  };
  rpc("passkeyStatus").then(draw).catch(() => box.remove());
  return box;
}

// qrSvg draws a QR code (rows of "0"/"1" from the server) with a quiet zone.
export function qrSvg(rows) {
  const NS = "http://www.w3.org/2000/svg", n = rows.length, q = 4;
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", `0 0 ${n + 2 * q} ${n + 2 * q}`);
  svg.setAttribute("class", "qr");
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", "QR code for your authenticator app");
  svg.setAttribute("shape-rendering", "crispEdges");
  const bg = document.createElementNS(NS, "rect");
  bg.setAttribute("width", "100%"); bg.setAttribute("height", "100%"); bg.setAttribute("fill", "#fff");
  let d = "";
  rows.forEach((row, y) => { for (let x = 0; x < row.length; x++) if (row[x] === "1") d += `M${x + q} ${y + q}h1v1h-1z`; });
  const path = document.createElementNS(NS, "path");
  path.setAttribute("d", d); path.setAttribute("fill", "#000");
  svg.append(bg, path);
  return svg;
}

// recoveryNote shows freshly made recovery codes once, to copy or download.
export function recoveryNote(codes) {
  const text = codes.join("\n");
  const copy = h("button", { type: "button", class: "btn btn-quiet btn-sm" }, "Copy");
  copy.addEventListener("click", async () => { try { await navigator.clipboard.writeText(text); copy.textContent = "Copied"; } catch { copy.textContent = "Select and copy them"; } });
  const save = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => {
    const a = h("a", { href: URL.createObjectURL(new Blob([`Lounge recovery codes for @${state.me.id}\nEach works once.\n\n${text}\n`], { type: "text/plain" })), download: `lounge-recovery-codes-${state.me.id}.txt` });
    a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  } }, "Download");
  return h("div", { class: "pw-note" },
    h("p", {}, h("strong", {}, "Your recovery codes")),
    h("p", { class: "subtle" }, "If you lose your phone or can't get email, each of these signs you in once. Keep them somewhere safe, like a password manager. They aren't shown again."),
    h("ol", { class: "recovery-codes" }, codes.map((c) => h("li", {}, h("code", {}, c)))),
    h("div", { class: "row-end" }, copy, save));
}

// mfaFields is the profile's two-step sign-in section.
export function mfaFields() {
  const box = h("div", { class: "stack", id: "mfa-section" });
  let extra = null; // a setup panel or new recovery codes, kept across redraws
  const draw = (st) => {
    if (!st.available && !st.totp && !st.email) { box.replaceChildren(); return; }
    const on = st.totp || st.email;
    const rows = [];
    const methodRow = (label, isOn, hint, turnOn, off) => {
      const turnOff = isOn ? action("Turn off", async () => {
        if (!confirmInline(turnOff, "Click again to turn off")) return;
        extra = null;
        draw(await rpc("mfaDisable", { method: off }));
        toast(`${label}: off`);
      }, "btn btn-danger-quiet btn-sm") : null;
      return h("div", { class: "mfa-row" },
        h("div", {}, h("strong", {}, label, isOn ? h("span", { class: "ok" }, "✓ On") : null), h("small", { class: "subtle" }, hint)),
        turnOff || turnOn);
    };
    rows.push(methodRow("Authenticator app", st.totp, "Google Authenticator, 1Password, Authy, Microsoft Authenticator and others.",
      st.available ? action("Set up", async () => {
        const s = await rpc("mfaBeginTOTP");
        const code = h("input", { inputmode: "numeric", autocomplete: "one-time-code", maxlength: "7", placeholder: "123456", class: "otp-input", "aria-label": "Code from the app" });
        const confirm = action("Turn on", async () => {
          const r = await rpc("mfaConfirmTOTP", { code: code.value.trim() });
          extra = recoveryNote(r.recovery_codes);
          draw(await rpc("mfaStatus"));
          toast("Two-step sign-in is on");
        }, "btn btn-primary");
        code.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); confirm.click(); } });
        extra = h("div", { class: "mfa-setup" },
          qrSvg(s.qr),
          h("div", { class: "stack" },
            h("p", {}, "1. Scan this with your authenticator app (or tap ", h("a", { href: s.uri, class: "inline-link" }, "open in app"), " on this device)."),
            h("p", { class: "subtle" }, "Can't scan? Add an account by hand with this key (time-based):"),
            h("code", { class: "mfa-secret" }, s.secret.match(/.{1,4}/g).join(" ")),
            h("p", {}, "2. Enter the code it shows."),
            h("div", { class: "pw-row" }, code, confirm),
            h("p", { class: "subtle" }, "The key expires in 15 minutes if you don't finish.")));
        draw(st);
        code.focus();
      }, "btn btn-quiet btn-sm") : null, "totp"));
    rows.push(methodRow("Codes by email", st.email,
      st.email_ready ? `A code is sent to ${st.email_address} each time you sign in.` :
        !st.mail_ready ? "Email isn't set up on this server." : "Confirm an email address above first.",
      st.available && st.email_ready ? action("Set up", async () => {
        const r = await rpc("mfaBeginEmail");
        const code = h("input", { inputmode: "numeric", autocomplete: "one-time-code", maxlength: "7", placeholder: "123456", class: "otp-input", "aria-label": "Code from the email" });
        const confirm = action("Turn on", async () => {
          const res = await rpc("mfaConfirmEmail", { code: code.value.trim() });
          extra = recoveryNote(res.recovery_codes);
          draw(await rpc("mfaStatus"));
          toast("Two-step sign-in is on");
        }, "btn btn-primary");
        code.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); confirm.click(); } });
        extra = h("div", { class: "stack" }, h("p", {}, `We sent a code to ${r.email_hint}. Enter it to turn this on.`), h("div", { class: "pw-row" }, code, confirm));
        draw(st);
        code.focus();
      }, "btn btn-quiet btn-sm") : null, "email"));
    if (on) {
      rows.push(h("div", { class: "mfa-row" },
        h("div", {}, h("strong", {}, "Recovery codes "),
          h("small", { class: st.recovery_left <= 2 ? "warn-text" : "subtle" }, `${st.recovery_left} left. Each signs you in once if you can't get a code.`)),
        action("Make new codes", async () => {
          const r = await rpc("mfaNewRecoveryCodes");
          extra = recoveryNote(r.recovery_codes);
          draw(await rpc("mfaStatus"));
        }, "btn btn-quiet btn-sm")));
    }
    box.replaceChildren(...[
      h("p", { class: "section-label" }, "Two-step sign-in"),
      h("p", { class: "subtle" }, on ? "Signing in asks for your password and a code." :
        "Add a code to your sign-in, so a stolen password alone isn't enough."),
      !st.available ? h("p", { class: "subtle" }, "An admin turned off setting up two-step sign-in; what you have keeps working.") : null,
      ...rows, extra].filter(Boolean));
  };
  rpc("mfaStatus").then(draw).catch(() => box.remove());
  return box;
}

// appearanceFields: light, dark or the system's, and a colour theme. Changes
// show at once and are saved to your account.
export const PALETTES = [
  ["linen", "Linen", ["#F3F1EA", "#FAF9F5", "#B5653F"]],
  ["felt", "Felt", ["#1F3B36", "#EBF0EC", "#B9832B"]],
  ["ocean", "Ocean", ["#1E3A5F", "#EAF0F6", "#C46F1E"]],
  ["plum", "Plum", ["#3B2346", "#F2EDF4", "#B04A70"]],
  ["ember", "Ember", ["#4A2418", "#F6EFEA", "#A86F14"]],
  ["graphite", "Graphite", ["#2B2F33", "#EFF0F1", "#2F6CC4"]],
];
export function appearanceFields() {
  const cur = window.loungeTheme?.get() || { mode: "system", palette: "linen" };
  let mode = cur.mode, palette = cur.palette;
  const status = h("small", { class: "subtle", role: "status" });
  const save = async () => {
    window.loungeTheme?.set(mode, palette);
    try {
      await rpc("setMyTheme", { theme: mode, palette });
      state.me.theme = mode === "system" ? undefined : mode;
      state.me.palette = palette === "linen" ? undefined : palette;
      status.textContent = "Saved to your account.";
    } catch (err) { status.textContent = "Shown here, but not saved: " + err.message; }
  };
  const modes = h("div", { class: "theme-modes", role: "radiogroup", "aria-label": "Light or dark" },
    [["system", "Match system"], ["light", "Light"], ["dark", "Dark"]].map(([v, l]) => h("label", {},
      h("input", { type: "radio", name: "theme-mode", value: v, checked: v === mode, onchange: () => { mode = v; save(); } }), l)));
  const swatches = PALETTES.map(([v, label, chips]) => h("button", {
    type: "button", class: "palette", "aria-pressed": String(v === palette), onclick: (e) => {
      palette = v;
      for (const b of e.currentTarget.parentElement.children) b.setAttribute("aria-pressed", String(b === e.currentTarget));
      save();
    },
  }, h("span", { class: "chips", "aria-hidden": "true" }, chips.map((c) => h("span", { style: `background:${c}` }))), h("strong", {}, label)));
  return h("div", { class: "stack" },
    h("p", { class: "section-label" }, "Appearance"),
    h("p", { class: "subtle" }, "How the Lounge looks for you, on every device you sign in on. Everyone's own colours stay as they chose."),
    modes,
    h("div", { class: "palettes", role: "group", "aria-label": "Colour theme" }, swatches),
    status);
}

// notifyFields: email me when I'm away and someone messages or mentions me.
// Saved as soon as it changes.
export function notifyFields() {
  const box = h("div", { class: "stack", id: "notify-section" });
  rpc("myEmail").then((info) => {
    const n = state.me.notify || { email: false, direct: true, mentions: true, bots: false, preview: false };
    const ready = info.mail_ready && info.email && info.verified;
    const box_ = (key, label, sub) => {
      const x = h("input", { type: "checkbox", checked: !!n[key], name: "notify-" + key });
      return [x, h("label", { class: "pick-check" }, x, h("span", {}, label, sub ? [" ", h("span", { class: "subtle" }, sub)] : null))];
    };
    const [on, onRow] = box_("email", "Email me when I'm away", "");
    const [direct, directRow] = box_("direct", "Direct messages from people", "");
    const [mentions, mentionsRow] = box_("mentions", "When someone @mentions me", "in rooms and groups, by people or bots");
    const [bots, botsRow] = box_("bots", "Bots' replies in my direct chats", "handy for long jobs like pictures and videos");
    const [preview, previewRow] = box_("preview", "Include the message text", "otherwise just who wrote and where");
    const status = h("small", { class: "subtle", role: "status" });
    const subs = h("div", { class: "stack notify-subs" }, directRow, mentionsRow, botsRow, previewRow);
    const sync = () => { subs.hidden = !on.checked && !state.me.notify?.push; };
    const save = async () => {
      sync();
      try {
        const r = await rpc("setMyNotifications", { email: on.checked, push: !!state.me.notify?.push, direct: direct.checked, mentions: mentions.checked, bots: bots.checked, preview: preview.checked });
        state.me.notify = r.notify || undefined;
        status.textContent = on.checked ? `Saved. Emails go to ${info.email}.` : "Saved: no notification emails.";
      } catch (err) { status.textContent = err.message; on.checked = !!state.me.notify?.email; sync(); }
    };
    for (const x of [on, direct, mentions, bots, preview]) x.addEventListener("change", save);
    if (!ready) on.disabled = !n.email;
    sync();
    box.replaceChildren(...[h("p", { class: "section-label" }, "Notifications"),
      pushFields(n, () => ({ email: on.checked, direct: direct.checked, mentions: mentions.checked, bots: bots.checked, preview: preview.checked }), subs, sync),
      h("p", { class: "subtle" }, "If you've been away for a few minutes, the Lounge can email you about what you missed: at most one email every half hour, nothing if you come back first."),
      !info.mail_ready ? h("p", { class: "subtle warn-text" }, "Email isn't set up on this server yet; ask an admin.")
        : !info.email || !info.verified ? h("p", { class: "subtle warn-text" }, "Confirm an email address above to turn these on.") : null,
      onRow, subs, status].filter(Boolean));
  }).catch(() => box.remove());
  return box;
}

// ---------------------------------------------------------------- notifications on this device

export const pushWorks = () => "serviceWorker" in navigator && "PushManager" in window && "Notification" in window && window.isSecureContext;
export const b64uKey = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(s.length / 4) * 4, "=")), (c) => c.charCodeAt(0));

export async function swRegistration() {
  if (!("serviceWorker" in navigator)) return null;
  return navigator.serviceWorker.getRegistration("/") || navigator.serviceWorker.register("/sw.js", { scope: "/" });
}

// pushFields: "Notifications on this device", in Your profile's
// notifications section. read gives the other choices (the kinds apply to
// both).
export function pushFields(n, read, subs, sync) {
  const box = h("div", { class: "stack-tight" });
  const status = h("small", { class: "subtle", role: "status" });
  const ios = /iPhone|iPad/.test(navigator.userAgent) && !navigator.standalone && !matchMedia("(display-mode: standalone)").matches;
  const draw = async () => {
    if (!pushWorks()) {
      box.replaceChildren(h("p", { class: "subtle" }, ios
        ? "On iPhone and iPad, notifications work once the Lounge is on your home screen: Share → Add to Home Screen, then open it from there."
        : !window.isSecureContext ? "Notifications on this device need the Lounge opened over HTTPS." : "This browser can't show notifications."));
      return;
    }
    const reg = await swRegistration();
    const sub = reg && await reg.pushManager.getSubscription();
    const on = !!sub && !!state.me.notify?.push && Notification.permission === "granted";
    const toggle = h("input", { type: "checkbox", checked: on });
    toggle.addEventListener("change", async () => {
      toggle.disabled = true; status.textContent = "";
      try {
        if (toggle.checked) await pushOn(); else await pushOff();
        const r = await rpc("setMyNotifications", { ...read(), push: toggle.checked });
        state.me.notify = r.notify || undefined;
        sync();
        status.textContent = toggle.checked ? "On for this device." : "Off for this device.";
      } catch (err) { status.textContent = pushError(err); toggle.checked = !toggle.checked; }
      toggle.disabled = false;
      draw();
    });
    const test = on ? h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => {
      try { await rpc("pushTest", {}); status.textContent = "Sent. It should show in a moment (switch to another app or tab to see it)."; } catch (err) { status.textContent = err.message; }
    } }, "Send a test") : null;
    fill(box, h("label", { class: "pick-check" }, toggle, h("span", {}, "Notifications on this device ",
      h("span", { class: "subtle" }, "right away, when you're not looking at the Lounge"))),
      Notification.permission === "denied" ? h("p", { class: "subtle warn-text" }, "This browser blocks notifications from the Lounge: allow them in its site settings.") : null,
      test ? h("div", {}, test) : null, status);
  };
  draw().catch(() => box.remove());
  return box;
}

// pushError turns the browser's terse push errors into something to act on.
export function pushError(err) {
  const m = String(err?.message || err);
  if (err?.name === "NotAllowedError" || /permission denied|not allowed/i.test(m))
    return "The browser didn't allow notifications for this site. Allow them in its site settings (the icon left of the address), then try again.";
  if (err?.name === "AbortError" || /push service/i.test(m))
    return "The browser couldn't reach its push service. In Brave, turn on \"Use Google services for push messaging\" in Settings → Privacy; otherwise try again in a moment.";
  if (err?.name === "InvalidStateError")
    return "This device's notification registration is stale. Turn notifications off, reload the page, and turn them on again.";
  return "Couldn't turn on notifications: " + m;
}

export async function pushOn() {
  if (await Notification.requestPermission() !== "granted") throw new Error("The browser didn't allow notifications.");
  const info = await rpc("pushInfo", {});
  const reg = await swRegistration();
  await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  const key = b64uKey(info.public_key);
  if (sub && sub.options?.applicationServerKey) { // made with another key: start over
    const old = new Uint8Array(sub.options.applicationServerKey);
    if (old.length !== key.length || old.some((x, i) => x !== key[i])) { await sub.unsubscribe(); sub = null; }
  }
  sub = sub || await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
  await rpc("pushSubscribe", { subscription: sub.toJSON(), agent: navigator.userAgent });
}

// relinkPush tells the server again which sign-in this browser's
// notifications belong to (so signing out here stops them).
export async function relinkPush(reg) {
  try {
    if (!state.me || typeof Notification === "undefined" || Notification.permission !== "granted") return;
    const sub = await reg?.pushManager?.getSubscription();
    if (sub) await rpc("pushSubscribe", { subscription: sub.toJSON(), agent: navigator.userAgent });
  } catch { /* not signed in yet, or push not set up here */ }
}

export async function pushOff() {
  const reg = await swRegistration();
  const sub = reg && await reg.pushManager.getSubscription();
  if (sub) {
    await rpc("pushUnsubscribe", { endpoint: sub.endpoint }).catch(() => {});
    await sub.unsubscribe().catch(() => {});
  }
}

// The service worker asks to open a conversation (a notification clicked).
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.addEventListener("message", (e) => {
    if (e.data?.type !== "open") return;
    const u = new URL(e.data.url, location.origin);
    if (u.origin === location.origin) location.hash = u.hash;
  });
  // Installed as an app, or with notifications on: keep the worker registered.
  addEventListener("load", () => { if (window.isSecureContext) navigator.serviceWorker.register("/sw.js", { scope: "/" }).catch(() => {}); });
}

// emailFields is the profile's email section.
export function emailFields() {
  const box = h("div", { class: "stack" }, h("p", { class: "section-label" }, "Email"), h("p", { class: "subtle" }, "Loading…"));
  rpc("myEmail").then((info) => {
    const input = h("input", { type: "email", autocomplete: "email", value: info.email || "", placeholder: "you@example.com", autocapitalize: "none", spellcheck: "false" });
    const status = h("p", { class: "subtle" });
    const show = () => {
      status.replaceChildren(!info.email ? "Only you and admins see it. It lets you reset a forgotten password." :
        info.verified ? h("span", { class: "ok" }, "✓ Confirmed") :
          [h("span", { class: "warn-text" }, "Not confirmed yet. "), info.mail_ready ? "Open the link we sent, or send it again." : "Email isn't set up on this server yet."]);
    };
    show();
    const pw = h("input", { type: "password", autocomplete: "current-password", placeholder: "your password, to change it", "aria-label": "Your current password" });
    const save = action("Save email", async () => {
      const r = await rpc("setMyEmail", { email: input.value.trim(), password: pw.value });
      pw.value = "";
      Object.assign(info, r);
      show();
      sync();
      toast(r.sent ? `We sent a confirmation link to ${r.email}` : "Email saved");
    }, "btn btn-quiet");
    const resend = action("Send the link again", async () => { await rpc("resendVerification"); toast(`Sent to ${info.email}`); }, "btn btn-quiet");
    const sync = () => {
      const changed = input.value.trim().toLowerCase() !== (info.email || "");
      resend.hidden = !info.email || info.verified || !info.mail_ready || changed;
      pw.hidden = !changed;
      save.hidden = !changed;
    };
    input.addEventListener("input", sync);
    sync();
    box.replaceChildren(h("p", { class: "section-label" }, "Email"), h("div", { class: "pw-row" }, input, save, resend), pw, status);
  }).catch(() => box.remove());
  return box;
}

// --- admin: email server

export async function showEmailSettings() {
  const res = await rpc("adminMailSettings");
  const c = res.settings || { security: "starttls", port: 587, base_url: location.origin };
  const f = {
    host: h("input", { value: c.host || "", placeholder: "smtp.example.com", spellcheck: "false" }),
    port: h("input", { type: "number", min: "1", max: "65535", value: c.port || 587 }),
    security: h("select", {}, [["starttls", "STARTTLS (usually port 587)"], ["tls", "TLS (usually port 465)"], ["none", "None (a relay on your own network, usually port 25)"]]
      .map(([v, l]) => h("option", { value: v, selected: v === c.security }, l))),
    user: h("input", { value: c.username || "", autocomplete: "off", placeholder: "often your full email address" }),
    pass: h("input", { type: "password", autocomplete: "new-password", placeholder: c.has_password ? "unchanged" : "" }),
    from: h("input", { type: "email", value: c.from || "", placeholder: "lounge@example.com" }),
    fromName: h("input", { value: c.from_name || "Lounge", maxlength: "100" }),
    base: h("input", { value: c.base_url || location.origin, spellcheck: "false" }),
    skip: h("input", { type: "checkbox", checked: !!c.skip_verify }),
    testTo: h("input", { type: "email", placeholder: "where to send a test", value: "" }),
  };
  f.security.addEventListener("change", () => { f.port.value = { starttls: 587, tls: 465, none: 25 }[f.security.value]; });
  const status = h("p", { class: "subtle", role: "status" });
  const read = () => ({ host: f.host.value.trim(), port: Number(f.port.value) || 0, security: f.security.value, username: f.user.value.trim(),
    password: f.pass.value, from: f.from.value.trim(), from_name: f.fromName.value.trim(), base_url: f.base.value.trim(), skip_verify: f.skip.checked });
  const acts = [];
  if (res.configured) acts.push(action("Turn off email", async () => {
    if (!confirmInline(acts[0], "Click again to turn off")) return;
    await rpc("adminSaveMailSettings", { clear: true });
    closeDialog(true); toast("Email turned off");
  }, "btn btn-danger-quiet"));
  acts.push(h("span", { class: "spacer" }), action("Send test", async () => {
    status.textContent = "Sending…";
    const r = await rpc("adminTestMail", { ...read(), to: f.testTo.value.trim() });
    status.textContent = r.ok ? `Sent. Check ${f.testTo.value.trim()}.` : "Couldn't send: " + r.error;
  }), action("Save", async () => {
    await rpc("adminSaveMailSettings", read());
    ed.dirty.clean();
    closeDialog(true); toast("Email settings saved");
  }, "btn btn-primary"));
  const serverPart = h("div", { class: "stack" },
    h("div", { class: "grid-2" }, h("label", {}, "SMTP server", f.host), h("label", {}, "Port", f.port)),
    h("label", {}, "Security", f.security),
    h("div", { class: "grid-2" }, h("label", {}, "Username", f.user), h("label", {}, h("span", {}, "Password ", h("span", { class: "sub" }, "for many providers, an app password")), f.pass)),
    h("label", { class: "pick-check" }, f.skip, h("span", {}, "Don't check the server's certificate ", h("span", { class: "subtle" }, "only for a server on your own network with a self-signed certificate"))));
  const senderPart = h("div", { class: "stack" },
    h("div", { class: "grid-2" }, h("label", {}, "Send from", f.from), h("label", {}, "Sender name", f.fromName)),
    h("label", {}, h("span", {}, "The Lounge's address ", h("span", { class: "sub" }, "for links in emails, as people open it")), f.base));
  const testPart = h("div", { class: "stack" }, h("label", {}, h("span", {}, "Send a test to ", h("span", { class: "sub" }, "then press Send test below")), f.testTo), status);
  const ed = editorDialog({
    title: "Email",
    remember: "email",
    actions: acts,
    sections: [
      { id: "server", label: "Server", hint: "An SMTP server for invitations, confirming people's email addresses, password resets, and a note when a password changes. Your email provider's help pages list these settings.",
        summary: () => f.host.value.trim(),
        els: serverPart },
      { id: "sender", label: "Sender", hint: "Who emails come from, and where their links point.", summary: () => f.from.value.trim(),
        els: senderPart },
      { id: "test", label: "Test", hint: "Send a test email with these settings (before saving them).", els: testPart },
    ],
    watch: [serverPart, senderPart], // a test address isn't a change to keep
    what: "email settings",
  });
}

export function inviteUser() {
  const email = h("input", { type: "email", placeholder: "sam@example.com", autocapitalize: "none", spellcheck: "false" });
  const name = h("input", { maxlength: "80", placeholder: "optional" });
  const admin = h("input", { type: "checkbox" });
  const send = h("input", { type: "checkbox", checked: true });
  dialog({
    form: true,
    title: "Invite by email",
    body: h("div", { class: "stack" },
      h("p", { class: "subtle" }, "They get a link to create their own account (even when sign-ups are closed), with this email address already confirmed. The link works once, for 7 days (24 hours if it makes them an admin)."),
      h("div", { class: "grid-2" }, h("label", {}, "Email address", email), h("label", {}, "Display name", name)),
      h("label", { class: "pick-check" }, admin, h("span", {}, "Make them an admin")),
      h("label", { class: "pick-check" }, send, h("span", {}, "Email the invitation ", h("span", { class: "subtle" }, "(otherwise, copy the link and send it yourself)")))),
    actions: [action("Invite", async () => {
      const r = await rpc("adminInvite", { email: email.value.trim(), display_name: name.value.trim(), admin: admin.checked, send: send.checked });
      const copy = h("button", { type: "button", class: "btn btn-quiet" }, "Copy link");
      copy.addEventListener("click", async () => { try { await navigator.clipboard.writeText(r.link); copy.textContent = "Copied"; } catch { copy.textContent = "Select and copy it"; } });
      await showUsers(h("div", { class: "pw-note" },
        h("p", {}, r.sent ? `Invitation sent to ${r.email}.` : r.error ? r.error : `Invitation for ${r.email}. Send them this link:`),
        h("div", { class: "pw-row" }, h("code", {}, r.link), copy)));
    }, "btn btn-primary")],
  });
  email.focus();
}

export function editUserEmail(u) {
  const email = h("input", { type: "email", value: u.email || "", autocapitalize: "none", spellcheck: "false" });
  const verified = h("input", { type: "checkbox", checked: !!u.email_verified });
  const send = h("input", { type: "checkbox", checked: !u.email_verified });
  dialog({
    form: true,
    title: `Email for ${u.display_name || u.id}`,
    body: h("div", { class: "stack" },
      h("label", {}, "Email address", email),
      h("label", { class: "pick-check" }, verified, h("span", {}, "Mark it confirmed ", h("span", { class: "subtle" }, "only if you know it's theirs"))),
      h("label", { class: "pick-check" }, send, h("span", {}, "Otherwise, send them a link to confirm it"))),
    actions: [action("Save", async () => {
      const r = await rpc("adminSetEmail", { id: u.id, email: email.value.trim(), verified: verified.checked, send: send.checked && !verified.checked });
      await showUsers(r.error ? h("p", { class: "form-error" }, r.error) : null);
      toast(r.sent ? `Sent a confirmation link to ${r.email}` : "Email saved");
    }, "btn btn-primary")],
  });
}
