#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = canlı, site 1; 2FA kapalı).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
LP=/srv/sites/wp.localhost/public; LID=$(stat -c %U $LP)
wpl() { runuser -u "$LID" -- wp --path=$LP --skip-plugins --skip-themes "$@"; }
web() { curl --resolve "$1:443:127.0.0.1" -sk "${@:2}"; }
sid() { api $B/api/v1/sites | python3 -c "import sys,json;print(next(x['id'] for x in json.load(sys.stdin) if x['domain']=='$1'))"; }
short() { python3 -c 'import sys,json;d=json.load(sys.stdin);print(d.get("error") or d["steps"])' | cut -c1-600; }

echo "=== hazirlik: staging klonu"
OUT=$(api -X POST -d '{"domain":"staging.localhost","staging":true}' $B/api/v1/sites/1/clone); echo "$OUT" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(d.get("error") or "klon tamam")'
SID=$(sid staging.localhost); SP=/srv/sites/staging.localhost/public; SUID=$(stat -c %U $SP)
wps() { runuser -u "$SUID" -- wp --path=$SP --skip-plugins --skip-themes "$@"; }
echo "--- staging'de degisiklikler"
echo '<?php // staging temasi degisikligi' > $SP/wp-content/themes/staging-isareti.php; chown $SUID:$SUID $SP/wp-content/themes/staging-isareti.php
POST=$(wps post create --post_title="STAGING YAZISI" --post_status=publish --porcelain)
echo "--- canlida yeni icerik (aktarimda kaybolmali: DB) ve yukleme (korunmali)"
mkdir -p $LP/wp-content/uploads; echo canli-gorsel > $LP/wp-content/uploads/canli.txt; chown -R $LID:$LID $LP/wp-content/uploads
LPOST=$(wpl post create --post_title="CANLIDA YENI YAZI" --post_status=publish --porcelain)
wpl option update blogname "CANLI SITE" >/dev/null
echo "canli blog_public: $(wpl option get blog_public)  staging blog_public: $(wps option get blog_public)"
CFG=$(md5sum < $LP/wp-config.php)

echo "=== 1) onaysiz / yanlis onay"
api -X POST -d "{\"target_id\":1,\"what\":\"code\"}" $B/api/v1/sites/$SID/push | short
api -X POST -d "{\"target_id\":1,\"what\":\"code\",\"confirm_domain\":\"staging.localhost\"}" $B/api/v1/sites/$SID/push | short
echo "canli dosya henuz yok: $(ls $LP/wp-content/themes/staging-isareti.php 2>&1 | head -c 40)"

echo "=== 2) yalniz kod"
api -X POST -d "{\"target_id\":1,\"what\":\"code\",\"confirm_domain\":\"wp.localhost\"}" $B/api/v1/sites/$SID/push | short
echo "canlida staging dosyasi: $(ls $LP/wp-content/themes/staging-isareti.php 2>&1 | head -c 80)   sahip: $(stat -c %U $LP/wp-content/themes/staging-isareti.php)"
echo "canli yazilar (DB degismemeli): $(wpl post list --post_type=post --field=post_title | tr '\n' '|')"
echo "web: $(web wp.localhost -o /dev/null -w '%{http_code}' https://wp.localhost/)  tema dosyasi web'den: $(web wp.localhost -o /dev/null -w '%{http_code}' https://wp.localhost/wp-content/themes/staging-isareti.php)"

echo "=== 3) yalniz veritabani"
api -X POST -d "{\"target_id\":1,\"what\":\"db\",\"confirm_domain\":\"wp.localhost\"}" $B/api/v1/sites/$SID/push | short
echo "canli yazilar: $(wpl post list --post_type=post --field=post_title | tr '\n' '|')  (STAGING YAZISI var, CANLIDA YENI YAZI yok beklenir)"
echo "canli siteurl: $(wpl option get siteurl) home: $(wpl option get home)  (https://wp.localhost)"
echo "canli blog_public: $(wpl option get blog_public) (1: staging'in 0'i gelmemeli)"
echo "yukleme korundu: $(cat $LP/wp-content/uploads/canli.txt)   wp-config ayni: $( [ "$(md5sum < $LP/wp-config.php)" = "$CFG" ] && echo evet || echo HAYIR)"
echo "web: $(web wp.localhost -o /dev/null -w '%{http_code}' https://wp.localhost/) (parolasiz 200: staging koruması canliya tasinmadi)"

echo "=== 4) siteyi bozan kod -> otomatik geri alma"
mkdir -p $SP/wp-content/plugins/breaker; echo '<?php /* Plugin Name: breaker */ throw new Error("bozuk");' > $SP/wp-content/plugins/breaker/breaker.php; chown -R $SUID:$SUID $SP/wp-content/plugins/breaker
wps option update active_plugins '["breaker/breaker.php"]' --format=json >/dev/null
# bozuk eklentiyi canliya sokmak icin DB'yi de gonder (aktif eklenti listesi DB'de)
api -X POST -d "{\"target_id\":1,\"what\":\"all\",\"confirm_domain\":\"wp.localhost\"}" $B/api/v1/sites/$SID/push | python3 -c 'import sys,json;d=json.load(sys.stdin);print((d.get("error") or "")[:160]);print(d.get("steps"))' | cut -c1-700
echo "canlida breaker var mi: $(ls -d $LP/wp-content/plugins/breaker 2>&1 | head -c 60) (yok beklenir)"
echo "canli web: $(web wp.localhost -o /dev/null -w '%{http_code}' https://wp.localhost/) (200)  blogname: $(wpl option get blogname)"
echo "=== 5) denetim"; api $B/api/v1/audit | python3 -c 'import sys,json;[print(e["action"],e["detail"]) for e in json.load(sys.stdin)[:6]]'
echo "=== temizlik"; api -X DELETE "$B/api/v1/sites/$SID?confirm_domain=staging.localhost"; echo; rm -f $LP/wp-content/themes/staging-isareti.php
