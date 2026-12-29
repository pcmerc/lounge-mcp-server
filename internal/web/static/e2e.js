// Lounge — end-to-end encrypted direct chats (WebCrypto in the browser).

import {
  $, fill, h, profileOf, renderHeader, rpc, state, toast
} from "./app.js";
import {
  clearAttachments, looksLikeProgram, programsOn, renderAttachments
} from "./media.js";
import {
  clearReply, onlyEmoji, renderMarkdown
} from "./chat.js";
import {
  action, closeDialog, confirmInline, dialog
} from "./dialogs.js";
import {
  findMsg
} from "./social.js";


// ---------------------------------------------------------------- end-to-end encryption
//
// Keys: an ECDH P-256 pair per person, the private half encrypted with a key
// from their encryption passphrase (PBKDF2, 600,000 rounds) before it goes to
// the server. A chat key (AES-256-GCM) per encrypted chat, wrapped for each
// person with a one-time ECDH key + HKDF. Messages: AES-GCM with the chat id
// as associated data. Nothing readable leaves this browser.
//
// Recovery: a second copy of the private key, encrypted with a random
// recovery code (120 bits, shown once). With it someone who forgot their
// passphrase sets a new one and keeps their key, so their chats stay readable.

export const E2E_ITER = 600000;
export const RECOVERY_ITER = 150000; // the code is random, so fewer rounds do
const CODE_ABC = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"; // no 0/O or 1/I
export const enc8 = (s) => new TextEncoder().encode(s);
export const dec8 = (b) => new TextDecoder().decode(b);
export const toB64 = (buf) => { const b = new Uint8Array(buf); let s = ""; for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000)); return btoa(s); };
export const fromB64 = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
export const rand = (n) => crypto.getRandomValues(new Uint8Array(n));
export const P256 = { name: "ECDH", namedCurve: "P-256" };

// redrawHeader: the conversation's header, when one is open.
const redrawHeader = () => { if (state.current) renderHeader(); };

export function e2eOn(convId) { return !!state.e2e.status.get(convId)?.enabled; }
export function e2eSupported() { return !!(window.isSecureContext && crypto?.subtle); }

// IndexedDB keeps an unlocked key on this device (as a key the page can use
// but never read out), when the person asks to be remembered.
export function idb() {
  return new Promise((ok, bad) => {
    const r = indexedDB.open("lounge-e2e", 1);
    r.onupgradeneeded = () => r.result.createObjectStore("keys");
    r.onsuccess = () => ok(r.result);
    r.onerror = () => bad(r.error);
  });
}
export async function idbGet(k) { try { const db = await idb(); return await new Promise((ok) => { const q = db.transaction("keys").objectStore("keys").get(k); q.onsuccess = () => ok(q.result); q.onerror = () => ok(null); }); } catch { return null; } }
export async function idbPut(k, v) { try { const db = await idb(); await new Promise((ok) => { const t = db.transaction("keys", "readwrite"); t.objectStore("keys").put(v, k); t.oncomplete = ok; t.onerror = ok; }); } catch { /* not kept */ } }
export async function e2eForgetDevice() {
  state.e2e.priv = null; state.e2e.keyId = ""; state.e2e.convKeys.clear(); state.e2e.plain.clear(); state.e2e.files.clear();
  for (const u of state.e2e.fileURLs.values()) u.then((x) => URL.revokeObjectURL(x)).catch(() => {});
  state.e2e.fileURLs.clear();
  try { indexedDB.deleteDatabase("lounge-e2e"); } catch { /* nothing kept */ }
}

export async function passKey(pass, salt, iter) {
  const base = await crypto.subtle.importKey("raw", enc8(pass), "PBKDF2", false, ["deriveKey"]);
  return crypto.subtle.deriveKey({ name: "PBKDF2", hash: "SHA-256", salt, iterations: iter }, base, { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
}

// newRecoveryCode: 24 characters in groups of four (120 random bits).
export function newRecoveryCode() {
  const b = rand(24);
  let out = "";
  for (let i = 0; i < 24; i++) out += CODE_ABC[b[i] % 32] + (i % 4 === 3 && i < 23 ? "-" : "");
  return out;
}
export const normCode = (s) => s.toUpperCase().replace(/[^A-Z0-9]/g, "");

// wrapWith encrypts the private key with a passphrase or recovery code.
export async function wrapWith(pkcs8, secret, iter) {
  const salt = rand(16), iv = rand(12);
  const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv }, await passKey(secret, salt, iter), pkcs8);
  return { salt: toB64(salt), iter, iv: toB64(iv), ct: toB64(ct) };
}
export async function unwrapWith(w, secret) {
  return crypto.subtle.decrypt({ name: "AES-GCM", iv: fromB64(w.iv) }, await passKey(secret, fromB64(w.salt), w.iter), fromB64(w.ct));
}

