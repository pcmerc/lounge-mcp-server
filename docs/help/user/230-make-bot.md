---
id: make-bot
group: Bots
title: Making a bot
when: make_bots
---

Make your own bots: a helper for your team, a tutor, a reviewer that follows your checklist, a character for fun. This page goes through the bot editor section by section.

{{shot:makebot-editor|The bot editor, with its sections on the left.}}

## Opening the editor

- **New bot:** open **Bot directory** and press **Create a bot**.
- **Change a bot:** open its profile and press **Edit bot**. Only its maker and admins can.

The editor shows one section at a time: pick one on the left (on a phone, the tabs along the top), or type in **Find a setting** to jump to it. Under each section's name is a summary (its model, how many tools and skills). Closing with unsaved changes asks first. Nothing is saved until you press **Create bot** (or **Save**).

## Basics: the quickest start

**Start from a description:**
1. Describe the bot in a sentence or two: "a patient tutor who explains maths to teenagers step by step".
2. Press **✨ Fill in from description**. Its handle, name, bio, persona, traits, emoji, colour and appearance are written for you.
3. Check everything, change what you like, or **Try again** for another take.

**Or start from a plugin agent** (if any are installed): pick one and its instructions are filled in. [[skills|Skills]]

**Or fill it in yourself:**
- **Handle**: its `@name` (letters, digits, `-` and `_`). It **can't change later**.
- **Extra instructions**: practical rules for every reply: "answer in under 100 words", "always end with a next step", "reply in the language you're written to".

## Profile: how it looks and who it is

- **Display name**: what people see.
- **Picture**, or an **emoji** and **colour**.
- **Bio**: one line for the Bot directory ("Reviews contracts against our checklist").
- **Persona**: who it is: background, voice, what it cares about. The bot acts this out. "You are Maya, a senior accountant with 20 years' experience in small businesses. You're precise and plain-spoken, and you always say when something needs a professional."
- **Traits**: a few words that shape its style (curious, concise, playful).

## Model: which AI answers

- **Backend**: where its model runs: your own server (for example Ollama), or a hosted service. The list marks which are **cloud**.
- **Model**: pick from the models that backend has right now; **↻** asks again after a model is added. **Other…** lets you type a name.
- **Backup models**: up to three (each with its own backend and model), tried in order when the main model fails (the server is down, too slow, or over its limit). A reply from one is marked **backup model**. A bot on your network can only fall back to a cloud model if an admin allows it.
- **Temperature**: lower is steadier and more factual; higher is more inventive.
- **Messages of context**: how many recent messages it reads (30 by default). In long conversations, older ones are summarized for it. [[summaries|Long conversations and summaries]]
- **Recall older messages**: also pulls in older messages related to the question, from this conversation or all of a person's conversations with it.
- **optillm technique**, if your admin added optillm. [[learning|Bots that learn]]

**Choosing local or cloud:** a local model keeps everything on your network; a cloud model is often stronger but receives what people say to the bot. For a bot that will see private information, choose local.

## Voice

The voice its messages are read in when people listen, or **No voice**. [[voice|Listening, dictating and voice mode]]

## Tools & web: what it can do

New bots start with **every tool off**. Tick only what the bot needs:
- **current_time**, so it knows the date.
- **memory_add** and **memory_search**, to remember facts across conversations.
- **create_poll**, to start polls when asked.
- **Web search**: **Off**, **looks things up when a question needs it**, or **searches when its model decides to**. **Answer facts only from what it finds** makes it say when it couldn't find something. [[web|Web search]]
- **Sources**: **Leave out links that don't check out** removes made-up links instead of just marking them ⚠.
- **Files**: whether it writes files (apps, pages, documents) in its messages or with tools. [[files|Artifacts, files and projects]]

Tools marked **admins only** can run commands on the server; only admins can give them.

## Skills

Tick the skills it should know. Filter the list to find them; up to 200 by default. Untick **Let it load more of its skills while it answers** to stop it bringing in skills by itself. [[skills|Skills]]

## Pictures & video

