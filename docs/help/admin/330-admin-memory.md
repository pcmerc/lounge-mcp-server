---
id: admin-memory
group: Conversations
title: People's memory
---

Each person can keep a **memory**: notes for bots about themselves and their projects (**Your profile → Memory**), used in all their private chats with bots.

## How it's protected

- **Only private chats**: conversations where that person is the only human (direct chats with bots, Code chats). Never rooms or group chats, never encrypted chats, so bots don't repeat it in front of others.
- **Cloud**: by default only bots on your network get it. A person can allow cloud bots; a bot that may fall back to a cloud model counts as one.
- **Bots suggest, people decide**: a bot that uses tools can suggest a note (`suggest_memory`, at most three a reply). Nothing is kept until the person approves it. Bots can't read anyone else's memory, or change or delete notes. Like other tools, it's off for the rest of a reply once the bot has read outside content.
- **Stored sealed** with the server's key, in the database and in backups. It's in each person's data download, and deleted with their account.
- **Admins can't see anyone's memory** in the Lounge.

## Settings

- **Settings → Memory** switches it off for everyone: bots don't get it and nothing is suggested; people can still see, download and delete theirs.
- **Data controls → Keep people's memory for** deletes notes nobody changed for that long (off by default). Suggestions nobody approved go after 30 days.

## Privacy and security

People sometimes put sensitive details in memory. Remind them it's for preferences and context, not secrets, and that cloud bots only get it if they allow it.