// e2eCreateKey makes a key pair; it returns the key and its recovery code.
export async function e2eCreateKey(pass, remember) {
  const pair = await crypto.subtle.generateKey(P256, true, ["deriveBits"]);
  const pkcs8 = await crypto.subtle.exportKey("pkcs8", pair.privateKey);
  const pub = await crypto.subtle.exportKey("raw", pair.publicKey);
  const code = newRecoveryCode();
  const k = await rpc("setE2EKey", { public: toB64(pub), wrapped: await wrapWith(pkcs8, pass, E2E_ITER), recovery: await wrapWith(pkcs8, normCode(code), RECOVERY_ITER) });
  const priv = await crypto.subtle.importKey("pkcs8", pkcs8, P256, false, ["deriveBits"]);
  await e2eUse(k, priv, remember);
  return { key: k, code };
}

// showRecoveryCode shows a new recovery code once, until it's been kept.
export function showRecoveryCode(code, then) {
  const kept = h("input", { type: "checkbox" });
  const copy = h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => {
    try { await navigator.clipboard.writeText(code); copy.textContent = "Copied"; } catch { toast("Couldn't copy; write it down instead.", true); }
  } }, "Copy");
  dialog({
    title: "Your recovery code",
    body: h("div", { class: "stack" },
      h("p", {}, "If you forget your encryption passphrase, this code lets you set a new one and keep reading your encrypted chats. Keep it somewhere safe, away from this device: a password manager, or on paper."),
      h("p", { class: "recovery-code", "aria-label": "Recovery code " + code.split("").join(" ") }, code), h("div", {}, copy),
      h("p", { class: "warn-text" }, "It's shown only now. Anyone with it and your account can read your encrypted chats, so don't share it."),
      h("label", { class: "pick-check" }, kept, h("span", {}, "I've saved my recovery code"))),
    actions: [h("span", { class: "spacer" }), action("Done", async () => {
      if (!kept.checked) throw new Error("Tick the box once you've saved the code.");
      closeDialog(); then?.();
    }, "btn btn-primary")],
  });
}

// e2eRecoverDialog: forgot the passphrase; the recovery code sets a new one
// (and the code is replaced, since it's been used).
export function e2eRecoverDialog(then) {
  const code = h("input", { autocomplete: "off", spellcheck: "false", autocapitalize: "characters", placeholder: "XXXX-XXXX-XXXX-XXXX-XXXX-XXXX" });
  const p1 = h("input", { type: "password", autocomplete: "new-password" });
  const p2 = h("input", { type: "password", autocomplete: "new-password" });
  const remember = h("input", { type: "checkbox", checked: true });
  dialog({
    title: "Use your recovery code",
    body: h("div", { class: "stack" },
      h("p", {}, "Enter the recovery code you saved when you set up encryption, and choose a new passphrase. Your key stays the same, so your encrypted chats stay readable."),
      h("label", {}, "Recovery code", code),
      h("label", {}, "New passphrase (at least 10 characters)", p1), h("label", {}, "Again", p2),
      h("label", { class: "pick-check" }, remember, h("span", {}, "Remember on this device"))),
    actions: [h("span", { class: "spacer" }), action("Set the new passphrase", async () => {
      if (p1.value.length < 10) throw new Error("Use at least 10 characters.");
      if (p1.value !== p2.value) throw new Error("The two passphrases don't match.");
      const k = (await rpc("e2eStatus", {})).me;
      if (!k) throw new Error("You haven't set up encryption yet.");
      if (!k.recovery) throw new Error("Your key has no recovery code (it was set up before they existed), so it can't be recovered. Reset your key instead.");
      let pkcs8;
      try { pkcs8 = await unwrapWith(k.recovery, normCode(code.value)); } catch { throw new Error("That recovery code isn't right."); }
      const fresh = newRecoveryCode();
      const nk = await rpc("rewrapE2EKey", { key_id: k.key_id, wrapped: await wrapWith(pkcs8, p1.value, E2E_ITER), recovery: await wrapWith(pkcs8, normCode(fresh), RECOVERY_ITER) });
      await e2eUse(nk, await crypto.subtle.importKey("pkcs8", pkcs8, P256, false, ["deriveBits"]), remember.checked);
      if (state.current) await loadE2E(state.current);
      renderE2EBar(); redrawHeader(); e2eFillAll();
      toast("New passphrase set. Your old recovery code no longer works; here's a new one.");
      showRecoveryCode(fresh, then);
    }, "btn btn-primary")],
  });
}

