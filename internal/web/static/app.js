// Lounge — browser client. Talks only to /ui/* on the same server.
//
// This is the entry module: the DOM helper, the RPC client, shared state,
// signing in, the sidebar, the conversation view and live updates. The rest
// is split by area, each an ES module that imports what it uses:
//   chat.js     messages, replies, reactions, emoji, pins, polls, documents
//   dialogs.js  the shared dialog, profiles, bots, rooms, invites, search
//   e2e.js      end-to-end encrypted direct chats
//   media.js    pictures, videos, reading aloud, dictation, slideshows
//   code.js     projects, artifacts, publishing, code sessions
//   account.js  email sign-in, two-step sign-in, passkeys, notifications
//   admin.js    model providers, people, settings, auto replies
//   console.js  Code: chats straight with a model
//   help-ui.js  the help viewer (its text is in help.js)

import { refreshSummaries, renderSummaryButton, showSummaries } from "./summaries.js";
import {
  consoleTitle, isConsole, leaveConsoleHeader, newConsoleChat, noteConsole, onConsoleMessage, renderConsoleHeader,
  renderConsoleList, showConsoleAdmin
} from "./console.js";
import {
  appendMessage, clearReply, createPollDialog, loadOlder, loadSaved, nearBottom, refreshPins,
  removeMessages, renderMarkdown, renderMessage, renderPinCount, replaceMessage, rerenderAll,
  scrollToBottom, showPins, showSaved, showSchedules, suggestReply, updatePoll, updateReactions,
  wireComposer
} from "./chat.js";
import {
  action, browseRooms, closeDialog, confirmInline, createRoom, disarm, editProfile, invite, newDirect,
  search, showBots, showProfile, wireDialog
} from "./dialogs.js";
import {
  e2eButton, e2eOn, loadE2E, renderE2EHeader
} from "./e2e.js";
import {
  canSpeak, cancelRecording, clearAttachments, createPicture, createVideo, dictationEngine, enqueueSpeech,
  featureOn, jobsTimer, openSlideshow, readAloudOn, refreshVideoJobs, setReadAloud,
  showGenerators, showSpeechServers, showVideoGens, showVoiceServers, stopAudio, unlockAudio,
  updateImageUI
} from "./media.js";
import {
  closeArtifact, onCodeEvent, onProjectMessage, openCode, publishedDialog, showActivity,
  showBackups, showCodeAdmin, showGroups, showMCPServers, showWebSearch, wireArtifactResize
} from "./code.js";
import {
  passkeyAutofill, passkeyConfirm, passkeySignIn, passkeysWork, relinkPush, showEmailSettings,
  showForgot, showInvite, showPasskeyButton, showReset, showSecondStep, showVerifyGate,
  stopPasskeyAutofill
} from "./account.js";
import {
  refreshAuto, showAutoReplies, showProviders, showSettings, showUsers
} from "./admin.js";
import {
  showHelp
} from "./help-ui.js";
import {
  loadRoomInfo, paintRoomInfo, wireRoomTools
} from "./rooms.js";
import {
  showDashboard
} from "./dashboard.js";
import {
  loadSkillsHere, paintSkillsBadge, showSkills
} from "./skills.js";
import {
  showAPIAdmin
} from "./apiaccess.js";
import {
  readSSOHash, showSSOAdmin, ssoConfirm, ssoErrorText, ssoSecondStep
} from "./sso.js";
import { showMonitoring } from "./monitoring.js";
import { showProxy } from "./network.js";
import { showEvals } from "./evals.js";
import { showDataControls } from "./datacontrols.js";
import { readConnectHash, showConnectorsAdmin } from "./connectors.js";
import { showTranslationAdmin, syncDraftButton, wireDraftTranslate } from "./translate.js";
import { az, initLanguage, rememberLanguage } from "./i18n.js";
export { az } from "./i18n.js";
import { updateChatProjectButton } from "./memory.js";
import { endVoice, startVoice, updateVoiceButton, voiceActive, voiceOnMessage } from "./voice.js";
import { closeTools } from "./composertools.js";
import {
  refreshApprovalBar
} from "./codework.js";
import {
  closeThread, isMuted, loadReads, markRead, muteLabel, onRead, paintActivityCount, presence, renderMuteButton, showForMe,
  renderReceipts, setOnline, wireMute
} from "./social.js";
// ---------------------------------------------------------------- tiny DOM helper

export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") el.className = v;
    else if (k === "style") el.style.cssText = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "dataset") Object.assign(el.dataset, v);
    else if (v === true) el.setAttribute(k, "");
    else el.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c === undefined || c === null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}
export const $ = (sel) => document.querySelector(sel);
// fill replaces an element's children, skipping null/false (which
// replaceChildren itself would show as the text "null").
export function fill(el, ...kids) {
  el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));
  return el;
}

// ---------------------------------------------------------------- api

export class ApiError extends Error {
  constructor(message, code) { super(message); this.code = code; }
}

export async function post(path, body) {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Lounge": "1" },
    body: JSON.stringify(body ?? {}),
  });
  const data = await res.json().catch(() => ({}));
  if (res.status === 401 && path === "/ui/rpc") { showAuth(); throw new ApiError("Sign in to continue.", 401); }
  if (!res.ok) throw new ApiError(data.error || `Request failed (${res.status})`, res.status);
  return data;
}

export let rpcId = 0;
export async function rpc(method, params = {}, retried = false) {
  const data = await post("/ui/rpc", { id: ++rpcId, method, params });
  if (data.error?.code === -32004) showVerifyGate(); // the server wants a confirmed email first
  // Sensitive admin actions want the password typed recently: ask, then try again.
  if (data.error?.code === -32011 && !retried && await confirmPassword()) return rpc(method, params, true);
  if (data.error) throw new ApiError(data.error.message, data.error.code);
  return data.result;
}

// confirmPassword asks for the password in a small window of its own (other
// dialogs may be open underneath). Resolves true once the server accepts it.
export function confirmPassword() {
  return new Promise((resolve) => {
    const pw = h("input", { type: "password", autocomplete: "current-password", "aria-label": "Your password" });
    const err = h("p", { class: "form-error", role: "alert" });
    const box = h("dialog", { class: "confirm-pw", "aria-labelledby": "confirm-pw-title" });
    const done = (ok) => { box.close(); box.remove(); resolve(ok); };
    const submit = async (e) => {
      e?.preventDefault();
      try { await post("/ui/auth/confirm", { password: pw.value }); done(true); } catch (x) { err.textContent = x.message; pw.select(); }
    };
    const withKey = passkeysWork() && state.myPasskeys > 0 ? h("button", { type: "button", class: "btn btn-quiet", onclick: async () => {
      err.textContent = "";
      try { await passkeyConfirm(); done(true); } catch (x) { if (x.name !== "NotAllowedError" && x.name !== "AbortError") err.textContent = x.message; }
    } }, "🔑 Use a passkey") : null;
    const withSSO = state.mySSO ? h("button", { type: "button", class: "btn btn-quiet", onclick: async () => {
      err.textContent = "";
      try { await ssoConfirm(); done(true); } catch (x) { err.textContent = x.message; }
    } }, "Use single sign-on") : null;
    // The same frame as every other window (a compact sheet), in a dialog
    // of its own so it can sit over one that's open.
    box.classList.add("dialog", "sheet", "compact");
    box.append(h("form", { class: "dialog-inner", onsubmit: submit },
      h("header", { class: "dialog-head" }, h("h2", { id: "confirm-pw-title" }, "Confirm it's you"),
        h("button", { type: "button", class: "icon-btn", "aria-label": "Close", onclick: () => done(false) }, "×")),
      h("div", { class: "dialog-body" }, h("div", { class: "sectioned single" }, h("div", { class: "sect-pane" },
        h("section", { class: "sect-panel stack" },
          h("p", { class: "subtle" }, withKey || withSSO ? `This is a sensitive change, so enter your password again${withKey ? ", or use one of your passkeys" : ""}${withSSO ? ", or sign in again with single sign-on" : ""}.` : "This is a sensitive change, so enter your password again."),
          h("label", {}, "Password", pw))))),
      err,
      h("footer", { class: "dialog-actions" }, withKey, withSSO, h("span", { class: "spacer" }), h("button", { type: "button", class: "btn btn-quiet", onclick: () => done(false) }, "Cancel"),
        h("button", { type: "submit", class: "btn btn-primary" }, "Confirm"))));
    box.addEventListener("cancel", (e) => { e.preventDefault(); done(false); });
    document.body.append(box);
    box.showModal();
    pw.focus();
  });
}

// ---------------------------------------------------------------- state

