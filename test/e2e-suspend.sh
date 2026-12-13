#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Site askıya alma / geri açma; wp.localhost WordPress sitesi gerekir.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
D=wp.localhost
SID=$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='$D'][0]")
code() { curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/; }
ID=$(echo "$D" | tr -c 'a-z0-9\n' '_' | cut -c1-20)
echo "önce: $(code)"
sum_before=$(find /srv/sites/$D -type f | wc -l)
api -X POST -d '{"reason":"deneme"}' $B/api/v1/sites/$SID/suspend | J "d.get('error') or d['site']['status']"
echo "askıda: $(code) (503 beklenir)"
curl -sk --resolve $D:443:127.0.0.1 https://$D/ | grep -c 'askıya' || true
ls /var/lib/bektos/suspended/ 2>/dev/null
ls /etc/cron.d | grep -c bektos || true
echo "askıda yeniden: "; api -X POST -d '{}' $B/api/v1/sites/$SID/suspend | J "d.get('error') or d['steps']"
echo "cron ekleme reddedilmeli: "; api -X POST -d '{"schedule":"* * * * *","command":"true"}' $B/api/v1/sites/$SID/cron | J "d.get('error')"
api -X POST -d '{}' $B/api/v1/sites/$SID/resume | J "d.get('error') or d['site']['status']"
echo "sonra: $(code) (200 beklenir)"
echo "dosya sayısı aynı mı: $sum_before / $(find /srv/sites/$D -type f | wc -l)"
ls /var/lib/bektos/suspended/ 2>/dev/null | wc -l
