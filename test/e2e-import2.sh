#!/usr/bin/env bash
# Konteyner içinde. DirectAdmin (.tar.zst) ve Plesk (iç içe .tgz) yapılarında içe aktarma.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SRC=/srv/sites/wp.localhost/public
DBN=$(grep -o "DB_NAME', '[^']*'" $SRC/wp-config.php | cut -d"'" -f3)
prep() { cp -a $SRC "$1"; sed -i "s/define( *'DB_NAME'.*/define('DB_NAME','x_wp');/;s/define( *'DB_USER'.*/define('DB_USER','x_wp');/;s/define( *'DB_PASSWORD'.*/define('DB_PASSWORD','eski');/" "$1/wp-config.php"; }
echo "=== DirectAdmin .tar.zst"
rm -rf da && mkdir -p da/backup da/domains/da.localhost && prep da/domains/da.localhost/public_html
mysqldump $DBN > da/backup/x_wp.sql
tar --zstd -cf da.tar.zst -C da . 2>&1 | head -2 || tar -cf - -C da . | zstd -q -o da.tar.zst
api -X PUT --data-binary @da.tar.zst $B/api/v1/import/files/da.tar.zst | J "d.get('error') or d['name']"
api -X POST -d '{"file":"da.tar.zst","domain":"da.localhost","admin_email":"a@b.com"}' $B/api/v1/import | J "d.get('error') or d['steps'][-3:]"
curl -sk --resolve da.localhost:443:127.0.0.1 https://da.localhost/ -o /dev/null -w "da ana sayfa: %{http_code}\n"
echo "=== Plesk iç içe .tgz"
rm -rf pl && mkdir -p pl/b pl/content && prep pl/content/httpdocs
tar -czf pl/b/pl.localhost.tgz -C pl/content httpdocs; mysqldump $DBN > pl/b/x_wp.sql; echo "<xml/>" > pl/b/dump.xml
tar -cf pl.tar -C pl b
api -X PUT --data-binary @pl.tar $B/api/v1/import/files/pl.tar | J "d.get('error') or d['name']"
api -X POST -d '{"file":"pl.tar","domain":"pl.localhost","admin_email":"a@b.com"}' $B/api/v1/import | J "d.get('error') or d['steps'][-3:]"
curl -sk --resolve pl.localhost:443:127.0.0.1 https://pl.localhost/ -o /dev/null -w "pl ana sayfa: %{http_code}\n"
