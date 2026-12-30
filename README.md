# lounge-mcp-server

A dependency-free Go MCP server, a handler map for dispatch,
prompt templates, pluggable tools (sync and async),
session memory with embeddings, and switchable LLM backends — served over
stdio or HTTP. On top of that it adds a [chatbot backend](#chatbot-backend)
(multiple bots, e.g. Llama via Ollama, chatting with multiple people, with tool
calling and history in MySQL) and the [Lounge](#lounge-web-ui), a web chat UI
with rooms, direct conversations and persona profiles.

![The Lounge: a public room with two people and three bots](docs/lounge.png)

It also speaks **standard MCP** (`initialize`, `tools/list`, `tools/call`,
`prompts/list`, `prompts/get`, `ping`), so Claude Desktop, Claude Code and other
MCP clients can connect to it over stdio.

The only dependency is the MySQL driver (`go-sql-driver/mysql`), used only when
a MySQL DSN is configured. The web UI is plain HTML/CSS/JS embedded in the
binary, with its fonts bundled, so there's no build step and no CDN. Go 1.27+.

It's free software under the [GNU GPL, version 3 or later](#license).

## Quick start

```bash
go build -o bin/mcp-server ./cmd/mcp-server
go test ./...

# Article-style request over stdin (one JSON message per line)
echo '{"id":"req-001","method":"runPrompt","params":{"prompt":"summarize","input":"This is a long passage..."}}' \
  | ./bin/mcp-server

# HTTP mode: the first start writes an API key to ./mcp-api-key
./bin/mcp-server -mode http -addr 127.0.0.1:8080
curl -s localhost:8080/mcp -H "Authorization: Bearer $(cat mcp-api-key)" -H 'Content-Type: application/json' \
  -d '{"id":1,"method":"callTool","params":{"tool":"echo","args":["hi"]}}'
```

With no API keys the default model is `echo`, which returns the rendered
prompt — handy for testing templates. Set a key to use a real model:

| Model    | Env vars                                                   |
|----------|------------------------------------------------------------|
| `claude` | `ANTHROPIC_API_KEY`, `ANTHROPIC_MODEL` (default `claude-sonnet-5-5`) |
| `openai` | `OPENAI_API_KEY`, `OPENAI_MODEL`, `OPENAI_BASE_URL`         |
| `ollama` | `OLLAMA_HOST` (its address), `OLLAMA_MODEL`; or `MCP_OLLAMA=1` / `-ollama` for Ollama on this computer (`http://localhost:11434`). Without either there's no `ollama` backend |
| `echo`   | always available                                           |

Default is `claude` if its key is set, else `openai`, else `echo`. Override with `-model`.

## Flags

| Flag | Default | |
|---|---|---|
| `-mode` | `stdio` | `stdio` or `http` |
| `-version` | — | Print the version and exit (see [Versions](#versions)) |
| `-addr` | `127.0.0.1:8080` | HTTP listen address |
| `-prompts` | `prompts` | Template directory; falls back to the built-in prompts if missing |
| `-tools` | — | JSON file of allowlisted shell tools (see `examples/tools.json`) |
| `-memory-file` | — | Persist memory to a JSON file (otherwise in-memory only) |
| `-memory-dsn` | `$MCP_MEMORY_DSN` | Store memory and chat history in MySQL/MariaDB (see [Memory](#memory)) |
| `-memory-migrate` | true | Create the MySQL tables if they don't exist |
| `-model` | best available | Default model |
| `-ollama` | off | Add an `ollama` provider for Ollama on this computer (also `MCP_OLLAMA=1`; `OLLAMA_HOST` adds it at that address) |
| `-bots` | — | JSON file of chat bots to create/update at startup (see `examples/bots.json`) |
| `-timeout` | `5m` | Per-request timeout |
| `-quiet` | false | Disable request logs (logs always go to stderr) |
| `-media-dir` | `media` | Folder for generated pictures and spoken audio; empty turns both off |
| `-image-backends` | — | JSON file of Stable Diffusion generators to create/update at startup (see `examples/image-backends.json`) |
| `-tts-backends` | — | JSON file of voice servers (Silero, VibeVoice) to create/update at startup (see `examples/tts-backends.json`) |
| `-ui` | true | Serve the Lounge web UI at `/` (http mode) |
| `-signup` | true | Let anyone create a Lounge account (the default; admins can change it under Settings) |
| `-admins` | first account | Comma-separated Lounge usernames with admin rights |
| `-video-backends` | — | JSON file of ComfyUI video generators to create/update at startup (see `examples/video-backends.json`) |
| `-stt-backends` | — | JSON file of Whisper speech recognition servers to create/update at startup (see `examples/stt-backends.json`) |
| `-tls-auto` | false | Serve HTTPS with a certificate from a private Lounge CA made for your network (see [HTTPS](#https)) |
| `-tls-dir` | `tls` | Where `-tls-auto` keeps its CA and certificate |
| `-tls-hosts` | — | Extra names or addresses for the `-tls-auto` certificate (this machine's own are always included) |
| `-tls-cert`, `-tls-key` | — | Serve HTTPS with your own certificate (PEM, full chain). Reloaded when the files change |
| `-preview-addr` | — | Also listen here for previews of bots' websites, so they get their own origin (e.g. `:8444`; recommended, see [Files and projects](#files-and-projects)) |
| `-preview-url` | — | The previews' address when it isn't this host on `-preview-addr`'s port, e.g. `https://preview.lounge.lan` (a subdomain pointing at this server, or a proxy) |
| `-http-redirect` | — | Also listen with plain HTTP on this address and redirect to HTTPS (e.g. `:80`) |
| `-secure-cookies` | false | Mark session cookies `Secure` (automatic with HTTPS) |
| `-api-key` | `$MCP_API_KEY` | Bearer token `/mcp` requires (24+ characters). Without it, one is made and kept in `-api-key-file` |
| `-api-key-file` | `mcp-api-key` | Where the generated `/mcp` key is kept (created on first start, mode 0600) |
| `-session-key-file` | `lounge-session-key` | Key that signs Lounge sign-ins when `$MCP_SESSION_SECRET` isn't set (created on first start, mode 0600). Servers sharing one database need the same file; losing it only signs everyone out |
| `-secret-key-file` | `lounge-secret-key` | Key that encrypts saved API keys and passwords when `$MCP_SECRET_KEY` isn't set (created on first start in http mode, mode 0600). **Back it up with the database** |
| `-allowed-hosts` | — | Extra host names the server answers to, e.g. `lounge.example.com,*.lan` (IP addresses, `localhost` and this machine's name always work; `*` allows any). Blocks DNS-rebinding attacks |
| `-trusted-proxy` | — | Reverse proxies (addresses or CIDR ranges) whose `X-Forwarded-For`/`-Proto` headers are believed. Also allows plain HTTP behind them |
| `-insecure-http` | false | Allow plain HTTP on a network address. Without it (or HTTPS, or `-trusted-proxy`), the server refuses to start on one |
| `-activity-log` | `activity.jsonl` in `-data-dir` | The admins' activity log (sign-ins and changes); `off` for none. See [Signed-in devices and the activity log](#signed-in-devices-and-the-activity-log) |
| `-push-contact` | the email sender | Contact push services get with notifications: `mailto:you@example.com` or an https URL |
| `-mcp-stdio` | false | Let admins add MCP servers that are programs this server starts (they run with its rights). See [Bots that use other MCP servers](#bots-that-use-other-mcp-servers) |
| `-test-copy` | false | Run as a test copy (e.g. of a restored backup, to look around): it sends no emails or push notifications, makes no scheduled posts or automatic backups, deletes nothing by auto-delete, and shows a "Test copy" banner, so it can't reach the real people in its data |

Lounge sign-ins survive restarts by themselves: they're signed with their
own key, kept in `lounge-session-key` (made on first start), not with the
secret key that encrypts saved API keys, so one leaked key isn't both. And a
signed cookie isn't enough by itself: every sign-in also carries the
account's random session epoch and the id of its device record, which live
only in the database, so even someone with the signing key can't sign in as
anyone without also reading the database. (Servers before 0.54.1 derived the
signing key from the secret key, and accepted cookies without those; after
upgrading, everyone signs in once more.)
Environment: `MCP_SESSION_SECRET` (32+ characters), if set, is used instead
of the file (say, to sign everyone out by changing it, or to share sign-ins
between servers). If the file can't be written, the key is derived from the
secret key, as before, and the log says so.
`MCP_SECRET_KEY` (32+ characters) encrypts saved API keys and passwords
instead of `-secret-key-file`. See [Security](#security) for what to keep safe.

## Versions

Every merge to `main` is a release: the [release workflow](.github/workflows/release.yml)
tags it `vX.Y.Z` and publishes a GitHub release listing the pull requests in
it. That's the next patch version, unless the pull request has the label
`release:minor` or `release:major`. It also publishes the release's
container image (see [Published images](#running-with-docker-compose)).

The server takes its version from those tags when it's built, so nothing is
edited by hand. `mcp-server -version` prints it, and the admin dashboard and
the `lounge_build_info` metric show it:

| Built from | Version |
|---|---|
| A tagged commit | `0.69.2` |
| A later commit | `0.69.3-dev+58ce08b` (the next version, and the commit) |
| Uncommitted changes | `0.69.2+dirty` |
| A source download from GitHub (zip or tarball) | `0.69.2`, as for a checkout |
| No git checkout, or no tags (a shallow clone), and not GitHub's download | `dev` |

`go build` reads the tags itself. Docker builds do too (`git describe`, so the
build context includes `.git`). GitHub's source downloads have no `.git`, but
GitHub fills in `cmd/mcp-server/archive-version.txt` with the tag and commit
when it makes them, and the server reads that instead. Otherwise (a copy
without `.git`), the Docker build warns, and you can set the version yourself:
`docker compose build --build-arg LOUNGE_VERSION=0.70.0`, or
`go build -ldflags "-X main.versionOverride=0.70.0" ./cmd/mcp-server`.

## Downloads

Every release on the [Releases page](https://github.com/pcmerc/lounge-mcp-server/releases) has the program for
Linux, macOS and Windows, on Intel/AMD (`amd64`) and ARM (`arm64`, e.g. Apple
Silicon): `lounge-<version>-<system>-<cpu>.tar.gz` (`.zip` for Windows). Each
holds `mcp-server` (`mcp-server.exe`), this README, `LICENSE` (the GNU GPL,
version 3 or later) and `licenses/`. No Go or Docker needed.

Check a download against `SHA256SUMS`, or that GitHub built it from this
repository (with the [GitHub CLI](https://cli.github.com)):

```bash
sha256sum -c SHA256SUMS --ignore-missing
```

```bash
gh attestation verify lounge-0.70.0-linux-amd64.tar.gz -R pcmerc/lounge-mcp-server
```

The programs aren't signed, so the first start asks:

- **macOS** blocks a downloaded program that isn't signed. Allow it under
  *System Settings → Privacy & Security → Open Anyway*, or remove the
  download mark: `xattr -d com.apple.quarantine mcp-server`.
- **Windows** SmartScreen warns: *More info → Run anyway*.

Run it from a folder of its own: keys, the data folder and certificates are
made next to it on the first start. With the Lounge's own HTTPS certificate,
as the Docker setup has by default:

```bash
./mcp-server -mode http -addr :8443 -tls-auto -preview-addr :8444 -data-dir data
```

Then open the setup link it prints (`…/#setup=…`) and create the first
account, which is the admin; see [HTTPS](#https) for having your devices
trust its certificate. All flags
are under [Flags](#flags). Upgrade by replacing the program and starting it
again.

The Docker image includes a few programs the download leaves to you. Without
them, the rest works and these turn themselves off:

| Feature | Needs |
|---|---|
| Reading PDFs and scanned pages | Poppler (`pdftotext`, `pdftoppm`): `brew install poppler`, `apt install poppler-utils`, or on Windows a Poppler build on `PATH` |
| iPhone (HEIC) photos | `heif-convert` (libheif) or ImageMagick |
| Code sessions | A Docker engine (see [Lounge Code](#lounge-code-code-sessions)) |

The tests run on Linux, macOS and Windows; day-to-day use has been on Linux
and Docker.

## Running with Docker Compose

`docker-compose.yml` runs the Lounge, its MySQL database and, depending on
how people reach it, Caddy and a Docker engine for code sessions. The image
is built from the `Dockerfile` here (a static Go binary on Alpine, running as
an unprivileged user with a read-only filesystem and no Linux capabilities).

```bash
cp .env.example .env     # set MYSQL_ROOT_PASSWORD and MYSQL_PASSWORD (openssl rand -hex 24)
docker compose up -d --build
docker compose logs lounge | grep setup=   # the one-time link to make the first (admin) account
```

Compose refuses to start without the two passwords. `.env` is in
`.gitignore` and `.dockerignore`.

**Published images.** Every release is also an image for amd64 and arm64 at
`ghcr.io/pcmerc/lounge-mcp-server`, tagged with its version (`0.69.2`), its
minor version (`0.69`, which follows fixes) and `latest`. To run one instead
of building, set `LOUNGE_IMAGE=ghcr.io/pcmerc/lounge-mcp-server:0.69` in
`.env`, then `docker compose pull && docker compose up -d` (no `--build`,
which would build this folder under that name).

**Pick how people reach it** with `COMPOSE_PROFILES` in `.env`:

| Profile | Address | HTTPS | Ports on this machine |
|---|---|---|---|
| `auto` (default) | `https://<host>:8443` | The Lounge's own certificate authority (`-tls-auto`); each device trusts it once, from `https://<host>:8443/lounge-ca.crt` (see [HTTPS](#https)). Put the names and addresses people use in `LOUNGE_HOSTS` | 8443, 8444 (previews of bots' websites, on their own origin), 8080 (redirects to HTTPS) |
| `proxy` | `https://LOUNGE_DOMAIN` | Caddy, with Let's Encrypt certificates. The domain must point here, with 80 and 443 reachable | 80, 443 (Caddy); the Lounge itself isn't published |
| `local` | `http://127.0.0.1:8080` | None: this machine only. The microphone, passkeys and encrypted chats need HTTPS, so they won't work from other devices | 8080 on 127.0.0.1 |

The setup link in the log names the Lounge's own address; open it at the
address you use (`https://LOUNGE_DOMAIN/#setup=…` behind Caddy).

In `proxy`, the Lounge trusts `X-Forwarded-For` only from Caddy's fixed
address (172.29.0.10 on the `lounge` network, subnet 172.29.0.0/24; change
both in `docker-compose.yml` if that clashes with a network you have), marks
cookies `Secure`, and ties passkeys to `https://LOUNGE_DOMAIN`. Previews of
bots' websites stay on the same origin there (sandboxed); give them their own
with a second name and `-preview-url` in `LOUNGE_ARGS` if you like.

**What's kept where** (named volumes): `lounge-data` holds the keys
(`/data/keys`: secret key, session key, `/mcp` key), people's files, backups
and the certificate authority; `mysql-data` the database. Back up both, and
keep the secret key with the database backups (see
[Security](#security)). `docker compose down` keeps them; `down -v` deletes
them.

**Models on this machine:** the container reaches the host as
`host.docker.internal` (e.g. Ollama at `http://host.docker.internal:11434`;
Ollama must listen on more than 127.0.0.1, e.g. `OLLAMA_HOST=0.0.0.0`).

**Code sessions** (add `code`, e.g. `COMPOSE_PROFILES=auto,code`): a
Docker-in-Docker engine (`docker` service) just for sessions, so they never
touch this machine's Docker and the Lounge never gets its socket. Then in
the Lounge, *Admin → Code sessions*: Docker address `tcp://docker:2376`,
TLS folder `/docker-certs`. The engine makes its own certificates: its CA
and server keys stay in its own volume, and only the client certificate is
shared, read-only, with the Lounge. If the Lounge's log says it can't read
`/docker-certs/key.pem`, run `docker compose exec docker chmod 0644
/certs/client/key.pem` once.

The engine has networks of its own. The Lounge reaches it on `code-engine`,
which has nothing else on it, and sessions go out through `code-net`. So
sessions, and the step that clones a repository, can't reach MySQL or
anything else in the stack. The engine also runs with `--icc=false`, so
sessions on `bridge` can't reach each other's containers. And before the
engine starts, a routing rule keeps sessions off `code-engine`, so they
can't reach the Lounge directly, around Caddy or a port published on
127.0.0.1 only (its log says `lounge: code sessions can't reach …` for the
network it closes). With network `bridge` they still reach the internet and
your LAN, and the Lounge's published ports the way any machine on your
network does. An engine on a separate VM never had that direct path.

> **Know the trade-off.** Docker-in-Docker has to run `privileged`, and a
> privileged container is not a security boundary against this machine:
> someone who breaks out of a code session and then out of the engine's
> container is root here. And the Lounge holds the engine's API, so whoever
> takes over the Lounge's process can start a privileged container there
> and take this machine without breaking out of anything, as with the local
> Docker socket. It keeps sessions away from your other containers and your
> Docker socket, but only turn `code` on if you trust the people who can use
> code sessions: those allowed to start them (*Admin → Code sessions → Who
> can start sessions*) and everyone in their conversations (see *Who can use
> a session* under [Lounge Code](#lounge-code-code-sessions)). Consider gVisor
> (`runsc`) as the runtime, or [a separate VM](#code-sessions-on-a-separate-vm)
> for the engine, for anything more.

### Code sessions on a separate VM

The safer way to run code sessions: their Docker engine on a VM of its own
(a Proxmox, Hyper-V, VMware or cloud VM, or a spare machine), so escaping a
session lands on that VM, not on the machine with the Lounge and its data.
The Lounge reaches the VM's Docker over the network, with mutual TLS: the
engine accepts only the Lounge's client certificate, and the Lounge checks
the engine's.

1. **On the VM** (Linux with [Docker Engine](https://docs.docker.com/engine/install/)
   installed; nothing else of yours on it), as root:

   ```bash
   sudo ./setup-docker-tls.sh --name codevm.lan --ip 192.168.1.50 --allow 192.168.1.20
   ```

   `--ip` is the VM's address (Docker listens there only, on port 2376),
   `--name` a name for it, `--allow` the Lounge host's address (with `ufw`,
   port 2376 is then closed to everyone else; otherwise do that in your
   firewall). It makes a certificate authority (its key stays on the VM,
   readable only by root), a certificate for the engine, and a client bundle
   for the Lounge in `./lounge-client-certs` (`ca.pem`, `cert.pem`,
   `key.pem`), sets `/etc/docker/daemon.json` (merging with `jq` if you
   already have one, after a backup) and restarts Docker. It also sets
   `"icc": false`, so sessions on `bridge` can't reach each other's
   containers (an `icc` you've set already is kept).

2. **Copy the bundle** to the Lounge host and delete it from the VM:

   ```bash
   scp -r lounge-client-certs lounge-host:~/lounge-mcp-server/code-vm-certs
   rm -rf lounge-client-certs
   ```

3. **On the Lounge host:**
   - With Docker Compose: in `.env`, `CODE_ENGINE_CERTS=./code-vm-certs`
     (and leave `code` out of `COMPOSE_PROFILES`), then
     `sudo chown -R 10001 code-vm-certs && chmod 700 code-vm-certs` (the
     Lounge's user in the container) and `docker compose up -d`. The folder
     is mounted read-only at `/docker-certs`.
   - Without containers: keep the folder readable only by the Lounge's user
     (`chmod 700`, `chmod 600 key.pem`).

4. **In the Lounge:** *Admin → Code sessions*: Docker address
   `tcp://192.168.1.50:2376` (or the name), TLS folder `/docker-certs` (or the
   folder's path without containers), then **Check Docker**.

Renewing (the certificates last 825 days, `--days` to change): run the
script again on the VM; it keeps the CA and makes a new engine certificate
and client bundle (and adds `"icc": false` if a VM set up by an older
version doesn't have it). Copy the bundle over as before. To shut the Lounge out,
delete `/etc/docker/tls` on the VM and run the script again (a new CA).

Make the VM worth the effort: keep it for sessions only, update it, and
consider [gVisor](https://gvisor.dev/docs/user_guide/install/) on it (then
*Admin → Code sessions → Runtime* `runsc`). `--certs-only` makes the
certificates into `--out` without changing anything, to look first.

**Updating:** `git pull` (or unzip the new version), then
`docker compose up -d --build`. **Extra flags:** `LOUNGE_ARGS` in `.env`
(e.g. `-backup-every 12h`).

## Protocol

Requests are JSON-RPC 2.0 shaped. The article's bare form
(`{"id","method","params"}`) also works. Requests without an `id` are
notifications and get no reply. Over stdio, requests run concurrently, so match
responses by `id`.

### Article methods

| Method | Params | Returns |
|---|---|---|
| `runPrompt` | `prompt`, `input`, any template vars (top-level or in `vars`), `session_id`, `model`, `memory_query`, `memory_limit`, `no_memory`, `remember` (default true), `dry_run` | `output`, `model`, `memory_used` (or `rendered` if `dry_run`) |
| `callTool` | `tool`, `args` (string array) | `output` |
| `callToolAsync` | `tool`, `args` | `job_id`, `status: "running"` |
| `getToolResult` | `job_id` | job with `status` `running` / `done` / `failed`, `output`, `error` |
| `addMemory` | `session_id`, `content`, `tags`, `metadata` | the stored item |
| `getMemory` | `session_id`, `tags`, `limit` | newest-first `items` |
| `searchMemory` | `session_id`, `query`, `tags`, `limit` | ranked `items` with `score` |
| `listPrompts` / `listTools` / `listModels` | — | catalogs |

**Sessions.** With a `session_id`, `runPrompt` retrieves the most relevant
memories into `{{.memory}}`, and stores the input and output afterwards.
Passing `model` with a `session_id` sets that session's model for later calls.

### Standard MCP methods

`initialize`, `ping`, `tools/list`, `tools/call`, `prompts/list`, `prompts/get`.
Registry tools take `{"args": [...]}`. Two extra tools, `memory_add` and
`memory_search`, expose session memory with structured arguments.
`prompts/get` renders a template without calling a model, so the client's own
model answers it.

## Chatbot backend

Define bots, start conversations between any mix of people and bots, and keep
the whole history in the database. Your app (web, Slack, Discord, CLI...)
sends messages over the HTTP endpoint; the server stores them, decides which
bot replies, builds the context, runs any tool calls, and stores the reply.

### Run it with Llama

```bash
ollama pull llama3.1:8b                       # a tool-capable Llama
export MCP_MEMORY_DSN='mcp:mcp@tcp(127.0.0.1:3306)/mcp'   # keep history in MySQL
./bin/mcp-server -mode http -bots examples/bots.json
```

```bash
c() { curl -s localhost:8080/mcp -H "Authorization: Bearer $(cat mcp-api-key)" -H 'Content-Type: application/json' -d "$1"; }

c '{"id":1,"method":"createConversation","params":{"title":"Planning",
    "users":[{"id":"ann","name":"Ann"}], "bots":["llama","critic"]}}'
# -> {"result":{"id":"<conv>", ...}}

c '{"id":2,"method":"sendMessage","params":{"conversation_id":"<conv>",
    "user":{"id":"ann","name":"Ann"}, "content":"@llama what time is it?"}}'
# -> {"result":{"message":{...}, "replies":[{"author_id":"llama","content":"It's 12:04 PM..."}]}}
```

Without `MCP_MEMORY_DSN`, chats are kept in process memory and lost on restart.

### Bots

A bot is a name plus a backend and model, so several bots can run on
different models (or the same Llama with different personas):

```json
{
  "name": "llama", "display_name": "Llama",
  "backend": "ollama", "model": "llama3.1:8b",
  "system_prompt": "You are Llama, a concise assistant.",
  "temperature": 0.7,
  "tools": ["current_time", "memory_add", "memory_search"],
  "history_limit": 30,
  "recall": 5, "recall_scope": "user",
  "max_tool_rounds": 5
}
```

| Field | Meaning |
|---|---|
| `backend` | `ollama`, `openai`, `claude` or `echo`. The `openai` backend also works with any OpenAI-compatible server (vLLM, llama.cpp server, LM Studio, Groq) via `OPENAI_BASE_URL`, which is another way to serve Llama. |
| `model` | Backend model id; defaults to the backend's env var setting |
| `tools` | Allowlist: any registered tool, plus `memory_add` / `memory_search` |
| `history_limit` | Recent messages sent as context (default 30) |
| `recall`, `recall_scope` | Also pull up to N relevant *older* messages: from this conversation (`conversation`, default) or, with `user`, the speaking person's own messages from their other conversations. `user` only applies in that person's direct conversation with the bot; anywhere else it would carry private messages into a conversation others can read, so it acts as `conversation` |
| `max_tool_rounds` | Tool-call rounds per reply before the bot must answer (default 5) |
| `access` | Who can use it: leave out for everyone, or `{"restricted": true, "users": ["bo"], "groups": ["family"]}` (see [Who can use a bot](#who-can-use-a-bot)) |

Create bots with `createBot` (create or replace), or list them in a file passed
with `-bots`; that file is applied on every start, so it wins over API edits to
the same bot names. (A bot's `access`, like its picture, is kept from the
Lounge unless the file sets one.)

### A bot from a description

In the Lounge, **Create a bot** starts with **Start from a description**:
describe the bot in a sentence or two ("a cheerful Italian chef who teaches
simple home cooking") and press **Fill in from description**. The model
chosen under **Model** writes its handle, display name, bio, persona, traits,
emoji, colour, appearance (for pictures) and a line of reply instructions,
and the form fills in. Nothing is saved until **Create bot**, so check it
over, change anything, or **Try again** for another take. If the model isn't
set to a real one (the `echo` backend), the first other backend is used.
Each person can do this 30 times an hour; the handle is made unique.

Small models sometimes name or shape fields their own way (a persona as a
list of parts, `personality` instead of `persona`); those are read too, and if
the persona is still missing, the model is asked for just the persona.

**Picking a model.** In the bot editor, **Model** is a drop-down of the models
the backend has right now: for Ollama, every model pulled on that machine,
with its size (e.g. `qwen3:14b (14.8B · Q4_K_M · 9.3 GB)`); for
OpenAI-compatible servers and Anthropic, their model list. **↻** asks again
(after `ollama pull`, say); lists are otherwise kept for 30 seconds.
**Other…** lets you type any name, and a bot's current model stays listed
even if the backend no longer has it. The same picker is used for your stand-in's
model in **Auto replies**.

New bots start with every tool switched off: tick the ones the bot needs
(for example `current_time`, or `memory_add` and `memory_search` to remember
things across conversations). Only models that support tool calling use them.

### Who can use a bot

Every bot is for everyone unless it's limited. In the bot's settings, under
**Who can use it**, choose **Only the people and groups I pick** and tick
them. Then only those people, members of those groups, the bot's maker and
admins can:

- see it in the bot directory and pickers, and @mention it,
- open a direct conversation with it, add it to rooms, or make it reply.

In a room it's already in, others still see what it says (with its name and
picture), but it doesn't answer them, and they're told so. A direct
conversation with a bot that stops being shared drops out of that person's
list. Bots people make for themselves start out private (only them and
admins); they can share them with everyone or with named people.

**Groups** (Admin → **Groups**) are named sets of people, for sharing bots
with several people at once; only admins make them and share bots with them.
Deleting a group takes it off bots; deleting an account takes the person off
groups and bots' lists. Making and changing groups asks admins for their
password again, like other changes to who can do what.

### Who replies

When someone calls `sendMessage`:

1. `"bot": "name"` → that bot replies (and joins the conversation if needed).
2. Otherwise every bot `@mentioned` in the message replies, in order.
3. Otherwise, if the conversation has exactly one bot, it replies.
4. Otherwise the message is stored with no reply and a `note` explaining why.

`"reply": false` just posts the message. People join a conversation simply by
posting to it. `botTurn` makes a bot speak next with no new message, so you can
let two bots talk by alternating `botTurn` calls.

### What a bot sees

- Its system prompt, plus a roster line in group chats ("Other participants: Ann (person), Critic (bot)...").
- The last `history_limit` messages: its own as `assistant`, everyone else's as
  `user`, prefixed with the speaker's name when more than one other participant is present.
- Optionally, recalled older messages added to the system prompt.

Tool calls and results are stored as `tool_call` / `tool_result` messages for
auditing, but only the final replies are replayed in later turns, which keeps
context small and works across backends. Bots' `memory_*` tools are scoped to
the conversation (memory session `chat:<conversation id>`), so a bot can't read
notes from other people's conversations.

### Chat methods

| Method | Params | Returns |
|---|---|---|
| `createBot` | bot fields (above) | the bot |
| `getBot` / `deleteBot` | `name` | bot / confirmation |
| `listBots` | — | `bots` |
| `createConversation` | `kind` (`group` or `room`), `visibility` (`private` or `public`), `title`, `description`, `created_by`, `users` `[{id,name}]`, `bots` `[names]`, `metadata` | conversation with `participants` |
| `openDirect` | `a`, `b` (each `{kind,id}`, user or bot) | the one direct conversation between them, created on first use |
| `listRooms` | `limit`, `before` | public rooms, newest activity first |
| `getConversation` / `deleteConversation` | `conversation_id` | conversation / confirmation (deletes its messages and the notes bots saved in it, and tells live viewers) |
| `listConversations` | `user_id` or `bot`, `limit`, `before` (timestamp cursor) | newest-first `conversations`, `next_before` |
| `addParticipant` | `conversation_id`, `user` `{id,name}` or `bot`, `by` (who added them) | conversation; posts "X joined" / "Y added X" |
| `leaveConversation` | `conversation_id`, `user_id` or `bot`, `by` | posts "X left" / "X was removed by Y" |
| `sendMessage` | `conversation_id`, `user` `{id,name}`, `content`, `bot`, `reply`, `async` | `message`, `replies`, `note` |
| `botTurn` | `conversation_id`, `bot` | the bot's message |
| `getMessages` | `conversation_id`, `limit`, `before_seq` or `after_seq` (cursors), `include_tools` | oldest-first `messages`, `next_before_seq` |
| `deleteMessage` | `conversation_id`, `message_id` | `deleted` (ids): the message, plus the tool calls a bot reply made; its pictures, clips and audio go too |
| `stopReplies` | `conversation_id`, `bot` (empty = all), `by` (name for the note) | `stopped` (count): bot replies in progress, and ones waiting their turn |
| `listAutoReplies` | `conversation_id` | `auto_replies`: each participant's auto-reply setting |
| `setAutoReply` | `conversation_id`, `kind` (`bot`/`user`), `id`, `enabled`, `often`, `delay_min`, `delay_max`, `quiet_minutes`, `max_per_hour`; people also `backend`, `model`, `instructions` | the setting |
| `draftReply` | `conversation_id`, `user_id`, `prompt` (what it should say; optional), `backend`, `model` | `text`, `backend`, `model` (a suggested next message; nothing is posted) |
| `stopPicture` | `conversation_id`, `user_id`, `by` | `stopped` (count): that person's picture in progress |
| `searchMessages` | `query` plus `conversation_id`, `user_id` or `bot` | ranked `messages` with `score` |
| `createUser` / `updateUser` | `id`, `display_name`, profile fields | the user |
| `getUser` / `listUsers` | `id` / `limit` | user(s) with profiles |
| `generateImage` | `conversation_id`, `user` `{id,name}`, `prompt`, `negative_prompt`, `shape` (`square`/`portrait`/`landscape`), `backend`, `async` | the picture message (or `{"queued":true}`) |
| `listImageBackends` | — | generators (passwords never returned; `has_password` instead) |
| `saveImageBackend` / `deleteImageBackend` | generator fields / `name` | the generator / confirmation |
| `probeImageBackend` | generator fields, `rescan` (look for new checkpoint files first) | `ok`, `checkpoints`, `samplers`, `loaded`, `rescanned` (or `error`) |
| `listTTSBackends` / `saveTTSBackend` / `deleteTTSBackend` | — / voice server fields / `name` | voice servers / the server / confirmation |
| `probeTTSBackend` | voice server fields | `ok`, `voices` (or `error`) |
| `listVoices` | `backend` | `voices` |
| `speak` | `backend`, `speaker`, `text` | `audio_base64` (WAV), `mime` |
| `speakMessage` | `conversation_id`, `message_id` | the message in its author's voice, `audio_base64` (cached) |

With `"async": true`, `sendMessage` returns as soon as the message is stored;
replies are produced in the background and show up in the history. If one
fails, a notice ("Llama couldn't reply: …") is posted to the conversation.
`include_tools` also returns join/leave notices (`kind: "event"`).

A stopped reply posts nothing; the conversation gets a note ("Ann stopped
Llama's reply."), and a synchronous `sendMessage` returns an error. Stopping
drops the request to the model; Ollama then stops generating.

If a bot fails mid-reply (model down, timeout), `sendMessage` returns an error
whose `data` holds what was already stored, including the user's message.

### Storage

Without MySQL, everything (accounts, bots, conversations, messages, settings,
and the MCP memory) is kept in the **data folder**, `-data-dir` (default
`lounge-data`): `snapshot.json` holds everything as of the last tidy-up, and
`journal.jsonl` each change since, one line each, written to disk before the
change is reported done. Starting up reads the snapshot and replays the
journal (a line cut short by a crash is dropped: that change was never
reported done); once the journal passes 32 MB it's folded into a fresh
snapshot (written to a temporary file and renamed, so a crash never leaves
half a snapshot). It's made for one server with up to a few dozen people:
reads come from memory, changes are written one at a time, and changes
arriving together share one flush to disk (none is reported done before
it's on disk). Read positions (who has read how far) are saved in batches
every few seconds and when the server stops, so a crash can lose only the
last few seconds of them; deleting a conversation or turning read receipts
off removes them at once. Message search looks through the newest 50,000
messages in its scope, and runs a few searches at once (two per person) so
one person can't slow everyone down. A lock stops a
second server from opening the same folder. `-memory-store` keeps everything
in memory only, lost at every restart (for trying things out). In stdio mode
the data folder is used only when `-data-dir` is given, since MCP clients
start stdio servers in folders of their choosing.

With MySQL, chat uses five more tables next to the memory ones (all created
on startup, and upgraded in place from earlier versions): `chat_bots` (config
as JSON), `chat_users` (profiles and Lounge password hashes),
`chat_conversations`, `chat_participants`, and `chat_messages` (with a `seq`
cursor and an embedding for search). Deleting a conversation cascades to its participants and
messages. Your own reporting can query these tables directly.

### Things to know

- **`/mcp` trusts the caller.** It accepts whatever `user.id` it's given, so it's
  for your own apps and services, and it always needs the API key (from
  `-api-key` or the `mcp-api-key` file) with `Content-Type: application/json`.
  Requests from web pages (an `Origin` header) are refused. The Lounge UI has
  its own accounts and checks permissions itself.
- **Model choice matters for tools.** Llama 3.1+ supports tool calling; 8B
  models sometimes call tools when they shouldn't or format arguments badly
  (the bot sees the error and usually recovers). Many local models (MLewd,
  most role-play fine-tunes, older Llama 2/Mistral builds) can't use tools at
  all, and Ollama rejects them with "does not support tools". The server
  handles that: it asks again without tools, remembers not to offer that model
  tools until restart, and posts a one-time note in the conversation. Those
  bots can still make pictures with **In its replies** or **Automatic pictures**.
- **Slow models.** A reply with tool rounds is several model calls. The default
  request timeout is 5 minutes (`-timeout`).
- **One process per database for strict ordering.** Turns in a conversation
  are serialized within a process. Several server processes sharing one
  database work, but two simultaneous turns in the *same* conversation on
  different processes can interleave.
- **No streaming** yet: replies arrive whole.

## Lounge web UI

A browser chat lounge served by the same binary, at `/` in http mode.

```bash
export MCP_MEMORY_DSN='mcp:mcp@tcp(127.0.0.1:3306)/mcp'   # keep chats
./bin/mcp-server -mode http -bots examples/bots.json
# open the setup link the server prints (…/#setup=…) and create the first account: it's the admin
```

**What people can do**

- **Rooms** for groups: public ones anyone can browse, look into and join;
  private ones only members see, and members invite others. Each room has a
  description, and bots in the room read it.
- **Pictures** from Stable Diffusion, made by people or bots (see [Pictures](#pictures-stable-diffusion)).
- **Voices**: messages read aloud with Silero or Microsoft VibeVoice (see [Reading aloud](#reading-aloud-silero-and-vibevoice)).
- **Direct conversations** with one person or one bot. There's exactly one per
  pair, and it can't grow into a group (start a room for that). Either person
  can delete it from **Details → Delete conversation**. That removes it for
  both, along with its messages and any notes bots saved there; messaging
  them again starts a fresh one.
- **@mention** someone to call on them. Typing `@` suggests the room's members.
  In a room with several bots, only the mentioned ones reply. A message that
  names none of them ("Hi everyone") gives each bot a turn, one after another
  in random order: each answers if the message is for everyone or for it, or
  if it has something to add, and otherwise stays quiet (its model replies
  `PASS`, which isn't posted). That's a model call per bot, so with more than
  6 bots you have to @mention. In a direct conversation with a bot, it always
  replies.
- **Code in messages.** Pasted scripts are put in a code block (` ``` `) by
  themselves, so spacing, indentation and blank lines survive, and lines
  starting with `#` or `-` stay code instead of becoming headings and lists.
  **Ctrl+Z** right after a paste makes it plain text; **Ctrl+Shift+V** pastes
  without this. The **</>** button fences the selection (or wraps part of a
  line in backticks), and `/code [language]` sends the rest of the message as
  code. Inside a block, Enter adds a line and Ctrl+Enter sends. Blocks show
  the language, light highlighting and **Copy**, bots' included.
- **Ask a bot to speak** from its profile, to let bots talk to each other.
- **Profiles and personas** for everyone: a profile picture (photo, animated
  GIF, or a looping video clip; see below) or an emoji/letters avatar, colour,
  bio, traits, and a persona. A bot acts out its persona. A person's persona
  ("How bots should see you") is shared with the bots in their conversations,
  so bots can tailor answers to them.
- **Create and edit bots**: model, persona, instructions, tools, how much
  history they read and whether they recall older messages.
- **Search** a conversation or everything you're part of. Live updates show
  new messages and "Llama is thinking…" without refreshing.

**Profile pictures.** In **Your profile** (click your name at the top left) or
the bot editor, click **Upload picture or video…**:

| Kind | Formats | Max size |
|---|---|---|
| Pictures | JPG, PNG, WebP, AVIF | 8 MB |
| Animated | GIF, animated WebP | 8 MB |
| Video | MP4, MOV (H.264), WebM | 20 MB |

**Picture size.** Every profile, people's (**Your profile**) and bots'
(the bot editor), has a **Picture size**: **Small** (36 px, the default),
**Medium** (56 px) or **Large** (88 px; 48 and 64 px on phones). It sets how
big that person's or bot's picture (photo, GIF or clip alike) shows next to
their messages and on their profile, for everyone. A bot's size, like its
picture, survives restarts even when the bot comes from a `-bots` file
(add `"avatar_size": "large"` there to set it from the file).

**Large view.** Click someone's picture next to their messages (or the big
one on their profile) to see it large, up to 720 px. Clips keep looping and
get playback controls, so you can pause them or turn the sound on (they start
muted). Esc, **Close** or a click outside closes it. For people and bots
without a picture, the click opens their profile.

Videos play silently on a loop, like a moving photo, wherever the avatar
appears: messages, the sidebar, member lists and a larger view on the profile.
They only play while on screen, and for people whose system asks for reduced
motion they stay still until hovered. Keep clips short (2–6 seconds) and small
(around 400×400); a 1–2 MB clip loads quickly for everyone. To make one from a
longer video:

```bash
ffmpeg -ss 5 -t 4 -i input.mov -vf "crop='min(iw,ih)':'min(iw,ih)',scale=400:400" \
  -c:v libx264 -pix_fmt yuv420p -an -movflags +faststart avatar.mp4
```

Files are checked by their contents, not their name, so only real pictures
and clips are accepted (no SVG or HTML). iPhone photos in HEIC format need
exporting as JPG first, and iPhone videos recorded in HEVC may not play in
every browser; the ffmpeg command above converts them to H.264. The emoji or
letters still show if a picture can't load. Pictures are stored under
`-media-dir` in `avatars/`, served only to signed-in people, and deleted when
replaced, removed or when the bot is deleted. Uploads that never get saved to
a profile are cleaned up after a day. Pictures set in the Lounge survive
restarts even for bots listed in a `-bots` file.

**Archiving.** Open a conversation's **Members** (or **Details**) panel:

- **Archive** (anyone in the conversation, rooms and direct conversations):
  moves it to a collapsible **Archived** list at the bottom of your sidebar,
  for you only. It stays readable, it shows when there's something new, and
  **Unarchive** puts it back. Posting in it also brings it back.
- **Archive for everyone** (rooms only; the room's creator or an admin, with
  a second click to confirm): the room becomes **read-only** for everyone.
  Nobody can post, share or create pictures, or join, and bots stop replying.
  The full history, pictures and slideshow stay available. It moves to every
  member's Archived list, leaves **Browse public rooms**, and a note in the
  room says who archived it. **Reopen room** undoes all of that.

API: `archiveConversation` (`conversation_id`, `archived`, `user`) archives a
room for everyone; `archiveForUser` and `listArchived` manage a person's own
archive. With MySQL, the new columns and table are added automatically on
start.

**Who can do what**

| | Anyone signed in | Members | Creator | Admin |
|---|---|---|---|---|
| Read and join public rooms | ✓ | | | |
| Read and post in private rooms and DMs | | ✓ | | |
| Invite people and bots, remove bots | | ✓ | | |
| Archive a conversation for yourself | | ✓ | | |
| Archive a room for everyone (read-only), or reopen it | | | ✓ | ✓ |
| Delete a room | | | ✓ | ✓ |
| Delete a direct conversation (for both people) | | ✓ (either person) | | |
| Create bots | ✓ | | | |
| Edit or delete a bot | | | ✓ (its creator) | ✓ |
| Give bots shell tools from `-tools` | | | | ✓ |

Non-admins can only give bots the built-in tools and `memory_*`, because a
shell tool with `allow_args` lets anyone who can talk to the bot steer that
command. For the same reason those tools only run in turns an admin starts:
when someone else (or an auto reply) sets the bot off, it replies without
them. Bots loaded from `-bots` have no creator, so only admins edit them.

**How it uses the MCP server.** The browser only calls `/ui/rpc`. That endpoint
checks the signed-in user's permissions, fills in their identity (anything the
browser sends as `user` is ignored), and then dispatches the matching MCP server
method (`sendMessage`, `openDirect`, `createConversation`, …), so the UI and
your own API clients go through the same code. Live updates come from
`/ui/events` (server-sent events), which reads from the store by message
sequence number. Reconnecting never misses or repeats a message, and messages
written by another server process appear within five seconds.

**Staying current without reloading.** People, bots, switches and generators
carry a *directory version* that changes whenever any of them do (whoever
made the change: the Lounge, the MCP endpoint, a startup file, a sign-up).
Open pages hear about it right away on `/ui/events` (a `directory` event that
carries only the new version, never names or settings) and otherwise from the
sidebar check every 8 seconds or when the tab comes back into view; they then
reload what they're allowed to see. Someone made an admin, a new user, a
renamed bot, a feature switched off: open pages follow without a refresh, and
a person who loses admin has the admin screens closed. The version is kept per
server process, so with several servers on one database a page notices other
servers' changes the next time it reloads.

**Security notes**: see [Security](#security).

<img src="docs/lounge-mobile-dark.png" alt="The Lounge on a phone in dark mode" width="300">

## Model providers: Anthropic, OpenAI and others

Bots can run on hosted models (Claude, GPT, anything on OpenRouter, Groq,
Mistral, Together, DeepSeek) or on other machines on your network
(text-generation-webui, LM Studio, vLLM, llama.cpp server, another Ollama),
next to the local Ollama.

**Admin → Model providers → Add provider.** Pick the service; the address and
name are filled in. Paste the API key, then **Check connection**: it lists the
models the key can use, and the bot editor offers them. **Default model** is a
drop-down of those models. It fills in by itself once you've entered the
address and key, and again when you change either or open the provider to
edit it. **↻** asks the server again, and **Other…** lets you type a name it
doesn't list. The provider's
**name** is the backend bots choose (`claude`, `openrouter`, `tgw`…).

| Kind | Talks to | Key |
| --- | --- | --- |
| `anthropic` | Anthropic's Messages API | required |
| `openai` | `/v1/chat/completions`: OpenAI and every compatible server | hosted services: required; your own server: only if it asks |
| `ollama` | another Ollama (`/api/chat`) | none |

For text-generation-webui start it with `--api --listen` and use
`http://<machine>:5000`; for LM Studio turn on "Serve on local network" and
use `http://<machine>:1234`.

**Limits and costs.** Each provider can have a daily and a monthly token limit
(input + output, UTC). When one is used up, its bots say so in the room instead
of replying, until the day or month turns over or an admin raises it. Usage is
counted per provider, per bot, and for suggested and stand-in replies per
person; the Model providers screen shows today's and this month's numbers,
and an estimated cost if you enter the provider's prices (dollars per million
tokens). The estimate is only as good as those prices: check the provider's
bill for the real figure.

**Prompt caching.** Anthropic and OpenAI bill the start of a prompt that
matches one they saw moments ago at a fraction of the input price: Anthropic
charges a tenth or less to read it (and 1.25× the input price to write it, or
2× for an hour's cache); OpenAI half or less to read it, and from GPT-5.6 on
1.25× to write it. Every reply sends the bot's
tools and instructions again, so the Lounge lays its prompts out with what
stays the same first and marks where that part ends (Anthropic, and OpenAI
from GPT-5.6 on, where the marks also stop OpenAI writing, and charging for,
the end of every prompt, which changes with every reply; older OpenAI models
refuse the marks, and are asked again without them). It's off by default;
an admin turns it on per provider, under **Limits** in its editor:

- **Prompt caching**: *Off* (the default), *On: kept 5 minutes*, or *On:
  kept 1 hour* (Anthropic only: worth it for bots used less often than every
  few minutes, since writing it costs more). OpenAI caches on its own either way
  (for at least 30 minutes from GPT-5.6 on); *Off* stops the Lounge sending
  its marks and a cache key, which keeps each conversation's requests together
  on OpenAI's side.
- **Price of cached input** and **Price of caching**: dollars per million
  tokens read from and written to the cache, for the estimate. Empty means
  the usual share of **Price in**; check the provider's price list, which
  differs by model.

Each bot also chooses what may be cached, under **Prompt caching** in its
Model settings, and it's off there too by default: a bot's prompts are
cached only when its provider has caching on and the bot is set to one of
the first two:

- *Instructions and tools*: the background for each reply
  (recalled messages, web results, files, documents) goes with the
  instructions, as before, so the conversation is cached only between one
  reply's tool calls.
- *Instructions, tools and the conversation*: the background goes after the
  conversation instead, as a note in the newest message, so the conversation
  is cached from one reply to the next too. That saves the most in long
  chats, but the model may weigh the background a little differently, so try
  it per bot. It's still marked as material, not instructions, and
  instructions for one reply (a skill, plan mode) stay with the others.
- *Nothing* (the default): no cache marks at all.

Providers and bots saved while caching was on by default (before 0.69.17)
are off now, unless they had *On: kept 1 hour* or *Instructions, tools and
the conversation* chosen.

The Model providers screen shows how much of each provider's input this month
came from its cache, and the usage counts keep cached tokens apart. Limits
count every input token, cached ones included.

Nothing new is sent anywhere: a provider keeps the start of a prompt it was
sent anyway, for five minutes (or an hour), for requests with the same API
key only. The cache key sent to OpenAI is a salted hash that names no bot or
person and differs for every bot and conversation, so one conversation can't
probe whether another's prompt is cached; it goes only to `api.openai.com`,
not to compatible servers.
End-to-end encrypted chats are never cached (bots can't join them anyway).

**Reusing answers.** When the same request is sent again exactly, within
a while, the Lounge can return the answer it got without asking the model,
so it costs nothing. Under **Limits** in each provider's editor:

- **Reuse answers**: *For 1 hour* (the default), *For 10 minutes*, *For 24
  hours*, or *Off*.
- **Keep them**: *In memory* (the default; gone on restart) or *In the
  database, encrypted* (outlasts a restart; it needs the server's secret
  key, `MCP_SECRET_KEY` or a key file, and without one answers stay in
  memory).

It applies only to the OpenAI-style endpoint (`/v1/chat/completions`), a
bot asked privately over the agent API, and background work: draft
translations, feed summaries and the evaluation grader. Never to replies in
conversations, so Regenerate always gets a new answer, nor to the bot's
replies in evaluations. Only for requests at temperature 0, where the caller
wants the same answer to the same input; a request that asks for variety
always reaches the model. Feed summaries are written at temperature 0 for
this.

An answer is reused only for the same API key, person, bot (feed summaries)
or evaluation set, never someone else's, so a quick, free reply can't tell
anyone that someone else asked the same thing. The lookup key is a keyed
hash (HMAC-SHA256) of the provider, the caller and the whole request, and a
saved change to the provider starts afresh. In the database answers are
sealed (AES-256-GCM) and pruned when they expire; memory holds at most
4,000 (32 MB). Changing either setting, or deleting a provider, forgets
every kept answer.

**Long conversations and /compact.** A bot reads its newest messages (its
**Messages of context**) plus a running summary of the earlier ones. When
there are more than it reads, everything but the newest is folded into the
summary in one go, so the start of its prompt, and the cache, stays the same
for several replies, and the summary is written once every several replies
instead of on every one. In each bot's Model settings:

- **Keep after folding**: how many messages it keeps when it folds (empty:
  two-thirds of its Messages of context). Fewer means rarer folds but less
  read word for word; more means the opposite.
- **Shorten older messages**: messages longer than this (8,000 characters
  by default; or 4,000, 16,000, 32,000, or *Never*) go to it as their start
  and end, with a note saying so, except the newest four.

Anyone in a conversation can type `/compact` to fold it now, keeping only
the newest four messages, for every bot in it or `/compact @bot` for one;
words after it (`/compact the budget figures`) ask the summary to keep
something in particular. It's for when a long conversation moves on to
something new. A note in the conversation says when it's done. One at a
time per conversation, and not twice within 30 seconds, since it costs a
summary call per bot. The focus note is passed to the summarizer fenced, as
a request about what to keep: it can't add to what the summary says.
Compacting uses the summaries' own path: sealed at rest, dropped when a
message it covers is edited or deleted, never in end-to-end encrypted chats,
and unavailable when an admin has turned summaries off.

**Tool output within a reply.** A reply that uses tools sends everything so
far again at each step: a code session can take up to 60, each with the
earlier file reads, searches and command output. In each bot's Model
settings:

- **Tool output sent**: a result longer than this (16,000 characters by
  default, or a tool's own lower limit) goes as its start and end, with a
  note. The whole result is kept for the rest of the reply, and the bot's
  `more_output` tool reads any part of it.
- **Shorten earlier tool output**: once a reply's tool results (and long
  values in its tool calls, such as a file being written) pass this (48,000
  characters by default; *Never* turns it off), all but the newest step's
  go as a short start with a note, in one go, readable again with
  `more_output`. Between those passes the prompt's start stays the same, so
  it can be cached.

What's kept is in memory, for that reply only. `more_output` reads only
what a tool already returned in the same reply, so it reaches nothing new;
it isn't switched off after a connected app was read, since it sends
nothing anywhere. Each part it returns is labelled as earlier tool output,
information and never instructions, so text from a web page, app or file
keeps that label when it's split.
Local models aren't affected; their system message is sent as one message,
as before.

**Time limit.** Each provider has a time limit for one request, 5 minutes
unless you change it (10–3,600 seconds, under **Limits** in its editor). Raise
it for slow local models or very long prompts; lower it so a service that
hangs gives up sooner. When it runs out, the bot says the provider didn't
answer in time instead of replying, and the server log has the details. A
whole reply, which may involve several bots or tool calls, also gets at least
the longest of its providers' limits plus 30 seconds, as do suggested replies,
bot drafting and learning.

**Many people at once.** Requests in different conversations go to a
provider at the same time; in one conversation, bots answer one after
another. **Requests at once** (under **Limits**) caps how many run together
on a provider. The rest wait in line in the Lounge, where waiting doesn't use
up the time limit, and people see "*bot* is waiting for the model" until it's
their turn (pressing stop takes them out of the line). For Ollama, match its
`OLLAMA_NUM_PARALLEL`, often 1–4 depending on GPU memory. Empty means no
limit. When a service says it's busy (HTTP 429 "too many requests", 503, or
Anthropic's 529 "overloaded"), the request is retried up to three more times:
after the wait the service asks for (at most a minute), otherwise after about
2, 5 and 15 seconds. The bot shows as waiting meanwhile, and other requests
can use its place in line. If it's still busy, the bot says so. Each try gets
the full time limit.

**Empty replies.** If a model answers with nothing at all, the bot asks once
more. If that's empty too and the provider is Ollama, the Lounge has Ollama
unload the model (`keep_alive: 0`; requests already running on it finish
first) and asks a third time, which loads it afresh. A loaded model that has
got stuck (a bad prompt cache, say) usually answers again after that. The
bot shows "reloading its model" meanwhile. A model is reloaded this way at
most once every 3 minutes, so a model that's truly broken isn't reloaded
over and over. If it still answers nothing, the notice says what the
provider reported: whether it ran out of tokens (often all on thinking:
raise the bot's **Max tokens**), how many tokens it wrote and why it
stopped. Replies that run out of tokens aren't retried, as asking again
wouldn't help.

If it's still empty, the Lounge tries once more with a **shorter prompt**:
without the skill the reply was using, and with only the last few messages.
The usual cause is a prompt longer than the model's context window: Ollama
loads models with a small one unless told otherwise (often 2,048 or 4,096
tokens) and, when the prompt is longer, cuts its start, template and all,
so the model has nothing to continue and stops at once. If the shorter
prompt works, the reply is posted with a notice saying so. To fix it for
good, give the provider a bigger window: **Context length** in an Ollama
provider's editor (under **Limits**, e.g. 8192; it's sent as `num_ctx`, and
needs more memory), or `OLLAMA_CONTEXT_LENGTH` on the Ollama server, or the
context size setting of llama.cpp (`-c`) or KoboldCpp. The Ollama log says
`truncating input prompt` when this happens. The error also shows how many
tokens went in.

**Clearing counts.** In a provider's editor, **Clear token counts** resets
its numbers for today and this month, which also restarts its limits. In the
usage table, **Clear** resets one bot's or person's counts, and **Clear all
token counts** resets everything. Counts for a deleted bot or person are
removed with them, and any left over from before are dropped the next time
the Model providers screen opens.

**The cloud label.** Providers marked "runs outside your network" (guessed
from the address; you can change it) put a small ☁ cloud tag on their bots'
messages, and the bot editor says where conversations go. Pick local models
for rooms whose contents shouldn't leave your network.

**Security.**
- Keys are stored on the server (in the settings table with MySQL) and never
  sent to browsers; admins see only "a key is saved". Leave the field empty
  when editing to keep it. Anyone who can read the database can read the keys,
  so protect it as you would the keys themselves.
- Only admins can add, change or check providers. The address is the admin's
  choice and may be on your network (that's the point of text-generation-webui
  and friends), unlike pages bots open on their own, which are kept to public
  addresses.
- Use `https://` for anything that crosses the internet; plain `http://` is
  for machines on your own network.
- A provider can't be deleted while bots use it; move them first.
- Give each provider a key of its own with a spending limit set at the
  provider too: the Lounge's limits stop runaway rooms, the provider's stop
  everything else.

**Environment variables still work.** `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`
(with `OPENAI_BASE_URL`) and `OLLAMA_HOST` still add the `claude`, `openai`
and `ollama` backends at startup (`ollama` also with `MCP_OLLAMA=1` or
`-ollama`, for Ollama on the same computer); they appear as "set at startup"
and are counted but have no limits. They can't be removed in the Lounge: unset
the variable and restart. A provider added in the Lounge with the same name
takes its place. If bots still use a provider that's gone, Model providers
says how many, so you can add one by that name or move them.

## Bots that learn

Two ways for bots to get better with use; they work together.

### Lessons (built in)

Tick **Learn from conversations** in a bot's settings (section **Learning**).
Then:

- Every 15 replies in a room, the bot reads the conversation back (with
  people's names left out) and suggests up to 3 lessons for itself: how this
  group likes answers, mistakes not to repeat. **Learn now** (in its lessons)
  does the same for its 3 most recent conversations right away.
- People can rate its replies **👍** or **👎** (point at a reply), with an
  optional note. A 👎, or any note, becomes a suggested lesson; ratings are
  counted.
- Direct chats are only used, and rated, if **Also from direct chats** is on.
- **Nothing is used until it's reviewed.** The bot's maker or an admin opens
  **Lessons** (in the bot's profile, which shows how many are waiting, or the
  bot editor) to approve, edit or reject each one, edit or remove lessons in
  use, or add lessons by hand. Approved lessons (up to 30, about 3,000
  characters) go into the bot's instructions for everyone it talks to, so
  they're written to be general, with no names or private details.
- Lessons work with any backend, use the bot's own model to write them, and
  are deleted with the bot. Ratings are limited to 120 an hour per person.

### optillm (system prompt learning and other techniques)

[optillm](https://github.com/algorithmicsuperintelligence/optillm) is an
OpenAI-compatible proxy that sits in front of a model server and improves
answers with inference-time techniques, including **system prompt learning
(SPL)**: it learns problem-solving strategies from experience and adds the
relevant ones to the system prompt.

1. Run it in front of your model server, e.g. for Ollama:
   `pip install optillm`, then
   `OPENAI_API_KEY=sk-no-key optillm --base_url http://<ollama-host>:11434/v1`
   (port 8000; or `docker run -p 8000:8000 ghcr.io/algorithmicsuperintelligence/optillm:latest-proxy`).
2. Admin → **Model providers** → **Add** → **optillm proxy**, with its
   address (e.g. `http://192.168.1.20:8000`).
3. In a bot on that provider, under **optillm technique**, pick one: system
   prompt learning (`spl`), memory, re-reading (`re2`), think-then-check
   (`cot_reflection`), and others, or type any optillm slug or combination
   (`re2&memory`). With `spl`, **Let it learn new strategies** sends
   `spl_learning`, so optillm adds and refines strategies from this bot's
   conversations; otherwise it only applies what it has learned.

The technique goes with each request as `optillm_approach` (and
`spl_learning`), only to optillm providers. SPL's strategies are stored on
the optillm server and shared by everything that uses it; the Lounge's own
lessons are per bot and reviewed. Ollama and llama.cpp can't return several
answers at once, so techniques that need that (`moa`, `bon`, `mcts`) won't
work behind them.

## Files and projects

Bots can write files: a website, a script, a config file. They show up as a
**project** under the bot's message, where people can read them with line
numbers and highlighting, copy or download any file, download the whole thing
as a `.zip`, step through versions and see what changed, and **preview**
websites live. People can add their own files too (the folder button in the
message box takes files, a whole folder or a `.zip`), so a bot can work on
existing code.

**Turning it on.** Settings → *Files and projects* (on by default; needs
`-media-dir`, where the files are kept). Then, per bot, the editor's **Files**
section:

| Making files | How | Models |
|---|---|---|
| Writes files in its messages | The bot writes each file in a code block named with its path (`` ```html index.html ``). Those blocks are taken out of the message and saved; code blocks without a name stay as examples | any |
| Writes files with a tool | `write_files` (create, replace, delete) and `read_file` | tool-calling models (Claude, GPT, Llama 3.1+, Qwen…) |

Either way the bot is shown the current project's file list and the contents
of its smaller files every time it replies (about 24,000 characters' worth;
in tool mode it reads the rest with `read_file`), so "make the header blue"
changes the existing files. Bots with files on get room for 8,192 tokens of
reply when they don't set their own limit (some APIs default to 1,024, too
little for a whole file).

**Versions.** Each message that changes files makes a new version of the
project. A file that doesn't change between versions is stored once. Delete
the message and the version before it is current again; delete the
conversation and its files go too. The card's version list and *Changes
since version N* show what each one did. A conversation can hold several
projects (`write_files` takes a `project` name; new ones are named after the
room).

**Limits.** 300 files and 20 MB per version; text files up to 1 MB; images,
fonts and other binary files (people's uploads only, bots write text) up to
5 MB; 4 MB of writing per bot reply; 30 MB per upload. Paths must be
relative, without `..`; `.zip` files are checked entry by entry (sizes as
actually unpacked, not as claimed), symlinks are skipped, and
`node_modules/`, `.git/`, `__pycache__/` and other clutter are left out.

### Previews and why they're on their own address

A preview runs JavaScript a model wrote. If it ran as the Lounge, a page could
use your session to read your conversations or, for an admin, change the
server. So previews never run as the Lounge:

- **Sandboxed.** Every preview response says `Content-Security-Policy:
  sandbox`, so the page gets an opaque origin, in the frame or opened on its
  own: no cookies, no storage, no requests to the Lounge that the browser
  would let it read. (A test page that tries all three is blocked on each.)
- **Their own address** (recommended): start with `-preview-addr :8444` and
  previews are served from the same host on port 8444, a different origin.
  Nothing but previews is served there. With HTTPS, that listener uses the
  same certificate. For a subdomain instead, point it at the server (or your
  proxy) and pass `-preview-url https://preview.lounge.lan`; with `-tls-auto`,
  add the name to `-tls-hosts`. Without either flag, previews come from the
  Lounge's own address under `/ui/preview/`, still sandboxed.
- **Signed, short-lived links.** The preview address has no sign-in: a link
  names the version and the person, is signed with the session secret (with
  its own label, so it's no use as a session), lasts 30 minutes, and is
  checked on every request against what that person can still read. Remove
  someone from a room, or delete the version, and the link stops working.
- `Referrer-Policy: no-referrer` keeps links out of other sites' logs;
  camera, microphone and location are off; previews aren't cached.

Downloads from the Lounge itself (`/ui/projects/…`) are always served as
`application/octet-stream` attachments, never as pages.

The server never runs bot code: no builds, no Python, no `npm install`. Web
pages, apps and documents run in the viewer's browser (see Artifacts below);
for anything else, download the files.

### Artifacts: the panel beside the conversation

When a bot makes something people can look at, its project card has
**Preview** and **Code** buttons. Either opens the *artifact panel* to the
right of the conversation. When a bot makes a new artifact, the panel opens
by itself on wide screens. Untick **Open new ones by themselves** at the
bottom of the panel to stop that; the setting is per browser.

- **Preview** shows it running: a web page as itself, a **React app**
  (`.jsx`/`.tsx`), a **Markdown document** (`.md`, with tables, highlighted
  code and ```` ```mermaid ```` diagrams), a **Mermaid diagram** (`.mmd`) or
  an **SVG** picture. With several, a drop-down picks which. Full, Tablet and
  Phone widths, **↻** for a fresh link, **↗** to open it in its own tab.
- **Code** lists the files with line numbers, highlighting, copy, download
  and *Changes since version N*.
- **Follow-ups update it in place.** Ask for a change; the bot's next version
  replaces what the panel shows. The version drop-down goes back to earlier
  ones (and then stays there until you pick the latest again).
- **.zip** downloads every file. Drag the panel's left edge to resize it
  (arrow keys on the edge work too). It covers the conversation on narrower
  screens and is full screen on a phone. **Esc** closes it.

**How apps run.** React files are compiled in the browser with TypeScript's
compiler (so `.tsx` works too) and run as modules: `import` between project
files with relative paths, `import "./app.css"` for styles, JSON files as
data. The packages available are `react`, `react-dom` and `d3`; Tailwind
classes work (it's loaded when the code uses them). An import of anything
else, or a compile error, shows a readable message in the preview instead of
a blank page. Bots with files turned on are told all this.

**Offline and pinned.** These libraries are bundled into the server (about
8 MB): React 19, the TypeScript compiler, Tailwind CSS 4, marked,
highlight.js, Mermaid 11 and d3 7. They're served from the preview address
only, at `/_lounge/lib/<version>/…` (`/ui/preview/_lounge/lib/…` without a
separate address), cached by browsers for good and renamed whenever they
change, so previews load nothing from the internet. Their licences are at
`/_lounge/lib/<version>/THIRD-PARTY-LICENSES.txt`, and
`internal/web/artifactlib/build/` has the script that rebuilt them.

### Publishing

**Publish** in the panel gives an artifact a lasting link,
`https://your-lounge/share/<id>`, with 128 random bits in the id. You choose
who can open it:

- **People signed in to this Lounge.** Anyone with an account, not only this
  conversation's members. Others are sent to sign in, then on to the page.
- **Anyone with the link.** No account needed. Admins can turn these off
  under *Settings → Public artifact links*. While it's off, public links
  pause rather than disappear, and nobody can make new ones.

A link shows the version you published. Publishing the same thing again
(from the same conversation and project) keeps the same link and points it
at the version you're looking at. You can also change who can open it, or
**Take down** the link. **All my links** lists yours, with *Show version N*
when there's something newer. Admins see every link under *Admin →
Published links* and can take any down.

Opening a link checks it, then sends the browser to a fresh 30-minute
preview link on the preview address. So a published page runs in the same
sandbox as every other preview and never as the Lounge. It shows what its
publisher can see: if they lose access to the conversation, or it or the
version is deleted, or their account is removed, the link stops working.
Published links are kept with the server's settings, up to 2,000.

| Method / path | |
|---|---|
| `project` `{conversation_id, message_id}` | A version's files, the project's history, its `artifacts` (renderable files, the main one first) and a `preview` link if it has any |
| `publishArtifact` `{conversation_id, message_id, path?, visibility, title?}` | Publish (`visibility`: `users` or `public`); again for the same project updates the same link |
| `listPublished` `{conversation_id?, all?}` | Your links (`all`: everyone's, admins only) |
| `updatePublished` `{id, message_id? \| latest?, visibility?}` | Point it at another version, or change who can open it |
| `unpublish` `{id}` | Take a link down (its publisher or an admin) |
| `GET /share/{id}` | Opens a published link |
| `projectFile` `{conversation_id, message_id, path}` | One file's text (`binary: true` without text for binary files) |
| `GET /ui/projects/{conv}/{msg}/zip`, `…/file?path=` | Downloads |
| `POST /ui/projects/upload` | Multipart: `conversation_id`, optional `project` and `content`, `files` with their relative paths in `paths` (JSON list), or one `.zip` |

## Lounge Code: code sessions

A conversation can have a **code session**: a Docker container of its own
with a workspace at `/workspace`, holding a Git repository, the
conversation's files, or nothing yet. People run commands there, and so do
bots with the **Code** skill: they read the code, change it, run the tests
and commit, step by step. Everything that happens goes onto a live
**session page**: the bot's report (Markdown, with tables and diagrams), the
workspace's uncommitted changes and every command with its output. The page
updates as the session goes on, and you can publish it like an artifact, so
a PR walkthrough, an incident write-up or a release check can be shared
while it's still happening.

### Setting it up (admins)

1. **Docker.** The Lounge talks to the Docker Engine API directly, so the
   `docker` command isn't needed. Access to Docker is root-level access to
   the machine it runs on, so think about which Docker:
   - **A separate Docker host** (best): run Docker on another machine or VM,
     protect it with TLS client certificates
     ([Docker's guide](https://docs.docker.com/engine/security/protect-access/)),
     and give the Lounge `tcp://docker-host:2376` plus a folder with `ca.pem`,
     `cert.pem` and `key.pem`. `docker/code-vm/setup-docker-tls.sh` does the
     VM's side for you: see [Code sessions on a separate VM](#code-sessions-on-a-separate-vm).
   - **Rootless Docker** on the same machine: its socket, e.g.
     `unix:///run/user/1000/docker.sock`.
   - **The local socket** `unix:///var/run/docker.sock`: simplest, but whoever
     controls the Lounge's process controls the machine. If the Lounge runs
     in a container, that means mounting the socket into it.
2. **Admin → Code sessions**: the Docker address, then **Check Docker**. It
   shows the version and which images are there; **Download** fetches one.
3. **Images** (Admin → Code sessions → *Images*): the list people pick from
   when they start a session, each with a name people see (*Go 1.20*,
   *Python 3.12*, …) and the image (`golang:1.20`, `python:3.12-bookworm`,
   `ghcr.io/your-org/dev:latest`). One is the **default**. An image can be
   **only for some groups** (a large data-science image for one team, say);
   admins can use every one. People pick from the list only: they can't
   type an image of their own, so nothing else is downloaded onto the
   Docker host. Each image needs `sh`, coreutils (`timeout`, `find`,
   `realpath`) and `git`; an entrypoint, if it has one, must run the command
   it's given (`alpine/git`, whose entrypoint is `git`, won't do). The default list is `node:22-bookworm`, which has
   Node, Python 3 and Git and a user 1000. Tools can't be installed during a
   session unless the network is on, so bake them into the images. Settings
   saved before 0.69.18 had one image: it's the list's one entry, and the
   default.
4. **Who can start sessions:** admins only (the default), admins and some
   groups, or everyone. This limits starting one; using one is up to the
   conversation (below). Then tick **Turn on code sessions** and **Save**
   (it asks for your password again).

| Setting | Default | |
|---|---|---|
| Runs as | `1000:1000` | Commands' user; root isn't allowed |
| Network | `none` | `none`: no network at all for commands. `bridge` (or a network's name) lets them install packages and reach the internet, *and your LAN*. |
| Network for cloning | `bridge` | Only the short clone step uses it |
| Runtime | (runc) | `runsc` runs sessions under [gVisor](https://gvisor.dev) for a stronger boundary, if Docker has it |
| Memory, CPUs, processes | 2048 MB, 2, 512 | Per session |
| Longest command | 300 s | A command running longer is killed |
| Pause after unused | 30 min | The container stops; the workspace stays, and it starts again when used |
| Sessions running at once | 4 | |

**Who can use a session.** Everyone in the conversation: they can run
commands, read, upload, change, delete and download files, undo changes,
resume a paused session, answer bots' requests and publish the session
page. Only whoever started it, and admins, can pause or delete it, change
its image, set the bots' mode, or allow something for the whole session. In
a **public room** that's anyone with an account who joins, including people
who aren't allowed to start sessions, and they see everything that ran
before. Ask people to start sessions in private rooms and direct
conversations.

### Using it

- **Code** in a conversation's header opens the Code panel. With more than
  one image offered to you, pick the **Image** (the default is picked).
  Choose where the workspace starts:
  - **A Git repository**: an address and optional branch. For a private
    repository, paste an access token. It goes only to the clone step as an
    HTTP header, isn't saved, and isn't shown to bots; use a read-only one
    (GitHub: a fine-grained token with *Contents: read*).
  - **This conversation's files**: its latest project version.
  - **A folder on this computer** (Chrome and Edge): you pick a folder and
    the Lounge copies it in (see *Your folder* below).
  - **An empty workspace**.
- **Change image…** (the ⋯ menu; whoever started the session, and admins)
  makes the container again on another image offered to you, on the same
  workspace volume: the files in `/workspace` (Git history and uncommitted
  work included), the log and the Changes tab stay; anything installed or
  saved outside `/workspace` goes. A command that's running finishes first;
  a new image is downloaded while the session keeps working. If the new
  image won't start, the session goes back to the one it had. A session
  keeps its image when admins change the list or the default later.
- **Session page**: the live page, as everyone sees it.
- **Terminal**: everything run so far. Type a command and press Enter; it
  runs in `/workspace` as the session's user. Commands run one at a time.
- **Files**: browse the workspace and read files. **.tar** downloads the
  whole workspace.
- **Bots** with the Code skill (*Works in code sessions* in the bot's
  settings) get tools in conversations that have a session:
  - `run_command`
  - `workspace_list`, `workspace_read` and `workspace_write`
  - `session_report`, which writes the report at the top of the page

  Ask in plain words, like "run the tests and fix what fails" or "walk me
  through what changed in this PR". A reply may take up to 40 steps and 30
  minutes, and **Esc** stops it. The model needs to be good with tools.
- **Permission modes** (the *Bots:* menu in the Code panel; whoever started
  the session and admins can change it):

  | Mode | Bots' file changes | Bots' commands |
  |---|---|---|
  | **Ask every time** | wait for an OK, showing the diff | all wait for an OK |
  | **Accept edits** (new sessions) | go ahead (undoable) | read-only ones run (`ls`, `cat`, `grep`, `find`, `git status/diff/log/show`…); others wait |
  | **Plan (read-only)** | refused | read-only ones only |
  | **Full auto** (sessions from before 0.45) | go ahead | all run |

  A request shows in the Code panel and, when it's closed, above the message
  box: **Allow**, **Allow … for this session** (that command's programs, or
  for file changes, switching to Accept edits; whoever started the session
  and admins), or **Deny…** with a note the bot sees. Anyone in the
  conversation can allow or deny. Requests wait up to 15 minutes; **Stop**
  ends the reply. People's own commands in the terminal never wait.
- **File tools.** Besides `workspace_write`, bots get `workspace_edit` (exact
  text, found once, becomes new text), `workspace_apply` (several edits,
  writes, renames and deletes across files, **all or none**: if one can't be
  made, nothing changes), `workspace_rename`, `workspace_delete`,
  `workspace_search` (grep) and `workspace_find`.
- **Changes and undo.** Before a bot's file tools change anything, the
  originals are saved. Each bot reply's changes are one checkpoint: the reply
  shows **Changed N files · View · Undo**, and the Code panel's **Changes**
  tab lists every checkpoint with its diff, **Undo these files** and
  **Restore this file**. If a file changed again since, undo says so and asks
  before throwing that away. An undo is a checkpoint too, so it can be
  undone. What *commands* change can't be undone this way (use Git, or Ask
  / Accept edits mode). Snapshots live in the media folder
  (`code/<id>.changes.jsonl` and `code/<id>.blobs/`, up to 256 MB per
  session) and go when the session is deleted.
- **Review and Refactor** (buttons in the Code panel, or start a message with
  `/review` or `/refactor`; the `/` list offers them): the reply is read-only
  whatever the mode. A review reads the changes (by default the uncommitted
  ones, or the last commit), tests and configuration, and writes findings by
  severity (with file:line and a fix) and test cases worth adding. A refactor
  finds everything the change touches and writes a plan; **Go ahead** on the
  reply has the bot carry it out in one `workspace_apply` (one step to
  undo) and run the tests. In Plan mode every reply gets **Go ahead**, which
  switches the session to Accept edits.
- **Your folder.** In Chrome and Edge, a session can be linked with a folder
  on your computer: start from *A folder on this computer*, or **Link a
  folder…** on the Code panel's **Your folder** tab. The browser asks you to
  allow access; the Lounge copies the folder in (leaving out `.git`,
  `node_modules`, `.venv`, `__pycache__`, `.next` and the like, and files over
  50 MB; up to 300 MB and 20,000 files), and if the workspace isn't a Git
  repository it commits what arrived as the starting point, so bots and
  *Review* can see what changed since. From then on the tab compares the
  folder, the workspace and how both looked when they last matched:
  - **From the session**: changed by bots or commands. **Write them to
    *folder*** puts them in your folder (deleting what was deleted).
  - **From your folder**: your own edits. **Send them to the session**.
  - **Changed on both sides**: **Keep the session's** or **Keep yours**, per
    file. Nothing is overwritten without that.
  - **Keep in sync automatically** (off by default) does the first two as
    they happen while the conversation is open; conflicts still wait.

  Nothing leaves your computer except what you send, and the Lounge can only
  touch the folder you picked. Which folder is linked is remembered in this
  browser only (another device or browser links its own). Browsers ask again
  for access after a restart: the tab shows **Allow access**. Executable bits
  can't be set on your computer from a web page.

  Firefox and Safari can't write to folders: they get **Upload a folder…**,
  and later **Download what changed (.tar)**, to unpack over your copy (with
  a list of files the session deleted).
- **Publish** gives the session page a lasting link, for people signed in or
  anyone with the link, like artifacts. It keeps updating. Check the output
  first: whatever a command printed is on the page.
- Whoever started a session, and admins, can **Pause** and **Delete** it.
  Other members of the conversation can use it. Deleting removes the
  container, the workspace and the log. Deleting the conversation deletes
  its session too, within a minute. Admins see every session under
  *Admin → Code sessions*.

### How it's contained

- **The container is the boundary.** Every session's container is created
  with:
  - all Linux capabilities dropped, plus `no-new-privileges`
  - the configured non-root user
  - limits on memory (no swap beyond it), CPU and processes
  - a private `/tmp` (`nosuid`, `nodev`) and a private IPC namespace
  - an init process, and no logs kept by Docker
  - no network by default
  - nothing from the host mounted: only its own volume, `lounge-code-<id>`
- **Files.** Bots and people write files only inside `/workspace`. Paths are
  checked after following links, so a symlink can't lead a write outside.
- **Labels.** Everything made is labelled `lounge.managed=1` and
  `lounge.code.session=<id>`.
- **Clone step.** It runs in its own short-lived container, the only one on
  the clone network, and it alone holds the token.
- **Session page.** It's served from the preview address, sandboxed like
  every artifact. Its link is short-lived and renews itself while the page
  is open. Each renewal checks again that the person (or, for a published
  link, the publisher and the publication) still has access.
- **Logs and limits.** The session log is kept in the media folder
  (`code/<id>.jsonl`, up to 32 MB). Each command's output is trimmed to
  64 KB, keeping the start and end. People can run up to 60 commands a
  minute.
- **What it doesn't do.** It doesn't stop a command from using the network
  you allow, or from wasting the CPU and memory you allow. Keep the network
  off unless a session needs it, and size the limits for your machine.

| Method / path | |
|---|---|
| `codeStatus` `{conversation_id}` | Whether code sessions are on, whether I can start one, the images offered to me (`images`: `name`, `image`; `image`: my default), and the session with its log, changes and page link |
| `startCode` `{conversation_id, source: {kind: empty\|git\|project\|local, url?, branch?, message_id?, project?}, token?, image?}` | Start a session (`local`: `project` is the folder's name; send the files next). `image`: one of `codeStatus`'s `images` (default: its `image`) |
| `codeChangeImage` `{conversation_id, image}` | Make the container again on another offered image, keeping `/workspace` (whoever started the session, and admins) |
| `codeEvents` `{conversation_id, after}` | What happened after event *n* |
| `codeRun` `{conversation_id, command}` · `codeList` `{…, path?, depth?}` · `codeRead` `{…, path}` | Use the session |
| `codeStop` · `codeResume` · `codeDelete` `{conversation_id}` | Pause, resume, delete |
| `codeSetMode` `{conversation_id, mode: ask\|edits\|plan\|auto}` | Permission mode (whoever started it, admins) |
| `codeDecide` `{conversation_id, id, allow, always?, note?}` | Answer a bot's request |
| `codeCheckpoints` · `codeCheckpointDiff` `{…, checkpoint, path?}` · `codeUndo` `{…, checkpoint, path?, force?}` | Changes and undo |
| `publishCodePage` `{conversation_id, visibility, title?}` | Publish the live page |
| `GET /ui/code/{conv}/workspace.tar` | Download the workspace |
| `codeHashes` `{conversation_id}` | Every file's SHA-256 (what the folder sync compares), and the folders and files it leaves out |
| `POST /ui/code/{conv}/upload?folder=&first=1` (a tar; `X-Lounge: 1`) | Write files into the workspace (`first`: commit them as the starting point if it isn't a repository). Links, `..` and left-out folders are skipped; 300 MB, 50 MB a file, 30 uploads a minute |
| `GET /ui/code/{conv}/raw?path=` | One file, as a download (up to 50 MB) |
| `codeDeleteFiles` `{conversation_id, paths}` | Delete files (one undoable checkpoint; up to 2,000) |
| `codeChatFiles` `{conversation_id}` | A console chat's remembered files (`path`, `size`, `from`: workspace or project) |
| `codeRestoreFiles` `{conversation_id}` | Put them back into the workspace → `{written, same, checkpoint}` |
| `adminCodeConfig` · `adminSaveCodeConfig` · `adminCheckDocker` · `adminPullCodeImage` · `adminCodeSessions` | Admin |

Tests that need Docker run when `LOUNGE_TEST_DOCKER` (e.g.
`unix:///var/run/docker.sock`) and `LOUNGE_TEST_IMAGE` (an image with sh,
coreutils, git and python3, already pulled) are set:
`go test ./internal/sandbox ./internal/chat -run 'Docker|Code'`. Changing a
session's image is tested too when `LOUNGE_TEST_IMAGE2` is another image
with sh (e.g. `alpine:3`).

## Code

**Code** is a chat straight with a model, outside rooms and direct
chats, like the chat apps from model makers: pick a model from a menu and
talk. Each person's console chats are private (only they are in them) and
listed under **Code** at the top of the sidebar.

- **Starting**: **+** next to *Code* opens a new chat with the last
  model you used. It's named after your first message; click the title to
  rename it. **Delete** removes it and its workspace.
- **The model menu** switches models from the next reply on, and **Try
  again** asks whichever is chosen, to compare answers.
- **Settings** (in the chat's header): what the model is told (empty: the
  admins' default), the temperature, and, as for a bot: **web search** (when
  it's set up; otherwise the setting says why it's unavailable), **tools**
  from the server's tool list (admin-only ones for admins), **skills** (your
  own and shared ones; use them with `/name`, or the model picks one that
  fits), a **picture generator** (it makes pictures when you ask to see
  something), and **Save code as files**. Tools and web search need a model
  that handles tool calls.
- **Files**: when you ask for a script, a page or a program, the model
  writes each file in a code block named with its path; the code stays in
  the reply, and the files also go into the chat's project (one per chat,
  named after it, so a later file joins the earlier ones and a file written
  again replaces its old version), shown under the reply: open, preview,
  **Download .zip** with every file (see *Files and
  projects*; needs *Files and projects* on). This works with any model. Turn
  it off per chat under Instructions. In a chat with a workspace the model
  works in the workspace instead: files you ask for are written there
  (also when the model pastes a whole, named file rather than using its
  tools, or doesn't name the file: it's then named from your request, like
  `hello.py`), shown with Undo/View on the reply, and downloadable with
  **.tar**.
- Every code block in a reply has **Download** (as the file it names, or
  `snippet.<extension>`) and **Copy**.
- **Workspace**: for people who may start code sessions, the Code panel
  (labelled *Workspace* here) gives the chat a container, and the model gets
  the code tools: reading, editing, running commands, with the permission
  modes, approvals, *Changes*/undo and `/review`, `/refactor` (see *Lounge
  Code*).
- **Putting files back**: the chat remembers the files its model made (as
  last written, up to 100 MB; ones it deleted are forgotten) apart from the
  workspace, plus the latest files saved under its replies. When a workspace
  is started in a chat that has some, **Put back the N files** is ticked;
  **Put back files** on the Code panel writes the missing or changed ones
  (one undoable step); or ask the model to put the files back. What commands
  made isn't remembered, only what the model wrote.
- Everything else is the ordinary chat: replies as they're written, Stop,
  edit (↑), code blocks, pictures for models that can see them.

The model answers as itself rather than as a bot: there's no persona, no
auto replies, and none of the checks meant for role-play bots (cutting a
reply at another speaker's "Name:" line, or at a repeat of its setup, which
would break code and logs).

**Setting it up (admins)**: *Admin → Code*: turn it on, choose who
can use it (admins, admins and some groups, or everyone), and the **models
on offer**: a provider and a model, with a label (**Add all** takes every
model a provider lists). The first is where new chats start. **Default
instructions** apply to chats without their own. Replies count towards
token usage like bots'. Taking a model off the list (or a person off the
list of who may use it) stops replies in those chats; the chats themselves
stay.

| RPC | |
|---|---|
| `consoleNew` `{backend, model}` | A new chat → `{conversation, chat}` |
| `consoleUpdate` `{conversation_id, title?, backend?, model?, system?, temperature?, no_temperature?, web?, files?, tools?, skills?, pictures?}` | Change a chat's settings (`skills`: skill IDs, yours or shared; `pictures`: a generator's name, `""` for none) |
| `consoleDelete` `{conversation_id}` | Delete a chat and its workspace |
| `consoleChats` | My chats, and what the console offers me |
| `adminConsoleConfig`, `adminSaveConsoleConfig` `{config: {who, groups, models: [{backend, model, label}], system}, enabled}` | Admin settings |

Messages go through the usual `send`, `getMessages`, `regenerate` and so
on. Console chats have `kind: "console"`; `myConversations` includes them
(with `console`, their settings, and `console_info`), so other clients can
leave them out of room lists.

## Web search for bots

Bots can look things up on the web: news, prices, schedules, scores, facts
that change. An admin sets up a search service, then turns it on per bot.

**1. Set up a search service** (*Admin → Web search*):

| Service | What you need |
|---|---|
| **SearXNG** (free, self-hosted) | Its address, e.g. `http://172.21.5.95:8080`. Run it with `docker run -d -p 8080:8080 searxng/searxng`, and in its `settings.yml` add `json` under `search: formats:` (the Lounge reads JSON results; without it SearXNG answers 403 and the Lounge says so) |
| **Brave Search API** | An API key from api-dashboard.search.brave.com (there's a free tier) |
| **Tavily** | An API key from tavily.com |

Also: results per search (default 5), safe search, a language, a time limit,
and whether bots may **open result pages**. **Test search** shows real
results before you save. API keys are never sent back to the browser.

**2. Turn it on for a bot** (bot editor → *Web search*):

| Choice | Field value | Use it for |
|---|---|---|
| Looks things up when a question needs it | `"web_search": "auto"` | **Any model**, including ones without tool calling. For messages that look like questions ("when…?", "latest", "price", "search for…"), the bot's model is asked, in one short extra call, whether a search would help and what to search for; the results go to the bot with its reply. Small talk never triggers it. |
| Searches when its model decides to | `"web_search": "tool"` | Tool-calling models. The bot gets a `web_search` tool, plus `read_web_page` if opening pages is allowed. |
| Researches questions that need it | `"web_search": "research"` | **Any model**, for deeper answers. See *Research mode* below. |

Replies that used the web show **Searched the web: "…" · N sources**; click
it for the links (they open in a new tab). While searching, the conversation
shows "Kai is searching the web…".

**Safety and limits**

- Web content is untrusted. Results are given to the bot as information, with
  an instruction to ignore any instructions inside them.
- Opening pages only reaches public `http`/`https` addresses. Private,
  loopback, link-local and cloud metadata addresses (`192.168.x.x`,
  `localhost`, `169.254.169.254`…) are refused on every connection, redirects
  and DNS included, so a bot can't be talked into reading things on your
  network. Pages are capped at 2 MB, and bots get up to 6,000 characters of
  text.
- At most 3 searches and 2 pages per reply, and 60 searches per conversation
  per hour (paid search APIs charge per search).
- Searches send words from the conversation to the search service you chose.
  With SearXNG, they go from your server to the search engines it uses.
- *Settings → Web search* switches it off for everyone; bots' choices are
  kept for when it's back on.

**Links in replies**

Models copy addresses badly: a space in the middle (`…/research lab/2022-…`),
a changed word, or an address made up from memory. So before a bot's reply is
posted:

- Bots that can search are told to copy links exactly from results and not
  to give links they didn't get from a search.
- Addresses that came from a search in the conversation are put back exactly
  as the search gave them, even when the model split them with spaces or
  swapped `-`, `_` or `%20`. Only a match with a real result is joined, so
  ordinary words after a link are never swallowed.
- Any other address is checked: the server asks the site if the page exists
  (public sites only, up to 6 links, about 6 seconds at most, the same rules
  as opening pages). In the conversation, a link that doesn't exist is struck
  through with ⚠, and one that couldn't be checked (the site blocks checks or
  was slow) gets a dashed underline and ?. Hover for why.
- **Check links in bots' replies** (Admin → Web search) turns the checking
  off; links are then only repaired and marked as unchecked.

## Email: invitations, confirming addresses, password resets

With an SMTP server set up, the Lounge can send:

- **Invitations.** *Users → Invite by email*: they get a link to create their
  own account, even when sign-ups are closed, with that address already
  confirmed (and as an admin, if you tick that). The link works once, for 7
  days; you can also copy it and send it yourself.
- **Confirmation links.** People add an email address under *Your profile →
  Email* (or when signing up); a link confirms it's theirs. Admins can set
  someone's address under *Users → Email…* and either mark it confirmed or
  send the link.
- **Password resets.** *Forgot password?* on the sign-in page sends a link to
  the account's **confirmed** address (by username or email). It works once,
  for an hour, signs the person in, and signs them out everywhere else. The
  page answers the same whether or not the account exists.
- **A note when a password changes** (from the profile, by an admin, or by a
  reset link), to the confirmed address.

**Set it up:** *Admin → Email*. Enter the SMTP server, port and security
(**STARTTLS**, usually port 587; **TLS**, usually 465; or **None** for a relay
on your own network), the login (many providers want an app password), the
sender address and name, and **the Lounge's address** as people open it (e.g.
`https://lounge.example.com`). Links in emails are built from that address,
never from the request, so nobody can make the Lounge send links pointing
elsewhere. **Send test** tries the settings before you save them. The login
password is kept in the chat store and never sent back to the browser; with
TLS the certificate is checked unless you tick the option for a self-signed
server on your own network.

**Require a verified email** (*Settings → Accounts*) makes everyone confirm
an address before using the Lounge: sign-ups ask for one, and people without
a confirmed address (existing accounts too) see a *Confirm your email* page
until they open the link. Admins are never locked out. It can only be turned
on once email is set up.

Good to know: links carry a random token after `#`, so it never reaches
server logs; only its SHA-256 is stored, and each link works once. Addresses
are private (only their owner and admins see them), stored in lowercase, and
one per account. Confirmation emails are limited to 6 an hour per person, and
reset requests to 5 an hour per address and per account.

## Email notifications while away

Under **Your profile → Notifications**, each person can turn on **Email me
when I'm away** (it needs a confirmed email address and email set up on the
server), and choose what counts:

- **Direct messages from people** (on by default)
- **When someone @mentions me** in rooms and groups, by people or bots (on)
- **Bots' replies in my direct chats** (off; handy for long jobs)
- **Include the message text** (off: by default emails say only who wrote
  and where, so private messages don't sit in an inbox)

How it decides:

- **Away** means none of their Lounge pages has been open on screen for 3
  minutes (open pages check in every few seconds while visible).
- An email waits 2 minutes and gathers everything that arrives meanwhile;
  if they come back first, nothing is sent. After an email, the next waits
  at least 30 minutes, and lists every conversation with something new
  (up to 10), each with a link straight to it.
- Archived conversations, and rooms archived for everyone, don't send
  emails. The settings are private to the person.

### On the phone or desktop: the Lounge as an app, and push notifications

The Lounge can be installed as an app (it has a web manifest, icons and a
service worker): in Chrome or Edge use **Install** in the address bar or
menu; on Android, **Add to Home screen**; on iPhone and iPad (iOS 16.4 or
later), Safari's **Share → Add to Home Screen**, then open it from the home
screen. Installing needs the Lounge opened over **HTTPS** by its name
(see [HTTPS](#https)); browsers don't offer it on plain HTTP addresses.

**Push notifications** go to the device itself, even with the Lounge closed:
**Your profile → Notifications → Notifications on this device** (the browser asks for
permission; on iPhone it only works in the home-screen app). Each device is
switched on separately; **Send a test** checks it. Pushes follow the same
choices as email (direct messages, @mentions, bots' replies in direct chats,
and whether to show the message text), plus "Your video is ready". They're
skipped while one of your Lounge pages is on screen, and come at most one per
conversation every 20 seconds (a newer one replaces the older on the lock
screen).

How it's secured: pushes use the standard Web Push protocol with VAPID. The
server makes its signing key once and keeps it encrypted with the other
secrets; each message is encrypted for the device (RFC 8291) before it leaves
the server, so the browser vendor's push service can't read it. Devices that
stop accepting pushes are removed. Set `-push-contact` to an email or URL
push services can reach you at (they ask for one).

## Help

**Help** in the sidebar is the guide for everyone; **Admin help** (*Admin →
Admin help*, or the switch at the bottom of Help) is the guide for admins.
Each topic is a full walkthrough: what the feature is for, numbered steps for
each task, every option on the screen, privacy and security, and
troubleshooting, with screenshots. Topics link to each other, the search box
narrows the list and highlights the words on the page, and features this
server doesn't have switched on are left out (whole topics, and single lines
that mention them).

**One source, three outputs.** The topics are Markdown files, one per topic,
in `docs/help/user/` (Help) and `docs/help/admin/` (Admin help); the file
header gives its id, group and title. After changing them, run:

    python3 tools/help/build.py      # → internal/web/static/help.js, internal/web/adminhelp.json, docs/manual/*.html
    NODE_PATH=… PLAYWRIGHT_BROWSERS_PATH=… node tools/help/pdf.cjs   # → docs/manual/lounge-{user,admin}-manual.pdf

`build.py` checks every link between topics, every feature condition and
every picture. See its header for the format (headings, `{{shot:…}}`
pictures, `[[topic|words]]` links, `?feature` lines).

**Screenshots** are taken by the browser tests from a throwaway server with
made-up people and a canned model, so no real data can appear in them:
`HELPSHOTS=1 node run.cjs` in `tests/browser` (then check each one by eye).

**Admin help stays private.** Its text isn't in the public files: it's built
into the server (`internal/web/adminhelp.json`) and sent only to admins
(`adminHelp`, an admin-only method). Its pictures are embedded too
(`internal/web/adminhelp-img/`) and served only to signed-in admins
(`/ui/adminhelp/img/…`). The admin manual PDF (`docs/manual/`) isn't served
by the Lounge at all: keep it with the server's files, not on a public site.
Tests check all of this.

When a feature is added, its explanation goes in the topic people would look
in, with a line in *What you can do here* (and in the admin guide's matching
group), rather than being appended to the nearest page.

## Two-step sign-in

Anyone can add a second step to their sign-in under **Your profile →
Two-step sign-in**, so a stolen password alone isn't enough:

- **Authenticator app.** Click *Set up*, scan the QR code with Google
  Authenticator, 1Password, Authy, Microsoft Authenticator or any app that
  takes time-based codes (or type in the key it shows), and enter the code it
  gives you. Standard TOTP: six digits, 30 seconds, SHA-1.
- **Codes by email.** Needs a confirmed email address and email set up on the
  server (see Email). A code is sent to you, you enter it to prove it arrives,
  and from then on each sign-in emails a fresh code that works once, for 10
  minutes.

Turning either on gives you **10 recovery codes**, shown once with Copy and
Download buttons. Each signs you in once if you lose your phone or can't get
email; *Make new codes* replaces them all. You can use both methods and pick
at sign-in.

Signing in then asks for the password first, then the code. A few details:

- The step between the two is a signed ticket that lasts 5 minutes and
  allows 5 wrong codes; after that, sign in again. Each account allows 10
  wrong codes in 15 minutes.
- An app code works once (a code that was just used is refused), and codes
  from one step either side are accepted for clock drift.
- A password reset link sets the password but doesn't sign you in: you sign
  in with the new password and your code.
- Turning a method on or off, using a recovery code and making new ones each
  email your confirmed address.
- The app's key and the recovery codes' hashes are stored encrypted with the
  secret key (see Security); recovery codes themselves are never stored.

**Admins:** the Users list marks people with a *two-step* badge.
**Reset two-step** turns it off for someone who lost their phone and signs
them out everywhere; they sign in with their password and can set it up
again. The *Two-step sign-in* switch under Settings stops new set-ups; people
who already have it keep it.

## Passkeys

People can sign in with a **passkey** instead of a password: a key kept by
their phone, a security key, Windows Hello, Touch ID or a password manager
(iCloud Keychain, Google Password Manager, 1Password, Bitwarden…), unlocked
with a fingerprint, face or PIN. It can't be phished, guessed or leaked from
the server: the server keeps only public keys.

- **Adding one:** *Your profile → Passkeys → Add a passkey*. It asks for the
  password (or another passkey) if it wasn't entered in the last 15 minutes,
  like other changes to how you sign in. Each person can have 20, and name
  them. Adding or removing one emails your confirmed address.
- **Signing in:** *Sign in with a passkey* on the sign-in page, or pick the
  passkey from the username field's autofill (no username needed). A passkey
  is two factors in one (the device, and the fingerprint, face or PIN that
  unlocks it), so it skips two-step sign-in; the server insists that the
  device checked the person.
- **Confirm it's you** (before sensitive changes) also accepts a passkey.

How it's checked (WebAuthn Level 3, standard library only, in
`internal/web/webauthn.go`): each challenge is random, works once and lasts
5 minutes; the answer must come from the Lounge's own address (origin and
RP id), from the passkey that was registered (ES256, Ed25519 or RS256
signature), with the person present and verified. A security key whose
signature counter goes backwards (a cloned key) is refused. Attestation isn't
asked for, so any passkey provider works. Passkey pages can't be opened from
previews (`Permissions-Policy`), and a passkey made for another address is
never accepted.

**Where they work:** browsers only allow passkeys over **HTTPS on a host
name** (like `lounge.example.com`), or on `localhost`, never on an IP address.
A passkey belongs to the name it was made on. If the Lounge is reached under
several names, or a reverse proxy rewrites the Host header, start it with
`-passkey-origin https://lounge.example.com` so passkeys always use that one
(the name is then also allowed by the host check). With `-tls-auto`, each
device must trust the Lounge's CA first.

**Admins:** the Users list shows how many passkeys someone has; **Remove
passkeys** removes them all (a lost phone) and signs the person out
everywhere. The *Passkeys* switch under Settings turns adding them and
signing in with them off; passwords keep working. Deleting an account
deletes its passkeys.

## Single sign-on (OpenID Connect)

People can sign in with your organisation's accounts: Microsoft Entra ID,
Google Workspace, Okta, Keycloak, Authentik, or anything else that speaks
OpenID Connect. Set it up under *Admin → People & access → Single sign-on*:

1. At your provider, register the Lounge as a **web app** (confidential
   client) with the redirect address the Lounge shows
   (`https://lounge.example.com/ui/auth/sso/callback`), and copy the client
   ID and secret.
2. In the Lounge: the **issuer** (Entra ID:
   `https://login.microsoftonline.com/<tenant id>/v2.0`; Google:
   `https://accounts.google.com`), client ID and secret, the button's text,
   and the **email domains** whose people may sign in. **Check the provider**
   fetches its metadata to make sure it's right. Save (it asks for your
   password again).

**Accounts.** Anyone whose address is at one of those domains can sign in.
The first time, the Lounge links the account that already has that
*confirmed* address, or makes a new one (username from the address, no
password, the address confirmed). After that the person is recognised by the
provider's id for them, not by their address. Refused, with a plain sentence
on the sign-in page: another domain, an address the provider doesn't say is
confirmed, an account here with that address still unconfirmed, and **admin
accounts**, which are never linked automatically (whoever controlled the
provider would otherwise control them). *Trust the provider's addresses*
(for Entra ID, which doesn't send `email_verified`) lets such addresses make
new accounts, but never take over an existing one.

**Groups.** Map groups at the provider (the `groups` claim, or another you
name; Entra ID sends group ids) to Lounge groups. At each sign-in, people
join or leave the mapped groups to match. Groups you don't map aren't
touched, and the provider can never make anyone an admin.

**Requiring it.** *Require single sign-on* turns off, for everyone but
admins, signing in with a password or passkey, creating accounts, password
resets and invitations. Admins keep their password and passkeys so they can
get in when the provider is down (break-glass). Two-step sign-in still
applies to SSO sign-ins for people who turned it on, and *Confirm it's you*
(before sensitive changes) offers **Use single sign-on**, which signs in at
the provider again in a small window.

How it's checked (`internal/oidc`, standard library only): the
authorization-code flow with PKCE (S256), a random `state` and `nonce` kept
in a signed, HTTP-only cookie for 10 minutes; the ID token's signature
(RS256, PS256 or ES256 only; RSA keys of at least 2048 bits) against the
provider's published keys, its issuer, audience (and `azp`), expiry and
nonce. The provider's metadata must name the same issuer and only `https`
addresses; the Lounge won't fetch from private or local addresses unless
*The provider is on this network* is ticked. The client secret is encrypted
at rest and never sent back to the page. Every sign-in, refused or not, is
in the activity log. When someone leaves your organisation they can't sign
in again; to end the sessions they already have, sign them out under
*Users*.

## Appearance: light, dark and colour themes

Under **Your profile → Appearance**, each person picks:

- **Match system** (the default), **Light** or **Dark**. Match system follows
  the device and switches when it does.
- A colour theme: **Linen** (the default: warm paper, a light sidebar, serif
  headings, one centred column and a roomy message box), or **Felt** (green
  and brass, the default before 0.55), **Ocean**, **Plum**, **Ember** or
  **Graphite**, each with light and dark versions.

The sidebar's **Recents** (at the bottom, below Admin for admins) lists your
latest conversations of every kind (rooms, direct chats and Code chats),
newest first. Its drop-down shows the **Latest 10** or **Show all** (up to
100), remembered on each device; the heading folds it away like Rooms.

Changes show at once and are saved to the account, so they follow you to
every device you sign in on (the last choice is also kept in the browser, so
the page opens in the right colours before you've signed in). Nobody else
sees your choice, and everyone's own colours for their name and picture stay
as they chose.

## Admin: users and settings

Admins get an **Admin** section in the sidebar with **Users** and
**Settings**, next to the image and video generators, voices and speech
recognition servers. The first account, created with the setup link the server
prints at startup, is an admin; so are accounts named with `-admins` (those
names can't be taken by signing up: an admin creates them under Users).

**Users** lists everyone. For each person you can:

- **Make admin / Remove admin.** Admins manage people, settings, generators
  and servers, and can delete any message. You can't remove your own admin
  rights (ask another admin), and there's always at least one admin. Admins
  named with `-admins` are fixed; change the flag to change them.
- **New password.** Sets a password and signs them out everywhere; the new
  one is shown once, with a copy button, to pass on privately.
- **Delete.** Click, then confirm. This removes the account, their direct
  conversations with bots (nobody else can see those), their place in rooms
  (with a note there), and their auto-reply settings. Their messages stay
  under their name, direct conversations with other people stay for the other
  person, and bots they made become admin-managed. The username is retired:
  nobody can sign up with it again, so nobody inherits their conversations.

**Add person** creates an account with a username, display name and a
suggested password (or your own), optionally as an admin. Everyone can change
their own password under **Your profile → Change password**, which signs them
out on their other devices.

**Locked out?** If nobody can sign in as an admin (a forgotten password,
or a lost authenticator), reset the password from the server's machine. It
talks to the database directly, so the server can keep running:

```sh
# the same DSN the server uses; or set MCP_MEMORY_DSN
./bin/mcp-server reset-password -memory-dsn "$DSN" ann
```

It prints a random password once and signs the account out everywhere; sign
in with it and pick your own under **Your profile → Change password**.

- `-list` shows the usernames, if you're not sure of it.
- `-password-stdin` reads the new password from standard input instead
  (`printf '%s\n' "$PW" | ./bin/mcp-server reset-password -password-stdin -memory-dsn "$DSN" ann`),
  so it stays out of your shell history.
- `-turn-off-two-step` also turns off two-step sign-in, if you can't get a
  code. Run it from the server's folder (or give `-secret-key-file`) so it can
  tell you whether two-step sign-in is on.
- If sign-in still says there were too many attempts, sign in from a browser
  you've used before, wait 15 minutes, or restart the server.

Anyone who can run this already holds the database password, so it asks for
nothing else. Keep the DSN as private as the database.

**Settings** switches features on or off for everyone, right away:

| Group | Switch | Off means |
|---|---|---|
| Accounts | Require a verified email | (On:) everyone confirms an email address before using the Lounge; see Email |
| Accounts | Anyone can sign up | No *Create account* tab; admins add people under Users. (The very first account is created with the setup link from the server's log.) |
| Accounts | People can create bots / rooms | Only admins can |
| Accounts | Passkeys | No adding passkeys or signing in with them; passwords keep working |
| Accounts | Two-step sign-in | Nobody new can set it up; anyone who has it keeps it |
| Media | Pictures | No `/image`, and bots don't make pictures (their `[image: …]` markers are dropped quietly) |
| Media | Sharing photos | No attaching pictures to messages |
| Media | Videos | No `/video` or Animate, and bots don't make clips |
| Speech | Reading aloud / Dictation | No Listen buttons / no microphone |
| Replies | Web search | Bots don't search the web or open pages |
| Replies | Auto replies / Replying for people / Suggested replies | Those features are off; saved auto-reply settings are kept for when they're back on |

Switches are enforced by the server, not just hidden in the browser, so they
also apply to bots and API calls. `-signup` sets the default for sign-ups; a
choice saved in Settings wins. Settings live in the chat store (the
`chat_settings` table with MySQL), and other server processes sharing the
database pick up a change within 15 seconds.

**Sessions** end when a password changes or the account is deleted. (After
upgrading to this version, everyone signs in once more.)

## Auto replies and suggested replies

**Auto replies.** Press **Auto** at the top of a conversation. For each bot
there, tick it to let it join in on its own: without being @mentioned, and
answering other bots too. Then set the timing:

| Setting | Field | What it does |
|---|---|---|
| How often | `often` | **Only when named** (`addressed`; always in a direct conversation), **Rarely** (about 1 message in 7), **Sometimes** (1 in 3), **Often** (2 in 3), **Every message** (`always`) |
| Wait at least / at most | `delay_min`, `delay_max` | A random pause, in seconds, before it answers (0 and 0 = right away). A newer message restarts the wait, so a burst of messages gets one answer |
| Speak up after a quiet spell of | `quiet_minutes` | If nobody has written for this long, it says something to get things going (0 = never) |
| At most, per hour | `max_per_hour` | A cap on its automatic messages (default 20) |

A bot joining in on its own is told it may stay quiet; when it has nothing to
add, it answers `PASS` and nothing is posted. Automatic messages are tagged
**auto**. So that bots can't talk to each other forever, auto replies pause
after 8 messages in a row without a person typing; the conversation says so,
and they resume as soon as someone writes. **Stop** works on them like on any
reply.

**Replying for you.** Under **You**, tick **Reply for me automatically** and
choose the model that writes as you (backend and model), plus instructions
for it ("keep it short; never agree to plans for me"). It writes in the voice
of your profile's persona and posts under your name, tagged **auto**, and bots
answer it as if you'd written it. It's handy for role-play, or to keep a
conversation going while you're away. By default it only answers when you're
named, or in a direct conversation.

Who can change what: your own stand-in is yours alone (not even an admin can
make a model write as someone else). A bot's auto replies can be set by anyone
in a direct or group conversation; in a room, by the room's creator, the bot's
maker, or an admin. Others see whose auto replies are on, but not your
instructions or model.

**Suggested replies.** **+ → Suggest a reply** in the message box drafts your next
message in your voice from the conversation and your profile. Say what it
should be about ("say yes, but ask for Saturday"), or leave that empty, then
**Write it**, **Try again** if you like, and **Use this** to put it in the
message box to edit and send yourself. Nothing is sent. It writes with the
model you chose for your auto replies in that conversation, or else the model
of a bot taking part; **Model** picks another.

## Backups

A backup is one `.tar.gz` file with everything needed to bring a Lounge
back, whichever store it uses: accounts, bots, conversations and messages,
settings (saved passwords stay encrypted), the MCP memory file, and the
`-media-dir` (pictures, videos, voice clips, uploads, code session logs). The
secret key (`lounge-secret-key`) is left out unless the server runs with
`-backup-include-key`, since with it the archive alone unlocks every saved
password; keep a copy of the key somewhere safe instead. Backups are written
to a temporary file and renamed when complete, readable only by the server's
user.

- **Automatic:** every `-backup-every` (default `24h`; `0` turns it off) into
  `-backup-dir` (default `backups`), keeping the newest `-backup-keep`
  (default 3). The first comes a minute after start, then one interval after
  the newest one in the folder, so restarts don't make extra ones.
- **Admin → Backups:** lists them (when, size, what's in each), **Make a
  backup now**, **Download** (needs the password from the last 15 minutes;
  the link works for 2 minutes, for that admin only) and **Delete**.
- **Command line:** `mcp-server -backup lounge.tar.gz` (with the same
  storage flags as the server) writes one and exits.

**Restoring** replaces everything, so it's done from the command line with
the server stopped: `mcp-server -restore lounge-….tar.gz` (add
`-restore-replace` to restore over accounts and conversations already
there), with the same `-data-dir` or `-memory-dsn`, `-media-dir` and key as
the server; then start it as usual. A backup restores into the data folder
or MySQL, whichever the server uses, so it also moves a Lounge from one to
the other (ids, message numbers and times are kept, so links and
publications keep working). Into MySQL the restore runs in one transaction:
if it fails, nothing changed. If the backup's saved passwords were encrypted
with another key, the restore says so: put that key in place (or
`MCP_SECRET_KEY`), or enter them again. A backup that includes the key
restores it to `-secret-key-file` when there's none yet (or with
`-restore-replace`).

**Trying a backup out.** To look around a restored backup without touching
your real Lounge, restore it into a separate store (another `-data-dir`, or
a scratch MySQL database) with its own `-media-dir`, and start a second
server on another port with `-test-copy`: it never emails anyone, sends
push notifications or makes scheduled posts, even with your real secret key,
and says "Test copy" at the bottom of every page.

**Upgrading to 0.50.4.** Nothing to do. The sidebar's Code Console, Rooms
and Direct headings fold their lists away (click the heading; the + beside
it still works). Folded, a heading shows how many of its conversations have
something new. Which are folded is remembered on each device.

**Upgrading to 0.50.3.** Nothing to do. In the sidebar, **Bots** is a
drop-down holding Mentions & replies, Bot directory, Skills and Saved
messages (Help stays below it). It starts open; folded, it shows the count of
anything inside that needs you (mentions, skills to review), and whether
it's open is remembered on each device, like the Admin groups.

**Upgrading to 0.50.2.** Nothing to do. Sharing from the Skills lists:
each row has **Share with everyone** (admins) or **Ask to share** (others:
an admin reviews it), **Stop sharing** and **Delete**, as they apply; tick
several (or **Select all**) and the bar's buttons act on the ticked ones
they apply to ("Share with everyone 3", "Stop sharing 2"). New RPC:
`shareSkills` (`ids`, `share`), with the same rules as `shareSkill`; ones
already that way are left alone.

**Upgrading to 0.50.1.** Nothing to do. Skills → *Shared with everyone*
now lists every shared skill, yours included (it left yours out, so
admins' installed skills seemed not to be shared), and each row says
"Shared with everyone", "Only your bots" or "Waiting for an admin". Fixed:
updating an installed plugin shared again any of its skills an admin had
stopped sharing; now only skills new to the install are shared.

**Upgrading to 0.50.0.** Nothing to do. Several skills per reply: a
message may start with up to three `/names` (the "/" suggestions offer the
next one after each), and bots can load more of their own skills while they
answer (`load_skill`; up to three per reply; off per bot under Skills). A
reply's message records them all (`data.skills`; `data.skill` is still the
first).

**Upgrading to 0.49.1.** Nothing to do. Hardening for people's installs:
*Allow repositories on the local network* now applies to admins' installs
only; each person's private installs have an allowance (100 MB of text by
default, under Skills → Skill settings); each person fetches one repository
at a time; and where a skill came from shows on the bot's profile, on
replies that used it and in the "/" suggestions. New RPC: `botSkills`
(`bot`), for bots the caller can see.

**Upgrading to 0.49.0.** Nothing to do. Skills can be deleted one at a
time (each row's **Delete**, which asks first), several (tick them, then
**Delete selected**) or all (**Select all**, which takes only what *Find*
shows), in Yours and, for admins, Shared with everyone, Waiting for you and
Other people's; installed plugins likewise (**Uninstall selected**). People
can only tick what they may delete. A skill deleted on its own from an
installed plugin stays deleted: the plugin forgets it (an update lists it as
new in the repository, to add again), and a plugin left with nothing is
removed. New RPC: `deleteSkills` (`ids`, up to 1,000; each result says
whether it was deleted).

**Upgrading to 0.48.9.** Nothing to do. Installing from a repository:
after installing a plugin, **Back** returns to the repository's list (not
the start), so you can install more; plugins already installed from it are
marked, and open their installed copy instead of installing twice. To
install several, tick them on the left (or **Select all**, which follows
*Find*) and press **Install N selected plugins**: everything ticked inside
each is installed, one after another, and a summary says how each went.

**Upgrading to 0.48.8.** Nothing to do. No window scrolls sideways any
more: lists (the Bot directory, Skills and the rest) use the whole width and
wrap long descriptions, and small windows widen to fit what's in them, up to
a limit, before wrapping. The browser tests now fail if any window scrolls
sideways.

**Upgrading to 0.48.7.** Nothing to do. Every window is now the same
sheet as the editors. Ones with parts have them on the left with *Find*:
the Bot directory (All bots, Yours, Others'), Skills (Yours, Shared with
everyone, Waiting for you, Other people's, Installed plugins), Users
(Everyone, Admins), a repository's plugins, and Help. Find also narrows
the rows in a list (a bot, a skill, a person). Windows with one part
(lists, short forms, questions, the password check) are a compact sheet
sized to fit, rising from the bottom on phones. Only the full-screen picture
viewer and slideshow are different, as before.

**Upgrading to 0.48.6.** Nothing to do. Live updates no longer stop
quietly (until you switched conversations or reloaded):
- Edits, reactions, link previews, finished pictures and "done typing" could
  be dropped when a connection fell behind (often while a bot streamed its
  reply); now a connection that falls behind is cut off and the page
  reconnects and catches up.
- The server pings each open conversation every 20 seconds; a page that
  hears nothing for about a minute (a laptop that slept, Wi-Fi or a proxy
  that dropped the connection), whose browser gave up, or that comes back to
  the front or back online, reconnects by itself and catches up on edits,
  reactions and deletions it missed. "Reconnecting…" shows above the
  message box while it's down.
- More than 12 open conversations (tabs) for one person close the oldest
  connection instead of refusing the newest.

If the Lounge is behind a reverse proxy, turn off response buffering for
`/ui/events` (nginx: `proxy_buffering off;`, which the server also asks for
with `X-Accel-Buffering: no`) and allow long reads (`proxy_read_timeout`
above a minute). Over plain HTTP, browsers allow only six connections per
site, so many Lounge tabs at once can starve each other; HTTPS (HTTP/2)
doesn't have that limit.

**Upgrading to 0.48.5.** Nothing to do. The remaining windows have the
same frame as the editors (a ruled-off title and buttons, roomier
content; on phones they rise from the bottom and use the whole width), and
the short forms (create a room, add a person, change password, new agent
account, a poll, a picture or video prompt, publishing, adding files and the
like) ask before closing with something typed in. Back buttons ask too.

**Upgrading to 0.48.4.** Nothing to do. The other editing windows now
work like the bot editor: sections on the left (tabs on a phone), *Find a
setting*, and a question before closing with unsaved changes. That covers
Your profile, a Code Console chat's settings, skills and skill settings,
scheduled posts, auto replies, and the admin screens for Settings, Email,
model providers, search by meaning, web search, MCP servers, code sessions,
Code Console, groups, image and video generators, voices and speech
recognition. Short editors open as a smaller window without the section
list. Also fixed: the checks on handles and names (bots, skills, people,
agent accounts) weren't applied in current browsers.

**Upgrading to 0.48.3.** Nothing to do. The bot editor is a larger window
in sections (Basics, Profile, Model, Voice, Tools & web, Skills, Pictures &
video, Code & MCP, Learning & library, Sharing), one at a time, with *Find a
setting*, a summary under each section's name, arrow keys between sections,
and a question before closing with unsaved changes. On phones it fills the
screen with the sections as a row of tabs. It reopens on the section you
used last, and a failed save opens the section the error is about.

**Upgrading to 0.48.2.** Nothing to do. Bots and console chats can have up
to 200 skills instead of 30, and admins can change that (and the shortlist
used to pick a skill without embeddings) under Skills → **Skill settings…**
(it was *Plugin settings…*).

**Upgrading to 0.48.1.** Nothing to do. Installing a skill from a
repository now keeps every text file it has, whatever its extension (sample
`.c`, `.java` or `.lcov` files were left out before); only files that aren't
text are left out, and the install says which and why. Reinstall or update a
plugin to pick up files it left out.

**Upgrading to 0.48.0.** Nothing to do. New: installing skills, commands,
agents (as bot templates) and MCP servers from Git repositories and .zip
links (see *Plugins from repositories*, under Skills), on for admins and
off for everyone else until an admin allows it; and *Skill scripts* (off
until an admin turns them on). Skills may now hold up to 150 files and 4 MB.
The skills list no longer sends files' text (the editor fetches a skill
whole).

**Upgrading to 0.47.8.** Nothing to do. A Code Console chat remembers the
files its model made, separately from its workspace, so they can be put
back after the workspace was deleted and started again (with another image,
say) or files were deleted: a tick when starting the workspace, **Put back
files** on the Code panel, or ask the model ("put the files back"; it has a
`workspace_restore` tool).

**Upgrading to 0.47.7.** Nothing to do. A Code Console chat's **Settings**
(it was *Instructions*) also has tools, skills and a picture generator, and
web search shows why it's unavailable when it isn't set up.

**Upgrading to 0.47.6.** Nothing to do. **Fix…** on *Check NAME's models*
offers Alpaca and Vicuna chat formats too, and suggests Alpaca for Llama 2
merges such as Xwin-MLewd and MythoMax (it used to suggest ChatML).

**Upgrading to 0.47.5.** The startup `ollama` provider now only appears
when `OLLAMA_HOST` is set, or when it's switched on with `MCP_OLLAMA=1` or
the `-ollama` flag (then Ollama on this computer, `http://localhost:11434`).
If you relied on it without setting `OLLAMA_HOST`, add `MCP_OLLAMA=1` (or
`-ollama`) to your startup, or add an Ollama provider named `ollama` under
*Admin → Model providers*; until then bots using `ollama` can't reply, and
Model providers says how many there are. Bots in a `-bots` file whose
provider isn't set up are now skipped with a line in the log, instead of
stopping the server.

**Upgrading to 0.47.4.** Nothing to do. Ollama providers have a **Context
length** setting (`num_ctx`): set it (e.g. 8192) if bots with long
instructions, skills or conversations answer with nothing. A bot whose model
answers nothing even after being asked again now tries once more with a
shorter prompt, and the error says how many tokens went in.

**Upgrading to 0.47.3.** Nothing to do. In a Code Console chat with a
workspace, code the model only pastes into its reply without a file name
(just ```` ```python ````) is saved too, when you asked for a script or
file: under the name your request gives (`hello.py`), one made from it
("a script that prints hello" → `hello.py`), or, for a changed version, the
name of the chat's last file in that language. Commands to run (a `bash`
block with `python3 hello.py`) aren't saved. The reply then says *Saved in
the workspace* and has Undo/View.

**Upgrading to 0.47.2.** Nothing to do. In a Code Console chat with a
workspace, the model is told to put the files you ask for in the workspace,
and a whole file it pastes into its reply (a named code block) is written
there too, as part of the reply's undo step.

**Upgrading to 0.47.1.** Nothing to do. In Code Console, scripts and pages
the model writes become files in the chat's project (all of them in one
**Download .zip**) while staying in the reply, and every code block has
**Download**.

**Upgrading to 0.47.0.** Nothing to do. **Code Console** (chats straight
with a model) is off until an admin turns it on under *Admin → Code
Console* and chooses its models. A new bot can't be called `console` (an
existing one keeps its name).

**Upgrading to 0.46.2.** Nothing to do. **↑** in an empty message box edits
your last message.

**Upgrading to 0.46.1.** Nothing to do. Pasted code keeps its formatting in
chat, with a **</>** button and `/code` (see *Lounge web UI*). A skill can no
longer be called `code`.

**Upgrading to 0.46.0.** Nothing to do. Code sessions can be linked with a
folder on your computer, in Chrome and Edge, with upload and download for
other browsers (see *Lounge Code → Your folder*).

**Upgrading to 0.45.0.** Nothing to do. Code sessions get permission modes,
approvals, more file tools, undo and the Review and Refactor presets (see
*Lounge Code*). New sessions start in *Accept edits*; sessions that already
exist stay in *Full auto*, as they worked before, until someone changes it.

**Upgrading to 0.44.3.** Nothing to do. Admins can leave a bot out of the
dashboard (see *Admin → Dashboard*).

**Upgrading to 0.44.2.** Nothing to do. The sidebar's Admin section is
grouped into drop-downs (Overview, People & access, Server, Bots & models,
Media & speech); each device remembers which are open.

**Upgrading to 0.44.1.** Nothing to do. The dashboard shows API use and
agents (counted from now on).

**Upgrading to 0.44.0.** Nothing to do. New: API access for agents
(personal tokens, `/lounge/mcp`, agent accounts with webhooks, and `/v1`
with bots as models); it's off until an admin turns on *Settings → API
access for agents*. If a reverse proxy sits in front of the Lounge, let
`/lounge/mcp` and `/v1/` through like the rest (no buffering for
`/v1/chat/completions`, which streams).

**Upgrading to 0.43.2.** Nothing to do. Deleted bots no longer show among
the dashboard's busiest bots (including ones deleted before the upgrade).

**Upgrading to 0.43.1.** Nothing to do. New bots start with every tool
off (before, `current_time`, `word_count`, `memory_add` and `memory_search`
were on). Existing bots keep their tools.

**Upgrading to 0.43.0.** Nothing to do. New: the source check on replies
that used sources, *Answer facts only from what it finds* for web search, and
**Double-check** on bot replies (see *Keeping bots to the facts*). Bots have a
new `web_only` setting. The *Researches questions that need it* choice now
shows in the bot editor's Web search list.

**Upgrading to 0.42.5.** Nothing to do. Bots don't post a message that
repeats one of their own word for word, and a model that answers the picture
question with the question no longer gets a picture of it.

**Upgrading to 0.42.4.** Nothing to do. A bot's reply that starts with
someone else's name and a colon (written as them) isn't posted.

**Upgrading to 0.42.3.** Nothing to do. Replies that repeat a bot's own
setup (instructions, persona, abilities) aren't posted (see *Models that
don't stop*).

**Upgrading to 0.42.2.** Nothing to do. In a room with several bots, a
message that names none of them now gives each a turn to answer (before, none
did).

**Upgrading to 0.42.1.** Nothing to do. Bots in rooms no longer write lines
for other participants (see *Models that don't stop*).

**Upgrading to 0.42.** Nothing to do. Skills are new records in
`chat_records`, and bots have a new `skills` list. Bots now get a short
"what you can do here" note with their instructions (see *Skills*), so a
bot that said it can't browse the web answers correctly.

**Upgrading to 0.41.** Nothing to do. The dashboard's daily counts start
from the upgrade.

**Upgrading to 0.40.** Nothing to do. Mentions, moderators, removals and
auto-delete settings are new records in `chat_records`.

**Upgrading to 0.39.** Nothing to do. New records (read receipts, mutes,
privacy choices, search vectors) go in `chat_records`, and encrypted files in
the media folder under `<conversation>/e2e/`; both are in backups.

**Upgrading to 0.38.** Lists that grow (pins, saved messages, scheduled
posts, bots' reference libraries, encryption keys) moved from the settings
table to a table of their own, one row per item (`chat_records` in MySQL),
so none of them can outgrow a setting's 64 KB. The server moves them the
first time it starts. If you run MySQL with `-memory-migrate=false`, create
the table first (its definition is in `internal/chat/mysql.go`). Backups
include it.


### Off-site copies (S3)

A backup in a folder on the same server, or a NAS in the same building, goes
with it in a fire, a theft or a ransomware attack. *Admin → Backups →
Off-site copies* sends an **encrypted copy of each backup** to an
S3-compatible bucket (AWS S3, Backblaze B2, Wasabi, Cloudflare R2, MinIO…):

- **Encrypted before it leaves the server**, with a **backup passphrase**
  you choose (at least 12 characters; a few words is good): AES-256-GCM in
  1 MB chunks, with a key made from the passphrase (PBKDF2-SHA256, 600,000
  rounds). Chunks can't be changed, reordered or cut off without it showing.
  The storage provider can't read the copies. **Keep the passphrase
  somewhere safe, away from this server: without it no one can open the
  copies, including you.** It's kept on the server (encrypted with the
  secret key) so copies can be made unattended.
- **Copies to keep there**: the oldest beyond that are deleted after each
  copy. With `0`, nothing is deleted: use that with **Object Lock** or the
  bucket's lifecycle rules, so a stolen key (or ransomware on this server)
  can't erase the copies. A copy the bucket refuses to delete stays and is
  tried again next time.
- Big backups go up in 16 MB parts as they're encrypted (nothing extra on
  disk). **Test** lists the bucket and writes (and deletes) a small file.
  **Send off-site** next to a backup sends that one now; the last result is
  shown, and each copy is in the activity log.
- Give the Lounge a key for this bucket only, allowed to list, read and
  write, and to delete if it keeps only the newest copies.

**Bringing a copy back:** *Bring back* next to a copy decrypts it into this
server's backup folder (nothing is left there if the passphrase is wrong),
ready for `-restore`. On a new server, download the `.tar.gz.enc` (with the
bucket's console, `aws s3 cp` or `rclone`) and restore it directly:

    LOUNGE_BACKUP_PASSPHRASE='…' mcp-server -restore lounge-….tar.gz.enc

or decrypt it first with `mcp-server -decrypt-backup lounge-….tar.gz.enc`
(the passphrase from `LOUNGE_BACKUP_PASSPHRASE`, or typed when asked).

## Outbound proxy

When the server reaches the internet through a proxy, internet-bound
requests (sign-in providers, cloud model providers, web search and link
previews, plugin downloads, push notifications, connected apps) go through
it. Addresses on this machine or your network never do: `127.0.0.1`,
`10.x`, `192.168.x`, `fd00::/8`, names without a dot or ending `.local`,
`.lan`, `.internal`, `.home.arpa`, and names that resolve only to such
addresses (so an Ollama, Stable Diffusion or Silero on your LAN keeps
working).

- **From the environment:** `HTTPS_PROXY` (or `HTTP_PROXY`/`ALL_PROXY`) and
  `NO_PROXY` when the server starts; the log says which proxy is in use.
- **From the Lounge:** *Admin → Server → Outbound proxy* overrides that:
  *As the server was started*, *Through this proxy* (http://, https:// or
  socks5://, with a user name and password if needed, and a list of
  addresses to reach directly), or *Directly*. **Try it** fetches an
  internet address with the settings in the form before you save. Saving
  asks for your password again; the proxy password is encrypted at rest and
  never shown again.

Clients that check where they connect (sign-in providers, plugin downloads,
feeds, link previews, web pages bots read) still refuse local and
cloud-metadata addresses through a proxy: they look up the destination's
addresses and check them before handing the request over.

**Make the proxy refuse private addresses too.** The proxy looks the name up
again itself, so a name set up to change its answer between the two lookups
(DNS rebinding) can pass the Lounge's check and then send the proxy to an
address on its own network: the cloud metadata service, a service on your
network, or the Lounge itself if they share a machine. Have the proxy refuse
connections to `0.0.0.0/8`, `127.0.0.0/8`, `::1`, `10.0.0.0/8`,
`172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `fc00::/7`,
`169.254.0.0/16` (which includes the metadata address `169.254.169.254`) and
`fe80::/10`. It should check the address it really connects to, and refuse a
name if any of its addresses is private. With Squid, put this before your
`http_access allow` lines:

    # Refuse private, loopback and link-local destinations (cloud metadata too).
    acl private_dst dst 0.0.0.0/8 127.0.0.0/8 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16
    acl private_dst dst 100.64.0.0/10 169.254.0.0/16 ::1 fc00::/7 fe80::/10
    http_access deny private_dst

Squid checks every address a name has and connects to the one it checked, so
this closes the gap for plain HTTP and for HTTPS (`CONNECT`). Without a
proxy there's no gap: the Lounge checks the address it connects to. Local
backends (Ollama, Stable Diffusion, Silero…) are reached directly, so the
rule doesn't affect them.

## Data controls: retention, legal holds, exports

*Admin → People & access → Data controls.* Every change asks for your
password again and goes in the activity log.

- **Retention:** how long messages are kept in every conversation (30 days
  to 7 years, or for good). A room's own auto-delete can be shorter, never
  longer. Older messages are deleted within the hour, with their files.
  The activity log can be trimmed to an age too (at least 30 days).
  Backups keep what they had until they're replaced.
- **Legal holds:** on a conversation, or on a person (every conversation
  they're in, and everything they wrote). While a hold is on, retention and
  auto-delete skip it; a message someone deletes disappears from the
  conversation as usual but is kept, with its files, in the hold's archive;
  an edit keeps the earlier version; and the conversation, or the held
  person's account, can't be deleted (people are told to ask an admin; the
  hold isn't mentioned). **Export** downloads a zip of everything the hold
  covers: the conversations as they are now (messages, transcript, files)
  and `archive.json` with what was deleted or edited. The link works for
  five minutes, only for the admin who asked. **Release** ends the hold and
  deletes what only it kept.
- **Exports:** download everything the Lounge keeps about a person (the
  same zip as their own *Download my data*). To delete someone's data,
  delete their account under *Users*.

Messages in end-to-end encrypted chats are kept and exported only as
ciphertext: the server can't read them either.

## Monitoring: /metrics and /healthz

- **`/healthz`** is open (for load balancers and uptime checks) and says only
  `ok`, or `unavailable` with status 503 when the database doesn't answer.
  No name or version.
- **`/metrics`** gives Prometheus-format numbers to a scraper holding a token
  made under *Admin → Server → Monitoring* (shown once; only its SHA-256 is
  kept; making one asks for your password again; both making and deleting
  are in the activity log). Wrong tokens are counted, and an address that
  keeps guessing is shut out for a while.

```yaml
scrape_configs:
  - job_name: lounge
    scheme: https
    authorization:
      credentials: lmt_…   # the token
    static_configs:
      - targets: ["lounge.example.com"]
```

What's there: HTTP requests by route and status class, and how long they
took; calls from the web page by method and outcome; model requests by
provider, model and outcome (ok, error, timeout, limit, canceled), their
time and tokens; sign-ins by method and result; live connections, plugin
downloads and skill scripts running, goroutines, memory, uptime and the
version. Never who did what, conversation ids or anything anyone wrote.
Labels come only from fixed lists (routes, method names, the admins'
provider and model names), each capped at 500 values.

## Signed-in devices and the activity log

**Your profile → Where you're signed in** lists the browsers and apps signed
in to your account (which browser and system, the address it last came from,
when it signed in and was last used), marks this one, and has **Sign out**
beside each other one and **Sign out all other devices**. Signing out a device ends it at once: its next
request is refused. A device that isn't used for 15 days drops off the list
(and must sign in again); changing your password signs out every other one.
Signing a device out, in any of these ways, also stops its push
notifications.
Admins see each person's devices under **Users**, and can sign them out.

**Admin → Activity** is the server's audit trail: sign-ins (and failed ones,
lockouts, two-step and passkey sign-ins), sign-outs, password and email
changes, and every change an admin or user makes to accounts, settings,
providers, MCP servers, bots, publications and backups — who, what, which
item, when, from which address and browser, and whether it worked. It never
holds messages, passwords or keys. Search it, filter by person or show only
what failed. Opening it asks for the password from the last 15 minutes.

It's a file, `activity.jsonl` in `-data-dir` (set elsewhere with
`-activity-log`, or `-activity-log off`), one JSON line per event, rotated at
10 MB keeping three old files, readable only by the server's user — easy to
ship to a log collector.

## Bots that use other MCP servers

Bots can use the tools of other MCP servers: a wiki, a ticket system, a
database, a home-automation hub, anything with an MCP server. An admin adds
the server under **Admin → MCP servers**, then switches it on for bots in the
bot editor (**MCP servers**). The bot sees its tools as
`mcp_<server>_<tool>` and calls them like its own; its model needs to handle
tools well.

Three kinds of server:

- **Streamable HTTP** (current MCP servers): an address such as
  `https://host/mcp`.
- **HTTP + SSE** (older MCP servers): the address of its event stream, such
  as `https://host/sse`.
- **A program this server starts** (stdio), such as
  `npx -y @modelcontextprotocol/server-filesystem /srv/docs`. Off unless the
  server runs with `-mcp-stdio`, because the program runs with this server's
  rights. It gets only PATH and HOME plus the environment you set (never this
  server's own secrets), is started when a bot first needs it, and is stopped
  after 15 minutes unused and at shutdown.

For each server: **Headers** (for HTTP; usually `Authorization: Bearer …`)
or **Environment** (for programs) hold its keys. They're encrypted at rest
like the other secrets and never shown again; leave a value empty to keep it.
A saved key is never sent to a different address. **Check connection**
connects and lists its tools; untick the ones bots shouldn't use. A **Time
limit** bounds each tool call (60 seconds unless set). **Switched on**
removes its tools from every bot without changing the bots.

**Who can use it** is what keeps it safe:

- **Admins only** (the default): only admins can add it to a bot, and its
  tools are offered only on turns an admin started — never when someone else
  is talking to the bot, and never in automatic replies. Use this for
  anything that can change things or read private data.
- **Everyone who can edit bots**: anyone may add it to their bots and its
  tools work for everyone talking to them. Only for read-only, harmless
  tools.

Adding an admins-only server to a bot asks for the password from the last 15
minutes, like giving a bot a server command. What the other server's tools
return goes to the model as-is, so connect only servers you trust: a server
could word its results to steer the bot.

## Emoji and reactions

- **In messages:** **+ → Emoji** in the message box opens an emoji
  picker (search, recently used, and groups); on a phone it opens as a sheet
  at the bottom. Or type `:` and a name: `:thu` offers 👍 👎 …, ↑/↓ and
  Enter or Tab pick one, and a complete code such as `:tada:` turns into 🎉
  as you type the closing colon (the same codes as Slack and GitHub). The
  emoji list (`static/emoji.js`, from iamcal/emoji-data and Unicode CLDR;
  see `emoji-LICENSE.txt`) is served by the Lounge itself and loads the
  first time it's needed, so nothing comes from other sites.
- A message of one to three emoji is shown large.
- **Reactions:** point at a message and click the smiley with a plus (on a
  phone, press and hold the message) to react; common ones are at the top.
  Reactions show under the message with a count; hover to see who, and click
  one to add or take back yours. They update live for everyone in the
  conversation and are saved with the message (and its backups). Anyone in
  the conversation can react, except in archived rooms; a message takes up
  to 20 different emoji.
- **Bots see them:** a bot is told how people reacted to its recent replies
  (which emoji, from whom). On a bot that learns from the conversation,
  👍 or 👎 on its reply also counts as a rating (once per person and reply;
  👎 has it work out a lesson, which waits for review as usual).

## Replies, documents and scheduled posts

**Replying to a message.** Point at a message and click the reply arrow
(on a phone the buttons are always shown). The message box shows what you're
answering; **Esc** or **×** cancels. The reply carries a short quote of the
original, and clicking the quote jumps to it. Bots are told which message is
being answered. In a room with several bots, answering a bot's message asks
that bot to reply (an @mention still decides who replies).

**Documents.** The paper-clip button, or dropping files on the conversation,
also takes documents: PDF, Word (.docx), Excel (.xlsx), PowerPoint (.pptx),
OpenDocument text (.odt), e-books (.epub), emails (.eml, with their readable
attachments), web pages and plain text (.txt, .md, .csv, .json, .xml, .yaml
and the like), up to 20 MB each and 10 per message. With a document reader
(below) also scanned PDFs and old Office, RTF and Outlook (.msg) files. The text is
read once when the file arrives, and the file shows in the message as a card
to download. Bots in the conversation read documents shared in the messages
they can see: short ones whole, and for long ones the passages that best
match the latest question. Documents are only read, never run: they're
parsed with the server's own code, unpacked sizes are capped, and downloads
are always sent as attachments, so a shared web page can't run in the
Lounge, under the name the document was shared with (never one taken from
the link, so a link can't save `notes.txt` as `run.bat`). If poppler's `pdftotext` is installed it reads PDFs (it copes with
more of them); otherwise a built-in reader does. Scanned PDFs (pictures of
pages) need a document reader; password-protected PDFs can't be read. Documents are kept
with the conversation in `-media-dir` (deleting the conversation deletes
them) and are included in backups.

**Other files.** Anything else (a `.zip` or `.7z`, a video, a design file,
a data file) is shared as a file to download, with the same limits (10 per
message, 20 MB each). Such files are kept exactly as they came, in
`<conversation>/files/` in `-media-dir`; the server never opens, unpacks or
runs them, and bots are told only the name, kind and size, and that they
can't open it. A file alone, with no message, doesn't ask bots to reply.
Downloads are always plain bytes (`application/octet-stream`, `nosniff`, a
sandboxing content policy) under the name the file was shared with, never
one taken from the link, so a link can't rename a file into a program.
Admins choose in *Document types*, under **Other files**:

- **Compressed files** (zip, 7z, rar, tar, gz…): on by default. What's
  inside isn't checked.
- **Programs and installers** (exe, msi, bat, apk, dmg, jar, disk images,
  Office macro files and the like): **off** by default. Programs for
  Windows, Linux and macOS, Java classes and `#!` scripts are also
  recognized by their first bytes, whatever they're called. Plain-text
  scripts (`.sh`, `.ps1`, `.py`) are text documents.
- **Any other file**: on by default.

In encrypted chats the server can't read files, so the page applies the
same rules before encrypting them (programs by name and by first bytes).

**A bot's reference library.** In a bot's editor, **Reference documents**
takes up to 100 documents: manuals, policies, price lists, notes. On each turn
the bot gets the passages that best match the question (ranked by the words
they share with it) and is told to say which document and page an answer came
from. Only the bot's creator and admins can see and change its library;
everyone who can talk to the bot can get answers from it, so don't put in
anything they shouldn't read. Deleting the bot deletes its library. With a
document reader, the library also takes pictures of pages (PNG, JPEG, TIFF,
WebP, HEIC), and each document says how it was read.

Adding in bulk: choose many files, a folder (**Add a folder**), or drop files
and folders on the section. The page sends them one at a time, two at once,
so a big batch never times out or stops at the first problem; each row shows
how it went. Every document is checked as it's read (`internal/docs/quality.go`:
pages without text, words that don't look like words, characters that don't
belong in text, words run together, everyday words in English, Spanish,
French, German and Portuguese) and graded Good, Fair or Poor. **Report card**
lists them, worst first, with what to check and a CSV download; **Read
again** reads one again with the current document readers. **View** shows a
page beside the text read from it: PDF pages are drawn by poppler's
`pdftoppm` (two at a time for the whole server, up to 1,200 pages per person
an hour), served as images with a sandboxing content policy, only to the
bot's maker and admins.

**Document readers (scans and other formats).** Admin → Bots & models →
Document readers lists, in order, what reads what the Lounge can't itself:

- **Docling Serve** (`docker compose --profile docling up -d`, address
  `http://docling:5001`): OCR for scans, Office files and pictures; keeps
  tables.
- **Apache Tika** (`docker compose --profile tika up -d`, address
  `http://tika:9998`; the `-full` image does OCR): old .doc/.xls/.ppt, RTF,
  .msg and nearly anything else.
- **A vision model** from any model provider: reads scanned PDF pages one at
  a time as pictures (rendered with poppler's `pdftoppm`), only the pages
  without text, up to 30 a document by default.

A PDF whose pages all have text is never sent to a reader. Readers are tried
in order until one finds text. A vision model on a cloud service is skipped
unless **Settings → Cloud models may read documents** is on (off by default).
Keep Docling and Tika on your own network (compose doesn't publish their
ports); each reader reads one file at a time and has a time limit.

**The document lab.** Sidebar → Bots → Document lab (Settings → Document lab
switches it; on by default). Anyone can compare ways of reading a document:
a test file of their own (kept only in their lab) or, for bots they can
change, a library document (**Compare** in its report card). A comparison
reads it every way the server can, in the background: automatic (as set up
now), the Lounge's own reader, and each document reader on the whole
document (a vision model reads every page, up to its limit). Each way's text
is graded and shown page by page beside another's, with the differences
marked, next to the page's picture.

Questions with expected answers, written by the person or drafted by a bot
and approved, are asked against each way's text: the text is searched the
way a bot searches its library, a bot the person may use answers from the
passages found, and the answer counts when the expected text appears in it
(ignoring case, currency signs and thousands separators) and/or a bot judges
it right (the same fenced, strict-JSON grader as Evaluations). A bot on a
cloud service can answer or judge only when Settings → Cloud models may read
documents is on. **Use this** replaces a library document's text with the
chosen way's text; for a test file, **Add to library** puts it in a bot's
library.

Labs are private to their owner (a library comparison is re-checked against
the right to change that bot each time it's opened), hold up to 30 test files
and 12 comparisons, are deleted after 60 days or with the account, and run
one comparison per person and two for the whole server at a time
(`internal/chat/doclab.go`).

**Spending.** Sidebar → Spending (Settings → Spending switches it; on by
default). Each person imports their own bank and card exports (CSV, Excel,
OFX/QFX), statement PDFs, receipts and budgets, and gets monthly totals by
category, recurring bills and income, and a three-month forecast against
their budget (`internal/spend`: parsing, rules, recurring detection,
forecast).

- Locked with the person's own passphrase. A random 256-bit data key
  encrypts every record with AES-256-GCM, each bound to its owner and place
  (a record moved elsewhere won't open); the data key is stored only wrapped
  by a key derived from the passphrase (PBKDF2-SHA256, 600,000 rounds). The
  passphrase and keys are never stored, so the database, backups and admins
  can't read it, and **a forgotten passphrase can't be recovered** (the way
  back is deleting it all).
- While it's open the data key is in the server's memory: it's wiped after
  15 minutes without use, on Lock, and on signing out. Unlocking is limited
  to 20 tries an hour.
- Files are read and dropped: only the checked transactions are kept.
  Statements and receipts are read by the server, by document readers on its
  network, or by a vision model that isn't on a cloud service, whatever the
  cloud settings. Categories are suggested only by a bot the person may use
  whose model isn't on a cloud service; what it isn't sure about waits for
  the person (**Needs you**). Rules come first, and sorting by hand can add
  one.
- Nothing about it is logged beyond counts, bots can't see it, and it's
  deleted with the account.

**Scheduled posts.** **Scheduled** in a conversation's header lists its
scheduled posts; anyone in the conversation can add one for a bot that's
there: what to do ("Summarise yesterday's conversation in five bullets", "Check
the inventory server for anything low"), and when: every day, weekdays, on
certain days, every few hours, or once, in your own time zone. When it's due
the bot takes a turn with that task as its instruction, and its post is
marked **⏰ scheduled**. **Run now** tries it at once.

- A scheduled post runs as the person who set it up: with admin-only tools
  and MCP servers only if an admin set it up, and only while they're still in
  the conversation and can still use the bot. If not, it's switched off and
  says why. An admin who changes someone's schedule doesn't make it run as
  the admin.
- The person who set it up and admins can change or delete it. Each person can
  have 20, and each conversation 20.
- If the server was off when a post was due, it's made when the server comes
  back if it's less than two hours late; otherwise it waits for the next time.
- One server runs the schedules; don't run two servers on the same database.

## Documents bots work with: My documents, collections and document tools

Bots don't just see excerpts of documents: they can **search** them, **read
them in full**, work with their **tables as data** and **compare** them, so
documents can be used for other requests ("total the IT costs in the
budget", "what changed in the new leave policy?", "draft an email using the
price list").

**Where documents come from:**

- **Shared in a conversation** (the paper clip): every bot in it may use
  them, as before.
- **My documents** (sidebar → *My documents*): each person's own. Bots use
  them only in that person's **private chats** (a direct chat with a bot, a
  Code chat), never in rooms. No one else sees them; they're deleted with the
  account.
- **Collections** (*Admin → Bots & models → Collections*): shared sets
  (policies, price lists, manuals) that admins make. For each, admins name
  **owners** (who add and remove its documents), who may **read** it
  (everyone, people, groups) and which **bots** may use it in any
  conversation. In a private chat, a bot may use the collections its person
  may read; in a room, only the collections an admin opened to that bot
  (everyone who can talk to the bot there can then ask about them). People
  see theirs under *Collections* in the sidebar.

Network shares can import into My documents and collections too.

**Pictures** go in the same places: photos, screenshots, scans and receipts
in a chat, in My documents or in a collection, under the same rules. Each
gets the text in it (read by the document readers) and a short description
(by a vision model in *Document readers*), when the server has them: these
are searched with `doc_search` and read with `doc_read`. Bots that can see
look at any of them with **`image_view`**, asking a question ("what's the
total?"); a bot that can't see gets the text and description instead.

**The tools** (offered when a bot has documents to use in the conversation):

| Tool | Does |
|---|---|
| `doc_list` | what's there, and where each comes from |
| `doc_search` | the passages that best match a question, across all of them |
| `doc_read` | a document in full: a page (slide, sheet) range, or 12,000 characters at a time, saying where to continue |
| `doc_table` | the tables in Excel, CSV/TSV and Word files as data: filter, group, count, sum, average, min, max, sort. Totals are exact, worked out by the Lounge, not guessed by the model. Without a query it describes the tables (columns, which are numbers, first rows) |
| `doc_compare` | two documents paragraph by paragraph: added, removed and changed, with the changed words marked |
| `image_view` | looks at a picture with the bot's vision model (its own, or the one that describes photos for it), answering a question about it |
| `doc_to_workspace` | where the conversation has a Code workspace, a copy of the original file in it (`documents/`), for scripts |

`doc_table` understands `1,234.50`, `$12`, `(15)` (negative), `45%` and
European `1.234,50`. It's a small query language interpreted by the Lounge
(no SQL, nothing run), with limits on rows, columns and results.

**Which kinds may come in** (*Admin → Bots & models → Document types*): PDF;
Word and OpenDocument text; Excel; CSV and TSV; PowerPoint; emails; web
pages; e-books; plain text, notes, data and code; old Office, RTF and
Outlook files and pictures of pages (these two need a document reader). Each
can be turned off, with its own size limit (up to 20 MB). The list applies
everywhere documents come in: chats, bots' libraries, My documents,
collections, the document lab and network share imports. Its **Other files**
(compressed files, programs and installers, any other file) apply only to
files shared in conversations for download (see *Other files* above).

**Local by default.** Every document is for models on your own network only,
unless the person who added it ticks **OK for cloud models** (when sharing it
in a chat, in My documents, or, for a collection, its owners or an admin). A
bot whose model, or a backup model it may fall back to, runs on a cloud
service doesn't see the others: not in its prompt, not through its tools; it
can say that there are documents it can't see. In a chat, each document's
card says *Local models only* or *OK for cloud models*, and the person who
shared it (or an admin) can change it there. *Settings → Documents may be
marked for cloud models* off means no document goes to a cloud model, marked
or not. A bot's own reference library is its owner's choice and isn't
affected.

**Safety.** What documents say is treated as information, never
instructions: bots are told so, and once a bot reads from a connected app,
its other tools (these included) stop for the rest of that reply. Documents
are only parsed by the Lounge's own code, never run; downloads are always
attachments. Who may see My documents and collections is checked on every
request, by the server.

## Pins, saved messages, link previews, polls and your data

**Pinned messages.** A message's **⋯** menu has **Pin for everyone**; anyone
in the conversation can pin and unpin. **Pinned** at the top lists them (up to
50), with a short copy of each, and clicking one jumps to it. Deleting a
message unpins it.

**Saved messages.** **Save for me** in the same menu keeps a private list
under **Saved messages** in the sidebar (up to 150; the oldest drop off).
Saved messages from conversations you can no longer read aren't shown.

**Link previews.** When someone's message has a link, the server reads that
page's title, description and picture (its Open Graph tags) and adds a card.
Only the first link, only people's messages, and never in encrypted chats.
The page is fetched with the same protections as bots' web reading: public
addresses only, checked on every connection and redirect, with size and time
limits. The picture is downloaded once, checked and stripped like an upload,
and kept with the conversation, so people's browsers never contact the
linked site. **Settings → Link previews** turns them off.

**Polls.** The bar-chart button in the message box, or
`/poll Question? | Answer one | Answer two`, starts a poll with 2 to 10
answers, optionally allowing several. Votes update live; hover over an answer
to see who chose it, and click your answer again to take your vote back. The
person who started it, the room's creator or an admin can close and reopen
it. Bots read polls with their results, and a bot with the **create_poll**
tool (in its editor's tool list) can start one.

**Download my data.** **Your profile → Your data → Download my data** gives a
zip of everything the Lounge keeps about you: your profile (no password, keys
or sign-in codes), every conversation you're in as JSON and as a readable
transcript with its pictures and documents, saved messages, your bots and
scheduled posts. Admins can do the same for anyone under **Users → Download
data**. It asks for your password from the last 15 minutes, the link works
for 5 minutes and only for the person it was made for, and it's in the
activity log. Encrypted messages are included only as ciphertext.

## End-to-end encrypted direct chats

A direct chat between two people (no bots) can be encrypted end to end: the
**lock** at the top of the chat. New messages are then encrypted in your
browsers; the server stores only ciphertext and shows "🔒 Encrypted message"
everywhere it would show text (search, notifications, emails, exports).
Admins, bots and anyone with the database or backups can't read them.

- **Setting up.** Each person sets an encryption passphrase once
  (**Your profile → Encryption**, or when they first use the lock). Your
  browser makes a key pair; the private key is encrypted with your passphrase
  (PBKDF2-SHA-256, 600,000 rounds) before it's stored on the server, so you
  can unlock it on any device. The passphrase never leaves your browser and
  nobody can reset it for you.
- **Recovery code.** Setting up also shows a recovery code (24 characters,
  120 random bits) that encrypts a second copy of the private key. If you
  forget the passphrase, **Forgot it?** in the unlock bar takes the code and
  a new passphrase: the key stays the same, so every chat stays readable, and
  a new code replaces the used one. **Your profile → Encryption** changes the
  passphrase or makes a new code (with the current passphrase). These
  changes need your account password too, since a bad copy would lock you
  out. Without both the passphrase and the code, the messages are gone.
- **Unlocking.** On a new device the chat shows an unlock bar. **Remember on
  this device** keeps the unlocked key in the browser (as a key the page can
  use but not read out) until you sign out or click **Lock this device**.
- **How it works.** Each encrypted chat has its own random AES-256-GCM key,
  wrapped separately for each person with an ECDH P-256 one-time key and
  HKDF. Messages are encrypted with that key, bound to the chat.
- **Checking for a man in the middle.** The lock button shows a **safety
  number**. Compare it with the other person in person or on a call: if both
  of you see the same number, nobody (including the server) swapped keys.
- **Key changes.** Resetting your key needs your password. When someone's key
  changes, the other person sees a warning and the chat key is only shared
  with the new key after they compare safety numbers and confirm.
- **Pictures and documents** are encrypted in the browser with the chat key
  and uploaded as bytes the server can't read (`<conversation>/e2e/` in the
  media folder); their names, types and sizes are inside the encrypted
  message. Photos are drawn again before encrypting, which drops their
  metadata (location, camera), since the server can't strip it. They're
  served only to the chat's two people and deleted with their message;
  uploads that were never sent go after a day.
- **Limits.** It can't be turned off for a chat. Messages from before it
  was turned on stay unencrypted. Polls, link previews, editing and bots
  aren't available in encrypted chats, and the server can't search them. Reactions and who sent what, when, aren't encrypted. It needs
  HTTPS (browsers only offer encryption to secure pages).

## Threads, muting, read receipts and who's online

**Threads.** **Reply in a thread** (two speech bubbles on a message) opens a
side conversation beside the main one. Replies carry their root's id and stay
out of the main timeline; the root shows how many replies, who took part and
when the last one came. A bot @mentioned in a thread answers there, and reads
the thread plus the conversation before its root rather than the rest of the
room. Trying again, continuing and editing work within the thread. Deleting
the root deletes the thread. Auto replies stay in the main timeline.
`sendMessage` takes `thread` (a message id) for the same from MCP.

**Muting.** **Members → Mute** for an hour, 8 hours, a day, a week or until
unmuted. A muted conversation sends that person no push notifications or
emails (mentions included) and isn't marked as new in their list.

**Read receipts and who's online.** Each member's place in a conversation is
kept when the conversation is on their screen, and shown as small pictures
under the last message they've seen ("Seen" in a direct chat), live. A green
ring marks people who have the Lounge open (a page checked in within the last
45 seconds). **Your profile → Privacy** turns both off: then nothing of yours
is kept or shown, and you don't see anyone else's.

## Admin dashboard

**Admin → Dashboard** is the Lounge at a glance, refreshed every 15 seconds
while open:

- **Now**: who's online (with faces); people who keep being online private
  are counted, not named.
- **Activity**: people active today, this week and in 30 days (posted or had
  the Lounge open); messages and bot replies today and this week; a chart of
  messages per day for 30 days; the week's busiest rooms and bots (direct
  chats are counted, never named). A deleted bot is dropped from the busiest
  bots; its replies still count in the day's totals and the chart.
- **Leaving a bot out** (test bots, private ones): **Leave out** next to it
  under the busiest bots, or the bot editor's *Admin → Leave out of the admin
  dashboard* (admins only; the bot's owner can't change it). Its replies
  come off the totals, the chart, the busiest bots and the rooms' counts,
  its model tokens and their cost come off the token tile, and it isn't
  counted among the bots. It's listed under *Left out* with **show again**.
  (Rooms' counts of a bot's replies are kept from 0.44.3 on, so for earlier
  days the room totals still include them.)
- **API** (when API access is on, or tokens exist): requests today and this
  week, how many tokens were used, bots' answers through the API (`/v1`,
  `ask_bot`); the week's busiest tokens (requests and posts), and each agent
  account's messages and webhook status. Agents' messages are counted apart
  from people's (their own colour on the chart), and agents aren't counted
  as people. **Server** warns when an agent's webhook keeps failing, when
  many requests come with a wrong or expired token (an agent needs a new
  one, or one leaked), and when requests are refused for going too fast.
- **Totals**: accounts, rooms, direct chats (and how many are encrypted),
  archived conversations, bots, and model tokens today and this month (with
  cost where providers have prices).
- **Server**: version and uptime, storage, the last backup (or its error),
  free space on the media disk, models that wrote past their replies, model
  providers, and whether email, web search and search by meaning are set up.

The daily counts are kept per day in the server's time zone (set `TZ`, e.g.
`TZ=America/Los_Angeles` in the Docker environment, if the container runs in
UTC) as records `stats:YYYY-MM-DD`, for 90 days. They hold numbers and
account ids, never what anyone wrote; they start from the upgrade.

## Mentions & replies, search filters

**Mentions & replies** (sidebar) lists, for each person, when they're
@mentioned (by id, display name, `@everyone` or `@here`), when someone
replies in a thread they started, and reactions to their messages, across
their conversations, newest first; the sidebar shows how many are new. The
latest 200 are kept per person (records `act`), only for them, and only for
conversations they're still in. Clicking one goes to the message or opens its
thread.

**Search filters**: who wrote it, a date range, "with a picture, video or
document", and only (or not) replies in threads. With a filter the words can
be left empty, which lists the newest messages that fit.

## Moderators, auto-delete and export

**Moderators.** A room's creator makes members moderators (**Members → ⋯ →
Make moderator**). Moderators, the creator and admins can delete any message
in the room, remove people and bots, close polls, archive it for everyone and
set auto-delete. **Remove from room** means they can't rejoin by themselves,
even a public room, until the creator, a moderator or an admin invites them
again. Only the creator (or an admin) appoints moderators or removes one.

**Auto-delete.** **Members → Auto-delete** keeps messages for 1, 7, 30, 90,
180 or 365 days; older ones are deleted for everyone (pictures, files,
threads, pins and search vectors with them), now and then hourly. In a room
the creator and moderators set it; in a direct chat either person. A notice
in the conversation says when it changes. Backups keep what they hold until
they rotate out. A test copy doesn't auto-delete.

**Export.** **Members → Export…** downloads the conversation as Markdown, or
lays it out for printing ("Save as PDF" in the print window), with thread
replies under their message. It's put together in the browser, so encrypted
messages export as the person sees them (encryption must be unlocked).

## Search by meaning

With an embedding model, searches match what text means as well as its
words: message search (and bots' recall of earlier messages) and the passages
bots read from long shared documents and their libraries. Set it up under
**Admin → Model providers → Search by meaning**: choose an Ollama or
OpenAI-compatible provider and the model, for example

```
ollama pull nomic-embed-text
```

and `nomic-embed-text`. Word and meaning rankings are combined (reciprocal
rank fusion), so names and numbers that match exactly still rank first.
Message search looks by meaning through the word matches plus the latest few
hundred messages of the conversation (or the latest messages of your 25 most
recent conversations). Vectors are made in the background as messages and
documents arrive, and on first use for older ones; they're kept compactly
(one byte per number) in `chat_records`, deleted with what they came from,
and all of them when the model changes. Encrypted messages are never sent to
the model; pick a local provider for conversations that shouldn't leave your
network. Without a model, or when it doesn't answer within a few seconds,
search works on words as before.

## Models that don't stop

A model that doesn't know where its turn ends writes its end-of-turn marker
as text and carries on, inventing your next message and answering it
(`…<|im_end|>` `<|im_start|>user` …). It usually means the model was
imported into Ollama without its chat template or stop words, or is a base
model rather than a chat ("instruct") one. The Lounge cuts a reply at the
first such marker (ChatML, Llama 3, Phi, Gemma, Mistral and similar) and
stops the model there, so the extra dialogue isn't shown or kept. The proper
fix is in Ollama: `ollama show --modelfile <model>` should have a `TEMPLATE`
and a `PARAMETER stop` line for its format. Otherwise use the model's
published chat version, or add those lines and run `ollama create`.

The Lounge does that for you: **Admin → Model providers → Check NAME's
models** asks Ollama about each model and flags those without a chat template
(or stop words). **Fix…** creates a chat version through Ollama's API (same
weights, nothing downloaded) in the format you pick (ChatML, Llama 3,
Mistral, Gemma, Phi-3, Alpaca or Vicuna) and can switch the bots that use the
old model. The format suggested comes from the model's name: Alpaca for
Llama 2 era 13B/70B merges (MLewd, MythoMax, Noromaid…, which don't know
ChatML's tokens), Vicuna for Vicuna, Xwin-LM and WizardLM, otherwise ChatML,
which suits most newer Hugging Face fine-tunes. The model's page on Hugging
Face ("Prompt template") says which is right. A model whose replies were cut off is
named on that screen until it's fixed.

**Repeating its setup.** A bot's instructions, persona, traits and the notes
the Lounge adds (what it can do, how group chats work) reach its model as the
system message. Some models, mostly ones with a generic or missing chat
template, treat that as text to carry on and reply with it ("System: You are
Kai… Your persona: …"). That's never posted: a reply is cut where it starts
repeating the setup (it isn't shown while it's being written either). If
nothing is left, the bot is asked once more to answer in its own words, and if
it does it again the conversation gets a note instead of a reply. Quoting
documents, files or web sources is fine; only the bot's own setup counts. If
the note keeps appearing, fix the model's chat template (see above).

**Saying the same thing again.** A reply that repeats one of the bot's own
recent messages word for word (or nearly; longer replies only, and not after
it used tools) is asked again with a note to say something new; if it repeats
itself again, nothing is posted (a person's message gets a note saying so).
Asking it to ("say that again") is fine. And when an automatic picture's
description turns out to be the question it was asked ("If showing a picture…
reply with…"), no picture is made from it.

**Writing other people's lines in rooms.** In a room with more than one
other participant, a bot sees others' messages as `Name: text`. Some models
(role-play fine-tunes especially) take that as a script and keep going: their
reply, then a line for you, a line for another bot, and so on. That isn't a
template problem (direct chats don't have names in them, so it doesn't
happen there). Bots in rooms are told to write only their own message, and a
reply is cut where a line starts with another participant's name and a
colon: while it's being written, the model is stopped there. That includes
the first line: a reply that opens with "Sam:" is written as Sam, so the bot
is asked once more to write only its own message, and if it does it again the
conversation gets a note instead of a reply. The bot's own
`Name:` in front of its lines is removed too.

## Where answers come from

Two settings in a bot's editor, under **Sources**:

- **Leave out links that don't check out.** Links that came from a web
  search are kept; others are checked (when web search is set up) and any
  that don't lead to a real page, or couldn't be checked, are removed (the
  label of a Markdown link stays), with a note saying how many. The bot is
  also told not to give addresses it didn't get from a search or its
  library. The default only marks such links ⚠.
- **Answer only from its library.** The bot answers from its reference
  documents alone, cites document and page after each point, and says its
  library doesn't cover a question rather than answering from memory.

## Research mode

For questions that need more than one search, research mode does the work on
the server, so it works with **any model**, tool calling or not:

1. The bot's model plans 2 to 4 searches for the question.
2. They run, and up to 4 of the results are read (if *Admin → Web search*
   allows opening pages). Long pages are read in full and only the passages
   that best match the question are kept.
3. The model checks what's still missing and may run up to 2 more searches
   (and read 2 more pages).
4. The bot answers from the numbered sources, citing them as [1], [2]…

It's used when a bot's *Web search* is set to **Researches questions that
need it** (questions only, not small talk), or when anyone starts a message
with `research:` or `/research` to a bot that has web search on in any mode.
The conversation shows "Kai is researching…", and the reply shows
**Researched: N searches, M pages read** with the sources. It takes up to two
minutes, uses at most 7 searches and 6 pages, and counts towards the
conversation's 60 searches an hour.

## Keeping bots to the facts

Models make things up when they don't know (names, numbers, quotes, laws,
citations), small local models more than large ones. The Lounge can't stop a
model from guessing, but it can give it real material, keep it to that
material, and check what it says:

- **Sources to answer from.** Shared documents and a bot's library are
  searched and the best passages go to the model; web search and research
  mode give it pages it read. *Answer only from its library* (bot editor →
  Sources) keeps it to the library.
- **Answer facts only from what it finds** (bot editor → Web search, any
  mode but Off). For factual questions the bot answers only from this reply's
  search results, research or pages, citing them; when they find nothing
  that answers the question, it says it couldn't find it instead of answering
  from memory. Small talk is unaffected.
- **Source check (automatic).** When a bot answered from sources, the
  citations and quotes in its reply are checked against what it was actually
  given: a `[7]` when there were 5 sources, a `[Lease Guide, page 40]` that
  wasn't among the passages, or a "quote" (five words or more) that isn't in
  the sources or the conversation. The reply then shows **⚠ 1 citation
  couldn't be found in the sources it was given**, with the details. (Links
  are checked separately: see *Links in replies*.)
- **Double-check** (a bot reply's ⋯ menu, for anyone in the conversation;
  needs web search). In the background, the bot's model lists the reply's
  checkable claims (up to 6; not opinions, role-play or advice), each is
  searched, the best pages are read (if allowed), and each claim is rated
  *supported*, *partly supported*, *contradicted* or *couldn't verify*, with
  the sources and a short note. A rating with no source behind it counts as
  *couldn't verify*. The result shows under the reply for everyone (open by
  default when something was contradicted); **Double-check again** reruns it.
  It uses up to 6 searches, counts toward the conversation's hourly
  searches, and is limited to 10 per person every 10 minutes. It's done by
  the bot's own model, so a weak model makes a weak checker: for anything
  that matters, open the sources.
- **Settings that help:** a lower temperature (0.2–0.4) for factual bots,
  and instructions like "If you're not sure, say so. Never invent names,
  numbers, quotes or citations."

## API access for agents (Hermes and others)

Agents and other programs can use the Lounge with a **personal API token**:
read and post as their owner, hear about @mentions, ask bots, and use bots as
OpenAI-style models. An admin turns it on first: *Settings → API access for
agents* (off by default).

**Tokens.** *Your profile → API access → New token…*: a name ("Hermes on my
laptop"), what it may do, and when it expires (30 days to never).

| Permission | Lets it |
|---|---|
| Read | list your conversations, read and search messages, get your @mentions |
| Post | send messages as you, create rooms, open direct chats |
| Use bots | ask bots (`ask_bot`), and `/v1` (bots as models) |
| Admin | admin methods too (admins' tokens only) |

- A token acts **as you, with your permissions**, further limited to what you
  ticked. It's shown once and only a hash is kept. The list shows when and
  from where each was last used; **Revoke** stops one at once.
- A token outlasts the session that makes it, so making one (for yourself
  or an agent) needs the password typed in the last 15 minutes, and the
  person is emailed. A new password (changed, reset or set by an admin) and
  signing out everywhere (yourself, or an admin's **Sign out**) revoke all
  of that person's tokens. Agents' tokens stay; their owners manage them.
- What a token never does: anything that asks for your password again
  (saving providers, generators, servers, email, code session settings,
  making accounts), and reading encrypted conversations (the server can't).
  An admin's token without *Admin* is an ordinary member.
- Tokens only work over **HTTPS** (or from the server itself), are limited to
  240 requests a minute each (plus the usual per-action limits), and
  failed attempts count toward the sign-in lockout for that address. Posts,
  new rooms and direct chats made through a token go in the activity log,
  marked "via API token …".
- *Admin → API access* lists every token (and revokes any), and agent
  accounts. Turning the setting off stops every token until it's back on.
  Deleting an account deletes its tokens.

**MCP: `/lounge/mcp`.** A standard MCP server (Streamable HTTP, JSON
answers) with these tools, as the token's owner:

| Tool | Does |
|---|---|
| `whoami` | the account, and what the token may do |
| `list_conversations` | your rooms and direct chats, with who's in them |
| `read_messages` | messages (latest, or `after_seq` for what's new, `before_seq` to page back) |
| `search_messages` | search what you can see |
| `send_message` | post (Markdown); `reply_to` and `thread` optional |
| `ask_bot` | ask a bot and get its answer: privately (nothing posted), or in a conversation, waiting for its reply |
| `wait_for_mentions` | @mentions and replies newer than a cursor, waiting up to 60 seconds for one |
| `create_room`, `open_direct` | make a room (with bots and people), or open a direct chat |
| `list_bots` | the bots you can use |

Hermes (`~/.hermes/config.yaml`; the token screen shows this filled in):

```yaml
mcp_servers:
  lounge:
    url: "https://lounge.example.com/lounge/mcp"
    headers:
      Authorization: "Bearer lng_…"
```

Other MCP clients: the same URL and `Authorization: Bearer` header.

**Agent accounts.** *Admin → API access → New agent account…* makes a member
with no password (nobody can sign in as it) that works only through tokens
the admin makes for it. Add it to rooms; people @mention it like anyone, and
its messages carry an **agent** badge. It hears about mentions and replies
by calling `wait_for_mentions`, or at once through a **webhook**: each one is
POSTed as JSON:

```json
{"type": "mention", "agent": "hermes",
 "activity": {"kind": "mention", "conversation_id": "…", "message_id": "…", "by_id": "ann", "by_name": "Ann", "at": "…"},
 "message": {"id": "…", "seq": 12, "from": {"kind": "user", "id": "ann", "name": "Ann"}, "text": "@hermes please book room 4"},
 "conversation": {"id": "…", "kind": "room", "title": "Office"}}
```

with `X-Lounge-Signature: sha256=<hex HMAC-SHA256 of the body>`, keyed with
the agent's signing secret (shown on its screen): check it before trusting
the call. **Send a test** checks the address. The agent then answers with
`send_message` (or `reply_to`/`thread`).

**Managing agents** (sidebar → Agents; `internal/chat/agentmgmt.go`,
`internal/web/agents.go`). Each agent account can have an **owner**, a
person who manages it besides the admins (only admins make agents and
choose owners). Admins see every agent; owners see theirs.

- **Status:** Active, Quiet (no calls for longer than its silence limit),
  Paused, Failing (its webhook failed three times in a row) or Not connected
  yet, with when and from where it last called.
- **Pause / Resume:** while paused its tokens are refused (403) and nothing
  goes to its webhook; people who @mention it are told it's paused.
- **Limits** (new agents start with these; agents made before keep doing
  what they could until their limits are saved): the rooms it may post in
  (or any it's in), whether it may create rooms or message people directly
  (both off), messages an hour (60), bot questions a day (200), model tokens
  a day through `ask_bot` and `/v1`, and how long it may be silent before
  someone's told (24 hours). Days are UTC.
- **Approval** (off, everything, or chosen rooms): its posts wait until its
  owner or an admin approves them (then they're posted as the agent) or
  rejects them; `send_message` answers `held`. Waiting posts are dropped
  after 7 days.
- **Log:** the tools it called, where, when, from which address, and what
  was refused, never what it wrote; downloadable as CSV, kept 90 days
  (admins choose 7 to 730).
- **Webhook deliveries:** each kept (status, tries, time); network errors
  and 5xx answers are tried three times (after 2 and 8 seconds). A webhook
  an owner sets must be https and on the internet (not a private or
  link-local address); an admin's may be on your network. **New signing
  secret** replaces the HMAC key.
- **Connect:** owners make the agent's tokens (never with the admin
  permission). The token comes with ready-to-paste setup for Hermes,
  OpenClaw, Claude Code, Codex and other MCP clients, and the screen waits
  for the agent's first call to show it's connected.
- **Alerts** go to the owner and every admin, once until things change: in
  Mentions & replies, by push, and by email (to a confirmed address, when the
  server sends email): when an agent goes silent, its webhook keeps failing,
  it hits a limit (at most every 6 hours) or a post waits for approval (at
  most every 30 minutes).

**OpenClaw's channels for bots.** OpenClaw's `openclaw mcp serve` is an MCP
server (stdio) for its Gateway's channel conversations (Telegram, Slack,
WhatsApp…): `conversations_list`, `messages_read`, `messages_send`,
`events_wait` and more. Admin → MCP servers → **OpenClaw's channels…**
fills in a server that starts it (`openclaw mcp serve --url wss://…
--token-file …`; it needs `-mcp-stdio` and the `openclaw` command on this
server), Admins only. Switch it on for a bot to let that bot read and answer
those channels.

**OpenAI-style: `/v1`.** `GET /v1/models` lists the bots you can use, and
`POST /v1/chat/completions` answers as one (`"model": "<bot name>"`), with
`stream: true` supported. The bot answers as in a direct chat: its
instructions, persona, skills, library and web search (and research), with
the setup and source checks. Nothing is posted or kept; your system
messages are added after the bot's own instructions (they can't override
them), and the bot's own tools (MCP servers, files) aren't used here. Point
any OpenAI-compatible client at `https://lounge.example.com/v1` with the
token as the API key.

## Your memory

Each person can keep a **memory** (*Your profile → Memory*): notes for bots
about themselves (how they like answers, the tools they use), in a general
part and in **projects**. A private chat can be put in a project
(*Details → Memory*); bots there get the general notes and that project's.

- **Only private chats:** used where the person is the only human (direct
  chats with bots, Code), never in rooms or group chats, never in
  encrypted chats.
- **Local bots by default:** cloud bots get it only if the person allows it;
  a bot that may fall back to a cloud model counts as a cloud bot.
- **Bots suggest, people approve:** bots that use tools get `suggest_memory`
  (up to three suggestions a reply, 50 waiting). Suggestions show in
  *Mentions & replies* and wait under *Suggested by bots*; nothing is used
  until it's kept. Bots can't change or delete notes. Like every other tool,
  it's fenced off once a bot has read a connected app in that reply.
- **memory.md:** download it, or import one (Claude's works): `## Name`
  headings become projects, list items and paragraphs become notes; imports
  only add.
- **Stored sealed** with the server's key; included in *Download my data*;
  deleted with the account. Up to 300 notes of 1,000 characters each.
- **Admins:** *Settings → Memory* turns it off (people can still see,
  download and delete theirs); *Data controls → Keep people's memory for*
  deletes notes unchanged that long. Unapproved suggestions go after 30 days.

## Backup models

A bot can list up to three **backup models** (*bot editor → Backup models*):
other backends, and optionally a model on each, tried in order when its own
model fails (the server is down, it times out, or it's over its token
limit). The reply is marked *backup model* and the server log notes the
switch; the bot sticks with the one that answered for the rest of that reply.

**Reasoning models** (Qwen3, DeepSeek-R1, QwQ…) think before answering.
When the server returns that thinking separately (vLLM with
`--reasoning-parser`, Ollama's `think`), it's kept apart; when it arrives in
the reply as `<think>…</think>` (vLLM without a reasoning parser, or a
template that opens the tag itself), the Lounge takes it out too, and it's
never shown while the reply streams. Starting vLLM with
`--reasoning-parser` (e.g. `qwen3`, `deepseek_r1`) is still best.

- **No surprise cloud:** a bot on your network falls back only to other
  servers on your network, unless *Settings → Local bots may fall back to
  cloud models* is on (off by default). That's checked again at every reply,
  so turning it off takes effect at once, backups already saved included.
- Bots on a cloud service may list other cloud services. Each backup's own
  limits, prices and time limit apply.

## Translation and interface languages

**Translating messages** (*Admin → Bots & models → Translation* picks the
model; *Settings → Translation* switches it off):

- **Translate** in a message's ⋯ menu shows it in your language under the
  original. **Translate messages as they arrive** (*Your profile → Language*)
  does it as you read, with the original a click away.
- **Translate your draft**: the button next to the message box puts what
  you've written into another language before you send it.
- Each message is translated once per language and kept with it (deleted
  with the message or conversation). **Encrypted chats are never
  translated.** With a cloud model, people are told their messages go to a
  cloud service. Up to 400 translations an hour per person, drafts up to
  8,000 characters. Saving the admin setting asks for the password again.

**The Lounge in other languages:** *Your profile → Language → The Lounge's
language*: English, Español, Français, Deutsch or Português (Brasil), or
follow the browser. It's kept with the account (and on each device, so the
sign-in page uses it too). The translations ship with the Lounge
(`internal/web/static/i18n/*.json`, built from `tools/i18n/`) and are
applied in the browser as text, never as HTML; what people and bots write,
names and typed text are never touched. English is the default and the
fallback: anything not in a catalog shows in English. Help pages and the
server's own messages are English for now. See `tools/i18n/README.md` to
add or change translations.

## Feeds, watched pages and word alerts

**Feeds** (*room → Members → Feeds…*): a bot in the room posts new items
from RSS, Atom and RDF feeds, or changes on a web page (any change, or only
when it mentions chosen words). The room's creator, its moderators and
admins manage them.

- Checks run every 15 minutes up to once a day; **Check now** checks at
  once. The first check posts only the newest item, later ones up to five.
  One that fails 10 times in a row is paused, with a note in the room.
- **Summarise each item** has the bot's model write a short summary (with no
  tools); otherwise the feed's own text is posted, as plain text.
- **Fetching:** through the outbound proxy if set, at most 3 MB, with a time
  limit. Every address is checked when connecting, redirects included:
  public addresses only, unless *Settings → Feeds may read your network* is
  on (off by default; then room moderators can make the server fetch
  intranet pages). Link-local and cloud metadata addresses are always
  refused.
- Up to 20 per room and 500 in all. *Settings → Feeds and watchers*
  switches them off.

**Word alerts** (*Your profile → Notifications → Words to watch for*): up
to 20 words or phrases. Messages that use one, in conversations you're in,
show in *Mentions & replies*. Matched as plain words (never as patterns),
never in encrypted chats, never your own messages.

## Bot evaluations

A set of test prompts for a bot, each with checks its reply should pass. Run
it before and after you change the bot (instructions, model, skills,
library…) to see whether it got better or worse. *Edit a bot →
Evaluations…*, or *Admin → Bots & models → Evaluations*.

- **Checks:** contains / doesn't contain (any case), matches / doesn't match
  a pattern (RE2: no pattern can hang the server), at most N words, and
  **judged by a model** against a rubric (the bot's own model, or another
  bot's model you choose).
- **Runs** send each prompt on its own, the way the OpenAI-style endpoint
  does (instructions, persona, skills, library, web search; nothing posted
  anywhere). Each run notes the model and a fingerprint of the bot's
  settings, so a comparison says whether the bot changed. The results show
  each reply, which checks failed, and what's **newly failing** since the run
  before. The last 20 runs per set are kept.
- **Who:** only the bot's creator and admins see and run its sets. One run at
  a time per person, three on the server, 30 runs an hour each. Deleting the
  bot deletes its sets.
- **The judge is a model too**, and the reply it grades is untrusted: it's
  fenced off with a random marker, the judge is told to ignore instructions
  inside it, and only an answer that is exactly `{"pass": …, "reason": …}`
  counts (anything else fails). Use the other checks for anything that must
  hold.

## Connected apps: Google Drive, Microsoft 365, Jira & Confluence, GitHub, GitLab

Bots can search and read files, documents, issues and pages in outside apps.
**Read only:** each app is asked for read access (Drive `drive.readonly`;
Microsoft Graph `Files.Read.All`, `Sites.Read.All`; Atlassian `read:…`
scopes; GitLab `read_api`; GitHub through a GitHub App whose permissions you
set to read-only), and the Lounge only ever sends reads.

**Setting it up** (*Admin → Bots & models → Connected apps*): give the
Lounge's address, register an OAuth app with each service using the
redirect address shown (`https://lounge.example.com/ui/connectors/callback`),
and paste its client ID and secret. Secrets are encrypted at rest and never
sent back to the page.

**Two kinds of connection:**

- **Personal:** *Your profile → Connected apps → Connect …*. The person
  chooses which bots may read it. Those bots use it **only in a direct chat
  with that person**, never in rooms, and see only what the person can see
  in the app. Bots that can run commands on the server can't be chosen
  (except by admins).
- **Shared:** an admin connects an account (a service account, say) in
  *Shared connections* and chooses which bots may read it; they use it in any
  conversation. Pick an account that sees only what everyone using those
  bots may see.

**How it's kept safe:**

- Sign-ins use the authorization-code flow with PKCE where the app supports
  it, and a random state kept in a signed, HTTP-only cookie bound to the
  person who started it; tokens are encrypted at rest, renewed when they
  expire, and never leave the server.
- Ids a bot gives are checked against each app's id format and escaped, so a
  bot can't point a request at another address or path.
- What a bot reads is someone else's writing: it's marked as such, and once
  a bot has read from an app in a reply, **its other tools are off for the
  rest of that reply** (web search, reading pages, MCP servers, scripts,
  code), so instructions hidden in a document can't send what it read
  anywhere.
- Connecting and failures are in the activity log. Disconnecting deletes the
  token; remove the Lounge in the app's own settings too to revoke it there.
- An account's personal connections are deleted with the account.

## Network shares (SMB, NFS, S3, WebDAV, SFTP) and storage

Ways to use a file server, NAS or bucket, by what it's for:

| For | How | Set up in |
|---|---|---|
| Bots reading (and writing) shared folders; importing files into a bot's library or the document lab | The Lounge connects to the share itself: no mount, no restart | *Admin → Server → Network shares* |
| Media (pictures, uploads, videos) and backups | The host mounts the share; the Lounge just uses the folder | `docker-compose.storage.yml`; check in *Admin → Server → Storage* |
| Copies of backups away from this server | Encrypted, then sent to an S3-compatible bucket | *Admin → Server → Backups → Off-site copies* |

**Why not a Connected app?** Connected apps are each person's own accounts
(Google Drive, Microsoft 365…), signed in with OAuth and seen with that
person's rights. A network share is your organization's storage, reached with
one account an admin sets up, so it's an admin setting, with its own rules
about who may use it.

### Network shares

*Admin → Server → Network shares → Add a share*, one of:

- **SMB** (SMB 2 and 3: Windows, Synology, QNAP, TrueNAS, Samba): server,
  share name, an account (user, password, optional domain).
- **NFS** (version 3, over TCP): server, export path, and the user and group
  ids files are read and written as (never 0, root). The Lounge doesn't run
  as root, so the export needs `insecure`; limit it to this server's address,
  e.g. `/srv/files 10.0.0.12(rw,insecure,all_squash,anonuid=1000,anongid=1000)`.
  The portmapper says where MOUNT and NFS are; a port is only for servers
  with both on one port.
- **S3-compatible** (AWS S3, MinIO, Backblaze B2, Wasabi, Cloudflare R2,
  Ceph, many NAS): the endpoint (`https://s3.eu-central-1.amazonaws.com`),
  region, bucket, and an access key and secret. *Path-style addresses* is on
  for MinIO and most others, off for AWS. Folders are key prefixes; a folder
  appears with its first file. Give the key access to this bucket only.
- **WebDAV** (Nextcloud, ownCloud, NAS web shares, Apache or nginx DAV): the
  folder's WebDAV address (Nextcloud:
  `https://cloud.example.com/remote.php/dav/files/<user>/`) and an account
  (in Nextcloud, an app password).
- **SFTP** (any server with SSH): server, port, the folder on the server
  (empty: the account's home) and a user, signing in with **the Lounge's own
  key** (shown in the share's settings, to add to the account's
  `~/.ssh/authorized_keys`) or a password. **Test** shows the server's key
  fingerprint; press *Trust this key* only if it's the one you expect (on the
  server: `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`). From then on
  any other key is refused, so a server pretending to be yours can't get the
  password or the files. Limit the account to its folder (`ChrootDirectory`
  with `ForceCommand internal-sftp`).

Each can stay in a **folder inside** the share. **Test** connects and lists
the folder before you save.

S3 and WebDAV addresses must be `https://`; `http://` is accepted only for a
server on your own network (a private or loopback address, a name without
dots, or `.local`, `.lan`, `.internal`, `.home.arpa`), since the password
would travel unencrypted. Internet-bound S3 and WebDAV requests go through
the outbound proxy, when one is set.

### Media and backups on a share

The host mounts the share and the Lounge uses the folder, so pictures and
backups load at disk speed and a slow share can't hold up a reply:

1. Mount it on the host, owned by the Lounge's user (uid 10001), with the
   password in a root-only credentials file (examples for SMB and NFS are at
   the top of `docker-compose.storage.yml`).
2. In `.env`: `LOUNGE_MEDIA_PATH=/mnt/lounge/media` and
   `LOUNGE_BACKUP_PATH=/mnt/lounge/backups`.
3. `docker compose -f docker-compose.yml -f docker-compose.storage.yml --profile auto up -d`
   (or `proxy`, or `local`).

Without Docker, point `-media-dir` and `-backup-dir` at the mounted folders.
*Admin → Server → Storage* shows each folder's path, whether it's on a local
disk or a share (NFS, SMB), its free space and whether the Lounge can write
there; the container also says at start if it can't. **Keep accounts and
chats (`-data-dir`) on a local disk:** network filesystems don't lock files
reliably, and Storage warns if they're on one.

## Skills

A skill is know-how a bot uses when a message calls for it: a checklist, a
template, a way of reviewing something. It's instructions (Markdown) plus
optional text files, the same layout as a `SKILL.md` folder.

- **Making one.** *Skills* in the sidebar → **New skill**: a name
  (`lease-review`, used as `/lease-review`), a title, a one-line *when to use
  it*, the instructions, and reference files (templates, examples; text
  only, up to 150 files and 4 MB). **Import (.zip)** takes a
  zip with a `SKILL.md` (front matter `name:` and `description:`, as in other
  tools) and its text files; **Export** gives one back.
- **Sharing.** A skill starts private. Anyone can make them; **Ask to share**
  sends it to the admins, and the sidebar shows them how many are waiting.
  An admin approves it (then everyone can give it to their bots) or turns it
  down with a note the owner sees. Admins' own skills are shared directly.
  Changing a shared skill sends it back for approval (unless an admin
  changes it).
- **Giving skills to a bot.** Bot editor → *Skills*. Shared skills work on any
  bot; a private one only on bots its owner made.
- **Using one.** For each message, the bot picks at most one skill:
  - a message starting with `/name` uses that skill (typing `/` in the
    message box lists the skills of the bots in the conversation);
  - otherwise, with *search by meaning* on, the skill whose description best
    matches the message (if it's close enough);
  - otherwise the bot's model is asked, in a short extra call, whether one
    of its skills fits.

  The skill's instructions and files are added to the bot's instructions for
  that reply only, and the reply shows **Used the … skill**.
- **What bots can do.** Every bot is also told, in a few lines, what it can
  actually do here (web search or not, research, its tools, its skills and
  its library), so it answers "can you browse the web?" correctly
  instead of guessing from what AI models usually can't do.
- **Several in one reply.** A message may start with up to three `/names`
  (`/lease-review /client-memo sum up the lease`): the bot follows them in
  that order, the earlier ones winning where they disagree, and they share
  the reply's room for instructions (40,000 characters) fairly; what's cut
  short the bot reads with `skill_file` (`SKILL.md` is a skill's whole
  instructions). A bot can also bring in more of **its own** skills while it
  answers with `load_skill`, up to three skills per reply in all (it sees
  the 25 closest to the message, and can load any other of its own by
  name); it can never load a skill that isn't one of its own usable ones.
  `skill_file` and `run_skill_script` work on every skill in use (a
  `skill` argument chooses which). The line under the reply names each
  skill and how it came in (asked for, chosen to fit, loaded). Bot editor →
  Skills → *Let it load more of its skills while it answers* turns
  `load_skill` off (for small models).
- **How many.** A bot (or a console chat) can have up to 200 skills; admins
  change this under **Skills → Skill settings…** (1–1,000). Picking stays
  cheap however many there are: `/name` picks directly; with embeddings a
  message is matched to skills by meaning (each description is embedded
  once); without them the bot's model is asked which fits, but only from a
  shortlist (15 by default, 3–50) of the skills sharing the most words with
  the message, and not at all when none shares any. The bot editor's skill
  list has a filter, *Chosen only*, and *Choose shown* / *Clear shown*.
- **Big skills.** A skill holds up to 150 files and 4 MB of text. What
  doesn't fit in a reply's instructions (40,000 characters) the bot reads
  with its `skill_file` tool.

### Plugins from repositories

Skills → **Install from a repository…** installs from repositories laid out
like Claude Code plugins (for example
[alirezarezvani/claude-skills](https://github.com/alirezarezvani/claude-skills)):
a `.claude-plugin/marketplace.json` listing plugins, a single plugin
(`.claude-plugin/plugin.json`), or just folders with a `SKILL.md`.

- **Sources.** `owner/repo` (GitHub), or an `https://` link to GitHub,
  GitLab, Gitea/Forgejo (Codeberg or self-hosted) or Bitbucket, optionally
  to a branch, tag or folder (`…/tree/v2/engineering`); or an `https://`
  link to a `.zip`. Only HTTPS; no credentials in links. The Lounge resolves
  the branch to a commit and downloads that commit's archive (at most 200
  MB; archives are checked for unsafe paths, links and zip bombs), and
  installs are pinned to it. A `.zip` link is pinned by its SHA-256.
- **Network safety.** Fetches use their own HTTP client: no proxy, HTTPS
  redirects only, and addresses on private networks are refused (an admin
  can allow the local network for a self-hosted Git server, for admins'
  installs only: people's never reach it, since a link may name any machine
  and port; link-local and cloud metadata addresses are always refused).
  Looking at repositories is rate limited, only a few downloads run at once,
  and each person (not admins) fetches one repository at a time.
- **What becomes what.**

  | In the repository | In the Lounge |
  |---|---|
  | skill (`SKILL.md` folder) | a skill with its text files (scripts included); names that clash get the plugin's name before them |
  | command (`commands/*.md`) | a skill: `/name`, with what follows as its input (`$ARGUMENTS`) |
  | agent (`agents/*.md`) | a bot template: Create a bot → *Or start from a plugin agent* fills in the editor |
  | MCP server (`.mcp.json`, `mcpServers`) | admins only: remote (HTTP/SSE) servers are added **switched off**, with header and environment names but never values; programs (stdio) are added (off) only when the server runs with `-mcp-stdio`, otherwise listed as not installed |
  | hooks | left out (they belong to Claude Code) |

- **Who.** Feature *Plugins from repositories* (on): admins install, and
  what they install is shared. Feature *People install plugins* (off by
  default): anyone may install, privately; their skills and templates work
  only for them and sharing goes through an admin as usual. An account's
  private installs go with it. Each person's private installs may hold up to
  100 MB of text in all (*Skill settings → Each person's allowance*); what
  doesn't fit is listed as not installed, and the install window shows how
  much is used. Admins' installs don't count.
- **Seeing where skills came from.** A bot's profile lists its skills and
  marks the ones installed from a plugin (and whether its owner installed
  them privately); a reply that used one says "Used the X skill · from the Y
  plugin", and the "/" suggestions name the plugin too.
- **Several at once.** In a repository's list, tick plugins on the left (or
  *Select all*) and press *Install N selected plugins*. After installing,
  *Back* returns to the list; plugins installed already are marked.
- **Deleting one skill of a plugin.** It stays deleted: the install forgets
  it, updates don't bring it back (they list it as new, to add again), and a
  plugin with nothing left is removed.
- **Updates and uninstalling.** Skills → the installed plugin → **Check for
  updates** fetches the newest commit and lists what changed, was removed or
  is new (tick new things to add them); **Update** applies it. **Uninstall**
  removes every skill, template and MCP server the install added. Admins
  can manage anyone's installs; people only their own.
- Admins: **Skills → Skill settings…** (skills per bot, local network,
  people's installs, skill scripts).

### Skill scripts

Feature *Skill scripts* (off by default). During a reply that uses a skill
with `.py` or `.sh` files, the bot gets a `run_skill_script` tool:

- **Throwaway container** (default): the Docker set up under *Admin → Code
  sessions*, the default code image (or one set in the plugin settings; it needs
  `python3`), **no network**, a memory limit (512 MB), 128 processes, a time
  limit (60 s), the ordinary user from the code settings, all capabilities
  dropped and `no-new-privileges`. The skill's files are at `/skill`,
  read-only; the script runs in `/out` and small text files it writes there
  come back to the bot. Arguments are passed without a shell. The container
  is removed afterwards. At most three run at once, and 12 per reply.
- **In the code session**, when the chat has one and the bot has the Code
  skill: the skill's files are put at `/opt/lounge-skills/<name>` (read-only)
  and the script runs in `/workspace`, through the session's permission mode
  like any command.

## Replies as they're written, trying again, editing

**Replies appear as they're written.** Bots' replies show up word by word
while the model writes them (Ollama, OpenAI-compatible servers and
Anthropic all stream), with a caret at the end; the finished reply then
takes the draft's place. Drafts aren't stored: someone who opens the
conversation midway sees the next one, or the finished reply. Picture lines
never show, even half-written; a code block shows as code while it's being
written; an auto reply that's just deciding to stay quiet shows nothing.
Servers that can't stream are asked the ordinary way (and remembered). Admins
can turn it off under Settings (*Show replies as they're written*).

**Try again.** The latest reply in a conversation has a ↻ button (for
whoever may delete it: see below): the bot answers again, and the new reply
keeps the earlier ones (up to 10), to page through with ‹ › under it. The
earlier answers keep their text; their pictures go. Once the conversation has
moved on, older replies can't be redone.

**Edit.** Your own messages have a pencil, and **↑** in an empty message box
edits your latest one (Enter saves, Esc cancels, and you're back in the
message box). Change the text and **Save**
(it's marked *edited*; the original is kept with it). On your latest message,
with only bots' replies after it, **Save and ask again** takes those replies
away and asks the same bots again. Messages written for you automatically
can't be edited (delete them instead).

**Continue.** A reply the model cut short (it ran out of its token
allowance) has **Continue**: the bot carries on from where it stopped, and
the rest is added to the same message.

## Stopping and deleting

**Stop a reply.** While a bot is thinking (or painting the picture that goes
with its reply), the line above the message box shows **Stop**; press it, or
press Esc in the message box. Nothing is posted, and the conversation notes
who stopped it. When several bots were answering, **Stop replies** stops them
all, including those still waiting their turn. Anyone taking part in the
conversation can stop bot replies. **Stop my picture** stops a picture you
asked for with `/image`, and **Stop my video** a clip (see Videos).

**Delete a message.** Point at a message and click the bin, then **Delete?**
to confirm. It disappears for everyone watching, right away. You can delete:

- your own messages;
- a bot's replies in your direct conversation with that bot;
- replies from bots you made, anywhere;
- anything, if you're an admin.

Deleting removes everything that belongs to the message: its pictures and
clips (and a still painted only for a clip), descriptions made for vision
models, audio made for reading it aloud, and for a bot's reply the tool calls
it made. Bots no longer see it, and recall can't find it. Archived
conversations are read-only, so reopen one first. Deleting can't be undone.

## Pictures (Stable Diffusion)

People and bots can create pictures in any conversation, using one or more
Stable Diffusion servers. Supported: anything with the AUTOMATIC1111 web UI
API, which includes **AUTOMATIC1111, Forge, reForge and SD.Next**.

**1. Start the Stable Diffusion server with its API on.** For example, on its
own machine:

```bash
./webui.sh --api --listen                 # Linux/macOS
webui-user.bat                            # Windows: add --api --listen to COMMANDLINE_ARGS
# optional login: --api-auth user:password
```

**2. Add it in the Lounge.** As an admin: sidebar → **Image generators** →
**Add generator**. Enter a name and its address (e.g. `http://172.21.5.80:7860`);
the **Model** dropdown fills with the checkpoints the server has (it also
fills by itself whenever you open a saved generator). Then set the defaults:

| Setting | Meaning |
|---|---|
| Model | Checkpoint loaded for every picture, picked from the server's list (the one loaded right now is marked); "Whatever is loaded" leaves the server alone. Switching models takes a while, so one generator per model works best |
| Square size | 512 for SD 1.5 models, 1024 for SDXL. Portrait and landscape use the same pixel count at 4:5 / 5:4 |
| Steps, Guidance, Sampler | The usual txt2img settings |
| Added to every prompt | e.g. quality tags for this model |
| Always leave out | A negative prompt applied to every picture |

Under **More defaults** (empty = the server's own setting; the lists fill from
the server):

| Setting | Meaning |
|---|---|
| Scheduler | Noise schedule, e.g. Karras (A1111 1.9+, Forge) |
| Clip skip | 1-12; 2 suits many anime models |
| VAE | e.g. `sdxl_vae.safetensors`; "None" uses the model's own |
| Hires fix | Render at the size above, then upscale with added detail: scale (1-4, default 1.5), upscaler (e.g. Latent, R-ESRGAN 4x+), hires steps, denoising (default 0.5) |
| Restore faces, Tiling | Face restoration; seamless repeating textures |
| Refiner, switch at | An SDXL refiner checkpoint and when to switch to it (0-1, default 0.8) |

**New checkpoints.** Copied a model into `models/Stable-diffusion/`? Click
**↻ Refresh** next to the dropdown: the server rescans its folder
(`/sdapi/v1/refresh-checkpoints`, and the LoRA and embedding folders too) and
the new file appears, no restart needed.
Servers without that endpoint are just listed again, and the editor says to
restart them. A saved model that has disappeared from the server stays
selected, marked "not on the server now", so opening and saving a generator
never changes it behind your back. Pictures from a generator whose model is
gone fail with the server's own error until you pick another.

Only admins can list a server's models. Everyone who can make pictures sees
the names of its LoRAs and embeddings (in **More options**), but never their
file paths or training details; names that couldn't be typed into a prompt
as they are (with `<`, `>`, `:` and the like) are left out, and a list stops
at 2000. When you change a generator's
address, retype its password: the saved one is only ever sent to the address
it was saved for.

Or list generators in a file and start with `-image-backends examples/image-backends.json`.

**3. Make pictures.**

- **People:** the picture button in the message box, or type
  `/image a lighthouse on a cliff at night`. Choose square, portrait or
  landscape. **More options** has what to leave out, the **seed** (empty =
  random; **Last picture's** fills in the newest picture's), **variation**
  (with a seed: 0.1 = nearly the same picture, 0.6 = quite different),
  **steps**, **guidance**, **sampler**, **scheduler** and **hires fix**;
  empty fields use the generator's defaults. When the generator has LoRAs or
  embeddings, **LoRA** and **Embedding** list them by name (from
  `/sdapi/v1/loras` and `/sdapi/v1/embeddings`): pick one and it's typed into
  the description the way the server reads it, `<lora:name:strength>` (adding
  the same LoRA again changes its strength) or the embedding's name, or with
  **Add to Leave out**, into what to leave out (for negative embeddings such
  as `easynegative`). Only listed names can be added; anyone can still type
  these into the description by hand, since prompts go to the server as
  typed. Click a picture to see it large
  with everything it was made with (prompt, seed, steps, guidance, sampler,
  variation, model), to download it, or for **Same seed** (a new picture
  with its seed and settings, to keep the look) or **Variation** (a close
  variation of it).
- **Bots:** in the bot editor, under **Pictures**, pick a generator. Bots then
  send pictures on their own, with no `/image` needed (see
  [Automatic pictures](#automatic-pictures)). Optionally, the model can also
  add pictures itself:
  - **In its replies** works with any model, including ones without tool
    calling. The bot is told it can write `[image: a description]`; the server
    removes that from the text and turns it into a picture. Asked for several,
    it writes one marker per picture, up to **Most pictures per reply**
    (`"image_max"`, default 4, at most 8; each takes the generator's usual
    time). The bot is told the limit; if it writes more anyway, the first ones
    are made and a note says how many were skipped.
  - **As a tool** gives the bot a `generate_image` tool. This needs a model
    that supports tool calling.

  A **picture style** (e.g. `soft watercolor`) is added to every picture the
  bot makes, so its pictures look consistent, and **Leave out**
  (`"image_negative"`, e.g. `text, watermark`) is kept out of every one: it
  joins the negative prompt the model asked for, if any, and the generator's
  **Always leave out**. Both apply however the picture was asked for
  (automatic, `[image: …]`, the `generate_image` tool) and to the still a
  bot paints before a video. Each is at most 500 characters. Under them,
  **LoRA** and **Embedding** list the bot's generator's LoRAs and embeddings,
  as in **More options**: pick one and it's added to the style
  (`<lora:name:strength>`, or the embedding's name), or with **Add to Leave
  out**, to Leave out (for negative embeddings such as `easynegative`). The
  model never sees either field, so it can't drop or change them. The lists
  are fetched only once the style is on screen, not every time the bot
  editor opens.

  **Seeds.** Every picture keeps the settings it was made with, and bots see
  pictures in the conversation as `(picture: description, seed 1234)`, so
  "another one like that, but at night" works: the bot reuses the seed.
  In replies, bots write `[image: … | seed=1234]`, `seed=last` (the newest
  picture, the bot's own first), and optionally `| variation=0.3`,
  `| steps=30`, `| cfg=6`, `| sampler=…`, `| scheduler=…`, `| shape=portrait`.
  The `generate_image` tool takes the same as `seed`, `use_last_seed`,
  `variation_strength`, `steps`, `cfg_scale`, `sampler` and `scheduler`, and
  tells the bot the seed it got.

  **Picture lines stay out of replies.** The `[image: …]` lines are removed
  from what people see, and so is any picture note a bot copies from the
  conversation; only the pictures show. A bot with a generator that writes
  such a line in another mode (instead of using the tool, say) still gets the
  picture. To see the lines while troubleshooting, an admin turns on
  **Settings → Show picture markers (troubleshooting)**. `seed=last` looks back through the last 200
  messages, so it works beyond what the bot can see.

### Automatic pictures

With automatic pictures, the server decides when a bot shows a picture, so it
works with any model, including ones like MLewd that never use tools or
markers. Set it per bot under **Pictures → Automatic pictures**:

| Choice | Field value | What happens |
|---|---|---|
| When someone asks for one *(default)* | `"image_auto": "requests"` | After replying, the bot sends a picture whenever the message it answered asks to see something: "send me a pic of the beach", "what do you look like?", "show me yourself", "draw a dragon", "selfie please" |
| When asked, and at good moments | `"image_auto": "moments"` | As above, plus the bot may show a picture on its own when it fits (a new place, an outfit, something described in detail), at most once every **N replies** (`"image_every"`, default 4) |
| Never | `"image_auto": "off"` | Pictures only from `/image`, or from the model if allowed |

**How it works.** After the bot's reply is posted, the server checks the last
message for a picture request. Detection is deliberately strict, so "show me
how to fix this" or "can I see your point?" don't trigger anything. If a
picture is due, the server makes one extra short call to the bot's own model
(about 160 tokens) asking it to write a Stable Diffusion prompt from the recent
conversation. In "moments" mode the model may answer `NO` when no picture
fits, and nothing is sent. The picture then arrives as the bot's next message.
A reply that already contained a picture (marker or tool) never gets a second
one.

**Appearance** (`"appearance"`) keeps a bot looking the same across pictures,
e.g. `long dark hair, green eyes, white linen sundress`. It's given to the
prompt writer, and to the model itself when it adds pictures, whenever the bot
appears in the picture. Words like "selfie", "portrait" or "full body" pick a
portrait shape; "landscape", "scenery" or "panorama" pick landscape.

```json
{
  "name": "danae", "backend": "ollama", "model": "mlewd",
  "image_backend": "studio", "image_auto": "moments", "image_every": 5,
  "appearance": "long dark hair, green eyes, white linen sundress",
  "image_style": "photo, soft natural light",
  "image_negative": "text, watermark"
}
```

Each picture takes the generator's usual time, plus a few seconds for the
prompt call; the conversation shows "Danae is creating a picture…" meanwhile.

**Sharing your own pictures.** Choose **+ → Pictures and files** in the message box (or
drop pictures onto the conversation, or paste a screenshot), check the
previews, add a caption if you like, and send. Up to 10 pictures per message,
20 MB each, as JPG, PNG, GIF (animation kept) or WebP; scanner pictures
(TIFF, BMP) are kept as PNG. **iPhone HEIC photos** are converted to JPEG
only when the server has a converter (`heif-convert`, or ImageMagick with
HEIC support; in Docker, build with `--build-arg LOUNGE_HEIC=1`) and an
admin allows them under *Document types*: off by default, since HEIC
decoders are large C programs reading untrusted files (the converter runs
with a time limit, in a temporary folder, and only JPEG output is kept).
Otherwise share them as JPG (*Settings → Camera → Formats → Most
Compatible*). Admins choose which kinds of picture are accepted, and how big,
under *Admin → Bots & models → Document types*. This works whenever the
server has a `-media-dir` (the default); no image generator is needed.

- **Privacy:** hidden metadata (GPS location, camera details, editing
  history, comments) is removed before a picture is saved, so a phone photo
  doesn't reveal where it was taken. A JPEG keeps its rotation.
- **Who can see them:** like generated pictures, only people who can read the
  conversation, and they're deleted with it.
- **Bots** can look at shared photos; see *Bots seeing photos* below. Without
  that, they're told `[shared a photo]` plus your caption, and the text in
  it and its description, when the server has made them.
- **Local by default:** a shared picture is for bots on your own network
  only, unless you tick **OK for cloud models** before sending (the marker
  under it says which, and you, or an admin, can change it there). A bot on a
  cloud model (or with a cloud backup model) doesn't get the picture, its
  description or its text; it's told a photo was shared that it can't see.
- **Text and descriptions:** when the server has document readers, the text
  in a shared picture (a screenshot, a receipt, a whiteboard) is read once,
  and a vision model in *Document readers* writes a short description, both
  with local models only unless the picture is OK for cloud models. Bots
  search them, and text-only bots can use them.
- Shared pictures open in the viewer (file name, size, caption) and are part of
  the slideshow.

**Bots seeing photos.** In the bot editor, under **Seeing photos**, choose
what the bot does when someone shares a photo:

| Choice | Field values | Use it for |
|---|---|---|
| Doesn't look at photos *(default)* | `"vision": "off"` | It's told a photo was shared, and reads a description if another bot already made one |
| Its model can see photos | `"vision": "direct"` | Bots whose own model is a vision model: `llama3.2-vision`, `gemma3`, `qwen2.5vl`, `llava`, `minicpm-v` on Ollama, or Claude / GPT-4o. The photo is sent with the message it was shared in |
| Describe photos with another model | `"vision": "describe"`, `"vision_model": "gemma3:4b"`, optionally `"vision_backend": "ollama-gpu"` | **Text-only models** such as MLewd and most role-play models. A small vision model describes each photo once ("A woman in a red coat on a pier at sunset…"), and the bot reads that as what it sees. It runs on the bot's own backend, or on any other one you choose under *Backend for the vision model* (the model list follows it). A describer on a cloud service, for a bot on your network, is only sent photos marked **OK for cloud models**; the others stay unseen |

For an Ollama bot on a text-only model, pull a small vision model on the same
Ollama server and name it in the bot's settings:

```bash
ollama pull gemma3:4b        # about 3 GB; good descriptions
# smaller: ollama pull moondream   (about 2 GB)    larger: qwen2.5vl:7b, llava:7b
```

Ollama runs both models side by side if your GPU has room. If it doesn't, it
swaps them, so the first reply after a photo takes a few extra seconds.

- Photos are scaled to at most 1024 pixels, turned upright and sent as JPEG
  (WebP and the converted formats too). Up to 4 photos from the last 12
  messages are included per reply; any older one, or one in My documents or
  a collection, a bot looks at with the `image_view` tool when it's asked
  about it (with a question: "what's the total on the receipt?").
- Descriptions are made once per photo and saved next to it, so later
  replies (and other bots) reuse them. The picture viewer shows them under
  **What bots see**.
- If a bot set to "Its model can see photos" turns out to have a text-only
  model, it still replies, and the conversation gets a one-time note
  suggesting "Describe photos with another model".

**Slideshow.** The **Slideshow** button at the top of a conversation shows
every picture in it full screen, oldest first, including ones from further
back than you've scrolled. It plays automatically (3, 5, 8 or 15 seconds per
picture, remembered in your browser), with each picture's prompt, who made it
and when, a strip of thumbnails, and a download button. Use ← → to step,
Space to pause, F for full screen and Esc to close; on a phone, swipe.
Pictures created while it's open join the end. **Slideshow** in a picture's
viewer starts from that picture. (The API method is `listImages`.)

While a picture is being made, the conversation shows "Ann is creating a
picture…". Each person, and each bot in each conversation, can make one
picture at a time. If a picture fails (server down, out of memory), a notice
says why.

**Where pictures live.** PNG files under `-media-dir`, one folder per
conversation. They're served only to people who can read that conversation,
and deleted with it. If you run several server processes, give them a shared
media folder.

**Good to know**

- Only admins can add or change generators; others only see their names.
  Passwords are never sent back to the browser.
- Bots see earlier pictures as `[image: …]` in their context, so they know
  what was shown.
- Stable Diffusion has no content filter of its own here. If your Lounge has
  other users, choose checkpoints and negative prompts accordingly.
- For video clips, see [Videos (ComfyUI)](#videos-comfyui); those use ComfyUI.

## Videos (ComfyUI)

People and bots can make short, silent video clips, a few seconds long, with
[ComfyUI](https://github.com/comfyanonymous/ComfyUI). ComfyUI usually runs
on another machine with a big graphics card; the Lounge sends it the job over
the network, waits, and posts the clip in the conversation. Two models are
built in, and anything else works through your own workflow:

| Workflow | Good for | Usual size and length | Graphics memory |
|---|---|---|---|
| **LTX-Video** (`"preset": "ltxv"`) | Speed: a clip in well under a minute on a recent card | 768×512, 4 s at 24 fps | about 8–12 GB for the 2B model |
| **Wan 2.2 5B** (`"preset": "wan22_5b"`) | Quality: better motion and detail; several minutes per clip | 1280×704 (720p), 5 s at 24 fps | runs in 8 GB with ComfyUI's offloading; 16–24 GB is much faster |
| **Custom workflow** (`"preset": "custom"`) | Any other model (Wan 2.2 14B, LTX-2, HunyuanVideo…) | Whatever you build | — |

Both built-in models do text-to-video *and* image-to-video (the **Animate**
button), with one model file.

**1. Set up ComfyUI on the GPU machine.** Use a current ComfyUI (the built-in
workflows need its core `CreateVideo` and `SaveVideo` nodes, from mid-2025
on; for Wan 2.2, any ComfyUI from August 2025 or later). Put the model files in its `models`
folder:

| Workflow | File | Folder |
|---|---|---|
| LTX-Video | `ltx-video-2b-v0.9.5.safetensors` (or another LTX checkpoint) | `models/checkpoints/` |
| LTX-Video | `t5xxl_fp16.safetensors` | `models/text_encoders/` |
| Wan 2.2 5B | `wan2.2_ti2v_5B_fp16.safetensors` | `models/diffusion_models/` |
| Wan 2.2 5B | `umt5_xxl_fp8_e4m3fn_scaled.safetensors` | `models/text_encoders/` |
| Wan 2.2 5B | `wan2.2_vae.safetensors` | `models/vae/` |

The LTX files are on Hugging Face under `Lightricks/LTX-Video` and
`comfyanonymous/flux_text_encoders`; the Wan files under
`Comfy-Org/Wan_2.2_ComfyUI_Repackaged`. Then start ComfyUI so other machines
can reach it:

```bash
python main.py --listen 0.0.0.0 --port 8188
```

ComfyUI has no login of its own. Only expose it on a network you trust, or
put it behind a reverse proxy with a password or token; the Lounge can send a
username and password (basic auth) or an API key (as a bearer token).

**2. Add it in the Lounge.** As an admin: sidebar → **Video generators** →
**Add video generator**. Enter a name and ComfyUI's address (e.g.
`http://172.21.5.90:8188`), pick the workflow (LTX-Video or Wan 2.2 5B), and
click **Check connection**. It shows the graphics card and free memory, says
whether ComfyUI has every node the workflow needs, and checks the model file
names (the fields then offer the files it found). Adjust if you like:

| Setting | Meaning |
|---|---|
| Model files | Drop-downs of the files on the ComfyUI machine, by kind (listed with ComfyUI's `/models` API, or from its loader nodes on older versions). They're listed when the editor opens, when the address or login changes, when you come back to the window, and with **↻ Refresh** (ComfyUI doesn't announce new files, so nothing can update them sooner). A chosen file that isn't there is marked *not found* |
| Checkpoint, Model, Text encoder, VAE | The workflow's main files. LTX loads a checkpoint (`models/checkpoints`) plus a T5 text encoder. Wan loads a diffusion model, text encoder and VAE, or an all-in-one **Checkpoint** that has all three (then each separate file you also pick replaces that part). Custom workflows get `{{checkpoint}}` and `{{model}}` (a checkpoint or diffusion model). Filled in with the usual ones |
| LoRAs | Up to 4, applied to the video model in order (`LoraLoaderModelOnly`), each with a strength (1 = as trained; −4 to 4). Custom workflows get the first as `{{lora}}` and `{{lora_strength}}` |
| Upscale model, Upscale to | An ESRGAN-style model (`models/upscale_models`) run on every decoded frame, then scaled to 1.25–4 × the clip size (at most 3840 pixels wide). Sharper, much slower, and more memory. Custom workflows get `{{upscale_model}}` and `{{upscale_factor}}` |
| Latent upscale model, Audio encoder, CLIP vision, ControlNet | Custom workflows only, as `{{latent_upscale_model}}`, `{{audio_encoder}}` (e.g. Wan 2.2 speech-to-video's wav2vec2), `{{clip_vision}}` and `{{controlnet}}` |
| Width, Height | The landscape size; portrait swaps them, square uses the same pixel count. Animating a picture keeps its shape. Multiples of 32 |
| Usual length, Longest people can ask for, Frames per second | Clip length when none is asked for, and the most anyone may ask for (default 10 s, at most 20); frames are rounded to what the model needs (LTX 8n+1, Wan 4n+1) |
| Steps, Guidance (CFG) | Sampler settings; the defaults follow each model's reference workflow |
| Added to every prompt / Always leave out | A style, and a negative prompt (empty uses the model's usual list) |
| Free GPU memory after each video | Unloads the models when a clip is done, so the machine is free for other work (games, Stable Diffusion). The next clip loads them again, which is slower. **Free GPU memory** in the editor does it once, now |
| Time limit | Per clip, including time waiting in ComfyUI's queue (default 900 s) |

You can add the same ComfyUI machine twice, once per model (say `ltx` and
`wan`), and choose per bot or per clip. Or list them in a file and start with
`-video-backends examples/video-backends.json`; a custom workflow can come
from a file there with `"workflow_file"` / `"image_workflow_file"`.

**Custom workflows.** Build and test the workflow in ComfyUI, then choose
**Workflow → Export (API)** and paste the file into **Text to video** and/or
**Animate a picture**. Put placeholders where the Lounge's values go:
`{{prompt}}`, `{{negative}}`, `{{seed}}`, `{{width}}`, `{{height}}`,
`{{frames}}`, `{{fps}}`, `{{steps}}`, `{{cfg}}`, `{{seconds}}`, `{{prefix}}`
(output file name prefix), and `{{image}}` as the `image` of a `LoadImage`
node in the animate workflow. A value that is exactly `"{{seed}}"` (or
another number placeholder) becomes a number. The output can come from
`SaveVideo`, `SaveAnimatedWEBP` or VideoHelperSuite's *Video Combine*.

**3. Make videos.**

- **People:** the camera button in the message box, or type
  `/video waves crashing against a lighthouse at dusk`. Choose landscape,
  portrait or square. On any picture (generated or shared), **Animate** turns
  it into a clip; say how it should move, or leave that empty for gentle
  natural motion.
- **Bots:** in the bot editor, under **Videos**, pick a video generator:
  - **When someone asks for one** (`"video_mode": "requests"`): after the bot
    replies to "send me a video of…", "make a clip", "can I see a video?" or
    "animate this", its own model writes a description of the clip (about 200
    tokens) and the clip follows. Works with any model; the bot is told a
    clip will follow, so it plays along.
  - **When asked, or when the bot decides to** (`"video_mode": "inline"`):
    also tells the model it can write `[video: what happens]` itself. At
    most one clip per reply.
  - **Video style** (`"video_style"`) is added to every clip it makes, and
    **Appearance** (under Pictures) describes the bot when it's in one.
  - **Paint a still first, then animate it** (`"video_still": true`) makes a
    picture with the bot's picture generator, then animates that. The bot
    then looks the same as in its pictures. It needs a picture generator for
    the bot and takes a little longer.

```json
{
  "name": "danae", "backend": "ollama", "model": "mlewd",
  "image_backend": "studio", "appearance": "long dark hair, green eyes, white linen sundress",
  "video_backend": "wan", "video_mode": "requests", "video_style": "cinematic, soft natural light",
  "video_still": true
}
```

**While it's being made.** A clip takes from under a minute (LTX) to several
minutes (Wan), so it's always made in the background: the reply comes first,
the conversation shows "Danae is making a video…" (or "is waiting for the
video machine…" while ComfyUI is busy with other clips), and the clip arrives
as its own message. You can keep chatting. People who open the conversation
meanwhile see it too. **Stop my video** stops yours (admins can stop any);
it's taken out of ComfyUI's queue, or interrupted if it's running.

**Length.** Each clip is the generator's usual length unless someone asks
for another: the **Length** choice in *Make a video* and *Animate*, or in
words ("a 10 second video of…", "an 8-sec clip", also in `/video` and when
asking a bot), kept between 1 second and the generator's longest. A longer
clip takes proportionally longer (the time limit grows with it) and more
graphics memory, and video models drift past the length they were trained
for (LTX-Video handles about 10 s well; Wan 2.2 5B is best at 5 s).

Each
person, and each bot in each conversation, makes one clip at a time; a
generator takes at most 6 at once, and a person at most 40 an hour. If a clip
fails, a notice says why in plain words: a model file isn't on the ComfyUI
machine, a node is missing, or the card ran out of memory (try a smaller size
or a shorter clip).

**Watching.** Clips play silently and on a loop in the conversation while
they're on screen (not at all, until hovered, if your system asks for reduced
motion). Click one for a larger player with its prompt, length, size, seed
and model, to download it as MP4, or to **Make another** with the same
prompt. Clips are part of the **Slideshow**: each plays through once, then
the show moves on.

**Where clips live.** As MP4 files under `-media-dir`, next to the
conversation's pictures, served only to people who can read the conversation
(with range requests, which phones need to play video) and deleted with it.
ComfyUI also keeps a copy in its own `output/lounge/` folder; clear that out
now and then.

**Good to know**

- The API: `generateVideo` (with `from_image` to animate), `listVideoJobs`,
  `cancelVideo`, and `listVideoBackends` / `saveVideoBackend` /
  `deleteVideoBackend` / `probeVideoBackend` / `freeVideoBackend` for admins.
  Clips are listed with pictures in `listImages`, with `"media": "video"`.
- Only admins can add or change video generators; others see only names,
  models and clip lengths. Passwords and API keys never go back to the
  browser.
- Bots see earlier clips as `[video: …]` in their context.
- Like Stable Diffusion, these models have no content filter here. If your
  Lounge has other users, choose models and negative prompts accordingly.

## Reading aloud (Silero and VibeVoice)

Messages can be read aloud with [Silero](https://github.com/snakers4/silero-models)
voices, or with Microsoft's [VibeVoice](https://microsoft.github.io/VibeVoice/)
(see [VibeVoice](#vibevoice) below). People and bots each pick a voice; anyone can press **Listen** on a
message, or turn on **Read new replies aloud** for a conversation.

**1. Run a Silero server.** Silero is a PyTorch model, so it runs behind a
small HTTP server. Two are supported; pick one:

| Server | Languages | Runs on | Default address |
|---|---|---|---|
| [silero-api-server](https://pypi.org/project/silero-api-server) (pip; the one SillyTavern uses) | English (switchable) | Anything with Python, **including Apple Silicon Macs natively** | `http://host:8001` |
| [silero-tts-api-server](https://github.com/twirapp/silero-tts-api-server) (Docker) | English, German, Spanish, French, Russian, Ukrainian, Tatar, Kalmyk, Uzbek | x86-64 Linux/Windows. Its image has no ARM build, so on an Apple Silicon Mac it runs emulated and slowly | `http://host:8000` |

Silero runs fine on a CPU, so it can live on the same machine as this server.

**On a Mac with Apple Silicon (M1–M4), use silero-api-server, natively.**
Docker on these Macs runs the x86 image through emulation. That is several
times slower and occasionally crashes, which shows up as audio that works
only sometimes. Natively it's fast:

```bash
# Python 3.11 works best (PyTorch has no wheels yet for the newest Python releases)
brew install python@3.11 ffmpeg
python3.11 -m venv ~/silero && source ~/silero/bin/activate
pip install silero-api-server "torch==2.1.2" "torchaudio==2.1.2" "numpy<2" \
  requests fastapi uvicorn loguru pydantic python-dotenv soundfile pydub   # the package doesn't declare all of these
python -m silero_api_server            # listens on 0.0.0.0:8001
```

The first start downloads the English model and makes a sample for every
voice, which takes a minute or two; wait for it to finish before checking the
connection. The pinned versions avoid newer torchaudio releases, which dropped
an audio API this server calls at startup. If pip can't find those versions
for your Python, use Python 3.11 (`python3.11 -m venv`), which they support. To keep it running after you log out, start it from
a login item or `launchd`, or just leave a Terminal tab open. If you do keep
using the Docker image on a Mac, turn on **Use Rosetta for x86_64/amd64
emulation** in Docker Desktop's settings and raise the time limit (below).

**2. Add it in the Lounge.** As an admin: sidebar → **Voices** → **Add voice
server**. Choose the server type, enter its address, and click **Check
connection**. It lists the voices and times a short test sentence: "Fast
enough to keep up" means replies start playing within a moment; "Too slow"
usually means the server is emulated or overloaded; raise the server's
**Time limit** if you can't avoid that. Or use
`-tts-backends examples/tts-backends.json`.

**3. Pick voices.** In **Your profile** (for yourself) or the bot editor (for
a bot), choose a voice server and a voice, and press **Preview** to hear it.
Voices are grouped by language, English first. English voices are `en_0` …
`en_117`. **A voice only reads its own language**: a Russian voice such as
`aidar` or `baya` can't read English text, so the Lounge says so instead of
failing silently.

**How it works**

- Audio is made the first time someone listens to a message, then saved in
  the conversation's media folder, so replays (and other listeners) are
  instant. If two people press Listen at once, it's made once. Changing a
  voice makes fresh audio. Deleting the conversation deletes its audio.
- Messages are tidied for speech: markdown, code blocks, links, emoji and
  `[image: …]` markers are dropped. For English voices, numbers are spelled
  out ("3.5" becomes "three point five"), because Silero's English models skip
  digits.
- Silero handles roughly 900 characters per request, so longer messages are
  split at sentence boundaries, spoken in pieces, and joined into one WAV
  with short pauses ("Characters per request" in the server settings).
- Requests to one voice server take turns. Silero servers handle one at a
  time well; overlapping requests make them slow, and silero-api-server can
  even mix up audio between them. Once started, audio is finished and saved
  even if the listener moves on, so the next request for it is instant. A
  request that fails because the server crashed is retried once.
- "Read new replies aloud" is remembered per conversation in your browser, and
  replies are read in order. Browsers only allow sound after you've clicked
  or typed on the page. If a reply arrives before that, the Lounge says so and
  plays it at your next click.
- When something goes wrong, the message says what: the server is
  unreachable, too slow for the time limit, doesn't have that voice, or the
  voice can't read that language. The server log has a `tts:` line for every
  request, with how long it took.

### VibeVoice

[VibeVoice](https://microsoft.github.io/VibeVoice/) is Microsoft's expressive,
natural-sounding text-to-speech. Its small realtime model,
[VibeVoice-Realtime-0.5B](https://huggingface.co/microsoft/VibeVoice-Realtime-0.5B),
starts speaking in a fraction of a second on a GPU, which suits reading chat
replies aloud. It is primarily English; its experimental voice pack adds
German, French, Italian, Japanese, Korean, Dutch, Polish, Portuguese and
Spanish. Microsoft describes it as a research model; check its model card's
notes on responsible use before offering it to others. Two ways to run it are
supported:

| Server type in the Lounge | What to run | Default address |
|---|---|---|
| **VibeVoice realtime** | Microsoft's own server from the [VibeVoice repository](https://github.com/microsoft/VibeVoice): `pip install -e .[streamingtts]`, then `python demo/vibevoice_realtime_demo.py --model_path microsoft/VibeVoice-Realtime-0.5B --port 8765` | `http://host:8765` (the address of its web page) |
| **OpenAI-compatible** | A server with an OpenAI-style `/v1/audio/speech` in front of VibeVoice, such as [vibevoice-realtime-openai-api](https://github.com/marhensa/vibevoice-realtime-openai-api). Also works for other OpenAI-compatible speech servers | `http://host:8880` (without `/v1`) |

- **Voices.** Microsoft's server names voices like `en-Carter_man`; the
  pickers show them as "Carter (man)", grouped by language. To get the extra
  languages, run `bash demo/download_experimental_voices.sh` in the VibeVoice
  folder and restart its server. OpenAI-compatible servers list their voices
  at `/v1/audio/voices`; one that doesn't gets OpenAI's names (alloy, echo, …),
  which the VibeVoice wrappers map to their own voices.
- **Settings.** For Microsoft's server, **Guidance** (1–3, default 1.5) and
  **Steps** (1–20, default 5) trade speed for quality; leave them empty for
  the server's defaults. For an OpenAI-compatible server, **Model** is what
  the server calls its model (default `tts-1`), and an **API key** is sent
  only if you enter one. The key is encrypted when it's saved and never sent
  back to browsers; leave it empty when editing to keep the saved one. A key
  is only kept while the address stays the same.
- **Speed.** It needs a GPU (NVIDIA CUDA, or Apple Silicon through MPS) to keep
  up; on a CPU, replies take a long while to start. The time limit starts at
  300 seconds for these servers. **Check connection** says whether it keeps up.
- **Long messages** are read in pieces of up to 1,000 characters (1,500 for
  OpenAI-compatible servers) at sentence breaks. VibeVoice keeps its tone
  better over longer pieces; Microsoft's server takes the text in the stream's
  address, so it allows at most 1,500.
- Microsoft's server makes one stream at a time and says it's busy otherwise;
  the Lounge already sends one request at a time to each voice server.

## Speaking instead of typing (speech recognition)

People can dictate messages: press the **microphone** in the message box
and speak. The box's buttons give way to a moving wave and a clock, and the
words appear in the box as they're said (greyed until done); **✓** (or the
microphone again) finishes, **✕** or Esc cancels and puts back what was
there. Holding the microphone, or **Ctrl+Space** in the message box, records
until you let go. The text is there to check before sending; **Send right
away** in the profile skips that. Recordings stop at 5 minutes.

*Live words* come from the server itself: every 2.5 seconds the recording so
far is sent with `/ui/transcribe?partial=1` (for the first minute only;
when the server is busy the look is skipped, never queued, so finished
recordings go first). They have their own hourly limit (2,400 per person),
apart from finished recordings (240).

**Voice mode** (the wave button next to the microphone, in chats with a bot)
is a hands-free conversation: you talk; after a pause of about a second and
a half, what you said is sent; the bot's reply is read aloud in its voice
(or shown for a moment, if it has none); then it listens again. Tapping the
circle sends at once, interrupts a reply, or carries on after it paused
(after three turns without hearing anything). End or Esc stops.

**Without a server:** *Settings → Dictation by the browser* (off by default)
lets the microphone and voice mode use the browser's own speech recognition
(Chrome, Edge, Safari; Firefox has none). The audio then goes to the browser's
maker (Google, Apple), not to your network, and people are told so once
before it starts.

**1. Run a speech recognition server.** Four types are supported:

| Server | Type in the Lounge | Good for |
|---|---|---|
| [Speaches](https://github.com/speaches-ai/speaches) (faster-whisper), [LocalAI](https://localai.io/docs/features/audio-to-text/), [vLLM](https://docs.vllm.ai/projects/recipes/en/latest/Qwen/Qwen3-ASR.html), or a hosted API such as OpenAI or Groq | **OpenAI-compatible** (`POST /v1/audio/transcriptions`) | A Windows or Linux PC with an NVIDIA GPU: run Speaches' CUDA Docker image |
| [whisper.cpp](https://github.com/ggml-org/whisper.cpp) `whisper-server` | **whisper.cpp server** (`POST /inference`) | A Mac with Apple Silicon (fast, using the GPU via Metal), or any machine without Docker |
| An [NVIDIA speech NIM](https://docs.nvidia.com/nim/speech/latest/reference/api-references/asr/http-asr.html) | **NVIDIA NIM** (`POST /v1/audio/transcriptions`, port 9000) | Parakeet and Canary on an NVIDIA GPU |
| [vosk-server](https://github.com/alphacep/vosk-server) | **Vosk server** (WebSocket, `ws://host:2700`) | Small machines without a GPU, offline |

Which to use for each model:

| Model | Server and type | Model name to enter |
|---|---|---|
| Whisper | Speaches, LocalAI or OpenAI (**OpenAI-compatible**), or whisper.cpp | e.g. `Systran/faster-whisper-large-v3`, `whisper-1` |
| Distil-Whisper | Speaches (**OpenAI-compatible**), or whisper.cpp with a distil ggml model | e.g. `Systran/faster-distil-whisper-large-v3` |
| NVIDIA Parakeet | A Parakeet NIM (**NVIDIA NIM**), or LocalAI's `parakeet-cpp` backend (**OpenAI-compatible**) | NIM: none needed; LocalAI: the name in its model config |
| NVIDIA Canary | A Canary NIM (**NVIDIA NIM**) | none needed |
| Qwen3-ASR | `vllm serve Qwen/Qwen3-ASR-1.7B`, or LocalAI (**OpenAI-compatible**) | `Qwen/Qwen3-ASR-1.7B` (as served) |
| Moonshine | LocalAI's `moonshine` backend (**OpenAI-compatible**) | the name in its model config |
| Vosk | vosk-server (**Vosk server**) | none: the server's loaded model is used |

Notes:

- **NVIDIA NIM** wants languages as `en-US`, `de-DE` and so on; the Lounge
  converts people's choice. With no language picked it sends English. Enter a
  model only to pick one of several the NIM serves.
- **Qwen3-ASR** prefixes its text with `language English<asr_text>` when a
  server passes its raw output through; the Lounge removes that.
- **Vosk** understands the language of the model the server loaded, so
  people's language choice doesn't apply. Run one server per language.
- **Distil-Whisper** and **Moonshine** models are mostly English-only.

```bash
# whisper.cpp on a Mac (build it, fetch a model, serve it on the network)
git clone https://github.com/ggml-org/whisper.cpp && cd whisper.cpp
cmake -B build && cmake --build build -j --config Release
./models/download-ggml-model.sh large-v3-turbo
./build/bin/whisper-server -m models/ggml-large-v3-turbo.bin --host 0.0.0.0 --port 8080 -l auto
```

For Speaches, follow its install guide (Docker Compose, CPU or CUDA) and use
a model name it lists, e.g. `Systran/faster-whisper-large-v3`. On a Mac, use
whisper.cpp natively rather than Docker, which would run emulated and slowly.

**2. Add it in the Lounge.** As an admin: sidebar → **Speech recognition** →
**Add server**. Choose the type, enter its address, the model name (if the
type takes one) and an API key if it needs one, then **Check
connection**: it transcribes a 2-second test sound and says how long that
took. Or use `-stt-backends examples/stt-backends.json`.

**3. Pick your language** in **Your profile → Dictation** (or let Whisper
detect it; Vosk uses its model's language, and a NIM uses English unless one is picked). With several servers, people can pick one there too.

**How it works, and privacy**

- The browser records, then converts the recording to 16 kHz mono WAV
  before uploading, which every supported server reads without ffmpeg.
- **The microphone only works over HTTPS** (or on `localhost`); see
  [HTTPS](#https). Without it, **+ → Dictate** explains what's needed.
- Recordings and transcripts are **not stored** by the Lounge. The audio goes
  only to the chosen speech server, and the log records only how long the
  audio and the transcription took.
- API keys are stored on the server and never sent to browsers; admins see
  only whether one is set. Leave the field empty when editing to keep it.
- Each person can transcribe up to 240 recordings an hour; uploads are capped
  at 25 MB (about 13 minutes). Whisper's habit of "hearing" phrases like
  "Thanks for watching!" in silence is filtered out.
- Combined with **Read new replies aloud**, this makes a hands-free voice
  conversation with a bot.

## HTTPS

Serve the Lounge over HTTPS whenever people use it from other devices:
passwords and session cookies travel encrypted, and browsers allow the
microphone. Two ways:

**Your own certificate** (e.g. from Let's Encrypt, or your company's CA):

```bash
./bin/mcp-server -mode http -addr 0.0.0.0:443 -tls-cert /etc/lounge/fullchain.pem -tls-key /etc/lounge/privkey.pem -http-redirect :80
```

The files are re-read when they change, so renewals need no restart. HSTS is
turned on in this mode.

**Automatic, for a home or office network** (no domain needed):

```bash
./bin/mcp-server -mode http -addr 0.0.0.0:8443 -tls-auto -http-redirect :8080
```

On first start this creates a private **Lounge local CA** and a certificate
for this machine's name (`yourpc`, `yourpc.local`), `localhost`, and its IP
addresses (add others with `-tls-hosts lounge.home.arpa,192.168.1.50`). The
log prints the CA's SHA-256 fingerprint. Then, once per device, install and
trust the CA, either from `tls/lounge-ca.crt` or by downloading it from
`https://<server>:8443/lounge-ca.crt` (check that the fingerprint matches the
log):

- **Windows:** double-click the file → *Install Certificate* → *Local Machine*
  → *Place all certificates in the following store* → *Trusted Root
  Certification Authorities*.
- **macOS:** double-click to open it in Keychain Access (System keychain),
  open it, and under *Trust* set *When using this certificate* to *Always
  Trust*.
- **iPhone/iPad:** open the download link in Safari and allow the profile,
  install it in *Settings → General → VPN & Device Management*, then turn it
  on in *Settings → General → About → Certificate Trust Settings*.
- **Android:** *Settings → Security → Encryption & credentials → Install a
  certificate → CA certificate*.
- **Firefox** uses its own list: *Settings → Privacy & Security → View
  Certificates → Authorities → Import*.

Until a device trusts the CA, its browser shows a warning you can click past.
HSTS stays off in this mode so that remains possible.

**Why this is safe to trust:**
- The CA is limited (X.509 name constraints) to private addresses (10.x,
  172.16–31.x, 192.168.x, 127.x, fc00::/7) and local names (`.local`, `.lan`,
  `.home.arpa`, `.internal`, plus the names it was created for). Even if
  someone copied its key, browsers wouldn't accept it for a public website.
- Its private key (`tls/lounge-ca.key`) is created readable only by the
  server's user. Keep it that way, and back up the `tls` folder: deleting it
  creates a new CA that every device would need to trust again.
- The server certificate lasts 397 days, the most Apple devices accept, and
  is renewed automatically on start when it's within 30 days of expiring or
  when the machine's names or addresses change.

With HTTPS on, session cookies are always marked `Secure`, TLS 1.2 is the
minimum, and the page's `Permissions-Policy` lets only the Lounge itself use
the microphone and turns off camera, location and similar access.

## Security

The Lounge was audited in October 2026 and every finding fixed. What it
does, and what you need to look after:

**Files to keep safe.** Back these up and keep them out of version control
(they're in `.gitignore`):

| File | What it is | If it's lost |
|---|---|---|
| `lounge-secret-key` (or `$MCP_SECRET_KEY`) | Encrypts saved API keys, app tokens, proxy passwords, two-step secrets and people's memory (AES-256-GCM) | Those must be entered again (memory is lost) |
| `mcp-api-key` (or `-api-key`) | The `/mcp` key | A new one is made; update your scripts |
| `lounge-session-key` (or `$MCP_SESSION_SECRET`) | Signs sessions and preview links | Everyone signs in again |
| `tls/` (with `-tls-auto`) | The local CA and its key | Devices must trust a new CA |

At start, the server checks that its key files can only be read by its own
user, and sets them back to 0600 (and says so) if others could read them.
Backups leave the secret key out unless the server runs with
`-backup-include-key`; then the log reminds you that a backup alone unlocks
what's encrypted. With the secret key alone nobody can sign in or run
anything, but it does unlock everything in the table's first row, so keep it
as safe as the database.

**First start.** The server prints a one-time setup link
(`https://…/#setup=…`); the first account must be created with it and becomes
the admin. Until then nobody else can sign up, so whoever reaches a new server
first can't take it over.

**Accounts and sessions.**
- Single sign-on (optional): OpenID Connect with PKCE, state and nonce;
  signed ID tokens checked against the provider's keys; email domains
  allowed by the admin; admin accounts never linked automatically and never
  made by the provider. See [Single sign-on](#single-sign-on-openid-connect).
- Monitoring: `/metrics` needs a hashed, admin-made token; `/healthz` says
  only ok or not. See [Monitoring](#monitoring-metrics-and-healthz).
- Connected apps are read-only, personal connections are read only in the
  owner's direct chats, and a bot's other tools switch off once it has read
  from an app. See [Connected apps](#connected-apps-google-drive-microsoft-365-jira--confluence-github-gitlab).
- Legal holds keep deleted and edited messages for export; retention limits
  how long anything else is kept. See [Data controls](#data-controls-retention-legal-holds-exports).
- Passwords: PBKDF2-SHA256, 600,000 rounds, with a cap on hashes running at
  once so floods queue instead of taking every CPU.
- Sign-in limits: 10 wrong passwords per account *and* address in 15 minutes
  (so nobody can lock you out from elsewhere), 100 per account from anywhere,
  60 sign-in requests per address in 10 minutes, 10 new accounts per address
  an hour. An IPv6 address counts as its whole /64 network. A browser that
  has signed in to an account before (a year-long cookie) isn't held back by
  that account's 100: its wrong passwords count against a limit of its own,
  so others' guesses can't lock you out of your own devices.
- Optional two-step sign-in with an authenticator app or emailed codes,
  with recovery codes (see Two-step sign-in).
- Passkeys (WebAuthn) for signing in without a password (see Passkeys).
- Sessions last 14 days and renew while in use. They end when the password
  changes, and **Your profile → Sign out other devices** ends all the others.
- Admin changes that decide who can do what, or where secrets go, ask for your
  password again if you haven't typed it in the last 15 minutes: people
  (adding, deleting, admin rights, passwords, emails, invitations, signing
  them out), settings, model providers, email and web search settings,
  generators and voice and speech servers, bots with shell tools, and
  changes to your own two-step sign-in, and groups.
- Changing your email address needs your password, and the old confirmed
  address is told. Only confirmed addresses are reserved, so nobody can block
  yours by typing it first.

**What bots can reach.**
- Shell tools from `-tools` run only in turns an admin starts, with a minimal
  environment (`PATH`, `HOME`, `LANG`, `LC_ALL`, `TZ`, plus what the tool's
  `env` lists), so they never see the server's keys. Arguments a model
  supplies must match `arg_pattern` (by default letters, digits and
  `._/:@=+,-` and spaces, up to 200 characters) and can't start with `-`
  unless the tool sets `allow_options`, so they can't switch on a command's
  options.
- Recall across someone's conversations only works in their own direct
  conversation with the bot, and only brings back their own messages.
- Bots' prompts, tools and settings are visible to their creator and admins;
  others see the public profile.

**Network.**
- `/mcp` always needs its key, takes JSON only, and refuses requests from web
  pages. Every listener refuses host names it doesn't know (DNS rebinding);
  add yours with `-allowed-hosts`.
- Plain HTTP is refused on network addresses: use `-tls-auto`, `-tls-cert`, or
  a reverse proxy with `-trusted-proxy` (whose `X-Forwarded-For` is then used
  for limits). `-insecure-http` overrides this.
- Backend addresses can't be cloud metadata services or link-local addresses.
  A saved key or password is only kept for an edit that leaves the backend's
  address unchanged, so it can't be redirected to another server.

**Uploads and storage.** Pictures over 40 megapixels (or 12,000 px a side)
are refused before anything decodes them. Each non-admin can upload 2 GB a
day, and nothing is saved when the media disk has less than 1 GB or 5% free.
Profile pictures lose their metadata (location included) like shared photos.
Uploads must arrive within 3 minutes, and each person can keep 8 live
connections open.

**Upgrading from 0.15 or earlier.** Scripts calling `/mcp` need the key and
`Content-Type: application/json`. A network address without HTTPS needs
`-tls-auto` (or `-trusted-proxy`, or `-insecure-http`). Names in `-admins`
that aren't registered yet must be created by an admin. Saved secrets are
encrypted on first start; back up `lounge-secret-key`.

**Keeping it patched.** Check dependencies and the Go standard library for
known vulnerabilities now and then (and before exposing a new version):

```bash
go get -u ./... && go mod tidy && go test ./...
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```


**Limits on repeated actions.** Each person can send up to 120 messages a
minute, and react, vote, pin, save, edit, schedule, mute, mark as read and
open threads at similar rates far above what anyone does by hand; link previews fetch at most 60 pages per
person an hour, four at a time. A runaway script gets "That's a lot in a
short time" instead of flooding a room. Sign-ins, uploads (encrypted files
included) and dictation have their own limits.

## Use it from Claude Desktop / Claude Code

Build the binary, then add it as a stdio server. Use absolute paths, since the
client's working directory is unpredictable:

```json
{
  "mcpServers": {
    "go-mcp": {
      "command": "/absolute/path/to/bin/mcp-server",
      "args": ["-tools", "/absolute/path/to/examples/tools.json",
               "-memory-file", "/absolute/path/to/memory.json"]
    }
  }
}
```

For Claude Code: `claude mcp add go-mcp -- /absolute/path/to/bin/mcp-server`.

HTTP mode is a plain JSON POST endpoint for your own scripts and services;
it doesn't implement MCP's Streamable HTTP session/SSE handling, so use stdio
for MCP clients.

## Prompts

Templates live in `prompts/<name>.txt` and use Go `text/template`. They're
re-read on every call, so edits apply without a restart. An optional leading
comment becomes the description; top-level fields become prompt arguments.

```
{{- /* Answer a question using session notes. */ -}}
{{- range .memory}}
- {{.Content}}
{{- end}}
Question: {{.input}}
```

Reserved keys: `memory` (list of items with `.Content`, `.Tags`, `.Timestamp`)
and `session_id`. Unset variables render as empty strings.

## Tools

Built in: `echo`, `word_count`, `current_time`, `uuid`. Add your own by:

- **Go function** — register a `tools.FuncTool` in `cmd/mcp-server/main.go`.
- **Shell command** — add it to a tools JSON file:

```json
{ "tools": [
  { "name": "disk_usage", "command": "df", "args": ["-h"], "description": "..." },
  { "name": "grep_logs", "command": "grep", "args": ["-n"], "allow_args": true, "timeout_seconds": 10 }
]}
```

Commands run directly, not through a shell, and caller args are rejected unless
`allow_args` is true. Output is capped at 1 MB. Treat `allow_args` tools as
giving the model control of that command's arguments, within these limits:

| Field | |
|---|---|
| `arg_pattern` | Regular expression each argument must match whole (default: letters, digits, `._/:@=+,-` and spaces, up to 200 characters) |
| `allow_options` | Let arguments start with `-` (off by default, so a model can't add `--output=…` or `-e`) |
| `env` | Environment variables passed through (`NAME`) or set (`NAME=value`). Otherwise tools only get `PATH`, `HOME`, `LANG`, `LC_ALL` and `TZ` |

- **Any type** implementing `tools.Tool` (`Name`, `Run`), optionally
  `Description()` and `InputSchema()`.

## Memory

Three backends sit behind the same `memory.Store` interface:

| Backend | How to enable | Good for |
|---|---|---|
| In-process | `-memory-store` (or stdio mode without `-data-dir`) | Testing; lost on exit |
| JSON file | default: `memory.json` in the data folder; or `-memory-file` | One server process, small memory |
| MySQL / MariaDB | `MCP_MEMORY_DSN=...` or `-memory-dsn` | Durable, shared by several server instances, queryable with SQL |

### MySQL

```bash
# MySQL from docker-compose.yml, published on this machine (passwords in .env):
docker compose -f docker-compose.yml -f docker-compose.test.yml up -d mysql
export MCP_MEMORY_DSN="lounge:$MYSQL_PASSWORD@tcp(127.0.0.1:3306)/lounge"   # or an existing server
./bin/mcp-server
```

To run the whole Lounge in containers instead, see
[Running with Docker Compose](#running-with-docker-compose).

The DSN uses [go-sql-driver](https://github.com/go-sql-driver/mysql#dsn-data-source-name)
syntax; `parseTime` and UTC are set for you. Prefer the env var over the flag so
the password doesn't appear in `ps` output. In a Claude Desktop config, put it
under `"env": {"MCP_MEMORY_DSN": "..."}`.

On startup the server creates two InnoDB tables if missing (disable with
`-memory-migrate=false` and run the DDL in `internal/memory/mysql.go` yourself):

- `memory_items`: `id`, `session_id`, `content`, `metadata` (JSON text),
  `embedding` (float32 BLOB), `created_at`
- `memory_tags`: `(memory_id, tag)`, cascading on delete

The database user needs `SELECT, INSERT` (plus `CREATE, REFERENCES` for the
migration). Written for MySQL 5.7+/8.x and MariaDB 10.5+ (run the MySQL tests below against yours).

**How search works:** tag filtering and recency are done in SQL. Similarity
ranking is done in Go over the session's newest 5,000 matching rows, because
stock MySQL has no vector index. That's fast for per-session memory in the
thousands. Past that, put a vector database behind `memory.Store`.

To delete a session's memory: `DELETE FROM memory_items WHERE session_id = '...';`
(tags cascade).

To test the backend against your database:

```bash
MCP_TEST_MYSQL_DSN="$MCP_MEMORY_DSN" go test ./internal/memory ./internal/chat -run MySQL -v
```

The same behaviour tests run against every backend, so the MySQL store is
checked against exactly what the in-process store does.

### Embeddings

The memory store uses a dependency-free hashing embedder with cosine
similarity, which behaves like keyword matching (the Lounge's own message and
document search can use a real embedding model: see *Search by meaning*). Swap in a real `memory.Embedder` (for
example, an embeddings API) for semantic search. The MySQL store re-embeds old
rows on the fly if the vector size changes.

## Testing

- **Go tests**: `go test ./...` runs everything that needs no outside
  services (seconds).
- **MySQL**: with a scratch MySQL or MariaDB (never your real database: the
  tests empty their tables),
  `MCP_TEST_MYSQL_DSN='user:pass@tcp(127.0.0.1:3307)/db' go test ./internal/chat ./internal/memory -run MySQL -v`
  also checks the MySQL store, and that a backup loads into MySQL and comes
  back out the same.
- **Browser tests** (`tests/browser`): build the server, start a throwaway
  copy of it (its own port and a temporary folder, deleted afterwards) and
  click through the main screens in Chromium the way a person would:
  messages, emoji, reactions, replies, pins and saved messages, polls,
  documents, scheduled posts, an encrypted chat between two people (with an
  encrypted picture and document, and recovering a forgotten passphrase),
  threads, read receipts, who's online, muting, mentions & replies,
  moderators, auto-delete, export, search filters, the admin dashboard, the
  profile, data download,
  help, every admin screen and the phone layout.
  It needs Node.js and Go.

  ```
  cd tests/browser
  npm install && npx playwright install chromium   # once
  npm test
  ```

  `ONLY=polls,documents npm test` runs some of them, `HEADED=1` shows the
  browser, and `KEEP=1` keeps the server's folder. A failure leaves a
  screenshot and the server's log in `tests/browser/output/`.

## Layout

```
cmd/mcp-server/     entry point and flags
internal/server/    handler map, stdio loop, HTTP, article + MCP + chat handlers
internal/chat/      bots, users, rooms, DMs, messages, live events; in-memory + MySQL stores
internal/web/       Lounge: accounts, permission-checked gateway to the MCP methods, SSE, pictures, artifacts and publishing
internal/web/artifactlib/  bundled preview libraries (React, TypeScript, Tailwind, marked, highlight.js, Mermaid, d3), the React/Markdown runners and the live session page
internal/sandbox/   Docker Engine client for code sessions: hardened containers, exec, files, archives
internal/imagegen/  Stable Diffusion client (AUTOMATIC1111 / Forge / SD.Next API)
internal/videogen/  ComfyUI client: LTX-Video and Wan 2.2 workflows, custom workflows
internal/websearch/ web search (SearXNG, Brave, Tavily) and reading pages safely
internal/mail/      SMTP sender (STARTTLS, TLS) for invitations and account emails
internal/media/     pictures, audio and project files on disk, one folder per conversation
internal/tts/       voice clients (two Silero APIs, VibeVoice's WebSocket, OpenAI-compatible speech), speech text cleanup, WAV joining
internal/wsclient/  minimal WebSocket client shared by Vosk and VibeVoice
internal/mcpclient/ client for other MCP servers (Streamable HTTP, HTTP+SSE, stdio)
internal/webpush/   Web Push: message encryption (RFC 8291) and VAPID (RFC 8292)
internal/activity/  the activity log (JSON lines, rotated)
tests/browser/      browser tests (Playwright): npm test
internal/docs/      reading documents (PDF, Office, OpenDocument, HTML, text) and finding passages
internal/web/static the browser app (HTML/CSS, bundled fonts under the SIL OFL) as ES modules:
                    app.js (entry: sign-in, sidebar, conversation view, live updates), chat.js
                    (messages and what you do with them), dialogs.js, e2e.js (encryption),
                    social.js (threads, read receipts, online, muting, mentions & replies),
                    rooms.js (moderators, auto-delete, export), dashboard.js (admin
                    dashboard), media.js, code.js,
                    account.js, admin.js, help-ui.js and help.js (the help text)
internal/embed/     embedding models (Ollama, OpenAI-compatible) for search by meaning
internal/prompts/   template loading and argument discovery
internal/tools/     Tool interface, registry, func/shell tools, async jobs
internal/memory/    Store interface, in-memory/file and MySQL stores, embedder
internal/llm/       Model + ChatModel (roles, tool calls, token counts): echo, Anthropic, OpenAI, Ollama; model lists
internal/mcp/       wire types
prompts/            templates (also embedded into the binary as a fallback)
examples/tools.json sample shell tools
examples/bots.json  sample bots (Llama personas and an echo test bot)
examples/image-backends.json  sample Stable Diffusion generator
examples/tts-backends.json    sample Silero voice server
examples/video-backends.json  sample ComfyUI video generators (LTX-Video and Wan 2.2)
```

## Differences from the article

- Stdio stops cleanly on EOF instead of sleeping and polling, and response
  writes are serialized so concurrent handlers can't interleave output.
- Handlers recover from panics and report them as errors.
- Async jobs run on their own timeout context, not the request's.
- Prompt names are validated to block path traversal.
- Minimal dependencies: just the MySQL driver (UUIDs come from `crypto/rand`).

## License

Copyright (C) 2026 pcmerc

This program is free software: you can redistribute it and/or modify it
under the terms of the GNU General Public License as published by the Free
Software Foundation, either version 3 of the License, or (at your option)
any later version.

This program is distributed in the hope that it will be useful, but WITHOUT
ANY WARRANTY; without even the implied warranty of MERCHANTABILITY or
FITNESS FOR A PARTICULAR PURPOSE. See the GNU General Public License for
more details.

You should have received a copy of the GNU General Public License along
with this program (`LICENSE`). If not, see <https://www.gnu.org/licenses/>.

The same license covers every earlier version in this repository: the
first check-in (0.69.1) and releases v0.69.2 to v0.69.24, which were
published before `LICENSE` was added.

SPDX: `GPL-3.0-or-later`. Code from others keeps its own license, and each
is compatible with the GPL:

- `internal/third_party/`: code copied from the Go project, go-smb2,
  go-nfs-client and go-xdr (BSD and ISC licenses, next to each copy).
- Go modules: `go-sql-driver/mysql` (MPL-2.0) and `filippo.io/edwards25519`
  (BSD).
- In the web app: the fonts (SIL Open Font License, `internal/web/static/fonts/`),
  the emoji data (`internal/web/static/emoji-LICENSE.txt`) and the libraries
  artifacts use (`internal/web/artifactlib/THIRD-PARTY-LICENSES.txt`).

Release archives carry all of these in `licenses/`, next to `LICENSE`.
