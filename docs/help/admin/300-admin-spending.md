---
id: admin-spending
group: Media and documents
title: Spending and the document lab
---

Two features for people's own documents, both under **Settings** (on by default).

## Spending (Settings → Spending)

Each person can import their bank and card exports, statements, receipts and budgets, and see monthly spending by category, recurring bills and a forecast.

- Each person's spending is locked with **their own passphrase**. **Admins can't open it**, and neither can anyone with the database, the backups or the server's secret key.
- **A forgotten passphrase can't be recovered**: the person can only delete it all and start again. You can't reset it for them. Tell people to keep it in a password manager.
- While someone's spending is open, its key is in the server's memory (wiped after 15 minutes without use, on Lock and on sign-out). Keep the server itself safe.
- Statements and receipts are only read by the server, by **Document readers** on your network, or by a vision model that isn't on a cloud service, **even if Cloud models may read documents is on**. Category suggestions come only from bots whose model isn't on a cloud service.
- Deleting an account deletes its spending.

## Document lab (Settings → Document lab)

People compare ways of reading a document (the Lounge's reader and each document reader), test them with questions, and can use the best text in a bot's library they can change.

- Test files and comparisons are private to each person and kept **60 days** (up to 30 test files and 12 comparisons).
- Bots on a cloud service can answer or judge only when **Cloud models may read documents** is on.
- It's a good way to decide which document readers to keep.
