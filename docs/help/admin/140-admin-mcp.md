---
id: admin-mcp
group: Bots and models
title: MCP servers
---

**Admin → MCP servers**: other MCP (Model Context Protocol) servers whose tools bots can use: a wiki, a ticket system, a database, a file system. Add one here, then tick it under **MCP servers** in a bot's editor. The bot sees its tools as `mcp_<server>_<tool>`; its model needs to handle tools well.

{{shot:admin-mcp|Adding an MCP server.}}

## Adding a server

1. Press **Add**.
2. Choose its **Kind**:
   - **Streamable HTTP**: current servers, an address like `https://host/mcp`.
   - **HTTP + SSE**: older servers, the `/sse` address.
   - **A program this server starts** (stdio), e.g. `npx -y @modelcontextprotocol/server-filesystem /srv/docs`. Only offered when the server runs with `-mcp-stdio`. Programs run **with this server's rights**, get only `PATH`, `HOME` and the environment you set, and stop after 15 minutes unused.
3. Add its keys under **Headers** (e.g. `Authorization: Bearer …`) or **Environment**. They're encrypted at rest and never shown again; leave a value empty to keep it. **A saved key is never sent to a different address.**
4. Press **Check connection**. It lists the server's tools; **untick any bots shouldn't use** (anything that deletes or sends, unless you mean it).
5. Set **Time limit** per tool call (60 seconds by default).
6. Choose **Who can use it**:
   - **Admins only** (default): only admins can add it to bots, and its tools are offered **only when an admin is talking**, never on someone else's turn or in automatic replies.
   - **Everyone who can edit bots**: for harmless, read-only tools.
7. Save. It asks for your password again (and again when adding an admins-only server to a bot).

**Switched on** off removes its tools from every bot at once.

## Privacy and security

- **Results go to the model as they are.** Only connect servers you trust; anything a tool returns could contain text aimed at the bot. The prompt-injection fence limits a bot's other tools after it reads outside content, but the content itself still reaches the model.
- **Give the server's own account the least access** it needs (a read-only database user, a wiki account that can't delete).
- **Stdio programs run as the Lounge's server process.** Only enable `-mcp-stdio` if you need it, and only run programs you've reviewed.
- Keep powerful servers **Admins only**.
- Cloud bots send tool results to their service: use local bots with servers holding confidential data.

## Troubleshooting

- **Check connection fails.** Wrong address or kind (try `/mcp` vs `/sse`), wrong key, or the Lounge can't reach it.
- **The bot doesn't use the tools.** Tick the server in the bot's editor; check the model handles tools; check the tools aren't unticked here.
- **Tool calls time out.** Raise **Time limit**, or make the tool faster.
