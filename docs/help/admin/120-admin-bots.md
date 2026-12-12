---
id: admin-bots
group: Bots and models
title: Managing bots
---

Bots are made in the **Bot directory** (**Create a bot**); the full walkthrough of the bot editor is in **Help for everyone → Making a bot**. This page covers what admins need to know: control over every bot, access, tools, documents and learning.

## Admins and bots

- Admins can open **any** bot (its profile → **Edit bot**) and change or delete it.
- Bots made by someone whose account is deleted become admin-managed.
- **Settings → People can create bots** off means only admins create bots.
- **Leave out of the admin dashboard** hides test or private bots from the Dashboard.

## Who can use a bot

- In the editor's **Sharing** section: **Everyone**, or **Only the people and groups I pick**.
- Bots people make start **private** to them (and admins).
- People without access don't see the bot and can't talk to it, but in a room it's already in, they still see its messages.

## Tools

- New bots start with **every tool off**. Give bots the fewest tools they need.
- Tools marked **admins only** run commands on the server. They only work when an admin asks, never for other people's messages.
- **create_poll** lets a bot start polls; **memory_add** / **memory_search** let it remember across conversations.
- **MCP servers** add other servers' tools. [[admin-mcp|MCP servers]]

**The prompt-injection fence:** once a bot has read outside content in a reply (a web page, a connected app, a document someone else added, a feed), its other tools are limited for the rest of that reply. So text planted in a page or document can't make the bot send data out or act for someone.

## Reference documents

In the editor, after saving: up to **100** manuals, policies or notes the bot answers from, added one at a time or in bulk (files, a folder, or dropped). Each is graded **Good**, **Fair** or **Poor**; **Report card** shows what to check; **View** shows a page beside its text. Its maker and admins manage them.

**Everyone who can talk to the bot can get answers drawn from them.** Before adding a document, check who the bot is shared with.

## Abilities and what they need

- **Web search**: Admin → Web search set up. [[admin-web|Web search]]
- **Files**: the bot writes artifacts and projects. [[admin-artifacts|Artifacts]]
- **Code**: works in code sessions. [[admin-code|Code sessions]]
- **Pictures**, **Videos**, **Voice**: each needs a generator or server.
- **Seeing photos**: a model that can see, or another model to describe them.

## Learning

- Bots that learn suggest lessons; **nothing is used until it's approved**.
- Admins can review any bot's lessons from its profile (**Lessons**), and press **Learn now**.
- With an **optillm** provider, bots get a technique setting, e.g. system prompt learning (`spl`).

## Evaluations

Test bots against a set of prompts and checks before and after changes. [[admin-evals|Evaluations]]

## Privacy and security

- **Choose the model by the data**: bots that will see confidential information should run on a **local** model.
- **Persona and instructions aren't secret** from determined users: don't put passwords or confidential facts in them.
- **Review shared bots** now and then: who they're shared with, their tools, their documents.
- **Approve lessons carefully**: lessons go to everyone the bot talks to.

## Troubleshooting

- **A bot says its model is unavailable.** Check its provider under Model providers, and give it a backup model.
- **A bot doesn't use a tool.** Check the tool is ticked, the feature is on in Settings, and the model supports tools.
