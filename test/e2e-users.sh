#!/usr/bin/env bash
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
cli() { curl $CO -s -m 60 -b cc -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
WP=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
AP=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='app.localhost')")
echo "=== musteri olustur (yalniz wp.localhost)"
UID_=$(api -X POST -d "{\"username\":\"musteri1\",\"password\":\"uzun-bir-parola-1\",\"role\":\"client\",\"sites\":[$WP]}" $B/api/v1/users | J "d.get('error') or d['id']")
curl $CO -s -c cc -H "$H" -d '{"username":"musteri1","password":"uzun-bir-parola-1"}' $B/api/v1/login | J "d['role']"
echo "site listesi:"; cli $B/api/v1/sites | J "[x['domain'] for x in d]"
echo "kendi sitesi yedekler: $(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$WP/backups)"
echo "baska site:           $(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$AP/backups)"
echo "guvenlik duvari:      $(cli -o /dev/null -w '%{http_code}' $B/api/v1/firewall)"
echo "kullanicilar:         $(cli -o /dev/null -w '%{http_code}' $B/api/v1/users)"
echo "site silme:           $(cli -o /dev/null -w '%{http_code}' -X DELETE $B/api/v1/sites/$WP)"
echo "=== atama degisince (app.localhost)"
api -X PUT -d "{\"sites\":[$AP]}" $B/api/v1/users/$UID_/sites >/dev/null
echo "wp: $(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$WP/backups)  app: $(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$AP/backups)"
echo "=== silinince oturum olur"
api -X DELETE $B/api/v1/users/$UID_ | J "d"
echo "me: $(cli -o /dev/null -w '%{http_code}' $B/api/v1/me)"
