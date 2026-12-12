import re, glob, json, sys
SKIP_FILES = {'emoji.js','sw.js','recorder-worklet.js','help.js','codefmt.js','i18n.js'}
os_dir = '/home/claude/src/mcp-server/internal/web/static/'
strings, patterns = {}, {}
def ok(t):
    if len(t) < 2 or len(t) > 600: return False
    if not re.search(r'[A-Za-z]{2}', t): return False
    if re.match(r'^[a-z0-9_.\-/:#\[\]=>*+~ ,()"\'|^$]+$', t) and ' ' not in t.strip(): return False  # identifiers, selectors
    if re.match(r'^(https?:|/ui/|/static/|#|\.|\[|data-|aria-|M\d|<svg|<path|application/|image/|text/|lounge\.)', t): return False
    if re.search(r'[{};]\s*$', t) and ':' in t and ' ' not in t[:5]: return False
    if re.match(r'^[a-z-]+(\s+[a-z-]+)*$', t) and not re.search(r'\s', t): return False
    if re.match(r'^[a-z][a-z0-9-]*( [a-z][a-z0-9-]*)+$', t) and all(w in CLASSY for w in t.split()): return False
    if t.startswith(('btn', 'icon-', 'sect-', 'pick', 'msg-', 'dialog')): return False
    if re.search(r'\b(querySelector|=>|function|const |return )', t): return False
    return True
CLASSY = set('btn btn-quiet btn-primary btn-sm danger row stack stack-tight subtle notice warn grid-2 link-btn icon-btn pick-check mfa-row form-error form-note section-label sub fieldset dialog sheet compact pick who badge hidden spacer wrap'.split())
for f in sorted(glob.glob(os_dir+'*.js')) + [os_dir+'index.html']:
    name = f.split('/')[-1]
    if name in SKIP_FILES: continue
    s = open(f).read()
    if name == 'index.html':
        for m in re.finditer(r'>([^<>]*[A-Za-z][^<>]*)<', s):
            t = ' '.join(m.group(1).split())
            if t and ok(t): strings.setdefault(t, name)
        for m in re.finditer(r'(?:placeholder|title|aria-label|alt)="([^"]+)"', s):
            t = m.group(1)
            if ok(t): strings.setdefault(t, name)
        continue
    for m in re.finditer(r'"((?:[^"\\\n]|\\.)*)"|\'((?:[^\'\\\n]|\\.)*)\'|`((?:[^`\\]|\\.)*)`', s):
        if m.group(3) is not None:
            t = m.group(3)
            if '${' in t:
                # a pattern: ${...} become {0}, {1}
                parts = re.split(r'\$\{((?:[^{}]|\{[^{}]*\})*)\}', t)
                tmpl, n = '', 0
                for i, p in enumerate(parts):
                    if i % 2 == 0: tmpl += p
                    else: tmpl += '{%d}' % n; n += 1
                fixed = re.sub(r'\{\d+\}', '', tmpl)
                if re.search(r'[A-Za-z]{3,}', fixed) and ok(tmpl) and '<' not in tmpl and '\n' not in tmpl:
                    patterns.setdefault(tmpl, name)
                continue
        else:
            t = m.group(1) if m.group(1) is not None else m.group(2)
        if t is None: continue
        t = t.replace('\\"', '"').replace("\\'", "'").replace('\\n', '\n')
        if '\n' in t: continue
        if ok(t): strings.setdefault(t, name)
json.dump({'strings': strings, 'patterns': patterns}, open('/home/claude/i18n/extracted.json','w'), indent=0, ensure_ascii=False)
print(len(strings), sum(len(k) for k in strings), len(patterns), sum(len(k) for k in patterns))
