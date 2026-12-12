---
id: learning
group: Bots
title: Bots that learn
---

Bots you make can learn from experience: they suggest **lessons** for themselves from conversations and feedback, and you decide which ones they keep.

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
- **A lesson made the bot worse.** Remove it in the bot's profile.
