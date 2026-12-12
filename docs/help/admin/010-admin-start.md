---
id: admin-start
group: Getting started
title: Getting started as an admin
---

Admins run the Lounge for everyone: who can sign in, which features are on, which models and servers bots use, what people may share, and how the server is protected and backed up. This guide explains every admin screen step by step, with the security consequences of each choice.

This guide is only shown to admins, and its pictures are only served to signed-in admins. The **Help for everyone** guide (the button at the bottom of this window) explains what people can do; it's worth reading too, since people will ask you.

## Where things are

The **Admin** section of the sidebar groups its screens in drop-downs. Click a heading to open it; the Lounge remembers which are open on each device. Items are listed A to Z:

- **Overview**: Activity, Admin help, Dashboard.
- **People & access**: API access, Data controls, Groups, Published links, Single sign-on, Users.
- **Server**: Backups, Email, Monitoring, Network shares, Outbound proxy, Settings, Storage.
- **Bots & models**: Code, Code sessions, Collections, Connected apps, Document readers, Document types, Evaluations, MCP servers, Model providers, Translation, Web search.
- **Media & speech** (when the server has a media folder): Image generators, Speech recognition, Video generators, Voices.

{{shot:admin-sidebar|The Admin section of the sidebar.}}

## Setting up a new server: a checklist

Work through these in order on a fresh Lounge:

1. **Create the first admin account** with the setup link the server prints when it first starts. [[admin-users|Users]]
2. **Serve it over HTTPS** with a host name (not an IP address). Passkeys, encryption, notifications, the microphone and installing as an app all need it. [[admin-security|Security]]
3. **Protect your own account**: add a passkey or two-step sign-in (Your profile → Sign-in & security).
4. **Set up email**, so people can reset passwords and be invited. [[admin-email|Email]]
5. **Add model providers**: at least one place bots' models run. [[admin-providers|Model providers]]
6. **Create a first bot** and try it. [[admin-bots|Managing bots]]
7. **Decide who may join**: invitations only, or open sign-up; and whether email must be confirmed. [[admin-settings|Settings]]
8. **Turn on backups**, and copy them somewhere else. [[admin-backups|Backups]]
9. **Review the feature switches** and turn off what you don't want. [[admin-settings|Settings]]
10. **Check privacy settings**: cloud models, retention, documents. [[admin-privacy|Privacy]]
11. **Look at the Dashboard's Server checks** for anything marked ⚠. [[admin-monitoring|Monitoring]]

## The Dashboard

**Admin → Dashboard** shows the Lounge at a glance and refreshes every 15 seconds while it's open:
- who's **online now**; how many people were **active** today, this week and in 30 days;
- **messages** and **bot replies** today and this week; the number of **rooms**, **direct chats** and **bots**; **model tokens** used;
- a chart of **messages per day** for the last 30 days (people and bots), and the week's **busiest rooms** and **busiest bots**.

Details:
- Direct chats are counted but **never named**. People who keep being online private are counted but not named.
- "Active" means they posted or had the Lounge open that day. Days follow the server's time zone (set `TZ` for the server, e.g. `TZ=America/Los_Angeles`). Counts are kept for 90 days.
- **Leave out** next to a bot under the busiest bots (or **Leave out of the admin dashboard** in its settings) hides a test or private bot: its replies, tokens and the rooms' counts of it. **Show again** puts it back.
- With API access on, an **API** tile shows requests, the busiest tokens and each agent's messages and webhook. Agents' messages are counted apart from people's.
- **Server** checks the health of things: the last backup, free disk space, models that wrote past their replies, model providers, email, web search and search by meaning. **⚠** marks what needs a look.

{{shot:admin-dashboard|The Dashboard.}}

## Who is an admin

- The first account (made with the setup link) is an admin.
- Admins can make others admins under **Users**. There's always at least one, and you **can't remove your own admin rights** (ask another admin).
- Accounts named with the server's `-admins` option are always admins.

Keep the number of admins small: each one can change everything.

## What admins can do that others can't

- Edit or delete any bot, delete any message, moderate any room, and review any bot's lessons.
- See and manage everyone's published links, code sessions and agents.
- Everything under **Admin**.

**What admins can't do:** read **encrypted chats**, open anyone's **Spending**, or see anyone's **password** or **passkeys**.

## Confirming it's you

The Lounge asks for your password again (or a passkey, or single sign-on) before admin changes that could take over the server: saving providers, generators, servers, email, network shares, backups or code session settings, and creating or changing accounts. So an unattended signed-in browser isn't enough to make them. It's asked at most once every few minutes.

## Security habits for admins

- Use a **separate, ordinary account** for everyday chatting if you can, and keep the admin account for admin work.
- Turn on a **passkey** or **two-step sign-in** for every admin account.
- **Never share** setup links, invitation links, API tokens or backup passphrases in chats.
- Review **Activity** and the **Dashboard** regularly.
- Keep the server and its images **updated**.
