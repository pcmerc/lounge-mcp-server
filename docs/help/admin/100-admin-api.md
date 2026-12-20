---
id: admin-api
group: People and access
title: API access
---

Agents (like Hermes) and other programs can use the Lounge through **personal API tokens**. It's off until you turn on **Settings → API access for agents**.

## What people can do

- Make tokens under **Your profile → API access**: each acts as them, limited to what they allow (**read**, **post**, **use bots**) and until it expires.
- Making a token asks for the password if it wasn't typed in the last 15 minutes, and emails the person. Their tokens are **revoked** when their password changes (by them, a reset link, or an admin) and when they or an admin sign them out everywhere. Agents' tokens aren't affected.
- Agents connect to `/lounge/mcp` (MCP: read, post, @mentions, ask bots) or `/v1` (OpenAI-style: bots as models).

## Admin → API access

{{shot:admin-api|Admin → API access.}}

- Lists **every token**: whose, what it may do, when it expires, when and from where it was last used. **Revoke** stops any of them.
- **New agent account…** makes a member with no password that works only through its token. Add it to rooms, and people @mention it. Manage it on the **Agents screen**. [[admin-agents|Agents]]
- **Webhooks**: each mention is POSTed to the agent's address, signed with `X-Lounge-Signature` (HMAC-SHA256 with its signing secret). **Send a test** checks the address.

Turning the setting off **stops every token** until it's back on.

## Safety

- Tokens work **only over HTTPS**. They're **stored hashed**, limited to **240 requests a minute**, and can't do anything that asks for a password again.
- An admin's token reaches admin methods **only with the Admin permission**. Avoid giving that permission at all if you can.
- Posts and new rooms made through a token go in **Activity**, marked with the token's name.
- Webhook receivers should verify the signature, and reject anything unsigned.

## On the dashboard

API requests, the busiest tokens and agents, and warnings when a webhook fails, wrong tokens keep arriving, or requests go too fast.

## Troubleshooting

- **"Unauthorized".** The token expired, was revoked, or the setting is off.
- **"Too many requests".** Over 240 a minute; slow the program down.
- **Webhook failures.** The address must answer quickly with a 2xx status; check **Send a test**.