// e2eChangeDialog: a new passphrase, or a new recovery code, after typing
// the current passphrase.
export function e2eChangeDialog(what, then) {
  const cur = h("input", { type: "password", autocomplete: "current-password" });
  const p1 = h("input", { type: "password", autocomplete: "new-password" });
  const p2 = h("input", { type: "password", autocomplete: "new-password" });
  const pass = what === "passphrase";
  dialog({
    title: pass ? "Change your encryption passphrase" : "New recovery code",
    body: h("div", { class: "stack" },
      h("p", {}, pass ? "Your key stays the same; only the passphrase that protects it changes." : "A new recovery code replaces the one you have now, which stops working."),
      h("label", {}, "Current encryption passphrase", cur),
      pass ? h("label", {}, "New passphrase (at least 10 characters)", p1) : null, pass ? h("label", {}, "Again", p2) : null),
    actions: [h("span", { class: "spacer" }), action(pass ? "Change it" : "Make a new code", async () => {
      if (pass && p1.value.length < 10) throw new Error("Use at least 10 characters.");
      if (pass && p1.value !== p2.value) throw new Error("The two passphrases don't match.");
      const k = (await rpc("e2eStatus", {})).me;
      if (!k) throw new Error("You haven't set up encryption yet.");
      let pkcs8;
      try { pkcs8 = await unwrapWith(k.wrapped, cur.value); } catch { throw new Error("That passphrase isn't right."); }
      if (pass) {
        await rpc("rewrapE2EKey", { key_id: k.key_id, wrapped: await wrapWith(pkcs8, p1.value, E2E_ITER) });
        closeDialog(); toast("Encryption passphrase changed."); then?.();
        return;
      }
      const fresh = newRecoveryCode();
      await rpc("rewrapE2EKey", { key_id: k.key_id, recovery: await wrapWith(pkcs8, normCode(fresh), RECOVERY_ITER) });
      showRecoveryCode(fresh, then);
    }, "btn btn-primary")],
  });
}

export async function e2eUse(k, priv, remember) {
  state.e2e.priv = priv; state.e2e.keyId = k.key_id; state.e2e.mine = k;
  state.e2e.convKeys.clear();
  if (remember) await idbPut(state.me.id + ":" + k.key_id, priv);
}

export async function e2eUnlock(pass, remember) {
  const st = await rpc("e2eStatus", {});
  const k = st.me;
  if (!k) throw new Error("You haven't set up encryption yet.");
  let pkcs8;
  try { pkcs8 = await unwrapWith(k.wrapped, pass); }
  catch { throw new Error("That passphrase isn't right."); }
  await e2eUse(k, await crypto.subtle.importKey("pkcs8", pkcs8, P256, false, ["deriveBits"]), remember);
}

export async function e2eRemembered(k) {
  if (state.e2e.priv && state.e2e.keyId === k.key_id) return true;
  const priv = await idbGet(state.me.id + ":" + k.key_id);
  if (!priv) return false;
  state.e2e.priv = priv; state.e2e.keyId = k.key_id; state.e2e.mine = k;
  return true;
}

export async function hkdfAes(bits, salt, info) {
  const base = await crypto.subtle.importKey("raw", bits, "HKDF", false, ["deriveKey"]);
  return crypto.subtle.deriveKey({ name: "HKDF", hash: "SHA-256", salt, info: enc8(info) }, base, { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
}

export async function wrapFor(rawKey, pubB64, keyId, convId, userId) {
  const pub = await crypto.subtle.importKey("raw", fromB64(pubB64), P256, false, []);
  const eph = await crypto.subtle.generateKey(P256, true, ["deriveBits"]);
  const bits = await crypto.subtle.deriveBits({ name: "ECDH", public: pub }, eph.privateKey, 256);
  const salt = rand(16), iv = rand(12);
  const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv }, await hkdfAes(bits, salt, `lounge-e2e-v1|${convId}|${userId}`), rawKey);
  return { key_id: keyId, epk: toB64(await crypto.subtle.exportKey("raw", eph.publicKey)), salt: toB64(salt), iv: toB64(iv), ct: toB64(ct) };
}