export const state = {
  me: null,
  codeOn: {},
  muted: {},          // conversation id -> until ("" = until unmuted)
  online: new Set(),  // people who are here now (when we both share it)
  reads: {},          // this conversation: user -> the seq they've read up to
  private: false,     // I don't share being online or what I've read
  thread: null,       // the open thread (social.js)
  users: new Map(),
  bots: new Map(),
  models: [],
  tools: [],
  convs: [],
  current: null,      // conversation object
  lastSeq: 0,
  firstSeq: 0,
  msgs: [],            // message objects in order, for re-rendering
  rendered: new Map(), // seq -> element
  toolEls: new Map(),  // call_id -> details element
  typing: new Map(),   // "bot:llama" / "user:ann" -> { name, activity }
  drafts: new Map(),   // "bot:llama" -> the <li> of its reply being written
  images: { enabled: false, generators: [] },
  videos: { enabled: false, generators: [] },
  videoJobs: [], // clips being made in the current conversation
  auto: null,    // auto-reply settings of the current conversation
  voices: { enabled: false, servers: [] },
  audio: { el: null, btn: null, msgId: null, queue: [] },
  attach: { items: [], xhr: null },
  pins: [],
  savedSet: new Set(),
  e2e: { priv: null, keyId: "", mine: null, convKeys: new Map(), status: new Map(), plain: new Map(), files: new Map(), fileURLs: new Map() },
  archivedMine: {}, // conversation id -> when I archived it
  speech: { servers: [] },
  features: {}, // server switches set by admins (missing = on)
  web: { ready: false, pages: false }, // web search for bots
  files: { enabled: false }, // projects: files bots write
  backends: [], // where bots' models run: { name, kind, label, cloud, default_model, models }
  rec: null, // the recording in progress
  es: null,
  seen: loadSeen(),
};

export function loadSeen() {
  try { return JSON.parse(localStorage.getItem("lounge.seen") || "{}"); } catch { return {}; }
}
export function saveSeen() {
  try { localStorage.setItem("lounge.seen", JSON.stringify(state.seen)); } catch { /* private mode */ }
}

// ---------------------------------------------------------------- identity helpers

export const FALLBACK = ["#3E7CB1", "#B5523B", "#4F8A5B", "#8C5BA8", "#C2862F", "#2F8C8C", "#B04A78", "#6A7A2E"];
export function hashColor(s) {
  let x = 0;
  for (const ch of s) x = (x * 31 + ch.codePointAt(0)) >>> 0;
  return FALLBACK[x % FALLBACK.length];
}

export function profileOf(kind, id) {
  if (kind === "bot" && id === "console" && !state.bots.has(id)) return { kind, id, name: "Assistant", avatar: "✦", color: "#6d5bd0", raw: null };
  if (kind === "bot") {
    const b = state.bots.get(id);
    return { kind, id, name: b?.display_name || b?.name || id, avatar: b?.avatar, picture: b?.picture, avatar_size: b?.avatar_size, color: b?.color, bio: b?.bio, persona: b?.persona, traits: b?.traits, raw: b };
  }
  if (kind === "system") return { kind, id, name: "Lounge" };
  const u = state.users.get(id);
  if (!u) learnAbout(id);
  const seat = state.current?.participants.find((p) => p.kind === kind && p.id === id);
  return { kind, id, name: u?.display_name || seat?.name || id, avatar: u?.avatar, picture: u?.picture, avatar_size: u?.avatar_size, color: u?.color, bio: u?.bio, persona: u?.persona, traits: u?.traits, raw: u };
}

// learnAbout refreshes the directory (at most every few seconds) when someone
// we haven't seen before shows up, then redraws with their profile.
export let learnTimer = null, lastLearn = 0;
export function learnAbout(id) {
  if (learnTimer || !state.me || Date.now() - lastLearn < 5000) return;
  learnTimer = setTimeout(async () => {
    lastLearn = Date.now();
    try {
      await refreshDirectory();
      if (state.users.has(id) && state.current) { rerenderAll(); renderHeader(); renderMembers(); }
    } catch { /* try again later */ } finally { learnTimer = null; }
  }, 300);
}

export function isEmoji(s) { return !!s && /\p{Extended_Pictographic}/u.test(s); }

export function textOn(hex) {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex || "");
  if (!m) return "#fff";
  const n = parseInt(m[1], 16);
  const [r, g, b] = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((v) => {
    v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.4 ? "#17211E" : "#fff";
}

export function avatar(kind, id, size = "") {
  return avatarFor(profileOf(kind, id), kind, id, size);
}

// avatarFor draws an uploaded picture or clip when there is one, otherwise
// the emoji or initials on the person's colour.
export function avatarFor(p, kind, id, size = "") {
  const color = p.color || hashColor(id || "?");
  const glyph = p.avatar || (p.name || id || "?").trim().slice(0, 1).toUpperCase();
  const el = h("span", {
    class: ["avatar", size, kind === "bot" ? "is-bot" : "", p.picture ? "has-pic" : isEmoji(glyph) ? "emoji" : ""].join(" "),
    style: `--c:${color};--on-c:${textOn(color)}`,
    "aria-hidden": "true",
  });
  if (!p.picture) { el.append(glyph); return el; }
  const src = "/ui/avatars/" + encodeURIComponent(p.picture);
  if (/\.(mp4|webm)$/.test(p.picture)) {
    const v = h("video", { src, muted: true, loop: true, playsinline: true, preload: "metadata", disablepictureinpicture: true, disableremoteplayback: true, tabindex: "-1" });
    v.muted = true; // the attribute alone doesn't mute in every browser
    v.addEventListener("error", () => { v.remove(); el.classList.remove("has-pic"); el.append(glyph); }, { once: true });
    el.append(v);
    watchClip(v);
  } else {
    const img = h("img", { src, alt: "", loading: "lazy", decoding: "async", draggable: "false" });
    img.addEventListener("error", () => { img.remove(); el.classList.remove("has-pic"); el.append(glyph); }, { once: true });
    el.append(img);
  }
  return el;
}

// Video avatars play only while on screen, and not at all (until hovered)
// for people who ask their system for reduced motion.
export const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)");
export const clipWatcher = "IntersectionObserver" in window ? new IntersectionObserver((entries) => {
  for (const e of entries) {
    if (e.isIntersecting && !reducedMotion.matches) e.target.play().catch(() => {});
    else e.target.pause();
  }
}, { rootMargin: "100px" }) : null;
export function watchClip(v) {
  if (clipWatcher) clipWatcher.observe(v);
  else if (!reducedMotion.matches) v.autoplay = true;
  const host = v.parentElement || v; // the video itself ignores the pointer
  host.addEventListener("mouseenter", () => { if (reducedMotion.matches) v.play().catch(() => {}); });
  host.addEventListener("mouseleave", () => { if (reducedMotion.matches) v.pause(); });
}
// Stop watching clips that have left the page, so the observer doesn't hold them.
new MutationObserver((records) => {
  if (!clipWatcher) return;
  for (const r of records) for (const n of r.removedNodes) {
    if (n.nodeType !== 1) continue;
    for (const v of n.tagName === "VIDEO" ? [n] : n.querySelectorAll("video")) if (!v.isConnected) clipWatcher.unobserve(v);
  }
}).observe(document.documentElement, { childList: true, subtree: true });

export function convName(c) {
  if (isConsole(c)) return consoleTitle(c);
  if (c.kind === "direct") {
    const other = c.participants.find((p) => !(p.kind === "user" && p.id === state.me.id)) || c.participants[0];
    return other ? profileOf(other.kind, other.id).name : "Direct conversation";
  }
  return c.title || c.participants.map((p) => profileOf(p.kind, p.id).name).join(", ");
}
export function directOther(c) {
  return c.participants.find((p) => !(p.kind === "user" && p.id === state.me.id)) || c.participants[0];
}
export const isMember = (c) => c.participants.some((p) => p.kind === "user" && p.id === state.me.id);

// ---------------------------------------------------------------- toasts

export let toastTimer;
export function toast(msg, isError = false) {
  const t = $("#toast");
  t.textContent = msg;
  t.classList.toggle("error", isError);
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.hidden = true), isError ? 6000 : 3000);
}
export const sentence = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);
export function fail(err) { console.error(err); toast(sentence(err.message || String(err)), true); }

// ---------------------------------------------------------------- auth screen

export let authMode = "signin";
export function showAuth(message = "") {
  closeStream();
  $("#boot").hidden = true;
  $("#app").hidden = true;
  $("#auth").hidden = false;
  setAuthMode(authMode);
  $("#auth-error").textContent = message; // after setAuthMode, which clears it
  $("#auth-form [name=username]").focus();
  // Whether sign-ups are open can change (an admin's setting): ask again.
  fetch("/ui/auth/session").then((r) => r.json()).then((d) => { applyAuthInfo(d); passkeyAutofill(); }).catch(() => {});
}

export let authInfo = {};
export let setupToken = ""; // from the setup link in the server's log (#setup=…)
// applyAuthInfo shows what the server offers: sign-ups, password reset by email.
export function applyAuthInfo(d) {
  authInfo = d || {};
  const closed = authInfo.signup === false;
  $("#tab-signup").hidden = closed;
  if (closed && authMode === "signup") setAuthMode("signin");
  if (authInfo.needs_setup) {
    if (authMode !== "signup") setAuthMode("signup");
    $("#auth-note").textContent = setupToken
      ? "Welcome! Create the first account. It will be this Lounge's admin."
      : "This Lounge isn't set up yet. Open the setup link printed in the server's log to create the first (admin) account.";
  }
  $("#btn-forgot").hidden = !authInfo.mail || authMode !== "signin";
  showPasskeyButton();
  showSSOButton();
  $("#email-hint").textContent = authInfo.email_required ? "required: we'll send a link to confirm it" : "optional, for resetting your password";
}

