#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Site bazlı IP engeli, izin listesi, yalnız-izinli kip, hotlink koruması,
# yönlendirme/bakım ile sıra, Caddy doğrulaması bozukken geri alma, askı, silme.
# Kendi statik sitesini (ipb.localhost) kurar ve siler; wp.localhost varsa PHP vhost'unda da kısaca dener (iz bırakmaz).
# Kaynak adres olarak 127.0.0.x kullanılır (curl --interface): Caddy'nin remote_ip'si bu adrestir.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
PASS=0; FAIL=0
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: beklenen '$3' gelen '$2'"; fi; }
has() { if echo "$2" | grep -q -- "$3"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: '$3' yok: $(echo "$2" | head -c 200)"; fi; }
D=ipb.localhost
# st <yol> [kaynak-ip] [Referer]: durum kodu
st() { local src=${2:-127.0.0.1}; local ref=${3:-}; if [ -n "$ref" ]; then curl -sk -o /dev/null -w '%{http_code}' --interface $src --resolve $D:443:127.0.0.1 -H "Referer: $ref" "https://$D$1"; else curl -sk -o /dev/null -w '%{http_code}' --interface $src --resolve $D:443:127.0.0.1 "https://$D$1"; fi; }
hdrs() { curl -sk -D- -o /dev/null --resolve $D:443:127.0.0.1 "$@"; }

echo "=== kur"
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"static\"}" $B/api/v1/sites); echo "$R" | J "d.get('error') or 'kuruldu'"
SID=$(echo "$R" | J "d['site']['id']"); S=$B/api/v1/sites/$SID; IP=$S/ipblock
VH=/etc/caddy/sites/$D.caddy
PUB=/srv/sites/$D/public
mkdir -p $PUB/wp-admin $PUB/private
echo "ana sayfa" > $PUB/index.html; echo PNGDATA > $PUB/a.png; echo "x" > $PUB/b.jpg; echo "yonetim" > $PUB/wp-admin/x.html; echo "ajax" > $PUB/wp-admin/admin-ajax.php; echo "gizli" > $PUB/private/y.html
chmod -R a+rX $PUB
ok "başlangıç ana sayfa" "$(st /)" 200
ok "boş yapılandırma" "$(api $IP | J "(len(d['deny']),len(d['allow']),d['allow_only'],d['hotlink']['enabled'],d['client_ip'],d['your_status'])")" "(0, 0, False, False, '127.0.0.1', '')"
cp $VH /tmp/ipb.orig.caddy

