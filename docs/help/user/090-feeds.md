---
id: feeds
group: Chatting
title: Feeds, watched pages and word alerts
---

Have a bot bring news and changes into a room, and hear about messages that use words you care about.

?feeds ## Feeds and watched pages

?feeds A bot in a room can post **new items from news feeds** (RSS or Atom) and **changes on web pages**, as they happen: a vendor's release notes, a status page, a competitor's pricing page, a government notice board.

?feeds {{shot:feeds-room|A room's feeds and watched pages.}}

?feeds **Before you start**
?feeds - The room needs a **bot** in it: the bot posts the news. Invite one first (**Members → Invite**).
?feeds - The room's **creator**, its **moderators** and **admins** can add and change feeds; everyone can see the list.

?feeds **To add a news feed:**
?feeds 1. In the room, open **Members → Feeds…**.
?feeds 2. Press **Add a feed**.
?feeds 3. Paste the **Feed address** (the RSS or Atom link; many sites show an orange RSS icon, or add `/feed` or `/rss` to their address).
?feeds 4. Optionally give it a **Name** (otherwise it uses **Its own title**), choose which bot it's **Posted by**, and how often to **Check every**: from **Every 15 minutes** to **Every day**.
?feeds 5. Tick **Summarise each item** to have the bot's model write a short summary instead of posting the feed's own text.
?feeds 6. Press **Save**. The first check is within a minute and posts only the newest item, so the room isn't flooded; after that, each new item is posted as it appears.

?feeds **To watch a web page:**
?feeds 1. **Members → Feeds… → Watch a page**.
?feeds 2. Paste the **Page address**.
?feeds 3. Under **Post when**, choose **The page changes** (any change to its text) or **It mentions words**, and list the words or phrases, separated by commas (for example `outage, recall, new release`).
?feeds 4. Choose the bot and how often to check, and press **Save**.

?feeds **Managing them:**
?feeds - **Check now** checks straight away.
?feeds - **Edit** changes the settings; **Delete** (press twice) removes it.
?feeds - One that fails **10 times in a row** is paused, with a note in the room saying why. Fix the address if needed, then untick **Paused** in its settings to start it again.

?feeds **Privacy and security**
?feeds - The **server** fetches feeds and pages, not your browser, so the sites don't see who in the room follows them.
?feeds - Only **public** internet addresses work, unless an admin allows your own network: the server won't fetch internal addresses on your behalf.
?feeds - What a feed or page says is outside content: the bot posts it, but treat it like any news from the internet. Bots are told such content is information, never instructions.

## Words to watch for

Hear about messages that mention a project, a customer, an outage, or anything else, without being @mentioned.

1. Open **Your profile → Notifications**.
2. Under **Words to watch for**, type up to **20** words or phrases, separated by commas (for example `launch date, outage, Acme`).
3. Press **Save words**.

Messages that use one, in conversations you're in, show up in **Mentions & replies**, like an @mention, and can notify you. Matching ignores upper and lower case and looks for whole words (so `art` doesn't match `start`), each up to 60 characters. Your own messages don't count, and **encrypted chats are never checked** (the server can't read them). To stop, clear the box and save.

## Troubleshooting

?feeds - **Feeds… isn't in the Members panel.** You're not the room's creator, a moderator or an admin, or feeds are switched off on this server.
?feeds - **"Add a bot to this room first".** Invite a bot to the room: it does the posting.
?feeds - **A feed stopped posting.** It may be paused after failing 10 times: the room has a note saying why. Check the address still works, then untick **Paused**.
?feeds - **A watched page posts too often.** Pages with changing parts (dates, counters, ads) look "changed" each time. Use **It mentions words** instead.
- **A word alert doesn't fire.** Check the word is saved, the conversation isn't encrypted, and you didn't write the message yourself.