// showSSOButton: "Sign in with …" above the password form, when an admin
// has set up single sign-on.
function showSSOButton() {
  const sso = authInfo.sso;
  const on = !!sso && authMode === "signin";
  $("#btn-sso").hidden = !on;
  $("#sso-or").hidden = !on;
  if (sso) {
    $("#btn-sso").textContent = sso.label || "Sign in with single sign-on";
    $("#sso-or span").textContent = sso.required ? "admins: sign in with a password" : "or, with a password";
  }
}

// resetAuthMode goes back to signing in (for code outside this file).
export function resetAuthMode() { authMode = "signin"; }

export function setAuthMode(mode) {
  authMode = mode;
  delete $("#auth-alt").dataset.gate;
  $("#auth-alt").hidden = true;
  $("#auth-form").hidden = false;
  $(".auth-tabs").hidden = false;
  $("#auth-note").textContent = "";
  $("#btn-forgot").hidden = !authInfo.mail || mode !== "signin";
  showPasskeyButton();
  showSSOButton();
  for (const el of document.querySelectorAll(".signup-only")) el.hidden = mode !== "signup";
  for (const tab of document.querySelectorAll(".auth-tabs button")) tab.setAttribute("aria-selected", String(tab.dataset.mode === mode));
  $("#auth-submit").textContent = mode === "signup" ? "Create account" : "Sign in";
  $("#auth-form [name=password]").autocomplete = mode === "signup" ? "new-password" : "current-password";
  $("#auth-error").textContent = "";
}

export function wireAuth() {
  for (const tab of document.querySelectorAll(".auth-tabs button")) tab.addEventListener("click", () => setAuthMode(tab.dataset.mode));
  $("#auth-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    const body = Object.fromEntries(f.entries());
    if (authMode === "signup" && setupToken) body.setup = setupToken;
    const btn = $("#auth-submit");
    btn.disabled = true;
    stopPasskeyAutofill();
    try {
      const r = await post(authMode === "signup" ? "/ui/auth/signup" : "/ui/auth/login", body);
      e.target.reset();
      authMode = "signin"; // next time (after signing out) the page opens on Sign in
      if (r.mfa_required) return showSecondStep(r);
      await start();
    } catch (err) {
      $("#auth-error").textContent = err.message;
    } finally {
      btn.disabled = false;
    }
  });
}

// ---------------------------------------------------------------- start

export async function start() {
  try {
    await initLanguage();
    sortSideLinks();
    // Links from emails: #verify=…, #reset=…, #invite=…; #setup=… from the server's log
    const link = /^#(verify|reset|invite|setup)=([A-Za-z0-9_-]{20,100})$/.exec(location.hash);
    let note = "";
    const sso = readSSOHash(); // back from single sign-on
    readConnectHash(); // back from connecting an app
    if (sso?.mfa) {
      try { const ch = await ssoSecondStep(sso.mfa); showAuth(); return showSecondStep(ch); } catch { sso.error = "expired"; }
    }
    if (link) {
      history.replaceState(null, "", location.pathname);
      if (link[1] === "reset") return showReset(link[2]);
      if (link[1] === "invite") return showInvite(link[2]);
      if (link[1] === "setup") { setupToken = link[2]; authMode = "signup"; }
      else {
        try {
          const r = await post("/ui/auth/verify", { token: link[2] });
          note = `Thanks! ${r.email} is confirmed.`;
        } catch (err) { note = err.message; }
      }
    }
    const res = await fetch("/ui/auth/session");
    const data = await res.json().catch(() => ({}));
    applyAuthInfo(data);
    state.myPasskeys = data.my_passkeys || 0;
    state.mySSO = !!data.my_sso;
    if (!data.user) {
      showAuth();
      if (note) $("#auth-note").textContent = note;
      if (sso?.error) $("#auth-error").textContent = ssoErrorText(sso.error);
      return;
    }
    if (sso?.error) setTimeout(() => toast(ssoErrorText(sso.error), true), 300);
    if (sso?.note) setTimeout(() => toast(sso.note), 300);
    delete $("#auth-alt").dataset.gate;
    if (data.needs_verify) return showVerifyGate(note);
    if (note) setTimeout(() => toast(note), 300);
    await refreshDirectory();
    stopPasskeyAutofill();
    $("#boot").hidden = true;
    $("#auth").hidden = true;
    $("#app").hidden = false;
    renderMe();
    await refreshConversations();
    const fromHash = decodeURIComponent(location.hash.slice(1));
    const share = /^share=([A-Za-z0-9_-]{16,64})$/.exec(fromHash); // a published link that needed signing in
    if (share) { location.replace("/share/" + share[1]); return; }
    const agent = /^agents\/([a-z0-9._-]{2,32})$/.exec(fromHash); // from an agent alert (agents.js)
    if (agent) { showEmpty(); import("./agents.js").then((m) => m.showAgent(agent[1])).catch(fail); history.replaceState(null, "", location.pathname); }
    else if (fromHash) openConversation(fromHash).catch(() => showEmpty());
    else showEmpty();
  } catch (err) {
    if (err.code !== 401) { $("#boot").textContent = "The lounge couldn't load: " + err.message; }
  }
}

export async function refreshDirectory() {
  const b = await rpc("bootstrap");
  state.dirVersion = b.directory_version;
  state.me = b.me;
  // A test copy (-test-copy) says so, so nobody mistakes it for the real one.
  state.semantic = !!b.semantic;
  document.body.classList.toggle("test-copy", !!b.test_copy);
  if (b.test_copy && !$("#test-copy-banner")) document.body.prepend(h("div", { id: "test-copy-banner", role: "status" }, "Test copy: no emails, push notifications or scheduled posts are sent from here."));
  loadSaved();
  if ("serviceWorker" in navigator && window.isSecureContext) navigator.serviceWorker.getRegistration("/").then(relinkPush).catch(() => {});
  // The account's colours win, so they follow you to every device.
  window.loungeTheme?.set(b.me?.theme || "system", b.me?.palette || "linen");
  state.users = new Map((b.users.users || []).map((u) => [u.id, u]));
  state.agents = new Set(b.users.agents || []); // agent accounts (apiaccess.js)
  state.bots = new Map((b.bots.bots || []).map((x) => [x.name, x]));
  state.models = b.models.models || [];
  state.tools = b.tools || [];
  state.defaultTools = b.default_tools || [];
  state.images = b.images || { enabled: false, generators: [] };
  state.voices = b.voices || { enabled: false, servers: [] };
  state.speech = b.speech || { servers: [] };
  state.videos = b.videos || { enabled: false, generators: [] };
  state.features = b.features || {};
  state.apps = b.apps || [];
  state.prefs = b.prefs || {};
  state.docreaders = !!b.docreaders; // scans and pictures can be documents
  state.doclab = !!b.doclab; // the document lab (doclab.js)
  state.shares = b.shares || []; // network shares to import from (netshares.js)
  state.documents = b.documents || {}; // My documents and collections (mydocs.js)
  $("#btn-collections").hidden = !(b.documents?.collections > 0);
  $("#btn-doclab").hidden = !state.doclab;
  $("#btn-spending").hidden = !b.spending; // your own spending (spending.js)
  $("#btn-agents").hidden = !b.agents_managed; // agents I manage (agents.js)
  state.memory = b.memory || null; // your memory's projects and chats (memory.js)
  // The account's language follows you to every device; switching reloads.
  if (rememberLanguage(state.prefs.language || "")) { location.reload(); return; }
  state.translation = b.translation || { on: false };
  state.web = b.web || { ready: false, pages: false };
  state.backends = b.backends || [];
  state.files = b.files || { enabled: false };
  updateImageUI();
  $("#admin-section").hidden = !state.me?.is_admin;
  $("#btn-voices").hidden = !(state.voices.enabled && state.me?.is_admin);
  $("#btn-speech").hidden = !state.me?.is_admin;
  $("#btn-mic").hidden = !dictationEngine(); // a server, or the browser's if allowed (media.js)
  updateVoiceButton(state.current);
  $("#btn-new-room").hidden = !(state.me?.is_admin || featureOn("user_rooms"));
}

// noteDirectory hears the server's directory version (from the live stream
// or the sidebar check) and reloads people, bots and settings when it moved
// on. Bursts of changes (an admin importing bots) become one reload.
export let dirTimer = null, dirLoading = null;
export function noteDirectory(version) {
  if (!version || version === state.dirVersion || !state.me || $("#app").hidden) return;
  clearTimeout(dirTimer);
  dirTimer = setTimeout(reloadDirectory, 250);
}

export async function reloadDirectory() {
  if (dirLoading) { await dirLoading; return; }
  dirLoading = (async () => {
    const wasAdmin = !!state.me?.is_admin;
    await refreshDirectory();
    renderMe();
    renderSidebar();
    if (state.current) { renderHeader(); renderMembers(); }
    else $("#room-desc").textContent = `Signed in as ${profileOf("user", state.me.id).name}`;
    if (wasAdmin && !state.me.is_admin) { closeDialog(); toast("You're no longer an admin."); }
  })();
  try { await dirLoading; } catch { /* signed out or offline: handled elsewhere */ } finally { dirLoading = null; }
}

export function renderMe() {
  const chip = $("#me-chip");
  chip.replaceChildren(avatar("user", state.me.id, "sm"), h("span", {}, profileOf("user", state.me.id).name));
}

// ---------------------------------------------------------------- sidebar

