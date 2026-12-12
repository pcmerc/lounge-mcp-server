---
id: encryption
group: Chatting
title: Encrypted chats
---

A direct chat between you and another person can be **end-to-end encrypted**: new messages, photos and documents are scrambled in your browser and only unscrambled in theirs. The server stores only the scrambled version, so **admins, bots, and anyone with a copy of the server's data or backups can't read them**. Use it for things that must stay between the two of you.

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

- **"Encryption needs the Lounge opened over HTTPS".** Open the Lounge by its `https://` address.
- **I see "🔒 Couldn't decrypt this message".** It was encrypted for a key you no longer have (after a reset). Ask the other person to share the chat with your new key.
- **"Unlock encryption first".** Enter your passphrase in the bar above the message box.
- **The other person can't read the chat after resetting their key.** You need to press **Share with … new key**, after comparing safety numbers.
