---
id: spending
group: You
title: Spending
---

**Spending** (in the sidebar) shows where your money goes: monthly totals by category, your recurring bills and income, and a forecast of the next three months next to your budget. It's private to you, locked with a passphrase only you know.

## Setting it up (once)

1. Open **Spending** in the sidebar.
2. Choose a **passphrase** of 10 characters or more (a few unrelated words is easiest to remember), and type it again.
3. Everything you add is locked with it. **Not even the server's admins can open it.**

**A forgotten passphrase can't be recovered.** Store it in a password manager. The only way back without it is **Forgot it? → Delete everything**, and starting again.

## Importing transactions

1. Download a statement or export from your bank or card. **CSV** or **Excel** exports and **OFX/QFX** downloads work best; **statement PDFs** and **receipts or invoices** (PDFs or photos) work too.
2. In Spending, press **Import** and choose the file. Optionally give it an **account** name ("Visa", "Joint checking").
3. **Check what was found** before adding it:
   - for a spreadsheet: which columns hold the **date**, **description** and **amount** (or **money out** and **money in**), and whether dates are **month first** or **day first**;
   - on most card statements purchases are shown as positive amounts: tick the box to count them as **money out**.
4. Confirm. Transactions already there are left out, so importing an overlapping export is safe.

**Undo** under **Imported** removes everything one file added.

## Budget

Under **Settings**, type each category's monthly amount, or import a sheet with your categories and monthly amounts.

## Categories

- **Rules** sort transactions first: "safeway" → Groceries. Sorting one by hand with **Remember for the same merchant** adds a rule for next time.
- **A bot that suggests categories** (choose it under **Settings**; only bots whose model is on your own network are offered) sorts the rest. The ones it isn't sure about are marked **Needs you**: check them, or press ✓ when the suggestion is right.
- **Transactions** lists everything: filter by month, category or words, and **download as CSV**.

## The forecast

- Bills and income that come **on a schedule** (three months in a row, or two years running) are projected when they're due.
- Everything else uses each category's **average over your last six months**, blended with the same month last year when there is one, to catch holidays and yearly bills.
- Your **budget** sits beside each category, with how far over or under the forecast is.

## Locking

It locks itself after **15 minutes** without use, when you press **Lock**, and when you sign out. **Settings → Change passphrase** changes the passphrase.

## Privacy and security

- Everything is encrypted with your passphrase; admins and backups can't read it.
- Statements and receipts are **only read on the server or by models on its own network, never by a cloud service**.
- **The files themselves aren't kept**: only the transactions, after you've checked them.
- **Bots can't see any of it.**
- On a shared computer, press **Lock** when you're done.

## Troubleshooting

- **Amounts have the wrong sign.** Tick (or untick) the box that counts positive amounts as money out, and import again (duplicates are skipped, so **Undo** the bad import first).
- **Dates are wrong** (3 April shows as 4 March). Choose **day first** or **month first** to match your bank.
- **A PDF statement found nothing.** Some statements are scans or unusual layouts; use your bank's CSV or OFX export instead.
- **I forgot my passphrase.** It can't be recovered: **Forgot it? → Delete everything** and import again.
