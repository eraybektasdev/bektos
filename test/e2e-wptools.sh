#!/usr/bin/env bash
# Konteyner içinde. WP araçları: ayarlar, eklenti/tema, tek tıkla giriş.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SID=$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='wp.localhost'][0]")
S=$B/api/v1/sites/$SID/wp
echo "=== ayarlar"; api $S/settings | J "{k:v for k,v in d.items() if k!='steps'}"
echo "=== bakım modu aç/kapat"
api -X POST -d '{"name":"maintenance","value":true}' $S/setting | J "d.get('error') or d['steps']"
echo "ana sayfa (bakımda): $(curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/ -o /dev/null -w '%{http_code}')"
api -X POST -d '{"name":"maintenance","value":false}' $S/setting | J "d.get('error') or d['steps']"
echo "=== arama motoru gizle + debug"
api -X POST -d '{"name":"search_visible","value":false}' $S/setting | J "d.get('error') or d['steps']"
api -X POST -d '{"name":"debug","value":true}' $S/setting | J "d.get('error') or d['steps']"
api $S/settings | J "{k:v for k,v in d.items() if k!='steps'}"
api -X POST -d '{"name":"search_visible","value":true}' $S/setting >/dev/null; api -X POST -d '{"name":"debug","value":false}' $S/setting >/dev/null
api -X POST -d '{"name":"x; rm","value":true}' $S/setting | J "d.get('error')"
echo "=== eklenti"
P=$(api $S | J "d['plugins'][0]['slug']"); echo "eklenti: $P"
api -X POST -d "{\"action\":\"deactivate\",\"slug\":\"$P\"}" $S/plugin | J "d.get('error') or d['steps']"
api -X POST -d "{\"action\":\"activate\",\"slug\":\"$P\"}" $S/plugin | J "d.get('error') or d['steps']"
api -X POST -d '{"action":"activate","slug":"../etc"}' $S/plugin | J "d.get('error')"
api -X POST -d '{"action":"activate","slug":"yok-boyle-eklenti"}' $S/plugin | J "d.get('error')"
api -X POST -d '{"action":"format","slug":"akismet"}' $S/plugin | J "d.get('error')"
echo "=== tema: etkin temayı silme"
T=$(api $S | J "[t['slug'] for t in d['themes'] if t['status']=='active'][0]")
api -X POST -d "{\"action\":\"delete\",\"slug\":\"$T\"}" $S/theme | J "d.get('error')"
echo "=== tek tıkla giriş"
U=$(api -X POST -d '{}' $S/login | J "d.get('error') or d['url']"); echo "$U"
R=$(curl -sk -o /dev/null -D - --resolve wp.localhost:443:127.0.0.1 "$U" | tr -d '\r'); echo "$R" | grep -iE "^HTTP|^location|set-cookie: wordpress_logged_in" | cut -c1-110
echo "ikinci kullanım (dosya silinmiş olmalı): $(curl -sk -o /dev/null -w '%{http_code}' --resolve wp.localhost:443:127.0.0.1 "$U")"
ls /srv/sites/wp.localhost/public | grep -c bektos-sso || true
