#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Site güvenlik sekmesi: dizin koruması (Caddy basic_auth; /sites/{id}/protect)
# ve onun IP izin listesi kipi + hotlink ile birlikte çalışması. e2e-ipblock.sh'in kapsadığı tek başına IP engeli/izin listesi/hotlink
# burada yinelenmez; yalnız dizin koruması ile birleşimleri denenir. Kendi statik sitesini (e2esecsite.localhost) kurar ve siler.
# Kaynak adres olarak 127.0.0.x kullanılır (curl --interface).
set -u
W=$(mktemp -d /tmp/e2esecsite.XXXXXX); cd "$W"
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
PASS=0; FAIL=0
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "PASS $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: beklenen '$3' gelen '$2'"; fi; }
has() { if echo "$2" | grep -q -- "$3"; then PASS=$((PASS+1)); echo "PASS $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: '$3' yok: $(echo "$2" | head -c 200)"; fi; }
D=e2esecsite.localhost; BROKEN=/etc/caddy/sites/_e2esecsite_broken.caddy
PW1="Pw1-$(head -c 9 /dev/urandom | base64 | tr -dc 'A-Za-z0-9')x"
PW2="Pw2-$(head -c 9 /dev/urandom | base64 | tr -dc 'A-Za-z0-9')x"
sid_of() { api $B/api/v1/sites | J "next((str(x['id']) for x in d if x['domain']=='$1'),'')"; }
# st <yol> [curl seçenekleri...]: durum kodu; kaynak adres için SRC=127.0.0.x ön eki kullanılır
st() { local p=$1; shift; curl -sk -o /dev/null -w '%{http_code}' --interface ${SRC:-127.0.0.1} --resolve $D:443:127.0.0.1 "$@" "https://$D$p"; }
TID=""
cleanup() {
  rm -f $BROKEN
  [ -n "$TID" ] && api -X DELETE $B/api/v1/tokens/$TID >/dev/null
  i=$(sid_of $D); [ -n "$i" ] && api -X DELETE $B/api/v1/sites/$i?confirm_domain=$D >/dev/null
  cd /tmp; rm -rf "$W"
}
trap cleanup EXIT
rm -f $BROKEN
i=$(sid_of $D); [ -n "$i" ] && api -X DELETE $B/api/v1/sites/$i?confirm_domain=$D >/dev/null

echo "=== kur"
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"static\"}" $B/api/v1/sites); echo "$R" | J "d.get('error') or 'kuruldu'"
SID=$(echo "$R" | J "d['site']['id']"); S=$B/api/v1/sites/$SID; P=$S/protect; IP=$S/ipblock
VH=/etc/caddy/sites/$D.caddy; PUB=/srv/sites/$D/public
mkdir -p $PUB/private $PUB/admin $PUB/privatex
echo ana > $PUB/index.html; echo gizli > $PUB/private/y.html; echo yonetim > $PUB/admin/z.html; echo acik > $PUB/privatex/q.html; echo PNGDATA > $PUB/a.png
chmod -R a+rX $PUB
cp $VH $W/orig.caddy
ok "başlangıç ana sayfa" "$(st /)" 200
ok "başlangıçta kural yok" "$(api $P | J "d['rules']")" "[]"