echo "=== IP engeli"
R=$(api -X POST -d '{"value":"127.0.0.2","note":"deneme saldırganı"}' $IP/deny); echo "$R" | J "d.get('error') or d['steps']"
ok "engelli IP 403" "$(st / 127.0.0.2)" 403
ok "başka IP etkilenmez" "$(st / 127.0.0.1)" 200
ok "başka IP etkilenmez (127.0.0.3)" "$(st / 127.0.0.3)" 200
ok "engelli IP her yolda 403" "$(st /a.png 127.0.0.2)" 403
ok "gövde Forbidden" "$(curl -sk --interface 127.0.0.2 --resolve $D:443:127.0.0.1 https://$D/)" "Forbidden"
ok "not geri okunur" "$(api $IP | J "d['deny'][0]['note']")" "deneme saldırganı"
has "kendi IP'yi kapsayan aralık onay ister" "$(api -X POST -d '{"value":"127.0.0.0/30"}' $IP/deny)" "confirm_domain"
ok "onaysız aralık yazılmadı" "$(st / 127.0.0.1)" 200
has "yanlış alan adı onayı kabul edilmez" "$(api -X POST -d '{"value":"127.0.0.1","confirm_domain":"baska.localhost"}' $IP/deny)" "confirm_domain"
ok "alan adı onayıyla kendi IP engellenir" "$(api -X POST -d "{\"value\":\"127.0.0.1\",\"confirm_domain\":\"$D\"}" $IP/deny | J "d.get('error') or 'ok'")" ok
ok "kendi IP artık 403" "$(st / 127.0.0.1)" 403
ok "görünüm kendi durumunu söyler" "$(api $IP | J "d['your_status']")" deny
echo "--- izin listesi engelden muaftır"
ok "izinli listeye ekle" "$(api -X POST -d '{"value":"127.0.0.1","note":"ben"}' $IP/allow | J "d.get('error') or 'ok'")" ok
ok "izinli IP engele rağmen geçer" "$(st / 127.0.0.1)" 200
ok "görünüm: izinli" "$(api $IP | J "d['your_status']")" allow
ok "engelli yine 403 (127.0.0.2)" "$(st / 127.0.0.2)" 403
ok "izinli listeden çıkar" "$(api -X DELETE "$IP/allow?value=127.0.0.1" | J "d.get('error') or 'ok'")" ok
ok "çıkarılınca yine engelli" "$(st / 127.0.0.1)" 403
ok "engeli kaldır" "$(api -X DELETE "$IP/deny?value=127.0.0.1" | J "d.get('error') or 'ok'")" ok
ok "kaldırılınca geçer" "$(st / 127.0.0.1)" 200
has "olmayan engel silinemez" "$(api -X DELETE "$IP/deny?value=127.0.0.1")" "listede yok"
echo "--- CIDR ve IPv6"
api -X POST -d '{"value":"127.0.0.4/30"}' $IP/deny >/dev/null
ok "CIDR 127.0.0.4" "$(st / 127.0.0.4)" 403
ok "CIDR 127.0.0.7" "$(st / 127.0.0.7)" 403
ok "CIDR dışı 127.0.0.8" "$(st / 127.0.0.8)" 200
ok "CIDR kanonik yazılır" "$(api -X POST -d '{"value":"127.0.0.9/29"}' $IP/deny | J "sorted(e['value'] for e in d['config']['deny'])")" "['127.0.0.2', '127.0.0.4/30', '127.0.0.8/29']"
ok "IPv6 yerel adres engellenir" "$(api -X POST -d '{"value":"::1"}' $IP/deny | J "d.get('error') or 'ok'")" "ok"
ok "IPv6 engeli Caddy'de" "$(grep -c 'remote_ip .*::1' $VH)" 1
api -X DELETE "$IP/deny?value=127.0.0.2" >/dev/null; api -X DELETE "$IP/deny?value=::1" >/dev/null; api -X DELETE "$IP/deny?value=127.0.0.8/29" >/dev/null; api -X DELETE "$IP/deny?value=127.0.0.4/30" >/dev/null

echo "--- geçersiz girdi (400 beklenir)"
for b in '{"value":"abc"}' '{"value":"1.2.3.4; reload"}' '{"value":"0.0.0.0/0"}' '{"value":"::/0"}' '{"value":"224.0.0.1"}' '{"value":"1.2.3.4/33"}' '{"value":""}' '{"value":"1.2.3.4\n}\nrespond 200"}' \
  '{"value":"1.2.3.4","note":"a\nb"}' '{"value":"{http.request.remote}"}' '{"value":"1.2.3.4 5.6.7.8"}' '{"value":"1.2.3.4","bilinmeyen":1}'; do
  ok "reddedildi: $(echo "$b" | head -c 40 | tr '\n' ' ')" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "$b" $IP/deny)" 400
done
has "çok geniş aralık onay ister" "$(api -X POST -d '{"value":"100.0.0.0/8"}' $IP/deny)" "confirm_domain"
ok "/16 onay istemez" "$(api -X POST -d '{"value":"100.1.0.0/16"}' $IP/deny | J "d.get('error') or 'ok'")" ok
api -X DELETE "$IP/deny?value=100.1.0.0/16" >/dev/null
ok "hepsi kalkınca vhost eski hâline döndü" "$(diff /tmp/ipb.orig.caddy $VH >/dev/null && echo aynı || echo fark)" "aynı"
ok "hiç kural kalmadı" "$(grep -c 'remote_ip' $VH)" 0

