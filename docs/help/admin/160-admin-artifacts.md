---
id: admin-artifacts
group: Bots and models
title: Artifacts and published links
---

Bots with files on make **artifacts**: web pages, React apps, documents, diagrams. They show live in a panel beside the conversation, and people can **publish** them to a lasting link. This page covers keeping previews safe and managing published links.

## How previews are kept safe

- Previews run **sandboxed**, apart from everyone's accounts: a page a bot made can't act as the person viewing it.
- **For the strongest separation**, start the server with `-preview-addr :8444` (or `-preview-url https://preview.your-domain`), so previews run on an address of their own, a different origin from the Lounge. Recommended for any Lounge open to the internet.

## Published links

- **Publish** gives an artifact or a live code session page a lasting `/share/…` link.
- The publisher chooses **people signed in** or **anyone with the link**.
- A link stops working if what it shows is deleted, or its publisher loses access to the conversation.

## Admin → Published links

{{shot:admin-links|Admin → Published links.}}

1. Open **Admin → Published links**: everything published, with who published it, when, and whether it's public.
2. Open one to check what it shows.
3. **Take down** any link that shouldn't be up.

**Settings → Public artifact links** off pauses **every** public link at once (links for signed-in people keep working), and stops new public ones.

## Privacy and security

- **Public links can be passed on** and found by anyone. Review the public ones regularly.
- **Code session pages show command output**, which can include file contents or keys printed by mistake. Check before allowing public links for them.
- If something sensitive was published, **Take down** first; then find out what was exposed (the link's creation date tells you for how long).
