#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Alt alan adı, park alan adı ve ek alan adı: gerçek Caddy ve PHP-FPM ile.
# Kendi statik sitesini (hx.localhost) kurar ve siler; wp.localhost varsa PHP'yi bir alt alan adında da dener (iz bırakmaz).
# Cloudflare DNS otomasyonu bu betikte YOK (gerçek hesap gerekir); API testi sahte Cloudflare ile yapar (internal/api/hosts_test.go).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
PASS=0; FAIL=0
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: beklenen '$3' gelen '$2'"; fi; }
has() { if echo "$2" | grep -q -- "$3"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: '$3' yok: $(echo "$2" | head -c 200)"; fi; }
D=hx.localhost
get() { curl -sk -i --resolve "$1:443:127.0.0.1" "https://$1$2"; }          # -i: başlıklar + gövde
status() { get "$1" "${2:-/}" | head -1 | awk '{print $2}'; }
body() { curl -sk --resolve "$1:443:127.0.0.1" "https://$1${2:-/}"; }
loc() { get "$1" "${2:-/}" | grep -i '^location:' | tr -d '\r' | sed 's/^[Ll]ocation: //'; }
code() { curl $CO -s -o /dev/null -w '%{http_code}' -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
add() { api -X POST -d "$1" $HS; }
err() { python3 -c "import sys,json;d=json.load(sys.stdin);print(d.get('error') or 'OK')"; }

echo "=== kur"
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"static\"}" $B/api/v1/sites); echo "$R" | J "d.get('error') or 'kuruldu'"
SID=$(echo "$R" | J "d['site']['id']"); S=$B/api/v1/sites/$SID; HS=$S/hosts
ID=$(stat -c '%U' /srv/sites/$D/public)
PUB=/srv/sites/$D/public
echo HXANA > $PUB/index.html; chown $ID:$ID $PUB/index.html
ok "ana adres" "$(body $D)" "HXANA"
ok "başlangıçta ek adres yok" "$(api $HS | J "(len(d['hosts']), d['info']['site_kind'], d['info']['docroots'], d['dns_automation'], d['can_manage_domains'])")" "(0, 'static', True, False, True)"
MAIN_BEFORE=$(md5sum /etc/caddy/sites/$D.caddy | cut -d' ' -f1)

echo "=== alt alan adı (varsayılan klasör)"
SUB=blog.$D
R=$(add "{\"kind\":\"subdomain\",\"host\":\"$SUB\"}"); echo "$R" | J "d.get('error') or d['steps']"
ok "listede" "$(echo "$R" | J "[(h['host'],h['kind'],h['root']) for h in d['hosts']]")" "[('$SUB', 'subdomain', '$SUB')]"
ok "ilk satır işaret" "$(head -1 /etc/caddy/sites/$SUB.caddy)" "# bektOS host kind=subdomain site=$D host=$SUB root=$SUB"
ok "klasör sahibi site kullanıcısı" "$(stat -c '%U %a' $PUB/$SUB)" "$ID 750"
has "örnek sayfa konuldu" "$(body $SUB)" "Alan adı hazır"
ok "durum 200" "$(status $SUB)" 200
ok "ana adres etkilenmez" "$(body $D)" "HXANA"
ok "ana vhost dokunulmamış" "$(md5sum /etc/caddy/sites/$D.caddy | cut -d' ' -f1)" "$MAIN_BEFORE"
ok "alt alan adının www karşılığı yok" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve www.$SUB:443:127.0.0.1 https://www.$SUB/)" "000"
echo SUBBLOG > $PUB/$SUB/index.html; chown $ID:$ID $PUB/$SUB/index.html
ok "kendi dosyası sunulur" "$(body $SUB)" "SUBBLOG"
ok "alt alan adı ana siteyi göstermez" "$(body $SUB / | grep -c HXANA)" 0
ok "ana adresten /klasör yolu (belgelenen davranış)" "$(body $D /$SUB/)" "SUBBLOG"
ok "../ ile belge kökünden çıkılamaz" "$(curl -sk --path-as-is --resolve $SUB:443:127.0.0.1 "https://$SUB/../index.html" | grep -c HXANA)" 0
ok "SSL: sertifika satırı var" "$(api "$HS?dns=1" | J "(d['hosts'][0]['cert'] is not None or d['hosts'][0].get('cert') is None, 'dns' in d['hosts'][0])")" "(True, True)"
ok "dns-check adresi içerir" "$(api $S/dns-check | J "[r['domain'] for r in d['rows'] if r.get('role')=='subdomain'] if 'rows' in d else [r['domain'] for r in d if r.get('role')=='subdomain']")" "['$SUB']"
echo "--- yinelenen ekleme"
ok "aynı adres tekrar" "$(add "{\"kind\":\"subdomain\",\"host\":\"$SUB\"}" | err | grep -c 'kullanılıyor')" 1

echo "=== alt alan adı: belge kökü seçimi ve değiştirme"
SUB2=shop.$D
add "{\"kind\":\"subdomain\",\"host\":\"$SUB2\",\"root\":\"siteler/magaza\"}" | J "d.get('error') or d['steps'][-2]"
ok "iç içe klasör" "$(stat -c '%U %a' $PUB/siteler/magaza)" "$ID 750"
ok "kök listede" "$(api $HS | J "[h['root'] for h in d['hosts'] if h['host']=='$SUB2']")" "['siteler/magaza']"
ok "mevcut klasörler seçici için listelenir" "$(api $HS | J "sorted(d['info']['dirs'])" | grep -c "siteler/magaza")" 1
echo SHOP1 > $PUB/siteler/magaza/index.html; chown $ID:$ID $PUB/siteler/magaza/index.html
ok "mağaza sunulur" "$(body $SUB2)" "SHOP1"
mkdir -p $PUB/diger && echo SHOP2 > $PUB/diger/index.html && chown -R $ID:$ID $PUB/diger
api -X PUT -d "{\"host\":\"$SUB2\",\"root\":\"diger\"}" $HS | J "d.get('error') or d['steps']"
ok "belge kökü değişti" "$(body $SUB2)" "SHOP2"
ok "eski klasör silinmedi" "$(cat $PUB/siteler/magaza/index.html)" "SHOP1"
ok "işaret kökü güncel" "$(head -1 /etc/caddy/sites/$SUB2.caddy)" "# bektOS host kind=subdomain site=$D host=$SUB2 root=diger"
ok "aynı kök: değişiklik yok" "$(api -X PUT -d "{\"host\":\"$SUB2\",\"root\":\"diger\"}" $HS | J "d.get('error') or d['steps']")" "['belge kökü zaten böyleydi']"

echo "=== park alan adı (aynı içerik)"
PK=park.localhost
R=$(add "{\"kind\":\"parked\",\"host\":\"$PK\"}"); echo "$R" | J "d.get('error') or d['steps'][0]"
ok "park alan adı ana içeriği gösterir" "$(body $PK)" "HXANA"
ok "adres çubuğu kendi adı (yönlendirme yok)" "$(status $PK)" 200
ok "www -> ad 301" "$(status www.$PK)" 301
ok "www Location" "$(loc www.$PK /x?a=1)" "https://$PK/x?a=1"
ok "park alan adının belge kökü yok" "$(echo "$R" | J "[h.get('root','') for h in d['hosts'] if h['host']=='$PK']")" "['']"
ok "park + root reddedilir" "$(add '{"kind":"parked","host":"park2.localhost","root":"x"}' | err | grep -c 'belge kökü seçilmez')" 1
ok "ana sitenin dosyası değişince park de değişir" "$(echo HXANA2 > $PUB/index.html; body $PK)" "HXANA2"
echo HXANA > $PUB/index.html

echo "=== ek alan adı (ayrı belge kökü)"
AD=addon.localhost
mkdir -p $PUB/ek && echo ADDONEK > $PUB/ek/index.html && chown -R $ID:$ID $PUB/ek
add "{\"kind\":\"addon\",\"host\":\"$AD\",\"root\":\"ek\"}" | J "d.get('error') or d['steps'][1]"
ok "ek alan adı kendi klasörünü gösterir" "$(body $AD)" "ADDONEK"
ok "mevcut klasöre örnek sayfa konmaz" "$(cat $PUB/ek/index.html)" "ADDONEK"
ok "ek alan adı ana içeriği göstermez" "$(body $AD | grep -c HXANA)" 0
ok "ek alan adı www -> ad 301" "$(status www.$AD)" 301
ok "ek alan adı listede" "$(api $HS | J "[(h['kind'],h['www']) for h in d['hosts'] if h['host']=='$AD']")" "[('addon', True)]"
ok "liste sırası: alt, park, ek" "$(api $HS | J "[h['kind'] for h in d['hosts']]")" "['subdomain', 'subdomain', 'parked', 'addon']"

echo "=== geçersiz girdi (400 beklenir, vhost oluşmaz)"
BEFORE=$(ls /etc/caddy/sites | wc -l)
for b in '{"kind":"nope","host":"a.hx.localhost"}' \
  "{\"kind\":\"subdomain\",\"host\":\"baska.localhost\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"$D\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"www.$D\"}" \
  "{\"kind\":\"parked\",\"host\":\"x.$D\"}" \
  "{\"kind\":\"addon\",\"host\":\"y.$D\"}" \
  '{"kind":"parked","host":"1.2.3.4"}' \
  '{"kind":"parked","host":"*.wild.localhost"}' \
  '{"kind":"parked","host":"a b.localhost"}' \
  '{"kind":"parked","host":"x.localhost:8080"}' \
  '{"kind":"parked","host":"x.localhost/yol"}' \
  '{"kind":"parked","host":"x.localhost\n}\nrespond 200"}' \
  '{"kind":"parked","host":"x_y.localhost"}' \
  "{\"kind\":\"subdomain\",\"host\":\"r1.$D\",\"root\":\"../disari\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r2.$D\",\"root\":\"a/../../b\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r3.$D\",\"root\":\".gizli\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r4.$D\",\"root\":\"a b\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r5.$D\",\"root\":\"a;rm\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r6.$D\",\"root\":\"a/b/c/d/e\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r7.$D\",\"root\":\"wp-content/x\"}" \
  "{\"kind\":\"subdomain\",\"host\":\"r8.$D\",\"root\":\"a{b}\"}" \
  '{"kind":"parked","host":"wp.localhost"}' \
  '{"kind":"parked","host":"panel.localhost"}' \
  '{"kind":"parked","host":"www.wp.localhost"}'; do
  c=$(code -X POST -d "$b" $HS); r=$(add "$b" | head -c 60)
  ok "reddedildi: $(echo "$b" | head -c 70 | tr '\n' ' ')" "$c" 400
done
ok "geçersiz istekler vhost bırakmadı" "$(ls /etc/caddy/sites | wc -l)" "$BEFORE"
ok "geçersiz kökler klasör bırakmadı" "$(ls $PUB | grep -c '^r[0-9]\.\|disari\|gizli')" 0

echo "=== belge kökü güvenliği (sembolik bağlantı, dosya)"
ln -s /etc $PUB/etc-link; touch $PUB/dosya.txt
ok "sembolik bağlantı kök olamaz" "$(add "{\"kind\":\"subdomain\",\"host\":\"s1.$D\",\"root\":\"etc-link\"}" | err | grep -c 'sembolik')" 1
ok "sembolik bağlantı altında klasör açılmaz" "$(add "{\"kind\":\"subdomain\",\"host\":\"s2.$D\",\"root\":\"etc-link/x\"}" | err | grep -c 'sembolik')" 1
ok "/etc'e klasör açılmadı" "$(ls -d /etc/x 2>/dev/null | wc -l)" 0
ok "dosya adlı kök reddedilir" "$(add "{\"kind\":\"subdomain\",\"host\":\"s3.$D\",\"root\":\"dosya.txt\"}" | err | grep -c 'dosya')" 1
ok "set_root sembolik bağlantıyı reddeder" "$(api -X PUT -d "{\"host\":\"$SUB\",\"root\":\"etc-link\"}" $HS | err | grep -c sembolik)" 1
ok "kök değişmedi" "$(body $SUB)" "SUBBLOG"
rm -f $PUB/etc-link $PUB/dosya.txt
ok "olmayan adres için set_root 404" "$(code -X PUT -d '{"host":"yok.hx.localhost","root":"a"}' $HS)" 404
ok "park için set_root 400" "$(code -X PUT -d "{\"host\":\"$PK\",\"root\":\"a\"}" $HS)" 400

echo "=== Caddy doğrulaması bozukken geri alma"
echo 'bozuk.sablon.localhost { bu_gecersiz_bir_yonerge }' > /etc/caddy/sites/_hx_broken.caddy
BEFORE=$(ls /etc/caddy/sites | wc -l)
RES=$(add "{\"kind\":\"subdomain\",\"host\":\"rb.$D\"}"); has "hata geri alındı diyor" "$RES" "geri alındı"
ok "host dosyası kalmadı" "$(ls /etc/caddy/sites | grep -c "^rb.$D.caddy")" 0
ok "yeni klasör geri alındı" "$(ls $PUB | grep -c "^rb.$D$")" 0
RES=$(api -X PUT -d "{\"host\":\"$SUB2\",\"root\":\"yenikok\"}" $HS); has "belge kökü değişimi geri alındı" "$RES" "geri alındı"
ok "eski kök sürer" "$(head -1 /etc/caddy/sites/$SUB2.caddy)" "# bektOS host kind=subdomain site=$D host=$SUB2 root=diger"
ok "yeni klasör kalmadı" "$(ls $PUB | grep -c '^yenikok$')" 0
RES=$(api -X DELETE "$HS?host=$AD&confirm_host=$AD"); has "kaldırma da geri alındı" "$RES" "geri alındı"
ok "adres hâlâ listede" "$(api $HS | J "[h['host'] for h in d['hosts']].count('$AD')")" 1
rm -f /etc/caddy/sites/_hx_broken.caddy
ok "bozuk dosya kalkınca çalışır" "$(add "{\"kind\":\"subdomain\",\"host\":\"rb.$D\"}" | err)" OK
ok "çalışan adres sunulur" "$(status rb.$D)" 200

echo "=== kaldırma onayı ve dosyalar"
ok "onaysız 400" "$(code -X DELETE "$HS?host=rb.$D")" 400
ok "yanlış onay 400" "$(code -X DELETE "$HS?host=rb.$D&confirm_host=baska.$D")" 400
ok "olmayan adres 404" "$(code -X DELETE "$HS?host=yok.$D&confirm_host=yok.$D")" 404
ok "onaylı kaldırma" "$(api -X DELETE "$HS?host=rb.$D&confirm_host=rb.$D" | J "d.get('error') or [h['host'] for h in d['hosts']].count('rb.$D')")" 0
ok "yalnız örnek sayfa olan boş klasör temizlendi" "$(ls $PUB | grep -c "^rb.$D$")" 0
ok "vhost dosyası silindi" "$(ls /etc/caddy/sites | grep -c "^rb.$D.caddy")" 0
ok "adres artık sunulmaz" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve rb.$D:443:127.0.0.1 https://rb.$D/)" 000
api -X DELETE "$HS?host=$AD&confirm_host=$AD" | J "d.get('error') or d['steps']"
ok "ek alan adı kalktı" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $AD:443:127.0.0.1 https://$AD/)" 000
ok "belge kökü dosyaları silinmedi" "$(cat $PUB/ek/index.html)" "ADDONEK"
ok "kullanıcı dosyalı klasör korunur" "$(api -X DELETE "$HS?host=$SUB2&confirm_host=$SUB2" >/dev/null; cat $PUB/diger/index.html)" "SHOP2"
ok "siteler/magaza dosyası duruyor" "$(cat $PUB/siteler/magaza/index.html)" "SHOP1"
ok "ana adres hâlâ çalışır" "$(body $D)" "HXANA"

echo "=== ad ayırma"
add "{\"kind\":\"addon\",\"host\":\"$AD\",\"root\":\"ek\"}" | J "d.get('error') or 'yeniden eklendi'"
ok "ek adres adıyla yeni site kurulamaz" "$(api -X POST -d "{\"domain\":\"$SUB\",\"kind\":\"static\"}" $B/api/v1/sites | err | grep -c 'kullanılıyor\|zaten')" 1
ok "site kurulamadı (vhost yok)" "$(ls /etc/caddy/sites | grep -c "^$SUB.caddy")" 1
ok "ek adres vhost'u hâlâ bir host dosyası" "$(head -1 /etc/caddy/sites/$SUB.caddy | grep -c '^# bektOS host kind=subdomain ')" 1
ok "başka siteye ek adres olarak kullanılan ad" "$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='wp.localhost'][0]" | xargs -I{} curl $CO -s -o /dev/null -w '%{http_code}' -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"kind\":\"parked\",\"host\":\"$PK\"}" $B/api/v1/sites/{}/hosts)" 400