echo "=== yönlendirme ve bakım ile sıra"
api -X POST -d '{"value":"127.0.0.2"}' $IP/deny >/dev/null
api -X PUT -d '{"from":"/eski","to":"/yeni"}' $S/redirects/rules >/dev/null
ok "normal ziyaretçi yönlendirilir" "$(st /eski 127.0.0.1)" 301
ok "engelli ziyaretçi 403 görür (yönlendirilmez)" "$(st /eski 127.0.0.2)" 403
ok "bloklar sıralı: önce IP engeli" "$(awk '/BEGIN bektOS ipblock/{a=NR} /BEGIN bektOS redirects/{b=NR} END{print (a>0 && b>0 && a<b) ? "sıralı" : "sırasız"}' $VH)" sıralı
api -X PUT -d "{\"enabled\":true,\"confirm_domain\":\"$D\"}" $S/redirects/maintenance >/dev/null
ok "bakımda normal ziyaretçi 503" "$(st / 127.0.0.1)" 503
ok "bakımda engelli ziyaretçi 403" "$(st / 127.0.0.2)" 403
api -X POST -d '{"value":"127.0.0.6"}' $IP/deny >/dev/null   # IP engeli sonradan değişince sıra bozulmaz
ok "IP güncellenince sıra korunur" "$(awk '/BEGIN bektOS ipblock/{a=NR} /BEGIN bektOS redirects/{b=NR} END{print (a>0 && b>0 && a<b) ? "sıralı" : "sırasız"}' $VH)" sıralı
api -X PUT -d '{"enabled":false}' $S/redirects/maintenance >/dev/null
api -X DELETE "$S/redirects/rules?from=/eski" >/dev/null
ok "bakım kapandı" "$(st / 127.0.0.1)" 200
ok "bakım ayarı ve IP engeli birlikte okunur" "$(api $IP | J "len(d['deny'])")" 2

echo "=== yalnız izinli IP'ler kipi"
has "izinli listesiz kip açılamaz" "$(api -X PUT -d "{\"allow_only\":true,\"confirm_domain\":\"$D\"}" $IP/mode)" "en az bir"
has "alan adı onayı ister" "$(api -X PUT -d '{"allow_only":true}' $IP/mode)" "confirm_domain"
ok "kip kapalı kaldı" "$(st / 127.0.0.1)" 200
api -X POST -d '{"value":"127.0.0.5","note":"ofis"}' $IP/allow >/dev/null
ok "tüm site kipi açılır" "$(api -X PUT -d "{\"allow_only\":true,\"confirm_domain\":\"$D\"}" $IP/mode | J "d.get('error') or 'ok'")" ok
ok "izinli olmayan 403" "$(st / 127.0.0.1)" 403
ok "izinli IP geçer" "$(st / 127.0.0.5)" 200
ok "engelli IP 403 (kip açıkken de)" "$(st / 127.0.0.2)" 403
ok "kip açıkken görünüm: kapalı" "$(api $IP | J "d['your_status']")" closed
has "son izinli IP silinemez" "$(api -X DELETE "$IP/allow?value=127.0.0.5")" "en az bir"
echo "--- yol kısıtı"
ok "yol kısıtı: /wp-admin, /private" "$(api -X PUT -d "{\"allow_only\":true,\"paths\":[\"/wp-admin/\",\"/private\"],\"confirm_domain\":\"$D\"}" $IP/mode | J "d.get('error') or d['config']['only_paths']")" "['/wp-admin', '/private']"
ok "kısıtsız yol açık" "$(st / 127.0.0.1)" 200
ok "kısıtlı yol 403 (/wp-admin/x.html)" "$(st /wp-admin/x.html 127.0.0.1)" 403
ok "kısıtlı yol 403 (/private/y.html)" "$(st /private/y.html 127.0.0.1)" 403
ok "kısıtlı yol izinli IP'ye açık" "$(st /private/y.html 127.0.0.5)" 200
ok "admin-ajax.php her zaman açık" "$(st /wp-admin/admin-ajax.php 127.0.0.1)" 200
ok "benzer yol kısıtlanmaz (/privatex)" "$(st /privatex 127.0.0.1)" 404
ok "büyük/küçük harf" "$(st /WP-ADMIN/x.html 127.0.0.1)" 403
has "geçersiz yol reddedilir" "$(api -X PUT -d "{\"allow_only\":true,\"paths\":[\"/a*\"],\"confirm_domain\":\"$D\"}" $IP/mode)" "joker"
ok "kipi kapat (onaysız)" "$(api -X PUT -d '{"allow_only":false}' $IP/mode | J "d.get('error') or d['config']['allow_only']")" False
ok "kapanınca herkes geçer" "$(st /wp-admin/x.html 127.0.0.1)" 200
ok "izinli liste saklanır" "$(api $IP | J "len(d['allow'])")" 1
api -X DELETE "$IP/allow?value=127.0.0.5" >/dev/null
api -X DELETE "$IP/deny?value=127.0.0.2" >/dev/null; api -X DELETE "$IP/deny?value=127.0.0.6" >/dev/null

