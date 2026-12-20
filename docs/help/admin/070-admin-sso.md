---
id: admin-sso
group: People and access
title: Single sign-on
---

Let people sign in with your organization's accounts (Microsoft Entra ID, Google Workspace, Okta, Keycloak, and any OpenID Connect provider): **Admin → Single sign-on**. People then use one account, your organization's password rules and two-step sign-in apply, and leavers lose access when you disable them there.

{{shot:admin-sso|Admin → Single sign-on.}}

## Setting it up

**At your provider:**
1. Register the Lounge as a **web app** (OpenID Connect).
2. Give it the **Redirect address** shown in the Lounge's window.
3. Copy its **client ID** and **client secret**.

**In the Lounge, Provider:**
1. Tick **Turn on single sign-on**.
2. Fill in the button's text ("Sign in with Contoso").
3. Enter the **Issuer**:
   - Entra ID: `https://login.microsoftonline.com/<tenant id>/v2.0`
   - Google: `https://accounts.google.com`
   - Others: your provider's issuer URL.
4. Enter the **client ID** and **secret**.
5. Press **Check the provider** to make sure the Lounge can read its settings.
6. Tick **The provider is on this network** only for a provider on your own network (Keycloak in your office, say).

**Accounts:**
- The **email domains** whose people may sign in (e.g. `contoso.com`). The first time someone does, they get a new account, or the one that already has their **confirmed** address.
- **Admin accounts are never linked automatically**, so a provider account can't take over an admin.
- **Trust the provider's addresses** is for Entra ID, which doesn't say whether an address is confirmed. Such addresses can make new accounts but never take over an existing one.

**Groups:**
- Map groups at the provider to Lounge groups. People join and leave the mapped Lounge groups at each sign-in; other groups aren't touched.
- **The provider never makes anyone an admin.**

**Sign-in rules:**
- **Require single sign-on**, once everyone has signed in with it. Then only admins can sign in with a password or passkey (so you can get in if the provider is down), and sign-ups, password resets and invitations stop.

Save. It asks for your password again. The client secret is never shown again; leave the box empty to keep it.

## Rolling it out

1. Set it up, but don't require it.
2. Ask a few people to try **Sign in with single sign-on**. Their existing account is linked if its email is confirmed and in your domains.
3. Check **Activity** for refusals.
4. When everyone has signed in that way, tick **Require single sign-on**.

## Privacy and security

- Every sign-in, and every refusal, is in **Activity**.
- **Leavers**: someone disabled at your provider can't sign in again, but browsers already signed in stay signed in (and their API tokens keep working) until you **Sign out** their devices under **Users**. Do both when someone leaves.
- Keep **at least one admin with a password and passkey** so you can get in if the provider fails.
- Limit **email domains** to your own; never add public domains like gmail.com.

## Troubleshooting

- **"Check the provider" fails.** Wrong issuer, or the Lounge can't reach it (check the **Outbound proxy**).
- **"Redirect URI mismatch" at the provider.** Copy the redirect address exactly, including `https://`.
- **Someone gets a new, empty account instead of theirs.** Their existing account's email wasn't confirmed, or was different. Delete the new one, confirm their address under **Users**, and sign in again.
