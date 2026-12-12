---
id: admin-console
group: Bots and models
title: Code (chats with a model)
---

**Code** lets people chat straight with a model, in chats of their own, outside rooms and direct chats. They pick a model from a menu, can write their own instructions, and can give a chat a workspace (a code session). It's off until you turn it on.

{{shot:admin-console|Admin → Code.}}

## Setting it up (Admin → Code)

1. Tick **Turn on Code**, and choose **who can use it**: admins only, **admins and some groups**, or everyone.
2. **Models on offer**: pick a provider, type or choose a model, press **Add** (or **Add all** for every model that provider lists). Give each a **label** people will see ("Fast (local)", "Best (cloud)"). The first one is where new chats start; **↑** moves models up.
3. **Default instructions**: what the model is told when a chat has none of its own.
4. Save, and turn on **Settings → Code**.

## Good to know

- **Code chats are private to the person**: admins don't see them in their lists, and nobody else can be added.
- The model answers **as itself**, not as a bot: no persona, no auto replies, and people can read and change the instructions.
- Replies count towards the model's usage on the Dashboard like bots' do.
- A **workspace** is an ordinary code session, so **Admin → Code sessions** decides who may start one, and its limits apply. Web search in a chat needs **Admin → Web search**.
- Taking a model off the list, or someone off the list of who may use it, stops replies in their chats; the chats stay until they delete them (or their account is deleted).

## Privacy and security

- **Label cloud models clearly** ("… (cloud)"), so people choose local models for confidential code.
- People's memory and My documents can be used in Code chats, with the same local/cloud rules as elsewhere.
- Token limits on the providers apply; set them before offering expensive models to everyone.
