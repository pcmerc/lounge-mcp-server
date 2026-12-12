---
id: admin-speech
group: Media and documents
title: Speech recognition
---

**Admin → Speech recognition** adds the servers that turn people's dictation into text, for the microphone in the message box and voice mode. **Recordings and transcripts aren't stored.**

## Supported servers

- **OpenAI-compatible**: Speaches (faster-whisper), LocalAI (Whisper, Distil-Whisper, Moonshine, Parakeet, Qwen3-ASR), vLLM serving Qwen3-ASR, or a hosted API like OpenAI or Groq.
- **whisper.cpp server**: great on Apple Silicon.
- **NVIDIA NIM**: Parakeet and Canary (port 9000). Languages are sent as `en-US`, `de-DE` and so on.
- **Vosk server**: small machines without a GPU (WebSocket, port 2700). It uses the language of the model it loaded.

## Adding a server

1. Press **Add server** and choose the type.
2. Enter the **address**, the **model** name (e.g. `Systran/faster-whisper-large-v3`), a **default language** if you like, and an **API key** only if the server needs one.
3. Press **Check connection**. It transcribes a short test clip and says whether it's fast enough for comfortable dictation.
4. Save. Then turn on **Settings → Dictation**.

People pick their dictation language in their profile. The microphone only works over HTTPS (or on the machine itself).

## Live words and voice mode

- While someone dictates, the Lounge sends the recording so far to the server every couple of seconds, so words appear as they're said (only for the first minute; a busy server is skipped, never queued). These looks have their own hourly limit, apart from finished recordings.
- **Voice mode** uses dictation and the bots' voices for a hands-free conversation.

## The browser's own recognition

**Settings → Dictation by the browser** (off by default): with no server here, the microphone uses the browser's speech recognition. **Chrome and Edge send the audio to Google, Safari to Apple**; people are told once before it starts. Firefox has none. Leave it off if that isn't acceptable.

## Privacy and security

- Recordings go to the server you choose: a **local** server keeps voices on your network. A hosted API sends every recording to that company.
- API keys are encrypted and never shown again.

## Troubleshooting

- **Check connection fails.** Wrong address or model name; for OpenAI-compatible servers use the address without `/v1`.
- **Dictation is slow.** Use a smaller or distilled model, or a GPU.
- **Wrong language.** Set a default language, and ask people to set theirs.