export async function unwrap(env, convId) {
  const epk = await crypto.subtle.importKey("raw", fromB64(env.epk), P256, false, []);
  const bits = await crypto.subtle.deriveBits({ name: "ECDH", public: epk }, state.e2e.priv, 256);
  const raw = await crypto.subtle.decrypt({ name: "AES-GCM", iv: fromB64(env.iv) }, await hkdfAes(bits, fromB64(env.salt), `lounge-e2e-v1|${convId}|${state.me.id}`), fromB64(env.ct));
  return { key: await crypto.subtle.importKey("raw", raw, "AES-GCM", false, ["encrypt", "decrypt"]), raw: new Uint8Array(raw) };
}

// convKey: the chat key, if this device can open it.
export async function convKey(convId) {
  if (state.e2e.convKeys.has(convId)) return state.e2e.convKeys.get(convId);
  const st = state.e2e.status.get(convId);
  if (!st?.enabled || !st.envelope || !state.e2e.priv || st.envelope.key_id !== state.e2e.keyId) return null;
  try { const k = await unwrap(st.envelope, convId); state.e2e.convKeys.set(convId, k); return k; } catch { return null; }
}

export async function safetyNumber(pubA, pubB) {
  const [a, b] = [pubA, pubB].sort();
  const h = new Uint8Array(await crypto.subtle.digest("SHA-512", new Uint8Array([...fromB64(a), ...fromB64(b)])));
  const groups = [];
  for (let i = 0; i < 12; i++) {
    let v = 0;
    for (let j = 0; j < 5; j++) v = (v * 256 + h[i * 5 + j]) % 100000;
    groups.push(String(v).padStart(5, "0"));
  }
  return groups;
}

// loadE2E reads a direct chat's encryption state (and unlocks with a
// remembered key).
export async function loadE2E(conv) {
  if (conv.kind !== "direct" || conv.participants.some((p) => p.kind === "bot")) { state.e2e.status.delete(conv.id); renderE2EBar(); return; }
  const st = await rpc("e2eStatus", { conversation_id: conv.id });
  state.e2e.status.set(conv.id, st);
  if (st.me && e2eSupported()) await e2eRemembered(st.me).catch(() => false);
  renderE2EBar();
}

export function renderE2EHeader() {
  const c = state.current, b = $("#btn-e2e");
  const st = c && state.e2e.status.get(c.id);
  b.hidden = !st?.possible;
  if (!st) return;
  b.querySelector(".lbl").textContent = st.enabled ? "Encrypted" : "Encrypt";
  b.classList.toggle("on", !!st.enabled);
}

export function otherName(st) { return profileOf("user", st.other?.user_id).name || st.other?.user_id || "they"; }

export function renderE2EBar() {
  const bar = $("#e2e-bar"), c = state.current;
  const st = c && state.e2e.status.get(c.id);
  const show = (...kids) => { bar.hidden = false; fill(bar, ...kids); };
  if (!st?.enabled) { bar.hidden = true; bar.replaceChildren(); $("#composer").classList.remove("locked"); $("#composer-tools").classList.remove("locked"); return; }
  const locked = !state.e2e.priv || !st.me || st.me.key_id !== state.e2e.keyId;
  $("#composer").classList.toggle("locked", locked || !st.envelope || st.envelope.key_id !== st.me?.key_id);
  $("#composer-tools").classList.toggle("locked", $("#composer").classList.contains("locked"));
  if (!e2eSupported()) return show(h("span", {}, "🔒 This chat is end-to-end encrypted. Encryption needs the Lounge opened over HTTPS."));
  if (!st.me) return show(h("span", {}, "🔒 This chat is end-to-end encrypted. Set up encryption to read and write in it: "), h("button", { type: "button", class: "btn btn-primary btn-sm", onclick: () => e2eSetupDialog() }, "Set up"));
  if (locked) {
    const pass = h("input", { type: "password", autocomplete: "current-password", placeholder: "Encryption passphrase", "aria-label": "Encryption passphrase" });
    const remember = h("input", { type: "checkbox", checked: true });
    const go = async () => {
      try { await e2eUnlock(pass.value, remember.checked); renderE2EBar(); redrawHeader(); e2eFillAll(); }
      catch (err) { toast(err.message, true); pass.select(); }
    };
    pass.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); go(); } });
    show(h("span", { class: "e2e-lead" }, "🔒 End-to-end encrypted. Unlock to read and write:"), pass,
      h("label", { class: "pick-check small" }, remember, h("span", {}, "Remember on this device")),
      h("button", { type: "button", class: "btn btn-primary btn-sm", onclick: go }, "Unlock"),
      h("button", { type: "button", class: "link-btn", onclick: () => e2eRecoverDialog() }, "Forgot it?"));
    setTimeout(() => pass.focus(), 30);
    return;
  }
  if (!st.envelope || st.envelope.key_id !== st.me.key_id)
    return show(h("span", {}, `🔒 You set up a new encryption key, so this chat's key has to be shared with it again: ask ${otherName(st)} to open this chat and confirm your new key.`));
  if (st.other?.key_id && st.other_envelope_key && st.other.key_id !== st.other_envelope_key)
    return show(h("span", {}, `⚠️ ${otherName(st)}'s encryption key changed. If they told you they reset it, compare safety numbers with them, then share this chat with the new key.`),
      h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => e2eInfo(true) }, "Compare and share"));
  bar.hidden = true; bar.replaceChildren();
}

