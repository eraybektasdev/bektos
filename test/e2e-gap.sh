#!/usr/bin/env bash
# Konteyner içinde: sunucu güncellemeleri, SSL durumu ve dizin koruması (gerçek apt/Caddy).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 280 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
echo "=== 1) guncellemeler: liste"; api $B/api/v1/updates | J "(len(d['pending']), d['reboot_required'])"
echo "=== 2) guncellemeler: yenile (apt-get update)"; api -X POST -d '{}' $B/api/v1/updates/check | J "d.get('error') or (len(d['pending']), sum(1 for p in d['pending'] if p['security']), d['steps'])"
echo "=== 3) ssl durumu"; api $B/api/v1/ssl | J "[(c['domain'],c['status'],c.get('issuer')) for c in d]"
ID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
echo "=== 4) dizin koruma ekle"; api -X POST -d '{"path":"/private","user":"ali","password":"longenough1"}' $B/api/v1/sites/$ID/protect | J "d.get('error') or d['rules']"
grep -A3 "bektOS protect" /etc/caddy/sites/wp.localhost.caddy | head -8
echo "=== 5) /private parolasiz / parolali / baska yol"
for u in "" "-u ali:longenough1" "-u ali:yanlis"; do curl -sk $u --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/private/x -o /dev/null -w "%{http_code} "; done
curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/ -o /dev/null -w "ana sayfa: %{http_code}\n"
echo "=== 6) kaldir"; api -X DELETE "$B/api/v1/sites/$ID/protect?path=/private" | J "d.get('error') or d['rules']"
curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/private/x -o /dev/null -w "kaldirinca: %{http_code}\n"
grep -c "bektOS protect" /etc/caddy/sites/wp.localhost.caddy
