#!/usr/bin/env bash
# Siteye kısıtlı API token: konteynerde gerçek panelle çalıştırılır (e2e-users.sh kalıbı).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
WP=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
AP=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='app.localhost')")
echo "=== kisitli token olustur (yalniz wp.localhost)"
R=$(api -X POST -d "{\"name\":\"e2e-kisitli\",\"scope\":\"full\",\"sites\":[$WP]}" $B/api/v1/tokens)
TK=$(echo "$R" | J "d['token']"); TID=$(echo "$R" | J "d['info']['id']")
tk() { curl $CO -s -m 60 -H "Authorization: Bearer $TK" -H "$H" "$@"; }
echo "site listesi:"; tk $B/api/v1/sites | J "[x['domain'] for x in d]"
echo "izinli site yedekler: $(tk -o /dev/null -w '%{http_code}' $B/api/v1/sites/$WP/backups)"
echo "baska site:           $(tk -o /dev/null -w '%{http_code}' $B/api/v1/sites/$AP/backups)"
echo "baska site dosyalar:  $(tk -o /dev/null -w '%{http_code}' $B/api/v1/sites/$AP/files)"
echo "sistem kullanimi:     $(tk -o /dev/null -w '%{http_code}' $B/api/v1/system/usage)"
echo "denetim kaydi:        $(tk -o /dev/null -w '%{http_code}' $B/api/v1/audit)"
echo "guvenlik duvari:      $(tk -o /dev/null -w '%{http_code}' $B/api/v1/firewall)"
echo "site olusturma:       $(tk -o /dev/null -w '%{http_code}' -X POST -d '{"domain":"x.localhost","kind":"static"}' $B/api/v1/sites)"
echo "site silme:           $(tk -o /dev/null -w '%{http_code}' -X DELETE $B/api/v1/sites/$WP)"
echo "=== temizlik"
api -X DELETE $B/api/v1/tokens/$TID | J "d"
echo "iptal sonrasi: $(tk -o /dev/null -w '%{http_code}' $B/api/v1/sites)"
