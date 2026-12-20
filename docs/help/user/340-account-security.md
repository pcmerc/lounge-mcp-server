---
id: account-security
group: You
title: Passkeys and two-step sign-in
---

Keep your account safe: a confirmed email address for password resets, a strong password, a **passkey**, **two-step sign-in**, and a check of **where you're signed in**. Passkeys, two-step sign-in and devices are in **Your profile → Sign-in & security**; your email address is under **Your profile → Notifications**; **Change password** is at the bottom of Your profile.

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
- **"This browser won't use passkeys at this address".** Open the Lounge by its name over `https://`.
