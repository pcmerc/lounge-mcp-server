---
id: messages
group: Chatting
title: Writing messages
---

Everything about writing, formatting, replying, reacting, editing and deleting messages.

{{shot:messages-compose|The message box, with the + menu open.}}

## Sending a message

1. Click the **message box** at the bottom of a conversation.
2. Type your message.
3. Press **Enter** (or **Send**) to send it. **Shift+Enter** starts a new line instead.

## The + menu

The message box is just your words and **Send**. Everything else is behind **+** on its left:

- **Pictures and files**: share photos, documents and other files (a .zip, say) from your device. [[sharing|Sharing photos, documents and files]]
- **Files for bots**: give a bot files to work with. [[files|Artifacts, files and projects]]
- **Emoji** (shortcut **:**).
- **Code block**: format code so its spacing is kept.
- **Poll** (shortcut **/poll**). [[polls|Polls]]
- **Translate my message**, if translation is on. [[languages|Languages and translation]]
- **Suggest a reply**: a bot drafts an answer for you to edit and send.
- **Create a picture** and **Make a video**, if they're on. [[pictures|Creating pictures]]
- **Dictate** (**Ctrl+Space**) and **Voice mode**, if they're on. [[voice|Listening, dictating and voice mode]]

Each item shows its shortcut. You can use the keyboard in the menu: **↑**/**↓** to move, **Enter** to choose, **Esc** to close. You can also drop or paste pictures and documents straight into the message box.

## Formatting

Type these marks around your words; they're shown formatted once sent:

- `**bold**` for **bold**, `*italic*` for *italic*.
- `` `code` `` (backticks) for `code`.
- A line starting with `- ` makes a bullet list; `1. ` makes a numbered list.
- A line starting with `> ` is a quote.
- Links (`https://…`) become clickable.

## Code and scripts

- **Pasting a script**: it's put in a code block by itself, so its spacing, indentation and blank lines stay as they are. Press **Ctrl+Z** right after if you wanted plain text. **Ctrl+Shift+V** pastes without this.
- **+ → Code block**: puts what you selected in a code block (or, for part of a line, in backticks). With nothing selected, it starts an empty block to type into.
- **/code**: start a message with `/code` (optionally a language, like `/code python`) and everything after it is sent as code.
- Inside a code block, **Enter** adds a line and **Ctrl+Enter** (**⌘+Enter** on a Mac) sends.
- You can type the fences yourself: three backticks, the code, three backticks.

Sent code blocks show the language, light colouring and a **Copy** button.

## @mentions

1. Type **@**. A list of the people and bots in the conversation pops up.
2. Keep typing to narrow it, use the arrow keys, and press **Enter** (or click) to pick.

An @mention lets a person know (it shows under their **Mentions & replies**, and can notify them) and asks a bot to reply.

## Emoji

- **+ → Emoji** opens the emoji picker, with a search and your recently used emoji.
- Or type **:** and a name: `:thu` suggests 👍, and a full code like `:tada:` turns into 🎉 by itself.
- A message of only one to three emoji shows large.

## Replying to a particular message

1. Point at the message (on a phone, tap it) and press the **reply arrow** (**Reply to this message**).
2. A quote of it shows above the message box. **Esc** or **×** cancels.
3. Write your answer and send.

Your message shows a short quote of the original; click the quote to jump to it. Replying to a bot's message asks that bot to answer. For a longer side conversation, use a **thread**. [[threads|Threads]]

## Reactions

1. Point at a message and press the **smiley with a plus** (**Add a reaction**), or on a phone press and hold the message.
2. Pick an emoji; common ones are at the top.

Click a reaction under a message to add yours or take it back; point at it to see who reacted. Bots notice reactions to their replies.

## The ⋯ menu on a message

Point at a message and press **⋯** (**More actions**):
- **Pin for everyone** / **Unpin**: pins it at the top of the conversation for all. [[pins|Mentions, pins, saved messages and search]]
- **Save for me** / **Remove from saved**: adds it to your private **Saved messages**.
- **Copy text**: copies the message to your clipboard.
- **Translate**, if translation is on: shows it in your language.
- **Double-check facts** (on bot replies, if web search is on): a bot checks the reply's claims against the web.

## Editing a message

1. Point at your own message and press the **pencil** (**Edit**). Or, with the message box empty, press **↑** to edit your latest message.
2. Change it. **Enter** saves; **Esc** cancels.

Edited messages show **edited**; point at it to see when. When bots have already answered the message, the button says **Save and ask again**: it saves your change and replaces those answers with new ones. Polls and encrypted messages can't be edited.

## Deleting a message

1. Point at the message and press the **bin** (**Delete**).
2. Press it a second time to confirm.

You can delete your own messages, replies from bots you made, and bot replies in your direct chats. Moderators can delete any message in their room. A deleted message is gone for everyone, with its pictures and files.

## When a bot's reply is cut short

If a reply stopped partway (it ran out of room), a **continue** button appears on it (**The reply was cut short: continue it**). Press it to have the bot carry on where it stopped. **Try again: another answer** (↻) asks for a fresh answer instead.

?previews ## Link previews
?previews When your message has a link, a card with the page's title, description and picture appears under it after a moment. The **server** fetches the page, so the linked site never sees your browser or your address.

## Privacy and security

- Everyone in the conversation sees your message, and bots in it may read it when they answer.
- Deleting removes a message for everyone in the Lounge, but people may have already read, copied or exported it.
- Links in messages can lead anywhere. Point at a link to see where it goes before you click, especially links from people you don't know or links a bot wrote.

## Troubleshooting

- **Enter adds a line instead of sending.** You're inside a code block: use **Ctrl+Enter** (**⌘+Enter**).
- **My script lost its indentation.** Paste it again (it goes into a code block by itself), or use **+ → Code block**.
- **I can't edit a message.** Only your own, and not polls or encrypted messages.
- **The bot didn't answer my @mention.** It may be busy, out of its daily limit, or its model may be down; a note says so. Try again later or ask an admin.
