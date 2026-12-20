---
id: memory
group: You
title: Your memory
when: memory
---

Your **memory** is what bots know about you in **every** private chat with them, not just one: how you like answers, what you work on, the tools you use, your projects. Set it once and every private chat with a bot starts off knowing it.

{{shot:memory-notes|Your memory: notes, projects, and suggestions from bots.}}

## Where it's used

- **Only in conversations where you're the only person**: your direct chats with bots and your Code chats. **Never** in rooms or group chats (even ones you're alone in, since others can read them or join later), chats with other people, or encrypted chats, so bots never repeat it in front of others.
- **Only bots running on this server's network** get it, unless you tick **Also for bots on cloud services**. A bot that could fall back to a cloud model counts as a cloud bot.
- **Use my memory** off pauses it: bots don't get it or suggest anything, and nothing is deleted.

## Adding notes

1. Open **Your profile → Memory**.
2. Add a note: one fact or preference per note. "I prefer answers as short bullet lists." "I work in Go and deploy with Docker." "My manager is Dana; our team is Platform."
3. **General** notes go to every private chat.

Edit or delete notes at any time.

## Projects

Some notes only matter in one context: a garden, a work repository, a trip.

1. In **Your profile → Memory**, add a **project** and put its notes there.
2. In a private chat, open **Details → Memory: General** and choose the project. Bots in that chat then get your general notes **and** that project's.

## Bots suggest, you decide

A bot that uses tools can suggest a note when you tell it something lasting ("I always deploy with Docker").

1. The suggestion shows in **Mentions & replies** and under **Suggested by bots** in your memory.
2. **Keep** it (change the wording or project first if you like), or **Not this**.

Nothing is used until you keep it, and bots can't change or delete your notes.

## Downloading your memory

**Download memory.md** saves your notes as a Markdown file, with a heading per project.

## Importing memory from another assistant

**Import memory…** brings in notes from:
- **a claude.ai memory export**: the `.zip` claude.ai gives you, as it is (no need to unpack it);
- **a single file** from such an export (`profile.md`, or one from `areas/`);
- **a memory.md**: the Lounge's own download, or one from another assistant, where `## Name` headings are projects and each list item or paragraph is a note.

**Steps:**
1. Open **Your profile → Memory** and press **Import memory…**.
2. Choose the `.zip` or `.md` file (up to 512 KB).
3. A window lists every note it found, grouped by project. Everything new is ticked; notes **Already in your memory** can't be ticked.
4. **Untick anything bots shouldn't know**, or untick a whole project with its tick. **Select all** and **Select none** help with long lists.
5. Press **Import N notes**. Nothing is saved before this, and nothing you already have is replaced.

**How a claude.ai export is read:**
- `profile.md` and `preferences.md` → **General**.
- Each file in `areas/` and `topics/` → **its own project**, named after the file (`chat-lounge.md` becomes **Chat lounge**). Projects that don't exist yet are made; you can have up to 30.
- `people/` (notes about **other people**) is **left out**: the window says how many notes that was. Add any you want by hand.
- Each file's header (`name:`, `description:`, `aliases:`…) is skipped, and tags like `[stated]` and `(for=code)` are taken off. Dated notes keep their date.
- Other files are listed under **files weren't read**, with the reason.

## Privacy and security

- **Read the list before importing.** An export can hold more than you'd want every private chat to know: health, money, family. Untick it.
- The file is read on the server **without being unpacked to disk**; only Markdown files in the expected places are read, with size limits, so a damaged or booby-trapped zip can't do harm. Nothing in it is run.
- **Don't put secrets in memory**: no passwords, card numbers or health details you wouldn't want a bot to repeat.
- Memory goes only to bots in your private chats, and to cloud bots only if you allow it.
- Your memory is included in **Your data → Download my data**, and is deleted with your account. An admin may set notes to be deleted after a while unchanged.
- Bots treat memory as background about you, not instructions that override their rules.

## Troubleshooting

- **The bot doesn't seem to know my notes.** Is it a cloud bot? Tick **Also for bots on cloud services**. Is this a room or a chat with other people? Memory isn't used there. Is **Use my memory** on?
- **Too many suggestions.** Choose **Not this** for the ones you don't want; nothing is kept unless you keep it.
- **"Your memory is full".** It holds up to 300 notes. Delete some, or untick more when importing.
- **"Too many projects".** You can have up to 30. Untick the projects you don't need in the import window, or delete old ones first.
- **"There's no memory in that .zip".** It isn't a claude.ai memory export: look for `profile.md` and an `areas/` folder inside it.

