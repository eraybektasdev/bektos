#!/usr/bin/env bash
# Konteyner içinde. Adminer'i db.localhost'ta açar, kimlik doğrulamasını ve site veritabanı girişini dener, kapatır.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
R=$(api -X POST -d '{"host":"db.localhost"}' $B/api/v1/adminer); echo "$R" | J "(d.get('error') or d['steps'], d.get('user'))"
PW=$(echo "$R" | J "d['password']")
A="-sk --resolve db.localhost:443:127.0.0.1 https://db.localhost"
echo "parolasız: $(curl $A/ -o /dev/null -w '%{http_code}')"
echo "parolalı : $(curl $A/ -u dbadmin:$PW -o /dev/null -w '%{http_code}')"; curl $A/ -u dbadmin:$PW | grep -o "<title>[^<]*" 
echo "yanlış   : $(curl $A/ -u dbadmin:yanlis -o /dev/null -w '%{http_code}')"
echo "başka yol: $(curl $A/adminer/index.php -u dbadmin:$PW -o /dev/null -w '%{http_code}') $(curl $A/conf.php.bak -u dbadmin:$PW -o /dev/null -w '%{http_code}')"
CFG=/srv/sites/wp.localhost/public/wp-config.php
U=$(grep -o "DB_USER', '[^']*'" $CFG | cut -d"'" -f3); P=$(grep -o "DB_PASSWORD', '[^']*'" $CFG | cut -d"'" -f3); N=$(grep -o "DB_NAME', '[^']*'" $CFG | cut -d"'" -f3)
echo "veritabanı girişi:"; curl $A/ -u dbadmin:$PW -c aj -b aj -L -d "auth[driver]=server&auth[server]=localhost&auth[username]=$U&auth[password]=$P&auth[db]=$N" | grep -o "Select database\|wp_options\|Invalid credentials\|Logout" | sort -u | head
api $B/api/v1/adminer | J d
api -X DELETE $B/api/v1/adminer | J d
echo "kapalı: $(curl $A/ -u dbadmin:$PW -o /dev/null -w '%{http_code}')"
