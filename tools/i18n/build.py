# Builds internal/web/static/i18n/<lang>.json from the translation tables
# here. Run: python3 tools/i18n/build.py
import json, re, glob, sys, html, os
HERE = os.path.dirname(os.path.abspath(__file__))
STATIC = os.path.join(HERE, '..', '..', 'internal', 'web', 'static', 'i18n')
items = json.load(open(HERE + '/items.json'))
rows = {}
def load(f, rows):
    for ln in open(f, encoding='utf-8'):
        ln = ln.rstrip('\n')
        if not ln: continue
        p = ln.split('\t')
        if len(p) != 5: sys.exit(f'{f}: bad row {ln[:80]!r}')
        rows[int(p[0])] = p[1:]
# Batch 2 (new.json, from the parser-based pass) continues the numbering.
base = len(items)
more = json.load(open(HERE + '/new.json'))
r2 = {}
load(HERE + '/t009.tsv', r2)
for f in sorted(glob.glob(HERE + '/t00[0-8].tsv')): load(f, rows)
for i, it in enumerate(more):
    if i not in r2: sys.exit(f'batch 2 missing {i}')
    rows[base + i] = r2[i]
items = items + more
missing = [i for i in range(len(items)) if i not in rows]
if missing: sys.exit(f'missing ids {missing[:20]}')
langs = ['es', 'fr', 'de', 'pt']
cat = {l: {'strings': {}, 'patterns': []} for l in langs}
norm = lambda t: ' '.join(html.unescape(t).split()) if re.search(r'&(amp|lt|gt|quot|#\d+);', t) else ' '.join(t.split())
ph = re.compile(r'\{\d+\}')
tok = re.compile(r'\{\{\w+\}\}')
errs = 0
for i, (kind, en) in enumerate(items):
    key = norm(en)
    for l, tr in zip(langs, rows[i]):
        tr = tr.strip()
        if re.search(r'&(amp|lt|gt|quot|#\d+);', tr): tr = html.unescape(tr)
        if tr == '-' or not tr: continue
        if '<' in tr and '<' not in key: print('angle', i, l, tr); errs += 1
        if kind == 's':
            if sorted(tok.findall(key)) != sorted(tok.findall(tr)): print('tokens', i, l, tr); errs += 1
            if ph.search(tr) and not ph.search(key): print('stray ph', i, l, tr); errs += 1
            cat[l]['strings'][key] = tr
        else:
            a, b = set(ph.findall(key)), set(ph.findall(tr))
            if not b <= a: print('ph', i, l, tr); errs += 1
            if len(ph.findall(tr)) != len(b): print('dup ph', i, l, tr); errs += 1
            cat[l]['patterns'].append([key, tr])
for ln in open(HERE + '/extra.tsv', encoding='utf-8'):
    p = ln.rstrip('\n').split('\t')
    if len(p) != 6: sys.exit('bad extra ' + ln)
    kind, en = p[0], norm(p[1])
    for l, tr in zip(langs, p[2:]):
        if kind == 's': cat[l]['strings'][en] = tr
        else:
            if not set(ph.findall(tr)) <= set(ph.findall(en)): sys.exit('extra ph ' + ln)
            cat[l]['patterns'].append([en, tr])
if errs: sys.exit(f'{errs} errors')
for l in langs:
    json.dump(cat[l], open(STATIC + f'/{l}.json', 'w', encoding='utf-8'), ensure_ascii=False, separators=(',', ':'))
    print(l, len(cat[l]['strings']), len(cat[l]['patterns']))
