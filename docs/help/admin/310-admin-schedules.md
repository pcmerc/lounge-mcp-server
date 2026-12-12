---
id: admin-schedules
group: Conversations
title: Scheduled posts, polls and pins
---

What admins need to know about scheduled posts, polls and pins. How people use them is in **Help for everyone**.

## Scheduled posts

- Anyone in a conversation can have a bot there post on a schedule. Each person can have **20**, and each conversation **20**.
- A schedule **runs as the person who set it up**: admin-only tools and MCP servers only if an admin made it. **An admin changing someone's schedule doesn't make it run as the admin.**
- It switches itself off, with the reason shown, when that person leaves the conversation or loses access to the bot.
- Only the person who set it up, or an admin, can change or delete it.
- If the server was off when a post was due, it's made on start-up if it's less than two hours late; otherwise it waits for the next time.
- **Run only one server per database**, or posts may be made twice.
- Creating, changing and deleting schedules is in **Activity**.

## Polls and pins

- Anyone in a conversation can pin messages (up to **50**) and start polls.
- The poll's starter, the room's creator or moderators, and admins can close a poll.
- Both are stored with the conversation and included in backups and exports.
- Polls aren't available in encrypted chats.

## Privacy and security

- A scheduled post sends the conversation to the bot's model each time it runs; for cloud bots, consider how often.
- Schedules that use connected apps or admin tools act with their creator's access; review admins' schedules in shared rooms.
