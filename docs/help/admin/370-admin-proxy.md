---
id: admin-proxy
group: Privacy and security
title: Outbound proxy
---

If your network reaches the internet through a proxy, or you want to control and log everything the Lounge fetches: **Admin → Outbound proxy**. It applies to hosted model providers, web search, feeds, link previews, single sign-on, connected apps and the like.

## Choosing how the server reaches the internet

- **As the server was started** (default): uses `HTTPS_PROXY` / `NO_PROXY` from the server's environment.
- **Through this proxy**: set one here (`http://`, `https://` or `socks5://`, with a user name and password if needed). **Reach these directly** lists names, `.domains` and address ranges that skip it.
- **Directly**: ignores any proxy.

Addresses on your own network (Ollama, Stable Diffusion, voices…) are always reached directly.

## Steps

1. Choose **Through this proxy** and enter its address and login.
2. Add exceptions under **Reach these directly** (e.g. `.internal.example.com, 10.0.0.0/8`).
3. Press **Try it**: it fetches an internet address with the settings in the window, **before** you save.
4. Save (asks for your password).

## Privacy and security

- A proxy lets you **allow only the services the Lounge needs** (your model providers, search, email) and log the rest. That limits the damage if anything in the Lounge is ever tricked into fetching something.
- The proxy password is stored encrypted and never shown again.
- The Lounge still refuses private and metadata addresses for things people control (feeds, link previews, bots opening pages), whatever the proxy allows.
