#!/usr/bin/env bash
# Denetim kaydı: sayfalama, süzgeçler, IP sütunu, CSV dışa aktarma, token erişimi. Konteynerde (test/deploy-container.sh sonrası) çalıştırılır.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
rm -f cj
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }

echo "=== eski istemci: parametresiz dizi"
ok "legacy dizi <=100" "$(api $B/api/v1/audit | J "'ok' if isinstance(d,list) and 0<len(d)<=100 else d")" ok

echo "=== IP kaydi: giris ve islem"
api -X POST -d '{"name":"e2e-audit-tok","scope":"read"}' $B/api/v1/tokens >/tmp/tok.json
TID=$(J "d['info']['id']" </tmp/tok.json); TK=$(J "d['token']" </tmp/tok.json)
ok "login IP dolu" "$(api "$B/api/v1/audit?action=login&per_page=1" | J "'ok' if d['items'][0]['ip'] else d")" ok
ok "token.create IP dolu" "$(api "$B/api/v1/audit?action=token.create&per_page=1" | J "'ok' if d['items'][0]['ip'] else d")" ok
MYIP=$(api "$B/api/v1/audit?action=login&per_page=1" | J "d['items'][0]['ip']")

echo "=== sayfalama"
TOTAL=$(api "$B/api/v1/audit?per_page=5" | J "d['total']")
PAGES=$(api "$B/api/v1/audit?per_page=5" | J "d['pages']")
ok "sayfa sayisi" "$PAGES" "$(( (TOTAL + 4) / 5 ))"
ok "sayfa1/2 cakismaz" "$(python3 - <<PY
import json,subprocess
def get(p):
    return json.loads(subprocess.check_output("curl $CO -s -b cj '$B/api/v1/audit?per_page=3&page=%d'"%p,shell=True))
a,b=get(1),get(2)
ia=[x['id'] for x in a['items']]; ib=[x['id'] for x in b['items']]
print('ok' if len(ia)==3 and not set(ia)&set(ib) and min(ia)>max(ib) else (ia,ib))
PY
)" ok

echo "=== suzgecler"
ok "actor=admin" "$(api "$B/api/v1/audit?actor=admin&per_page=500" | J "'ok' if d['total']>0 and all(x['actor']=='admin' for x in d['items']) else d['total']")" ok
ok "action=token.* onek" "$(api "$B/api/v1/audit?action=token.*&per_page=500" | J "'ok' if d['total']>0 and all(x['action'].startswith('token.') for x in d['items']) else d['total']")" ok
ok "ip=$MYIP" "$(api "$B/api/v1/audit?ip=$MYIP&per_page=500" | J "'ok' if d['total']>0 and all(x['ip']=='$MYIP' for x in d['items']) else d['total']")" ok
ok "status=failed" "$(api "$B/api/v1/audit?status=failed&per_page=500" | J "'ok' if all(x['action'].endswith('.failed') for x in d['items']) else d")" ok
ok "status=ok" "$(api "$B/api/v1/audit?status=ok&per_page=500" | J "'ok' if d['items'] and not any(x['action'].endswith('.failed') for x in d['items']) else d['total']")" ok
ok "tarih gelecegi bos" "$(api "$B/api/v1/audit?from=2099-01-01&per_page=1" | J "d['total']")" 0
ok "tarih bugun dolu" "$(api "$B/api/v1/audit?from=$(date -u +%F)&to=$(date -u +%F)&per_page=1" | J "'ok' if d['total']>0 else d")" ok
ok "q aramasi" "$(api "$B/api/v1/audit?q=e2e-audit-tok&per_page=50" | J "'ok' if d['total']>=1 else d")" ok
ok "facets" "$(api "$B/api/v1/audit?facets=1&per_page=1" | J "'ok' if 'admin' in d['facets']['actors'] and 'login' in d['facets']['actions'] and '$MYIP' in d['facets']['ips'] else d['facets']")" ok

echo "=== girdi dogrulama (400)"
for q in "page=0" "per_page=501" "status=x" "ip=1.2.3" "from=dun" "from=2030-01-02&to=2030-01-01" "order=x" "format=xml"; do
  ok "400 $q" "$(curl $CO -s -o /dev/null -w '%{http_code}' -b cj "$B/api/v1/audit?$q")" 400
done
ok "enjeksiyon bos" "$(api "$B/api/v1/audit?actor=x%27%20OR%201%3D1%20--&per_page=5" | J "d['total']")" 0

echo "=== CSV"
curl $CO -s -D /tmp/h.txt -b cj "$B/api/v1/audit?format=csv&actor=admin" -o /tmp/a.csv
ok "csv content-type" "$(grep -ic '^content-type: text/csv' /tmp/h.txt)" 1
ok "csv attachment" "$(grep -ic '^content-disposition: attachment' /tmp/h.txt)" 1
ok "csv gecerli" "$(python3 - <<'PY'
import csv
r=list(csv.reader(open('/tmp/a.csv',encoding='utf-8')))
print('ok' if r[0]==['id','zaman_utc','kullanici','islem','durum','ip','ayrinti'] and len(r)>1 and all(x[2]=='admin' for x in r[1:]) else r[:2])
PY
)" ok
ok "export denetlendi" "$(api "$B/api/v1/audit?action=audit.export&per_page=1" | J "'ok' if d['total']>=1 and 'actor=admin' in d['items'][0]['detail'] else d")" ok

echo "=== token erisimi"
tk() { curl $CO -s -m 60 -H "Authorization: Bearer $TK" "$@"; }
ok "read token (tum yetki) csv" "$(tk -o /dev/null -w '%{http_code}' "$B/api/v1/audit?format=csv")" 200
ok "anonim 401" "$(curl $CO -s -o /dev/null -w '%{http_code}' "$B/api/v1/audit?format=csv")" 401
WP=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='wp.localhost'),0)")
if [ "$WP" != 0 ]; then
  R=$(api -X POST -d "{\"name\":\"e2e-audit-site\",\"scope\":\"full\",\"sites\":[$WP]}" $B/api/v1/tokens)
  ST=$(echo "$R" | J "d['token']"); SID=$(echo "$R" | J "d['info']['id']")
  ok "siteye kisitli token 403" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $ST" "$B/api/v1/audit?format=csv")" 403
  api -X DELETE $B/api/v1/tokens/$SID >/dev/null
else echo "SKIP siteye kisitli token (wp.localhost yok)"; fi
ok "token IP kaydi" "$(tk -o /dev/null "$B/api/v1/audit"; api "$B/api/v1/audit?q=token.create&per_page=1" | J "'ok' if d['items'][0]['ip'] else d")" ok

echo "=== SPA: ekran paketlenmis mi"
JS=$(curl $CO -s $B/ | grep -o '/_next/static/chunks/[^"]*\.js' | sort -u)
FOUND=0; for f in $JS; do curl $CO -s "$B$f" | grep -q 'CSV olarak indir' && FOUND=1; done
ok "denetim ekrani pakette" "$FOUND" 1

echo "=== temizlik"
api -X DELETE $B/api/v1/tokens/$TID >/dev/null
echo "BASARISIZ: $FAIL"
exit $FAIL
