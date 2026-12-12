---
id: admin-docreaders
group: Media and documents
title: Document readers
---

The Lounge reads PDFs with text, Word, Excel, PowerPoint, OpenDocument, e-books (`.epub`), emails (`.eml`), web pages and text by itself. **Admin → Document readers** adds readers for the rest: **scanned PDFs** (pictures of pages), **pictures of pages** (PNG, JPEG, TIFF, WebP, HEIC), and **old Office, RTF and Outlook `.msg`** files. Readers also read the text in shared photos and screenshots.

{{shot:admin-docreaders|Admin → Document readers.}}

## Kinds of reader

- **Docling Serve**: reads PDFs with OCR, Office files and pictures, and keeps tables. Start it next to the Lounge with `docker compose --profile docling up -d` and use the address `http://docling:5001`. An API key is optional.
- **Apache Tika** (the `-full` image does OCR): reads almost any format, including old `.doc`/`.xls`/`.ppt`, RTF and `.msg`. `docker compose --profile tika up -d`, address `http://tika:9998`. **OCR languages** look like `eng` or `eng+deu`.
- **Vision model**: any model provider's vision model (e.g. a Qwen-VL or Llama 3.2 Vision model on Ollama or vLLM). It reads scanned PDF pages one at a time, as pictures, and only the pages without text. **Most pages per document** caps it (30 if empty). The server needs `pdftoppm` (poppler-utils, included in the Docker image).

## Adding a reader

1. Press **Add** and choose the kind.
2. Enter its address (or pick the model, for a vision model), and settings like OCR languages.
3. Press **Test**: it reads a sample before you save.
4. Save (asks for your password).
5. Order the readers with **↑** and **↓**: they're tried in order.

## How a document is read

- A PDF whose pages all have text is read by the Lounge and **never sent to a reader**.
- Otherwise the readers are tried **in order**; the first that finds text wins. If none does, the upload says why.
- A bot's library shows how each document was read (*Read by Docling*, *Pages without text read by a vision model*) and how many pages had no text of their own.
- People can compare readers in the **Document lab**.

## Privacy and security

- A vision model on a **cloud service** is skipped unless **Settings → Cloud models may read documents** is on (off by default); it's checked again for each page.
- Keep Docling and Tika **on your own network**: the compose file doesn't publish their ports. Use an `https` address if one is on another machine.
- Readers get the file only to read it; nothing from them is run. Each reads one file at a time and has a **Time limit** (5 minutes for servers, 3 minutes a page for vision models, if empty).

## Troubleshooting

- **Scans still have no text.** Check the reader with **Test**; for Tika use the `-full` image; set the right OCR languages.
- **Reading is slow.** Vision models read page by page; lower **Most pages per document**, or put Docling first.
