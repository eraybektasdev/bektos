#!/usr/bin/env bash
# Konteyner içinde (nftables + fail2ban kurulu; wp.localhost = site 1).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
echo "=== 1) durum"
api $B/api/v1/firewall | J "(d['nft_installed'],d['fail2ban_installed'],d['active'],d['always_open'])"
echo "=== 2) engelleme: gecersiz girdi reddedilmeli"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":["abc"]}' $B/api/v1/firewall | J "d.get('error')"
echo "=== 3) engelleme: 203.0.113.7 ekle"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":["203.0.113.7"]}' $B/api/v1/firewall | J "d.get('error') or d['config']['blocked']"
nft list table inet bektos | grep -E "203.0.113.7|drop" | head
echo "=== 4) kati mod: 90 sn onay zamanlayicisi"
api -X PUT -d '{"default_deny":true,"ports":[3306],"blocked":["203.0.113.7"]}' $B/api/v1/firewall | J "d.get('error') or (d['pending'],d['pending_seconds'])"
nft list chain inet bektos input | grep -E "dport|policy|drop" | head
systemctl list-timers | grep bektos-fw-revert
echo "--- panel hala erisilebilir mi (onay oncesi):"; api $B/api/v1/firewall | J "d['pending']"
api -X POST -d '{}' $B/api/v1/firewall/confirm | J "d.get('error') or ('pending=',d['pending'],'deny=',d['config']['default_deny'])"
systemctl list-timers | grep -c bektos-fw-revert
echo "=== 5) kati mod + onaylamama: zamanlayici geri almali (100 sn bekleniyor)"
api -X PUT -d '{"default_deny":true,"ports":[],"blocked":[]}' $B/api/v1/firewall | J "d.get('error') or ('pending=',d['pending'])"
sleep 100
api $B/api/v1/firewall | J "('pending=',d['pending'],'deny=',d['config']['default_deny'],'blocked=',d['config']['blocked'])"
nft list chain inet bektos input | grep -c "dport"; echo "--- (deny=False ve blocked=203.0.113.7 donmeli)"
echo "=== 6) geri al dugmesi"
api -X PUT -d '{"default_deny":true,"ports":[],"blocked":["203.0.113.7"]}' $B/api/v1/firewall >/dev/null
api -X POST -d '{}' $B/api/v1/firewall/cancel | J "d.get('error') or ('deny=',d['config']['default_deny'])"
echo "=== 7) token ile degisiklik reddedilmeli, okuma olmali"
TOK=$(api -X POST -d '{"name":"e2e-fw","scope":"full"}' $B/api/v1/tokens | J "d['token']")
curl $CO -s -H "Authorization: Bearer $TOK" -H "$H" -X PUT -d '{"default_deny":false,"ports":[],"blocked":[]}' $B/api/v1/firewall; echo
curl $CO -s -H "Authorization: Bearer $TOK" $B/api/v1/firewall | cut -c1-80; echo
echo "=== 8) fail2ban: WordPress giris korumasi ac"
api -X POST -d '{"enabled":true}' $B/api/v1/firewall/wplogin | J "d.get('error') or (d['wp_login_protection'],[j['name'] for j in d['jails']])"
fail2ban-client status
ls /var/log/caddy/ 2>/dev/null
echo "--- fail2ban-regex ile Caddy JSON gunlugu"
printf '%s\n' '{"level":"info","ts":1700000000.1,"logger":"http.log.access.bektos","request":{"remote_ip":"198.51.100.9","method":"POST","uri":"/wp-login.php","host":"wp.localhost"},"status":200}' '{"level":"info","ts":1700000001.1,"logger":"http.log.access.bektos","request":{"remote_ip":"198.51.100.9","method":"GET","uri":"/","host":"wp.localhost"},"status":200}' > /tmp/sample.log
J2=$(ls /etc/fail2ban/filter.d | grep -i -E 'bektos|wp' | head -1); echo "filtre: $J2"
fail2ban-regex /tmp/sample.log /etc/fail2ban/filter.d/$J2 2>&1 | grep -E "Lines:|matched"
echo "=== 9) elle ban / unban"
JN=$(api $B/api/v1/firewall | J "d['jails'][0]['name']")
api -X POST -d "{\"jail\":\"$JN\",\"ip\":\"198.51.100.20\",\"action\":\"ban\"}" $B/api/v1/firewall/jail | J "d.get('error') or [j['banned'] for j in d['jails']]"
nft list ruleset | grep -c 198.51.100.20
api -X POST -d "{\"jail\":\"$JN\",\"ip\":\"198.51.100.20\",\"action\":\"unban\"}" $B/api/v1/firewall/jail | J "d.get('error') or [j['banned'] for j in d['jails']]"
echo "=== 10) temizlik"
api -X POST -d '{"enabled":false}' $B/api/v1/firewall/wplogin | J "d.get('error') or d['wp_login_protection']"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":[]}' $B/api/v1/firewall | J "d.get('error') or d['config']"
api -X POST -d '{}' $B/api/v1/firewall/confirm >/dev/null
