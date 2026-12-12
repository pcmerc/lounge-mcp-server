---
id: admin-data
group: Privacy and security
title: Data controls: retention, legal holds and exports
---

**Admin → Data controls** sets how long things are kept, puts data on legal hold, and exports what the Lounge keeps about a person. Changes ask for your password again and are recorded in **Activity**.

{{shot:admin-data|Admin → Data controls.}}

## Retention

- **Keep messages for**: in every conversation, from 30 days to 7 years, or for good. A room's own auto-delete can be shorter, never longer. Older messages go **within the hour**, with their files, except where a legal hold applies, and bots' summaries of them are dropped. **Backups keep what they had until they're replaced.**
- **Keep the activity log for**: trims sign-ins and admin changes older than that.
- **Keep people's memory for**: deletes memory notes nobody changed for that long (off by default).

**Before shortening retention**, check your organization's record-keeping obligations: deleted messages can't be brought back (except from backups, until those expire too).

## Legal holds

When you must preserve data (a dispute, an investigation):

1. Press **Place a hold**.
2. Name the **Matter** ("Smith v. Example") and add a **Note** (why, who asked, a case number).
3. Choose what it covers: **A person (every conversation they're in)**, or **A conversation** (find it by title or who's in it).
4. Press **Place the hold**.

While a hold is on:
- nothing it covers is deleted by retention or auto-delete;
- messages people delete or edit **stay in the hold's archive** (with their files);
- the conversation and the person's account **can't be deleted**;
- **people aren't told** about the hold.

**Export** downloads everything the hold covers, including what was deleted or edited. **Release** ends it and deletes what only it kept.

## Exports for a person

**Download their data** gives everything the Lounge keeps about a person (for a data access request). It's recorded in Activity. To erase it, delete their account under **Users** (not possible while a hold is on them; their messages stay unless you delete them too).

## Privacy and security

- Legal holds and exports contain everything; handle the downloaded files as confidential, and delete them when no longer needed.
- Encrypted messages are held and exported only as scrambled text: the server can't read them.
- Holds are visible only to admins; keep their names neutral.
