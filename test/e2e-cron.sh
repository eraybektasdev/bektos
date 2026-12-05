#!/usr/bin/env bash
# Konteyner içinde (cron kurulu; wp.localhost = site 1, app.localhost = Node sitesi).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
ID=$(python3 -c "import hashlib;print('')" >/dev/null; api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
LP=/srv/sites/wp.localhost
echo "=== 1) gecersiz zamanlama / komut reddedilmeli"
api -X POST -d '{"schedule":"* * * * mon","command":"id"}' $B/api/v1/sites/$ID/cron; echo
api -X POST -d "{\"schedule\":\"* * * * *\",\"command\":\"id\\n* * * * * root touch /tmp/pwned\"}" $B/api/v1/sites/$ID/cron; echo
echo "=== 2) gorev ekle: her dakika, site kullanicisi olarak"
R=$(api -X POST -d '{"schedule":"* * * * *","command":"id -un; pwd; echo yuzde=50%","label":"e2e"}' $B/api/v1/sites/$ID/cron); echo "$R" | cut -c1-300
cat /etc/cron.d/bektos-*; ls -l /etc/cron.d | grep bektos
echo "--- 70 sn bekleniyor (cron her dakika tarar)"; sleep 70
echo "=== 3) cikti"
api $B/api/v1/sites/$ID/cron/log | J "d['log']"
stat -c '%U %a' $LP/cron.log
echo "=== 4) token ile ekleme reddedilmeli, listeleme olmali"
TOK=$(api -X POST -d '{"name":"e2e-cron","scope":"full"}' $B/api/v1/tokens | J "d['token']")
curl $CO -s -H "Authorization: Bearer $TOK" -H "$H" -X POST -d '{"schedule":"* * * * *","command":"id"}' $B/api/v1/sites/$ID/cron; echo
curl $CO -s -H "Authorization: Bearer $TOK" $B/api/v1/sites/$ID/cron | cut -c1-120; echo
echo "=== 5) WordPress gercek cron: ac"
api -X POST -d '{"enabled":true}' $B/api/v1/sites/$ID/cron/wp | J "d.get('error') or ('wpcron=',d['wpcron'],len(d['jobs']),'is')"
grep -c DISABLE_WP_CRON $LP/public/wp-config.php; grep -n "wp cron" /etc/cron.d/bektos-*
echo "--- wp cron komutu elle (site kullanicisiyla)"; U=$(stat -c %U $LP/public); runuser -u $U -- bash -c "cd $LP/public && wp cron event run --due-now" 2>&1 | tail -2
echo "=== 6) WordPress gercek cron: kapat; gorev sil"
api -X POST -d '{"enabled":false}' $B/api/v1/sites/$ID/cron/wp | J "d.get('error') or ('wpcron=',d['wpcron'])"
grep -n "DISABLE_WP_CRON" $LP/public/wp-config.php
JID=$(api $B/api/v1/sites/$ID/cron | J "d['jobs'][0]['id']")
api -X DELETE $B/api/v1/sites/$ID/cron/$JID | J "len(d['jobs'])"; ls /etc/cron.d | grep -c bektos
echo "=== 7) Node sitesi icin de calisir; statik olmayan olmayan site"
AID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='app.localhost')")
api -X POST -d '{"schedule":"@daily","command":"echo merhaba"}' $B/api/v1/sites/$AID/cron | cut -c1-200; echo
grep -h "app.localhost" /etc/cron.d/bektos-* | cut -c1-160
api -X DELETE $B/api/v1/sites/$AID/cron/$(api $B/api/v1/sites/$AID/cron | J "d['jobs'][0]['id']") | J "len(d['jobs'])"
