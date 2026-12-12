#!/usr/bin/env python3
"""towebp.py IN.png OUT.webp: a help screenshot as a compact WebP, at most
1280 pixels wide (used by tests/browser/helpshots.cjs)."""

import sys

from PIL import Image

src, dst = sys.argv[1], sys.argv[2]
im = Image.open(src).convert("RGB")
if im.width > 1280:
    im = im.resize((1280, round(im.height * 1280 / im.width)), Image.LANCZOS)
im.save(dst, "WEBP", quality=80, method=6)