echo "=== dizin koruması"
ok "ekle /private" "$(api -X POST -d "{\"path\":\"/private\",\"user\":\"ali\",\"password\":\"$PW1\"}" $P | J "d.get('error') or d['rules']")" "[{'path': '/private', 'user': 'ali'}]"
ok "parolasız 401" "$(st /private/y.html)" 401
ok "401 yanıtında WWW-Authenticate" "$(curl -sk -D- -o /dev/null --resolve $D:443:127.0.0.1 https://$D/private/y.html | grep -ic '^www-authenticate: basic')" 1
ok "doğru parola 200" "$(st /private/y.html -u ali:$PW1)" 200
ok "yanlış parola 401" "$(st /private/y.html -u ali:yanlis-parola)" 401
ok "yanlış kullanıcı 401" "$(st /private/y.html -u veli:$PW1)" 401
ok "dizin kökü de korunur" "$(st /private)" 401
ok "dizin kökü doğru parolayla geçer (404/301/200, 401 değil)" "$([ "$(st /private/ -u ali:$PW1)" != 401 ] && echo geçti || echo takıldı)" geçti
ok "korumasız yol açık" "$(st /)" 200
ok "benzer ad korumasız (/privatex)" "$(st /privatex/q.html)" 200
ok "korumasız statik dosya açık" "$(st /a.png)" 200
ok "vhost'ta düz parola yok" "$(grep -c -- "$PW1" $VH)" 0
ok "vhost'ta bcrypt özeti var" "$(grep -c '\$2[aby]\$' $VH)" 1
ok "vhost'ta koruma bloğu var" "$(grep -c 'BEGIN bektOS protect' $VH)" 1
echo "--- ikinci yol ve değiştirme"
api -X POST -d "{\"path\":\"/admin/\",\"user\":\"mudur\",\"password\":\"$PW2\"}" $P >/dev/null
ok "iki kural listelenir" "$(api $P | J "sorted(r['path'] for r in d['rules'])")" "['/admin/', '/private']"
ok "/admin korunur" "$(st /admin/z.html)" 401
ok "kurallar ayrı kimlik: /admin için /private kullanıcısı olmaz" "$(st /admin/z.html -u ali:$PW1)" 401
ok "/admin kendi kullanıcısıyla geçer" "$(st /admin/z.html -u mudur:$PW2)" 200
ok "/private için /admin kullanıcısı olmaz" "$(st /private/y.html -u mudur:$PW2)" 401
ok "aynı yol (sonda /) yeniden eklenince değişir" "$(api -X POST -d "{\"path\":\"/private/\",\"user\":\"veli\",\"password\":\"$PW2\"}" $P | J "d.get('error') or len(d['rules'])")" 2
ok "eski kullanıcı artık geçmez" "$(st /private/y.html -u ali:$PW1)" 401
ok "yeni kullanıcı geçer" "$(st /private/y.html -u veli:$PW2)" 200
ok "listede yinelenen yol yok" "$(api $P | J "sorted(r['user'] for r in d['rules'])")" "['mudur', 'veli']"
echo "--- tüm site koruması (/)"
ok "kök yol eklenir" "$(api -X POST -d "{\"path\":\"/\",\"user\":\"kok\",\"password\":\"$PW1\"}" $P | J "d.get('error') or len(d['rules'])")" 3
ok "ana sayfa 401" "$(st /)" 401
ok "ana sayfa kök kullanıcıyla 200" "$(st / -u kok:$PW1)" 200
ok "statik dosya 401" "$(st /a.png)" 401
ok "/admin hâlâ kendi kimliğini ister" "$(st /admin/z.html -u kok:$PW1)" 401
api -X DELETE "$P?path=/" >/dev/null
ok "kök koruma kalkınca ana sayfa açık" "$(st /)" 200
echo "--- geçersiz girdi (400)"
for b in '{"path":"private","user":"a","password":"uzunparola1"}' '{"path":"/a/../b","user":"a","password":"uzunparola1"}' '{"path":"/a*","user":"a","password":"uzunparola1"}' \
  '{"path":"/a b","user":"a","password":"uzunparola1"}' '{"path":"/a\n}\nrespond 200","user":"a","password":"uzunparola1"}' '{"path":"","user":"a","password":"uzunparola1"}' \
  '{"path":"/x","user":"","password":"uzunparola1"}' '{"path":"/x","user":"a b","password":"uzunparola1"}' '{"path":"/x","user":"a\nb","password":"uzunparola1"}' \
  '{"path":"/x","user":"a","password":"kisa"}' '{"path":"/x","user":"a","password":""}' '{"path":"/x","user":"a","password":"uzunparola1","bilinmeyen":1}' 'bozuk'; do
  ok "reddedildi: $(echo "$b" | head -c 38 | tr '\n' ' ')" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "$b" $P)" 400
done
LONGPW=$(python3 -c "print('a'*73)")
ok "73 karakterlik parola reddedilir" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"path\":\"/x\",\"user\":\"a\",\"password\":\"$LONGPW\"}" $P)" 400
ok "geçersiz kayıt vhost'u değiştirmedi" "$(api $P | J "len(d['rules'])")" 2
has "korumasız yol silinemez" "$(api -X DELETE "$P?path=/yok")" "korumalı değil"
ok "silmede geçersiz yol 400" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X DELETE -b cj -H "$H" -H 'X-Requested-With: x' "$P?path=/a*")" 400
ok "silmede yol yoksa 400" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X DELETE -b cj -H "$H" -H 'X-Requested-With: x' "$P")" 400
ok "yol sonu eğik çizgi eşleşmesi: kayıtlı '/admin/' ile silinir" "$(api -X DELETE "$P?path=/admin/" | J "d.get('error') or [r['path'] for r in d['rules']]")" "['/private/']"
ok "kaldırılan yol açılır" "$(st /admin/z.html)" 200

