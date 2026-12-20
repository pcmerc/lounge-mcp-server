---
id: admin-users
group: People and access
title: Users
---

**Admin → Users** lists everyone with an account, with badges for **admins**, **two-step sign-in**, **passkeys** and **confirmed email**. From here you add people, reset passwords and sign-in methods, make admins, and delete accounts.

{{shot:admin-users|Admin → Users.}}

## Adding people

**Invite by email** (recommended):
1. Press **Invite by email**.
2. Enter their **Email address**. Tick **Make them an admin** only if they should be.
3. Press **Email the invitation** (or **Copy link** to send it yourself through a channel you trust).
4. They open the link and choose their username, display name and password. Their address counts as already confirmed.

The link works **once**, for **7 days** (**24 hours** if it makes them an admin). It works even when sign-ups are closed. Needs email set up to send; copying works without.

**Add person** (when email isn't available):
1. Press **Add person**.
2. Enter a **username** (lowercase letters, numbers, `.`, `-`, `_`; can't change later), a **display name** and a **password**. A strong one is suggested.
3. Tick **admin** only if needed, and save.
4. **Pass the password on privately** (in person, or a password manager's sharing), never in a chat or email, and ask them to change it.

**Anyone can sign up** (Settings) decides whether the sign-in page also has a *Create account* tab.

## Managing a person

Press a person's row to see their actions:

- **Make admin** / **Remove admin**. You can't remove your own admin rights; there's always at least one admin.
- **New password**: sets one, shows it once to pass on, **signs them out everywhere**, and revokes their API tokens.
- **Email…**: set their address, and either **Mark it confirmed** (only if you know it's theirs) or send them the link to confirm it.
- **Reset two-step**: turns off two-step sign-in for someone who lost their phone, and signs them out. They set it up again after signing in.
- **Remove passkeys**: removes all their passkeys (a lost or stolen phone or key) and signs them out everywhere. They sign in with their password and can add new ones.
- **Sign out**: ends their sessions on every device (for a lost laptop, say), and revokes their API tokens.
- **Download their data**: a `.zip` of what the Lounge keeps about them (for a data request). It asks for your password.
- **Delete** (click twice).

## What deleting an account does

- Their account, their direct chats with bots, their memory, private documents and their place in rooms go.
- **Their messages stay** under their name, so conversations still make sense. Delete messages separately if needed.
- **Bots they made** become admin-managed.
- **The username can't be taken again**, so nobody can pose as them later.

## When someone is locked out

1. **Forgot password**, with a confirmed email: they use **Forgot password?** on the sign-in page.
2. **Forgot password**, no email: **New password**, and pass it on privately.
3. **Lost phone** (two-step sign-in): they can use a recovery code; if they have none, **Reset two-step**.
4. **Lost passkey device**: **Remove passkeys**.
5. **Too many wrong passwords**: sign-in is paused for a while, by itself. [[admin-lockout|Sign-in lockout]]

**Before resetting anything, confirm it's really them**: call them, or ask in person. Resetting sign-in for an impostor hands them the account.

## Privacy and security

- Admin accounts are the most valuable to an attacker: keep their number small and require passkeys or two-step sign-in for them.
- Removing someone from your organization: **Sign out** first, then **Delete** (or change their password if you need to keep the account for a while).
- Email addresses are seen only by the person and admins.

## Troubleshooting

- **The invitation email didn't arrive.** Check Admin → Email with **Send test**; ask them to check spam; or **Copy link** and send it yourself.
- **"That username is taken".** Usernames of deleted accounts can't be reused; choose another.
