#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = site 1). Sunucuda tek PHP sürümü kurulu olabilir: sürüm geçişi birim testlerle sınanır.
set -u
[ -d /etc/php ] || { echo "ATLANDI: RHEL ailesinde PHP sürümü dağıtımın tek sürümüdür; sürüm yöneticisi salt okunurdur (docs/almalinux.md)"; exit 0; }
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
LP=/srv/sites/wp.localhost/public; U=$(stat -c %U $LP)
probe() { printf '<?php header("Content-Type: text/plain"); foreach(["memory_limit","upload_max_filesize","post_max_size","max_execution_time","max_input_vars"] as $k) echo $k,"=",ini_get($k),"\n"; echo "php=",PHP_VERSION,"\n";' > $LP/bektos-probe.php; chown $U:$U $LP/bektos-probe.php
  curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/bektos-probe.php; }
echo "=== 1) mevcut durum"; api $B/api/v1/sites/1/php | J "(d['version'],d['installed'],d['settings'])"
echo "--- PHP'nin gordugu varsayilanlar"; probe
echo "=== 2) sinirlari ayarla"
api -X PUT -d '{"settings":{"memory_limit":"512M","upload_max_filesize":"64M","post_max_size":"80M","max_execution_time":120,"max_input_vars":5000}}' $B/api/v1/sites/1/php | J "d.get('error') or d['steps']"
echo "--- PHP'nin gordugu:"; probe
PHPV=$(ls /etc/php | sort -V | tail -1); PHPD=/etc/php/$PHPV/fpm/pool.d; WPU=$(stat -c %U /srv/sites/wp.localhost)
grep -n "php_admin_value\[\(memory\|upload\|post\|max_\)" $PHPD/*.conf | cut -c1-120
echo "=== 3) gecersiz degerler reddedilmeli (havuz degismemeli)"
SUM=$(md5sum < $PHPD/$WPU.conf)
for body in '{"settings":{"memory_limit":"256M\nphp_admin_value[disable_functions]="}}' '{"settings":{"upload_max_filesize":"64M","post_max_size":"8M"}}' '{"settings":{"memory_limit":"9999M"}}' '{"version":"7.4","settings":{}}' '{"version":"../x","settings":{}}'; do
  api -X PUT -d "$body" $B/api/v1/sites/1/php | J "d.get('error') or d"; done
echo "$SUM  $(md5sum < $PHPD/$WPU.conf)" | awk '{print ($1==$3)?"havuz ayni":"HAVUZ DEGISTI"}'
echo "=== 4) ayni degerleri tekrar gonder: degisiklik yok"
api -X PUT -d '{"settings":{"memory_limit":"512M","upload_max_filesize":"64M","post_max_size":"80M","max_execution_time":120,"max_input_vars":5000}}' $B/api/v1/sites/1/php | J "d['steps']"
echo "=== 5) varsayilana don (bos)"
api -X PUT -d '{"settings":{}}' $B/api/v1/sites/1/php | J "d['settings']"; probe | head -3
echo "=== 6) site korumalari duruyor (open_basedir, disable_functions)"
grep -c "open_basedir\|disable_functions" $PHPD/$WPU.conf
echo "=== 7) token: okuma ve yazma (tam yetki) calisir, salt okunur yazamaz"
TR=$(api -X POST -d '{"name":"e2e-ro","scope":"read"}' $B/api/v1/tokens | J "d['token']")
curl $CO -s -H "Authorization: Bearer $TR" $B/api/v1/sites/1/php | J "d['version']"
curl $CO -s -H "Authorization: Bearer $TR" -H "$H" -X PUT -d '{"settings":{"memory_limit":"1024M"}}' $B/api/v1/sites/1/php; echo
echo "=== 8) siteyi sil/yeniden kur degil; Node sitesi icin reddedilmeli"
api $B/api/v1/sites/$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='app.localhost')")/php; echo
rm -f $LP/bektos-probe.php