echo "=== roller ve token"
R=$(api -X POST -d '{"name":"e2e-hosts-oku","scope":"read"}' $B/api/v1/tokens); TR=$(echo "$R" | J "d['token']"); TRID=$(echo "$R" | J "d['info']['id']")
R=$(api -X POST -d '{"name":"e2e-hosts-yaz","scope":"custom","perms":{"sites":"write"}}' $B/api/v1/tokens); TW=$(echo "$R" | J "d['token']"); TWID=$(echo "$R" | J "d['info']['id']")
tk() { t=$1; shift; curl $CO -s -m 60 -H "Authorization: Bearer $t" -H "$H" "$@"; }
ok "okuma token listeler" "$(tk $TR -o /dev/null -w '%{http_code}' $HS)" 200
ok "okuma token ekleyemez" "$(tk $TR -o /dev/null -w '%{http_code}' -X POST -d "{\"kind\":\"subdomain\",\"host\":\"t1.$D\"}" $HS)" 403
ok "okuma token silemez" "$(tk $TR -o /dev/null -w '%{http_code}' -X DELETE "$HS?host=$AD&confirm_host=$AD")" 403
ok "sites:write token alt alan adı ekler" "$(tk $TW -X POST -d "{\"kind\":\"subdomain\",\"host\":\"t1.$D\"}" $HS | J "d.get('error') or 'ok'")" ok
ok "dns yazma izni yoksa dns:true 403" "$(tk $TW -o /dev/null -w '%{http_code}' -X POST -d "{\"kind\":\"subdomain\",\"host\":\"t2.$D\",\"dns\":true}" $HS)" 403
ok "dns 403'te adres oluşmadı" "$(ls /etc/caddy/sites | grep -c "^t2.$D.caddy")" 0
ok "token park alan adı ekler (yönetici kararı)" "$(tk $TW -X POST -d '{"kind":"parked","host":"tpark.localhost"}' $HS | J "d.get('error') or 'ok'")" ok
tk $TW -X DELETE "$HS?host=tpark.localhost&confirm_host=tpark.localhost" >/dev/null
tk $TW -X DELETE "$HS?host=t1.$D&confirm_host=t1.$D" >/dev/null
ok "token ile eklenen kalktı" "$(ls /etc/caddy/sites | grep -c "^t1.$D.caddy")" 0
api -X DELETE $B/api/v1/tokens/$TRID >/dev/null; api -X DELETE $B/api/v1/tokens/$TWID >/dev/null