echo "=== hotlink koruması"
ok "varsayılan uzantılar listelenir" "$(api $IP | J "'jpg' in d['hotlink']['extensions'] and 'jpg' in d['default_extensions']")" True
ok "hotlink açılır" "$(api -X PUT -d '{"enabled":true,"allowed":["Ortak.Example.org"]}' $IP/hotlink | J "d.get('error') or d['config']['hotlink']['allowed']")" "['ortak.example.org']"
ok "Referer'sız istek geçer" "$(st /a.png)" 200
ok "başka siteden 403" "$(st /a.png 127.0.0.1 https://kotu.example.net/sayfa)" 403
ok "kendi adresinden geçer" "$(st /a.png 127.0.0.1 https://$D/sayfa)" 200
ok "kendi alt alan adından geçer" "$(st /a.png 127.0.0.1 https://www.$D/)" 200
ok "izinli ortak siteden geçer" "$(st /a.png 127.0.0.1 https://ortak.example.org/x)" 200
ok "izinli ortağın alt alanından geçer" "$(st /b.jpg 127.0.0.1 http://cdn.ortak.example.org:8080/x?y=1)" 200
ok "benzer alan adı geçmez" "$(st /a.png 127.0.0.1 https://ortak.example.org.kotu.net/)" 403
ok "yola gömülü alan adı geçmez" "$(st /a.png 127.0.0.1 https://kotu.net/https://$D/)" 403
ok "kullanıcı@ hilesi geçmez" "$(st /a.png 127.0.0.1 https://$D@kotu.net/)" 403
ok "büyük harfli uzantı korunur" "$(cp $PUB/a.png $PUB/C.PNG; st /C.PNG 127.0.0.1 https://kotu.example.net/)" 403
ok "korunmayan tür geçer (.html)" "$(st /index.html 127.0.0.1 https://kotu.example.net/)" 200
ok "Vary: Referer eklenir" "$(hdrs https://$D/a.png | grep -ic '^vary: .*referer')" 1
ok "Referer'sız engel açılır" "$(api -X PUT -d '{"enabled":true,"allowed":["ortak.example.org"],"block_empty":true}' $IP/hotlink | J "d.get('error') or 'ok'")" ok
ok "Referer'sız artık 403" "$(st /a.png)" 403
ok "kendi sitesinden yine geçer" "$(st /a.png 127.0.0.1 https://$D/)" 200
ok "dar uzantı listesi" "$(api -X PUT -d '{"enabled":true,"extensions":[".PNG"]}' $IP/hotlink | J "d.get('error') or d['config']['hotlink']['extensions']")" "['png']"
ok "listede olmayan jpg geçer" "$(st /b.jpg 127.0.0.1 https://kotu.example.net/)" 200
ok "listedeki png 403" "$(st /a.png 127.0.0.1 https://kotu.example.net/)" 403
for b in '{"enabled":true,"extensions":["jp g"]}' '{"enabled":true,"extensions":["a|b"]}' '{"enabled":true,"allowed":["kotu.com\nrespond 200"]}' '{"enabled":true,"allowed":["http://x.com"]}' '{"enabled":true,"allowed":["x.com)|(.*"]}'; do
  ok "hotlink reddedildi: $(echo "$b" | head -c 40 | tr '\n' ' ')" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d "$b" $IP/hotlink)" 400
