---
id: admin-videos
group: Media and documents
title: Video generators
---

**Admin → Video generators** connects **ComfyUI**, usually on a machine with a big graphics card, so people can make clips with `/video` and **Animate** pictures.

## Setting it up

1. Put the model files in ComfyUI's model folders and start it with `--listen`.
2. In the Lounge, **Add** a generator: its **address**, and a password or token if it's behind a proxy.
3. Pick the **workflow**:
   - **LTX-Video**: fast.
   - **Wan 2.2 5B**: better quality, but takes minutes.
   - **Custom**: your own workflow exported from ComfyUI (API format).
4. Choose the **model files** (below).
5. Press **Check connection**. It shows the graphics card, missing nodes and the model files it found.
6. Save (asks for your password).

## Model files

- Every model setting is a drop-down of the files on the ComfyUI machine. The lists load when you open the editor, when the address or login changes, and when you come back to the window; press **↻ Refresh** after copying new files over. A file that isn't there shows as *not found*.
- **LoRAs**: up to 4, applied in order, each with a strength (1 = as trained).
- **Upscale model**: enlarges every frame (e.g. 4x-UltraSharp) to the size you set. Much slower and needs more memory.
- **Custom workflows** also get a latent upscale model, an audio encoder, CLIP vision and a ControlNet, each used where you put its placeholder (`{{audio_encoder}}`, …).

## Length

- **Usual length**: what a clip lasts when nobody asks for another.
- **Longest people can ask for**: caps requests (default 10 s, at most 20).
- Longer clips take longer and need more graphics memory; the time limit grows with the length. LTX-Video handles about 10 s well; Wan 2.2 5B is best at 5 s and drifts past that.

## Privacy and security

- **ComfyUI has no login of its own.** Anyone who can reach it can run workflows (and, through custom nodes, much more). Keep it on a trusted network, or behind a proxy with a password or token; the Lounge can send either.
- Only install custom nodes you trust: they're code running on that machine.
- Prompts and pictures to animate are sent to the ComfyUI machine.

## Troubleshooting

- **"Missing nodes".** Install them in ComfyUI (its Manager can), or choose a built-in workflow.
- **Out of memory.** Shorter clips, a smaller size, no upscaling, or a lighter workflow.
- **A model shows as not found.** Copy it into the right ComfyUI folder and press **↻ Refresh**.
