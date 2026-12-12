---
id: admin-connectors
group: Bots and models
title: Connected apps
---

Let bots read **Google Drive**, **Microsoft 365** (OneDrive, SharePoint), **Jira & Confluence**, **GitHub** and **GitLab**: **Admin → Connected apps**. Everything is **read only**: the apps are asked for read access, and the Lounge only reads.

{{shot:admin-connectors|Admin → Connected apps.}}

## Setting up an app

1. Under **General**, check **The Lounge's address**. It shows the **Redirect address** to give each app.
2. In the app's section, follow where it says to register the Lounge:
   - **Microsoft 365**: an app registration in Entra ID; **Tenant**: `organizations` (any work account), or your tenant ID or domain.
   - **Google**: an OAuth client in Google Cloud Console.
   - **Atlassian**: an OAuth 2.0 app in the developer console.
   - **GitHub**: a **GitHub App** with read-only permissions (Contents, Issues, Pull requests, Metadata), so access stays read-only.
   - **GitLab**: an application on your GitLab (enter the **GitLab address** for self-hosted).
3. Paste the **Client ID** and **Client secret**.
4. Tick **Let people connect …**.
5. **Save** (asks for your password).

## Two kinds of connection

- **Personal**: people connect their own accounts under **Your profile → Connected apps** and choose which bots may read them. Those bots read them **only in a direct chat with that person**, never in rooms.
- **Shared**: under **Shared connections**, connect an account for everyone and choose the bots that may read it, **in any conversation** they're in. Use an account that sees only what everyone using those bots may see.

## Privacy and security

- **The prompt-injection fence**: once a bot has read from an app in a reply, its other tools are off for the rest of that reply, so instructions hidden in a document or issue can't send what it read anywhere.
- **Shared connections are the risky kind**: anyone who can talk to those bots can ask about anything that account sees. Use a dedicated account with narrow access.
- Client secrets are encrypted and never shown again.
- Anything a bot reads becomes part of that chat and goes to the bot's model: pair connected apps with local bots for confidential material.
- People can revoke access from the app's own settings too.

## Troubleshooting

- **"Access wasn't allowed at the app".** The app's admin settings may require approval of third-party apps (Entra ID "admin consent", Google Workspace app access control).
- **Redirect mismatch.** Copy the redirect address exactly.
- **"Couldn't connect it: you may have reached the limit".** Some apps limit how many tokens a user can grant.
