---
id: pins
group: Chatting
title: Mentions, pins, saved messages and search
---

Four ways to keep track of what matters: **Mentions & replies** collects what's addressed to you, **pins** keep key messages at the top of a conversation for everyone, **saved messages** are your private bookmarks, and **search** finds anything else.

## Mentions & replies (just for you)

**Mentions & replies** in the sidebar lists, from all your conversations:
- when someone **@mentions** you,
- when someone **replies in a thread** you started,
- when someone **reacts** to your message.

A number next to it shows how many are new.

1. Open **Mentions & replies**.
2. Click one to go to the message (or open its thread).

Opening the list marks them all as seen.

## Pinned messages (for everyone)

Pin what people keep asking for: the address, the plan, the agreed dates, the meeting link.

**To pin a message:**
1. Point at it and press **⋯** (**More actions**).
2. Choose **Pin for everyone**.

**To see pins:** press **Pinned** at the top of the conversation. Its count shows how many there are. Click a pin to jump to the message.

**To unpin:** **⋯ → Unpin** on the message.

Anyone in the conversation can pin and unpin.

## Saved messages (just for you)

1. Point at a message and press **⋯ → Save for me**.
2. Find it later under **Saved messages** in the sidebar.
3. Click a saved message to go to it; **Remove** takes it off the list.

Nobody else sees your saved list. If the message is deleted, it disappears from your list too.

## Search

{{shot:search-window|Searching with filters.}}

1. Press **Search** at the top of a conversation.
2. Type what you're looking for.
3. Under **Where**, choose **This conversation** or **All my conversations**.
4. Press **Enter**. Results show the message with a little context; click one to go to it.

?semantic Search also works by **meaning**: "car" also finds a message about an automobile. Exact words and names still come first when they match.

**Filters** narrow the results:
- **From**: **Anyone**, or one person or bot.
- **From date** / **To date**: on or after, on or before.
- **With a picture, video or document**: only messages with one attached.
- **Threads**: **Everywhere**, **Only in threads**, or **Not in threads**.

With a filter set, you can leave the words empty: for example, everything one person wrote last week.

How far back search looks: the newest **50,000** messages in the conversations you're searching (**5,000** if your server keeps its data in a MySQL database). That's years of messages for most people. To search further back in one conversation, choose **This conversation** under **Where**.

Each person can run two searches at a time. If you start more, or the server is busy with many people searching, yours waits a moment and then runs.

## Going to an older message

Clicking a pinned, saved or found message scrolls to it when it's loaded. If it's further back, the Lounge tells you so: scroll up and press **Show earlier messages** until it appears, then click it again.

## Privacy and security

- Search only looks in conversations you're a member of.
- **Encrypted messages can't be searched**: the server can't read them, which is the point.
- Pins are visible to everyone in the conversation; save the message instead if it's just for you.

## Troubleshooting

- **Search doesn't find a message I know is there.** Check **Where** (this conversation or all), clear the filters, and try fewer or different words. Encrypted messages never show. A very old message may be past how far back search looks: choose **This conversation** to search further back there.
- **Search takes a moment to start.** Your earlier searches, or many people searching at once, are still running; it starts as soon as there's room.
- **The Mentions number won't go away.** Open **Mentions & replies**: opening it marks everything as seen.