echo "=== IP izin listesi kipi ile dizin koruması"
api -X POST -d '{"value":"127.0.0.5","note":"ofis"}' $IP/allow >/dev/null
ok "tüm site izin kipi açılır" "$(api -X PUT -d "{\"allow_only\":true,\"confirm_domain\":\"$D\"}" $IP/mode | J "d.get('error') or 'ok'")" ok
ok "izinli IP, korumasız yol: 200" "$(SRC=127.0.0.5 st /)" 200
ok "izinsiz IP, korumasız yol: 403" "$(SRC=127.0.0.1 st /)" 403
ok "izinli IP, korumalı yol, parolasız: 401" "$(SRC=127.0.0.5 st /private/y.html)" 401
ok "izinli IP, korumalı yol, doğru parola: 200" "$(SRC=127.0.0.5 st /private/y.html -u veli:$PW2)" 200
ok "izinsiz IP doğru parolayla bile 200 alamaz" "$([ "$(SRC=127.0.0.1 st /private/y.html -u veli:$PW2)" != 200 ] && echo kapalı || echo açık)" kapalı
ok "izinsiz IP parolasız 200 alamaz" "$([ "$(SRC=127.0.0.1 st /private/y.html)" != 200 ] && echo kapalı || echo açık)" kapalı
echo "--- koruma ekleme/silme izin kipinden etkilenmez"
ok "kip açıkken kural eklenir" "$(api -X POST -d "{\"path\":\"/admin\",\"user\":\"mudur\",\"password\":\"$PW2\"}" $P | J "d.get('error') or len(d['rules'])")" 2
ok "kip açıkken yeni kural çalışır (izinli IP)" "$(SRC=127.0.0.5 st /admin/z.html -u mudur:$PW2)" 200
ok "kip açıkken yeni kural parolasız 401 (izinli IP)" "$(SRC=127.0.0.5 st /admin/z.html)" 401
ok "kip açıkken kural silinir" "$(api -X DELETE "$P?path=/admin" | J "d.get('error') or len(d['rules'])")" 1
ok "ipblock bloğu korundu (izinsiz hâlâ 403)" "$(SRC=127.0.0.1 st /)" 403
echo "--- kip kapanınca"
api -X PUT -d '{"allow_only":false}' $IP/mode >/dev/null
ok "kip kapanınca izinsiz IP korumasız yola girer" "$(SRC=127.0.0.1 st /)" 200
ok "kip kapanınca koruma sürer (401)" "$(SRC=127.0.0.1 st /private/y.html)" 401
ok "kip kapanınca doğru parola 200" "$(SRC=127.0.0.1 st /private/y.html -u veli:$PW2)" 200
api -X DELETE "$IP/allow?value=127.0.0.5" >/dev/null
ok "koruma bloğu ipblock değişiminden sonra yerinde" "$(grep -c 'BEGIN bektOS protect' $VH)" 1

echo "=== hotlink ile dizin koruması"
api -X PUT -d '{"enabled":true}' $IP/hotlink >/dev/null
mkdir -p $PUB/private; echo PNGDATA > $PUB/private/p.png; chmod -R a+rX $PUB
ok "korumalı resim, yabancı Referer, parolasız: 200 değil" "$([ "$(st /private/p.png -H 'Referer: https://kotu.example.net/')" != 200 ] && echo kapalı || echo açık)" kapalı
ok "korumalı resim, yabancı Referer, doğru parola: hotlink 403" "$(st /private/p.png -u veli:$PW2 -H 'Referer: https://kotu.example.net/')" 403
ok "korumalı resim, kendi Referer'ı, doğru parola: 200" "$(st /private/p.png -u veli:$PW2 -H "Referer: https://$D/")" 200
ok "korumalı resim, Referer'sız, doğru parola: 200" "$(st /private/p.png -u veli:$PW2)" 200
ok "korumalı resim, kendi Referer'ı, parolasız 401" "$(st /private/p.png -H "Referer: https://$D/")" 401
api -X PUT -d '{"enabled":false}' $IP/hotlink >/dev/null
ok "hotlink kapanınca koruma sürer" "$(st /private/p.png -H 'Referer: https://kotu.example.net/')" 401