export async function refreshConversations() {
  const res = await rpc("myConversations");
  noteDirectory(res.directory_version);
  state.convs = res.conversations || [];
  state.archivedMine = res.archived || {};
  state.muted = res.muted || {};
  state.private = !!res.private;
  noteConsole(res);
  paintActivityCount(res.activity_unread || 0);
  if (state.me?.is_admin && Date.now() - (state.skillsChecked || 0) > 60000) {
    state.skillsChecked = Date.now();
    rpc("skills").then((r) => paintSkillsBadge(r.pending)).catch(() => {});
  }
  renderSidebar();
  setOnline(res.online);
  if (state.current) renderMuteButton();
}

// isArchived: put away by me, or a room archived for everyone.
export function isArchived(c) { return !!(c && (state.archivedMine[c.id] || c.archived_at)); }

export function renderSidebar() {
  const active = state.convs.filter((c) => !isArchived(c) && !isConsole(c));
  const archived = state.convs.filter((c) => isArchived(c) && !isConsole(c));
  const rooms = active.filter((c) => c.kind !== "direct");
  const dms = active.filter((c) => c.kind === "direct");
  const item = (c) => {
    const current = state.current?.id === c.id;
    const muted = isMuted(c.id);
    const unread = !current && !muted && (!state.seen[c.id] || c.updated_at > state.seen[c.id]);
    const icon = c.kind === "direct"
      ? presence(avatar(directOther(c).kind, directOther(c).id, "sm"), directOther(c).kind, directOther(c).id)
      : h("span", { class: "room-glyph", "aria-hidden": "true" }, c.archived_at ? "▣" : c.visibility === "public" ? "#" : "◆");
    return h("li", {}, h("button", {
      class: "conv-item" + (unread ? " unread" : "") + (muted ? " muted" : ""), type: "button",
      "aria-current": current ? "true" : "false",
      "aria-label": convName(c) + (unread ? ", new messages" : "") + (muted ? ", muted" : ""),
      title: muted ? muteLabel(c.id) : null,
      onclick: () => openConversation(c.id).catch(fail),
    }, icon, h("span", { class: "name" }, convName(c)), muted ? h("span", { class: "mute-mark", "aria-hidden": "true" }, "🔕") : null));
  };
  $("#room-list").replaceChildren(...(rooms.length ? rooms.map(item) : [h("li", { class: "side-empty" }, "No rooms yet.")]));
  $("#dm-list").replaceChildren(...(dms.length ? dms.map(item) : [h("li", { class: "side-empty" }, "No direct conversations yet.")]));
  $("#archived-section").hidden = !archived.length;
  $("#archived-list").replaceChildren(...archived.map(item));
  const unread = archived.filter((c) => state.current?.id !== c.id && !isMuted(c.id) && (!state.seen[c.id] || c.updated_at > state.seen[c.id])).length;
  $("#archived-count").textContent = archived.length + (unread ? ` · ${unread} new` : "");
  // Open the Archived list while you're looking at something in it.
  if (state.current && archived.some((c) => c.id === state.current.id)) $("#archived-box").open = true;
  renderConsoleList();
  renderRecents(item);
}

// Recents: your latest conversations of every kind, newest first: the 10
// newest, or up to 100 with Show all (its drop-down). It folds like Rooms.
const RECENTS = 10, RECENTS_ALL = 100;
function renderRecents(item) {
  const all = state.convs.filter((c) => !isArchived(c)).sort((a, b) => (a.updated_at < b.updated_at ? 1 : -1));
  const shown = all.slice(0, state.recentsAll ? RECENTS_ALL : RECENTS);
  $("#recents-section").hidden = !all.length;
  $("#recents-list").replaceChildren(...shown.map((c) => {
    if (!isConsole(c)) return item(c);
    return h("li", {}, h("button", {
      class: "conv-item console-item", type: "button", "aria-current": state.current?.id === c.id ? "true" : "false",
      title: consoleTitle(c), onclick: () => openConversation(c.id).catch(fail),
    }, h("span", { class: "room-glyph", "aria-hidden": "true" }, "✦"), h("span", { class: "name" }, consoleTitle(c))));
  }));
}

export function showEmpty() {
  closeArtifact();
  closeThread();
  closeStream();
  endVoice();
  stopAudio(true);
  clearAttachments();
  cancelRecording();
  state.current = null;
  $("#app").classList.remove("console-mode");
  leaveConsoleHeader();
  // Forget everything that belonged to the conversation, so nothing from it
  // lingers in the header or comes back from a late answer.
  state.auto = null;
  state.videoJobs = [];
  clearTimeout(jobsTimer);
  state.typing.clear();
  state.rendered.clear();
  state.toolEls.clear();
  state.msgs = [];
  state.lastSeq = 0;
  state.firstSeq = 0;
  history.replaceState(null, "", location.pathname);
  $("#room-title").textContent = "Lounge";
  $("#room-desc").textContent = `Signed in as ${profileOf("user", state.me.id).name}`;
  $("#seats").replaceChildren();
  $("#messages").replaceChildren();
  delete $("#messages").dataset.lastDay;
  renderTyping();
  $("#empty").hidden = false;
  $("#timeline").hidden = true;
  $("#composer-wrap").hidden = true;
  $("#join-bar").hidden = true;
  $("#archived-bar").hidden = true;
  // Only Search makes sense with no conversation open.
  for (const id of ["#btn-members", "#btn-slideshow", "#btn-code", "#btn-auto", "#btn-suggest", "#btn-attach", "#btn-files", "#btn-translate", "#btn-feeds", "#btn-memory", "#btn-voice"]) $(id).hidden = true;
  const auto = $("#btn-auto");
  auto.classList.remove("on");
  auto.title = "Auto replies: let bots, or a stand-in for you, reply on their own";
  $("#btn-search").hidden = false;
  toggleMembers(false);
  renderSidebar();
}

export async function openConversation(id) {
  if (state.replyTo && state.replyTo.conversation_id !== id) clearReply();
  const conv = await rpc("getConversation", { conversation_id: id });
  if (state.art && state.art.convId !== conv.id) closeArtifact(); // the panel belongs to its conversation
  if (state.thread && state.thread.convId !== conv.id) closeThread();
  closeStream();
  stopAudio(true);
  if (state.current?.id !== conv.id) { endVoice(); clearAttachments(); cancelRecording(); } // these belong to the conversation they started in
  state.current = conv;
  updateVoiceButton(conv);
  state.lastSeq = 0;
  state.firstSeq = 0;
  state.rendered.clear();
  state.toolEls.clear();
  state.typing.clear();
  state.msgs = [];
  delete $("#messages").dataset.lastDay;
  history.replaceState(null, "", "#" + encodeURIComponent(id));
  $("#app").classList.remove("nav-open");
  $("#messages").replaceChildren();
  $("#empty").hidden = true;
  $("#timeline").hidden = false;
  $("#composer-wrap").hidden = false;
  $("#btn-members").hidden = false;
  renderHeader();
  renderMembers();
  renderTyping();

  state.videoJobs = [];
  refreshVideoJobs(true);
  state.auto = null;
  refreshAuto();
  state.pins = [];
  refreshPins();
  state.summaries = null;
  refreshSummaries(); // summaries.js
  loadSkillsHere(conv);
  if (state.codeOn?.[conv.id]) refreshApprovalBar(conv.id).catch(() => {}); else { const ab = $("#approval-bar"); if (ab) ab.hidden = true; }
  await loadE2E(conv).catch(() => {});
  if (state.current?.id !== conv.id) return;
  renderHeader();
  state.docCloud = {}; // which shared documents are OK for cloud models (chat.js docChips)
  state.imgCloud = {};
  if (state.documents?.marks) { try { const x = await rpc("convDocs", { conversation_id: id }); state.docCloud = x.cloud || {}; state.imgCloud = x.images || {}; } catch { /* shown as local only */ } }
  const res = await rpc("getMessages", { conversation_id: id, limit: 80 });
  if (state.current?.id !== conv.id) return; // another conversation was opened meanwhile
  const msgs = res.messages || [];
  for (const m of msgs) appendMessage(m);
  $("#load-older").hidden = msgs.length < 80;
  scrollToBottom(true);
  markSeen();
  openStream();
  loadReads(conv);
  if (matchMedia("(min-width: 821px)").matches) $("#input").focus();
}

