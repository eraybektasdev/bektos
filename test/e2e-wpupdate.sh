#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = site 1). 2FA kapalı olmalı.
set -u
cd /tmp
# panel HTTPS arkasindaysa (Secure cerez) panel.localhost kullan, degilse dogrudan 8443
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
P=/srv/sites/wp.localhost/public
ID=$(stat -c %U $P)
wpc() { runuser -u "$ID" -- wp --path=$P "$@"; }
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
upd() { curl $CO -s -m 900 -b cj -H "$H" -d "$1" $B/api/v1/sites/1/update; echo; }

echo "--- hazirlik: eski akismet (4.0) + siteyi bozan eklenti"
wpc plugin install akismet --version=4.0 --force --activate 2>&1 | tail -1
mkdir -p $P/wp-content/plugins/breaker; echo '<?php /* Plugin Name: breaker */ throw new Error("kasten bozuk");' > $P/wp-content/plugins/breaker/breaker.php
chown -R $ID:$ID $P/wp-content/plugins/breaker
echo "akismet surumu: $(wpc --skip-plugins --skip-themes plugin get akismet --field=version)"
echo "--- 1) breaker aktifken guncelle: basarisiz olup geri donmeli"
wpc --skip-plugins --skip-themes option update active_plugins '["akismet/akismet.php","breaker/breaker.php"]' --format=json | tail -1
echo "yukleme testi (hata beklenir): $(wpc eval "echo 1;" 2>&1 | head -c 80)"
upd '{"target":"plugin","slug":"akismet"}' | head -c 900; echo
echo "akismet surumu: $(wpc --skip-plugins --skip-themes plugin get akismet --field=version)  (4.0 beklenir: geri alindi)"
echo "--- 2) breaker kaldirildi, tekrar guncelle"
rm -rf $P/wp-content/plugins/breaker
wpc --skip-plugins --skip-themes option update active_plugins '["akismet/akismet.php"]' --format=json | tail -1
upd '{"target":"plugin","slug":"akismet"}'
echo "akismet surumu: $(wpc plugin get akismet --field=version)  (4.0'dan buyuk beklenir)"
echo "--- 3) gecersiz girdi"
upd '{"target":"plugin","slug":"--all;x"}'
upd '{"target":"core","slug":"x"}'
