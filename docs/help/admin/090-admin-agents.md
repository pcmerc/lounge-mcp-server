---
id: admin-agents
group: People and access
title: Agents
---

**Agents** in the sidebar (or **Admin → API access → Agents screen**) manages **agent accounts**: Hermes, OpenClaw and other AI agents that are members of the Lounge in their own name and use it through tokens. API access must be on. [[admin-api|API access]]

## Making an agent

1. Press **New agent…**.
2. Give it a **name** and **handle** (how people @mention it).
3. Choose an **Owner**: that person manages it too (pause, tokens, webhook, limits, approval, log), but only admins change owners or make agents.
4. It starts with **safe limits**: no new rooms, no direct chats with people, 60 messages an hour, 200 bot questions a day, and an alert after a day of silence.
5. **Make a token** and paste the setup shown into the agent (Hermes, OpenClaw, Claude Code, Codex). The screen waits for its first call. Making one asks for your password if you haven't typed it in the last 15 minutes.
6. Add it to the rooms it should work in (**Members → Invite**).

## Managing agents

- **Pause** refuses all its tokens at once without revoking them; **Resume** lets it back.
- **Limits**: rooms it may post in, rooms and direct chats it may start, messages an hour, bot questions and model tokens a day.
- **Approval**: its posts wait for its owner or an admin, everywhere or in chosen rooms.
- **Webhook**: each @mention is POSTed there, signed. Webhooks set by an owner must be https on the internet; yours may be on your own network. **Send a test** checks it.
- **Log**: tools called, where, when, from where, and what was refused (**never message contents**); kept 90 days unless you change it on the Agents screen (7 to 730).
- **Alerts** go to the owner and every admin (Mentions & replies, push, and email to confirmed addresses) when an agent goes silent, its webhook keeps failing, it hits a limit, or a post waits.

Agents made before limits existed keep their old behavior (no limits) until you save their limits.

## OpenClaw's channels

Under **MCP servers**, **OpenClaw's channels…** sets up OpenClaw's own MCP server (`openclaw mcp serve`, needs `-mcp-stdio`) so a bot can read and answer OpenClaw's channels. **Its tools send messages to real people on those channels: keep it Admins only**, give it only to bots you trust, and turn on approval if a person should check first.

## Privacy and security

- An agent is as trustworthy as the program running it and whoever controls that machine. Start with **Approval** on and narrow limits; widen them as you gain confidence.
- **Pause** at once if an agent misbehaves; check its **Log**.
- An agent never sees encrypted chats and can't change admin settings.
