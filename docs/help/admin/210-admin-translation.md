---
id: admin-translation
group: Bots and models
title: Translation
---

People can translate messages into their language (one at a time, or as they arrive) and translate their drafts. **Admin → Translation** picks the model that does it.

## Setting it up

1. Open **Admin → Translation**.
2. Choose the **Backend** (any model provider) and **Model** (or **Its default model**). A small local instruct model (7–8B) translates chat well for most languages.
3. Save (asks for your password). People see it after reloading the page.

**Off: no translating** turns it off; **Settings → Translation** switches the whole feature off for everyone.

## How it behaves

- Each message is translated **once per language** and kept with it; deleting the message, or the conversation, deletes its translations.
- **Encrypted chats are never translated**: the server can't read them.
- Each person can translate up to **400** messages or drafts an hour, and a draft up to **8,000** characters.

## Privacy and security

- **A cloud model sees every message people translate.** People are told so next to the setting and on each translation (*by a cloud service*). Prefer a local model.

## The Lounge's own language

Separately, each person picks the language of the Lounge's screens in **Your profile → Language**: English, Español, Français, Deutsch or Português (Brasil). That needs no model: the translations come with the Lounge. English is the default, and anything not translated shows in English. The help pages, this guide included, and messages from the server stay in English.