export function renderHeader() {
  const c = state.current;
  $("#room-title").textContent = convName(c);
  let desc = c.description || "";
  if (c.kind === "direct") {
    const o = directOther(c);
    const p = profileOf(o.kind, o.id);
    desc = p.bio || (o.kind === "bot" ? "Bot" : `@${o.id}`);
  } else if (!desc) {
    desc = c.visibility === "public" ? "Public room" : "Private room";
  }
  $("#room-desc").textContent = desc;
  const seats = c.participants.slice(0, 8).map((p) => {
    const a = avatar(p.kind, p.id, "sm");
    a.title = profileOf(p.kind, p.id).name + (p.kind === "bot" ? " (bot)" : "");
    return presence(a, p.kind, p.id);
  });
  if (c.participants.length > 8) seats.push(h("span", { class: "more" }, `+${c.participants.length - 8}`));
  $("#seats").replaceChildren(...seats);
  $("#btn-slideshow").hidden = !state.images.enabled;
  $("#btn-code").hidden = !featureOn("code") || !isMember(c);
  $("#btn-code").classList.toggle("on", !!state.codeOn?.[c.id]);
  $("#btn-auto").hidden = !state.models.length || !featureOn("auto_replies");
  $("#btn-schedule").hidden = !c.participants.some((p) => p.kind === "bot") || !(isMember(c) || state.me?.is_admin);
  $("#btn-pins").hidden = false;
  renderPinCount();
  renderSummaryButton();
  renderE2EHeader();
  const enc = e2eOn(c.id);
  $("#btn-attach").dataset.e2e = enc ? "1" : "";
  $("#btn-poll").hidden = !isMember(c) || enc;
  $("#btn-suggest").hidden = !state.models.length || !featureOn("suggestions");
  $("#btn-attach").hidden = !(state.images.enabled && featureOn("uploads")); // in encrypted chats, encrypted here first
  $("#btn-files").hidden = !state.files.enabled || enc;
  if (enc) { $("#btn-image").hidden = true; $("#btn-video").hidden = true; $("#btn-suggest").hidden = true; }
  syncDraftButton(enc); // translate.js
  const member = isMember(c);
  const readOnly = !!c.archived_at;
  $("#app").classList.toggle("console-mode", isConsole(c));
  if (isConsole(c)) renderConsoleHeader(c); else leaveConsoleHeader();
  renderArchivedBar(c);
  $("#join-bar").hidden = member || readOnly;
  $("#composer").hidden = !member || readOnly;
  if ($("#composer").hidden) closeTools(); // the + menu (composertools.js)
  $(".hint").hidden = !member || readOnly;
  renderSidebar();
}

export function markSeen() {
  const c = state.current;
  if (!c) return;
  const fresh = state.convs.find((x) => x.id === c.id);
  state.seen[c.id] = fresh?.updated_at || new Date().toISOString();
  saveSeen();
  renderSidebar();
  markRead();
}

// ---------------------------------------------------------------- live updates

// The stream of the open conversation. It must never quietly stop: a
// connection can die without the browser noticing (a laptop that slept, a
// proxy or Wi-Fi that dropped it), and the browser gives up for good on some
// errors. So the server pings every 20 seconds, and the page opens a new
// stream when it hears nothing for a while, when the browser gives up, and
// when the tab or the network comes back. After a reconnect the page also
// catches up on what changed meanwhile (edits, reactions, deletions).
const STREAM_STALE = 65000; // ~3 missed pings
let streamRetry = null;
let streamDelay = 1000;
let streamDownSince = 0;

function streamAlive(es) {
  if (state.es !== es) return;
  state.esSeen = Date.now();
  streamDelay = 1000;
  streamDownSince = 0;
  showLink(true);
}

function streamTrouble(es) {
  if (state.es !== es) return;
  if (!streamDownSince) streamDownSince = Date.now();
  setTimeout(() => { if (state.es === es && streamDownSince) showLink(false); }, 4000);
  if (es.readyState === EventSource.CLOSED) reopenStreamSoon(); // the browser gave up: try again ourselves
}

function reopenStreamSoon() {
  clearTimeout(streamRetry);
  streamRetry = setTimeout(() => { if (state.current) reopenStream(); }, streamDelay);
  streamDelay = Math.min(streamDelay * 2, 30000);
}

// reopenStream: a new stream from the last message we have, then a catch-up.
export function reopenStream() {
  if (!state.current) return;
  if (state.es) { state.es.close(); state.es = null; }
  openStream(true);
}

// showLink: a quiet note while the live connection is down.
function showLink(up) {
  let note = $("#link-note");
  if (!note) {
    note = h("p", { id: "link-note", class: "link-note", role: "status", hidden: true });
    $("#typing")?.before(note);
  }
  note.hidden = up;
  note.textContent = up ? "" : "Reconnecting… new messages will show up as soon as it's back.";
}

// streamCheck: run every few seconds, and when the tab or network returns.
export function streamCheck() {
  if (!state.current || $("#app").hidden) return;
  const es = state.es;
  if (!es || es.readyState === EventSource.CLOSED || Date.now() - (state.esSeen || 0) > STREAM_STALE) {
    if (!streamRetry || es) { clearTimeout(streamRetry); streamRetry = null; reopenStream(); }
  }
}

// resync: after a reconnect, the newest messages again, to pick up what
// changed while the stream was down (new ones arrive on the stream itself).
async function resync(convId) {
  let res;
  try { res = await rpc("getMessages", { conversation_id: convId, limit: 80 }); } catch { return; }
  if (state.current?.id !== convId) return;
  const fresh = res.messages || [];
  const bySeq = new Map(state.msgs.map((m) => [m.seq, m]));
  const sig = (m) => JSON.stringify([m.content, m.data, m.edited_at]);
  for (const m of fresh) {
    const old = bySeq.get(m.seq);
    if (old && sig(old) !== sig(m)) replaceMessage(m);
  }
  // Deleted meanwhile: gone from the range the server sent.
  if (fresh.length) {
    const lo = fresh[0].seq, have = new Set(fresh.map((m) => m.seq));
    const gone = state.msgs.filter((m) => m.seq >= lo && m.seq <= fresh.at(-1).seq && !have.has(m.seq) && m.kind === "message" && !m.data?.thread).map((m) => m.id);
    if (gone.length) removeMessages(convId, gone);
  }
  state.typing.clear(); // "is writing…" from before may be long over
  for (const key of [...state.drafts.keys()]) dropDraft(key);
  renderTyping();
  refreshPins();
}

export function openStream(catchUp = false) {
  const c = state.current;
  clearTimeout(streamRetry);
  streamRetry = null;
  const es = new EventSource(`/ui/events?conversation_id=${encodeURIComponent(c.id)}&after=${state.lastSeq}`);
  state.es = es;
  state.esSeen = Date.now();
  let readyOnce = false;
  es.addEventListener("open", () => streamAlive(es));
  es.addEventListener("error", () => streamTrouble(es));
  es.addEventListener("ping", () => streamAlive(es));
  // Every (re)connect starts with "ready"; after the first, catch up.
  es.addEventListener("ready", () => {
    streamAlive(es);
    if (catchUp || readyOnce) resync(c.id);
    readyOnce = true;
  });
  es.addEventListener("message", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const m = JSON.parse(e.data);
    if (m.seq <= state.lastSeq && state.rendered.has(m.seq)) return;
    const stick = nearBottom();
    if (m.author_kind === "bot") dropDraft("bot:" + m.author_id); // the reply takes its draft's place
    appendMessage(m);
    onConsoleMessage(c, m);
    if (m.data?.project) onProjectMessage(m);
    if (m.data?.images && state.slideshow?.convId === c.id) state.slideshow.add(m);
    if (m.author_kind === "bot" && !m.data?.images) state.typing.delete("bot:" + m.author_id);
    if (!voiceActive(c.id) && readAloudOn(c.id) && canSpeak(m) && !(m.author_kind === "user" && m.author_id === state.me.id)) enqueueSpeech(m);
    voiceOnMessage(m); // voice mode reads the reply and listens again (voice.js)
    if (m.kind === "event" && m.data && (m.data.event === "join" || m.data.event === "leave")) refreshCurrent();
    if (m.kind === "event" && m.data && (m.data.event === "archived" || m.data.event === "reopened")) { refreshCurrent(); refreshConversations().catch(() => {}); }
    renderTyping();
    if (!m.data?.thread) renderReceipts();
    if (stick || (m.author_kind === "user" && m.author_id === state.me.id)) scrollToBottom(true);
    bumpConversation(c.id, m.created_at);
    if (!document.hidden) markSeen();
  });
  es.addEventListener("directory", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    noteDirectory(JSON.parse(e.data).version);
  });
  es.addEventListener("read", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    onRead(JSON.parse(e.data));
  });
  es.addEventListener("removed", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const ev = JSON.parse(e.data);
    removeMessages(ev.conversation_id, ev.message_ids || []);
  });
  es.addEventListener("code", (e) => {
    const d = JSON.parse(e.data);
    onCodeEvent(d);
  });
  es.addEventListener("edited", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const m = JSON.parse(e.data);
    if (m.author_kind === "bot") state.typing.delete("bot:" + m.author_id);
    replaceMessage(m);
    renderTyping();
  });
  es.addEventListener("summary", () => {
    if (state.es !== es) return;
    streamAlive(es);
    refreshSummaries();
  });
  es.addEventListener("pins", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    refreshPins();
  });
  es.addEventListener("poll", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const ev = JSON.parse(e.data);
    updatePoll(ev.conversation_id, ev.message_id, ev.poll);
  });
  es.addEventListener("preview", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const ev = JSON.parse(e.data);
    const m = state.msgs.find((x) => x.id === ev.message_id);
    if (m && state.current?.id === ev.conversation_id) replaceMessage({ ...m, data: ev.data });
  });
  es.addEventListener("reactions", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const ev = JSON.parse(e.data);
    updateReactions(ev.conversation_id, ev.message_id, ev.reactions || []);
  });
  es.addEventListener("draft", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const ev = JSON.parse(e.data);
    if (ev.active) showDraft(ev); else dropDraft("bot:" + ev.bot);
    renderTyping();
  });
  es.addEventListener("typing", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const ev = JSON.parse(e.data);
    const film = (ev.activity || "").startsWith("filming");
    const key = (ev.bot ? "bot:" + ev.bot : "user:" + ev.user) + (film ? ":film" : "");
    if (film) refreshVideoJobs();
    if (ev.active) state.typing.set(key, { name: ev.name || profileOf(ev.bot ? "bot" : "user", ev.bot || ev.user).name, activity: ev.activity || "thinking" });
    else state.typing.delete(key);
    renderTyping();
  });
  es.addEventListener("gone", (e) => {
    if (state.es !== es) return;
    streamAlive(es);
    const reason = JSON.parse(e.data || "{}").reason;
    closeStream();
    toggleMembers(false);
    const what = c.kind === "direct" ? `Your conversation with ${convName(c)}` : convName(c);
    toast(reason === "deleted" ? `${what} was deleted.` : "You no longer have access to that conversation.");
    showEmpty(); refreshConversations().catch(() => {});
  });
}

