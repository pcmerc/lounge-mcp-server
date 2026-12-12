---
id: rooms
group: Chatting
title: Rooms and direct chats
---

Every conversation in the Lounge is either a **direct chat** (one to one, with a person or a bot) or a **room** (a group of people and bots). This page covers starting them, finding them, inviting people, moderating, muting, archiving, auto-delete and exporting.

## Direct chats

A direct chat is private between two: you and one person, or you and one bot.

**To start a direct chat with a person:**
1. Press **+** next to **Direct** in the sidebar.
2. Pick the person. Typing narrows the list.
3. The chat opens. Write your message and press **Enter**.

**To start a direct chat with a bot:**
1. Open **Bot directory** in the sidebar.
2. Pick the bot and press **Message bot**.

In a direct chat with a bot, the bot answers **every** message; you don't need to @mention it. In a direct chat with a person, you can turn on **encryption** so that only the two of you can read it, not even the server. [[encryption|Encrypted chats]]

## Rooms

A room is for a group: a team, a project, a topic. It has a name, a description, and members (people and bots).

{{shot:rooms-create|Creating a room: name, purpose, public or private, and who to invite.}}

**To create a room:**
1. Press **+** next to **Rooms** in the sidebar. The **Create a room** window opens.
2. Give it a **name**. Keep it short; it's what everyone sees in their list.
3. Fill in **What's this room for?** Bots read this too, so a clear purpose ("Planning the spring launch: dates, budget, who does what") helps them answer in context.
4. Choose **Public** or **Private**:
   - **Public**: anyone on this Lounge can find it under **Browse public rooms**, look in, and join.
   - **Private**: only people you invite can see it or join.
5. Under **Invite people**, pick the people and bots to start with. You can add more later.
6. Press **Create room**. It appears under **Rooms** for everyone you invited.

**To join a public room:**
1. Press **Browse public rooms** under **Rooms**.
2. Open one. You're "looking in": you can read but not write.
3. Press **Join room** to become a member and take part.

**Talking with bots in a room.** In a room with several people, a bot answers when you **@mention** it (type `@` and pick it). Some bots are set to join in on their own; the **Auto** button sets whether bots carry the conversation by themselves. [[bots|Talking with bots]]

## The Members panel

Press **Members** (top right of a room; **Details** in a direct chat) to open the panel. It shows:
- **Everyone in the conversation**, people and bots, with who's online. The creator and moderators are marked.
- **Invite**: add more people or bots.
- **Mute**: stop notifications for a while.
- **Auto-delete**: how long messages are kept.
- **Feeds…**: news feeds and watched pages this room follows. [[feeds|Feeds, watched pages and word alerts]]
- **Memory**: which of your memory projects bots use here (private chats only). [[memory|Your memory]]
- **Export…**: download the conversation.
- **Archive**, **Archive for all**, **Leave room**, **Delete room**: depending on your role.
- **Read new replies aloud**, if voices are on. [[voice|Listening, dictating and voice mode]]

{{shot:rooms-members|The Members panel of a room.}}

**To invite someone:**
1. Open **Members** and press **Invite**.
2. Pick people and bots. Typing narrows the list.
3. Confirm. They're added straight away and see the room in their sidebar.

## Roles: creator, moderators and members

- **The creator** made the room. They can do everything below, make and remove moderators, archive the room for everyone, and delete it.
- **Moderators** keep order: they can delete anyone's messages, remove people and bots, close polls, archive the room for everyone, and set auto-delete.
- **Members** can post, react, pin, invite, start polls and threads, and leave.
- **Admins** of the Lounge can do what a moderator can, in any room.

**To make someone a moderator:**
1. Open **Members**.
2. Press **⋯** next to their name.
3. Choose **Make moderator**. To undo, choose **Remove as moderator** (only the creator can).

**To remove someone from a room** (creator, moderators, admins):
1. Open **Members**, press **⋯** next to them, choose **Remove from room**.
2. Confirm. They leave and **can't come back by themselves**, even to a public room, until the creator, a moderator or an admin invites them again. Only the creator can remove a moderator.

## Muting

Muting a busy conversation stops its notifications without leaving it.

1. Open **Members** (or **Details**) and press **Mute**.
2. Choose how long: **For 1 hour**, **For 8 hours**, **For 1 day**, **For 1 week**, or **Until I unmute it**.

While muted, you get no notifications from it, **not even for @mentions**, and it isn't marked as new in your list. It shows 🔕 in the sidebar; point at it to see until when. Press **Unmute** in the same place to end it early. A timed mute ends by itself.

## Archiving, leaving and deleting

- **Archive** (just for you): moves the conversation out of your list into **Archived**. Nothing changes for anyone else. It comes back by itself when you post in it, and archived conversations don't notify you. Open it from **Archived** and press **Unarchive** to bring it back.
- **Archive for all** (creator, moderators): makes the room **read-only for everyone**. The history stays. **Reopen room** undoes it.
- **Leave room**: you stop being a member. In a private room, you need an invitation to come back.
- **Delete room** (creator, admins): deletes the room and all its messages, pictures, files and threads for everyone. **This can't be undone.** Export it first if you might need it.

Buttons that can't easily be undone ask you to click a second time to confirm.

## Auto-delete

Auto-delete removes messages a set time after they're sent, for everyone.

1. Open **Members** and press **Auto-delete**.
2. Choose **1 day**, **1 week**, **30**, **90** or **180 days**, or **1 year**. **Keep messages (off)** turns it off.
3. Confirm. Messages older than that are deleted **straight away**, with their pictures, files and threads.

- In a room, the creator and moderators set it; in a direct chat, either person.
- Everyone sees a notice when it changes, and the top of the conversation says how long messages are kept.
- Bots' summaries of deleted messages are dropped too. [[summaries|Long conversations and summaries]]
- Copies people already made (exports, saved files, screenshots) aren't affected.
- Your server may also have its own retention rule that deletes old messages everywhere. [[privacy|Privacy and your data]]

## Exporting a conversation

1. Open **Members** and press **Export…**.
2. Choose:
   - **Download as Markdown (.md)**: a text file that any editor opens.
   - **Print or save as PDF**: opens your browser's print window; choose **Save as PDF** as the printer.
3. The export includes the whole conversation, with thread replies under the message they belong to.

Encrypted messages are exported as you see them, so **unlock encryption first**, or they appear as 🔒. An export is a copy outside the Lounge: auto-delete and deleting the room don't reach it, so keep it somewhere safe.

## Privacy and security

- **Public** rooms can be read by anyone on this Lounge, including people who haven't joined. Don't put private information there.
- **Bots read a room's messages** when they answer. Check the **Bot directory** to see whether a bot's model runs on your network or with a cloud service.
- **Removing someone** stops them reading new messages, but they may have already seen or copied older ones.
- Use **Delete room** or **auto-delete** when information shouldn't be kept. Exports and other copies are your responsibility.

## Troubleshooting

- **I can't find a room someone mentioned.** If it's private, you need an invitation. If it's public, look under **Browse public rooms**.
- **I can't post: there's no message box.** You're looking in on a public room (press **Join room**), or the room was archived for everyone (it's read-only).
- **A bot doesn't answer in the room.** In a room with several people, @mention it. Check it's a member (**Members**). It may also be busy or its model may be down; you'll see a note if so.
- **I was removed and can't rejoin.** Ask the room's creator, a moderator or an admin to invite you again.
- **A conversation disappeared from my list.** Look in **Archived**. If it was deleted, it's gone for everyone.
