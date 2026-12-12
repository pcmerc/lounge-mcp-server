import json, re
src = open('/home/claude/i18n/extract.py').read()
ns = {}
exec(src.split("for f in sorted")[0].replace("os_dir =", "_x ="), ns)  # ok() and CLASSY
ok = ns['ok']
norm = lambda t: ' '.join(t.split())
have = {norm(t) for _, t in json.load(open('items.json'))}
d = json.load(open('lits.json'))
new = []
seen = set()
for t in d['strings']:
    if '\n' in t: continue
    k = norm(t)
    if k in have or k in seen or not ok(t): continue
    seen.add(k); new.append(['s', k])
for t in d['patterns']:
    if '\n' in t or '<' in t: continue
    fixed = re.sub(r'\{\d+\}', '', t)
    k = norm(t)
    if not re.search(r'[A-Za-z]{3,}', fixed) or not ok(t) or k in have or k in seen: continue
    seen.add(k); new.append(['p', k])
json.dump(new, open('new.json', 'w'), ensure_ascii=False)
with open('new.txt', 'w') as f:
    for i, (kind, t) in enumerate(new): f.write(f'{i}\t{kind}\t{t}\n')
print(len(new), sum(1 for x in new if x[0]=='s'))