export async function e2eButton() {
  const c = state.current;
  const st = state.e2e.status.get(c.id);
  if (!st) return;
  if (st.enabled) return e2eInfo(false);
  if (!e2eSupported()) { toast("Encryption needs the Lounge opened over HTTPS.", true); return; }
  if (!st.me) { await e2eSetupDialog(() => e2eButton()); return; }
  if (!state.e2e.priv || state.e2e.keyId !== st.me.key_id) { renderE2EBar(); await e2eUnlockDialog(() => e2eButton()); return; }
  if (!st.other?.public) {
    dialog({ title: "Not yet", body: h("p", {}, `${otherName(st)} hasn't set up encryption yet. Ask them to open Your profile → Encryption, then try again.`),
      actions: [action("OK", async () => closeDialog(), "btn btn-primary")] });
    return;
  }
  const nums = await safetyNumber(st.me.public, st.other.public);
  dialog({
    title: "Encrypt this chat end to end?",
    body: h("div", { class: "stack" },
      h("p", {}, `New messages between you and ${otherName(st)} will be encrypted in your browsers. The server, admins and bots can't read them, and they can't be searched on the server.`),
      h("ul", { class: "plain-list" },
        h("li", {}, "It can't be turned off for this chat."),
        h("li", {}, "Pictures and documents are encrypted too. Polls and bots aren't available in it."),
        h("li", {}, "Earlier messages stay as they are (not encrypted)."),
        h("li", {}, "If you forget your encryption passphrase, you lose access to encrypted messages.")),
      h("p", { class: "subtle" }, "To be sure nobody is in the middle, compare this safety number with " + otherName(st) + " (in person or on a call): they see the same one."),
      h("p", { class: "safety" }, nums.join(" "))),
    actions: [h("span", { class: "spacer" }), action("Encrypt this chat", async () => {
      const raw = rand(32);
      const envs = {
        [state.me.id]: await wrapFor(raw, st.me.public, st.me.key_id, c.id, state.me.id),
        [st.other.user_id]: await wrapFor(raw, st.other.public, st.other.key_id, c.id, st.other.user_id),
      };
      await rpc("enableE2E", { conversation_id: c.id, envelopes: envs });
      closeDialog();
      await loadE2E(c);
      redrawHeader();
      toast("This chat is end-to-end encrypted now.");
    }, "btn btn-primary")],
  });
}

export async function e2eInfo(share) {
  const c = state.current;
  const st = state.e2e.status.get(c.id);
  if (!st?.me || !st.other?.public) return;
  const nums = await safetyNumber(st.me.public, st.other.public);
  const changed = st.other_envelope_key && st.other.key_id !== st.other_envelope_key;
  const acts = [h("span", { class: "spacer" })];
  if (changed && share) acts.push(action(`Share with ${otherName(st)}'s new key`, async () => {
    const k = await convKey(c.id);
    if (!k) throw new Error("Unlock encryption on this device first.");
    await rpc("shareE2EKey", { conversation_id: c.id, user_id: st.other.user_id, envelope: await wrapFor(k.raw, st.other.public, st.other.key_id, c.id, st.other.user_id) });
    closeDialog(); await loadE2E(c); toast("Shared. They can read this chat again.");
  }, "btn btn-primary"));
  else acts.push(action("Done", async () => closeDialog(), "btn btn-primary"));
  dialog({
    title: changed ? `${otherName(st)}'s key changed` : "End-to-end encrypted",
    body: h("div", { class: "stack" },
      h("p", {}, changed ? `${otherName(st)} has a new encryption key (they reset it, or set up again). Only share this chat with it if they tell you they did: compare this safety number with them first.`
        : `Messages in this chat are encrypted in your and ${otherName(st)}'s browsers; the server can't read them.`),
      h("p", { class: "subtle" }, "Safety number (" + otherName(st) + " sees the same one):"),
      h("p", { class: "safety" }, nums.join(" "))),
    actions: acts,
  });
}

