#!/usr/bin/env bash
# Konteyner içinde. Paketler, müşteriye atama (limitler gerçekten uygulanır) ve "müşteri olarak gir".
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
api -X DELETE $B/api/v1/users/$(api $B/api/v1/users | J "[u['id'] for u in d if u['username']=='musteri1'][0]") >/dev/null 2>&1
PID=$(api -X POST -d '{"name":"Mini","max_sites":1,"php_workers":3,"db_connections":15}' $B/api/v1/packages | J "d.get('id') or d")
echo "paket: $PID"
UID_=$(api -X POST -d '{"username":"musteri1","password":"uzun-bir-parola-1","role":"client"}' $B/api/v1/users | J "d['id']")
api -X PUT -d "{\"package_id\":$PID}" $B/api/v1/users/$UID_/package | J d
SID=$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='wp.localhost'][0]")
IID=$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='imp.localhost'][0]")
echo "2 site (paket 1 siteye izin verir) -> beklenen hata:"; api -X PUT -d "{\"sites\":[$SID,$IID]}" $B/api/v1/users/$UID_/sites | J "d.get('error')"
api -X PUT -d "{\"sites\":[$SID]}" $B/api/v1/users/$UID_/sites | J "d['sites']"
echo "uygulanan limit:"; api $B/api/v1/sites/$SID/limits
grep -h "pm.max_children" /etc/php/*/fpm/pool.d/*wp.localhost*.conf /etc/php-fpm.d/*wp.localhost*.conf 2>/dev/null
echo "=== impersonate"
api -X POST -d '{}' $B/api/v1/users/$UID_/impersonate | J "(d['username'],d['role'])"
api $B/api/v1/me | J "(d['username'],d.get('impersonating'))"
echo "musteri kullanicilari goremez:"; api $B/api/v1/users | J "d.get('error')"
api -X POST -d '{}' $B/api/v1/impersonate/stop | J "(d['username'],d['role'])"
api $B/api/v1/me | J "(d['username'],d.get('impersonating'))"
echo "temizlik"; api -X PUT -d '{"package_id":0}' $B/api/v1/users/$UID_/package >/dev/null; api -X DELETE $B/api/v1/users/$UID_ >/dev/null; api -X DELETE $B/api/v1/packages/$PID | J d
