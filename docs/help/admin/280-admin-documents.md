---
id: admin-documents
group: Media and documents
title: Document types and collections
---

Bots can **search** documents, **read them in full**, work with their **tables as data** and **compare** them (the tools `doc_list`, `doc_search`, `doc_read`, `doc_table`, `doc_compare`, `image_view`, and in Code chats `doc_to_workspace`). They use what's shared in the conversation, each person's **My documents** (only in that person's private chats), and **collections**. This page covers which documents may come in, and collections.

## Document types (Admin → Document types)

Which kinds of document may come in **anywhere** (chats, bots' libraries, My documents, collections, the document lab, network share imports), and how big each may be.

1. Open **Admin → Document types**.
2. For each kind (PDF, Word, spreadsheets, CSV, slides, email, web pages, e-books, text, old formats, scans, photos, scanner formats, HEIC), tick whether it's allowed and set **Largest file (MB)** (up to 20).
3. Save.

- Old Office files and pictures of pages need a **document reader** (marked *needs a document reader*).
- **Pictures**: JPG, PNG, GIF and WebP; TIFF and BMP (converted); **HEIC** (iPhone) only when the server has a converter (`heif-convert` or ImageMagick; Docker: build with `--build-arg LOUNGE_HEIC=1`) **and** you turn it on here. It's off by default: HEIC decoders are large C programs reading untrusted files.
- Documents are only read, never run.

**Other files**, at the end of the list, are for files shared in conversations for people to download, not for bots to read: **Compressed files** (on), **Programs and installers** (off: a program runs with the rights of whoever opens it; allow it only if people need to pass them around here) and **Any other file** (on). They don't apply to bots' libraries, My documents or collections. [[admin-docs|Shared documents, pictures and link previews]]

## Collections (Admin → Collections)

Shared sets of documents (policies, price lists, manuals) for bots to search, read, total up and compare.

{{shot:admin-collections|Editing a collection.}}

1. Press **New collection**. Give it a **Name** and **Description**.
2. **Owners**: people who add and remove its documents and mark them **OK for cloud models**. Name the people who keep it up to date.
3. **Who may read it**: **Everyone signed in**, chosen **People**, or **Groups**. In their private chats, bots may use the collections a person may read.
4. **Bots that may use it anywhere**: also in rooms. **Everyone who can talk to such a bot there can ask it about these documents**, so choose bots whose audience may see them.
5. Save, then add documents (you, or the owners, in **Collections** in the sidebar).

**Delete** (click again) deletes the collection and all its documents.

## Cloud models

- Every document is **for models on your own network only**, unless whoever added it ticks **OK for cloud models**.
- Bots on cloud models (or with a cloud backup model) **don't see the rest**, in their prompt or through the tools, and say so.
- **Settings → Documents may be marked for cloud models** off: no document goes to a cloud model at all. A bot's own reference library is its owner's choice and isn't affected.
- **Pictures** follow the same rules (the picture, its text and its description).

## Privacy and security

- **My documents** are used only in their owner's private chats, never in rooms.
- **The prompt-injection fence** applies: after a bot reads a document someone else added, its other tools are limited for that reply.
- Collections opened to bots in rooms are the main way documents reach many people: review those bots' audiences.
