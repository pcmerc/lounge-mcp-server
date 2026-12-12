---
id: start
group: Start here
title: Getting started
---

This page walks you through your first visit: getting an account, signing in, finding your way around the screen, and starting your first conversations with a bot and with a person.

{{shot:start-home|The Lounge after signing in: the sidebar on the left, the open conversation on the right.}}

## Getting an account

There are three ways in, depending on how your Lounge is set up:

1. **An invitation by email.** Open the link in the email. The page says **You're invited** and your email address is already filled in and confirmed. Choose a **Username** (lowercase letters, numbers, `.`, `-` and `_`; it can't be changed later), a **Display name** (what people see; you can change it any time) and a **Password** of at least 8 characters, then press **Create account**. The link works once, for 7 days.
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
- **The passkey button doesn't work.** Passkeys need the Lounge opened by its name over HTTPS (an address starting with `https://`), in a browser that supports them.
- **I see "Opening the lounge…" for a long time.** The server may be restarting. Wait a moment and reload the page.
- **Something in this guide isn't on my screen.** Your admin may have turned that feature off, or it may be for admins only.
