#!/usr/bin/env bash
# Konteyner içinde çalışır (wp.localhost = site 1, app.localhost = site 2 önceden kurulu olmalı).
set -u
cd /tmp
H='Content-Type: application/json'
P=/srv/sites/wp.localhost/public
ID=$(stat -c %U /srv/sites/wp.localhost/public)
wpc() { runuser -u "$ID" -- wp --path=$P --skip-plugins --skip-themes "$@"; }
curl -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' localhost:8443/api/v1/login >/dev/null
api() { curl -s -m 600 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }

echo "=== WordPress"
wpc option update blogname ORIJINAL >/dev/null
echo "yedekte olmali" > $P/marker.txt; chown $ID:$ID $P/marker.txt
echo "--- yedek al";  api -X POST -d '{}' localhost:8443/api/v1/sites/1/backups; echo
echo "dir: $(stat -c '%a %U' /var/backups/bektos) $(stat -c '%a %U' /var/backups/bektos/wp.localhost)"
ls -l /var/backups/bektos/wp.localhost
FIRST=$(ls /var/backups/bektos/wp.localhost | grep -E '^[0-9]{14}\.tar\.gz$' | sort | tail -1)  # en yenisi: az önce alınan
echo "arsiv icerigi:"; tar -tzf /var/backups/bektos/wp.localhost/$FIRST | grep -E '^(db.sql|public/wp-config.php|public/marker.txt)$'

echo "--- siteyi boz"
wpc option update blogname DEGISTI >/dev/null
rm -f $P/marker.txt; echo bozuk > $P/deleteme.txt; chown $ID:$ID $P/deleteme.txt
sleep 1
echo "--- yanlis onay reddedilmeli";  api -X POST -d '{"confirm_domain":"baska.com"}' localhost:8443/api/v1/sites/1/backups/$FIRST/restore; echo
echo "--- geri yukle";  api -X POST -d '{"confirm_domain":"wp.localhost"}' localhost:8443/api/v1/sites/1/backups/$FIRST/restore; echo
echo "blogname: $(wpc option get blogname)   (ORIJINAL beklenir)"
echo "marker: $(cat $P/marker.txt 2>&1)   deleteme: $(ls $P/deleteme.txt 2>&1 | head -c 60)"
echo "wp-config: $(stat -c '%a %U' $P/wp-config.php) caddy-acl: $(getfacl -p $P/wp-config.php | grep -c 'user:caddy')"
echo "site: $(curl --resolve wp.localhost:443:127.0.0.1 -sk -o /dev/null -w '%{http_code}' https://wp.localhost/)  (200/301/302 beklenir)"
echo "--- liste"; api localhost:8443/api/v1/sites/1/backups; echo

echo "=== Node uygulamasi"
AID=$(api localhost:8443/api/v1/sites | python3 -c 'import sys,json; print(next((x["id"] for x in json.load(sys.stdin) if x["domain"]=="app.localhost"),0))')
if [ "$AID" = 0 ]; then echo "app.localhost yok, once test/e2e-node.sh calistirin"; exit 1; fi
echo "--- yedek"; api -X POST -d '{}' localhost:8443/api/v1/sites/$AID/backups; echo
NF=$(ls /var/backups/bektos/app.localhost | grep -E '^[0-9]{14}\.tar\.gz$' | sort | tail -1)
tar -tzf /var/backups/bektos/app.localhost/$NF | grep -E '^(\.env|current|releases/)$|^releases/[0-9]+/package.json$' | head
echo "--- .env boz"
printf 'BOZUK=1\nPORT=1\n' > /srv/sites/app.localhost/.env
echo "--- geri yukle"; api -X POST -d '{"confirm_domain":"app.localhost"}' localhost:8443/api/v1/sites/$AID/backups/$NF/restore; echo
sleep 3
echo ".env: $(grep -c BOZUK /srv/sites/app.localhost/.env) bozuk satir (0 beklenir), mod $(stat -c '%a %U' /srv/sites/app.localhost/.env)"
echo "servis: $(systemctl is-active bektos-app-$(stat -c %U /srv/sites/app.localhost).service)"
echo "https: $(curl --resolve app.localhost:443:127.0.0.1 -sk -o /dev/null -w '%{http_code}' https://app.localhost/)"
echo "=== denetim"; api localhost:8443/api/v1/audit | head -c 700; echo
