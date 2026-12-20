---
id: admin-security
group: Privacy and security
title: Security
---

How to run the Lounge securely: HTTPS, passkeys, secrets, accounts, least access and limits. Work through the checklist at the end after setting up, and again now and then.

## HTTPS

Use it whenever people sign in from other devices: passwords and cookies travel encrypted, and browsers allow the microphone, passkeys, notifications, encryption and installing as an app.

- **Your own certificate**: `-tls-cert` / `-tls-key`.
- **Behind a reverse proxy** (Caddy, nginx, Traefik) with real certificates: the Docker Compose `proxy` profile uses Caddy with automatic certificates for `LOUNGE_DOMAIN`.
- **`-tls-auto`**, for a home or office network: makes a private CA that each device trusts once.

## Passkeys

- They need HTTPS and a **host name** (like `lounge.example.com`): browsers refuse passkeys on IP addresses and plain HTTP (except `localhost`).
- A passkey belongs to the name it was made on. If people reach the Lounge by several names, or a proxy changes the Host header, start the server with `-passkey-origin https://your.name` so they all use one.
- With `-tls-auto`, each device must trust the Lounge's CA first, or the browser won't offer passkeys.

## Secrets

- Saved keys and passwords (providers, generators, servers, email, network shares, two-step sign-in, summaries, memory) are encrypted with the server's **secret key file** (`lounge-secret-key`).
- **Back it up separately from the database**, and keep both private. Without it, saved keys must be entered again.
- Sign-ins survive restarts: they're signed with a key derived from the secret key. Replacing that file (or setting `MCP_SESSION_SECRET`, which takes its place) **signs everyone out**.
- Keep `.env`, the data folder, and the key files readable only by the account that runs the Lounge.

## Accounts

- Require **passkeys or two-step sign-in** for admins, and encourage them for everyone.
- Use **Require a verified email** if people sign up themselves, or close sign-ups and invite people.
- **Sign out** under Users ends someone's sessions everywhere and revokes their API tokens; do it when a device is lost or someone leaves.
- Repeated wrong passwords pause sign-in for that account and address.

## Least access

- Give bots **only the tools they need**; keep **admins only** tools and MCP servers to admins.
- Keep **code sessions'** network `none` unless a session needs it, and run Docker on a separate VM.
- Keep image, video, voice and speech servers, and Ollama, on a **trusted network**, reachable only by the Lounge.
- Prefer **local models** for conversations whose contents shouldn't leave your network.
- Use the **outbound proxy** to allow only the internet services the Lounge needs.

## Built-in protections

- **Prompt-injection fence**: once a bot reads outside content (web pages, connected apps, documents others added, feeds), its other tools are limited for the rest of that reply.
- **Address checks**: things people control (feeds, link previews, bots opening pages) can't reach private or cloud-metadata addresses. With an outbound proxy, set the proxy to refuse those addresses too. [[admin-proxy|Outbound proxy]]
- **Sandboxed previews** for artifacts; use `-preview-addr` for a separate origin.
- **Confirming it's you** before sensitive admin changes.

## Limits on repeated actions

Each person can send up to **120 messages a minute**, and react, vote, pin, save, edit, schedule, mute and mark as read at similar rates; link previews fetch at most **60 pages per person an hour**. Someone who hits a limit sees "That's a lot in a short time" and can carry on a moment later.

## Checklist

1. HTTPS with a host name.
2. Every admin has a passkey or two-step sign-in.
3. Sign-ups closed, or email verification required.
4. Secret key and database backed up, separately, with backups copied off-site and encrypted.
5. Model, media and Docker servers not reachable from the internet.
6. Cloud providers marked as running outside your network, with spending limits.
7. Code sessions on a separate VM, network `none`, not root.
8. Feature switches reviewed; unneeded ones off.
9. **Activity** reviewed for failed sign-ins; **Published links** reviewed for public links.
10. The server, its images and its dependencies kept up to date.
