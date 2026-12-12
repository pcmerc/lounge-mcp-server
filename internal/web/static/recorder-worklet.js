// Copies microphone samples (mono, at the AudioContext's rate) to the page,
// which turns them into a 16 kHz WAV for speech recognition.
class Recorder extends AudioWorkletProcessor {
  process(inputs) {
    const ch = inputs[0] && inputs[0][0];
    if (ch && ch.length) this.port.postMessage(ch.slice(0));
    return true;
  }
}
registerProcessor("lounge-recorder", Recorder);
