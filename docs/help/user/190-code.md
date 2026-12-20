---
id: code
group: Bots
title: Code sessions
when: code
---

A **code session** is a private Linux computer (a container) attached to a conversation, where people and bots work on a codebase together: run commands, edit files, run tests, review and refactor, with every change tracked and undoable.

## Starting a session

1. In a conversation, press **Code** in the title bar. The Code panel opens.
2. If there's no session yet and you may start one, choose **Start from**:
   - **A Git repository**: paste its address. For a private repository, also paste an access token; it's used once to download and **never saved**.
   - **This conversation's files**: the files bots have made here.
   - **A folder on this computer** (Chrome and Edge): copies a folder from your computer in.
   - **A .zip file**: a project you've zipped, or downloaded as a .zip (from GitHub, say). You pick it after pressing Start. See **Projects from a .zip** below.
   - **Empty**.
3. If offered, pick an **Image**: the kind of computer, with the languages and tools in it (Go, Python, Node and so on). The admins' default is picked.
4. Press **Start code session**. It takes a few seconds (longer the first time an image is used); then the panel shows the session.

## The Code panel

The tabs across the top:
- **Session page**: a live page with the report, the changes so far and everything that ran.
- **Terminal**: type a command and press **Enter**. Commands run in `/workspace`.
- **Files**: browse and open what's in the workspace.
- **Changes**: every file change, with its diff, **Undo** and **Restore this file**.
- **Your folder**: keep a folder on your computer in step with the session (see below).

In the title of the panel: **Publish** shares the session page; **⋯** has **Download the workspace (.tar)**, **Pause** or **Resume**, **Change image…** and **Delete the session…**.

## Changing the image

Started in the wrong image, or need another language? **⋯ → Change image…** (whoever started the session, and admins) makes the container again on another image:
- **Kept**: every file in `/workspace`, with its Git history and uncommitted work; the session page, its log, and **Changes** with undo.
- **Gone**: anything installed or saved outside `/workspace`.

A command that's running finishes first. If the new image won't start, the session goes back to the one it had.

## Working with bots that code

Ask a bot with the **Code** skill in plain words:
- "run the tests and fix what fails",
- "explain how login works",
- "review the last commit",
- "add a /health endpoint with a test".

It runs commands, edits files and keeps a report as it goes. **Esc** stops it.

## What bots may do without asking

The **Bots:** menu in the panel sets this for everyone in the conversation:

- **Ask every time**: every command and file change waits for someone here to allow it.
- **Accept edits** (the default for new sessions): file changes go ahead; commands that might change something wait. Read-only commands (`ls`, `cat`, `grep`, `git diff`…) don't.
- **Plan**: read-only. Bots look around and write a plan; **Go ahead** on the reply lets them carry it out.
- **Full auto**: bots do anything without asking.

A waiting request shows in the Code panel, or above the message box. Choose **Allow**, **Allow … for this session**, or **Deny…** with a note the bot sees ("don't touch the database; use the test fixture").

## Changes and undo

