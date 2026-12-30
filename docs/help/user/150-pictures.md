---
id: pictures
group: Bots
title: Creating pictures
when: images
---

Make pictures from a description, or have a bot make one when you ask. Pictures are made by an image generator on your server's network.

## Creating a picture yourself

1. Press **+** in the message box and choose **Create a picture**, or type `/image` and a description (for example `/image a lighthouse at dusk, watercolour`) and press **Enter**.
2. **Describe the picture**: what's in it, the style, the light, the mood. More detail gives you more control: "A lighthouse on a cliff at night, stormy sea, warm light in the window, oil painting".
3. Choose a **Shape**: **Square**, **Portrait** or **Landscape**.
4. **Leave out** lists things you don't want, separated by commas: `text, watermark, extra fingers`.
5. If there's more than one, pick a **Generator**.
6. Press **Create picture**. It appears in the conversation when it's ready (usually seconds to a minute).

## More options

Open **More options** for finer control. Empty fields use the generator's defaults.

- **Seed**: the number that decides the picture's starting noise. The same seed with the same settings makes the same picture, so reusing a seed keeps a look while you change the description. **Last picture's** fills in the newest picture's seed; **🎲 Random** clears it.
- **Variation**: with a seed set, makes a close variation of that seed's picture: 0 is the same picture, 0.1 nearly the same, 0.6 quite different.
- **Steps**: how many refinement passes. More is slower and usually a little more detailed; the default is normally fine.
- **Guidance (CFG)**: how strictly it follows your description. Higher sticks closer to your words but can look harsh; lower is looser and more natural.
- **Sampler** and **Scheduler**: the method used to build the picture. Different ones give slightly different looks; leave them on **Generator default** unless you're experimenting.
- **Hires fix**: **On: render small, then upscale with detail**: sharper large pictures, slower.
- **LoRA** and **Embedding** (when the generator has some): add-ons for a style or a subject. Start typing a name and pick one from the list.
  - For a LoRA, set its **strength** (1 = as trained, lower = subtler) and press **Add**: it's added to your description as `<lora:name:strength>`. Adding the same LoRA again changes its strength.
  - An embedding is a trained word: **Add** puts it in your description; **Add to Leave out** puts a negative one (such as `easynegative`) in **Leave out**.
  - You can also type these into the description yourself.

## Asking a bot

Bots with pictures turned on send one when you ask ("send me a picture of…", "what do you look like?"), and some add pictures by themselves at good moments. Bots know each picture's seed too, so you can say "another one like that, but at night" or "same seed, now in winter".

## Working with a picture

Click a picture to see it large, with everything it was made with (prompt, seed, size, steps and so on). From there:
- **Download** saves it.
- **Same seed** makes a new picture with the same seed (and your new description, if you change it).
- **A variation** makes a close variation.
?videos - **Animate** turns it into a short video. [[videos|Videos]]

**Slideshow** at the top of the conversation plays every picture and video in it.

To share your own photos instead, see [[sharing|Sharing photos and documents]].

## Privacy and security

- Your description is sent to the image generator your admin set up (usually on your own network).
- Pictures are shared in the conversation like any message: everyone in it can see and download them.
- Generators can make mistakes and odd results; don't use generated pictures as evidence of anything real.
- Your admin may block certain subjects, and may limit how many pictures each person makes.

## Troubleshooting

- **"No pictures here yet" or no Create a picture option.** Pictures are off on your server, or no generator is set up.
- **It's taking a long time.** The generator may be busy with others' pictures; it's queued and will come.
- **The picture ignores part of my description.** Put the most important thing first, add it to **Leave out** if it's something unwanted, or raise **Guidance** a little.
- **A LoRA does nothing, or spoils the picture.** It has to be made for the generator's model (SD 1.5, SDXL and so on). Try a lower strength, or ask your admin which LoRAs suit the model.
- **No LoRA or Embedding in More options.** The generator has none, or doesn't list them; your admin can press **↻ Refresh** in the generator's settings after adding new ones.
- **Hands, text or faces look wrong.** Common for image models. Try another seed, add `extra fingers, text` to **Leave out**, or turn on **Hires fix**.
