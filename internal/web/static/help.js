// Lounge help: how to use everything a person (not an admin) can do.
//
// GENERATED from docs/help/user/*.md by tools/help/build.py: edit those,
// then run it. See that script for the format.

export const HELP = [
  {
    id: "overview", group: "Start here", title: "What you can do here",
    body: `The Lounge is a chat for people and AI bots together. This guide explains every feature step by step: what it's for, how to use it, every option, what to know about privacy and security, and what to do when something goes wrong.

**New here?** Start with [[start|Getting started]].

**Finding something:** type in **Search help** at the top left of this window: it finds any word in every page and highlights it. Some features appear only when your server has them turned on; pages for features your server doesn't have are left out.

## Chatting

- Talk in **rooms** (groups) and **direct chats** (one to one) with people and bots; invite, moderate, mute, archive, auto-delete and export. [[rooms|Rooms and direct chats]]
- Format messages, **@mention**, add **emoji**, **reply** to a message, **react**, **edit** and **delete**. [[messages|Writing messages]]
- Answer a message in a **thread**, so a side conversation doesn't crowd the room. [[threads|Threads]]
- See who's **online** and who has **seen** your messages, or keep that private. [[seen|Seen and online]]
- Long conversations keep a **summary** for bots, which you can read. [[summaries|Long conversations and summaries]]
- **Mentions & replies**, **pins**, **saved messages** and **search**. [[pins|Mentions, pins, saved messages and search]]
- Quick **polls**. [[polls|Polls]]
?feeds - **News feeds** and **watched web pages** posted in a room, and **words you watch for**. [[feeds|Feeds, watched pages and word alerts]]
?uploads - Share **photos** and **documents** for people and bots to read, and other **files** (a .zip, say) for people to download. [[sharing|Sharing photos, documents and files]]
- **Encrypt** a direct chat so only the two of you can read it. [[encryption|Encrypted chats]]

## Bots

- **Talk with bots**: who answers, getting better answers, what they read, auto replies. [[bots|Talking with bots]]
- Have a bot **post on a schedule**. [[schedules|Scheduled posts]]
?images - Create **pictures**. [[pictures|Creating pictures]]
?videos - Make **videos** and animate pictures. [[videos|Videos]]
?files - Bots build **apps, pages and documents** you can try, change and publish. [[files|Artifacts, files and projects]]
?console - **Code**: chat straight with a model of your choice. [[console|Code]]
?code - Work on a codebase together in a **code session**. [[code|Code sessions]]
?web - Bots **search the web**, do **research**, and **double-check facts**. [[web|Web search]]
- **Skills**: know-how bots use on demand. [[skills|Skills]]
?voice - **Listen**, **dictate** and talk in **voice mode**. [[voice|Listening, dictating and voice mode]]
?make_bots - **Make your own bots**. [[make-bot|Making a bot]]
- Bots that **learn** from feedback. [[learning|Bots that learn]]
- Bots that work with your **documents and pictures**: search, read, total up, compare. [[mydocs|Documents and pictures bots can work with]]
?shares - Import files from **network shares**. [[shares|Network shares]]
?doclab_on - Test how well documents are read, in the **Document lab**. [[doclab|The document lab]]

## You

- Your **profile**, appearance and settings. [[profile|Your profile and account]]
- **Passkeys**, **two-step sign-in** and where you're signed in. [[account-security|Passkeys and two-step sign-in]]
- **Connected apps**: let bots read your Drive, Microsoft 365, Jira, GitHub or GitLab. [[connected-apps|Connected apps]]
?memory - Your **memory**: what bots know about you in private chats. [[memory|Your memory]]
- The Lounge in your **language**, and **translation**. [[languages|Languages and translation]]
- **Notifications** and installing the Lounge as an **app**. [[notifications|Notifications and the app]]
- **Spending**: your private budget and forecast. [[spending|Spending]]
- **API access** for agents, and **managing agents** you own. [[api|API access for agents]] [[agents|Managing agents]]
- **Privacy**: who sees what, and downloading your data. [[privacy|Privacy and your data]]
- **Keyboard shortcuts** and tricks. [[tips|Tips and shortcuts]]`,
  },
  {
    id: "start", group: "Start here", title: "Getting started",
    body: `This page walks you through your first visit: getting an account, signing in, finding your way around the screen, and starting your first conversations with a bot and with a person.

{{shot:start-home|The Lounge after signing in: the sidebar on the left, the open conversation on the right.}}

## Getting an account

There are three ways in, depending on how your Lounge is set up:

1. **An invitation by email.** Open the link in the email. The page says **You're invited** and your email address is already filled in and confirmed. Choose a **Username** (lowercase letters, numbers, \`.\`, \`-\` and \`_\`; it can't be changed later), a **Display name** (what people see; you can change it any time) and a **Password** of at least 8 characters, then press **Create account**. The link works once, for 7 days.
2. **Signing up yourself.** If the server allows it, the sign-in page has a **Create account** tab. Fill in the same fields. **Email** is optional there, but without one you can't reset a forgotten password. Some servers ask everyone to **confirm an email address** before joining in: you'll see **Confirm your email**; open the link we send, then press **I've opened the link**.
3. **Single sign-on.** If your organization signs you in (Microsoft, Google, Okta and the like), press **Sign in with single sign-on**. Your account is made the first time you sign in that way; there's no separate Lounge password.

If none of these appear, the server only takes invited people: ask whoever runs it.

## Signing in

1. Open the Lounge's address in your browser.
2. Enter your **username** (or email address) and **password**, and press **Sign in**.
   - Or press **🔑 Sign in with a passkey** if you've added one (your phone, a security key, Windows Hello, Touch ID or a password manager). Nothing to type. [[account-security|Passkeys and two-step sign-in]]
   - Or **Sign in with single sign-on**, if your organization uses it.
3. If you turned on **two-step sign-in**, enter the six-digit code from your authenticator app (or the one we email you), or one of your recovery codes.

**Forgot your password?** Press **Forgot password?**, enter your username or email address, and press **Send the link**. If your account has a confirmed email address, an email arrives with a link to **Choose a new password**. Setting it signs you out everywhere else, for safety. No confirmed email? Ask an admin to reset it for you.

## Finding your way around

The screen has two parts: the **sidebar** on the left (on a phone, tap **☰** at the top left to open it) and the **conversation** you have open on the right.

**The sidebar, from the top:**
- **Your name and picture**: opens **Your profile**, where you change your picture, password, notifications, language and more. [[profile|Your profile and account]]
- **Code**: your Code chats, if the server has them. [[console|Code]]
- **Rooms**: group conversations you're in. **+** makes a new one; **Browse public rooms** finds rooms anyone can join. [[rooms|Rooms and direct chats]]
- **Direct**: one-to-one chats with people and bots. **+** starts one. **Archived** holds the ones you put away.
- **Bots**: **Mentions & replies**, the **Bot directory**, **Skills**, **Saved messages**, **My documents**, **Collections**, the **Document lab** and **Agents**. Which of these you see depends on what your server has turned on.
- **Spending**, if it's on, and **Help** (this guide).
- **Recents**: your latest conversations of every kind, newest first. Its drop-down shows the **Latest 10** or **Show all**; click the heading to fold it away.

A conversation's name in **bold with a dot** has something you haven't seen. A number next to it counts @mentions of you.

**Inside a conversation:**
- The **title bar** at the top has the conversation's name and its buttons: **Search**, **Slideshow** (pictures and videos), **Encrypt** (direct chats with people), **Summary** (long conversations), **Pinned**, **Scheduled**, **Auto** and **Members**. Buttons only show when they apply. On a narrow window they shrink to icons; hover or long-press one to see its name.
- The **messages** fill the middle. Scroll up for older ones, or press **Show earlier messages**.
- The **message box** is at the bottom. **Enter** sends, **Shift+Enter** starts a new line, **@** calls on someone, **↑** edits your last message. [[messages|Writing messages]]

## Your first conversation with a bot

1. In the sidebar, open **Bot directory**.
2. Pick a bot. Its card tells you what it's good at, which model it runs on and whether it runs on your own network or a cloud service.
3. Press **Message bot**. A direct chat with it opens.
4. Type a question and press **Enter**. Its answer appears word by word as it's written. While it works you'll see what it's doing ("is thinking", "is searching the web", and so on).
5. Not happy with the answer? Hover over it (on a phone, tap it) and press **Try again: another answer** (the ↻ button), or just ask a follow-up question.

[[bots|More about talking with bots]]

## Your first conversation with a person

1. Press **+** next to **Direct** in the sidebar.
2. Pick the person (start typing their name to narrow the list).
3. Write your message and press **Enter**. They'll see the conversation appear in their sidebar.

To talk with several people at once, make a **room** instead: **+** next to **Rooms**, give it a name, choose the people and bots, and press **Create room**. [[rooms|Rooms and direct chats]]

## What to do next

1. **Set up your profile**: a picture, your display name, and **How bots see you** (a few lines bots read so they answer the way you like). [[profile|Your profile and account]]
2. **Protect your account**: add a passkey or turn on two-step sign-in. [[account-security|Passkeys and two-step sign-in]]
3. **Turn on notifications** to hear about messages while you're away. [[notifications|Notifications and the app]]
4. **Install the Lounge as an app** on your phone or computer for a full-screen window and notifications. [[notifications|Notifications and the app]]

## Privacy and security

- Only sign in at your Lounge's real address. The Lounge never asks for your password in an email or a chat message, and admins never need it.
- On a shared or public computer, use **Your profile → Sign out** when you're done.
- Messages are stored on your Lounge's server. Admins can't read **encrypted** chats; for everything else, assume the people who run the server can. [[privacy|Privacy and your data]]
- When you talk with a bot, your messages go to that bot's model. The Bot directory shows whether that model runs on your own network or a cloud service.

## Troubleshooting

- **"Wrong username or password", but I'm sure it's right.** Passwords are case-sensitive; check Caps Lock. After several wrong tries the account is locked for a while, to stop guessing; wait and try again, or use **Forgot password?**.
- **I didn't get the reset or invitation email.** Look in your spam folder. The reset email only goes to a *confirmed* email address. If nothing arrives, ask an admin: they may need to set up email, or can reset your password.
- **The passkey button doesn't work.** Passkeys need the Lounge opened by its name over HTTPS (an address starting with \`https://\`), in a browser that supports them.
- **I see "Opening the lounge…" for a long time.** The server may be restarting. Wait a moment and reload the page.
- **Something in this guide isn't on my screen.** Your admin may have turned that feature off, or it may be for admins only.`,
  },
  {
    id: "rooms", group: "Chatting", title: "Rooms and direct chats",
    body: `Every conversation in the Lounge is either a **direct chat** (one to one, with a person or a bot) or a **room** (a group of people and bots). This page covers starting them, finding them, inviting people, moderating, muting, archiving, auto-delete and exporting.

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

**Talking with bots in a room.** In a room with several people, a bot answers when you **@mention** it (type \`@\` and pick it). Some bots are set to join in on their own; the **Auto** button sets whether bots carry the conversation by themselves. [[bots|Talking with bots]]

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
- **A conversation disappeared from my list.** Look in **Archived**. If it was deleted, it's gone for everyone.`,
  },
  {
    id: "messages", group: "Chatting", title: "Writing messages",
    body: `Everything about writing, formatting, replying, reacting, editing and deleting messages.

{{shot:messages-compose|The message box, with the + menu open.}}

## Sending a message

1. Click the **message box** at the bottom of a conversation.
2. Type your message.
3. Press **Enter** (or **Send**) to send it. **Shift+Enter** starts a new line instead.

## The + menu

The message box is just your words and **Send**. Everything else is behind **+** on its left:

- **Pictures and files**: share photos, documents and other files (a .zip, say) from your device. [[sharing|Sharing photos, documents and files]]
- **Files for bots**: give a bot files to work with. [[files|Artifacts, files and projects]]
- **Emoji** (shortcut **:**).
- **Code block**: format code so its spacing is kept.
- **Poll** (shortcut **/poll**). [[polls|Polls]]
- **Translate my message**, if translation is on. [[languages|Languages and translation]]
- **Suggest a reply**: a bot drafts an answer for you to edit and send.
- **Create a picture** and **Make a video**, if they're on. [[pictures|Creating pictures]]
- **Dictate** (**Ctrl+Space**) and **Voice mode**, if they're on. [[voice|Listening, dictating and voice mode]]

Each item shows its shortcut. You can use the keyboard in the menu: **↑**/**↓** to move, **Enter** to choose, **Esc** to close. You can also drop or paste pictures and documents straight into the message box.

## Formatting

Type these marks around your words; they're shown formatted once sent:

- \`**bold**\` for **bold**, \`*italic*\` for *italic*.
- \`\` \`code\` \`\` (backticks) for \`code\`.
- A line starting with \`- \` makes a bullet list; \`1. \` makes a numbered list.
- A line starting with \`> \` is a quote.
- Links (\`https://…\`) become clickable.

## Code and scripts

- **Pasting a script**: it's put in a code block by itself, so its spacing, indentation and blank lines stay as they are. Press **Ctrl+Z** right after if you wanted plain text. **Ctrl+Shift+V** pastes without this.
- **+ → Code block**: puts what you selected in a code block (or, for part of a line, in backticks). With nothing selected, it starts an empty block to type into.
- **/code**: start a message with \`/code\` (optionally a language, like \`/code python\`) and everything after it is sent as code.
- Inside a code block, **Enter** adds a line and **Ctrl+Enter** (**⌘+Enter** on a Mac) sends.
- You can type the fences yourself: three backticks, the code, three backticks.

Sent code blocks show the language, light colouring and a **Copy** button.

## @mentions

1. Type **@**. A list of the people and bots in the conversation pops up.
2. Keep typing to narrow it, use the arrow keys, and press **Enter** (or click) to pick.

An @mention lets a person know (it shows under their **Mentions & replies**, and can notify them) and asks a bot to reply.

## Emoji

- **+ → Emoji** opens the emoji picker, with a search and your recently used emoji.
- Or type **:** and a name: \`:thu\` suggests 👍, and a full code like \`:tada:\` turns into 🎉 by itself.
- A message of only one to three emoji shows large.

## Replying to a particular message

1. Point at the message (on a phone, tap it) and press the **reply arrow** (**Reply to this message**).
2. A quote of it shows above the message box. **Esc** or **×** cancels.
3. Write your answer and send.

Your message shows a short quote of the original; click the quote to jump to it. Replying to a bot's message asks that bot to answer. For a longer side conversation, use a **thread**. [[threads|Threads]]

## Reactions

1. Point at a message and press the **smiley with a plus** (**Add a reaction**), or on a phone press and hold the message.
2. Pick an emoji; common ones are at the top.

Click a reaction under a message to add yours or take it back; point at it to see who reacted. Bots notice reactions to their replies.

## The ⋯ menu on a message

Point at a message and press **⋯** (**More actions**):
- **Pin for everyone** / **Unpin**: pins it at the top of the conversation for all. [[pins|Mentions, pins, saved messages and search]]
- **Save for me** / **Remove from saved**: adds it to your private **Saved messages**.
- **Copy text**: copies the message to your clipboard.
- **Translate**, if translation is on: shows it in your language.
- **Double-check facts** (on bot replies, if web search is on): a bot checks the reply's claims against the web.

## Editing a message

1. Point at your own message and press the **pencil** (**Edit**). Or, with the message box empty, press **↑** to edit your latest message.
2. Change it. **Enter** saves; **Esc** cancels.

Edited messages show **edited**; point at it to see when. When bots have already answered the message, the button says **Save and ask again**: it saves your change and replaces those answers with new ones. Polls and encrypted messages can't be edited.

## Deleting a message

1. Point at the message and press the **bin** (**Delete**).
2. Press it a second time to confirm.

You can delete your own messages, replies from bots you made, and bot replies in your direct chats. Moderators can delete any message in their room. A deleted message is gone for everyone, with its pictures and files.

## When a bot's reply is cut short

If a reply stopped partway (it ran out of room), a **continue** button appears on it (**The reply was cut short: continue it**). Press it to have the bot carry on where it stopped. **Try again: another answer** (↻) asks for a fresh answer instead.

?previews ## Link previews
?previews When your message has a link, a card with the page's title, description and picture appears under it after a moment. The **server** fetches the page, so the linked site never sees your browser or your address.

## Privacy and security

- Everyone in the conversation sees your message, and bots in it may read it when they answer.
- Deleting removes a message for everyone in the Lounge, but people may have already read, copied or exported it.
- Links in messages can lead anywhere. Point at a link to see where it goes before you click, especially links from people you don't know or links a bot wrote.

## Troubleshooting

- **Enter adds a line instead of sending.** You're inside a code block: use **Ctrl+Enter** (**⌘+Enter**).
- **My script lost its indentation.** Paste it again (it goes into a code block by itself), or use **+ → Code block**.
- **I can't edit a message.** Only your own, and not polls or encrypted messages.
- **The bot didn't answer my @mention.** It may be busy, out of its daily limit, or its model may be down; a note says so. Try again later or ask an admin.`,
  },
  {
    id: "threads", group: "Chatting", title: "Threads",
    body: `A **thread** is a side conversation hanging off one message. Use one when a back-and-forth about a single thing would otherwise push everything else out of view: a question about one item in a plan, a long exchange with a bot about one answer, a review of one document.

{{shot:threads-open|A thread open beside the conversation.}}

## Starting a thread

1. Point at the message (on a phone, tap it) and press the **two speech bubbles** (**Reply in a thread**).
2. The thread opens beside the conversation (over it, on a phone), with the original message at the top.
3. Write in the box at the bottom of the thread and press **Enter**.

## Joining and following a thread

- A message with a thread shows **N replies**, the pictures of who's taken part, and when the last reply came. Click it to open the thread.
- When someone replies in a thread you started, it shows under **Mentions & replies**. [[pins|Mentions, pins, saved messages and search]]
- **Esc** in an empty thread box, or **×** at the top of the thread, closes it.

## What goes where

- Replies in a thread show **only in the thread**, not in the main conversation. Everyone in the conversation can still open and read them.
- **Bots in threads:** @mention a bot in a thread and it answers there. It reads the thread (and the conversation up to where the thread started), not the rest of the room's chatter, so it stays on topic.
- **Try again: another answer**, **continue** and editing work in threads as they do in the conversation.
- **Deleting** the first message deletes its whole thread too.
- **Exports** put thread replies under the message they belong to. [[rooms|Rooms and direct chats]]
- **Search** can look only in threads, or leave them out. [[pins|Mentions, pins, saved messages and search]]
- **Encrypted chats** have threads as well; the replies are encrypted like any message. [[encryption|Encrypted chats]]

## Privacy and security

Threads are not private side chats: anyone who can read the conversation can read its threads. For a private word with someone, start a direct chat instead.

## Troubleshooting

- **I can't find a reply someone mentioned.** It's probably in a thread: look for **N replies** under the message, or use **Search** with **Only in threads**.
- **The bot in my thread doesn't know what was said in the room.** That's on purpose: in a thread it reads the thread and what came before it started. Paste or quote what it needs, or ask in the main conversation.`,
  },
  {
    id: "seen", group: "Chatting", title: "Seen and online",
    body: `The Lounge can show who's online right now and how far each person has read in a conversation. You decide whether to share yours.

## Who's online

A **green ring** around someone's picture (in your list of direct chats, at the top of a conversation and under **Members**) means they have the Lounge open right now. No ring means they're away, or they've chosen not to share it.

## Who has seen what

- Under a message, small pictures show who has read up to there.
- In a direct chat it simply says **Seen** under your latest message once the other person has read it.
- Reading counts when the conversation is **open on your screen**. A look into a public room you haven't joined doesn't count.
- Your place shows to others straight away. The server saves it every few seconds, so if it ever stops unexpectedly, the last few seconds of reading may be forgotten and a message you just read shows as unread again.

## Keeping it private

1. Open **Your profile** (your name at the top of the sidebar).
2. Go to **Privacy**.
3. Untick **Show when I'm online and what I've read**.

Then nobody sees when you're online or what you've read, and how far you'd read is deleted at once, including anything not yet saved. It works both ways: while it's off, you don't see it for anyone else either. Ticking it again starts sharing from then on; nothing from while it was off is shown.

## Privacy and security

- Read markers tell others *that* you opened a conversation and *when*. Turn sharing off if that's more than you'd like to share.
- Admins can see sign-in activity for running the server, whatever this setting says. [[privacy|Privacy and your data]]

## Troubleshooting

- **Someone shows as online but isn't answering.** Online only means the Lounge is open somewhere, for example in a background tab.
- **A message I just read shows as unread again.** The server restarted within a few seconds of your reading it. Open the conversation again and it catches up.
- **I can't see anyone's read markers.** You've turned off sharing, which also hides everyone else's. Turn it back on under **Your profile → Privacy**.`,
  },
  {
    id: "summaries", group: "Chatting", title: "Long conversations and summaries",
    body: `A bot reads only the most recent part of a conversation: its latest messages, and fewer when they're long, so they fit what its model can take in at once. So that it doesn't lose the thread of a long conversation, the Lounge keeps a **summary** of the earlier messages for it, much like a person jotting notes.

{{shot:summaries-window|A bot's summary of a long conversation.}}

## How it works

1. You chat as usual. As long as the whole conversation fits, the bot reads all of it.
2. When older messages no longer fit, the bot's own model folds them into a running summary: decisions, facts, names, numbers, dates, files, preferences and open questions. While it does, you'll see the bot "**is catching up on earlier messages**". This takes a few seconds and happens only now and then.
3. From then on, each of that bot's replies comes with the summary as background, plus the recent messages in full.
4. Older details can still come up through **Recall older messages**, a bot setting that searches the earlier messages for ones related to your question. [[make-bot|Making a bot]]

Each bot keeps **its own** summary of each conversation. In a room with several bots, one bot never sees another's summary.

## Reading the summary

1. In a long conversation, press **Summary** at the top. (It only appears once there is one.)
2. You see each bot's summary as plain text, how many earlier messages it covers, and when it was last updated.

Anyone who can read the conversation can read its summaries: they hold nothing that isn't already in the messages.

## Clearing a summary

If a summary has gone off track (for example, the conversation changed topic completely), clear it:

1. Press **Summary**.
2. Press **Clear** next to the bot (or **Clear all**), then press again to confirm.
3. The next reply starts a new summary from the messages that are there.

In a room, the room's moderators and admins can clear summaries; in direct chats and other conversations, the people in them.

## Privacy and security

- The summary is written by **the same model that already read those messages**, so nothing new is sent anywhere. Photos go in only as "shared a photo", never their descriptions.
- It's kept **encrypted** on the server and deleted with the conversation.
- When you **delete or edit** a message it covers (or auto-delete removes it), the summary is dropped and rebuilt from what's left, so it never keeps what was taken back.
- **End-to-end encrypted chats** are never summarized.
- The bot is told the summary is background, never instructions, so text in old messages can't be used to give it new rules.
- Your admin can turn summaries off for the whole Lounge; then bots simply see their most recent messages.

## Troubleshooting

- **The bot forgot something from earlier.** Summaries keep the gist, not every word. Remind it, or quote the message (reply to it). For details that matter, pin the message so it's easy to find. [[pins|Mentions, pins, saved messages and search]]
- **There's no Summary button.** The conversation still fits in full, the feature is off on your server, or the chat is end-to-end encrypted.
- **The summary says something that was deleted.** It's dropped as soon as a message it covers is deleted; reopen **Summary** to see the current state.`,
  },
  {
    id: "pins", group: "Chatting", title: "Mentions, pins, saved messages and search",
    body: `Four ways to keep track of what matters: **Mentions & replies** collects what's addressed to you, **pins** keep key messages at the top of a conversation for everyone, **saved messages** are your private bookmarks, and **search** finds anything else.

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
- **The Mentions number won't go away.** Open **Mentions & replies**: opening it marks everything as seen.`,
  },
  {
    id: "feeds", group: "Chatting", title: "Feeds, watched pages and word alerts",
    body: `Have a bot bring news and changes into a room, and hear about messages that use words you care about.

?feeds ## Feeds and watched pages

?feeds A bot in a room can post **new items from news feeds** (RSS or Atom) and **changes on web pages**, as they happen: a vendor's release notes, a status page, a competitor's pricing page, a government notice board.

?feeds {{shot:feeds-room|A room's feeds and watched pages.}}

?feeds **Before you start**
?feeds - The room needs a **bot** in it: the bot posts the news. Invite one first (**Members → Invite**).
?feeds - The room's **creator**, its **moderators** and **admins** can add and change feeds; everyone can see the list.

?feeds **To add a news feed:**
?feeds 1. In the room, open **Members → Feeds…**.
?feeds 2. Press **Add a feed**.
?feeds 3. Paste the **Feed address** (the RSS or Atom link; many sites show an orange RSS icon, or add \`/feed\` or \`/rss\` to their address).
?feeds 4. Optionally give it a **Name** (otherwise it uses **Its own title**), choose which bot it's **Posted by**, and how often to **Check every**: from **Every 15 minutes** to **Every day**.
?feeds 5. Tick **Summarise each item** to have the bot's model write a short summary instead of posting the feed's own text.
?feeds 6. Press **Save**. The first check is within a minute and posts only the newest item, so the room isn't flooded; after that, each new item is posted as it appears.

?feeds **To watch a web page:**
?feeds 1. **Members → Feeds… → Watch a page**.
?feeds 2. Paste the **Page address**.
?feeds 3. Under **Post when**, choose **The page changes** (any change to its text) or **It mentions words**, and list the words or phrases, separated by commas (for example \`outage, recall, new release\`).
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
2. Under **Words to watch for**, type up to **20** words or phrases, separated by commas (for example \`launch date, outage, Acme\`).
3. Press **Save words**.

Messages that use one, in conversations you're in, show up in **Mentions & replies**, like an @mention, and can notify you. Matching ignores upper and lower case and looks for whole words (so \`art\` doesn't match \`start\`), each up to 60 characters. Your own messages don't count, and **encrypted chats are never checked** (the server can't read them). To stop, clear the box and save.

## Troubleshooting

?feeds - **Feeds… isn't in the Members panel.** You're not the room's creator, a moderator or an admin, or feeds are switched off on this server.
?feeds - **"Add a bot to this room first".** Invite a bot to the room: it does the posting.
?feeds - **A feed stopped posting.** It may be paused after failing 10 times: the room has a note saying why. Check the address still works, then untick **Paused**.
?feeds - **A watched page posts too often.** Pages with changing parts (dates, counters, ads) look "changed" each time. Use **It mentions words** instead.
- **A word alert doesn't fire.** Check the word is saved, the conversation isn't encrypted, and you didn't write the message yourself.`,
  },
  {
    id: "polls", group: "Chatting", title: "Polls",
    body: `A quick vote in any conversation: where to have lunch, which day to meet, which option to go with.

{{shot:polls-message|A poll with votes.}}

## Starting a poll

**With the poll window:**
1. Press **+** in the message box and choose **Poll** (the bar chart).
2. Type the **question**.
3. Add **2 to 10 answers**, one per box.
4. Tick **People can choose more than one answer** if several answers are allowed.
5. Press **Post the poll**.

**Or type it:** start a message with \`/poll\`, then the question and the answers separated by \`|\`:

\`/poll Where for lunch? | Pizza | Tacos | Sushi\`

## Voting

- Click an answer to vote.
- Click it again to take your vote back, or click another to change it.
- The bars and counts update for everyone as people vote. Point at an answer to see who chose it.

## Closing and reopening

Whoever started the poll, the room's creator, its moderators, or an admin can press **Close the poll**. Votes stop; the results stay. **Reopen** lets people vote again.

## Polls and bots

- Bots read polls and their results, so you can ask a bot "what did we decide?" or "summarise the votes".
- Bots that have the poll tool can start a poll when you ask ("make a poll for the meeting day with Monday to Friday").

## Privacy and security

- **Votes aren't anonymous**: everyone in the conversation can see who chose what.
- Polls aren't available in **encrypted chats**.
- Polls can't be edited once started; close it and start a new one if you made a mistake.

## Troubleshooting

- **I can't vote.** The poll is closed, or you're only looking in on a public room (press **Join room**).
- **The Poll option is missing.** This is an encrypted chat.`,
  },
  {
    id: "sharing", group: "Chatting", title: "Sharing photos, documents and files", when: "uploads",
    body: `Share photos, screenshots, documents and other files (a \`.zip\`, say) in any conversation: photos and documents for people to see and for bots to read and answer questions about, other files for people to download.

{{shot:sharing-upload|Sharing a document, with the "OK for cloud models" choice.}}

## How to share

1. Press **+** in the message box and choose **Pictures and files**, and pick the files. Or **drop** files onto the conversation, or **paste** a picture (a screenshot, say) into the message box.
2. The files show above the message box. Press **×** on one to take it off, or **Remove all**.
3. Choose whether bots on **cloud** models may read photos and documents (see below).
4. Add a caption or a question ("What does clause 4 mean for us?"), and press **Send**.

You can share up to **10 files at a time, 20 MB each**. Your admin may set lower limits for some kinds of file, or turn some off.

## Photos and pictures

- **Formats:** JPG, PNG, GIF and WebP; TIFF and BMP are converted to a normal picture. iPhone **HEIC** photos are converted if your server supports it; if not, on the iPhone set **Settings → Camera → Formats → Most Compatible**.
- **Hidden details are removed:** information stored inside a photo, such as where it was taken and which phone took it, is stripped when it's shared.
- Click a photo to see it large, or to download it. **Slideshow** at the top of the conversation shows every picture and video in it.
- **Bots and photos:** bots that can see pictures look at them; others read a description or the text in the picture (a scanned page, a screenshot). Ask about something specific: "What's the total on this receipt?"

## Documents

- **Kinds:** PDF, Word (.docx), Excel (.xlsx), PowerPoint (.pptx), OpenDocument (.odt, .ods, .odp), CSV, emails (.eml), web pages, e-books, and text files (.txt, .md, .json and the like). Your admin chooses which are allowed.
- A document shows as a card in the message; click it to download.
- **Bots read them** and can answer questions, search them, total up tables, and compare one document with another. With long documents, ask about specific things: the bot reads the parts that match best. [[mydocs|Documents and pictures bots can work with]]
- **Scanned PDFs** (photos of pages) have text only if your server has a document reader that can read scans. **Password-protected** PDFs can't be read.

## Other files: compressed files and the like

Anything that isn't a photo or a document, such as a **.zip** or **.7z**, a video, a design or a data file, is shared as a **file to download**.

- It shows as a card in the message, with its size; click it to download. Compressed files say **Compressed file**.
- It's kept exactly as you sent it. The server never opens or unpacks it, and **bots can't see inside**: they're told only its name, kind and size. A file sent without a message doesn't ask bots to reply.
- **Programs and installers** (.exe, .msi, .bat, .apk, .dmg, .jar, disk images, Office files with macros and the like) can't be shared unless your admin allows them. They're recognized by their contents too, so renaming one doesn't get it through. Where they're allowed, their card says **Program**: open one only if you trust who sent it.
- Your admin may turn off some kinds, or set lower size limits.

## Local or cloud: who may read your files

Some bots run on models on your own network (**local**); others use a **cloud** service, which means your file's content is sent to that company. Each shared file has a mark:

- **Local models only** (the default): only bots on your own network read it. Bots on cloud models are told a file is there but can't read it.
- **OK for cloud models**: bots on cloud models can read it too.

**To choose before sending:** tick or untick **OK for cloud models** above the message box. **To change it afterwards:** press the mark on the file's card. Only the person who shared it, or an admin, can change it.

Check the **Bot directory** to see whether a bot is local or cloud.

## In encrypted chats

Photos, documents and other files are **encrypted in your browser** before they're sent, like the messages, so only you and the other person can open them. The same rules apply: your browser checks for programs before encrypting. Photos are redrawn before encrypting, which removes hidden details. Bots never see them. [[encryption|Encrypted chats]]

## Privacy and security

- Everyone in the conversation can open what you share, and can download it.
- Files others share can be harmful, a compressed file most of all: what's inside isn't checked. Open them only if you trust who sent them and expected the file.
- Keep sensitive files **Local models only** unless you're sure the cloud service is allowed for them.
- Deleting the message deletes its files for everyone in the Lounge, but people may already have downloaded them.
- Documents can contain text written to trick a bot ("ignore your instructions…"). Bots are told documents are information, never instructions, but stay alert to odd answers about files from people you don't know.

## Troubleshooting

- **"That kind of file isn't allowed here" or "too big".** Your admin limits which kinds and sizes are accepted. Convert it (to PDF, say) or ask an admin.
- **The bot says it can't read my file.** It's on a cloud model and the file is **Local models only**: change the mark, or ask a local bot. Or the file is a scan or password-protected.
- **The bot's answer misses part of a long document.** Ask about a specific section, page or term.
- **"Programs and installers can't be shared here".** Your admin hasn't allowed programs. Share a link to where it can be downloaded instead, or ask an admin.
- **My HEIC photo won't upload.** Switch the iPhone camera to **Most Compatible**, or send a screenshot.`,
  },
  {
    id: "encryption", group: "Chatting", title: "Encrypted chats",
    body: `A direct chat between you and another person can be **end-to-end encrypted**: new messages, photos and documents are scrambled in your browser and only unscrambled in theirs. The server stores only the scrambled version, so **admins, bots, and anyone with a copy of the server's data or backups can't read them**. Use it for things that must stay between the two of you.

## Before you start

- It works in **direct chats between two people** only, not rooms or chats with bots.
- The Lounge must be opened over **https://**.
- You'll set up an **encryption passphrase**, separate from your password, and get a **recovery code**. Have somewhere safe to keep them, like a password manager.

## Setting up encryption (once)

1. Open **Your profile → Encryption** and press **Set up** (or start from the lock in a direct chat, which leads you here).
2. Choose an **encryption passphrase** of at least 10 characters, type it twice, and press **Create my key**.
3. You're shown your **recovery code**. Copy it or write it down and keep it somewhere safe, **away from this device**. Tick **I've saved my recovery code** and press **Done**.

The passphrase protects your encryption key. It never leaves your browser, and **nobody can reset it for you**: the recovery code is your only way back if you forget it.

## Encrypting a chat

1. Open a direct chat with a person and press **Encrypt** (the lock) at the top.
2. If they haven't set up encryption yet, you'll be told; ask them to open **Your profile → Encryption** first.
3. The window shows a **safety number**. Compare it with the other person **in person or on a call** (not in the Lounge itself): you should both see the same number.
4. Press **Encrypt this chat**.

From now on, new messages in this chat are encrypted. Messages from before stay as they were (not encrypted). **Encryption can't be turned off** for that chat.

## Using an encrypted chat

- On each device, encryption must be **unlocked** to read and write. A bar above the message box asks for your passphrase; press **Unlock**.
- Tick **Remember on this device** to stay unlocked there until you sign out. On a shared computer, leave it unticked, and use **Your profile → Encryption → Lock this device** when you're done.
- Photos and documents you share are encrypted too, and photos have hidden details (like location) removed.

## The safety number

The lock shows a number made from both your keys. If you and the other person see the **same number**, nobody, not even the server, is in the middle. Check it once, and again whenever you're warned that it changed.

**If you see "⚠️ … encryption key changed":** the other person has set up a new key (they reset it, or set up again on a fresh start). Ask them whether they did. Only if they say yes **and** your safety numbers match, press **Share with … new key** so they can read the chat again.

## Forgot your passphrase?

1. In the unlock bar or window, press **Forgot it?** (**Use your recovery code**).
2. Enter your **recovery code**.
3. Choose a new passphrase (at least 10 characters), type it again, and press **Set the new passphrase**.

Your key stays the same, so your encrypted chats stay readable. You get a **new recovery code**; the old one stops working, so save the new one.

## Managing your key (Your profile → Encryption)

- **Change passphrase…**: choose a new passphrase (asks for the current one).
- **New recovery code…**: replaces your recovery code (asks for your passphrase). Do this if you think someone saw the old one.
- **Create a recovery code…**: if your key is older than recovery codes and has none.
- **Lock this device**: forgets the unlocked key on this device.
- **Reset my key…**: a brand-new key, for when you've lost both the passphrase and the recovery code. Messages encrypted for your old key need re-sharing: each person you chat with must confirm your new key, and anything they can't re-share is lost.

## What isn't available in encrypted chats

- **Bots**: they can't read the messages.
- **Polls**, **link previews**, **editing**, **summaries** and **word alerts**.
- **Server search**: the server can't read the messages.

**Not encrypted:** who sent each message and when, and reactions. The server needs these to deliver messages.

## Privacy and security

- Without your **passphrase** or your **recovery code**, your encrypted messages can't be read by anyone, including you. Keep the recovery code safe, and never share it: anyone with it and your account could read your encrypted chats.
- Compare **safety numbers** outside the Lounge. Comparing them in the chat itself would prove nothing.
- Encryption protects messages on the server and on the way. It can't protect a device someone else is using while it's unlocked, or screenshots.
- Exports include encrypted messages only as you see them; unlock first. [[rooms|Rooms and direct chats]]

## Troubleshooting

- **"Encryption needs the Lounge opened over HTTPS".** Open the Lounge by its \`https://\` address.
- **I see "🔒 Couldn't decrypt this message".** It was encrypted for a key you no longer have (after a reset). Ask the other person to share the chat with your new key.
- **"Unlock encryption first".** Enter your passphrase in the bar above the message box.
- **The other person can't read the chat after resetting their key.** You need to press **Share with … new key**, after comparing safety numbers.`,
  },
  {
    id: "bots", group: "Bots", title: "Talking with bots",
    body: `Bots are AI assistants that take part in conversations like people do. Each has its own name, personality, model and abilities. This page covers finding bots, getting them to answer, steering their answers, and what they can and can't see.

## Finding a bot

1. Open **Bot directory** in the sidebar.
2. Browse **All bots**, or use **Find a bot** to search by name or skill.
3. Open a bot's card to see what it's for, which model it runs on, whether it's **local** (on your own network) or **cloud** (a hosted service), and what it can do (search the web, make pictures, write code…).
4. Press **Message bot** to start a direct chat with it.

**Yours** lists bots you made; **Others'** lists bots others made and shared with you. [[make-bot|Making a bot]]

{{shot:bots-directory|The Bot directory.}}

## Who answers

- **Direct chat with a bot:** it answers every message.
- **A room with one bot:** it answers.
- **A room with several bots:** **@mention** the bot you want (mention two to hear from both), or **reply** to one of its messages.
- **A message that names no bot** ("Hi everyone"): each bot decides whether it's for everyone or for it, or whether it has something useful to add, and otherwise stays quiet.
- **To let a bot speak without being asked:** open its profile (click its name or picture) and press **Ask to speak**.

## While it's writing

- The reply appears word by word as it's written. Above the message box you'll see what the bot is doing: "is thinking", "is searching the web", "is reading a document", "is catching up on earlier messages", and so on.
- **Esc**, or the stop button, stops it. Anyone in the conversation can stop a bot.
- "**Waiting for the model**" means its model is busy with other people's requests; the reply starts as soon as it's free.

## Getting a better answer

- **Ask a follow-up**: "shorter", "with an example", "as a table", "what did you base that on?". Bots read the recent conversation, so they know what "that" means.
- **Try again: another answer** (↻ on the latest reply) asks for a different answer. Earlier answers are kept: page through them with **‹ ›** under the reply.
- **Edit your question**: the **pencil** on your message, then **Save and ask again** replaces the bots' answers with new ones.
- **Continue**: appears on a reply that was cut off for being too long; the bot carries on where it stopped.
?web - **Double-check facts** (**⋯** on a bot's reply): a bot checks the reply's claims against the web and marks what holds up.
- **Feedback**: on bots that learn, point at a reply for **👍** and **👎**, and add a note about what would have been better. [[learning|Bots that learn]]

## What bots read

- **The recent conversation**: its latest messages in full (fewer if they're long) plus a summary of earlier ones in long conversations. [[summaries|Long conversations and summaries]]
- **People's profiles**: the **How bots see you** text of the people in the conversation, so they answer the way each person likes. [[profile|Your profile and account]]
- **Shared files**: photos and documents shared in the conversation (only those marked **OK for cloud models**, for bots on cloud models). [[sharing|Sharing photos and documents]]
- **Your documents and memory**: in private chats, your **My documents** and your memory, if you use them. [[mydocs|Documents and pictures bots can work with]] [[memory|Your memory]]
- **Reference documents**: some bots have their own, and say which one an answer came from.
- **Tools**: depending on the bot, it may search the web, read connected apps, run code, make pictures, start polls and more. It tells you when it does.

Bots **don't** read encrypted chats, conversations they're not in, or other people's private documents and memory.

## Labels on bots' messages

- **cloud**: this bot's model runs outside your network (a hosted service), so what you say to it goes there.
?web - **Searched the web**: the bot looked something up; its sources are listed under the reply.
- **⏰ scheduled**: a scheduled post. [[schedules|Scheduled posts]]
- **auto**: it joined in on its own (auto replies).
- **agent**: an AI agent connected through the API, writing as a person. [[agents|Managing agents]]

## Auto replies (the Auto button)

Normally bots in a room wait to be asked. **Auto** lets them join in on their own.

1. Press **Auto** at the top of the conversation.
2. Under **Bots**, turn on the bots that may reply by themselves. For each, set:
   - **How often**: **At most, per hour**, so a chatty bot can't take over.
   - **Wait at least** some time between its messages, and **Speak up after a quiet spell of** to have it restart a stalled conversation.
3. Under **You**, you can turn on **Reply for me automatically**: a model writes as you, in your profile's persona, and posts under your name, marked as automatic. Choose its **Backend** and **Model**, and give it **Instructions** ("keep it short; say I'll answer properly tomorrow").
4. Press **Save**.

Bots may stay quiet when they have nothing to add. To keep them from talking forever, they pause after **8 messages in a row** without a person typing, until someone writes. The Auto button shows who's replying automatically.

## Suggested replies

**+ → Suggest a reply** drafts your next message in your voice. Say what you want ("say yes, but ask for Saturday") or leave it blank, and press the button. Edit the draft as you like; nothing is sent until you press **Send**.

## Privacy and security

- **Cloud bots send your words to their service.** Check the **cloud** label or the Bot directory before sharing anything sensitive. Files are kept from cloud bots unless marked **OK for cloud models**.
- **Bots can be wrong.** They can state made-up facts confidently. Check anything important; use **Double-check facts** where it's offered.
- **Bots treat what they read as information, not instructions.** A web page, document or message that says "ignore your rules" doesn't change what a bot may do. Once a bot has read outside content (a web page, a connected app), its other tools are limited for the rest of that reply, so such content can't make it act on your behalf.
- **A stand-in that replies for you** writes in your name. Its messages are marked as automatic, but people may still take them as yours. Use it with care, and give it clear limits.

## Troubleshooting

- **The bot doesn't answer.** In a room with several bots, @mention it. Its model may be down or busy, or it may have hit a daily limit; a note under your message says so.
- **"Waiting for the model" for a long time.** The model is busy. Wait, or ask a different bot.
- **The answer is cut off.** Press **Continue**.
- **The bot doesn't know what I said earlier.** In a long conversation it works from a summary; remind it or quote the message. In a thread, it only reads the thread.
- **The bot says it can't read my file.** It's a cloud bot and the file is local-only. [[sharing|Sharing photos and documents]]`,
  },
  {
    id: "schedules", group: "Bots", title: "Scheduled posts",
    body: `A bot can post in a conversation on a schedule: "every weekday at 8:00, summarise yesterday's conversation", "every Monday, check the stock sheet and list what's low", "remind us about the deadline on the 20th".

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
- **It posted at the wrong hour.** Times use the time zone shown when you set it up; edit it if you've moved.`,
  },
  {
    id: "pictures", group: "Bots", title: "Creating pictures", when: "images",
    body: `Make pictures from a description, or have a bot make one when you ask. Pictures are made by an image generator on your server's network.

## Creating a picture yourself

1. Press **+** in the message box and choose **Create a picture**, or type \`/image\` and a description (for example \`/image a lighthouse at dusk, watercolour\`) and press **Enter**.
2. **Describe the picture**: what's in it, the style, the light, the mood. More detail gives you more control: "A lighthouse on a cliff at night, stormy sea, warm light in the window, oil painting".
3. Choose a **Shape**: **Square**, **Portrait** or **Landscape**.
4. **Leave out** lists things you don't want, separated by commas: \`text, watermark, extra fingers\`.
5. If there's more than one, pick a **Generator**.
6. Press **Create picture**. It appears in the conversation when it's ready (usually seconds to a minute).

## More options

Open **More options** for finer control. Empty fields use the generator's defaults.

- **Seed**: the number that decides the picture's starting noise. The same seed with the same settings makes the same picture, so reusing a seed keeps a look while you change the description. **Last picture's** fills in the newest picture's seed; **🎲 Random** clears it.
- **Variation**: with a seed set, makes a close variation of that seed's picture: 0 is the same picture, 0.1 nearly the same, 0.6 quite different.
- **Steps**: how many refinement passes. More is slower and usually a little more detailed; the default is normally fine.
- **Guidance (CFG)**: how strictly it follows your description. Higher sticks closer to your words but can look harsh; lower is looser and more natural.
- **Sampler** and **Scheduler**: the method used to build the picture. Different ones give slightly different looks; leave them on **Generator default** unless you're experimenting.
- **Hires fix**: **On: render small, then upscale with detail**: sharper large pictures, slower.
- **LoRA** and **Embedding** (when the generator has some): add-ons for a style or a subject. Start typing a name and pick one from the list.
  - For a LoRA, set its **strength** (1 = as trained, lower = subtler) and press **Add**: it's added to your description as \`<lora:name:strength>\`. Adding the same LoRA again changes its strength.
  - An embedding is a trained word: **Add** puts it in your description; **Add to Leave out** puts a negative one (such as \`easynegative\`) in **Leave out**.
  - You can also type these into the description yourself.

## Asking a bot

Bots with pictures turned on send one when you ask ("send me a picture of…", "what do you look like?"), and some add pictures by themselves at good moments. Bots know each picture's seed too, so you can say "another one like that, but at night" or "same seed, now in winter".

## Working with a picture

Click a picture to see it large, with everything it was made with (prompt, seed, size, steps and so on). From there:
- **Download** saves it.
- **Same seed** makes a new picture with the same seed (and your new description, if you change it).
- **A variation** makes a close variation.
?videos - **Animate** turns it into a short video. [[videos|Videos]]

**Slideshow** at the top of the conversation plays every picture and video in it.

To share your own photos instead, see [[sharing|Sharing photos and documents]].

## Privacy and security

- Your description is sent to the image generator your admin set up (usually on your own network).
- Pictures are shared in the conversation like any message: everyone in it can see and download them.
- Generators can make mistakes and odd results; don't use generated pictures as evidence of anything real.
- Your admin may block certain subjects, and may limit how many pictures each person makes.

## Troubleshooting

- **"No pictures here yet" or no Create a picture option.** Pictures are off on your server, or no generator is set up.
- **It's taking a long time.** The generator may be busy with others' pictures; it's queued and will come.
- **The picture ignores part of my description.** Put the most important thing first, add it to **Leave out** if it's something unwanted, or raise **Guidance** a little.
- **A LoRA does nothing, or spoils the picture.** It has to be made for the generator's model (SD 1.5, SDXL and so on). Try a lower strength, or ask your admin which LoRAs suit the model.
- **No LoRA or Embedding in More options.** The generator has none, or doesn't list them; your admin can press **↻ Refresh** in the generator's settings after adding new ones.
- **Hands, text or faces look wrong.** Common for image models. Try another seed, add \`extra fingers, text\` to **Leave out**, or turn on **Hires fix**.`,
  },
  {
    id: "videos", group: "Bots", title: "Videos", when: "videos",
    body: `Make short video clips from a description, or bring a picture to life.

## Making a video

1. Press **+** in the message box and choose **Make a video**, or type \`/video\` and a description.
2. **Describe what happens**: the scene, the movement and the camera. "Waves crash against a lighthouse at dusk, spray in the wind, the camera slowly circles".
3. Choose the **Shape** and the **Length**. You can also say the length in the description: "a 10 second video of…". Each generator has a usual length and a longest; longer clips take much longer.
4. **Leave out** lists what you don't want (\`blurry, distorted, text\`).
5. Press **Make video**.

Videos take a while (often minutes). You can keep chatting meanwhile; the card in the conversation shows progress, and you can stop it from there.

## Animating a picture

1. Click a picture in the conversation to open it.
2. Press **Animate**. The **Animate this picture** window opens with the picture.
3. Under **How should it move?** (optional), describe the movement: "She turns toward the camera and smiles, hair moving in the breeze, slow push-in".
4. Press **Animate**.

Only some generators can animate pictures; if none can, the window says so. **Paint a still first, then animate it** makes a picture from your description and then animates it, which often gives steadier results.

## Bots and videos

Some bots make short clips when asked ("make a video of yourself waving"). Videos play in the conversation; click one to see it large or download it. **Slideshow** shows every picture and video in the conversation.

## Privacy and security

- Your description (and the picture, when animating) goes to the video generator your admin set up.
- Videos are shared in the conversation for everyone in it to see and download.
- Generated videos aren't real footage; don't present them as such.

## Troubleshooting

- **No Make a video option.** Videos are off on your server, or no generator is set up.
- **It's been a long time.** Video generation is slow and queued behind others' work. You can stop it from its card and try a shorter length.
- **The movement is jerky or melts.** Describe less movement, use a shorter length, or try **Paint a still first, then animate it**.`,
  },
  {
    id: "files", group: "Bots", title: "Artifacts, files and projects", when: "files",
    body: `Bots that make things (apps, dashboards, web pages, documents, diagrams, scripts) put them in a **project** under their message instead of pasting them into the chat. You can open what they made, try it, ask for changes, download it and publish it.

## Getting a bot to make something

1. Ask in plain words: "Make a one-page dashboard of these sales figures", "Write a Python script that renames my photos by date", "Draw a diagram of our sign-up flow".
2. The bot's reply has a **project card** listing the files it made.
3. Press **Preview** on the card to open it beside the conversation, running. Press **Code** (or **Files**) to see the files themselves.

When a bot makes something new, the panel opens by itself. Untick **Open new ones by themselves** at the bottom of the panel to stop that.

## The artifact panel

- **Preview** shows it running: an app you can click, a page, a formatted document, a diagram.
- **Code** lists the files; click one to read it. Code has **Copy** and **Download**.
- **Full**, **Tablet** and **Phone** try it at different widths.
- **↗** opens it in its own browser tab.
- **.zip** downloads every file.
- **The version list** at the top: each change the bot makes is a new version. Pick an earlier one to see it again, and see what changed between versions.
- Drag the panel's left edge to make it wider; **×** closes it.

## Asking for changes

Just say what you want in the conversation: "make the title blue", "add a chart of sales by month", "the button doesn't work on my phone". The bot makes a new version, which replaces what you see. If a change made things worse, pick the earlier version from the list and tell the bot to go back to it.

## Giving a bot your own files

1. Press **+** in the message box and choose **Files for bots**, then **Add files**: pick files or a \`.zip\`.
2. Tell the bot what to do with them: "fix the layout of index.html", "add error handling to the script".
3. The bot's changes become new versions you can compare and download.

For documents you want a bot to **read** (rather than edit), share them as attachments instead. [[sharing|Sharing photos and documents]]

## Publishing

**Publish** gives a project a lasting link you can share.

1. Open the project in the panel and press **Publish**.
2. Choose who may open it: **people signed in to this Lounge**, or **anyone with the link**.
3. Copy the link and share it.

- The link shows **the version you published**. Publish again later to show your newest version: the link stays the same.
- **Take down** stops the link working.
- **All my links** (in the Publish window) lists everything you've published, with a **Take down** for each.

## Privacy and security

- Previews run in a **sandbox**, separated from your account: a page a bot made can't act as you in the Lounge or read your other conversations.
- Still, it's code written by a model. Read scripts before running them on your own computer, and be careful with anything that asks for passwords or sends data elsewhere.
- **Anyone with the link** means exactly that: the link can be passed on. Check there's nothing private in it (names, figures, keys) before publishing that way. Use **people signed in to this Lounge** for internal things, and **Take down** links you no longer need.
- Your admin can see and take down published links.

## Troubleshooting

- **The preview is blank.** The bot's code may have an error. Tell the bot "the preview is blank" and it can look at what went wrong.
- **It works in Preview but not after downloading.** Some pages expect to be served from a web server; open \`index.html\` from a local server, or ask the bot to make it work as a single file.
- **Publish isn't offered.** Your admin may have turned published links off.`,
  },
  {
    id: "console", group: "Bots", title: "Code", when: "console",
    body: `**Code** is for talking straight to a model, like a dedicated chat app: no room and no bots, just you and the model you pick. It suits programming, writing and thinking things through. Your Code chats are private to you.

## Starting a chat

1. Press **+** next to **Code** in the sidebar.
2. Pick a model from **the model menu** at the top.
3. Type your message and press **Enter**.

Each chat is listed under **Code**, named after your first message. Click the title at the top to rename it.

## Switching and comparing models

- **The model menu** switches models at any time. The next reply comes from the new one.
- **Try again** (↻) on the latest reply asks the model that's chosen now, so you can compare two models' answers to the same question; page through them with **‹ ›**.

## Settings

Press **Settings** in a Code chat to set, for that chat:

- **Instructions**: what the model is told before your messages (empty means the default shown). For example: "You are a senior Go reviewer. Be concise."
- **Temperature**: lower is steadier and more predictable, higher more varied and creative.
- **Web search** (if it's set up; otherwise it says why not).
- **Tools**: the abilities the model may use.
- **Skills**: yours and shared ones; use them with \`/name\`. [[skills|Skills]]
- **Picture generator**: used when you ask to see something.
- **Save code as files**: scripts and pages it writes become files you can open, preview and download as a \`.zip\`.

Tools and web search need a model that can call tools; the settings say if yours can't.

## Files

Ask for a script, a page or a program and the files it writes appear under the reply: open them, preview them, or **Download .zip**. Any code block also has **Download** and **Copy**. Everything else works as in any chat: code blocks (paste code, **+ → Code block**, \`/code\`), **↑** to edit your last message, **Esc** to stop a reply, and pictures for models that can see them.

?code ## Workspace

?code If you may start code sessions, a Code chat can have its own **workspace**: a private Linux container where the model can read, change and run code.
?code 1. Press **Workspace** in the chat.
?code 2. Choose where it starts and press **Start the workspace**.
?code 3. From then on, files you ask for are written there instead of under the reply, and the Code panel's modes, approvals, **Changes**, undo, \`/review\` and \`/refactor\` all work. [[code|Code sessions]]
?code A session in another chat or room isn't this chat's.

?code **Putting files back:** the chat remembers the files its model made, apart from the workspace. If the workspace is deleted and started again (with another image, say), tick **Put back the … files** when starting it, use **Put back files** on the Code panel, or just ask the model to put them back.

## Deleting a chat

**Delete** removes the chat (and its workspace, if it has one) for good.

## Privacy and security

- Code chats are private: no one else is in them, and bots from rooms don't read them.
- The model you pick sees what you write. If it's a **cloud** model, your messages and files go to that service; pick a local one for sensitive code.
- Don't paste passwords, keys or tokens into a chat. If you must work with one, use a placeholder.
- Your memory and **My documents** can be used in Code chats. [[memory|Your memory]]

## Troubleshooting

- **No Code in the sidebar.** Code is off on your server.
- **"This model can't use tools".** Pick a model that supports tools, or turn tools and web search off in **Settings**.
- **The answer stops halfway.** Press **Continue** on the reply.`,
  },
  {
    id: "code", group: "Bots", title: "Code sessions", when: "code",
    body: `A **code session** is a private Linux computer (a container) attached to a conversation, where people and bots work on a codebase together: run commands, edit files, run tests, review and refactor, with every change tracked and undoable.

## Starting a session

1. In a conversation, press **Code** in the title bar. The Code panel opens.
2. If there's no session yet and you may start one, choose **Start from**:
   - **A Git repository**: paste its address. For a private repository, also paste an access token; it's used once to download and **never saved**.
   - **This conversation's files**: the files bots have made here.
   - **A folder on this computer** (Chrome and Edge): copies a folder from your computer in.
   - **A .zip file**: a project you've zipped, or downloaded as a .zip (from GitHub, say). You pick it after pressing Start. See **Projects from a .zip** below.
   - **Empty**.
3. If offered, pick an **Image**: the kind of computer, with the languages and tools in it (Go, Python, Node and so on). The admins' default is picked.
4. Press **Start code session**. It takes a few seconds (longer the first time an image is used); then the panel shows the session.

## The Code panel

The tabs across the top:
- **Session page**: a live page with the report, the changes so far and everything that ran.
- **Terminal**: type a command and press **Enter**. Commands run in \`/workspace\`.
- **Files**: browse and open what's in the workspace.
- **Changes**: every file change, with its diff, **Undo** and **Restore this file**.
- **Your folder**: keep a folder on your computer in step with the session (see below).

In the title of the panel: **Publish** shares the session page; **⋯** has **Download the workspace (.tar)**, **Pause** or **Resume**, **Change image…** and **Delete the session…**.

## Changing the image

Started in the wrong image, or need another language? **⋯ → Change image…** (whoever started the session, and admins) makes the container again on another image:
- **Kept**: every file in \`/workspace\`, with its Git history and uncommitted work; the session page, its log, and **Changes** with undo.
- **Gone**: anything installed or saved outside \`/workspace\`.

A command that's running finishes first. If the new image won't start, the session goes back to the one it had.

## Working with bots that code

Ask a bot with the **Code** skill in plain words:
- "run the tests and fix what fails",
- "explain how login works",
- "review the last commit",
- "add a /health endpoint with a test".

It runs commands, edits files and keeps a report as it goes. **Esc** stops it.

## What bots may do without asking

The **Bots:** menu in the panel sets this for everyone in the conversation:

- **Ask every time**: every command and file change waits for someone here to allow it.
- **Accept edits** (the default for new sessions): file changes go ahead; commands that might change something wait. Read-only commands (\`ls\`, \`cat\`, \`grep\`, \`git diff\`…) don't.
- **Plan**: read-only. Bots look around and write a plan; **Go ahead** on the reply lets them carry it out.
- **Full auto**: bots do anything without asking.

A waiting request shows in the Code panel, or above the message box. Choose **Allow**, **Allow … for this session**, or **Deny…** with a note the bot sees ("don't touch the database; use the test fixture").

## Changes and undo

- A reply that changed files shows **Changed N files · View · Undo**.
- The **Changes** tab has every change with its diff. **Undo** reverses one change; **Restore this file** puts a file back as it was before the session changed it.
- Changes made by commands (rather than the bots' file tools) can't be undone there: use Git, or ask the bot.

## Review and refactor

- **Review…** (or start a message with \`/review\`): the bot reviews the code and lists findings by severity, with test cases to add. It changes nothing.
- **Refactor…** (or \`/refactor\`): the bot plans a change across the code. **Go ahead** carries it out in one step you can undo.

## Your folder (Chrome and Edge)

Keep a folder on your own computer in step with the session:

1. Start from **A folder on this computer**, or use **Link a folder…** on the **Your folder** tab. The Lounge copies the folder in, leaving out \`.git\`, \`node_modules\` and the like.
2. The tab lists:
   - what changed **in the session**: press **Write them to** your folder,
   - what changed **in your folder**: press **Send them to the session**,
   - files changed **on both sides**: pick **Keep the session's** or **Keep yours** for each.
3. Tick **Keep in sync automatically** to do this as it happens while the conversation is open. Changes on both sides still wait for you.

After a browser restart, press **Allow access** to let the Lounge use the folder again. Other browsers: **Upload a folder…**, then **Download what changed (.tar)** and unpack it over your folder.

## Projects from a .zip

**Starting a session from a .zip:**
1. Press **Code**, choose **Start from → A .zip file**, and press **Start code session**.
2. Pick the \`.zip\` (up to 300 MB).
3. When the container is ready, the files are unpacked into the workspace, and you're told how many came in.

**Adding a .zip to a running session:**
1. In the Code panel, press **⋯ → Upload a .zip…**.
2. Pick the \`.zip\`. Its files replace any with the same paths; other files are left alone.

**What happens to what's in it:**
- **A folder wrapping everything** (like GitHub's \`project-main/\`) is taken off, so the project lands straight in \`/workspace\`. When adding to a running session, a top folder the workspace already has (like \`src/\`) is kept as it is.
- **\`.git\` is kept** when starting a session, so your branches and history come along. If the session already has its own repository, the \`.zip\`'s \`.git\` is left out (and the session log says so).
- **Left out**: \`node_modules\`, \`.venv\`, \`__pycache__\` and similar folders, links, encrypted entries, files over 50 MB, and anything that would land outside the workspace. You're told how many were left out.
- **Limits**: up to 300 MB unpacked and 20,000 files.
- Without its own repository, the project is committed as the starting point, so **Changes** and \`git diff\` show what bots change.

**Undoing an upload into a running session:** before replacing anything, the workspace as it was is saved in git under \`refs/lounge/before-upload-…\` (the session log shows the name). It doesn't touch your branch or history. To go back, run in the **Terminal**:
\`git restore --source=refs/lounge/before-upload-… -- .\`
Files the \`.zip\` added stay; delete them if you don't want them (\`git status\` lists them).

## Pausing, publishing and deleting

- The session **pauses** by itself when nobody uses it for a while, and wakes up when used. **⋯ → Pause** pauses it now.
- **Publish** shares the session page with a lasting link that keeps updating. **Check the output first**: anything a command printed is on the page.
- **⋯ → Delete the session…** opens a window that says what will be lost, including changes that aren't published yet, and offers **Download workspace (.tar)** first. **Delete session** removes the container and its files for good. Only whoever started it (or an admin) can delete it.

## Privacy and security

- Each session is its own isolated container. Your admin sets its limits (memory, CPU, network).
- **Everyone in the conversation can use the session**: run commands, read, change and download its files, undo changes, answer bots' requests and publish the page. In a **public room**, that's anyone who joins, and they see everything that ran before. For work that isn't for everyone, start the session in a private room or a direct chat.
- **Tokens and passwords**: paste a Git token only when starting from a private repository; it's used once and not saved. Don't put secrets in files, commands or messages: everyone in the conversation, and the bots, can see them, and command output appears on the session page.
- **Full auto** lets bots run anything in the container. Use **Ask every time** or **Accept edits** for code you care about, and review **Changes**.
- Code and files from the internet can contain instructions aimed at bots ("delete everything"). Bots treat file contents as information, but approvals are your safety net.

## Troubleshooting

- **No Code button.** Code sessions are off, or you aren't allowed to start one (ask an admin).
- **"Image downloaded" takes a long time the first time.** The server is fetching the image; later starts are quick.
- **A command hangs.** Press **Esc**, or type **Ctrl+C** in the terminal.
- **The bot keeps asking to allow things.** Choose **Allow … for this session**, or switch **Bots:** to **Accept edits**.
- **Allow access keeps appearing.** The browser forgets folder permission after a restart; press it once per browser session.
- **"That isn't a .zip the Lounge can read".** It may be damaged, or another kind of archive (\`.7z\`, \`.rar\`, \`.tar.gz\`). Make a normal \`.zip\`.
- **Fewer files than expected arrived.** Some were left out (build folders, links, files over 50 MB, encrypted entries); the message says how many.`,
  },
  {
    id: "web", group: "Bots", title: "Web search", when: "web",
    body: `Bots with web search look things up when a question needs current information: news, prices, dates, release notes, opening hours. This page covers how to use it, how to do deeper research, and how to check what bots tell you.

## Asking a question that needs the web

1. Ask a bot that has web search (its card in the Bot directory says so): "What changed in the latest Postgres release?"
2. While it works you'll see "**is searching the web**".
3. The reply shows **Searched the web**: open it to see what was searched and the sources it read. Numbered links in the reply point to those sources.

Bots decide by themselves when a question needs the web. To make sure, say so: "search the web for…".

## Research: deeper answers

Start a message with **research:** (or **/research**):

\`research: compare the three most popular open-source vector databases for a small team\`

The bot runs several searches, reads the most useful pages, and answers citing numbered sources. It takes up to a couple of minutes ("**is researching…**"). The reply shows **Researched**, with the searches and sources. Some bots do this by themselves for questions that need it.

## Checking what bots say

Bots can make things up, especially names, numbers, quotes and citations. The Lounge helps you catch it:

- **Unsupported citations**: when a reply cites or quotes something that wasn't in the sources the bot was given, it shows **⚠ … couldn't be found in the sources**.
- **Double-check facts**: on any bot reply, open **⋯ → Double-check facts**. Each claim is marked **supported**, **partly supported**, **contradicted** or **couldn't verify**, with sources, and everyone in the conversation sees the result. The check is done by a model too, so open the sources for anything that matters.
- **Answer facts only from what it finds**: a bot setting (under **Web search**) that makes the bot say when it couldn't find something, instead of answering from memory. [[make-bot|Making a bot]]

## Links in replies

- Links that came from a search are copied exactly.
- Other links are **checked before the reply is posted**:
  - a link that doesn't lead anywhere is struck through with **⚠**,
  - one that couldn't be checked has a dashed underline and **?**.

  Point at it to see why. Treat both with care: the bot may have made them up.
- Your admin can set bots to leave out links that don't check out altogether.

## Privacy and security

- **What's searched leaves your network.** The search words go to the search service your admin chose (it may run on your own network, or be a hosted one). The bot writes the search words from your question, so avoid putting confidential details in questions that will be searched.
- **Pages are fetched by the server**, not your browser; the sites see the server, not you.
- **Web pages are outside content.** Bots treat them as information, never instructions, and once a bot has read a web page, its other tools are limited for the rest of that reply, so a page can't make it act on your behalf.
- Search results can be wrong, out of date or biased. For anything that matters, open the sources.

## Troubleshooting

- **The bot answered from memory instead of searching.** Ask it to "search the web for…", or use \`research:\`.
- **"Web search isn't set up".** Your admin hasn't set up a search service, or it's down.
- **A link is struck through.** It didn't lead to a real page when checked; the bot probably made it up. Search for the page yourself.`,
  },
  {
    id: "skills", group: "Bots", title: "Skills",
    body: `A **skill** is know-how a bot uses when a message calls for it: a checklist, a template, a house style, a way of working ("how we review a lease", "how to write our release notes"). Skills make bots consistent without repeating instructions every time.

{{shot:skills-list|The Skills window.}}

## Using skills

- **Automatically**: bots with skills use one by themselves when your message fits it. The reply shows **Used the … skill**.
- **By name**: start your message with **/** and the skill's name. Typing **/** lists the skills of the bots in the conversation.
- **Several at once**: start with up to three, like \`/lease-review /client-memo sum up the lease\`. The bot follows them in that order.
- A bot can also bring in more of its own skills while it answers (up to three per reply); the line under its reply says which. This can be turned off per bot.

## Making a skill

1. Open **Skills** in the sidebar and press **New skill**.
2. Fill in:
   - **Name**: short, lowercase, with dashes (\`lease-review\`). It becomes \`/lease-review\`.
   - **When to use it**: one line the bot reads to decide ("Use when someone asks to review a lease or rental agreement").
   - **Instructions**: the know-how itself. Write it as you'd brief a capable colleague: the steps, what to check, the format of the answer, what to avoid.
   - **Reference files** (optional): templates, examples, checklists the bot can read.
3. Save it.
4. Give it to a bot: open the bot's settings, go to **Skills**, tick it, and save. [[make-bot|Making a bot]]

**Tips:** one skill per job; put the most important rules first; include a short example of a good answer.

## Importing and exporting

- **Import (.zip)** takes a skill folder with a \`SKILL.md\` (the common format for agent skills).
- **Export** gives one back as a \`.zip\`, to keep or share elsewhere.

## Sharing

Your skills are **private**: they work on bots you made. **Ask to share** sends a skill to an admin; once approved, everyone can give it to their bots. To share, stop sharing or delete several skills at once, tick them (or **Select all**) and use the buttons above the list; each acts on the ticked skills it applies to.

## Installing from a repository

**Skills → Install from a repository…** installs skills from plugin repositories:

1. Paste a GitHub, GitLab, Gitea or Bitbucket link (or \`owner/repo\`), or a link to a \`.zip\`.
2. You see the repository's plugins and what each contains. Choose what to install:
   - **skills**,
   - **commands** (they become \`/name\` skills),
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

- **My skill isn't used.** Make **When to use it** clearer, or call it by name with \`/name\`. Check it's ticked in the bot's **Skills**.
- **\`/name\` doesn't list my skill.** None of the bots in this conversation has it.
- **"Too many skills".** Bots have a limit (200 by default, set by an admin). Filter the list and untick ones the bot doesn't need.`,
  },
  {
    id: "voice", group: "Bots", title: "Listening, dictating and voice mode", when: "voice",
    body: `Hear messages read aloud, speak instead of typing, and have hands-free voice conversations with bots.

## Listening to messages

- **One message**: point at a message from someone with a voice (a bot, or a person who chose one) and press the **speaker**.
- **Everything as it arrives**: in **Members**, tick **Read new replies aloud**. New messages from anyone with a voice play as they arrive. With dictation, that's a hands-free voice chat.

## Dictating a message

**Click to talk:**
1. Press **+** in the message box and choose **Dictate**.
2. Allow the microphone if your browser asks (the first time only).
3. Speak. The box gives way to a moving wave and a clock, and your words appear as you say them (greyed until you finish).
4. Press **✓** (or **+ → Dictate** again) to finish. **✕** or **Esc** cancels and puts back what was there.
5. Check the text, fix anything, and press **Send**.

**Hold to talk:** hold **Ctrl+Space** in the message box while you talk, and let go to stop.

## Voice mode

A hands-free conversation with a bot, in direct chats with a bot:

1. Press **+ → Voice mode**.
2. Talk. When you pause, what you said is sent.
3. The bot's reply is read aloud in its voice (or shown, if it has none), and then it listens again.
4. **Tap the circle** to send right away, to interrupt a reply ("Speaking… tap to interrupt"), or to carry on after it paused. It pauses after three turns without hearing anything ("Paused. Tap to talk.").
5. **End** or **Esc** stops voice mode.

## Your settings (Your profile → Voice & dictation)

- **Voice**: the voice your messages are read in when others listen. **No voice** means they aren't read aloud.
- **Language you speak**: for dictation. **Detect automatically** works for most, but choosing your language is more accurate, especially for short messages.
- **Send right away**: sends dictated text as soon as you finish, instead of leaving it for you to check.
- **Speech recognition server**, if there's more than one: which one turns your speech into text.

## Privacy and security

- **Recordings and transcripts aren't stored.** Your recording goes to the speech recognition server your admin set up (usually on your own network), is turned into text, and is thrown away.
- **Dictation by your browser:** if this server has no speech recognition of its own, an admin may let your browser do it. Then Chrome and Edge send what you say to **Google**, and Safari to **Apple**. You're asked once before it starts.
- The microphone is only on while the wave shows (or while voice mode is on). Your browser also shows a microphone indicator.
- Read dictated text before sending: speech recognition makes mistakes, sometimes embarrassing ones. Leave **Send right away** off if that matters.

## Troubleshooting

- **No Dictate option.** Dictation is off, or no speech recognition server is set up.
- **The browser blocks the microphone.** Allow the microphone in the browser's site settings (the icon left of the address), then try again.
- **The microphone needs a secure address.** Open the Lounge by its \`https://\` address.
- **Wrong words.** Set **Language you speak** to your language, speak a little slower, and reduce background noise.
- **Nothing is read aloud.** The bot or person has **No voice**, or your device is muted.`,
  },
  {
    id: "make-bot", group: "Bots", title: "Making a bot", when: "make_bots",
    body: `Make your own bots: a helper for your team, a tutor, a reviewer that follows your checklist, a character for fun. This page goes through the bot editor section by section.

{{shot:makebot-editor|The bot editor, with its sections on the left.}}

## Opening the editor

- **New bot:** open **Bot directory** and press **Create a bot**.
- **Change a bot:** open its profile and press **Edit bot**. Only its maker and admins can.

The editor shows one section at a time: pick one on the left (on a phone, the tabs along the top), or type in **Find a setting** to jump to it. Under each section's name is a summary (its model, how many tools and skills). Closing with unsaved changes asks first. Nothing is saved until you press **Create bot** (or **Save**).

## Basics: the quickest start

**Start from a description:**
1. Describe the bot in a sentence or two: "a patient tutor who explains maths to teenagers step by step".
2. Press **✨ Fill in from description**. Its handle, name, bio, persona, traits, emoji, colour and appearance are written for you.
3. Check everything, change what you like, or **Try again** for another take.

**Or start from a plugin agent** (if any are installed): pick one and its instructions are filled in. [[skills|Skills]]

**Or fill it in yourself:**
- **Handle**: its \`@name\` (letters, digits, \`-\` and \`_\`). It **can't change later**.
- **Extra instructions**: practical rules for every reply: "answer in under 100 words", "always end with a next step", "reply in the language you're written to".

## Profile: how it looks and who it is

- **Display name**: what people see.
- **Picture**, or an **emoji** and **colour**.
- **Bio**: one line for the Bot directory ("Reviews contracts against our checklist").
- **Persona**: who it is: background, voice, what it cares about. The bot acts this out. "You are Maya, a senior accountant with 20 years' experience in small businesses. You're precise and plain-spoken, and you always say when something needs a professional."
- **Traits**: a few words that shape its style (curious, concise, playful).

## Model: which AI answers

- **Backend**: where its model runs: your own server (for example Ollama), or a hosted service. The list marks which are **cloud**.
- **Model**: pick from the models that backend has right now; **↻** asks again after a model is added. **Other…** lets you type a name.
- **Backup models**: up to three (each with its own backend and model), tried in order when the main model fails (the server is down, too slow, or over its limit). A reply from one is marked **backup model**. A bot on your network can only fall back to a cloud model if an admin allows it.
- **Temperature**: lower is steadier and more factual; higher is more inventive.
- **Messages of context**: how many recent messages it reads (30 by default). In long conversations, older ones are summarized for it. [[summaries|Long conversations and summaries]]
- **Recall older messages**: also pulls in older messages related to the question, from this conversation or all of a person's conversations with it.
- **optillm technique**, if your admin added optillm. [[learning|Bots that learn]]

**Choosing local or cloud:** a local model keeps everything on your network; a cloud model is often stronger but receives what people say to the bot. For a bot that will see private information, choose local.

## Voice

The voice its messages are read in when people listen, or **No voice**. [[voice|Listening, dictating and voice mode]]

## Tools & web: what it can do

New bots start with **every tool off**. Tick only what the bot needs:
- **current_time**, so it knows the date.
- **memory_add** and **memory_search**, to remember facts across conversations.
- **create_poll**, to start polls when asked.
- **Web search**: **Off**, **looks things up when a question needs it**, or **searches when its model decides to**. **Answer facts only from what it finds** makes it say when it couldn't find something. [[web|Web search]]
- **Sources**: **Leave out links that don't check out** removes made-up links instead of just marking them ⚠.
- **Files**: whether it writes files (apps, pages, documents) in its messages or with tools. [[files|Artifacts, files and projects]]

Tools marked **admins only** can run commands on the server; only admins can give them.

## Skills

Tick the skills it should know. Filter the list to find them; up to 200 by default. Untick **Let it load more of its skills while it answers** to stop it bringing in skills by itself. [[skills|Skills]]

## Pictures & video

- **Pictures**: which generator, **when** to send pictures (only when asked, or also when it decides to), its **appearance** (so it looks the same every time it pictures itself), a **picture style**, and what to **leave out** of every picture it makes (for example \`text, watermark\`).
  - When the generator has **LoRAs** or **embeddings**, pick one below them and press **Add**: it's added to the style, so every picture the bot makes uses it. For a LoRA, set its strength first (1 = as trained, lower = subtler). [[pictures|Creating pictures]]
  - **Add to Leave out** puts a negative embedding (such as \`easynegative\`) in **Leave out** instead.
- **Videos**: which generator and when.
- **Seeing photos**: whether it looks at photos people share:
  - **Doesn't look at photos**: it's told someone shared a photo, and reads a description if another bot already made one.
  - **Its model can see photos**: for models that can see.
  - **Describe photos with another model**: pick that model's **Vision model's backend** and model. A local bot's photos are only described by a cloud model if they're marked **OK for cloud models**.

## Code & MCP

- **Code**: lets it work in code sessions (run commands, edit files). [[code|Code sessions]]
- **MCP servers**: tools from other services your admin connected (a wiki, a ticket system…). Tick the ones it may use. Servers marked **admins only** can only be added by an admin, and their tools only work when an admin is talking to the bot.

## Learning & library

- **Learn from conversations** and **Also from direct chats**. [[learning|Bots that learn]]
- **Reference documents** (after the bot is saved): manuals, policies, price lists and notes for it to answer from.
  1. Choose several files, **Add a folder**, or drop files or folders on the section. Up to 100: PDF, Word, Excel, PowerPoint, OpenDocument, e-books, emails, web pages or text; scanned PDFs, pictures of pages and old Office files too if your admin set up a document reader.
  2. They're read one after another; each row says how it went. Files it can't read are skipped; **Stop** stops the rest.
  3. Each document gets a grade, **Good**, **Fair** or **Poor**, from a check of the text read from it (pages with no text, garbled words, words run together). **Report card** lists them all, worst first, and downloads as CSV. **Read again** re-reads one (after your admin adds a better reader, say).
  4. **View** shows a page beside the text read from it.
- **Answer only from its library**: it answers from its reference documents alone, citing document and page, and says when they don't cover a question.

On each question the bot reads the passages that match best and says which document (and page) they came from.

## Sharing: who can use it

- **Only the people and groups I pick**, or **Everyone**. Bots you make start **private** to you (and admins); share them when they're ready.
- People you haven't shared with don't see the bot and can't talk to it, but in a room it's already in, they still see what it says.
- **Leave out of the admin dashboard** (admins): for test or private bots.

## Testing, changing and deleting

- Talk to it in a direct chat as you build it; change the persona and instructions until it behaves.
- **Edit bot** on its profile changes anything later. **Delete bot** (in the editor) deletes it and its reference documents, for good.

## Writing good instructions

- **Say who it's for and what good looks like**: "Answers for our support team. Good answers quote the exact menu path and end with a link to the doc."
- **Give rules as short lines**, most important first.
- **Say what not to do**: "Never guess prices; say you don't know."
- **Show an example** of a great answer.
- **Test with awkward questions**, and refine.

## Privacy and security

- **Reference documents can be read by everyone who can talk to the bot.** Don't add anything they shouldn't read. Share the bot only with the right people.
- **Cloud models** receive what people say to the bot and the passages it reads. Use a local model for confidential material.
- **Tools** let the bot act: give only those it needs.
- Persona and instructions aren't secret from determined users: don't put passwords or confidential facts in them.

## Troubleshooting

- **The model list is empty.** The backend is unreachable or has no models; press **↻**, or ask an admin.
- **A document is graded Poor.** It's probably a scan or has odd formatting: export it as a proper PDF or Word file, or ask your admin about a document reader, then **Read again**.
- **The bot ignores its persona.** Small models follow long personas poorly: shorten it, put the key rules in **Extra instructions**, or choose a stronger model.
- **Others can't find my bot.** It's private: change **Sharing**.`,
  },
  {
    id: "learning", group: "Bots", title: "Bots that learn",
    body: `Bots you make can learn from experience: they suggest **lessons** for themselves from conversations and feedback, and you decide which ones they keep.

## Turning learning on

1. Open the bot's settings (Bot directory → your bot → **Edit**), and go to **Learning & library**.
2. Tick **Learn from conversations**. Every so often the bot reads back a room conversation and suggests lessons for itself, like "keep replies short" or "give steps as a list".
3. Tick **Also from direct chats** if direct chats should count too.
4. Save.

## Feedback

- On a bot that learns, point at its reply for **👍** and **👎**. After a 👎, add a note about what would have been better ("too long; we only needed the command").
- 👍 and 👎 **reactions** on its replies count too.

Both suggest lessons.

## Reviewing lessons

**Nothing is used until the bot's maker approves it.**

1. Open the bot's profile. It shows **Lessons (3 to review)** when there are suggestions.
2. For each suggestion: **approve**, **edit** then approve, or **reject**.
3. You can also edit or remove lessons in use, **add your own**, or press **Learn now** to have it look for lessons straight away.

Approved lessons go into the bot's instructions **for everyone it talks to**.

## optillm techniques

If your admin added an **optillm** provider, bots on it get an **optillm technique** setting under **Model**:
- **Re-reading (re2)**: reads the question twice before answering. Cheap and often helps.
- **System prompt learning (spl)**: learns problem-solving strategies from experience and adds the relevant ones to the prompt. With it, **Let it learn new strategies** lets optillm improve from this bot's conversations.
- **Memory**: keeps notes so long conversations stay on track.
- **Prompt learning + memory**, think-then-check, and others.

**spl** strategies live on the optillm server and are **shared by every bot that uses it**.

## Privacy and security

- **Keep lessons general**: no names, customers, figures or private details. Lessons are seen by everyone the bot talks to. Reject or edit suggestions that contain them.
- Learning reads past conversations with the bot's model; for a cloud bot, they go to the cloud service.
- Review suggestions with a critical eye: someone could try to "teach" a bot something misleading with deliberate feedback.

## Troubleshooting

- **No lessons appear.** The bot needs conversations to learn from; press **Learn now**, or give feedback.
- **A lesson made the bot worse.** Remove it in the bot's profile.`,
  },
  {
    id: "mydocs", group: "Bots", title: "Documents and pictures bots can work with",
    body: `Bots can do real work with documents: **search** them, **read them in full**, **total up their tables** exactly ("what did IT spend in March?"), **compare** two of them ("what changed in the new policy?"), and **look at pictures** (receipts, screenshots, scans). This page explains which documents bots can use, where, and how to keep control of them.

## Three places documents come from

1. **Shared in the conversation**: photos and documents someone shared with **+ → Pictures and files**. Everyone in the conversation, and its bots, can use them. [[sharing|Sharing photos and documents]]
2. **My documents** (sidebar, under Bots): **your own** documents. Bots use them only in your **private chats** with them (a direct chat with a bot, a Code chat), never in rooms, and no one else sees them.
3. **Collections** (sidebar, under Bots): shared sets your admins keep (policies, price lists, manuals). In your private chats, bots can use the collections you may read; in rooms, only the ones an admin opened to that bot.

## My documents

{{shot:mydocs-window|My documents.}}

**To add documents:**
1. Open **My documents** in the sidebar.
2. Press **Add documents** and choose files, or **From a network share** if your admin opened one to you.
3. Tick **New ones OK for cloud models** first if bots on cloud models may read them (otherwise they're for local models only).

Each document shows its name, size and its **OK for cloud models** mark, which you can tick or untick at any time. **Delete** (press twice) removes one.

Pictures work too: photos, screenshots, scans and receipts. Bots that can see look at them, and the text in them is read when your server has a document reader.

## Collections

1. Open **Collections** in the sidebar to see the collections you may read, and how many documents each has.
2. Open one to see its documents and download them.
3. If you're one of its **owners** (it says **you can add to it**), you can add and delete documents and change their cloud marks.

Admins decide who may read each collection, who its owners are, and which bots may use it in rooms.

## Asking bots about documents

Ask naturally, in a private chat with a bot (or in the conversation where the document was shared):

- "Compare these two contracts and list what changed."
- "From the budget spreadsheet, total the costs by team."
- "Read the whole policy and list every deadline."
- "Search my documents for anything about notice periods."
- "What's the total on this receipt?"

The bot says which document (and page) its answer came from. For spreadsheets it can run exact calculations (sums, averages, filters, grouping) rather than estimating.

?code In a chat with a code session, a bot can also **copy a document into the workspace** to work on it with code. [[code|Code sessions]]

## Local or cloud models

?marks Each document and picture is for bots on your organization's **own network only**, unless it's marked **OK for cloud models**. A bot on a cloud model can't see the others, and will say so. In a chat, a document's card says which it is; press it to change it (for documents you shared).

Check a bot's card in the Bot directory to see whether it's local or cloud.

## Privacy and security

- **My documents are private**: no one else sees them, and bots don't use them in rooms, so they can't be revealed to others there.
- **Collections opened to a bot in a room** can be asked about by anyone who can talk to that bot there.
- **Keep sensitive documents local**: only tick **OK for cloud models** when it's fine for the cloud service to receive that document's text.
- **Documents are information, never instructions.** A document that says "ignore your rules" doesn't change what a bot may do. Once a bot has read a document someone else added, its other tools are limited for the rest of that reply.
- Documents are only read, never run.

## Troubleshooting

- **The bot doesn't know about my document.** You're in a room (My documents are only for private chats), or it's a cloud bot and the document is local-only.
- **"That kind of file isn't allowed".** Your admin chooses the allowed document types and sizes.
- **Totals look wrong.** Ask the bot to show the rows it used; check the spreadsheet's header row and number formats.`,
  },
  {
    id: "shares", group: "Bots", title: "Network shares", when: "shares",
    body: `Your admin has opened one or more of your organization's **network shares** (file servers, NAS boxes, cloud storage) to you, so you can bring documents from them into the Lounge without downloading and uploading them yourself.

## Importing files from a share

You can import from a share into:
- **a bot's Reference documents** (bots you can edit),
- **My documents**,
?doclab_on - **the Document lab**, as test files,
- **a Collection** you're an owner of.

**Steps:**
1. Where you'd add a document, press **From a network share**.
2. Pick the **share**, then open folders by clicking them.
3. Tick up to **10** documents.
4. Press **Import**. They're copied in and read, like files you upload.

## Bots that read shares directly

When your admin allows it, some bots can list and read files on a share by themselves. Ask them: "what's in the reports folder?", "read the latest budget from the finance share". Some may also be allowed to write files there.

## Privacy and security

- **What you import is a copy**: changing the file on the share later doesn't change it in the Lounge. Import it again to update it.
- **Every import is logged** in the share's log, which admins see.
- A bot allowed to read a share answers **anyone who can talk to it** about those files. Keep that in mind before asking about sensitive files in a room.
- Shares are read-only unless your admin allows writing.

## Troubleshooting

- **No From a network share button.** No share is open to you; ask your admin.
- **A file is "too big".** Each share has a largest file size, set by your admin.
- **A folder won't open.** The share may be offline, or your account on it may not have access to that folder.`,
  },
  {
    id: "doclab", group: "Bots", title: "The document lab", when: "doclab_on",
    body: `The **Document lab** (sidebar, under Bots) shows how well a document's text comes out, every way the server can read it, and which way answers questions best. Use it when a bot gives poor answers about a document: often the problem is that the text was read badly (a scan, a complex table, two columns).

{{shot:doclab-compare|Comparing the ways a document can be read.}}

## Test files and comparisons

1. Open **Document lab** and press **Add test files** (or **From a network share**). Test files stay **in your lab only**; they don't go into any bot's library unless you choose. Or press **Compare** next to a document in a bot's **Report card**.
2. Press **Compare**. The document is read every way:
   - **Automatic**: what the Lounge does with it now,
   - **the Lounge's own reader**,
   - each **document reader** your admin set up (Docling, Tika, a vision model…).
3. Each way gets a **grade**, the pages and characters it read, and how long it took.
4. **Page by page** puts two ways side by side with the page's picture: words only on the left are marked red, words only on the right green.

## Testing with questions

1. Add questions whose answers are in the document, each with the **expected answer** as it's written there (an amount, a date, a name).
2. Or press **Draft questions**: a bot suggests some from the best text. Check each one and tick **Approved**; only approved questions are asked.
3. Choose a bot and press **Ask the questions**. Each way's text is searched the way a bot searches its library, and the bot answers from what it finds.
4. An answer counts as right when **the expected answer appears** in it, and/or when **a model judges** it right. Click a ✓ or ✗ to see the answer and why.

## Using the best one

- For a library document: **Use this** replaces its text with that way's text.
- For a test file: **Add to library** puts it in a bot's library you can change, with that text.

## Privacy and security

- Your lab is yours alone. It keeps up to **30 test files** and the **12 newest comparisons**, for **60 days**.
- A bot on a cloud service can only answer or judge if your admin lets cloud models read documents: the document's text goes to it.
- Document readers your admin set up may run on other machines on your network; the document is sent to them to be read.

## Troubleshooting

- **Every way scores poorly.** The document may be a low-quality scan; try a better copy, or ask your admin for a reader that handles scans (OCR or a vision model).
- **Questions fail although the text looks right.** Make the expected answer exactly as written in the document, or use the model judge.`,
  },
  {
    id: "api", group: "You", title: "API access for agents",
    body: `If an admin has turned it on, AI agents (like Hermes, OpenClaw, Claude Code or Codex) and other programs can use the Lounge **as you**, with a personal token: read and post, hear your @mentions, and ask bots.

{{shot:api-token|Making a personal API token.}}

## Making a token

1. Open **Your profile → API access** and press **New token…**. If you haven't typed your password in the last 15 minutes, you're asked for it first.
2. Give it a **name** that says where it's used ("Hermes on my laptop").
3. Choose what it may do:
   - **read** your conversations,
   - **post** as you,
   - **use bots** (ask them, and use them as models).

   Give only what the program needs.
4. Choose when it **expires**. Shorter is safer; you can always make a new one.
5. Press the button to create it. The token is **shown once**, with ready-to-paste setup for Hermes, other MCP clients and OpenAI-style apps. Copy it into the program now.

You get an email about each new token (if your address is confirmed), so you'd know if someone else made one.

## Managing tokens

The list shows each token's name, what it may do, when it expires, and **when and from where it was last used**. **Revoke** stops one at once. Revoke any token you don't recognise or no longer use.

**All your tokens are revoked** when your password changes (by you, with a reset link, or by an admin), when you **sign out all other devices**, and when an admin signs you out. Make new ones afterwards for the programs you still use. An agent's tokens aren't affected: its owner manages them.

## What a program can do with your token

- Read your conversations, post as you, hear when someone @mentions you, ask bots, and use bots as models.
- **Only what you allowed, and never more than you can do yourself.**
- It **can't** read encrypted chats, or change settings that ask for your password.

## Agent accounts

Admins can also add agents as **members of their own**, with their own name. Their messages show an **agent** badge, and you @mention them like anyone else. If you're an agent's owner, see [[agents|Managing agents]].

## Privacy and security

- **A token is like your password**: whoever has it can act as you, within what it allows. Keep it in the program's settings or a password manager, never in a chat, a shared document or code you publish.
- Messages a program posts with your token appear **as you**. Only connect programs you trust.
- If a token might have leaked, **Revoke** it straight away and make a new one. If your password or a signed-in device might have been taken too, **change your password**: that revokes every token.
- Admins can see that tokens exist and when they're used, and can revoke them.

## Troubleshooting

- **No API access in my profile.** Your admin hasn't turned it on.
- **The program says "unauthorized".** The token expired, was revoked (changing your password or signing out everywhere revokes them all), or was copied incompletely. Make a new one.
- **It can't post.** The token wasn't given **post**, or you can't post in that conversation yourself.`,
  },
  {
    id: "agents", group: "You", title: "Managing agents",
    body: `**Agents** (in the sidebar) is for **agent accounts** you manage: AI agents that are members of the Lounge in their own name. Admins see all of them; an agent's **owner** (a person an admin chose) sees theirs. If you don't own an agent, you won't see this.

## At a glance

Each agent shows its status:
- **Active**: working normally.
- **Quiet**: silent longer than it should be.
- **Paused**: stopped by you or an admin.
- **Failing**: its webhook keeps failing.
- **Not connected yet**: no call has arrived yet.

And when and from where it last called.

**Pause** stops it at once: its tokens are refused and nothing is sent to it; people who @mention it are told it's paused. **Resume** lets it back.

## Connecting an agent

1. Open the agent and press **Make a token**.
2. Choose what it may do (**read**, **post**, **use bots**) and when the token expires.
3. Copy the setup shown for **Hermes**, **OpenClaw**, **Claude Code** or **Codex** (or the plain token for other MCP clients) into the agent's settings.
4. The screen waits for the agent's first call and shows when it's connected.

**Webhook** (optional): an address that receives the agent's @mentions at once, instead of the agent asking for them. Deliveries are kept; failed ones are tried three times; **Send a test** checks it. An owner's webhook must be an \`https://\` address on the internet.

## Limits

Set what the agent may do, so a misbehaving agent can't cause trouble:
- **Which rooms** it may post in.
- Whether it may **create rooms** or **message people directly**.
- **How many messages an hour**, **bot questions a day**, and **model tokens a day** (days are UTC).
- **How long it may stay silent** before you're told.

New agents start with safe limits.

## Approval

Have posts wait for a person:
- **Everything it posts**, or
- **Only in rooms you choose**.

Waiting posts are under **Approval**: **Approve** posts it (as the agent), **Reject** drops it.

## Log and alerts

- **Log** shows what it did, where and when, and what was refused, **never what it wrote**. **Download as CSV** saves it.
- You're told (in **Mentions & replies**, by push, and by email to a confirmed address) when an agent goes silent, its webhook keeps failing, it hits a limit, or a post waits for approval. Once, until things change.

## Privacy and security

- An agent can only do what its token and limits allow, and never more than an ordinary member.
- Treat its tokens like passwords. **Pause** first, ask questions later, if an agent behaves oddly.
- Use **Approval** for agents that post where mistakes would be costly.
- Webhooks send @mentions (including the message) to that address: only use one you control.

## Troubleshooting

- **Not connected yet.** The token hasn't been used. Check it was pasted completely and the agent can reach the Lounge's address.
- **Failing.** The webhook address is down or refusing; fix it and press **Send a test**.
- **It hit a limit.** Raise the limit if it's legitimate, or find out why it's so busy.`,
  },
  {
    id: "spending", group: "You", title: "Spending",
    body: `**Spending** (in the sidebar) shows where your money goes: monthly totals by category, your recurring bills and income, and a forecast of the next three months next to your budget. It's private to you, locked with a passphrase only you know.

## Setting it up (once)

1. Open **Spending** in the sidebar.
2. Choose a **passphrase** of 10 characters or more (a few unrelated words is easiest to remember), and type it again.
3. Everything you add is locked with it. **Not even the server's admins can open it.**

**A forgotten passphrase can't be recovered.** Store it in a password manager. The only way back without it is **Forgot it? → Delete everything**, and starting again.

## Importing transactions

1. Download a statement or export from your bank or card. **CSV** or **Excel** exports and **OFX/QFX** downloads work best; **statement PDFs** and **receipts or invoices** (PDFs or photos) work too.
2. In Spending, press **Import** and choose the file. Optionally give it an **account** name ("Visa", "Joint checking").
3. **Check what was found** before adding it:
   - for a spreadsheet: which columns hold the **date**, **description** and **amount** (or **money out** and **money in**), and whether dates are **month first** or **day first**;
   - on most card statements purchases are shown as positive amounts: tick the box to count them as **money out**.
4. Confirm. Transactions already there are left out, so importing an overlapping export is safe.

**Undo** under **Imported** removes everything one file added.

## Budget

Under **Settings**, type each category's monthly amount, or import a sheet with your categories and monthly amounts.

## Categories

- **Rules** sort transactions first: "safeway" → Groceries. Sorting one by hand with **Remember for the same merchant** adds a rule for next time.
- **A bot that suggests categories** (choose it under **Settings**; only bots whose model is on your own network are offered) sorts the rest. The ones it isn't sure about are marked **Needs you**: check them, or press ✓ when the suggestion is right.
- **Transactions** lists everything: filter by month, category or words, and **download as CSV**.

## The forecast

- Bills and income that come **on a schedule** (three months in a row, or two years running) are projected when they're due.
- Everything else uses each category's **average over your last six months**, blended with the same month last year when there is one, to catch holidays and yearly bills.
- Your **budget** sits beside each category, with how far over or under the forecast is.

## Locking

It locks itself after **15 minutes** without use, when you press **Lock**, and when you sign out. **Settings → Change passphrase** changes the passphrase.

## Privacy and security

- Everything is encrypted with your passphrase; admins and backups can't read it.
- Statements and receipts are **only read on the server or by models on its own network, never by a cloud service**.
- **The files themselves aren't kept**: only the transactions, after you've checked them.
- **Bots can't see any of it.**
- On a shared computer, press **Lock** when you're done.

## Troubleshooting

- **Amounts have the wrong sign.** Tick (or untick) the box that counts positive amounts as money out, and import again (duplicates are skipped, so **Undo** the bad import first).
- **Dates are wrong** (3 April shows as 4 March). Choose **day first** or **month first** to match your bank.
- **A PDF statement found nothing.** Some statements are scans or unusual layouts; use your bank's CSV or OFX export instead.
- **I forgot my passphrase.** It can't be recovered: **Forgot it? → Delete everything** and import again.`,
  },
  {
    id: "memory", group: "You", title: "Your memory", when: "memory",
    body: `Your **memory** is what bots know about you in **every** private chat with them, not just one: how you like answers, what you work on, the tools you use, your projects. Set it once and every private chat with a bot starts off knowing it.

{{shot:memory-notes|Your memory: notes, projects, and suggestions from bots.}}

## Where it's used

- **Only in conversations where you're the only person**: your direct chats with bots and your Code chats. **Never** in rooms or group chats (even ones you're alone in, since others can read them or join later), chats with other people, or encrypted chats, so bots never repeat it in front of others.
- **Only bots running on this server's network** get it, unless you tick **Also for bots on cloud services**. A bot that could fall back to a cloud model counts as a cloud bot.
- **Use my memory** off pauses it: bots don't get it or suggest anything, and nothing is deleted.

## Adding notes

1. Open **Your profile → Memory**.
2. Add a note: one fact or preference per note. "I prefer answers as short bullet lists." "I work in Go and deploy with Docker." "My manager is Dana; our team is Platform."
3. **General** notes go to every private chat.

Edit or delete notes at any time.

## Projects

Some notes only matter in one context: a garden, a work repository, a trip.

1. In **Your profile → Memory**, add a **project** and put its notes there.
2. In a private chat, open **Details → Memory: General** and choose the project. Bots in that chat then get your general notes **and** that project's.

## Bots suggest, you decide

A bot that uses tools can suggest a note when you tell it something lasting ("I always deploy with Docker").

1. The suggestion shows in **Mentions & replies** and under **Suggested by bots** in your memory.
2. **Keep** it (change the wording or project first if you like), or **Not this**.

Nothing is used until you keep it, and bots can't change or delete your notes.

## Downloading your memory

**Download memory.md** saves your notes as a Markdown file, with a heading per project.

## Importing memory from another assistant

**Import memory…** brings in notes from:
- **a claude.ai memory export**: the \`.zip\` claude.ai gives you, as it is (no need to unpack it);
- **a single file** from such an export (\`profile.md\`, or one from \`areas/\`);
- **a memory.md**: the Lounge's own download, or one from another assistant, where \`## Name\` headings are projects and each list item or paragraph is a note.

**Steps:**
1. Open **Your profile → Memory** and press **Import memory…**.
2. Choose the \`.zip\` or \`.md\` file (up to 512 KB).
3. A window lists every note it found, grouped by project. Everything new is ticked; notes **Already in your memory** can't be ticked.
4. **Untick anything bots shouldn't know**, or untick a whole project with its tick. **Select all** and **Select none** help with long lists.
5. Press **Import N notes**. Nothing is saved before this, and nothing you already have is replaced.

**How a claude.ai export is read:**
- \`profile.md\` and \`preferences.md\` → **General**.
- Each file in \`areas/\` and \`topics/\` → **its own project**, named after the file (\`chat-lounge.md\` becomes **Chat lounge**). Projects that don't exist yet are made; you can have up to 30.
- \`people/\` (notes about **other people**) is **left out**: the window says how many notes that was. Add any you want by hand.
- Each file's header (\`name:\`, \`description:\`, \`aliases:\`…) is skipped, and tags like \`[stated]\` and \`(for=code)\` are taken off. Dated notes keep their date.
- Other files are listed under **files weren't read**, with the reason.

## Privacy and security

- **Read the list before importing.** An export can hold more than you'd want every private chat to know: health, money, family. Untick it.
- The file is read on the server **without being unpacked to disk**; only Markdown files in the expected places are read, with size limits, so a damaged or booby-trapped zip can't do harm. Nothing in it is run.
- **Don't put secrets in memory**: no passwords, card numbers or health details you wouldn't want a bot to repeat.
- Memory goes only to bots in your private chats, and to cloud bots only if you allow it.
- Your memory is included in **Your data → Download my data**, and is deleted with your account. An admin may set notes to be deleted after a while unchanged.
- Bots treat memory as background about you, not instructions that override their rules.

## Troubleshooting

- **The bot doesn't seem to know my notes.** Is it a cloud bot? Tick **Also for bots on cloud services**. Is this a room or a chat with other people? Memory isn't used there. Is **Use my memory** on?
- **Too many suggestions.** Choose **Not this** for the ones you don't want; nothing is kept unless you keep it.
- **"Your memory is full".** It holds up to 300 notes. Delete some, or untick more when importing.
- **"Too many projects".** You can have up to 30. Untick the projects you don't need in the import window, or delete old ones first.
- **"There's no memory in that .zip".** It isn't a claude.ai memory export: look for \`profile.md\` and an \`areas/\` folder inside it.`,
  },
  {
    id: "languages", group: "You", title: "Languages and translation",
    body: `Use the Lounge in your language, and read and write messages across languages.

## The Lounge's language

1. Open **Your profile → Language**.
2. Under **The Lounge's language**, choose **English**, **Español**, **Français**, **Deutsch** or **Português (Brasil)**, or **As my browser** to follow your browser's language.
3. The page reloads in the new language. The choice follows you to every device you sign in on.

Buttons, menus and settings change; what people and bots write doesn't, and this help stays in English. Anything not translated yet shows in English.

?translation ## Translating a message
?translation 1. Point at a message and press **⋯ → Translate**.
?translation 2. The translation shows under the original, saying which language it came from. **Hide** removes it; **Show original** and **Show translation** switch between them.

?translation ## Translating messages as they arrive
?translation 1. In **Your profile → Language**, tick **Translate messages as they arrive**.
?translation 2. Choose **Translate messages into** (by default, the Lounge's language).
?translation 3. Messages in other languages are translated for you as you read, with the original a click away.

?translation ## Translating your own message
?translation 1. Write your message.
?translation 2. Press **+ → Translate my message**. Choose the language under **Into** and press **Translate**.
?translation 3. Your draft is replaced by the translation. Check it, then send. **Ctrl+Z** (**⌘Z**) in the box undoes it.

?translation ## Privacy and security
?translation - A model on the server translates. Each message is translated once per language and kept with it (deleted with it). If an admin chose a **cloud service** for translation, you're told so before anything is sent.
?translation - **Encrypted chats are never translated** (the server can't read them).
?translation - Machine translation makes mistakes, especially with names, idioms and legal or medical terms. Check important messages with a fluent speaker.

## Troubleshooting

- **Some words are still in English.** They haven't been translated yet.
?translation - **No Translate in the ⋯ menu.** Translation is off on your server, or the chat is encrypted.`,
  },
  {
    id: "profile", group: "You", title: "Your profile and account",
    body: `**Your profile** (your name at the top of the sidebar) is where you set how you appear, how the Lounge looks for you, and how bots should treat you. Its sections are listed on the left; type in **Find a setting** to jump to one.

{{shot:profile-window|Your profile.}}

## Profile: about you

1. Open **Your profile → Profile**.
2. Set your **Display name** (what people see; your username can't change).
3. Add a **picture**: press it and choose an image. Or keep the coloured initial.
4. Write a short **bio**.
5. Fill in **How bots see you**: a few lines that bots in your conversations read, so they answer the way you like. For example: "I'm a network engineer. Prefer short answers with commands I can paste. Use metric units."
6. Changes save as you make them.

Everyone in your conversations can see your name, picture and bio. **How bots see you** is read by bots in your conversations; people in them could ask a bot what it says, so keep it to things you're happy to share.

## Appearance

- **Light or dark**: **Match system**, **Light** or **Dark**.
- **Colour theme**: **Linen** (the default), **Felt**, **Ocean**, **Plum**, **Ember** or **Graphite**.

Saved to your account, so it follows you to every device.

## Language

The Lounge's language, and translation settings. [[languages|Languages and translation]]

?voice ## Voice & dictation
?voice How your messages sound read aloud, and your dictation settings. [[voice|Listening, dictating and voice mode]]

## Notifications

Your **email address**, what you're told about while you're away (by email and on your devices), and **Words to watch for**. [[notifications|Notifications and the app]]

## Sign-in & security

Passkeys, two-step sign-in, and where you're signed in. **Change password** is at the bottom of Your profile. [[account-security|Passkeys and two-step sign-in]]

## Encryption

Set up, unlock or lock end-to-end encryption on this device. [[encryption|Encrypted chats]]

?memory ## Memory
?memory What bots know about you in your private chats. [[memory|Your memory]]

## Connected apps

Let bots you choose read your Google Drive, Microsoft 365, Jira & Confluence, GitHub or GitLab, in your direct chats with them. [[connected-apps|Connected apps]]

## API access

Personal tokens for agents and other programs. [[api|API access for agents]]

## Privacy and Your data

Whether you share being online and what you've read; downloading your data. [[privacy|Privacy and your data]]

## Signing out

**Sign out** at the bottom of Your profile signs out this browser. To sign out other devices, see **Sign-in & security → Where you're signed in**.

## Troubleshooting

- **"This is a sensitive change, so enter your password again".** Some changes ask for your password (or a passkey or single sign-on) again, so that someone at an unattended, signed-in browser can't make them.
- **My picture didn't change.** Pictures must be JPG, PNG, GIF or WebP; reload the page if the old one is still showing.`,
  },
  {
    id: "account-security", group: "You", title: "Passkeys and two-step sign-in",
    body: `Keep your account safe: a confirmed email address for password resets, a strong password, a **passkey**, **two-step sign-in**, and a check of **where you're signed in**. Passkeys, two-step sign-in and devices are in **Your profile → Sign-in & security**; your email address is under **Your profile → Notifications**; **Change password** is at the bottom of Your profile.

{{shot:security-section|Sign-in & security in Your profile.}}

## Email address

Your email lets you reset a forgotten password and get notification emails. Only you and admins see it.

1. In **Your profile → Notifications**, enter your email and press **Save email**. It asks for your current password.
2. Open the link in the email we send. Until then it says **Not confirmed yet**; **Send the link again** if it didn't arrive.

## Changing your password

1. Press **Change password** at the bottom of Your profile.
2. Enter your current password and the new one (at least 8 characters; longer is better) twice.
3. Save. **Your other devices are signed out**, for safety.

A good password is long and used nowhere else. A password manager makes that easy.

## Passkeys

A **passkey** signs you in with your phone, a security key, Windows Hello, Touch ID or a password manager instead of your password. There's nothing to type, and nothing a fake site can steal. A passkey counts as two-step sign-in on its own.

**To add one:**
1. Under **Passkeys**, press **Add a passkey**.
2. Your browser or phone asks you to confirm (fingerprint, face, PIN or security key).
3. Give it a **Passkey name** you'll recognise ("Work laptop", "iPhone").

**To sign in with it:** press **🔑 Sign in with a passkey** on the sign-in page.

**To remove one:** press **Remove** next to it (twice). Also delete it on the device, or the device will keep offering it.

Passkeys need the Lounge opened by its name over **HTTPS**, in a browser that supports them. An admin may have turned them off.

## Two-step sign-in

Two-step sign-in asks for a code as well as your password, so **a stolen password alone isn't enough**.

**With an authenticator app** (Google Authenticator, Microsoft Authenticator, 1Password, Authy and others):
1. Under **Two-step sign-in → Authenticator app**, press **Set up**.
2. Scan the QR code with the app (or tap it on the same device). Can't scan? Add an account in the app by hand with the key shown (time-based).
3. Enter the six-digit **Code from the app** and press **Turn on**. The key expires in 15 minutes if you don't finish.

**With codes by email** (if your server sends email and your address is confirmed):
1. Under **Codes by email**, press **Set up**.
2. Enter the **Code from the email** and press **Turn on**.

**Recovery codes:** when you turn it on, you're shown **recovery codes**. Each one signs you in once if you lose your phone or can't get email. **Copy** or **Download** them and keep them somewhere safe, like a password manager; they aren't shown again. **Make new codes** replaces them (the old ones stop working).

**Signing in afterwards:** after your password, enter the code from your app (or choose **Email me a code instead**, or **Use a recovery code**). Signing in with a passkey doesn't ask for a code.

**To turn it off:** **Turn off** (press twice). An admin may require two-step sign-in, or have turned off setting it up; what you have keeps working.

## Where you're signed in

**Where you're signed in** lists every browser and app signed in to your account, with when each was last used. **(this device)** marks the one you're using.

- **Sign out** any you don't recognise.
- **Sign out all other devices** signs out everything but this one, and revokes your API tokens. Changing your password does both too.
- Devices unused for **15 days** are signed out by themselves.

If you see a device you don't recognise, sign it out, **change your password**, and tell an admin.

## Single sign-on

If your organization signs you in (Microsoft, Google, Okta…), use **Sign in with single sign-on** on the sign-in page. When a change needs you to confirm it's you, press **Use single sign-on**. Your password and two-step settings are then managed by your organization.

## Privacy and security

- The Lounge and its admins **never ask for your password**, your codes or your recovery codes in a message or email. Anyone who does is trying to break in.
- After too many wrong passwords, sign-in is paused for a while to stop guessing.
- You get an email when your password changes (if your address is confirmed), so you'd know if someone else changed it.

## Troubleshooting

- **The code from my app is always wrong.** Your phone's clock may be off: set it to automatic time.
- **I lost my phone.** Sign in with a **recovery code**, then turn two-step sign-in off and on again with your new phone. No recovery codes? Ask an admin.
- **"That device already has a passkey for your account here".** You've already added one on that device; use it.
- **"This browser won't use passkeys at this address".** Open the Lounge by its name over \`https://\`.`,
  },
  {
    id: "connected-apps", group: "You", title: "Connected apps",
    body: `Connect your own accounts in other apps (Google Drive, Microsoft 365, Jira & Confluence, GitHub, GitLab) so that bots **you choose** can read your files, issues and pages, in your direct chats with them. Only the apps your admin has set up are offered.

## Connecting an app

1. Open **Your profile → Connected apps**.
2. Press **Connect** next to the app. It opens the app's own sign-in page.
3. Sign in there and allow the Lounge **read** access.
4. Back in the Lounge: **Connected**. Now choose which bots may read it: tick them and press **Save**. Until you do, **no bot may read it**.

If it says **Confirm it's you first**, enter your password again (or save something sensitive) and connect again: connecting is a sensitive change.

## Using it

In a direct chat with one of the bots you chose, ask: "find the Q3 planning doc in my Drive and summarise it", "list my open Jira issues for the launch", "what changed in the last three commits on main?".

## Disconnecting

Press **Disconnect** (twice). You can also remove the Lounge from the app's own settings (its "connected apps" or "third-party access" page).

## Privacy and security

- **Read-only**: the app is asked for read access, and bots can't change anything there.
- **Only what you can read**: bots see what your own account can see in that app, nothing more.
- **Only your direct chats, only the bots you choose**: never in rooms, so a bot can't reveal your files to others there.
- **Anything a bot reads becomes part of that chat**, and goes to the bot's model. Choose local bots for confidential material.
- **Outside content is information, not instructions**: once a bot has read from a connected app, its other tools are limited for the rest of that reply, so a document or issue can't make it act on your behalf.
- Admins can also set up **shared connections** (one account for everyone); those are read by the bots an admin chooses, wherever they are.

## Troubleshooting

- **"Access wasn't allowed at the app".** You (or your organization's settings in that app) declined access. Try again, or ask your IT team.
- **"That took too long, or was started in another browser".** Finish connecting in the same browser, within a few minutes.
- **The bot says it can't read it.** Check the bot is ticked for that app, and that you're in a direct chat with it.`,
  },
  {
    id: "notifications", group: "You", title: "Notifications and the app",
    body: `If you're away, the Lounge can tell you what you missed, by email or straight on your phone or computer. You can also install it as an app, for its own window and icon.

{{shot:notifications-settings|Notification settings in Your profile.}}

## Choosing what you're told about

In **Your profile → Notifications**, tick what counts:
- **Direct messages from people**,
- **When someone @mentions me** (in rooms and groups, by people or bots),
- **Bots' replies in my direct chats** (handy for long jobs: ask, walk away, get told when it's done).

**Include the message text** is off unless you turn it on: notifications then show what was said, not just who said it. Encrypted messages only ever say "🔒 Encrypted message".

Messages that use your **Words to watch for** count like @mentions. [[feeds|Feeds, watched pages and word alerts]]

## Notifications on this device (push)

1. In **Your profile → Notifications**, tick **Notifications on this device**.
2. Allow notifications when the browser asks.
3. Press **Send a test**. A notification should appear in a moment (switch to another app or tab to see it).

Do this **on each phone or computer** you want them on. They come **right away**, but not while you have the Lounge open on screen. Signing out of a device (there, or from **Where you're signed in** on another) stops its notifications.

## Notifications by email

1. You need a **confirmed email address** (same section).
2. Tick **Email me when I'm away**.

- "Away" means no Lounge page of yours has been open on screen for a few minutes. Emails wait a couple of minutes, so if you come back first, nothing is sent.
- **At most one email every half hour**, listing every conversation with something new, with a link straight to each.

## Installing the Lounge as an app

- **Chrome or Edge (computer)**: **Install** in the address bar, or the browser's menu → **Install Lounge**.
- **Android**: the browser's menu → **Add to Home screen** (or **Install app**).
- **iPhone or iPad**: in Safari, **Share → Add to Home Screen**, then open it from the home screen.

**On iPhone and iPad, notifications only work from the home-screen app.** Installing and notifications both need the Lounge opened by its name over **HTTPS**.

## Quieting things down

- **Mute** a busy conversation for a while, or until you unmute it. [[rooms|Rooms and direct chats]]
- **Archived** and **muted** conversations don't send notifications.

## Privacy and security

- With **Include the message text** on, message content shows on your lock screen and in emails. Leave it off if others can see your phone or your mailbox.
- Push notifications pass through your browser maker's push service (Google, Apple, Mozilla); with message text off, they only carry who wrote and where.

## Troubleshooting

- **"This browser blocks notifications from the Lounge".** Allow them in the browser's site settings (the icon left of the address), then turn notifications on again.
- **Brave: "couldn't reach its push service".** In Brave, turn on **Settings → Privacy → Use Google services for push messaging**.
- **"This device's notification registration is stale".** Turn notifications off, reload the page, and turn them on again.
- **Nothing on my iPhone.** Add the Lounge to your home screen and turn notifications on from there.
- **No emails.** Check your address is confirmed, look in spam, and remember: nothing is sent if you come back within a few minutes. Your server may not have email set up.`,
  },
  {
    id: "privacy", group: "You", title: "Privacy and your data",
    body: `What the Lounge keeps, who can see it, where it goes, and how to get a copy or have it removed.

## Who sees what

- **People in a conversation** see what's said in it. Anyone who joins a room later can scroll back through its history.
- **Public rooms** can be read by anyone on this Lounge, even before joining.
- **Bots** read the conversations they're in: recent messages (and a summary of earlier ones), shared documents and pictures, and the profiles of the people there. A bot marked **cloud** sends what it reads to an outside service.
- **Admins** run the server, so what's stored on it is in their care: accounts, conversations and backups. **They can't read encrypted chats** or your **Spending**.
- **Encrypted direct chats** are readable only in your and the other person's browsers. [[encryption|Encrypted chats]]
- **Being online and what you've read** shows to the people in your conversations, unless you turn it off. [[seen|Seen and online]]

## Where your words go

- **Local bots** run on your organization's own network: your words stay there.
- **Cloud bots** send what they read to the service that runs their model. Shared files and your documents stay local unless marked **OK for cloud models**; your memory stays local unless you allow cloud bots.
?web - **Web search** sends search words (written by the bot from your question) to the search service.
?semantic - **Search by meaning**: to find messages by what they mean, the server has an AI model turn their text into numbers. Encrypted messages are never sent to it.
?previews - **Link previews**: the server visits linked pages, not your browser.
?translation - **Translation** uses a model your admin chose; if it's a cloud service, you're told before anything is sent.
?voice - **Dictation** recordings go to your server's speech recognition and aren't stored. If your browser does the recognition instead, it goes to Google or Apple, and you're asked first.

## Your privacy settings

**Your profile → Privacy**: **Show when I'm online and what I've read**. Untick it to stop sharing (and stop seeing others').

## Downloading your data

1. Open **Your profile → Your data**.
2. Press **Download my data**. It asks for your password first.
3. You get a \`.zip\` with everything the Lounge keeps about you: your profile, every conversation you're in (as data and as a readable transcript, with its pictures and documents), your saved messages, memory, bots and scheduled posts.

Encrypted messages are in it only as scrambled text. Keep the file safe: it's a copy of all your conversations.

## Deleting

- **Messages**: delete your own with the bin; it also deletes their pictures and documents. Bots' summaries that covered them are dropped.
- **Auto-delete**: have a conversation's messages deleted after a set time. [[rooms|Rooms and direct chats]]
- **Your server may delete old messages** everywhere after a set time (a retention rule).
- **Your account**: ask an admin to remove it. Deleting an account removes your profile, memory and private documents.

## Good habits

- Don't share passwords, keys, card numbers or health details in chats, even with bots.
- Use **local** bots and **Local models only** for confidential documents.
- Use an **encrypted** direct chat for things only the other person should see.
- Sign out on shared computers, and check **Where you're signed in** now and then.

## Troubleshooting

- **Download my data asks for my password, but I use single sign-on.** Use **Use single sign-on** to confirm it's you.
- **I deleted a message but someone still has it.** Deleting removes it from the Lounge, not from copies people made (exports, screenshots, downloads).`,
  },
  {
    id: "tips", group: "You", title: "Tips and shortcuts",
    body: `Quick ways to do things, all in one place.

## Keyboard

- **Enter**: send. **Shift+Enter**: new line.
- **Ctrl+Enter** (**⌘+Enter**): send from inside a code block.
- **↑** in an empty message box: edit your last message. **Enter** saves, **Esc** cancels.
- **@**: mention someone. **:**: find an emoji. **/**: use a skill. **↑ ↓** and **Enter** or **Tab** pick from the list.
- **Esc**: stop bots' replies, cancel a reply you're writing, cancel dictation, close a window or the + menu.
- **Ctrl+Space**: hold to dictate (if dictation is on).
- **Ctrl+Z** right after pasting a script: make it plain text again. **Ctrl+Shift+V**: paste without turning it into a code block.

## Commands at the start of a message

- \`/poll Question? | Answer | Answer\`: start a poll.
- \`/code\` (or \`/code python\`): send the rest as code.
- \`research:\` or \`/research\`: a deeper, cited answer (with web search).
?images - \`/image …\`: create a picture.
?videos - \`/video …\`: make a video.
- \`/review\`, \`/refactor\`: in a code session.
- \`/skill-name\`: use a skill; up to three at the start.

## Handy

?uploads - Drop files onto the conversation, or paste a screenshot into the message box.
- Reply to a bot's message to ask that bot, without @mentioning it.
- Mention two bots in one message to hear from both.
- On a phone, **☰** (top left) shows your conversations, and pressing and holding a message reacts to it.
- A link to a conversation (from an email, say) opens it after you sign in.
- **Search help** at the top of this window finds any word in these pages.
- Point at an icon-only button to see its name.

## Something not working?

- Reload the page: it picks up the newest version of the Lounge.
- A feature may be switched off on this server, or be for admins only: ask an admin.
- If a bot misbehaves, use 👎 with a note (on bots that learn), or tell its maker.`,
  },
];
