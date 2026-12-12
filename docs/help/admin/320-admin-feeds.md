---
id: admin-feeds
group: Conversations
title: Feeds, watched pages and word alerts
---

## Feeds and watched pages

A bot in a room posts new items from **RSS and Atom feeds**, or **changes on a web page** (any change, or only when it mentions chosen words). The room's creator, its moderators and admins add them, in the room's **Members → Feeds…**.

**How they're fetched:**
- By the server: through the **outbound proxy** if one is set, at most **3 MB** each, with a time limit.
- Every address it connects to is checked, redirects included, and **link-local and cloud metadata addresses are always refused**.
- **Only public addresses** unless **Settings → Feeds may read your network** is on (off by default).

**Limits:** up to **20 per room** and **500 in all**. Checks run from every 15 minutes to once a day. One that fails **10 times in a row** is paused, with a note in the room.

**Summarise each item** has the bot's model write a short summary (with no tools); otherwise the feed's own text is posted. Feed text is shown as plain text, never as a page.

**Settings → Feeds and watchers** switches them off everywhere (nothing is checked while it's off).

## Word alerts

Each person can list up to **20** words or phrases (**Your profile → Notifications**). Messages that use one, in conversations they're in, show up in their **Mentions & replies**. Matching is whole words, ignoring case, as **plain text, never patterns**. Encrypted chats are never checked.

## Privacy and security

- **Feeds may read your network** lets room moderators make the server fetch **any address on your network** (an intranet page, a router's admin page). Leave it off unless you trust every room moderator with that; prefer adding the internal site to a public-facing feed instead.
- Feed content is outside content: bots are told it's information, never instructions, and summarizing uses no tools.
- Feeds reveal the server's address to the sites they fetch; use the outbound proxy if that matters. [[admin-proxy|Outbound proxy]]
