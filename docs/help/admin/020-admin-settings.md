---
id: admin-settings
group: Getting started
title: Settings: switching features on and off
---

**Admin → Settings** switches features on or off for everyone, right away. The **server enforces them** (not just the screens), so they also apply to bots and API calls. Turning something off keeps people's choices for when it's back on.

{{shot:admin-settings|Admin → Settings.}}

## Changing a setting

1. Open **Admin → Settings**.
2. Find the switch (the sections are listed on the left; or type in **Find a setting**).
3. Tick or untick it. It takes effect at once; people may need to reload to see screens change.

## Accounts

Defaults are shown in brackets.

- **Anyone can sign up** (on): the *Create account* tab on the sign-in page. **Off: only admins add people** (Users → Add person or Invite by email). Turn it off for a private Lounge.
- **Require a verified email** (off): new and existing accounts must confirm an email address before using the Lounge. Admins are exempt. Needs email set up.
- **People can create bots** (on): off means only admins create bots; people can still talk to existing ones.
- **People can create rooms** (on): off means only admins create rooms; direct chats still work.
- **Passkeys** (on): signing in with a phone, security key, Windows Hello, Touch ID or password manager. Needs HTTPS and a host name. Off: nobody can add one or sign in with one; passwords keep working.
- **Two-step sign-in** (on): people can add an authenticator or email code. Off: nobody new can set it up; anyone who has it keeps it.
- **API access for agents** (off): personal API tokens and agent accounts. [[admin-api|API access]]
- **Spending** (on): people's private budget tool, locked with their own passphrase.

## Media

- **Pictures** (on): `/image`, and bots making pictures (needs an image generator).
- **Videos** (on): `/video` and Animate (needs a video generator).
- **Sharing photos** (on): people attaching their own pictures, documents and other files (zip and the like; which kinds is in Document types).
- **Link previews** (on): a card for the first link in a message. The server fetches the page (public addresses only) and keeps the picture, so people's browsers never contact the linked site.
- **Show picture markers (troubleshooting)** (off): keeps bots' `[image: …]` lines in replies.
- **Document lab** (on): people can compare ways of reading documents.
- **Documents may be marked for cloud models** (on): each document is local-only unless the person who added it marks it **OK for cloud models**. **Off: no document goes to a cloud model**, marked or not.
- **Cloud models may read documents** (off): a cloud vision model listed under Document readers may read scanned pages and pictures (they're sent to it).

## Speech

- **Reading aloud** (on): listen buttons and reading replies aloud (needs a voice server).
- **Dictation** (on): the microphone and voice mode (needs a speech recognition server, or the next switch).
- **Dictation by the browser** (off): with no speech server, the browser's own recognition: **Chrome and Edge send audio to Google, Safari to Apple** (people are told first). Keep off unless that's acceptable.

## Replies

- **Show replies as they're written** (on): word by word, rather than all at once.
- **Auto replies** (on), **Replying for people** (on), **Suggested replies** (on).
- **Web search** (on): needs a search service (Admin → Web search) and each bot's own setting.
- **Files and projects** (on): bots writing files and artifacts.
- **Public artifact links** (on): links anyone can open without an account. Off: published links only open for signed-in people; public ones stop working until it's back on.
- **Plugins from repositories** (on): admins installing skills, agents and MCP servers from Git repositories.
- **People install plugins** (off): everyone may install privately.
- **Skill scripts** (off): bots may run scripts that come with skills, in a throwaway container with no network. Needs Docker.
- **Code sessions** (off) and **Code** (off): set up under Admin → Code sessions and Admin → Code first.
- **Translation** (on): needs a model under Admin → Translation.
- **Feeds and watchers** (on), **Feeds may read your network** (off).
- **Memory** (on).
- **Summaries of long conversations** (on). [[admin-summaries|Summaries]]
- **Local bots may fall back to cloud models** (off): a local bot may list a cloud model as a backup; then its conversations can be sent to that cloud service when its own model fails.

## Recommended for a privacy-focused Lounge

- **Anyone can sign up**: off. Invite people.
- **Require a verified email**: on (with email set up).
- **Dictation by the browser**: off.
- **Local bots may fall back to cloud models**: off.
- **Cloud models may read documents**: off.
- **Public artifact links**: off, unless people need to share pages outside.
- **Feeds may read your network**: off.
- **Skill scripts**, **People install plugins**: off unless needed.

## Troubleshooting

- **People still see a feature I turned off.** They need to reload. The server already refuses it.
- **A feature is on but doesn't work.** Most need something set up too (a generator, a search service, Docker); the switch's description says what. The Dashboard's **Server** checks show what's missing.