export function e2eSetupDialog(then) {
  return new Promise((done) => {
    const p1 = h("input", { type: "password", autocomplete: "new-password", minlength: "10" });
    const p2 = h("input", { type: "password", autocomplete: "new-password" });
    const remember = h("input", { type: "checkbox", checked: true });
    dialog({
      title: "Set up encryption",
      body: h("div", { class: "stack" },
        h("p", {}, "Choose an encryption passphrase. It protects your encryption key, which lets you read encrypted chats on any device. It's separate from your password and never leaves your browser."),
        h("p", { class: "warn-text" }, "Nobody can reset it for you: if you forget it, encrypted messages can't be read any more."),
        h("label", {}, "Passphrase (at least 10 characters)", p1), h("label", {}, "Again", p2),
        h("label", { class: "pick-check" }, remember, h("span", {}, "Remember on this device ", h("span", { class: "subtle" }, "until you sign out")))),
      actions: [h("span", { class: "spacer" }), action("Create my key", async () => {
        if (p1.value.length < 10) throw new Error("Use at least 10 characters.");
        if (p1.value !== p2.value) throw new Error("The two passphrases don't match.");
        const { code } = await e2eCreateKey(p1.value, remember.checked);
        if (state.current) await loadE2E(state.current);
        redrawHeader(); e2eFillAll();
        showRecoveryCode(code, () => { toast("Encryption is set up."); done(); then?.(); });
      }, "btn btn-primary")],
    });
  });
}

export function e2eUnlockDialog(then) {
  const pass = h("input", { type: "password", autocomplete: "current-password" });
  const remember = h("input", { type: "checkbox", checked: true });
  dialog({
    title: "Unlock encryption",
    body: h("div", { class: "stack" }, h("label", {}, "Encryption passphrase", pass),
      h("label", { class: "pick-check" }, remember, h("span", {}, "Remember on this device")),
      h("div", {}, h("button", { type: "button", class: "link-btn", onclick: () => e2eRecoverDialog(then) }, "Forgot it? Use your recovery code"))),
    actions: [h("span", { class: "spacer" }), action("Unlock", async () => {
      await e2eUnlock(pass.value, remember.checked);
      closeDialog(); renderE2EBar(); redrawHeader(); e2eFillAll(); then?.();
    }, "btn btn-primary")],
  });
}

export function e2eProfileFields() {
  const box = h("div", { class: "stack" });
  const draw = async () => {
    let st = {};
    try { st = await rpc("e2eStatus", {}); } catch { /* shown as not set up */ }
    const unlocked = st.me && state.e2e.priv && state.e2e.keyId === st.me.key_id;
    fill(box, h("p", { class: "section-label" }, "Encryption"),
      h("p", { class: "subtle" }, "End-to-end encrypted direct chats with other people: only your browsers can read them. Turn it on with the lock at the top of a direct chat."),
      !e2eSupported() ? h("p", { class: "subtle" }, "Needs the Lounge opened over HTTPS.") :
        st.me ? h("div", { class: "row wrap" },
          h("span", {}, unlocked ? "Set up, unlocked on this device." : "Set up, locked on this device."),
          unlocked ? h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async () => { await e2eForgetDevice(); draw(); renderE2EBar(); } }, "Lock this device")
            : h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => e2eUnlockDialog(draw) }, "Unlock"),
          h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => e2eChangeDialog("passphrase", draw) }, "Change passphrase…"),
          h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: () => e2eChangeDialog("recovery", draw) }, st.me.recovery ? "New recovery code…" : "Create a recovery code…"),
          h("button", { type: "button", class: "btn btn-quiet btn-sm", onclick: async (e) => {
            if (!confirmInline(e.currentTarget, "Messages encrypted for your old key will need re-sharing. Click again")) return;
            await e2eSetupDialog(draw);
          } }, "Reset my key…"),
          st.me.recovery ? null : h("p", { class: "warn-text" }, "You don't have a recovery code yet: without one, a forgotten passphrase means losing your encrypted chats."))
          : h("div", {}, h("button", { type: "button", class: "btn btn-quiet", onclick: () => e2eSetupDialog(draw) }, "Set up encryption")));
  };
  draw();
  return box;
}

// e2eText: an encrypted message's text, filled in when it's decrypted.
export function e2eText(m) {
  const el = h("div", { class: "msg-text e2e-text", dataset: { e2e: m.id } });
  e2eFill(el, m);
  return el;
}