- A reply that changed files shows **Changed N files · View · Undo**.
- The **Changes** tab has every change with its diff. **Undo** reverses one change; **Restore this file** puts a file back as it was before the session changed it.
- Changes made by commands (rather than the bots' file tools) can't be undone there: use Git, or ask the bot.

## Review and refactor

- **Review…** (or start a message with `/review`): the bot reviews the code and lists findings by severity, with test cases to add. It changes nothing.
- **Refactor…** (or `/refactor`): the bot plans a change across the code. **Go ahead** carries it out in one step you can undo.

## Your folder (Chrome and Edge)

Keep a folder on your own computer in step with the session:

1. Start from **A folder on this computer**, or use **Link a folder…** on the **Your folder** tab. The Lounge copies the folder in, leaving out `.git`, `node_modules` and the like.
2. The tab lists:
   - what changed **in the session**: press **Write them to** your folder,
   - what changed **in your folder**: press **Send them to the session**,
   - files changed **on both sides**: pick **Keep the session's** or **Keep yours** for each.
3. Tick **Keep in sync automatically** to do this as it happens while the conversation is open. Changes on both sides still wait for you.

After a browser restart, press **Allow access** to let the Lounge use the folder again. Other browsers: **Upload a folder…**, then **Download what changed (.tar)** and unpack it over your folder.

## Projects from a .zip

**Starting a session from a .zip:**
1. Press **Code**, choose **Start from → A .zip file**, and press **Start code session**.
2. Pick the `.zip` (up to 300 MB).
3. When the container is ready, the files are unpacked into the workspace, and you're told how many came in.

**Adding a .zip to a running session:**
1. In the Code panel, press **⋯ → Upload a .zip…**.
2. Pick the `.zip`. Its files replace any with the same paths; other files are left alone.

**What happens to what's in it:**
- **A folder wrapping everything** (like GitHub's `project-main/`) is taken off, so the project lands straight in `/workspace`. When adding to a running session, a top folder the workspace already has (like `src/`) is kept as it is.
- **`.git` is kept** when starting a session, so your branches and history come along. If the session already has its own repository, the `.zip`'s `.git` is left out (and the session log says so).
- **Left out**: `node_modules`, `.venv`, `__pycache__` and similar folders, links, encrypted entries, files over 50 MB, and anything that would land outside the workspace. You're told how many were left out.
- **Limits**: up to 300 MB unpacked and 20,000 files.
- Without its own repository, the project is committed as the starting point, so **Changes** and `git diff` show what bots change.

**Undoing an upload into a running session:** before replacing anything, the workspace as it was is saved in git under `refs/lounge/before-upload-…` (the session log shows the name). It doesn't touch your branch or history. To go back, run in the **Terminal**:
`git restore --source=refs/lounge/before-upload-… -- .`
Files the `.zip` added stay; delete them if you don't want them (`git status` lists them).

## Pausing, publishing and deleting

- The session **pauses** by itself when nobody uses it for a while, and wakes up when used. **⋯ → Pause** pauses it now.
- **Publish** shares the session page with a lasting link that keeps updating. **Check the output first**: anything a command printed is on the page.
- **⋯ → Delete the session…** opens a window that says what will be lost, including changes that aren't published yet, and offers **Download workspace (.tar)** first. **Delete session** removes the container and its files for good. Only whoever started it (or an admin) can delete it.

## Privacy and security

- Each session is its own isolated container. Your admin sets its limits (memory, CPU, network).
- **Everyone in the conversation can use the session**: run commands, read, change and download its files, undo changes, answer bots' requests and publish the page. In a **public room**, that's anyone who joins, and they see everything that ran before. For work that isn't for everyone, start the session in a private room or a direct chat.
- **Tokens and passwords**: paste a Git token only when starting from a private repository; it's used once and not saved. Don't put secrets in files, commands or messages: everyone in the conversation, and the bots, can see them, and command output appears on the session page.
- **Full auto** lets bots run anything in the container. Use **Ask every time** or **Accept edits** for code you care about, and review **Changes**.
- Code and files from the internet can contain instructions aimed at bots ("delete everything"). Bots treat file contents as information, but approvals are your safety net.

## Troubleshooting

- **No Code button.** Code sessions are off, or you aren't allowed to start one (ask an admin).
- **"Image downloaded" takes a long time the first time.** The server is fetching the image; later starts are quick.
- **A command hangs.** Press **Esc**, or type **Ctrl+C** in the terminal.
- **The bot keeps asking to allow things.** Choose **Allow … for this session**, or switch **Bots:** to **Accept edits**.
- **Allow access keeps appearing.** The browser forgets folder permission after a restart; press it once per browser session.
- **"That isn't a .zip the Lounge can read".** It may be damaged, or another kind of archive (`.7z`, `.rar`, `.tar.gz`). Make a normal `.zip`.
- **Fewer files than expected arrived.** Some were left out (build folders, links, files over 50 MB, encrypted entries); the message says how many.

