---
id: admin-code
group: Bots and models
title: Code sessions
---

A **code session** is a Docker container for one conversation. People run commands there, and so do bots with the Code skill. A live session page shows the report, the changes and every command. This is the most powerful feature in the Lounge, so set it up carefully.

{{shot:admin-code|Admin → Code sessions.}}

## Before you start: where Docker runs

Access to Docker is **root-level access to its machine**. Choose in this order of safety:

1. **A separate Docker host or VM** reached over `tcp://…:2376`, with a folder of TLS client certificates. `docker/code-vm/setup-docker-tls.sh` sets up the VM's side and makes that folder; see the README's *Code sessions on a separate VM*. Recommended.
2. **Rootless Docker** on the Lounge's machine.
3. `unix:///var/run/docker.sock`: simplest, but **whoever controls the Lounge controls that machine**.

With Docker Compose, the `code` profile starts a Docker-in-Docker engine (`COMPOSE_PROFILES=auto,code`). It has to run **privileged**, so it's **no boundary against the Lounge's machine**: the Lounge holds the engine's API, so, as with option 3, whoever controls the Lounge controls that machine; and someone who breaks out of a session and then out of the engine's container is root there. It keeps sessions away from your other containers and the machine's own Docker, but for a real boundary use a separate VM. The engine is on networks of its own: sessions, and the step that clones a repository, can't reach the Lounge's database or anything else in the stack, and can't reach each other's containers. With `bridge` they still reach the internet and your LAN.

## Setting it up (Admin → Code sessions)

1. **Docker address**: as above. Press **Check Docker**.
2. **Images**: the list people pick from when they start a session, like *Go 1.20* (`golang:1.20`) and *Python 3.12* (`python:3.12-bookworm`).
   - Each has a **name people see** and the **image**. One is the **default**.
   - **Only for some groups** keeps an image for those groups; admins can use every image.
   - People pick from this list only; they can't type an image of their own.
   - Each needs `sh`, coreutils and `git` (the first default is `node:22-bookworm`). Put the tools in the image: with network `none`, sessions can't install them.
   - **Check Docker** shows which are downloaded; **Download** fetches one (save first).
3. **Runs as**: a numeric user, **never root** (default `1000:1000`).
4. **Network**:
   - `none` (**recommended**): commands get no network at all.
   - `bridge`: lets them install packages and reach the internet **and your LAN**.
   - Cloning a repository uses its own network setting, only for that step.
5. **Runtime** (optional): `runsc` (gVisor) for a stronger boundary between containers and the host.
6. **Limits**: memory, CPUs, processes, the longest command, pausing after it's unused, and how many sessions run at once.
7. **Who can start sessions**: admins, **Admins and these groups**, or everyone. This only limits **starting** one: everyone in the conversation can use it (see *Privacy and security*).
8. Tick **Turn on code sessions** and **Save** (asks for your password). Also turn on **Settings → Code sessions**.

## Running sessions

- **Admin → Code sessions → Sessions** lists every session, with its conversation, its image, who started it, and **Pause** and **Delete**.
- A session keeps its image when you change the list or the default. Whoever started it, and admins, can move it to another image with **⋯ → Change image…** in the Code panel: the files in `/workspace` stay, anything installed elsewhere goes.
- Deleting removes the container, workspace and log.
- Sessions of deleted conversations are removed by themselves.

## Permission modes and undo

- Each session has a mode for what bots may do without asking: **Ask every time**, **Accept edits** (the default: file changes go ahead, commands that might change things wait), **Plan** (read-only) or **Full auto**. Whoever started the session, and admins, change it in the Code panel.
- Requests wait up to **15 minutes** for someone in the conversation to allow or deny them. **Allow for this session** (starter and admins only) allows a command's programs from then on.
- Bots' file changes are saved first, so they can be undone (**Changes** tab). Snapshots take up to **256 MB** per session in the media folder and go with the session. **Commands' changes aren't covered**: keep sessions in **Ask every time** or **Accept edits** unless you trust the bot and the sandbox.

## Projects from a .zip

People can start a session from a `.zip`, or upload one into a running session (**⋯ → Upload a .zip…**). The server keeps the upload in a private temporary file only while reading it, and puts its files through the same checks as a folder upload: names cleaned and kept inside `/workspace`, no links or devices, no folder on the way that leads outside, at most 50 MB a file, 300 MB and 20,000 files in all (reading stops at the limits, whatever sizes the zip claims), and encrypted entries skipped. A `.git` folder in it is kept (git then runs only inside the container). Before an upload replaces files in a running session, the workspace is saved in git under `refs/lounge/before-upload-…` without touching the branch, so it can be undone. Uploads count towards the same per-person limit as folder uploads.

## Privacy and security

- **Isolate the Docker host**: a separate VM, with nothing else valuable on it, and no route to sensitive parts of your network.
- **Network `none`** unless people really need to install packages. With `bridge`, a session can reach anything the Docker host can, including your LAN.
- **Sessions can't reach each other's containers** on `bridge`: the Compose engine runs with `--icc=false`, and `setup-docker-tls.sh` sets `"icc": false` on a VM (running it again, as for renewing, adds it to a VM set up before). On another engine of your own (rootless Docker, say), set `"icc": false` in its `daemon.json`.
- **Sessions can't reach the Lounge directly**: the Compose engine won't route them onto its network with the Lounge, so they can't get around Caddy or a port published on 127.0.0.1 only. With `bridge`, they still reach the Lounge's published ports like any machine on your network. An engine on a separate VM never had that path. If the Lounge and Docker share a machine without Compose, have the Lounge listen on `127.0.0.1` behind your reverse proxy: sessions can't reach that machine's 127.0.0.1.
- **Never root.** Keep `Runs as` numeric and non-zero.
- **Limit who can start sessions** to groups who need them.
- **Everyone in the conversation can use its session**: run commands, read, change and download files, undo, answer bots' requests and publish the session page. Only whoever started it, and admins, can pause or delete it, change its image, set the bots' mode, or allow something for the whole session. In a **public room**, that's anyone with an account who joins, including people who can't start sessions, and they see everything that ran before. Ask people to start sessions in private rooms and direct chats.
- **Git tokens** people paste for private repositories are used once and not saved, but command output can still print secrets: published session pages show it.
- Keep images updated; list images from trusted publishers only. Pin a version (`python:3.12-bookworm`, not `python:latest`) so everyone gets what you checked.

## Troubleshooting

- **Check Docker fails.** Wrong address, certificates not readable by the Lounge, or the VM's firewall blocks 2376.
- **Image download is slow.** Large images take a while the first time; later sessions reuse it.
- **"Too many sessions".** The limit on sessions at once is reached; pause or delete unused ones, or raise it.
- **Commands can't install packages.** Network is `none`. Use an image with the tools preinstalled (safer), or switch to `bridge`.
- **Someone can't pick an image.** It's only for some groups, and they aren't in one. Someone offered no image at all can't start sessions.
- **A session won't start in an image, or chown fails.** The image's entrypoint must run the command it's given (`alpine/git`'s is `git`).
