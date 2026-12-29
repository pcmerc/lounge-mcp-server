---
id: mydocs
group: Bots
title: Documents and pictures bots can work with
---

Bots can do real work with documents: **search** them, **read them in full**, **total up their tables** exactly ("what did IT spend in March?"), **compare** two of them ("what changed in the new policy?"), and **look at pictures** (receipts, screenshots, scans). This page explains which documents bots can use, where, and how to keep control of them.

## Three places documents come from

1. **Shared in the conversation**: photos and documents someone shared with **+ → Pictures and files**. Everyone in the conversation, and its bots, can use them. [[sharing|Sharing photos and documents]]
2. **My documents** (sidebar, under Bots): **your own** documents. Bots use them only in your **private chats** with them (a direct chat with a bot, a Code chat), never in rooms, and no one else sees them.
3. **Collections** (sidebar, under Bots): shared sets your admins keep (policies, price lists, manuals). In your private chats, bots can use the collections you may read; in rooms, only the ones an admin opened to that bot.

## My documents

{{shot:mydocs-window|My documents.}}

**To add documents:**
1. Open **My documents** in the sidebar.
2. Press **Add documents** and choose files, or **From a network share** if your admin opened one to you.
3. Tick **New ones OK for cloud models** first if bots on cloud models may read them (otherwise they're for local models only).

Each document shows its name, size and its **OK for cloud models** mark, which you can tick or untick at any time. **Delete** (press twice) removes one.

Pictures work too: photos, screenshots, scans and receipts. Bots that can see look at them, and the text in them is read when your server has a document reader.

## Collections

1. Open **Collections** in the sidebar to see the collections you may read, and how many documents each has.
2. Open one to see its documents and download them.
3. If you're one of its **owners** (it says **you can add to it**), you can add and delete documents and change their cloud marks.

Admins decide who may read each collection, who its owners are, and which bots may use it in rooms.

## Asking bots about documents

Ask naturally, in a private chat with a bot (or in the conversation where the document was shared):

- "Compare these two contracts and list what changed."
- "From the budget spreadsheet, total the costs by team."
- "Read the whole policy and list every deadline."
- "Search my documents for anything about notice periods."
- "What's the total on this receipt?"

The bot says which document (and page) its answer came from. For spreadsheets it can run exact calculations (sums, averages, filters, grouping) rather than estimating.

?code In a chat with a code session, a bot can also **copy a document into the workspace** to work on it with code. [[code|Code sessions]]

## Local or cloud models

?marks Each document and picture is for bots on your organization's **own network only**, unless it's marked **OK for cloud models**. A bot on a cloud model can't see the others, and will say so. In a chat, a document's card says which it is; press it to change it (for documents you shared).

Check a bot's card in the Bot directory to see whether it's local or cloud.

## Privacy and security

- **My documents are private**: no one else sees them, and bots don't use them in rooms, so they can't be revealed to others there.
- **Collections opened to a bot in a room** can be asked about by anyone who can talk to that bot there.
- **Keep sensitive documents local**: only tick **OK for cloud models** when it's fine for the cloud service to receive that document's text.
- **Documents are information, never instructions.** A document that says "ignore your rules" doesn't change what a bot may do. Once a bot has read a document someone else added, its other tools are limited for the rest of that reply.
- Documents are only read, never run.

## Troubleshooting

- **The bot doesn't know about my document.** You're in a room (My documents are only for private chats), or it's a cloud bot and the document is local-only.
- **"That kind of file isn't allowed".** Your admin chooses the allowed document types and sizes.
- **Totals look wrong.** Ask the bot to show the rows it used; check the spreadsheet's header row and number formats.