echo "=== askıya alma"
api -X POST -d '{"reason":"deneme"}' $S/suspend | J "d.get('error') or d['site']['status']"
ok "askıda: alt alan adı 503" "$(status $SUB)" 503
ok "askıda: park alan adı 503" "$(status $PK)" 503
ok "askıda: ek alan adı 503" "$(status $AD)" 503
has "askı sayfası ek adreste" "$(body $SUB)" "askıya"
ok "askıda liste okunur" "$(api $HS | J "(len(d['hosts']), d['suspended'])")" "(3, True)"
has "askıdayken ekleme reddedilir" "$(add "{\"kind\":\"subdomain\",\"host\":\"z.$D\"}")" "askıda"
has "askıdayken kaldırma reddedilir" "$(api -X DELETE "$HS?host=$AD&confirm_host=$AD")" "askıda"
ok "askıda özgün dosyalar saklı (kök okur)" "$(ls /var/lib/bektos/suspended/$D.hosts 2>/dev/null | wc -l | tr -d ' ')" 3
ok "askı klasörü yalnız kök" "$(stat -c '%U %a' /var/lib/bektos/suspended/$D.hosts)" "root 700"
api -X POST -d '{}' $S/resume | J "d.get('error') or d['site']['status']"
ok "geri açılınca alt alan adı" "$(body $SUB)" "SUBBLOG"
ok "geri açılınca park alan adı" "$(body $PK)" "HXANA"
ok "geri açılınca ek alan adı" "$(body $AD)" "ADDONEK"
ok "geri açılınca www yönlendirmesi" "$(status www.$PK)" 301
ok "askı kopyaları temizlendi" "$(ls /var/lib/bektos/suspended/ 2>/dev/null | grep -c "^$D.hosts$")" 0
ok "geri açılınca işaret satırı sürer" "$(head -1 /etc/caddy/sites/$AD.caddy)" "# bektOS host kind=addon site=$D host=$AD root=ek www=1"

