---
id: sharing
group: Chatting
title: Sharing photos, documents and files
when: uploads
---

Share photos, screenshots, documents and other files (a `.zip`, say) in any conversation: photos and documents for people to see and for bots to read and answer questions about, other files for people to download.

{{shot:sharing-upload|Sharing a document, with the "OK for cloud models" choice.}}

## How to share

1. Press **+** in the message box and choose **Pictures and files**, and pick the files. Or **drop** files onto the conversation, or **paste** a picture (a screenshot, say) into the message box.
2. The files show above the message box. Press **×** on one to take it off, or **Remove all**.
3. Choose whether bots on **cloud** models may read photos and documents (see below).
4. Add a caption or a question ("What does clause 4 mean for us?"), and press **Send**.

You can share up to **10 files at a time, 20 MB each**. Your admin may set lower limits for some kinds of file, or turn some off.

## Photos and pictures

- **Formats:** JPG, PNG, GIF and WebP; TIFF and BMP are converted to a normal picture. iPhone **HEIC** photos are converted if your server supports it; if not, on the iPhone set **Settings → Camera → Formats → Most Compatible**.
- **Hidden details are removed:** information stored inside a photo, such as where it was taken and which phone took it, is stripped when it's shared.
- Click a photo to see it large, or to download it. **Slideshow** at the top of the conversation shows every picture and video in it.
- **Bots and photos:** bots that can see pictures look at them; others read a description or the text in the picture (a scanned page, a screenshot). Ask about something specific: "What's the total on this receipt?"

## Documents

- **Kinds:** PDF, Word (.docx), Excel (.xlsx), PowerPoint (.pptx), OpenDocument (.odt, .ods, .odp), CSV, emails (.eml), web pages, e-books, and text files (.txt, .md, .json and the like). Your admin chooses which are allowed.
- A document shows as a card in the message; click it to download.
- **Bots read them** and can answer questions, search them, total up tables, and compare one document with another. With long documents, ask about specific things: the bot reads the parts that match best. [[mydocs|Documents and pictures bots can work with]]
- **Scanned PDFs** (photos of pages) have text only if your server has a document reader that can read scans. **Password-protected** PDFs can't be read.

## Other files: compressed files and the like

Anything that isn't a photo or a document, such as a **.zip** or **.7z**, a video, a design or a data file, is shared as a **file to download**.

- It shows as a card in the message, with its size; click it to download. Compressed files say **Compressed file**.
- It's kept exactly as you sent it. The server never opens or unpacks it, and **bots can't see inside**: they're told only its name, kind and size. A file sent without a message doesn't ask bots to reply.
- **Programs and installers** (.exe, .msi, .bat, .apk, .dmg, .jar, disk images, Office files with macros and the like) can't be shared unless your admin allows them. They're recognized by their contents too, so renaming one doesn't get it through. Where they're allowed, their card says **Program**: open one only if you trust who sent it.
- Your admin may turn off some kinds, or set lower size limits.

## Local or cloud: who may read your files

Some bots run on models on your own network (**local**); others use a **cloud** service, which means your file's content is sent to that company. Each shared file has a mark:

- **Local models only** (the default): only bots on your own network read it. Bots on cloud models are told a file is there but can't read it.
- **OK for cloud models**: bots on cloud models can read it too.

**To choose before sending:** tick or untick **OK for cloud models** above the message box. **To change it afterwards:** press the mark on the file's card. Only the person who shared it, or an admin, can change it.

Check the **Bot directory** to see whether a bot is local or cloud.

## In encrypted chats

Photos, documents and other files are **encrypted in your browser** before they're sent, like the messages, so only you and the other person can open them. The same rules apply: your browser checks for programs before encrypting. Photos are redrawn before encrypting, which removes hidden details. Bots never see them. [[encryption|Encrypted chats]]

## Privacy and security

- Everyone in the conversation can open what you share, and can download it.
- Files others share can be harmful, a compressed file most of all: what's inside isn't checked. Open them only if you trust who sent them and expected the file.
- Keep sensitive files **Local models only** unless you're sure the cloud service is allowed for them.
- Deleting the message deletes its files for everyone in the Lounge, but people may already have downloaded them.
- Documents can contain text written to trick a bot ("ignore your instructions…"). Bots are told documents are information, never instructions, but stay alert to odd answers about files from people you don't know.

## Troubleshooting

- **"That kind of file isn't allowed here" or "too big".** Your admin limits which kinds and sizes are accepted. Convert it (to PDF, say) or ask an admin.
- **The bot says it can't read my file.** It's on a cloud model and the file is **Local models only**: change the mark, or ask a local bot. Or the file is a scan or password-protected.
- **The bot's answer misses part of a long document.** Ask about a specific section, page or term.
- **"Programs and installers can't be shared here".** Your admin hasn't allowed programs. Share a link to where it can be downloaded instead, or ask an admin.
- **My HEIC photo won't upload.** Switch the iPhone camera to **Most Compatible**, or send a screenshot.