export function closeStream() {
  clearTimeout(streamRetry);
  streamRetry = null;
  streamDownSince = 0;
  showLink(true);
  if (state.es) { state.es.close(); state.es = null; }
  for (const key of [...state.drafts.keys()]) dropDraft(key);
}

// showDraft shows (or updates) a bot's reply while it's being written. It
// sits at the end of the list, isn't a message (no seq, no tools), and goes
// when the real reply arrives.
export function showDraft(ev) {
  const key = "bot:" + ev.bot;
  if (ev.thread && state.thread?.root.id !== ev.thread) return; // a thread that isn't open: "thinking" is enough
  const stick = nearBottom();
  let li = state.drafts.get(key);
  if (!li || !li.isConnected) {
    const list = ev.thread ? $("#thread-msgs") : $("#messages");
    li = renderMessage({ kind: "message", author_kind: "bot", author_id: ev.bot, author_name: ev.name, content: "", created_at: new Date().toISOString(), data: {} }, list.lastElementChild);
    li.classList.add("draft");
    li.querySelector(".msg-tools")?.remove();
    li.removeAttribute("data-seq");
    li.setAttribute("aria-busy", "true");
    list.append(li);
    state.drafts.set(key, li);
  }
  const body = li.querySelector(".msg-body");
  // A code block still being written: close it, so it shows as code.
  const text = (ev.text.match(/```/g) || []).length % 2 ? ev.text + "\n```" : ev.text;
  const md = renderMarkdown(text);
  // The caret goes at the end of the last line written.
  let at = md.lastElementChild;
  while (at?.lastElementChild && /^(UL|OL|LI|BLOCKQUOTE|PRE|TABLE|TBODY|TR)$/.test(at.tagName)) at = at.lastElementChild;
  (at || md).append(h("span", { class: "draft-caret", "aria-hidden": "true" }));
  body.replaceChildren(...[ev.cut ? h("p", { class: "subtle" }, "…") : null, md].filter(Boolean));
  if (stick) scrollToBottom(true);
}

export function dropDraft(key) {
  const li = state.drafts.get(key);
  if (!li) return;
  state.drafts.delete(key);
  li.remove();
}

export async function refreshCurrent() {
  const id = state.current?.id;
  if (!id) return;
  try {
    const conv = await rpc("getConversation", { conversation_id: id });
    if (state.current?.id !== id) return; // closed or switched while this was on its way
    state.current = conv;
    renderHeader();
    renderMembers();
  } catch (err) { if (err.code === -32002 && state.current?.id === id) showEmpty(); }
}

export function bumpConversation(id, ts) {
  const c = state.convs.find((x) => x.id === id);
  if (c && ts > c.updated_at) { c.updated_at = ts; state.convs.sort((a, b) => (a.updated_at < b.updated_at ? 1 : -1)); }
}

export function renderTyping() {
  const el = $("#typing");
  if (!state.typing.size) { el.replaceChildren(); return; }
  const byActivity = new Map();
  for (const [key, { name, activity }] of state.typing) {
    if (state.drafts.has(key) && activity === "thinking") continue; // its draft shows it's writing
    if (!byActivity.has(activity)) byActivity.set(activity, []);
    byActivity.get(activity).push(name);
  }
  const verbs = { thinking: ["is thinking", "are thinking"], painting: ["is creating a picture", "are creating pictures"], looking: ["is looking at the photo", "are looking at the photo"],
    filming: ["is making a video", "are making videos"], searching: ["is searching the web", "are searching the web"], researching: ["is researching", "are researching"], checking: ["is double-checking a reply", "are double-checking replies"], waiting: ["is waiting for approval", "are waiting for approval"], "writing files": ["is writing files", "are writing files"], writing: ["is getting an auto reply written", "are getting auto replies written"], filming_queued: ["is waiting for the video machine", "are waiting for the video machine"],
    queued: ["is waiting for the model (it's busy with other requests)", "are waiting for the model (it's busy with other requests)"], reloading: ["is reloading its model (it kept answering nothing)", "are reloading their models"],
    summarizing: ["is catching up on earlier messages", "are catching up on earlier messages"] };
  const phrases = [...byActivity].map(([activity, names]) => {
    const who = names.length === 1 ? names[0] : names.slice(0, -1).join(", ") + " and " + names.at(-1);
    const [one, many] = verbs[activity] || verbs.thinking;
    return `${who} ${names.length === 1 ? one : many}`;
  });
  const stops = state.videoJobs.filter((j) => j.conversation_id === state.current?.id &&
    ((j.author_kind === "user" && j.author_id === state.me?.id) || state.me?.is_admin)).map((j) =>
    h("button", { type: "button", class: "link-btn stop-video", title: "Stop making this video" + (j.prompt ? ": " + j.prompt : ""),
      onclick: () => rpc("cancelVideo", { conversation_id: j.conversation_id, job_id: j.id }).catch(fail) },
    j.author_kind === "user" && j.author_id === state.me?.id ? "Stop my video" : `Stop ${j.author_name}'s video`));
  const c = state.current;
  const busyBots = [...state.typing].filter(([k, v]) => (k.startsWith("bot:") && !k.endsWith(":film")) || v.activity === "writing").map(([k]) => k);
  if (busyBots.length && c && isMember(c) && !c.archived_at) {
    stops.unshift(h("button", { type: "button", class: "link-btn stop-reply", title: "Stop " + (busyBots.length > 1 ? "these replies" : "this reply") + " (Esc)",
      onclick: stopReplies }, busyBots.length > 1 ? "Stop replies" : "Stop"));
  }
  const mine = state.typing.get("user:" + state.me?.id);
  if (mine?.activity === "painting") {
    stops.unshift(h("button", { type: "button", class: "link-btn stop-picture", title: "Stop making this picture",
      onclick: () => rpc("stop", { conversation_id: c.id, picture: true }).catch(fail) }, "Stop my picture"));
  }
  el.replaceChildren(phrases.join(", "), h("span", { class: "dots", "aria-hidden": "true" }, h("span", {}, "."), h("span", {}, "."), h("span", {}, ".")), ...stops);
}

export function stopReplies() {
  if (!state.current) return;
  rpc("stop", { conversation_id: state.current.id }).catch(fail);
}

// ---------------------------------------------------------------- members panel

export function renderMembers() {
  const c = state.current;
  if (!c) return;
  const people = c.participants.filter((p) => p.kind === "user");
  const bots = c.participants.filter((p) => p.kind === "bot");
  const row = (p) => {
    const prof = profileOf(p.kind, p.id);
    const sub = p.kind === "bot" ? (prof.bio || "Bot") : (p.id === state.me.id ? "You" : "@" + p.id);
    const b = h("button", { class: "member", type: "button", onclick: () => showProfile(p.kind, p.id) },
      presence(avatar(p.kind, p.id, "sm"), p.kind, p.id), h("span", { class: "who" }, h("strong", {}, prof.name), h("small", {}, sub)));
    return p.kind === "user" ? h("div", { class: "member-row", dataset: { user: p.id } }, b) : b; // rooms.js adds roles and a menu
  };
  // Redrawn only when who's in it (or how they're shown) changed: a redraw
  // under the pointer moves the buttons someone is about to click.
  const list = $("#member-list");
  const sig = JSON.stringify([c.id, state.me.id, c.participants.map((p) => [p.kind, p.id, profileOf(p.kind, p.id).name, profileOf(p.kind, p.id).bio || "", profileOf(p.kind, p.id).avatar || ""])]);
  if (list.dataset.sig !== sig) {
    list.dataset.sig = sig;
    list.replaceChildren(...[
      people.length ? h("h3", {}, `People (${people.length})`) : null, ...people.map(row),
      bots.length ? h("h3", {}, `Bots (${bots.length})`) : null, ...bots.map(row),
    ].filter(Boolean));
    paintRoomInfo(); // roles and menus from what's known, at once
  }
  updateChatProjectButton(c); // memory.js
  const direct = c.kind === "direct";
  const member = isMember(c);
  $("#btn-invite").hidden = direct || !member || !!c.archived_at;
  $("#btn-leave").hidden = direct || !member;
  const mine = !!state.archivedMine[c.id];
  const arch = $("#btn-archive");
  arch.hidden = !member;
  arch.textContent = mine ? "Unarchive" : "Archive";
  arch.title = mine ? "Put it back in your list" : "Move it to your Archived list; nothing changes for anyone else";
  const all = $("#btn-archive-all");
  all.hidden = !(c.kind === "room" && (c.created_by === state.me.id || state.me.is_admin));
  all.textContent = c.archived_at ? "Reopen room" : "Archive for all";
  all.title = c.archived_at ? "Let people post again" : "Make the room read-only for everyone; it can be reopened";
  // Rooms: the creator or an admin can delete. Direct: either person can.
  const del = $("#btn-delete");
  del.hidden = direct ? !member : !(c.kind === "room" && (c.created_by === state.me.id || state.me.is_admin));
  // "Click again to …" stays armed while it's the same conversation.
  for (const [b, label] of [[all, all.textContent], [del, direct ? "Delete conversation" : "Delete room"], [$("#btn-leave"), "Leave room"]]) {
    if (b.dataset.armed && b.dataset.conv === c.id) continue;
    disarm(b, label);
    b.dataset.conv = c.id;
  }
  $("#members-title").textContent = direct ? "Details" : "Members";
  const voicesHere = state.voices.enabled && state.voices.servers.length > 0;
  $("#read-aloud-row").hidden = !voicesHere;
  $("#read-aloud").checked = readAloudOn(c.id);
  $("#btn-members .lbl").textContent = direct ? "Details" : "Members";
  renderMuteButton();
  $("#btn-export").hidden = false;
  if (state.roomInfo?.convId !== c.id) { $("#btn-keep").hidden = true; $("#keep-note").hidden = true; }
  if (!$("#members").hidden) loadRoomInfo();
}

// disarmMembers puts "Click again to …" buttons back (the panel closed).
export function disarmMembers() {
  const c = state.current;
  if (!c) return;
  disarm($("#btn-leave"), "Leave room");
  disarm($("#btn-delete"), c.kind === "direct" ? "Delete conversation" : "Delete room");
  disarm($("#btn-archive-all"), c.archived_at ? "Reopen room" : "Archive for all");
}

export function toggleMembers(force) {
  const panel = $("#members");
  const show = force ?? panel.hidden;
  panel.hidden = !show;
  if (!show) disarmMembers();
  if (show) loadRoomInfo();
  $("#btn-members").setAttribute("aria-expanded", String(show));
}

// ---------------------------------------------------------------- archiving

export const dateFmt = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", year: "numeric" });

export function renderArchivedBar(c) {
  const bar = $("#archived-bar");
  const canReopen = c.kind === "room" && (c.created_by === state.me.id || state.me.is_admin);
  if (c.archived_at) {
    const by = c.archived_by ? profileOf("user", c.archived_by).name : "Someone";
    bar.replaceChildren(...[
      h("span", {}, h("strong", {}, "Archived. "), `${by} archived this room on ${dateFmt.format(new Date(c.archived_at))}. It's read-only; the history is all still here.`),
      canReopen ? action("Reopen room", async () => setArchived(c, false, true), "btn btn-primary") : null].filter(Boolean));
    bar.hidden = false;
  } else if (state.archivedMine[c.id]) {
    bar.replaceChildren(
      h("span", {}, "You archived this conversation. Posting here brings it back to your list."),
      action("Unarchive", async () => setArchived(c, false, false), "btn"));
    bar.hidden = false;
  } else {
    bar.hidden = true;
    bar.replaceChildren();
  }
}

export async function setArchived(c, archived, everyone) {
  await rpc("archive", { conversation_id: c.id, archived, everyone });
  await refreshConversations();
  if (state.current?.id === c.id) await refreshCurrent();
  toast(everyone ? (archived ? "Room archived for everyone" : "Room reopened") : (archived ? "Moved to Archived" : "Back in your list"));
}

// ---------------------------------------------------------------- wiring

export function wireApp() {
  // The first click or key press anywhere unlocks sound (see unlockAudio).
  for (const ev of ["pointerdown", "keydown"]) document.addEventListener(ev, unlockAudio, { capture: true });
  $("#me-chip").addEventListener("click", editProfile);
  $("#btn-new-room").addEventListener("click", createRoom);
  $("#btn-browse").addEventListener("click", () => browseRooms().catch(fail));
  $("#empty-browse").addEventListener("click", () => browseRooms().catch(fail));
  $("#btn-new-dm").addEventListener("click", newDirect);
  $("#empty-dm").addEventListener("click", newDirect);
  $("#btn-bots").addEventListener("click", () => showBots().catch(fail));
  $("#btn-help").addEventListener("click", () => showHelp().catch(fail));
  $("#btn-voice").addEventListener("click", () => startVoice());
  const count = $("#recents-count"); // Latest 10 or Show all, remembered on this device
  try { count.value = localStorage.getItem("lounge.recents") === "all" ? "all" : "10"; } catch { /* default */ }
  state.recentsAll = count.value === "all";
  count.addEventListener("change", () => {
    state.recentsAll = count.value === "all";
    try { localStorage.setItem("lounge.recents", count.value); } catch { /* not kept */ }
    renderSidebar();
  });
  $("#btn-generators").addEventListener("click", () => showGenerators().catch(fail));
  $("#btn-published").addEventListener("click", () => publishedDialog(true).catch(fail));
  $("#btn-codeadmin").addEventListener("click", () => showCodeAdmin().catch(fail));
  $("#btn-backups").addEventListener("click", () => showBackups().catch(fail));
  $("#btn-dashboard").addEventListener("click", () => showDashboard().catch(fail));
  $("#btn-activity").addEventListener("click", () => showActivity().catch(fail));
  $("#btn-apiaccess").addEventListener("click", () => showAPIAdmin().catch(fail));
  $("#btn-sso-admin").addEventListener("click", () => showSSOAdmin().catch(fail));
  $("#btn-monitoring").addEventListener("click", () => showMonitoring().catch(fail));
  $("#btn-proxy").addEventListener("click", () => showProxy().catch(fail));
  $("#btn-evals").addEventListener("click", () => showEvals().catch(fail));
  $("#btn-data").addEventListener("click", () => showDataControls().catch(fail));
  $("#btn-connectors").addEventListener("click", () => showConnectorsAdmin().catch(fail));
  $("#btn-consoleadmin").addEventListener("click", () => showConsoleAdmin().catch(fail));
  $("#btn-summary").addEventListener("click", () => showSummaries().catch(fail));
  $("#btn-console-new").addEventListener("click", () => newConsoleChat().catch(fail));
  wireSideGroups();
  wireFolds();
  $("#btn-adminhelp").addEventListener("click", () => showHelp(null, { admin: true }).catch(fail));
  $("#btn-code").addEventListener("click", () => {
    if (state.art?.mode === "code" && state.art.convId === state.current?.id) closeArtifact();
    else openCode(state.current.id).catch(fail);
  });
  wireArtifactResize();
  $("#btn-image").addEventListener("click", () => createPicture());
  $("#btn-video").addEventListener("click", () => createVideo());
  $("#btn-users").addEventListener("click", () => showUsers().catch(fail));
  $("#btn-groups").addEventListener("click", () => showGroups().catch(fail));
  $("#btn-settings").addEventListener("click", () => showSettings().catch(fail));
  $("#btn-email").addEventListener("click", () => showEmailSettings().catch(fail));
  $("#btn-websearch").addEventListener("click", () => showWebSearch().catch(fail));
  $("#btn-providers").addEventListener("click", () => showProviders().catch(fail));
  $("#btn-mcpservers").addEventListener("click", () => showMCPServers().catch(fail));
  $("#btn-forgot").addEventListener("click", () => showForgot());
  $("#btn-passkey").addEventListener("click", () => passkeySignIn(false));
  $("#btn-auto").addEventListener("click", () => showAutoReplies().catch(fail));
  $("#btn-schedule").addEventListener("click", () => showSchedules().catch(fail));
  $("#btn-pins").addEventListener("click", () => showPins().catch(fail));
  $("#btn-saved").addEventListener("click", () => showSaved().catch(fail));
  $("#btn-for-me").addEventListener("click", () => showForMe().catch(fail));
  $("#btn-skills").addEventListener("click", () => showSkills().catch(fail));
  $("#btn-poll").addEventListener("click", () => createPollDialog("", []));
  $("#btn-e2e").addEventListener("click", () => e2eButton().catch(fail));
  $("#btn-suggest").addEventListener("click", () => suggestReply());
  wireDraftTranslate();
  $("#btn-translation").addEventListener("click", () => showTranslationAdmin().catch(fail));
  $("#btn-agents").addEventListener("click", () => import("./agents.js").then((m) => m.showAgents()).catch(fail));
  $("#btn-spending").addEventListener("click", () => import("./spending.js").then((m) => m.showSpending()).catch(fail));
  $("#btn-doclab").addEventListener("click", () => import("./doclab.js").then((m) => m.showDocLab()).catch(fail));
  $("#btn-mydocs").addEventListener("click", () => import("./mydocs.js").then((m) => m.showMyDocs()).catch(fail));
  $("#btn-collections").addEventListener("click", () => import("./mydocs.js").then((m) => m.showCollections()).catch(fail));
  $("#btn-admincollections").addEventListener("click", () => import("./mydocs.js").then((m) => m.showCollectionsAdmin()).catch(fail));
  $("#btn-doctypes").addEventListener("click", () => import("./mydocs.js").then((m) => m.showDocTypesAdmin()).catch(fail));
  $("#btn-netshares").addEventListener("click", () => import("./netshares.js").then((m) => m.showNetSharesAdmin()).catch(fail));
  $("#btn-storage").addEventListener("click", () => import("./netshares.js").then((m) => m.showStorageAdmin()).catch(fail));
  $("#btn-docreaders").addEventListener("click", () => import("./docreaders.js").then((m) => m.showDocReadersAdmin()).catch(fail));
  $("#btn-videogens").addEventListener("click", () => showVideoGens().catch(fail));
  $("#btn-voices").addEventListener("click", () => showVoiceServers().catch(fail));
  $("#btn-speech").addEventListener("click", () => showSpeechServers().catch(fail));
  $("#read-aloud").addEventListener("change", (e) => {
    if (!state.current) return;
    setReadAloud(state.current.id, e.target.checked);
    if (!e.target.checked) stopAudio(true);
    toast(e.target.checked ? "New replies will be read aloud" : "Reading aloud is off");
  });
  $("#btn-search").addEventListener("click", search);
  $("#btn-home").addEventListener("click", () => { if (state.current) showEmpty(); $("#app").classList.remove("nav-open"); });
  $("#btn-archive").addEventListener("click", () => state.current && setArchived(state.current, !state.archivedMine[state.current.id], false).catch(fail));
  $("#btn-archive-all").addEventListener("click", (e) => {
    const c = state.current;
    if (!c) return;
    if (!c.archived_at && !confirmInline(e.currentTarget, "Confirm")) return;
    setArchived(c, !c.archived_at, true).catch(fail);
  });
  $("#btn-slideshow").addEventListener("click", () => openSlideshow().catch(fail));
  $("#btn-members").addEventListener("click", () => toggleMembers());
  $("#btn-close-members").addEventListener("click", () => toggleMembers(false));
  $("#btn-invite").addEventListener("click", invite);
  $("#btn-menu").addEventListener("click", () => $("#app").classList.toggle("nav-open"));
  $("#load-older").addEventListener("click", () => loadOlder().catch(fail));
  $("#btn-join").addEventListener("click", async () => {
    try {
      await rpc("join", { conversation_id: state.current.id });
      await refreshConversations(); await refreshCurrent();
      $("#input").focus();
    } catch (err) { fail(err); }
  });
  $("#btn-leave").addEventListener("click", async (e) => {
    const btn = e.currentTarget; // only set while the click is being handled, so keep it
    if (!confirmInline(btn, "Confirm")) return;
    try {
      await rpc("leave", { conversation_id: state.current.id });
      disarm(btn, "Leave room");
      showEmpty();
      await refreshConversations();
    } catch (err) { fail(err); }
  });
  $("#btn-delete").addEventListener("click", async (e) => {
    const c = state.current;
    const direct = c.kind === "direct";
    const withPerson = direct && directOther(c).kind === "user";
    const confirmText = withPerson ? "Delete for both" : "Confirm";
    if (!confirmInline(e.currentTarget, confirmText)) return;
    try {
      await rpc(direct ? "deleteDirect" : "deleteRoom", { conversation_id: c.id });
      showEmpty(); // also closes the stream: our own delete, so no "no longer available" notice
      await refreshConversations();
      toast(direct ? "Conversation deleted" : "Room deleted");
    } catch (err) { fail(err); renderMembers(); }
  });
  document.addEventListener("click", (e) => {
    const app = $("#app");
    if (app.classList.contains("nav-open") && !e.target.closest("#sidebar") && !e.target.closest("#btn-menu")) app.classList.remove("nav-open");
  });
  // Back to the tab: catch up at once rather than at the next check.
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) return;
    streamCheck(); // a laptop that slept, a phone that put the tab away: is the stream still there?
    markSeen();
    if (state.me && !$("#app").hidden) refreshConversations().catch(() => {});
  });
  // Following a room link (…/#<id>) while the app is open switches to it.
  window.addEventListener("hashchange", () => {
    const id = decodeURIComponent(location.hash.slice(1));
    if (/^(verify|reset|invite|setup|share|sso-[a-z-]+|connected|connect-error)(=|$)/.test(id)) return; // an emailed, setup or share link; handled elsewhere
    const agent = /^agents\/([a-z0-9._-]{2,32})$/.exec(id);
    if (agent && state.me) { import("./agents.js").then((m) => m.showAgent(agent[1])).catch(fail); return; }
    if (!id || !state.me || $("#app").hidden || id === state.current?.id) return;
    openConversation(id).catch(() => { toast("That conversation isn't available.", true); showEmpty(); });
  });
  wireComposer();
  wireDialog();
  wireMute();
  wireRoomTools();

  // The network came back, or the page came back from the browser's cache.
  addEventListener("online", () => { if (state.current && !$("#app").hidden) reopenStream(); });
  addEventListener("pageshow", (e) => { if (e.persisted && state.current) reopenStream(); });
  setInterval(streamCheck, 10000);
  // Keep the sidebar fresh (new DMs, activity in other rooms).
  setInterval(() => {
    if (!$("#app").hidden && !document.hidden) refreshConversations().catch(() => {});
  }, 8000);
}