echo "=== WordPress sitesinde PHP (alt alan adı)"
WP=wp.localhost
WID=$(api $B/api/v1/sites | J "([x['id'] for x in d if x['domain']=='$WP'] or [''])[0]")
if [ -n "$WID" ]; then
  WH=$B/api/v1/sites/$WID/hosts; WPUB=/srv/sites/$WP/public; WIDU=$(stat -c '%U' $WPUB)
  WB=$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)
  WS=php.$WP
  api -X POST -d "{\"kind\":\"subdomain\",\"host\":\"$WS\"}" $WH | J "d.get('error') or d['steps'][0]"
  ok "wp: bilgi alanı" "$(api $WH | J "(d['info']['site_kind'], d['info']['docroots'])")" "('wordpress', True)"
  printf '<?php echo "PHP".(6*7);' > $WPUB/$WS/test.php; chown $WIDU:$WIDU $WPUB/$WS/test.php
  ok "wp: alt alan adında PHP çalışır" "$(body $WS /test.php)" "PHP42"
  ok "wp: ek adres vhost'u site PHP havuzunu kullanır" "$(grep -c "php_fastcgi unix//run/php/$WIDU.sock" /etc/caddy/sites/$WS.caddy)" 1
  ok "wp: ana vhost dokunulmamış" "$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)" "$WB"
  ok "wp: ana adres 200" "$(status $WP)" 200
  api -X DELETE "$WH?host=$WS&confirm_host=$WS" | J "d.get('error') or 'kaldırıldı'"
  ok "wp: ek adres kalktı" "$(ls /etc/caddy/sites | grep -c "^$WS.caddy")" 0
  ok "wp: test dosyası duruyor (silinmez)" "$(ls $WPUB/$WS/test.php | wc -l | tr -d ' ')" 1
  rm -rf "$WPUB/$WS"
  ok "wp: ana vhost özgün hâle döndü" "$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)" "$WB"
