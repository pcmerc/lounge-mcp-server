---
id: console
group: Bots
title: Code
when: console
---

**Code** is for talking straight to a model, like a dedicated chat app: no room and no bots, just you and the model you pick. It suits programming, writing and thinking things through. Your Code chats are private to you.

## Starting a chat

1. Press **+** next to **Code** in the sidebar.
2. Pick a model from **the model menu** at the top.
3. Type your message and press **Enter**.

Each chat is listed under **Code**, named after your first message. Click the title at the top to rename it.

## Switching and comparing models

- **The model menu** switches models at any time. The next reply comes from the new one.
- **Try again** (↻) on the latest reply asks the model that's chosen now, so you can compare two models' answers to the same question; page through them with **‹ ›**.

## Settings

Press **Settings** in a Code chat to set, for that chat:

- **Instructions**: what the model is told before your messages (empty means the default shown). For example: "You are a senior Go reviewer. Be concise."
- **Temperature**: lower is steadier and more predictable, higher more varied and creative.
- **Web search** (if it's set up; otherwise it says why not).
- **Tools**: the abilities the model may use.
- **Skills**: yours and shared ones; use them with `/name`. [[skills|Skills]]
- **Picture generator**: used when you ask to see something.
- **Save code as files**: scripts and pages it writes become files you can open, preview and download as a `.zip`.

Tools and web search need a model that can call tools; the settings say if yours can't.

## Files

Ask for a script, a page or a program and the files it writes appear under the reply: open them, preview them, or **Download .zip**. Any code block also has **Download** and **Copy**. Everything else works as in any chat: code blocks (paste code, **+ → Code block**, `/code`), **↑** to edit your last message, **Esc** to stop a reply, and pictures for models that can see them.

?code ## Workspace

?code If you may start code sessions, a Code chat can have its own **workspace**: a private Linux container where the model can read, change and run code.
?code 1. Press **Workspace** in the chat.
?code 2. Choose where it starts and press **Start the workspace**.
?code 3. From then on, files you ask for are written there instead of under the reply, and the Code panel's modes, approvals, **Changes**, undo, `/review` and `/refactor` all work. [[code|Code sessions]]
?code A session in another chat or room isn't this chat's.

?code **Putting files back:** the chat remembers the files its model made, apart from the workspace. If the workspace is deleted and started again (with another image, say), tick **Put back the … files** when starting it, use **Put back files** on the Code panel, or just ask the model to put them back.

## Deleting a chat

**Delete** removes the chat (and its workspace, if it has one) for good.

## Privacy and security

- Code chats are private: no one else is in them, and bots from rooms don't read them.
- The model you pick sees what you write. If it's a **cloud** model, your messages and files go to that service; pick a local one for sensitive code.
- Don't paste passwords, keys or tokens into a chat. If you must work with one, use a placeholder.
- Your memory and **My documents** can be used in Code chats. [[memory|Your memory]]

## Troubleshooting

- **No Code in the sidebar.** Code is off on your server.
- **"This model can't use tools".** Pick a model that supports tools, or turn tools and web search off in **Settings**.
- **The answer stops halfway.** Press **Continue** on the reply.
