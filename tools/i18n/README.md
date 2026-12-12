# Interface languages

The Lounge's screens are written in English. `internal/web/static/i18n.js`
translates them in the browser from `internal/web/static/i18n/<lang>.json`
(Spanish, French, German, Portuguese (Brazil)). English is the default and
the fallback: anything missing from a catalog simply stays in English.

The catalogs are built from the tables here:

- `items.json` and `new.json`: the English strings found in the static files
  (`"s"`) and templates with holes (`"p"`, `${…}` written as `{0}`, `{1}`).
- `t000.tsv` … `t009.tsv`: one row per item, `id<TAB>es<TAB>fr<TAB>de<TAB>pt`.
  `-` means "not text, leave it" (CSS classes, code). Ids in `t009.tsv` count
  from 0 in `new.json`.
- `extra.tsv`: hand-added rows, `kind<TAB>English<TAB>es<TAB>fr<TAB>de<TAB>pt`.

Rebuild after changing a table:

    python3 tools/i18n/build.py

It checks that translations keep every `{{token}}` and use only the holes the
English has.

When you add new text to the interface, add a row for it to `extra.tsv`
(`s` for a plain string, `p` for a template), or run `lits.cjs` and
`newitems.py` to list what isn't covered yet. Write whole sentences in the
code, not sentences glued together from pieces: a translator can only
translate what's on screen as one piece of text. Plural endings glued to a
word (`file${n === 1 ? "" : "s"}`) are fine: in a translation, leave that
hole out and phrase it so it works for any number ("Files: {0}").

Help pages (`help.js`) and messages that come from the server stay in English
for now.
