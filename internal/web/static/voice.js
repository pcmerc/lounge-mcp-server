// Lounge — voice mode: a hands-free conversation with the bots in a chat.
// You talk; when you stop (a short pause), what you said is sent; the bot's
// reply is read aloud in its voice; then it listens again. Tap the circle to
// send now, to interrupt a reply, or to carry on after a pause. Esc or End
// stops. It uses dictation (a speech recognition server, or the browser's if
// an admin allowed it) and the bots' voices (or shows the reply when a bot
// has none).

import { $, h, state, toast } from "./app.js";
import {
  audioURL, canSpeak, cancelRecording, dictationEngine, finishRecording, playAudio, startRecording, stopAudio
} from "./media.js";

const REPLY_WAIT = 120000; // give up waiting for a reply after 2 minutes
const MISSES = 3;           // that many turns with nothing heard: pause

export const voiceActive = (convId) => !!state.voice && (!convId || state.voice.conv === convId);

// voiceAvailable: there's dictation, and a bot to talk to here.
export function voiceAvailable(c) {
  return !!c && !!dictationEngine() && (c.participants || []).some((p) => p.kind === "bot") && !c.archived_at;
}

export function updateVoiceButton(c) {
  const b = $("#btn-voice");
  if (b) b.hidden = !voiceAvailable(c);
}

export function startVoice() {
  const c = state.current;
  if (!voiceAvailable(c) || state.voice) return;
  if (state.rec) cancelRecording();
  stopAudio(true);
  const v = state.voice = { conv: c.id, phase: "", timer: null, misses: 0, panel: null };
  const orb = h("button", { type: "button", class: "voice-orb", "aria-label": "Tap to send now, interrupt, or carry on", onclick: () => tap(v) },
    h("span", { class: "voice-orb-core" }));
  const status = h("p", { class: "voice-status", role: "status", "aria-live": "polite" });
  const said = h("p", { class: "voice-said", translate: "no" });
  v.panel = h("div", { class: "voice-panel", role: "region", "aria-label": "Voice mode" },
    orb, h("div", { class: "voice-text" }, status, said),
    h("button", { type: "button", class: "btn voice-end", onclick: endVoice }, "End"));
  v.orb = orb; v.status = status; v.said = said;
  $("#composer-wrap").classList.add("voice-on");
  $("#composer").before(v.panel);
  document.addEventListener("keydown", voiceKeys);
  listen(v);
}

export function endVoice() {
  const v = state.voice;
  if (!v) return;
  state.voice = null;
  clearTimeout(v.timer);
  if (state.rec) cancelRecording();
  stopAudio(true);
  v.panel?.remove();
  $("#composer-wrap").classList.remove("voice-on");
  document.removeEventListener("keydown", voiceKeys);
}

function voiceKeys(e) {
  if (e.key === "Escape" && state.voice && !state.rec) { e.preventDefault(); endVoice(); }
}

function phase(v, p, text, said = null) {
  v.phase = p;
  v.panel.dataset.phase = p;
  v.status.textContent = text;
  if (said !== null) v.said.textContent = said;
}

function listen(v) {
  if (state.voice !== v) return;
  phase(v, "listening", "Listening…", "");
  startRecording({
    voice: true,
    onLevel: (peak) => v.orb.style.setProperty("--level", String(Math.min(1, peak / 48))),
    onLive: (text) => { if (state.voice === v) v.said.textContent = text; },
    onCancel: () => { if (state.voice === v && v.phase === "listening") phase(v, "paused", "Paused. Tap to talk."); },
    onText: (text) => heard(v, text),
  }).then(() => {
    if (state.voice === v && !state.rec && v.phase === "listening") phase(v, "paused", "Paused. Tap to talk."); // couldn't start
  });
}

function heard(v, text) {
  if (state.voice !== v) return;
  v.orb.style.setProperty("--level", "0");
  if (!text) {
    if (++v.misses >= MISSES) { phase(v, "paused", "Paused. Tap to talk."); return; }
    listen(v);
    return;
  }
  v.misses = 0;
  phase(v, "thinking", "Thinking…", text);
  const input = $("#input");
  input.value = text;
  input.dispatchEvent(new Event("input"));
  $("#composer").requestSubmit();
  v.timer = setTimeout(() => { if (state.voice === v && v.phase === "thinking") { toast("No reply yet. Listening again."); listen(v); } }, REPLY_WAIT);
}

// voiceOnMessage: a new message in the open chat (app.js). The first bot
// reply to what you said is read aloud, then it listens again.
export function voiceOnMessage(m) {
  const v = state.voice;
  if (!v || m.conversation_id !== v.conv || v.phase !== "thinking" || m.author_kind !== "bot" || m.kind !== "message") return;
  clearTimeout(v.timer);
  const text = (m.content || "").trim();
  phase(v, "speaking", "Speaking… tap to interrupt", text.length > 280 ? text.slice(0, 277) + "…" : text);
  const next = () => { if (state.voice === v && v.phase === "speaking") listen(v); };
  if (!canSpeak(m)) { setTimeout(next, Math.min(6000, 800 + text.length * 25)); return; } // no voice: time to read it
  stopAudio(true);
  playAudio(m.id, audioURL(m), null, { onEnd: next, onError: (msg) => { toast(msg, true); next(); } });
}

function tap(v) {
  if (state.voice !== v) return;
  if (v.phase === "listening" && state.rec && !state.rec.busy) finishRecording(); // send now
  else if (v.phase === "speaking") { stopAudio(true); listen(v); }                 // interrupt
  else if (v.phase === "paused") { v.misses = 0; listen(v); }
}
