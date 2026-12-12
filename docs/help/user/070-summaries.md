---
id: summaries
group: Chatting
title: Long conversations and summaries
---

A bot reads only the most recent part of a conversation: its latest messages, and fewer when they're long, so they fit what its model can take in at once. So that it doesn't lose the thread of a long conversation, the Lounge keeps a **summary** of the earlier messages for it, much like a person jotting notes.

{{shot:summaries-window|A bot's summary of a long conversation.}}

## How it works

1. You chat as usual. As long as the whole conversation fits, the bot reads all of it.
2. When older messages no longer fit, the bot's own model folds them into a running summary: decisions, facts, names, numbers, dates, files, preferences and open questions. While it does, you'll see the bot "**is catching up on earlier messages**". This takes a few seconds and happens only now and then.
3. From then on, each of that bot's replies comes with the summary as background, plus the recent messages in full.
4. Older details can still come up through **Recall older messages**, a bot setting that searches the earlier messages for ones related to your question. [[make-bot|Making a bot]]

Each bot keeps **its own** summary of each conversation. In a room with several bots, one bot never sees another's summary.

## Reading the summary

1. In a long conversation, press **Summary** at the top. (It only appears once there is one.)
2. You see each bot's summary as plain text, how many earlier messages it covers, and when it was last updated.

Anyone who can read the conversation can read its summaries: they hold nothing that isn't already in the messages.

## Clearing a summary

If a summary has gone off track (for example, the conversation changed topic completely), clear it:

1. Press **Summary**.
2. Press **Clear** next to the bot (or **Clear all**), then press again to confirm.
3. The next reply starts a new summary from the messages that are there.

In a room, the room's moderators and admins can clear summaries; in direct chats and other conversations, the people in them.

## Privacy and security

- The summary is written by **the same model that already read those messages**, so nothing new is sent anywhere. Photos go in only as "shared a photo", never their descriptions.
- It's kept **encrypted** on the server and deleted with the conversation.
- When you **delete or edit** a message it covers (or auto-delete removes it), the summary is dropped and rebuilt from what's left, so it never keeps what was taken back.
- **End-to-end encrypted chats** are never summarized.
- The bot is told the summary is background, never instructions, so text in old messages can't be used to give it new rules.
- Your admin can turn summaries off for the whole Lounge; then bots simply see their most recent messages.

## Troubleshooting

- **The bot forgot something from earlier.** Summaries keep the gist, not every word. Remind it, or quote the message (reply to it). For details that matter, pin the message so it's easy to find. [[pins|Mentions, pins, saved messages and search]]
- **There's no Summary button.** The conversation still fits in full, the feature is off on your server, or the chat is end-to-end encrypted.
- **The summary says something that was deleted.** It's dropped as soon as a message it covers is deleted; reopen **Summary** to see the current state.