echo "=== Caddy doğrulaması başarısız olursa geri alınır"
sum_before=$(md5sum $VH | cut -d' ' -f1)
echo 'e2esecsite-bozuk.localhost { bilinmeyen_yonerge }' > $BROKEN
RES=$(api -X POST -d "{\"path\":\"/yeni\",\"user\":\"ali\",\"password\":\"$PW1\"}" $P)
has "ekleme hatası geri alındı" "$RES" "geçersiz"
ok "vhost değişmedi (ekle)" "$(md5sum $VH | cut -d' ' -f1)" "$sum_before"
has "silme de geri alınır" "$(api -X DELETE "$P?path=/private/")" "geçersiz"
ok "vhost değişmedi (sil)" "$(md5sum $VH | cut -d' ' -f1)" "$sum_before"
ok "koruma hâlâ çalışıyor" "$(st /private/y.html)" 401
rm -f $BROKEN
ok "bozuk dosya kalkınca ekleme çalışır" "$(api -X POST -d "{\"path\":\"/yeni\",\"user\":\"ali\",\"password\":\"$PW1\"}" $P | J "d.get('error') or len(d['rules'])")" 2
api -X DELETE "$P?path=/yeni" >/dev/null

echo "=== askıdaki site"
api -X POST -d '{"reason":"deneme"}' $S/suspend | J "d.get('error') or d['site']['status']"
# askıdaki sitenin vhost'u yer tutucudur; liste boş döner, kurallar geri açılınca gelir
ok "askıdayken liste hata vermez" "$(api $P | J "d.get('error') or len(d['rules'])")" 0
has "askıdayken ekleme reddedilir" "$(api -X POST -d "{\"path\":\"/z\",\"user\":\"a\",\"password\":\"$PW1\"}" $P)" "askıya"
has "askıdayken silme reddedilir" "$(api -X DELETE "$P?path=/private/")" "askıya"
api -X POST -d '{}' $S/resume | J "d.get('error') or d['site']['status']"
ok "geri açılınca koruma sürer" "$(st /private/y.html)" 401
ok "geri açılınca doğru parola geçer" "$(st /private/y.html -u veli:$PW2)" 200

echo "=== yetki"
TR=$(api -X POST -d '{"name":"e2esecsite-okur","scope":"read"}' $B/api/v1/tokens); RO=$(echo "$TR" | J "d['token']"); TID=$(echo "$TR" | J "d['info']['id']")
ok "salt okunur token listeler" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $RO" $P)" 200
ok "token ile ekleme reddedilir" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X POST -H "$H" -H "Authorization: Bearer $RO" -d "{\"path\":\"/t\",\"user\":\"a\",\"password\":\"$PW1\"}" $P)" 403
ok "token ile silme reddedilir" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X DELETE -H "Authorization: Bearer $RO" "$P?path=/private/")" 403
ok "oturumsuz erişim 401" "$(curl $CO -s -o /dev/null -w '%{http_code}' $P)" 401
ok "token işlemleri kuralı değiştirmedi" "$(api $P | J "len(d['rules'])")" 1

echo "=== kaldır"
ok "son kural kaldırılır" "$(api -X DELETE "$P?path=/private/" | J "d.get('error') or d['rules']")" "[]"
ok "korumasız artık 200" "$(st /private/y.html)" 200
ok "koruma bloğu vhost'tan çıktı" "$(grep -c 'bektOS protect' $VH)" 0
ok "vhost özgün hâline döndü" "$(diff $W/orig.caddy $VH >/dev/null && echo aynı || echo fark)" "aynı"

echo "=== denetim kaydı"
A=$(api "$B/api/v1/audit?q=$D")
for k in protect.add protect.remove protect.add.failed protect.remove.failed; do has "denetim: $k" "$A" "$k"; done
ok "denetimde parola yok" "$(echo "$A" | grep -c -e "$PW1" -e "$PW2")" 0

echo "=== sil"
api -X DELETE "$S?confirm_domain=$D" | J "d.get('error') or 'silindi'"
ok "vhost silindi" "$(ls /etc/caddy/sites | grep -c "^$D.caddy")" 0
echo "=== sonuç: $PASS geçti, $FAIL kaldı"
[ "$FAIL" = 0 ]
