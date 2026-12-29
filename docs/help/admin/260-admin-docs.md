---
id: admin-docs
group: Media and documents
title: Shared documents, pictures and link previews
---

How the Lounge handles documents and pictures people share in conversations, what bots may do with them, and link previews.

## Where they're kept

Documents, pictures and other files people share are kept **with their conversation** in the media folder (other files in `<conversation>/files/`), **deleted with it**, and included in backups. Bots' reference documents are under `library/`; people's own documents under `library/mine/`; collections under `library/coll/`.

## What's allowed

- **Which kinds** of document may be shared, and **how big**, are set under **Admin → Document types**. [[admin-documents|Document types]]
- At most **10 files at a time, 20 MB each**, and per-person upload limits.
- **Settings → Sharing photos** switches sharing pictures, documents and other files on or off.

## Other files

Anything that isn't a picture or a document (a `.zip`, a video, a data file) is shared as a **file to download**.

- **Admin → Document types → Other files**: **Compressed files** and **Any other file** are on; **Programs and installers** (exe, msi, bat, apk, dmg, jar, disk images, Office macro files…) are **off** until you allow them. Programs for Windows, Linux and macOS, Java classes and `#!` scripts are also recognized by their first bytes, so renaming one doesn't get it through. [[admin-documents|Document types]]
- The server keeps them exactly as they came and **never opens, unpacks or runs them**. What's inside a compressed file isn't checked: allowing compressed files lets people pass on whatever is in them.
- Bots are told only a file's name, kind and size, and that they can't open it.
- Downloads are always plain bytes (`application/octet-stream`, `nosniff`, a sandboxing content policy) under the name the file was shared with, never one from the link.
- In encrypted chats the server can't read files, so people's browsers apply the same rules before encrypting them.

## How they're read

- Text is read **once, by the server's own code**. Nothing in a document is run; unpacked sizes are capped; downloads are always sent as attachments (a shared web page can't run in the Lounge), under the name the document was shared with, never one from the link.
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