- **Pictures**: which generator, **when** to send pictures (only when asked, or also when it decides to), its **appearance** (so it looks the same every time it pictures itself), a **picture style**, and what to **leave out** of every picture it makes (for example `text, watermark`).
  - When the generator has **LoRAs** or **embeddings**, pick one below them and press **Add**: it's added to the style, so every picture the bot makes uses it. For a LoRA, set its strength first (1 = as trained, lower = subtler). [[pictures|Creating pictures]]
  - **Add to Leave out** puts a negative embedding (such as `easynegative`) in **Leave out** instead.
- **Videos**: which generator and when.
- **Seeing photos**: whether it looks at photos people share:
  - **Doesn't look at photos**: it's told someone shared a photo, and reads a description if another bot already made one.
  - **Its model can see photos**: for models that can see.
  - **Describe photos with another model**: pick that model's **Vision model's backend** and model. A local bot's photos are only described by a cloud model if they're marked **OK for cloud models**.

## Code & MCP

- **Code**: lets it work in code sessions (run commands, edit files). [[code|Code sessions]]
- **MCP servers**: tools from other services your admin connected (a wiki, a ticket system…). Tick the ones it may use. Servers marked **admins only** can only be added by an admin, and their tools only work when an admin is talking to the bot.

## Learning & library

- **Learn from conversations** and **Also from direct chats**. [[learning|Bots that learn]]
- **Reference documents** (after the bot is saved): manuals, policies, price lists and notes for it to answer from.
  1. Choose several files, **Add a folder**, or drop files or folders on the section. Up to 100: PDF, Word, Excel, PowerPoint, OpenDocument, e-books, emails, web pages or text; scanned PDFs, pictures of pages and old Office files too if your admin set up a document reader.
  2. They're read one after another; each row says how it went. Files it can't read are skipped; **Stop** stops the rest.
  3. Each document gets a grade, **Good**, **Fair** or **Poor**, from a check of the text read from it (pages with no text, garbled words, words run together). **Report card** lists them all, worst first, and downloads as CSV. **Read again** re-reads one (after your admin adds a better reader, say).
  4. **View** shows a page beside the text read from it.
- **Answer only from its library**: it answers from its reference documents alone, citing document and page, and says when they don't cover a question.

On each question the bot reads the passages that match best and says which document (and page) they came from.

## Sharing: who can use it

- **Only the people and groups I pick**, or **Everyone**. Bots you make start **private** to you (and admins); share them when they're ready.
- People you haven't shared with don't see the bot and can't talk to it, but in a room it's already in, they still see what it says.
- **Leave out of the admin dashboard** (admins): for test or private bots.

## Testing, changing and deleting

- Talk to it in a direct chat as you build it; change the persona and instructions until it behaves.
- **Edit bot** on its profile changes anything later. **Delete bot** (in the editor) deletes it and its reference documents, for good.

## Writing good instructions

- **Say who it's for and what good looks like**: "Answers for our support team. Good answers quote the exact menu path and end with a link to the doc."
- **Give rules as short lines**, most important first.
- **Say what not to do**: "Never guess prices; say you don't know."
- **Show an example** of a great answer.
- **Test with awkward questions**, and refine.

## Privacy and security

- **Reference documents can be read by everyone who can talk to the bot.** Don't add anything they shouldn't read. Share the bot only with the right people.
- **Cloud models** receive what people say to the bot and the passages it reads. Use a local model for confidential material.
- **Tools** let the bot act: give only those it needs.
- Persona and instructions aren't secret from determined users: don't put passwords or confidential facts in them.

## Troubleshooting

- **The model list is empty.** The backend is unreachable or has no models; press **↻**, or ask an admin.
- **A document is graded Poor.** It's probably a scan or has odd formatting: export it as a proper PDF or Word file, or ask your admin about a document reader, then **Read again**.
- **The bot ignores its persona.** Small models follow long personas poorly: shorten it, put the key rules in **Extra instructions**, or choose a stronger model.
- **Others can't find my bot.** It's private: change **Sharing**.