wireAuth();
wireApp();
// An emailed link pasted into a tab that's already open only changes the #part.
addEventListener("hashchange", () => { if (/^#(verify|reset|invite|setup|sso-[a-z-]+)(=|$)/.test(location.hash)) start(); });
start();

// ---------------------------------------------------------------- sidebar groups

// The links inside each sidebar group (Bots, and Admin's Overview, Server…)
// go A–Z in the reader's language; the groups themselves keep their order.
// Only the order changes: every link keeps its id and handler.
function sortSideLinks() {
  for (const body of document.querySelectorAll(".side-group-body")) {
    const links = [...body.children].filter((el) => el.matches("button.side-link"));
    for (const el of links) if (!el.dataset.sortName) el.dataset.sortName = (el.firstChild?.nodeValue || el.textContent).trim();
    body.append(...az(links, (el) => el.dataset.sortName));
  }
}

// The sidebar's drop-down groups (Admin's Overview, People & access…): which
// are open is remembered on this device; a group whose links are all hidden
// (Media without any media servers) is hidden; a closed group shows the
// count of anything inside that needs attention.
function wireSideGroups() {
  const sideGroupsKey = "lounge.sideGroups"; // (here: this runs while the module is still loading)
  let open = { overview: true, bots: true };
  try { open = { ...open, ...JSON.parse(localStorage.getItem(sideGroupsKey) || "{}") }; } catch { /* defaults */ }
  const groups = [...document.querySelectorAll(".side-group")];
  for (const g of groups) {
    g.open = !!open[g.dataset.group];
    g.addEventListener("toggle", () => {
      open[g.dataset.group] = g.open;
      try { localStorage.setItem(sideGroupsKey, JSON.stringify(open)); } catch { /* not kept */ }
      syncSideGroups();
    });
  }
  syncSideGroups();
  const watch = new MutationObserver(syncSideGroups);
  for (const g of groups) watch.observe(g.querySelector(".side-group-body"), { attributes: true, attributeFilter: ["hidden"], subtree: true, childList: true, characterData: true });
}

// The Code, Rooms and Direct headings fold their lists away (the +
// beside each still works). Folded, a heading shows how many conversations
// in it have something new. Which are folded is remembered on this device.
function wireFolds() {
  const key = "lounge.sideFolds";
  let folded = {};
  try { folded = JSON.parse(localStorage.getItem(key) || "{}"); } catch { /* none */ }
  for (const btn of document.querySelectorAll(".side-fold")) {
    const body = document.getElementById(btn.getAttribute("aria-controls"));
    const set = (open) => {
      btn.setAttribute("aria-expanded", String(open));
      body.hidden = !open;
      syncFolds();
    };
    set(!folded[btn.dataset.fold]);
    btn.addEventListener("click", () => {
      const open = btn.getAttribute("aria-expanded") !== "true";
      folded[btn.dataset.fold] = !open;
      try { localStorage.setItem(key, JSON.stringify(folded)); } catch { /* not kept */ }
      set(open);
    });
  }
  const watch = new MutationObserver(syncFolds);
  for (const b of document.querySelectorAll(".side-fold-body")) watch.observe(b, { subtree: true, childList: true, attributes: true, attributeFilter: ["class"] });
}

function syncFolds() {
  for (const btn of document.querySelectorAll(".side-fold")) {
    const body = document.getElementById(btn.getAttribute("aria-controls"));
    const n = body.querySelectorAll(".conv-item.unread").length;
    const badge = btn.querySelector(".side-fold-count");
    const open = btn.getAttribute("aria-expanded") === "true";
    badge.hidden = open || !n;
    badge.textContent = n ? String(n) : "";
    btn.setAttribute("aria-label", btn.firstChild.textContent.trim() + (!open && n ? `, ${n} with new messages` : ""));
  }
}

export function syncSideGroups() {
  for (const g of document.querySelectorAll(".side-group")) {
    const links = [...g.querySelectorAll(".side-group-body > .side-link")];
    g.hidden = links.every((l) => l.hidden);
    let n = 0;
    for (const c of g.querySelectorAll(".side-group-body .side-count")) if (!c.hidden && !c.closest("[hidden]")) n += Number(c.textContent) || 0;
    const badge = g.querySelector(".side-group-count");
    badge.hidden = g.open || !n;
    badge.textContent = n ? String(n) : "";
  }
}
