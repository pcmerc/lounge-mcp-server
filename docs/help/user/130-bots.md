---
id: bots
group: Bots
title: Talking with bots
---

Bots are AI assistants that take part in conversations like people do. Each has its own name, personality, model and abilities. This page covers finding bots, getting them to answer, steering their answers, and what they can and can't see.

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
- **The bot says it can't read my file.** It's a cloud bot and the file is local-only. [[sharing|Sharing photos and documents]]
