---
id: schedules
group: Bots
title: Scheduled posts
---

A bot can post in a conversation on a schedule: "every weekday at 8:00, summarise yesterday's conversation", "every Monday, check the stock sheet and list what's low", "remind us about the deadline on the 20th".

{{shot:schedules-edit|Setting up a scheduled post.}}

## Setting one up

1. Open the conversation. It needs a bot in it (**Members → Invite** to add one).
2. Press **Scheduled** at the top, then **Add a scheduled post**.
3. Pick the **bot**.
4. Under **What should it do?**, say in plain words what to post. The bot reads this each time, together with the conversation so far. Be specific: "Summarise the decisions and open questions from the last 24 hours, as a short bulleted list. If nothing happened, say so in one line."
5. Under **When**, choose:
   - **Every day** at a time,
   - **Weekdays (Mon–Fri)** at a time,
   - **On certain days**: tick the days and pick a time,
   - **Every hour**, or **Every few hours** (every 2, 3, 4, 6, 8, 12 or 24 hours),
   - **Once**: a date and time.

   Times are in your time zone (shown under the choices).
6. Press **Schedule it**. You'll see when it posts next.

## Afterwards

- The bot's posts are marked **⏰ scheduled**.
- The **Scheduled** list shows each post's next time and whether the last run worked.
- **Run now** runs it straight away (handy to check the wording).
- **Edit** changes it; untick **Switched on** to pause it without deleting it.
- **Delete** (press twice) removes it.

Only you (the person who set it up) or an admin can change or delete it.

## Whose permissions it uses

A scheduled post **runs as you**, the person who set it up: the bot can only use what you're allowed to use (your documents in private chats, your connected apps, and so on). If you leave the conversation, or can't use that bot any more, it stops and says why.

## Ideas

- **Daily stand-up**: "Every weekday at 9:00: list what people said they'd do yesterday and ask for updates."
- **Weekly digest**: "Every Friday at 16:00: summarise the week's decisions."
- **Monitoring**: "Every 3 hours: search the web for news about our product name and post anything new." (Needs a bot with web search.)
- **Reminder**: "Once, on the 19th at 10:00: remind everyone the report is due tomorrow."

## Privacy and security

- A scheduled post can read the conversation each time it runs, and uses the bot's model; for a cloud bot, that conversation goes to the cloud service each time.
- Because it runs with your permissions, don't schedule a bot that uses your connected apps in a room where others shouldn't see what it finds.

## Troubleshooting

- **"Add a bot to this conversation first."** Invite a bot to the conversation.
- **It didn't post.** Open **Scheduled**: the list says whether the last run worked and why not (the bot's model was down, a limit was reached, you left the conversation).
- **It posted at the wrong hour.** Times use the time zone shown when you set it up; edit it if you've moved.
