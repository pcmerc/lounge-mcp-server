---
id: admin-skills
group: Bots and models
title: Skills and plugins
---

Anyone can make **skills** (**Skills** in the sidebar): instructions and reference files a bot uses when a message fits. Private skills only work on bots their owner made; to share one with everyone, its owner asks an admin. Admins also install **plugins** from repositories and control script running. The everyday use of skills is in **Help for everyone → Skills**.

## Approving shared skills

1. The number next to **Skills** in the sidebar is how many are waiting. Open **Skills**; they're under **Waiting for your approval**.
2. Open one and **read it all**: its instructions and reference files.
3. **Approve sharing**, or **Turn down…** with a note the owner sees.

Read a skill as you would a bot's instructions: **a shared skill goes into the instructions of every bot that uses it**. Turn down anything that tells bots to hide things, send data somewhere, ignore their rules, or that you don't understand. If its owner changes a shared skill, it comes back for approval. Admins' own skills are shared directly.

## Seeing and managing everyone's skills

Admins see all skills, private ones too, and can change, stop sharing or delete any of them. Making, sharing, approving and importing skills goes in **Activity**.

## Plugins from repositories

**Skills → Install from a repository…** (with **Settings → Plugins from repositories** on):

1. Paste a GitHub, GitLab, Gitea or Bitbucket link (or `owner/repo`), or a `.zip` link.
2. Review each plugin's **skills**, **commands**, **agents** and **MCP servers**.
3. Install. **Admins' installs are shared with everyone.** MCP servers are added **switched off**, for you to review under Admin → MCP servers.

**Installed plugins**: **Check for updates** shows what changed before anything changes; **Uninstall** removes everything a plugin added.

**People install plugins** (Settings, off by default) lets everyone install privately for their own bots; sharing still needs an admin.

## Skill scripts

Some skills come with Python or shell scripts. With **Settings → Skill scripts** on (off by default) and Docker set up under **Admin → Code sessions**, bots may run them **in a throwaway container with no network** (or in the conversation's code session), never on the server itself.

## Privacy and security

- **Only install from sources you trust**, and read what you install: a skill is instructions bots follow, and a script is code.
- Prefer pinning to repositories you control (a fork) so an upstream change can't reach your bots without your review. **Check for updates** before updating.
- Keep **Skill scripts** off unless you need them.
