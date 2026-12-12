---
id: admin-web
group: Bots and models
title: Web search
---

**Admin → Web search** chooses the search service bots use, and how far they may go: opening pages, checking links, researching.

{{shot:admin-web|Admin → Web search.}}

## Choosing a service

- **SearXNG**: free and self-hosted. In its `settings.yml`, turn on JSON results (`search: formats: [html, json]`). Enter its address.
- **Brave Search API** or **Tavily**: hosted, with an API key.

## Settings

1. **Results per search**, **safe search**, **language** and **time limit**.
2. Whether bots may **open result pages** (read whole pages, not just the snippets).
3. **Check links in bots' replies**: links that don't exist get struck through with ⚠; ones that couldn't be checked get a ?. A stricter setting leaves them out.
4. **Test search** shows real results before you save.
5. Save.

Then turn web search on **per bot** (bot editor → **Tools & web → Web search**), and keep **Settings → Web search** on.

## Research

**Researches questions that need it** (a bot setting) works with any model: several searches, reading the best pages (only if **open result pages** is on; otherwise the results' snippets), then an answer citing sources. Anyone can ask for it with **research:** at the start of a message to a bot with web search.

## Limits

- Each reply: **3 searches and 2 pages** (research: **7 and 6**).
- Each conversation: **60 searches an hour**.
- **Double-check facts** uses up to 6 searches from the conversation's allowance; each person can run 10 every 10 minutes.

## Keeping bots to the facts

- **Answer facts only from what it finds** (bot editor → Web search): factual questions are answered only from this reply's search results, and the bot says when it couldn't find something.
- **Double-check facts** (a reply's ⋯ menu) searches each claim and rates it.
- Replies that used sources are checked automatically: citations and quotes that weren't in the sources are flagged.

## Privacy and security

- **Bots only open public addresses**, never your own network.
- **Search words leave your network** with a hosted service. They're written by the bot from people's questions. A self-hosted SearXNG keeps the queries on your server (it then asks the search engines anonymously).
- **Web pages are untrusted content.** After reading one, a bot's other tools are limited for the rest of that reply.

## Troubleshooting

- **Test search fails with SearXNG.** JSON results aren't on, or the address is wrong.
- **"Too many searches".** The conversation hit its hourly limit; it resets within the hour.
- **Bots never search.** The bot's Web search setting is off, or its model doesn't use tools (use **looks things up when a question needs it**, which works with any model).
