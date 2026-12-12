---
id: admin-privacy
group: Privacy and security
title: Privacy
---

What the server keeps, who can see it, and what you should tell the people who use the Lounge.

## What admins can see

Admins can reach everything stored on the server (accounts, conversations, files, backups) **except encrypted chats and people's Spending**. Say so to the people who use the Lounge; the user guide's *Privacy and your data* page explains it to them.

## End-to-end encrypted direct chats

- The server stores only public keys, passphrase-encrypted private keys and ciphertext. **Admins can't read encrypted messages, reset someone's encryption passphrase or recover their messages.**
- Who wrote to whom and when, and reactions, are still visible on the server.
- Pictures and documents in an encrypted chat are encrypted in the browser too; the server keeps them in the media folder (`<conversation>/e2e/`) as bytes it can't read, serves them only to the chat's two people, and deletes them with their message. Uploads never sent are removed after a day.
- Plain messages, unencrypted files, polls and bots are refused in an encrypted chat.
- **Recovery codes**: encrypt a second copy of a person's key. With it they can set a new passphrase themselves; admins still can't, since the server never sees the code. Changing a passphrase or recovery code asks for their account password.
- It needs HTTPS: browsers only offer the cryptography it uses to secure pages.

## Where data goes outside the server

- **Cloud model providers**: what cloud bots read. Documents, photos and memory stay local unless people allow it (and Settings permit it).
- **Web search** services: search words.
- **Push services** (Google, Apple, Mozilla): notifications, with message text only if the person chose it.
- **Browser speech recognition** (if turned on): audio to Google or Apple.
- **Off-site backups**: encrypted with your passphrase before they leave.

## Downloading someone's data

**Users → Download their data** (or Data controls → Exports): a zip of everything the Lounge keeps about a person: profile, the conversations they're in (with pictures and documents), saved messages, bots and schedules. Encrypted messages are only ciphertext. It asks for your password, the link works for 5 minutes and only for you, and it's recorded in **Activity**. People can download their own from their profile.

## Seen and online

People see who in their conversations is online and how far they've read, unless they turn it off (their profile → Privacy); then they don't see others' either. Turning it off deletes where they'd read up to. Muting a conversation stops someone's push and email notifications from it.

## Moderators, removing people and auto-delete

- Room creators choose moderators; moderators can delete any message in the room, remove people and bots, close polls, archive the room and set auto-delete. **Admins can do all of it in any room.**
- Someone removed from a room can't rejoin it themselves (even a public one) until the creator, a moderator or an admin invites them back.
- Auto-delete deletes messages (with their pictures, files, threads, pins, summaries and search vectors) older than the room's setting, checked every hour. **It doesn't touch backups**: messages stay in older backups until those are rotated out. A test copy (`-test-copy`) doesn't auto-delete.

## A privacy notice for your users

Tell people, in your own words:
1. Who runs the Lounge and who the admins are.
2. That admins can access stored conversations, except encrypted chats.
3. Which bots use cloud services, and which services.
4. How long messages and backups are kept.
5. How to download their data and how to ask for deletion.
