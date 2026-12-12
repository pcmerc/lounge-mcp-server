---
id: admin-activity
group: People and access
title: Activity, devices and push
---

**Admin → Activity** is the Lounge's security log: who signed in (and who failed to, and lockouts), signed out, changed passwords or email, and every change to accounts, settings, providers, MCP servers, bots, publications and backups, with the time, address, browser and whether it worked. **Messages, passwords and keys are never in it.**

{{shot:admin-activity|Admin → Activity, showing only what failed.}}

## Using it

1. Open **Admin → Activity**. It asks for your password again (it shows where people sign in from).
2. **Search** for a word (a username, an address, a setting).
3. **Filter by person**.
4. Tick **Only what failed** to spot password guessing, refused sign-ins and failed changes.

## What to look for

- **Many failed sign-ins** for one account, or from one address: someone guessing passwords. The lockout slows them down; consider blocking the address at your firewall.
- **Sign-ins from unusual places** for an account: ask the person.
- **Changes to providers, MCP servers, admins or backups** you didn't make.
- **Single sign-on refusals**: misconfigured groups or domains.

## Where it's kept

It's the file `activity.jsonl` in the data folder. `-activity-log` moves it; `-activity-log off` turns it off (not recommended). It's rotated at 10 MB, with three old files kept. Back up or forward it to your log system if you need to keep it longer.

## Devices

- Each person sees **Where you're signed in** in their profile and can sign any device out.
- Under **Users**, admins can sign out all of a person's devices.
- Unused devices drop off after **15 days**; a password change signs out all others.

## Push notifications

Push needs HTTPS. People turn it on per device in their profile (on iPhone, only from the home-screen app). `-push-contact` sets the contact address that push services (Google, Apple, Mozilla) receive with each message; set it to an address you read.

## Privacy and security

- The log holds IP addresses and browser details: personal data in many places. Keep it only as long as you need, and limit who can read the data folder.
- Don't turn the log off: it's how you find out about attacks after the fact.
