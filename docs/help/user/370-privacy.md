---
id: privacy
group: You
title: Privacy and your data
---

What the Lounge keeps, who can see it, where it goes, and how to get a copy or have it removed.

## Who sees what

- **People in a conversation** see what's said in it. Anyone who joins a room later can scroll back through its history.
- **Public rooms** can be read by anyone on this Lounge, even before joining.
- **Bots** read the conversations they're in: recent messages (and a summary of earlier ones), shared documents and pictures, and the profiles of the people there. A bot marked **cloud** sends what it reads to an outside service.
- **Admins** run the server, so what's stored on it is in their care: accounts, conversations and backups. **They can't read encrypted chats** or your **Spending**.
- **Encrypted direct chats** are readable only in your and the other person's browsers. [[encryption|Encrypted chats]]
- **Being online and what you've read** shows to the people in your conversations, unless you turn it off. [[seen|Seen and online]]

## Where your words go

- **Local bots** run on your organization's own network: your words stay there.
- **Cloud bots** send what they read to the service that runs their model. Shared files and your documents stay local unless marked **OK for cloud models**; your memory stays local unless you allow cloud bots.
?web - **Web search** sends search words (written by the bot from your question) to the search service.
?semantic - **Search by meaning**: to find messages by what they mean, the server has an AI model turn their text into numbers. Encrypted messages are never sent to it.
?previews - **Link previews**: the server visits linked pages, not your browser.
?translation - **Translation** uses a model your admin chose; if it's a cloud service, you're told before anything is sent.
?voice - **Dictation** recordings go to your server's speech recognition and aren't stored. If your browser does the recognition instead, it goes to Google or Apple, and you're asked first.

## Your privacy settings

**Your profile → Privacy**: **Show when I'm online and what I've read**. Untick it to stop sharing (and stop seeing others').

## Downloading your data

1. Open **Your profile → Your data**.
2. Press **Download my data**. It asks for your password first.
3. You get a `.zip` with everything the Lounge keeps about you: your profile, every conversation you're in (as data and as a readable transcript, with its pictures and documents), your saved messages, memory, bots and scheduled posts.

Encrypted messages are in it only as scrambled text. Keep the file safe: it's a copy of all your conversations.

## Deleting

- **Messages**: delete your own with the bin; it also deletes their pictures and documents. Bots' summaries that covered them are dropped.
- **Auto-delete**: have a conversation's messages deleted after a set time. [[rooms|Rooms and direct chats]]
- **Your server may delete old messages** everywhere after a set time (a retention rule).
- **Your account**: ask an admin to remove it. Deleting an account removes your profile, memory and private documents.

## Good habits

- Don't share passwords, keys, card numbers or health details in chats, even with bots.
- Use **local** bots and **Local models only** for confidential documents.
- Use an **encrypted** direct chat for things only the other person should see.
- Sign out on shared computers, and check **Where you're signed in** now and then.

## Troubleshooting

- **Download my data asks for my password, but I use single sign-on.** Use **Use single sign-on** to confirm it's you.
- **I deleted a message but someone still has it.** Deleting removes it from the Lounge, not from copies people made (exports, screenshots, downloads).