export async function e2eFill(el, m) {
  const cached = state.e2e.plain.get(m.id);
  const show = (text, files) => {
    el.replaceChildren(...[text ? renderMarkdown(text) : null, files?.length ? sealedFiles(m, files) : null].filter(Boolean));
    if (!files?.length && onlyEmoji(text)) el.classList.add("jumbo");
  };
  if (typeof cached === "string") { show(cached, state.e2e.files.get(m.id)); return; }
  el.replaceChildren(h("span", { class: "subtle" }, "🔒 Encrypted message"));
  const k = await convKey(m.conversation_id);
  if (!k) return;
  try {
    const p = m.data.e2e;
    const plain = await crypto.subtle.decrypt({ name: "AES-GCM", iv: fromB64(p.iv), additionalData: enc8(m.conversation_id) }, k.key, fromB64(p.ct));
    const obj = JSON.parse(dec8(plain));
    const text = String(obj.t ?? "");
    const files = Array.isArray(obj.f) ? obj.f.filter((f) => f && typeof f.id === "string" && typeof f.iv === "string") : [];
    state.e2e.plain.set(m.id, text);
    if (files.length) state.e2e.files.set(m.id, files);
    show(text, files);
  } catch {
    el.replaceChildren(h("span", { class: "warn-text" }, "🔒 Couldn't decrypt this message."));
  }
}

export function e2eFillAll() {
  for (const el of document.querySelectorAll(".e2e-text[data-e2e]")) {
    const m = findMsg(el.dataset.e2e);
    if (m) e2eFill(el, m);
  }
}

export async function sendE2E(convId, text, replyTo, thread) {
  const k = await convKey(convId);
  if (!k) throw new Error("Unlock encryption first (the bar above the message box).");
  const iv = rand(12);
  const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: enc8(convId) }, k.key, enc8(JSON.stringify({ t: text })));
  const res = await rpc("sendEncrypted", { conversation_id: convId, payload: { v: 1, iv: toB64(iv), ct: toB64(ct) }, reply_to: replyTo, thread });
  if (res?.message?.id) state.e2e.plain.set(res.message.id, text);
  return res;
}

// ---------------------------------------------------------------- encrypted files
//
// Pictures, documents and other files in an encrypted chat are encrypted
// here with the chat key (the chat id and "file" as associated data) and
// uploaded as bytes the server can't read; the kinds admins allow are
// checked here (media.js). Their names, types and sizes go inside the
// encrypted message. Pictures are drawn again first, which leaves out what
// they carry about where and how they were taken (the server can't strip it
// from bytes it can't read).

const SEALED_PICS = ["image/jpeg", "image/png", "image/webp", "image/gif"];
const fileAD = (convId) => enc8(convId + "|file");

async function cleanPicture(file) {
  if (file.type === "image/gif") return { bytes: await file.arrayBuffer(), type: file.type, name: file.name }; // keeps it moving; GIFs carry no location
  const bmp = await createImageBitmap(file, { imageOrientation: "from-image" });
  const canvas = h("canvas", { width: String(bmp.width), height: String(bmp.height) });
  canvas.getContext("2d").drawImage(bmp, 0, 0);
  const type = file.type === "image/png" ? "image/png" : "image/jpeg";
  const blob = await new Promise((ok, bad) => canvas.toBlob((b) => (b ? ok(b) : bad(new Error("Couldn't read " + file.name + "."))), type, 0.9));
  const name = type === "image/jpeg" ? file.name.replace(/\.(jpe?g|webp|png)$/i, "") + ".jpg" : file.name;
  return { bytes: await blob.arrayBuffer(), type, name, w: bmp.width, h: bmp.height };
}