done
ok "kapatınca geçer" "$(api -X PUT -d '{"enabled":false}' $IP/hotlink | J "d.get('error') or 'ok'")" ok
ok "kapalıyken 403 yok" "$(st /a.png 127.0.0.1 https://kotu.example.net/)" 200
ok "kapalıyken ayar saklanır" "$(api $IP | J "(d['hotlink']['enabled'], d['hotlink']['extensions'])")" "(False, ['png'])"
ok "kapalıyken kural yok" "$(grep -c 'bkhl' $VH)" 0

echo "=== geri alma: Caddy doğrulaması başarısız olursa"
sum_before=$(md5sum $VH | cut -d' ' -f1)
echo 'ipb-bozuk.localhost { bilinmeyen_yonerge }' > /etc/caddy/sites/_ipb_broken.caddy
RES=$(api -X POST -d '{"value":"127.0.0.9"}' $IP/deny); echo "$RES" | J "d.get('error')"
has "hata iletisi" "$RES" "geri alındı"
ok "vhost değişmedi" "$(md5sum $VH | cut -d' ' -f1)" "$sum_before"
has "hotlink için de geri alındı" "$(api -X PUT -d '{"enabled":true}' $IP/hotlink)" "geri alındı"
ok "hotlink açılmadı" "$(st /a.png 127.0.0.1 https://kotu.example.net/)" 200
rm -f /etc/caddy/sites/_ipb_broken.caddy
ok "bozuk dosya kalktıktan sonra çalışır" "$(api -X POST -d '{"value":"127.0.0.9"}' $IP/deny | J "d.get('error') or 'ok'")" ok
api -X DELETE "$IP/deny?value=127.0.0.9" >/dev/null

echo "=== askıdaki site"
api -X POST -d '{"value":"127.0.0.2"}' $IP/deny >/dev/null
api -X POST -d '{"reason":"deneme"}' $S/suspend | J "d.get('error') or d['site']['status']"
ok "askıdayken okunur" "$(api $IP | J "(len(d['deny']), d['suspended'])")" "(1, True)"
has "askıdayken yazılmaz" "$(api -X POST -d '{"value":"127.0.0.3"}' $IP/deny)" "askıya"
has "askıdayken kip açılmaz" "$(api -X PUT -d '{"allow_only":false}' $IP/mode)" "askıya"
has "askıdayken hotlink değişmez" "$(api -X PUT -d '{"enabled":true}' $IP/hotlink)" "askıya"
ok "askıdayken askı sayfası" "$(st / 127.0.0.1)" 503
api -X POST -d '{}' $S/resume | J "d.get('error') or d['site']['status']"
ok "geri açılınca engel sürer" "$(st / 127.0.0.2)" 403
ok "geri açılınca diğerleri geçer" "$(st / 127.0.0.1)" 200
api -X DELETE "$IP/deny?value=127.0.0.2" >/dev/null

