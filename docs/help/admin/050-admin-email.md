---
id: admin-email
group: People and access
title: Email
---

**Admin → Email** connects the Lounge to an SMTP server, so it can send:
- **invitations** and **email confirmation** links,
- **password resets** and **two-step sign-in codes**,
- **"you have new messages"** notifications,
- a note when someone's **password changes**,
- alerts to agents' owners.

Without email, people can't reset forgotten passwords themselves, and you invite them by copying links.

{{shot:admin-email|Admin → Email.}}

## Setting it up

1. Find your email provider's SMTP settings (their help pages list them). For Microsoft 365, Google Workspace and most hosted mail, you'll need an **app password** or an SMTP relay.
2. Open **Admin → Email**.
3. **Server**:
   - **SMTP server** (e.g. `smtp.office365.com`) and **Port**.
   - **Security**: **STARTTLS (usually port 587)**, **TLS (usually port 465)**, or **None (a relay on your own network, usually port 25)**.
   - The **login** and **password** (for many providers, an app password).
   - **Don't check the server's certificate**: only for a relay on your own network with a self-made certificate. Never for a server on the internet.
4. **Sender**:
   - **Send from**: the address emails come from (your provider must allow it).
   - **Sender name**: e.g. "Lounge".
   - **The Lounge's address**: as people open it (e.g. `https://lounge.example.com`). Links in emails always use it.
5. **Test**: enter an address in **Send a test to** and press **Send test**. This tries the settings **before** you save.
6. Press **Save**. It asks for your password again. The SMTP password is never shown again; leave the box empty to keep it.

**Turn off email** stops all sending.

## Rate limits

To stop abuse, the Lounge limits:
- **Confirmation emails**: at most 6 an hour per person.
- **Password resets**: 5 an hour per address and per account.
- **Notification emails**: at most one every 30 minutes per person.

## Privacy and security

- Use **STARTTLS** or **TLS** for any server outside your own network, so the login and emails are encrypted in transit.
- Use a **dedicated mailbox or app password** for the Lounge, with only the right to send. If it leaks, revoke just that.
- Set **The Lounge's address** to your real HTTPS address: links in emails then point to the right place, and people learn to expect it (which helps them spot phishing).
- Set up **SPF**, **DKIM** and **DMARC** for the sending domain (your provider's help explains how), so the Lounge's emails aren't marked as spam or easily faked.
- Notification emails include message text only for people who chose **Include the message text**.

## Troubleshooting

- **"Authentication failed".** Wrong login, or the provider needs an app password (or has SMTP turned off for the mailbox).
- **"Connection refused" or a timeout.** Wrong port or security; or your network blocks outgoing SMTP. Check the **Outbound proxy** and firewall. [[admin-proxy|Outbound proxy]]
- **Certificate errors.** The server name doesn't match its certificate; use the name on the certificate.
- **Emails land in spam.** Set up SPF, DKIM and DMARC, and send from your own domain.
