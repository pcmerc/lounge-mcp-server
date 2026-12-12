---
id: admin-providers
group: Bots and models
title: Model providers
---

**Admin → Model providers** connects bots to models: **hosted services** (Anthropic, OpenAI, OpenRouter, Groq, Mistral…) or **servers on your network** (Ollama, text-generation-webui, LM Studio, vLLM, llama.cpp, optillm). Each provider's **name** is the *Backend* bots choose. This is also where you set spending limits, see token use, fix Ollama models, and turn on search by meaning.

{{shot:admin-providers|Admin → Model providers.}}

## Adding a provider

1. Press **Add provider**.
2. Pick the service from the list (the address and name fill in), or **Another Ollama server** / an OpenAI-compatible server and enter its address (e.g. `http://192.168.1.20:11434`).
3. Paste the **API key**, if it needs one.
4. Tick **Runs outside your network** for hosted services (it's ticked for known cloud services). Their bots' messages get a **cloud** tag, so people know where conversations go; documents, memory and photos are kept from them unless allowed.
5. Choose a **Default model**: the list fills from the server; **↻** asks again; **Other…** lets you type a name.
6. Press **Check connection**.
7. Save. It asks for your password again.

## Limits and costs

- **Daily / monthly tokens**: when one runs out, its bots say so instead of replying. Use them on every paid service.
- **Prices** (per million input and output tokens) give an estimated cost on the screen.
- **Time limit**: how long one request may take (5 minutes unless changed). Raise it for slow local models; lower it to fail fast and fall back.
- **Requests at once**: how many run together. Extra requests wait in line, and people see "waiting for the model". For Ollama, match its `OLLAMA_NUM_PARALLEL`.
- When a service answers "too many requests" or "overloaded", requests are retried by themselves a few times.

## Token counts

- The screen shows usage **today** and **this month**, by provider, bot and person.
- **Clear token counts** (in a provider), **Clear** (a row) or **Clear all token counts** resets them; clearing a provider also restarts its limits.
- Counts for deleted bots and people are removed.

## Checking and fixing Ollama models

- **Check NAME's models** asks Ollama about each model.
- A model pulled straight from Hugging Face (`hf.co/…`) sometimes has **no chat template** (Ollama shows `TEMPLATE {{ .Prompt }}`): it sees the conversation as one run of text and answers by writing both sides of it, with markers like `<|im_end|>` in its replies.
- **Fix…** makes a chat version in Ollama from the same weights (nothing is downloaded or copied) with a template and stop words, and can switch the bots that use the old one. Most Hugging Face fine-tunes use **ChatML**; Mistral-style models use **[INST]**.
- When a model writes past the end of its reply, the Lounge cuts the rest off, and this screen (and the Dashboard) warns, naming the model, until it's fixed.
- **Context length** (Ollama): how much text the model reads at once. It also tells the Lounge when to summarize long conversations. [[admin-summaries|Summaries]]

## Search by meaning

At the bottom of the screen:
1. Pick an **embedding model** on an Ollama or OpenAI-compatible provider. On Ollama: `ollama pull nomic-embed-text`, then enter `nomic-embed-text`.
2. Press **Check**.

Message search, bots' recall, and the passages bots read from long documents then match what text **means**, not only its words; exact words still count. New messages and documents are indexed as they arrive, older ones when first searched. The numbers are kept as records (backed up with the rest), deleted with what they came from, and all of them when the model changes. **Turn off** goes back to words only.

**The text goes to that provider**: pick a local one. Encrypted messages are never sent.

## Backup models

In a bot's editor, **Backup models** lists up to three other backends tried in order when its own fails (down, too slow, over its limit). The reply is marked **backup model**, and the server log notes the switch.

- A local bot falls back **only to local servers**, unless **Settings → Local bots may fall back to cloud models** is on (off by default). That's checked again at every reply, so turning it off takes effect at once.
- A bot that already runs on a cloud service may list other cloud services.

## Privacy and security

- **Keys** stay on the server, encrypted, and are never shown again. Leave the field empty when editing to keep the saved one.
- Give each provider **its own key, with a spending limit set at the provider too**. Revoke it there if it leaks.
- **Mark every hosted service as running outside your network.** That mark is what keeps private documents, memory and photos away from it.
- Local servers like Ollama usually have **no password**: keep them on a private network or behind a firewall, reachable only by the Lounge.
- Read hosted services' data-use terms: some keep or train on what's sent unless you opt out.

## Troubleshooting

- **Check connection fails.** Wrong address or key; or the Lounge can't reach it (firewall, **Outbound proxy**). Docker: use the host's address, not `localhost`.
- **Bots reply with `<|im_end|>` or write both sides.** Use **Check NAME's models** and **Fix…**.
- **"Waiting for the model" a lot.** Raise **Requests at once** (and the server's own parallel setting), or add another server as a backup.
- **Replies cut off for long documents.** Raise the model's **Context length** (Ollama), if the machine has the memory.
