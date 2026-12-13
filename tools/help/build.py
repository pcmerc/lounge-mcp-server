#!/usr/bin/env python3
"""Build the Lounge's help from docs/help.

Sources: one Markdown file per topic in docs/help/user (Help, for everyone)
and docs/help/admin (Admin help), ordered by file name. Each starts with:

    ---
    id: rooms
    group: Chatting
    title: Rooms and direct chats
    when: feeds            (Help only, optional: leave the topic out when off)
    ---

The body is light Markdown (the chat's): **bold**, *italic*, `code`, lists
(numbered too), > quotes, and in the help viewer:

    ## Heading / ### Smaller heading
    {{shot:name|What the picture shows}}   a screenshot (see below)
    [[topic-id|words]]                      a link to another topic
    ?feature some line                      kept only when that feature is on (Help)

Screenshots: tests/browser/run.cjs with HELPSHOTS=1 takes them from a test
server with made-up people and data. Help's go in internal/web/static/help/
(public, like Help itself); Admin help's go in internal/web/adminhelp-img/,
which the server embeds and gives only to admins (like Admin help itself).

Writes internal/web/static/help.js and internal/web/adminhelp.json, and
docs/manual/*.html for the PDF manuals (tools/help/pdf.cjs prints them).

    python3 tools/help/build.py
"""

import html
import json
import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
SRC = os.path.join(ROOT, "docs", "help")
USER_IMG = os.path.join(ROOT, "internal", "web", "static", "help")
ADMIN_IMG = os.path.join(ROOT, "internal", "web", "adminhelp-img")
FEATURES = {"images", "videos", "files", "web", "voice", "make_bots", "code", "console", "uploads", "previews",
            "semantic", "translation", "feeds", "memory", "shares", "doclab_on", "marks"}
NAME = re.compile(r"^[a-z0-9-]+$")
SHOT = re.compile(r"^\{\{shot:([a-z0-9-]+)\|([^}]+)\}\}\s*$")
LINK = re.compile(r"\[\[([a-z0-9-]+)\|([^\]]+)\]\]")


def load(kind):
    out = []
    folder = os.path.join(SRC, kind)
    for f in sorted(os.listdir(folder)):
        if not f.endswith(".md"):
            continue
        text = open(os.path.join(folder, f), encoding="utf-8").read()
        m = re.match(r"^---\n(.*?)\n---\n(.*)$", text, re.S)
        if not m:
            sys.exit(f"{kind}/{f}: no --- header")
        meta = {}
        for line in m.group(1).splitlines():
            k, _, v = line.partition(":")
            meta[k.strip()] = v.strip()
        for k in ("id", "group", "title"):
            if not meta.get(k):
                sys.exit(f"{kind}/{f}: no {k}")
        if not NAME.match(meta["id"]):
            sys.exit(f"{kind}/{f}: bad id {meta['id']!r}")
        out.append({"id": meta["id"], "group": meta["group"], "title": meta["title"], "when": meta.get("when", ""),
                    "body": m.group(2).strip(), "file": f})
    return out


def check(kind, secs, imgdir):
    ids = [s["id"] for s in secs]
    if len(ids) != len(set(ids)):
        sys.exit(f"{kind}: repeated topic ids")
    errors = []
    for s in secs:
        if s["when"] and (kind == "admin" or s["when"] not in FEATURES):
            errors.append(f"{s['file']}: when {s['when']!r}")
        for m in LINK.finditer(s["body"]):
            if m.group(1) not in ids:
                errors.append(f"{s['file']}: links to missing topic {m.group(1)!r}")
        for line in s["body"].splitlines():
            q = re.match(r"^\?([a-z_]+) ", line)
            if q and (kind == "admin" or q.group(1) not in FEATURES):
                errors.append(f"{s['file']}: unknown feature line ?{q.group(1)}")
            if "{{shot" in line:
                sm = SHOT.match(re.sub(r"^\?[a-z_]+ ", "", line))
                if not sm:
                    errors.append(f"{s['file']}: bad picture line {line!r}")
                elif not os.path.exists(os.path.join(imgdir, sm.group(1) + ".webp")) and not os.environ.get("HELP_NO_SHOTS"):
                    errors.append(f"{s['file']}: no picture {sm.group(1)}.webp")
        if kind == "user" and re.search(r"\badmin-[a-z]", s["body"]):
            errors.append(f"{s['file']}: mentions an admin topic id")
    if errors:
        sys.exit("\n".join(errors))


