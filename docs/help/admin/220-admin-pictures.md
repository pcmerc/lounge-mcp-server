---
id: admin-pictures
group: Media and documents
title: Image generators
---

**Admin → Image generators** (shown when the server runs with `-media-dir`) connects Stable Diffusion servers: **AUTOMATIC1111**, **Forge**, **reForge** or **SD.Next**, started with `--api --listen`. People then make pictures with `/image`, and bots with pictures turned on can send them.

{{shot:admin-pictures|Adding an image generator.}}

## Adding a generator

1. On the generator's machine, start it with `--api --listen` (and, ideally, a login: `--api-auth user:password`).
2. In the Lounge, press **Add generator**.
3. Give it a **name** and its **address** (e.g. `http://192.168.1.30:7860`), and the login if it has one.
4. The **Model** list fills from the server; pick the checkpoint. **↻ Refresh** picks up new checkpoints without restarting it.
5. Set the **defaults** (below), and save (asks for your password).

## Defaults

- **Size** (square size; landscape and portrait swap it), **steps**, **guidance**, **sampler**.
- **Words added to every prompt** (a house style) and **Always leave out** (e.g. `nsfw, text, watermark`).
- **More defaults**: scheduler, clip skip, VAE, hires fix, face restoration, tiling, and an SDXL refiner.

Empty means the server's own setting. People and bots can change seed, steps, guidance, sampler, scheduler, variation and hires fix per picture.

## LoRAs and embeddings

- People see the generator's **LoRAs** and **embeddings** by name in **More options**, and can add them to a picture's description or **Leave out**. Bot editors can add them to a bot's **Picture style** or **Leave out**.
- To use one for every picture, put it in **Words added to every prompt**, for example `<lora:add_detail:0.6>`.
- Copied new files onto the server? **↻ Refresh** rescans for LoRAs and embeddings as well as models.

## Using them

- Bots pick a generator in their **Pictures & video** settings.
- People choose one when they make a picture.
- **One generator per model** works best: switching models on the server is slow.
- Retype a generator's password when you change its address (a saved password is never sent to a new address).

## Privacy and security

- Generators usually have **no login** by default. Keep them on a private network, or start them with `--api-auth` and enter the login here.
- Prompts go to the generator; keep it on your network if prompts may be sensitive.
- Everyone who can make pictures sees the **names** of the generator's LoRAs and embeddings (never their file paths). Rename or remove any you don't want listed.
- Use **Always leave out** and your generator's own safety settings to keep pictures appropriate for your organization.
- Generated pictures are stored in the media folder and deleted with their messages.

## Troubleshooting

- **"Can't reach the generator".** It wasn't started with `--api --listen`, or a firewall blocks it.
- **Pictures are slow.** Several generators share one GPU, or the model keeps switching: one generator per model.
- **The model list is empty.** Press **↻ Refresh**; check the login.