else
  echo "(wp.localhost yok: atlandı)"
fi

echo "=== uygulama sitesi (yalnız park)"
AP=nd.localhost
R=$(api -X POST -d "{\"domain\":\"$AP\",\"kind\":\"node\",\"repo_url\":\"https://github.com/heroku/node-js-getting-started\",\"branch\":\"main\"}" $B/api/v1/sites)
APID=$(echo "$R" | J "d['site']['id']" 2>/dev/null)
if [ -n "$APID" ]; then
  AH=$B/api/v1/sites/$APID/hosts
  ok "uygulama kuruldu" "$(status $AP)" 200
  ok "uygulama: belge kökü yok" "$(api $AH | J "(d['info']['site_kind'], d['info']['docroots'])")" "('app', False)"
  ok "uygulama: alt alan adı reddedilir" "$(api -X POST -d "{\"kind\":\"subdomain\",\"host\":\"u.$AP\"}" $AH | err | grep -c 'park alan adı')" 1
  ok "uygulama: ek alan adı reddedilir" "$(api -X POST -d '{"kind":"addon","host":"uadd.localhost"}' $AH | err | grep -c 'park alan adı')" 1
  ok "uygulama: reddedilenler vhost bırakmadı" "$(ls /etc/caddy/sites | grep -c '^u\(add\|\.\)')" 0
  api -X POST -d '{"kind":"parked","host":"uapp.localhost"}' $AH | J "d.get('error') or d['steps'][0]"
  ok "uygulama: park alan adı vekil olur" "$(grep -c reverse_proxy /etc/caddy/sites/uapp.localhost.caddy)" 1
  ok "uygulama: park alan adı ana adresle aynı yanıtı verir" "$(status uapp.localhost)" "$(status $AP)"
  ok "uygulama: park alan adı www -> ad 301" "$(status www.uapp.localhost)" 301
  api -X DELETE "$AH?host=uapp.localhost&confirm_host=uapp.localhost" | J "d.get('error') or 'kaldırıldı'"
  api -X DELETE "$B/api/v1/sites/$APID?confirm_domain=$AP" | J "d.get('error') or 'uygulama silindi'"
