---
id: doclab
group: Bots
title: The document lab
when: doclab_on
---

The **Document lab** (sidebar, under Bots) shows how well a document's text comes out, every way the server can read it, and which way answers questions best. Use it when a bot gives poor answers about a document: often the problem is that the text was read badly (a scan, a complex table, two columns).

{{shot:doclab-compare|Comparing the ways a document can be read.}}

## Test files and comparisons

1. Open **Document lab** and press **Add test files** (or **From a network share**). Test files stay **in your lab only**; they don't go into any bot's library unless you choose. Or press **Compare** next to a document in a bot's **Report card**.
2. Press **Compare**. The document is read every way:
   - **Automatic**: what the Lounge does with it now,
   - **the Lounge's own reader**,
   - each **document reader** your admin set up (Docling, Tika, a vision model…).
3. Each way gets a **grade**, the pages and characters it read, and how long it took.
4. **Page by page** puts two ways side by side with the page's picture: words only on the left are marked red, words only on the right green.

## Testing with questions

1. Add questions whose answers are in the document, each with the **expected answer** as it's written there (an amount, a date, a name).
2. Or press **Draft questions**: a bot suggests some from the best text. Check each one and tick **Approved**; only approved questions are asked.
3. Choose a bot and press **Ask the questions**. Each way's text is searched the way a bot searches its library, and the bot answers from what it finds.
4. An answer counts as right when **the expected answer appears** in it, and/or when **a model judges** it right. Click a ✓ or ✗ to see the answer and why.

## Using the best one

- For a library document: **Use this** replaces its text with that way's text.
- For a test file: **Add to library** puts it in a bot's library you can change, with that text.

## Privacy and security

- Your lab is yours alone. It keeps up to **30 test files** and the **12 newest comparisons**, for **60 days**.
- A bot on a cloud service can only answer or judge if your admin lets cloud models read documents: the document's text goes to it.
- Document readers your admin set up may run on other machines on your network; the document is sent to them to be read.

## Troubleshooting

- **Every way scores poorly.** The document may be a low-quality scan; try a better copy, or ask your admin for a reader that handles scans (OCR or a vision model).
- **Questions fail although the text looks right.** Make the expected answer exactly as written in the document, or use the model judge.
