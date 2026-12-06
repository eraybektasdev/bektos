#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Tarama raporu özeti: GET /security/scans, toplu tarama
# (tüm WordPress siteleri sırayla POST /sites/{id}/scan), askıdaki site, yetki sınırları.
# Gerekli: en az bir WordPress sitesi (wp.localhost) ve bir statik site (app.localhost). Çıktı: e2e-scanreport.out
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 300 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
S=$B/api/v1/security/scans
WP=$(api $B/api/v1/sites | J "' '.join(str(x['id']) for x in d if x['kind']=='wordpress')")
echo "WordPress site id'leri: $WP"
echo "=== 1) özet yalnızca WordPress siteleri listeler (statik site yok)"
api $S | J "(len(d['sites']), sorted(s['domain'] for s in d['sites']), 'app.localhost' in [s['domain'] for s in d['sites']])"
echo "=== 2) toplu tarama: her WordPress sitesi için POST /sites/{id}/scan"
for id in $WP; do
  printf '%s -> ' "$id"; api -X POST -d '{}' $B/api/v1/sites/$id/scan | J "d.get('error') or (d['domain'], d['score'], len(d['findings']))"
done
echo "=== 3) özet: hepsi scanned, sayılar rapordakiyle tutarlı, ayrıntı yok"
api $S > ov.json
python3 - <<'PY'
import json
d = json.load(open('ov.json'))
ok = all(s['scanned'] and s['at'] for s in d['sites'])
print('hepsi taranmış:', ok, 'toplam:', d['totals'])
print('ayrıntı sızıntısı yok:', '"fix"' not in open('ov.json').read())
PY
FIRST=$(echo $WP | cut -d' ' -f1)
api $B/api/v1/sites/$FIRST/scan > one.json
python3 - <<'PY'
import json
r = json.load(open('one.json')); d = json.load(open('ov.json'))
s = [x for x in d['sites'] if x['domain'] == r['domain']][0]
c = {}
for f in r['findings']: c[f['severity']] = c.get(f['severity'], 0) + 1
print('özet = rapor:', s['findings'] == len(r['findings']) and s['score'] == r['score'] and all(s['counts'].get(k, 0) == v for k, v in c.items()))
PY
echo "=== 3b) yüklemelerde PHP dosyası: kritik bulgu özete yansır, dosya silinince kaybolur"
D=$(api $B/api/v1/sites | J "[x['domain'] for x in d if x['id']==$FIRST][0]")
OWN=$(stat -c %U /srv/sites/$D/public)
runuser -u "$OWN" -- mkdir -p /srv/sites/$D/public/wp-content/uploads/e2e
runuser -u "$OWN" -- sh -c "echo '<?php echo 1;' > /srv/sites/$D/public/wp-content/uploads/e2e/shell.php"
api -X POST -d '{}' $B/api/v1/sites/$FIRST/scan | J "d.get('error') or (len(d['findings']), d['findings'][0]['severity'], d['findings'][0]['kind'])"
api $S | J "[(s['counts']['critical'], s['findings'], s['score']<100) for s in d['sites'] if s['site_id']==$FIRST][0]"
rm -rf /srv/sites/$D/public/wp-content/uploads/e2e
api -X POST -d '{}' $B/api/v1/sites/$FIRST/scan | J "d.get('error') or len(d['findings'])"
api $S | J "[(s['counts']['critical'], s['findings']) for s in d['sites'] if s['site_id']==$FIRST][0]"
echo "=== 4) askıdaki site taranabilir mi (davranış)"
api -X POST -d '{"reason":"tarama deneme"}' $B/api/v1/sites/$FIRST/suspend | J "d.get('error') or d['site']['status']"
api -X POST -d '{}' $B/api/v1/sites/$FIRST/scan | J "d.get('error') or ('tarandı', d['score'])"
api $S | J "[(s['domain'], s['status'], s['scanned']) for s in d['sites'] if s['site_id']==$FIRST]"
api -X POST -d '{}' $B/api/v1/sites/$FIRST/resume | J "d.get('error') or d['site']['status']"
echo "=== 5) statik siteye tarama 400; yetkisiz özet 401"
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='app.localhost')")
api -o /dev/null -w '%{http_code}\n' -X POST -d '{}' $B/api/v1/sites/$SID/scan
curl $CO -s -o /dev/null -w '%{http_code}\n' $S
echo "=== 6) token kapsamları: salt okunur 200, site kısıtlı 403, güvenlik izni olmayan özel 403"
tok() { api -X POST -d "$1" $B/api/v1/tokens | J "d['token']"; }
TR=$(tok '{"name":"e2e-okur","scope":"read"}')
TS=$(tok "{\"name\":\"e2e-kisitli\",\"scope\":\"full\",\"sites\":[$FIRST]}")
TC=$(tok '{"name":"e2e-ozel","scope":"custom","perms":{"sites":"read"}}')
for t in $TR $TS $TC; do curl $CO -s -o /dev/null -w '%{http_code} ' -H "Authorization: Bearer $t" $S; done; echo
echo "=== 7) denetim kaydı: site.scan kayıtları var"
api "$B/api/v1/audit?action=site.scan&per_page=5" | J "(len(d['items']), d['items'][0]['action'])"
echo "=== temizlik: test tokenları"
for n in e2e-okur e2e-kisitli e2e-ozel; do
  id=$(api $B/api/v1/tokens | J "next((t['id'] for t in d if t['name']=='$n'),'')"); [ -n "$id" ] && api -o /dev/null -X DELETE $B/api/v1/tokens/$id
done
api $B/api/v1/tokens | J "[t['name'] for t in d if t['name'].startswith('e2e-')]"
