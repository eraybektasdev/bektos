#!/usr/bin/env bash
# Konteyner içinde. wp.localhost sitesinden sahte bir cPanel "cpmove" yedeği üretir, imp.localhost olarak içe aktarır.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SRC=/srv/sites/wp.localhost/public
echo "=== 0) kaynak: cPanel yapısında arşiv hazırla"
rm -rf cp && mkdir -p cp/cpmove-demo/homedir cp/cpmove-demo/mysql
cp -a $SRC cp/cpmove-demo/homedir/public_html
DBN=$(grep -o "DB_NAME', '[^']*'" $SRC/wp-config.php | cut -d"'" -f3)
mysqldump $DBN > cp/cpmove-demo/mysql/demo_wp.sql
sed -i "s/define( *'DB_NAME'.*/define('DB_NAME','demo_wp');/;s/define( *'DB_USER'.*/define('DB_USER','demo_wp');/;s/define( *'DB_PASSWORD'.*/define('DB_PASSWORD','eski-parola');/" cp/cpmove-demo/homedir/public_html/wp-config.php
echo "-- grants" > cp/cpmove-demo/mysql.sql; echo "GRANT ALL ON *.* TO 'evil'@'%';" >> cp/cpmove-demo/mysql.sql
ln -s /etc/passwd cp/cpmove-demo/homedir/public_html/wp-content/passwd-link
echo '<?php // tuzak' > cp/cpmove-demo/homedir/public_html/wp-content/uploads-marker.php
tar -czf cpmove-demo.tar.gz -C cp cpmove-demo; ls -l cpmove-demo.tar.gz
echo "=== 1) yukle (ham govde)"
api -X PUT --data-binary @cpmove-demo.tar.gz $B/api/v1/import/files/cpmove-demo.tar.gz | J "d.get('error') or (d['name'],d['size']>1000)"
api $B/api/v1/import/files | J "[x['name'] for x in d]"
echo "=== 2) iceri aktar"
R=$(api -X POST -d '{"file":"cpmove-demo.tar.gz","domain":"imp.localhost","admin_email":"a@b.com"}' $B/api/v1/import); echo "$R" | J "d.get('error') or d['steps'][-8:]"
echo "=== 3) sonuc"
P=/srv/sites/imp.localhost/public
ls $P | head -5; ls -l $P/wp-config.php; grep -c eski-parola $P/wp-config.php; grep "DB_NAME" $P/wp-config.php
ls -la $P/wp-content | grep -c "passwd-link"; mysql -N -e "show grants for 'evil'@'%'" 2>&1 | head -1
code=$(curl -sk --resolve imp.localhost:443:127.0.0.1 https://imp.localhost/ -o /dev/null -w "%{http_code}")
echo "ana sayfa: $code"
case "$code" in 2*|3*) ;; *) echo "FAIL içe aktarılan site ana sayfası sunulmuyor (SELinux etiketi / izin?): $code";; esac
U=$(stat -c %U $P); runuser -u $U -- wp --path=$P --skip-plugins --skip-themes option get siteurl
ls /var/lib/bektos/incoming/ | wc -l
echo "=== 4) bozuk arsiv: geri alinmali"
echo "bos" > bad.txt; tar -czf bad.tar.gz bad.txt
api -X PUT --data-binary @bad.tar.gz $B/api/v1/import/files/bad.tar.gz >/dev/null
api -X POST -d '{"file":"bad.tar.gz","domain":"bad.localhost","admin_email":"a@b.com"}' $B/api/v1/import | J "d.get('error')"
api $B/api/v1/sites | J "[x['domain'] for x in d]"
ls /srv/sites/ ; id $(echo bad.localhost | head -c0) 2>/dev/null
api -X DELETE $B/api/v1/import/files/bad.tar.gz
