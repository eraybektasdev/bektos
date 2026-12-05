#!/usr/bin/env bash
# Konteyner içinde; e-posta kurulu olmalı (e2e-mail.sh). Roundcube apt ile kurulur (internet gerekir).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 280 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
M=$(api $B/api/v1/mail | J "d['hostname']"); echo "posta sunucusu: $M"
api -X POST -d '{"domain":"wm.test"}' $B/api/v1/mail/domains | J "d.get('error') or 'alan adi tamam'"
api -X POST -d '{"domain":"wm.test","local":"ali","password":"uzun-parola-123"}' $B/api/v1/mail/boxes | J "d.get('error') or 'kutu tamam'"
echo "=== 1) webmail ac"; api -X POST -d '{}' $B/api/v1/mail/webmail | J "d.get('error') or (d['webmail'],d['steps'])"
R="--resolve $M:443:127.0.0.1"
echo "=== 2) giris sayfasi"; curl -sk $R https://$M/ | grep -o "<title>[^<]*</title>\|rcmloginuser" | head -3
echo "=== 3) korunan yollar 404"; for p in config/config.inc.php.sample logs/errors.log SQL/sqlite.initial.sql composer.json; do echo -n "$p "; curl -sk $R -o /dev/null -w "%{http_code}\n" https://$M/$p; done
echo "=== 4) dogru parola ile giris, yanlis parola reddi"
T=$(curl -sk $R -c wm.jar https://$M/ | grep -o 'name="_token" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
curl -sk $R -b wm.jar -c wm.jar -o /dev/null -w "yanlis: %{http_code} %{redirect_url}\n" -d "_token=$T&_task=login&_action=login&_user=ali@wm.test&_pass=yanlis-parola-1" https://$M/?_task=login
T=$(curl -sk $R -c wm.jar https://$M/ | grep -o 'name="_token" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
curl -sk $R -b wm.jar -c wm.jar -o /dev/null -w "dogru: %{http_code} %{redirect_url}\n" -d "_token=$T&_task=login&_action=login&_user=ali@wm.test&_pass=uzun-parola-123" https://$M/?_task=login
curl -sk $R -b wm.jar https://$M/?_task=mail\&_mbox=INBOX | grep -o "Gelen Kutusu\|Inbox\|rcmloginuser\|Login failed\|Giriş" | sort -u | head
echo "=== 5) kapat"; api -X DELETE $B/api/v1/mail/webmail | J "d.get('error') or (d['webmail'],d['steps'])"
curl -sk $R https://$M/ ; echo
