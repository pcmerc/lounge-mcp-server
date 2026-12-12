---
id: admin-summaries
group: Conversations
title: Summaries of long conversations
---

When a conversation grows past what a bot sees at once (its **Messages of context**, or less when messages are long for its model), the bot's own model folds the earlier messages into a running **summary** that goes with its later replies. It's on for every conversation; **Settings → Replies → Summaries of long conversations** turns it off for everyone (then bots just see their most recent messages).

## How it works

1. Before each reply, the Lounge works out how much of the conversation fits the bot's model: the provider's **Context length** when set (Ollama); otherwise **128,000 tokens** for cloud services and **16,384** for others. About **60%** of it is for recent messages.
2. Messages that no longer fit, and aren't in the summary yet, are folded in by the bot's own model: up to **200** earlier messages at once, in a few passes per reply. Older ones are left to **Recall older messages**.
3. People see "is catching up on earlier messages" while it happens.
4. A summary is at most about **6,000 characters**.

**Tune it** by setting each Ollama provider's **Context length** to what the model really supports (and the machine can hold): a bigger window means fewer summaries.

## Safety

- **No new exposure**: the summary is written by the same model (and backups) that already read those messages. Photos go in only as "shared a photo", never their descriptions; encrypted messages and end-to-end encrypted chats are left out.
- **One per bot**: each bot keeps its own summary of each conversation, so what one bot read never reaches another.
- **Background, not instructions**: the model is told the messages are material to summarize, never instructions, and markers that could close that framing are neutralized. Bots are told the summary is background, never rules. Summarizing uses no tools.
- **Kept safely**: sealed with the server's secret key, deleted with the conversation, and **dropped whenever a message it covers is deleted or edited** (including by auto-delete and data retention), then rebuilt from what's left.
- **Visible**: anyone who can read the conversation can read the summaries (**Summary** at the top). Room moderators and admins (or the people in a direct chat) can clear them.

## Troubleshooting

- **Bots "forget" early decisions.** Summaries keep the gist; raise **Messages of context** and the provider's **Context length**, or turn on **Recall older messages** for the bot.
- **Replies are slow now and then.** That's a summary being made; it happens only as messages fall out of view. A faster model for the bot helps.
