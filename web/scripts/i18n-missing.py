#!/usr/bin/env python3
"""Lists Turkish UI strings that have no English translation yet.

Run from web/app:   python3 ../scripts/i18n-missing.py page.js sitepage.js wizard.js
It mimics the runtime lookup in i18n.js (exact match on the trimmed text, then fragments of 8+
characters). Strings that only differ by a leading/trailing space or that are code (CSS, URLs, shell
commands) show up as false positives; judge each one. Add translations to en.json (keys are the
Turkish source text; keep \\n escapes as in the source).
"""
import re, json, sys
en = json.load(open('en.json'))
un = lambda s: s.replace('\\n','\n').replace('\\"','"').replace('\\\\','\\')
exact = {un(k): un(v) for k, v in en.items()}
frags = sorted([(k, v) for k, v in exact.items() if len(k.strip()) >= 8], key=lambda kv: -len(kv[0]))
def tr(t):
    m = re.match(r'^(\s*)([\s\S]*?)(\s*)$', t)
    if m.group(2) in exact: return t
    out = t
    for k, v in frags:
        if k in out: out = out.replace(k, v)
    return out if out != t else None
TR = re.compile(r'[çğıöşüÇĞİÖŞÜ]')
def strings(src):
    for m in re.finditer(r'"((?:[^"\\\n]|\\.)*)"|\'((?:[^\'\\\n]|\\.)*)\'|`((?:[^`\\]|\\.)*)`', src):
        yield m.group(1) or m.group(2) or m.group(3) or ''
    for m in re.finditer(r'>([^<>{}\n][^<>{}]*)<', src):
        yield m.group(1)
for f in sys.argv[1:]:
    src = open(f).read()
    seen = set(); miss = []
    for s in strings(src):
        s = un(s).strip()
        if not s or s in seen: continue
        seen.add(s)
        if not re.search(r'[A-Za-zçğıöşüÇĞİÖŞÜ]', s): continue
        if re.fullmatch(r'[\w./:#\-\[\]${}()?=&,%+*!<>|; ]*', s) and not TR.search(s) and ' ' not in s and not s[0].isupper(): continue
        if tr(s) is None and (TR.search(s) or ' ' in s or s[0].isupper()):
            miss.append(s)
    print('###', f, len(miss))
    for s in miss: print(json.dumps(s, ensure_ascii=False))
