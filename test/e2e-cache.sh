#!/usr/bin/env bash
# Konteyner içinde; redis-server ve php-redis kurulur (internet gerekir).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 280 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
ID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
echo "=== 1) durum"; api $B/api/v1/sites/$ID/cache | J "(d['redis_installed'],d['enabled'],d['connected'])"
echo "=== 2) ac"; api -X POST -d '{}' $B/api/v1/sites/$ID/cache | J "d.get('error') or (d['enabled'],d['connected'],d['steps'])"
grep -c "bektOS redis" /srv/sites/wp.localhost/public/wp-config.php; ls -l /srv/sites/wp.localhost/public/wp-config.php
ls -l /etc/redis/bektos-users.acl /var/lib/bektos/redis/state.json
echo "=== 3) anahtarlar siteye ozel on ekte yaziliyor"
curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/ -o /dev/null -w "%{http_code}\n"
runuser -u $(stat -c %U /srv/sites/wp.localhost/public/wp-config.php) -- wp --path=/srv/sites/wp.localhost/public --skip-themes redis status 2>&1 | head -6
A=$(grep -o "user default on >[^ ]*" /etc/redis/bektos-users.acl | cut -d'>' -f2)
printf 'AUTH default %s\nDBSIZE\nKEYS *\n' "$A" | redis-cli --no-auth-warning | head -8
echo "=== 4) site kullanicisi baska on ekte anahtar yazamaz, flushall yapamaz"
U=$(grep -o "^user [a-z0-9_-]* on" /etc/redis/bektos-users.acl | sed -n 2p | cut -d' ' -f2); P=$(grep "^user $U " /etc/redis/bektos-users.acl | grep -o ">[^ ]*" | cut -c2-)
printf 'AUTH %s %s\nSET other:x 1\nSET %s:x 1\nFLUSHALL\nCONFIG GET dir\n' "$U" "$P" "$U" | redis-cli --no-auth-warning
echo "=== 5) temizle"; api -X POST -d '{}' $B/api/v1/sites/$ID/cache/flush | J "d.get('error') or d['steps']"
echo "=== 6) kapat"; api -X DELETE $B/api/v1/sites/$ID/cache | J "d.get('error') or (d['enabled'],d['connected'],d['steps'])"
grep -c "bektOS redis" /srv/sites/wp.localhost/public/wp-config.php
curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/ -o /dev/null -w "%{http_code}\n"
