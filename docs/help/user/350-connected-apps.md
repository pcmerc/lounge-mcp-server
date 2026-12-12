---
id: connected-apps
group: You
title: Connected apps
---

Connect your own accounts in other apps (Google Drive, Microsoft 365, Jira & Confluence, GitHub, GitLab) so that bots **you choose** can read your files, issues and pages, in your direct chats with them. Only the apps your admin has set up are offered.

## Connecting an app

1. Open **Your profile → Connected apps**.
2. Press **Connect** next to the app. It opens the app's own sign-in page.
3. Sign in there and allow the Lounge **read** access.
4. Back in the Lounge: **Connected**. Now choose which bots may read it: tick them and press **Save**. Until you do, **no bot may read it**.

If it says **Confirm it's you first**, enter your password again (or save something sensitive) and connect again: connecting is a sensitive change.

## Using it

In a direct chat with one of the bots you chose, ask: "find the Q3 planning doc in my Drive and summarise it", "list my open Jira issues for the launch", "what changed in the last three commits on main?".

## Disconnecting

Press **Disconnect** (twice). You can also remove the Lounge from the app's own settings (its "connected apps" or "third-party access" page).

## Privacy and security

- **Read-only**: the app is asked for read access, and bots can't change anything there.
- **Only what you can read**: bots see what your own account can see in that app, nothing more.
- **Only your direct chats, only the bots you choose**: never in rooms, so a bot can't reveal your files to others there.
- **Anything a bot reads becomes part of that chat**, and goes to the bot's model. Choose local bots for confidential material.
- **Outside content is information, not instructions**: once a bot has read from a connected app, its other tools are limited for the rest of that reply, so a document or issue can't make it act on your behalf.
- Admins can also set up **shared connections** (one account for everyone); those are read by the bots an admin chooses, wherever they are.

## Troubleshooting

- **"Access wasn't allowed at the app".** You (or your organization's settings in that app) declined access. Try again, or ask your IT team.
- **"That took too long, or was started in another browser".** Finish connecting in the same browser, within a few minutes.
- **The bot says it can't read it.** Check the bot is ticked for that app, and that you're in a direct chat with it.
