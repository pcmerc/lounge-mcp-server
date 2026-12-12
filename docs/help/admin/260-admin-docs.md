---
id: admin-docs
group: Media and documents
title: Shared documents, pictures and link previews
---

How the Lounge handles documents and pictures people share in conversations, what bots may do with them, and link previews.

## Where they're kept

Documents and pictures people share are kept **with their conversation** in the media folder, **deleted with it**, and included in backups. Bots' reference documents are under `library/`; people's own documents under `library/mine/`; collections under `library/coll/`.

## What's allowed

- **Which kinds** of document may be shared, and **how big**, are set under **Admin → Document types**. [[admin-documents|Document types]]
- At most **10 files at a time, 20 MB each**, and per-person upload limits.
- **Settings → Sharing photos** switches sharing pictures and documents on or off.

## How they're read

- Text is read **once, by the server's own code**. Nothing in a document is run; unpacked sizes are capped; downloads are always sent as attachments (a shared web page can't run in the Lounge).
- Installing poppler's `pdftotext` (`apt install poppler-utils`) improves PDF reading; without it a built-in reader is used.
- Scanned PDFs and old Office, RTF and `.msg` files need a **document reader**. Password-protected PDFs can't be read. [[admin-docreaders|Document readers]]

## Pictures

- JPG, PNG, GIF and WebP are kept; **TIFF and BMP** are converted to a normal picture; **hidden details** (location, camera) are removed.
- **HEIC** (iPhone photos) needs a converter on the server: in Docker, build with `LOUNGE_HEIC=1` (installs `libheif-tools`); otherwise `heif-convert` or ImageMagick with HEIC support. It runs with a time limit, in a temporary folder.
- Text in pictures is read when a document reader can (OCR), so bots can search it; a description is made once, by the first bot that looks.

## Local and cloud

- Every shared document and picture is **for models on your network only** unless the person who shared it marks it **OK for cloud models**. Only they (or an admin) can change the mark.
- **Settings → Documents may be marked for cloud models** off means **no** document goes to a cloud model, marked or not.
- Bots on cloud models are told a file is there but can't read it.
- A local bot whose photos are described by a cloud vision model only sends photos marked OK for cloud.

## Link previews

**Settings → Link previews**: the server fetches the first link in people's messages, **public addresses only** (checked on every connection and redirect), and keeps the page's picture with the conversation, so people's browsers never contact the linked site. Not for bots' messages, and never in encrypted chats.

## Privacy and security

- Shared files can contain anything, including text aimed at bots. Bots are told documents are information, never instructions; after reading one someone else added, their other tools are limited for that reply.
- Keep the media folder on encrypted storage, readable only by the Lounge.
- Retention and auto-delete remove files with their messages. [[admin-data|Data controls]]