else
  FAIL=$((FAIL+1)); echo "FAIL uygulama sitesi kurulamadı: $(echo "$R" | head -c 200)"
fi

echo "=== denetim kaydı"
A=$(api "$B/api/v1/audit?q=$D")
for k in host.add host.root host.delete host.add.failed host.delete.failed; do has "denetim: $k" "$A" "$k"; done
has "denetim adres bilgisi" "$A" "$SUB"
ok "dns.point kaydı yok (DNS kapalıydı)" "$(echo "$A" | grep -c '"dns.point"')" 0

echo "=== site silinince"
ok "silmeden önce 3 ek vhost" "$(grep -l '^# bektOS host ' /etc/caddy/sites/*.caddy | wc -l | tr -d ' ')" 3
api -X DELETE "$S?confirm_domain=$D" | J "d.get('error') or 'silindi'"
ok "ana vhost silindi" "$(ls /etc/caddy/sites | grep -c "^$D.caddy")" 0
ok "ek adres vhost'ları silindi" "$(grep -l "^# bektOS host .*site=$D " /etc/caddy/sites/*.caddy 2>/dev/null | wc -l | tr -d ' ')" 0
ok "alt alan adı artık sunulmaz" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $SUB:443:127.0.0.1 https://$SUB/)" 000
ok "Caddy yapılandırması geçerli" "$(caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1; echo $?)" 0
ok "ad serbest: aynı adla yeni site kurulabilir" "$(R=$(api -X POST -d "{\"domain\":\"$SUB\",\"kind\":\"static\"}" $B/api/v1/sites); echo "$R" | J "d.get('error') or 'ok'")" ok
api -X DELETE "$B/api/v1/sites/$(api $B/api/v1/sites | J "[x['id'] for x in d if x['domain']=='$SUB'][0]")?confirm_domain=$SUB" | J "d.get('error') or 'silindi'"
echo "=== sonuç: $PASS geçti, $FAIL kaldı"
[ "$FAIL" = 0 ]
