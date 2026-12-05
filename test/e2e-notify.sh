#!/usr/bin/env bash
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
echo "=== http reddedilmeli"; api -X PUT -d '{"url":"http://example.com/x"}' $B/api/v1/notify; echo
echo "=== loopback (SSRF) reddedilmeli"
(python3 -m http.server 9911 --bind 127.0.0.1 >/dev/null 2>&1 &) ; sleep 1
api -X PUT -d '{"url":"https://127.0.0.1:9911/x"}' $B/api/v1/notify; echo
api -X PUT -d '{"url":"https://169.254.169.254/latest"}' $B/api/v1/notify; echo
pkill -f "http.server 9911"
echo "=== durum"; api $B/api/v1/notify; echo
