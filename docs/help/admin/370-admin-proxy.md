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
- For feeds, link previews, bots opening pages, sign-in providers and plugin downloads, the Lounge looks the name up and refuses private and cloud-metadata addresses before handing the request to the proxy. **Set the proxy to refuse them too** (below).

## Make the proxy refuse private addresses

The proxy looks each name up again itself. A name set up to change its answer between the two lookups (*DNS rebinding*) can pass the Lounge's check and then send the proxy to an address on its own network: the cloud metadata service, a service on your network, or the Lounge itself. To close that gap, have the proxy refuse connections to:

- `127.0.0.0/8`, `::1` and `0.0.0.0/8`: the proxy's own machine (the Lounge's too, if they share one)
- `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` and `fc00::/7`: private networks
- `169.254.0.0/16` and `fe80::/10`: link-local, including the cloud metadata address `169.254.169.254`

The proxy should check the address it really connects to, and refuse a name if any of its addresses is private. In Squid, for example, list the ranges in an `acl private_dst dst …` line and put `http_access deny private_dst` before your `allow` lines (the README has the full example).

Without a proxy there's no gap: the Lounge checks the address it connects to. Your own services (Ollama, Stable Diffusion, voices…) are reached directly, not through the proxy, so the rule doesn't affect them.
