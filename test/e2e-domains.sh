#!/usr/bin/env bash
# Konteyner içinde. Alan adı yönlendirmeleri (alias → site, 301).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SID=$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='wp.localhost'][0]")
S=$B/api/v1/sites/$SID/domains
api -X POST -d '{"alias":"eski.localhost"}' $S | J "d.get('error') or d['aliases']"
echo "başka siteye ait ad: "; api -X POST -d '{"alias":"imp.localhost"}' $S | J "d.get('error')"
echo "kendi adresi: "; api -X POST -d '{"alias":"wp.localhost"}' $S | J "d.get('error')"
echo "geçersiz: "; api -X POST -d '{"alias":"x; rm -rf"}' $S | J "d.get('error')"
echo "yönlendirme: $(curl -sk -o /dev/null -w '%{http_code} -> %{redirect_url}' --resolve eski.localhost:443:127.0.0.1 'https://eski.localhost/yazi?a=1')"
api $S | J "d['aliases']"
echo "ssl listesinde: $(api $B/api/v1/ssl | J "[c['domain'] for c in d if 'eski' in c['domain']]")"
api -X DELETE -d '{"alias":"eski.localhost"}' $S | J "d.get('error') or d['aliases']"
api -X DELETE -d '{"alias":"eski.localhost"}' $S | J "d.get('error')"
ls /etc/caddy/sites | grep -c _redir || true
