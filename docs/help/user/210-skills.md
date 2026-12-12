---
id: skills
group: Bots
title: Skills
---

A **skill** is know-how a bot uses when a message calls for it: a checklist, a template, a house style, a way of working ("how we review a lease", "how to write our release notes"). Skills make bots consistent without repeating instructions every time.

{{shot:skills-list|The Skills window.}}

## Using skills

- **Automatically**: bots with skills use one by themselves when your message fits it. The reply shows **Used the … skill**.
- **By name**: start your message with **/** and the skill's name. Typing **/** lists the skills of the bots in the conversation.
- **Several at once**: start with up to three, like `/lease-review /client-memo sum up the lease`. The bot follows them in that order.
- A bot can also bring in more of its own skills while it answers (up to three per reply); the line under its reply says which. This can be turned off per bot.

## Making a skill

1. Open **Skills** in the sidebar and press **New skill**.
2. Fill in:
   - **Name**: short, lowercase, with dashes (`lease-review`). It becomes `/lease-review`.
   - **When to use it**: one line the bot reads to decide ("Use when someone asks to review a lease or rental agreement").
   - **Instructions**: the know-how itself. Write it as you'd brief a capable colleague: the steps, what to check, the format of the answer, what to avoid.
   - **Reference files** (optional): templates, examples, checklists the bot can read.
3. Save it.
4. Give it to a bot: open the bot's settings, go to **Skills**, tick it, and save. [[make-bot|Making a bot]]

**Tips:** one skill per job; put the most important rules first; include a short example of a good answer.

## Importing and exporting

- **Import (.zip)** takes a skill folder with a `SKILL.md` (the common format for agent skills).
- **Export** gives one back as a `.zip`, to keep or share elsewhere.

## Sharing

Your skills are **private**: they work on bots you made. **Ask to share** sends a skill to an admin; once approved, everyone can give it to their bots. To share, stop sharing or delete several skills at once, tick them (or **Select all**) and use the buttons above the list; each acts on the ticked skills it applies to.

## Installing from a repository

**Skills → Install from a repository…** installs skills from plugin repositories:

1. Paste a GitHub, GitLab, Gitea or Bitbucket link (or `owner/repo`), or a link to a `.zip`.
2. You see the repository's plugins and what each contains. Choose what to install:
   - **skills**,
   - **commands** (they become `/name` skills),
   - **agents** (they become bot templates: **Create a bot → Or start from a plugin agent**),
   - and, for admins, **MCP servers** (added switched off).
3. Tick several plugins (or **Select all**) and press **Install N selected plugins**, or install one at a time. **Back** returns to the repository's list.

Admins' installs are for everyone. If an admin allows it, anyone can install, privately: what you install works on your bots only.

**Installed plugins** (under Skills): **Check for updates** shows what changed before anything changes; **Uninstall** removes everything a plugin added. A skill you deleted from an installed plugin stays deleted when the plugin is updated.

## Privacy and security

- **Only install from sources you trust.** A skill is instructions a bot follows; a malicious one could tell a bot to mislead you or leak what it reads.
- Some skills come with **scripts**. When an admin allows it, bots run them in a throwaway container with no network, or in the conversation's code session, never on the server itself.
- Read a skill's instructions before giving it to a bot that has access to your documents or connected apps.
- Shared skills are reviewed by an admin before others can use them.

## Troubleshooting

- **My skill isn't used.** Make **When to use it** clearer, or call it by name with `/name`. Check it's ticked in the bot's **Skills**.
- **`/name` doesn't list my skill.** None of the bots in this conversation has it.
- **"Too many skills".** Bots have a limit (200 by default, set by an admin). Filter the list and untick ones the bot doesn't need.
