#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = site 1, 2FA kapalı).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
SP=/srv/sites/wp.localhost/public; SID=$(stat -c %U $SP)
wps() { runuser -u "$SID" -- wp --path=$SP --skip-plugins --skip-themes "$@"; }
web() { curl --resolve "$1:443:127.0.0.1" -sk "${@:2}"; }

wps option update blogname KAYNAK >/dev/null
echo "=== 1) staging klonu: staging.localhost"
OUT=$(api -X POST -d '{"domain":"staging.localhost","staging":true}' $B/api/v1/sites/1/clone); echo "$OUT" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(d.get("error") or d["steps"]);c=d.get("credentials",{});print({k:("***" if "pass" in k else v) for k,v in c.items()})'
PW=$(echo "$OUT" | python3 -c 'import sys,json;print(json.load(sys.stdin)["credentials"]["staging_password"])')
DP=/srv/sites/staging.localhost/public; DID=$(stat -c %U $DP)
wpd() { runuser -u "$DID" -- wp --path=$DP --skip-plugins --skip-themes "$@"; }
echo "kullanici kaynak/klon: $SID / $DID (farkli olmali)"
echo "--- koruma"
echo "parolasiz: $(web staging.localhost -o /dev/null -w '%{http_code}' https://staging.localhost/) (401)   yanlis: $(web staging.localhost -u staging:yanlis -o /dev/null -w '%{http_code}' https://staging.localhost/) (401)"
echo "dogru parola: $(web staging.localhost -u staging:$PW -o /dev/null -w '%{http_code}' https://staging.localhost/) (200)   noindex: $(web staging.localhost -u staging:$PW -D- -o /dev/null https://staging.localhost/ | grep -ic 'x-robots-tag: noindex')"
echo "blog_public: $(wpd option get blog_public) (0)"
echo "--- adresler ve veri"
echo "klon siteurl: $(wpd option get siteurl)   home: $(wpd option get home)"
echo "kaynak siteurl: $(wps option get siteurl)"
echo "klon blogname: $(wpd option get blogname) (KAYNAK, kopyalandi)"
echo "klon yazi sayisi: $(wpd post list --post_type=post --format=count) / kaynak: $(wps post list --post_type=post --format=count)"
echo "--- yalitim"
wpd option update blogname KLON-DEGISTI >/dev/null
echo "kaynak blogname hala: $(wps option get blogname) (KAYNAK olmali)"
echo "wp-config DB: kaynak=$(grep DB_NAME $SP/wp-config.php | cut -d"'" -f4) klon=$(grep DB_NAME $DP/wp-config.php | cut -d"'" -f4)"
echo "ayni DB parolasi mi: $( [ "$(grep DB_PASSWORD $SP/wp-config.php | cut -d"'" -f4)" = "$(grep DB_PASSWORD $DP/wp-config.php | cut -d"'" -f4)" ] && echo EVET-HATA || echo hayir-iyi )"
echo "klon wp-config: $(stat -c '%a %U' $DP/wp-config.php) caddy-acl: $(getfacl -p $DP/wp-config.php | grep -c user:caddy)"
echo "klon DB kullanicisi kaynak DB'ye erisebilir mi: $(mysql -u$DID -p$(grep DB_PASSWORD $DP/wp-config.php | cut -d"'" -f4) -e "select 1" $SID 2>&1 | head -c 70)"
echo "--- yinelenen / gecersiz"
api -X POST -d '{"domain":"staging.localhost"}' $B/api/v1/sites/1/clone; echo
api -X POST -d '{"domain":"wp.localhost.tr"}' $B/api/v1/sites/1/clone; echo

echo "=== 2) yedekten klon (canli degil): copy.localhost, staging yok"
BK=$(api $B/api/v1/sites/1/backups | python3 -c 'import sys,json;print(json.load(sys.stdin)[0]["name"])')
wps option update blogname "KAYNAK-SONRA" >/dev/null
OUT=$(api -X POST -d "{\"domain\":\"copy.localhost\",\"backup\":\"$BK\"}" $B/api/v1/sites/1/clone); echo "$OUT" | head -c 400; echo
CP=/srv/sites/copy.localhost/public; CID=$(stat -c %U $CP)
echo "kopya blogname: $(runuser -u $CID -- wp --path=$CP --skip-plugins --skip-themes option get blogname) (yedek anindaki deger; KAYNAK-SONRA OLMAMALI)"
echo "parolasiz erisim: $(web copy.localhost -o /dev/null -w '%{http_code}' https://copy.localhost/) (200/301/302; staging degil)  siteurl: $(runuser -u $CID -- wp --path=$CP --skip-plugins --skip-themes option get siteurl)"
echo "=== 3) temizlik"
for d in staging.localhost copy.localhost; do ID=$(api $B/api/v1/sites | python3 -c "import sys,json;print(next(x['id'] for x in json.load(sys.stdin) if x['domain']=='$d'))"); api -X DELETE "$B/api/v1/sites/$ID?confirm_domain=$d"; echo; done
echo "kaynak ayakta: $(web wp.localhost -o /dev/null -w '%{http_code}' https://wp.localhost/)  dizinler: $(ls /srv/sites)"