def js_string(s):
    return "`" + s.replace("\\", "\\\\").replace("`", "\\`").replace("${", "\\${") + "`"


def write_user(secs):
    lines = [
        "// Lounge help: how to use everything a person (not an admin) can do.",
        "//",
        "// GENERATED from docs/help/user/*.md by tools/help/build.py: edit those,",
        "// then run it. See that script for the format.",
        "",
        "export const HELP = [",
    ]
    for s in secs:
        head = f'  {{\n    id: "{s["id"]}", group: {json.dumps(s["group"])}, title: {json.dumps(s["title"])},'
        if s["when"]:
            head += f' when: "{s["when"]}",'
        lines.append(head)
        lines.append("    body: " + js_string(s["body"]) + ",")
        lines.append("  },")
    lines.append("];")
    open(os.path.join(ROOT, "internal", "web", "static", "help.js"), "w", encoding="utf-8").write("\n".join(lines) + "\n")


def write_admin(secs):
    data = [{"id": s["id"], "group": s["group"], "title": s["title"], "body": s["body"]} for s in secs]
    with open(os.path.join(ROOT, "internal", "web", "adminhelp.json"), "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")


# ---------------------------------------------------------------- manuals

def inline(t):
    t = html.escape(t, quote=False)
    t = re.sub(r"`([^`]+)`", r"<code>\1</code>", t)
    t = re.sub(r"\*\*(.+?)\*\*", r"<strong>\1</strong>", t)
    t = re.sub(r"(?<![\w*])\*(?!\s)(.+?)(?<!\s)\*(?![\w*])", r"<em>\1</em>", t)
    t = LINK.sub(lambda m: f'<a href="#{m.group(1)}">{m.group(2)}</a>', t)
    return t


def body_html(body, imgdir_rel):
    out, para, stack = [], [], []

    def close_lists(to=0):
        while len(stack) > to:
            out.append(f"</li></{stack.pop()[0]}>")

    def flush():
        if para:
            out.append("<p>" + inline(" ".join(para)) + "</p>")
            para.clear()

    for raw in body.splitlines():
        line = re.sub(r"^\?[a-z_]+ ", "", raw)
        if not line.strip():
            flush()
            close_lists()
            continue
        sm = SHOT.match(line)
        hm = re.match(r"^(#{2,3})\s+(.*)$", line)
        lm = re.match(r"^(\s*)([-*]|\d+\.)\s+(.*)$", line)
        if sm or hm:
            flush()
            close_lists()
            if sm:
                out.append(f'<figure><img src="{imgdir_rel}/{sm.group(1)}.webp" alt="{html.escape(sm.group(2))}">'
                           f"<figcaption>{inline(sm.group(2))}</figcaption></figure>")
            else:
                tag = "h3" if len(hm.group(1)) == 2 else "h4"
                out.append(f"<{tag}>{inline(hm.group(2))}</{tag}>")
            continue
        if lm:
            flush()
            depth = len(lm.group(1).replace("\t", "  ")) // 2 + 1
            kind = "ol" if lm.group(2)[0].isdigit() else "ul"
            if len(stack) < depth:
                while len(stack) < depth:
                    out.append(f"<{kind}><li>")
                    stack.append((kind,))
            else:
                close_lists(depth)
                out.append("</li><li>")
            out.append(inline(lm.group(3)))
            continue
        if line.startswith(">"):
            flush()
            close_lists()
            out.append("<blockquote>" + inline(line.lstrip("> ")) + "</blockquote>")
            continue
        if stack:
            out.append(" " + inline(line.strip()))
        else:
            para.append(line.strip())
    flush()
    close_lists()
    return "\n".join(out)


