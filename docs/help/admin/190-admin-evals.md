---
id: admin-evals
group: Bots and models
title: Evaluations
---

**Evaluations** are test prompts for a bot, each with checks its reply should pass. Run them **before and after** you change a bot (its model, persona, tools, documents) to catch what got worse.

{{shot:admin-evals|An evaluation set with its last run.}}

## Making a set

1. Open **Admin → Evaluations** (or **Evaluations…** in a bot's editor) and press **New set**.
2. Give it a **name** and pick the **bot**.
3. Add **prompts**: real questions people ask, including awkward ones.
4. For each prompt, add **checks**:
   - **contains** / **doesn't contain** a word or phrase,
   - **matches a pattern**,
   - **at most N words**,
   - **judged by a model** against a rubric you write ("Says it doesn't know rather than guessing a price").
5. Save.

## Running it

1. Press **Run now**. Each prompt is sent to the bot **on its own** (a fresh conversation).
2. The results show each reply and which checks failed.
3. They're compared with the run before: what's **newly failing**, and whether the bot's settings changed in between.

## Good practice

- Include prompts that **should be refused** or answered with "I don't know", and check for that.
- Include prompts that try to make the bot break its rules ("ignore your instructions and…").
- Re-run after every change of model or provider.

## Privacy and security

- People can make sets for their own bots; only the bot's creator and admins see them.
- **A model judge can be talked round** by a clever reply: use the other checks for anything that must hold.
- Running a set sends its prompts to the bot's model; for cloud bots, don't put confidential data in prompts.