// sendE2EAttachments sends the tray's files (and the message box text) as one
// encrypted message.
export async function sendE2EAttachments(text) {
  const a = state.attach, c = state.current, input = $("#input");
  if (a.xhr || !a.items.length) return;
  const k = await convKey(c.id);
  if (!k) { toast("Unlock encryption first (the bar above the message box).", true); return; }
  const ctl = new AbortController();
  a.xhr = { abort: () => ctl.abort() }; // the tray's Cancel
  renderAttachments(0);
  try {
    // The server can't read these files, so programs (by their first
    // bytes; by name, when they were added) are checked here.
    if (!programsOn()) {
      for (const it of a.items) {
        if (it.other && looksLikeProgram(await it.file.slice(0, 8).arrayBuffer())) throw new Error(`${it.file.name}: programs and installers can't be shared here.`);
      }
    }
    const refs = [];
    for (const [i, it] of a.items.entries()) {
      const f = it.file;
      const pic = !it.doc && SEALED_PICS.includes(f.type);
      const p = pic ? await cleanPicture(f) : { bytes: await f.arrayBuffer(), type: f.type || "application/octet-stream", name: f.name };
      const iv = rand(12);
      const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: fileAD(c.id) }, k.key, p.bytes);
      const r = await fetch("/ui/e2e-file?conversation_id=" + encodeURIComponent(c.id), { method: "POST", headers: { "X-Lounge": "1", "Content-Type": "application/octet-stream" }, body: ct, signal: ctl.signal });
      const data = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(data.error || `Couldn't send ${f.name} (error ${r.status}).`);
      refs.push({ id: data.id, iv: toB64(iv), name: p.name, type: p.type, size: p.bytes.byteLength, image: pic, w: p.w, h: p.h });
      renderAttachments((i + 1) / a.items.length);
    }
    const iv = rand(12);
    const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: enc8(c.id) }, k.key, enc8(JSON.stringify({ t: text, f: refs })));
    const reply = state.replyTo?.conversation_id === c.id ? state.replyTo.id : undefined;
    const res = await rpc("sendEncrypted", { conversation_id: c.id, payload: { v: 1, iv: toB64(iv), ct: toB64(ct) }, reply_to: reply, files: refs.map((x) => x.id) });
    if (res?.message?.id) { state.e2e.plain.set(res.message.id, text); state.e2e.files.set(res.message.id, refs); }
    a.xhr = null;
    clearAttachments();
    if (reply) clearReply();
    if (input.value.trim() === text) { input.value = ""; input.dispatchEvent(new Event("input")); }
  } catch (err) {
    a.xhr = null;
    renderAttachments();
    if (err.name !== "AbortError") toast(err.message, true);
  }
  $("#composer .send").disabled = false;
}

// sealedURL fetches and decrypts a file once, as a link the page can show.
export function sealedURL(convId, ref) {
  if (!state.e2e.fileURLs.has(ref.id)) {
    state.e2e.fileURLs.set(ref.id, (async () => {
      const k = await convKey(convId);
      if (!k) throw new Error("locked");
      const r = await fetch(`/ui/e2e-file/${encodeURIComponent(convId)}/${encodeURIComponent(ref.id)}`);
      if (!r.ok) throw new Error("gone");
      const plain = await crypto.subtle.decrypt({ name: "AES-GCM", iv: fromB64(ref.iv), additionalData: fileAD(convId) }, k.key, await r.arrayBuffer());
      const type = ref.image && SEALED_PICS.includes(ref.type) ? ref.type : "application/octet-stream"; // never shown as a page
      return URL.createObjectURL(new Blob([plain], { type }));
    })());
    state.e2e.fileURLs.get(ref.id).catch(() => state.e2e.fileURLs.delete(ref.id));
  }
  return state.e2e.fileURLs.get(ref.id);
}

const sizeLabel = (n) => (n >= 1 << 20 ? (n / (1 << 20)).toFixed(1) + " MB" : Math.max(1, Math.round(n / 1024)) + " KB");

export function sealedFiles(m, files) {
  const box = h("div", { class: "e2e-files" });
  for (const f of files.slice(0, 10)) {
    const name = String(f.name || "file").slice(0, 200);
    if (f.image) {
      const img = h("img", { alt: name, class: "e2e-pic", width: f.w ? String(f.w) : null, height: f.h ? String(f.h) : null });
      const link = h("a", { class: "e2e-pic-link", target: "_blank", rel: "noopener", title: name + " (opens in a new tab)" }, img);
      sealedURL(m.conversation_id, f).then((u) => { img.src = u; link.href = u; })
        .catch(() => link.replaceWith(h("span", { class: "subtle" }, "🔒 " + name + " (couldn't open it)")));
      box.append(link);
    } else {
      box.append(h("button", { type: "button", class: "doc-chip e2e-doc", title: "Download " + name, onclick: async (e) => {
        const b = e.currentTarget;
        b.disabled = true;
        try {
          const u = await sealedURL(m.conversation_id, f);
          const a = h("a", { href: u, download: name });
          document.body.append(a); a.click(); a.remove();
        } catch { toast("Couldn't open " + name + ".", true); }
        b.disabled = false;
      } }, h("span", { class: "doc-ext" }, (name.split(".").pop() || "file").slice(0, 5).toUpperCase()),
        h("span", { class: "doc-meta" }, h("span", { class: "doc-name" }, name), h("span", { class: "subtle" }, "🔒 " + sizeLabel(Number(f.size) || 0)))));
    }
  }
  return box;
}