CSS = """
@page { size: Letter; margin: 18mm 16mm 20mm; }
body { font: 10.5pt/1.5 "DejaVu Sans", "Helvetica Neue", Arial, sans-serif; color: #1d2421; }
h1 { font-size: 26pt; margin: 0 0 4mm; }
section { break-before: page; }
h2.topic { font-size: 17pt; border-bottom: 2px solid #2f6b55; padding-bottom: 2mm; margin-top: 0; }
p.group { font-size: 10pt; font-weight: 700; color: #2f6b55; text-transform: uppercase; letter-spacing: .1em; margin: 0 0 1mm; }
h3 { font-size: 12.5pt; margin: 6mm 0 2mm; color: #23463a; break-after: avoid; }
h4 { font-size: 11pt; margin: 4mm 0 1mm; break-after: avoid; }
p, li { orphans: 3; widows: 3; }
code { font: 9.5pt "DejaVu Sans Mono", monospace; background: #eef2ef; padding: 0 3px; border-radius: 3px; }
blockquote { margin: 3mm 0; padding: 2mm 4mm; border-left: 3px solid #2f6b55; background: #f3f7f4; }
figure { margin: 4mm 0; break-inside: avoid; text-align: center; }
figure img { max-width: 100%; max-height: 120mm; border: 1px solid #cfdad4; border-radius: 6px; }
figcaption { font-size: 9pt; color: #5b6863; margin-top: 1.5mm; }
.cover { height: 230mm; display: flex; flex-direction: column; justify-content: center; }
.cover p { font-size: 12pt; color: #5b6863; }
.toc { break-before: page; }
.toc ul { columns: 2; column-gap: 10mm; padding-left: 0; list-style: none; }
.toc li { break-inside: avoid; margin-bottom: 1mm; }
.toc .g { font-weight: 700; margin: 3mm 0 1mm; color: #2f6b55; }
a { color: #23463a; text-decoration: none; }
.note { font-size: 9.5pt; color: #5b6863; }
"""


def write_manual(kind, secs, title, intro, version):
    os.makedirs(os.path.join(ROOT, "docs", "manual"), exist_ok=True)
    imgdir = "../../internal/web/static/help" if kind == "user" else "../../internal/web/adminhelp-img"
    toc, parts, group = [], [], None
    for s in secs:
        head = ""
        if s["group"] != group:
            group = s["group"]
            toc.append(f'<li class="g">{html.escape(group)}</li>')
            head = f'<p class="group">{html.escape(group)}</p>'
        toc.append(f'<li><a href="#{s["id"]}">{html.escape(s["title"])}</a></li>')
        parts.append(f'<section id="{s["id"]}">{head}<h2 class="topic">{html.escape(s["title"])}</h2>'
                     + body_html(s["body"], imgdir) + "</section>")
    doc = (f"<!doctype html><html lang=en><meta charset=utf-8><title>{html.escape(title)}</title><style>{CSS}</style>"
           f'<div class="cover"><h1>{html.escape(title)}</h1><p>{html.escape(intro)}</p>'
           f'<p class="note">Lounge {html.escape(version)}. Some features appear only when your server has them turned on.</p></div>'
           f'<nav class="toc"><h2>Contents</h2><p class="note">Click a title to go to it.</p><ul>{"".join(toc)}</ul></nav>' + "".join(parts) + "</html>")
    open(os.path.join(ROOT, "docs", "manual", f"lounge-{kind}-manual.html"), "w", encoding="utf-8").write(doc)


def latest_version():
    """The newest release tag (vX.Y.Z → X.Y.Z): versions come from git tags
    (see cmd/mcp-server/version.go). Without git or tags: dev."""
    try:
        out = subprocess.run(["git", "describe", "--tags", "--abbrev=0", "--match", "v[0-9]*"], cwd=ROOT,
                             capture_output=True, text=True, timeout=20).stdout.strip()
    except (OSError, subprocess.SubprocessError):
        out = ""
    m = re.fullmatch(r"v(\d+\.\d+\.\d+)", out)
    return m.group(1) if m else "dev"


def main():
    version = latest_version()
    user, admin = load("user"), load("admin")
    check("user", user, USER_IMG)
    check("admin", admin, ADMIN_IMG)
    write_user(user)
    write_admin(admin)
    write_manual("user", user, "Lounge user guide", "How to use the Lounge: chatting with people and bots, and everything else you can do.", version)
    write_manual("admin", admin, "Lounge admin guide", "How to set up, run and secure a Lounge server.", version)
    words = lambda secs: sum(len(s["body"].split()) for s in secs)
    print(f"help: {len(user)} topics, {words(user)} words; admin help: {len(admin)} topics, {words(admin)} words")


if __name__ == "__main__":
    main()
