---
id: admin-voices
group: Media and documents
title: Voices
---

**Admin → Voices** adds text-to-speech servers, so messages can be read aloud and bots can speak in voice mode. People and bots then pick voices in their profiles.

## Supported servers

- **Silero**: `silero-api-server` (pip; best natively on Apple Silicon) or `silero-tts-api-server` (Docker).
- **VibeVoice realtime**: Microsoft's server (VibeVoice-Realtime-0.5B), port 8765; use the address of its web page. Needs a GPU (CUDA, or Apple Silicon's MPS) to keep up.
- **OpenAI-compatible**: VibeVoice wrappers and anything with `/v1/audio/speech`. They take a model name and an optional API key, which is encrypted and never shown again. Use the address without `/v1`.

## Adding a server

1. Press **Add voice server**.
2. Choose the type and enter the address.
3. Press **Check connection**. It lists the voices and says whether the server is **fast enough** to keep up with reading replies aloud.
4. Tune slow servers with **Time limit** and **Characters per request**.
5. Save.

Then turn on **Settings → Reading aloud**.

## Privacy and security

- The text of messages being read goes to the voice server. Keep it on your own network for private conversations.
- Voice servers usually have no login: keep them reachable only by the Lounge.

## Troubleshooting

- **"Too slow for reading replies aloud".** Use a GPU, fewer steps, or a lighter voice model.
- **No voices listed.** Wrong address or type; for VibeVoice, the voice pack may not be installed.