echo "=== yetki"
TR=$(api -X POST -d '{"name":"ipb-okur","scope":"read"}' $B/api/v1/tokens); RO=$(echo "$TR" | J "d['token']"); TID=$(echo "$TR" | J "d['info']['id']")
ok "salt okunur token okur" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $RO" $IP)" 200
ok "salt okunur token yazamaz" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X POST -H "$H" -H "Authorization: Bearer $RO" -d '{"value":"127.0.0.9"}' $IP/deny)" 403
ok "salt okunur token hotlink yazamaz" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -H "$H" -H "Authorization: Bearer $RO" -d '{"enabled":true}' $IP/hotlink)" 403
api -X DELETE $B/api/v1/tokens/$TID >/dev/null

echo "=== WordPress (PHP vhost) varsa"
WP=wp.localhost
WID=$(api $B/api/v1/sites | J "([x['id'] for x in d if x['domain']=='$WP'] or [''])[0]")
if [ -n "$WID" ]; then
  W=$B/api/v1/sites/$WID/ipblock
  WB=$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)
  wst() { curl -sk -o /dev/null -w '%{http_code}' --interface ${2:-127.0.0.1} --resolve $WP:443:127.0.0.1 "https://$WP$1"; }
  api -X POST -d '{"value":"127.0.0.2"}' $W/deny | J "d.get('error') or 'ok'"
  ok "wp engelli IP 403" "$(wst / 127.0.0.2)" 403
  ok "wp diğer IP geçer" "$(wst / 127.0.0.1)" 200
  api -X POST -d '{"value":"127.0.0.5"}' $W/allow >/dev/null
  api -X PUT -d "{\"allow_only\":true,\"paths\":[\"/wp-login.php\",\"/wp-admin\"],\"confirm_domain\":\"$WP\"}" $W/mode | J "d.get('error') or 'ok'"
  ok "wp giriş sayfası izinsiz IP'ye kapalı" "$(wst /wp-login.php 127.0.0.1)" 403
  ok "wp giriş sayfası izinli IP'ye açık" "$(wst /wp-login.php 127.0.0.5)" 200
  ok "wp ön yüz açık" "$(wst / 127.0.0.1)" 200
  ok "wp admin-ajax kısıtlanmaz (403 değil)" "$([ "$(wst /wp-admin/admin-ajax.php 127.0.0.1)" != 403 ] && echo açık || echo kapalı)" açık
  api -X PUT -d '{"allow_only":false}' $W/mode >/dev/null
  api -X DELETE "$W/deny?value=127.0.0.2" >/dev/null; api -X DELETE "$W/allow?value=127.0.0.5" >/dev/null
  # hotlink ayarı yorum olarak kalır; vhost'tan tamamen temizle (yalnız bu betiğin bıraktığı blok)
  python3 - "$WP" <<'PY'
import sys
p="/etc/caddy/sites/%s.caddy"%sys.argv[1]
s=open(p).read()
i=s.find("\t# BEGIN bektOS ipblock\n"); j=s.find("\t# END bektOS ipblock\n")
if i>=0 and j>i: s=s[:i]+s[j+len("\t# END bektOS ipblock\n"):]
open(p,"w").write(s)
PY
  systemctl reload caddy
  ok "wp vhost özgün hâle döndü" "$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)" "$WB"
else
  echo "(wp.localhost yok: atlandı)"
fi

echo "=== denetim kaydı"
A=$(api "$B/api/v1/audit?q=$D")
for k in ipblock.deny.add ipblock.deny.delete ipblock.allow.add ipblock.allow.delete ipblock.mode ipblock.hotlink ipblock.deny.add.failed; do has "denetim: $k" "$A" "$k"; done

echo "=== sil"
api -X DELETE "$S?confirm_domain=$D" | J "d.get('error') or 'silindi'"
ok "vhost silindi" "$(ls /etc/caddy/sites | grep -c "^$D.caddy")" 0
echo "=== sonuç: $PASS geçti, $FAIL kaldı"
[ "$FAIL" = 0 ]
