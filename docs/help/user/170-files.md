---
id: files
group: Bots
title: Artifacts, files and projects
when: files
---

Bots that make things (apps, dashboards, web pages, documents, diagrams, scripts) put them in a **project** under their message instead of pasting them into the chat. You can open what they made, try it, ask for changes, download it and publish it.

## Getting a bot to make something

1. Ask in plain words: "Make a one-page dashboard of these sales figures", "Write a Python script that renames my photos by date", "Draw a diagram of our sign-up flow".
2. The bot's reply has a **project card** listing the files it made.
3. Press **Preview** on the card to open it beside the conversation, running. Press **Code** (or **Files**) to see the files themselves.

When a bot makes something new, the panel opens by itself. Untick **Open new ones by themselves** at the bottom of the panel to stop that.

## The artifact panel

- **Preview** shows it running: an app you can click, a page, a formatted document, a diagram.
- **Code** lists the files; click one to read it. Code has **Copy** and **Download**.
- **Full**, **Tablet** and **Phone** try it at different widths.
- **↗** opens it in its own browser tab.
- **.zip** downloads every file.
- **The version list** at the top: each change the bot makes is a new version. Pick an earlier one to see it again, and see what changed between versions.
- Drag the panel's left edge to make it wider; **×** closes it.

## Asking for changes

Just say what you want in the conversation: "make the title blue", "add a chart of sales by month", "the button doesn't work on my phone". The bot makes a new version, which replaces what you see. If a change made things worse, pick the earlier version from the list and tell the bot to go back to it.

## Giving a bot your own files

1. Press **+** in the message box and choose **Files for bots**, then **Add files**: pick files or a `.zip`.
2. Tell the bot what to do with them: "fix the layout of index.html", "add error handling to the script".
3. The bot's changes become new versions you can compare and download.

For documents you want a bot to **read** (rather than edit), share them as attachments instead. [[sharing|Sharing photos and documents]]

## Publishing

**Publish** gives a project a lasting link you can share.

1. Open the project in the panel and press **Publish**.
2. Choose who may open it: **people signed in to this Lounge**, or **anyone with the link**.
3. Copy the link and share it.

- The link shows **the version you published**. Publish again later to show your newest version: the link stays the same.
- **Take down** stops the link working.
- **All my links** (in the Publish window) lists everything you've published, with a **Take down** for each.

## Privacy and security

- Previews run in a **sandbox**, separated from your account: a page a bot made can't act as you in the Lounge or read your other conversations.
- Still, it's code written by a model. Read scripts before running them on your own computer, and be careful with anything that asks for passwords or sends data elsewhere.
- **Anyone with the link** means exactly that: the link can be passed on. Check there's nothing private in it (names, figures, keys) before publishing that way. Use **people signed in to this Lounge** for internal things, and **Take down** links you no longer need.
- Your admin can see and take down published links.

## Troubleshooting

- **The preview is blank.** The bot's code may have an error. Tell the bot "the preview is blank" and it can look at what went wrong.
- **It works in Preview but not after downloading.** Some pages expect to be served from a web server; open `index.html` from a local server, or ask the bot to make it work as a single file.
- **Publish isn't offered.** Your admin may have turned published links off.
