#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Site yönlendirmeleri, özel hata sayfaları, bakım modu, geri alma.
# Kendi statik sitesini (rd.localhost) kurar ve siler; wp.localhost varsa PHP vhost'unda da kısaca dener (iz bırakmaz).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
PASS=0; FAIL=0
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: beklenen '$3' gelen '$2'"; fi; }
has() { if echo "$2" | grep -q -- "$3"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: '$3' yok: $(echo "$2" | head -c 200)"; fi; }
D=rd.localhost
get() { curl -sk -i --resolve $D:443:127.0.0.1 "https://$D$1"; }   # -i: başlıklar + gövde
status() { get "$1" | head -1 | awk '{print $2}'; }
loc() { get "$1" | grep -i '^location:' | tr -d '\r' | sed 's/^[Ll]ocation: //'; }

echo "=== kur"
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"static\"}" $B/api/v1/sites); echo "$R" | J "d.get('error') or 'kuruldu'"
SID=$(echo "$R" | J "d['site']['id']"); S=$B/api/v1/sites/$SID; RD=$S/redirects
VH=/etc/caddy/sites/$D.caddy
ok "başlangıç ana sayfa" "$(status /)" 200
ok "boş yapılandırma" "$(api $RD | J "(len(d['rules']),len(d['pages']),d['maintenance']['enabled'],len(d['defaults']))")" "(0, 0, False, 5)"
cp $VH /tmp/rd.orig.caddy

echo "=== yönlendirme kuralları"
api -X PUT -d '{"from":"/eski","to":"/yeni"}' $RD/rules | J "d.get('error') or d['steps']"
ok "tam eşleşme 301" "$(status /eski)" 301
ok "Location" "$(loc /eski)" "/yeni"
ok "büyük/küçük harf" "$(status /ESKI)" 301
ok "alt yol eşleşmez" "$(status /eski/x)" 404
api -X PUT -d '{"from":"/blog","to":"https://other.example.com/news","code":302,"prefix":true}' $RD/rules >/dev/null
ok "önek 302" "$(status /blog/2020/x)" 302
ok "önek Location" "$(loc /blog/2020/x)" "https://other.example.com/news"
ok "önek kendisi" "$(status /blog)" 302
ok "blogger eşleşmez" "$(status /blogger)" 404
api -X PUT -d '{"from":"/docs/v1.2","to":"/manual","prefix":true,"keep_rest":true}' $RD/rules >/dev/null
ok "alt yol eklenir" "$(loc /docs/v1.2/a/b)" "/manual/a/b"
ok "alt yol (kök)" "$(loc /docs/v1.2)" "/manual"
ok "nokta kaçırılır (v1x eşleşmez)" "$(status /docs/v1x/a)" 404
EVIL=$(loc "/docs/v1.2//evil.com"); has "çift eğik çizgi açık yönlendirme yapmaz" "x$EVIL" "^x/manual"
ok "hedefte sorgu" "$(api -X PUT -d '{"from":"/q","to":"/yeni?a=1&b=2"}' $RD/rules | J "d.get('error') or 'ok'")" ok
ok "sorgulu Location" "$(loc /q)" "/yeni?a=1&b=2"
ok "kök yolu tam eşleşme" "$(api -X PUT -d '{"from":"/","to":"/anasayfa","code":302}' $RD/rules | J "d.get('error') or 'ok'")" ok
ok "kök yönlendi" "$(status /)" 302
api -X DELETE "$RD/rules?from=/" | J "d.get('error') or 'silindi'"
ok "kök geri geldi" "$(status /)" 200
ok "www yönlendirmesi sürer" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve www.$D:443:127.0.0.1 https://www.$D/)" 301
echo "--- üzerine yaz / sil"
api -X PUT -d '{"from":"/ESKI","to":"/baska","code":302}' $RD/rules >/dev/null
ok "aynı yol tek kural" "$(api $RD | J "[r['to'] for r in d['rules'] if r['from'].lower()=='/eski']")" "['/baska']"
ok "değişen Location" "$(loc /eski)" "/baska"
echo "--- geçersiz girdi (400 beklenir)"
for b in '{"from":"eski","to":"/y"}' '{"from":"/a b","to":"/y"}' '{"from":"/a","to":"//evil.com"}' '{"from":"/a","to":"javascript:alert(1)"}' \
  '{"from":"/a","to":"/y\n}\nrespond 200"}' '{"from":"/a","to":"/{http.request.uri}"}' '{"from":"/a","to":"https://u:p@evil.com/"}' '{"from":"/a/../b","to":"/y"}' \
  '{"from":"/a","to":"/y","code":307}' '{"from":"/a*","to":"/y"}' '{"from":"/baska","to":"/eski"}' '{"from":"/","to":"https://x.example.com","prefix":true}'; do
  ok "reddedildi: $(echo "$b" | head -c 40 | tr '\n' ' ')" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d "$b" $RD/rules)" 400
done
api -X PUT -d '{"from":"/baska","to":"/eski"}' $RD/rules | J "d.get('error')"
api -X DELETE "$RD/rules?from=/yok" | J "d.get('error')"
ok "tüm site kuralı alan adı onayıyla" "$(api -X PUT -d "{\"from\":\"/\",\"to\":\"https://x.example.com\",\"prefix\":true,\"code\":302,\"confirm_domain\":\"$D\"}" $RD/rules | J "d.get('error') or 'ok'")" ok
ok "tüm site yönlendi" "$(loc /herhangi)" "https://x.example.com"
api -X DELETE "$RD/rules?from=/" >/dev/null
ok "tüm site kuralı kaldırıldı" "$(status /)" 200

echo "=== özel hata sayfaları"
ok "varsayılan 404 gövdesi boş" "$(get /yok-boyle-bir-sayfa | tr -d '\r' | awk 'f{print} /^$/{f=1}' | wc -c | tr -d ' ')" 0
api -X PUT -d '{"html":"<!doctype html><title>x</title><style>h1{color:red}</style><h1>OZEL404 {{kalip}}</h1>"}' $RD/pages/404 | J "d.get('error') or d['steps']"
ok "özel 404 durumu korunur" "$(status /yok-boyle-bir-sayfa)" 404
has "özel 404 içeriği" "$(get /yok-boyle-bir-sayfa)" "OZEL404 {{kalip}}"
has "içerik türü html" "$(get /yok-boyle-bir-sayfa)" "[Cc]ontent-[Tt]ype: text/html"
ok "sayfa dosyası kök sahipli" "$(stat -c '%U %a' /etc/caddy/pages/$D/404.html)" "root 644"
ok "Caddy dosyasında sayfa içeriği yok" "$(grep -c OZEL404 $VH)" 0
ok "var olan sayfalar etkilenmez" "$(status /)" 200
ok "geçersiz kod" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"html":"x"}' $RD/pages/418)" 400
ok "boş sayfa" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"html":"  "}' $RD/pages/404)" 400
ok "pages listesi" "$(api $RD | J "[p['code'] for p in d['pages']]")" "[404]"
api -X DELETE $RD/pages/404 | J "d.get('error') or d['steps']"
ok "sayfa silindi (dosya)" "$(ls /etc/caddy/pages/$D 2>/dev/null | wc -l | tr -d ' ')" 0
ok "varsayılana döndü" "$(get /yok-boyle-bir-sayfa | grep -c OZEL404)" 0
ok "vhost temiz" "$(grep -c handle_errors $VH)" 0

echo "=== bakım modu"
ok "onaysız açılmaz" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"enabled":true}' $RD/maintenance)" 400
ok "yanlış alan adı" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d '{"enabled":true,"confirm_domain":"baska.com"}' $RD/maintenance)" 400
ok "kapalı: ana sayfa" "$(status /)" 200
api -X PUT -d "{\"enabled\":true,\"title\":\"Güncelleme <b>sürüyor</b>\",\"message\":\"Yarım saat sonra döneriz.\",\"style\":\"dark\",\"retry_after\":600,\"confirm_domain\":\"$D\"}" $RD/maintenance | J "d.get('error') or d['steps']"
ok "bakım: 503" "$(status /)" 503
ok "bakım: herhangi bir yol" "$(status /eski)" 503
ok "bakım: POST" "$(curl -sk -o /dev/null -w '%{http_code}' -X POST --resolve $D:443:127.0.0.1 https://$D/)" 503
M=$(get /); has "Retry-After" "$M" "[Rr]etry-[Aa]fter: 600"; has "no-store" "$M" "[Cc]ache-[Cc]ontrol: no-store"; has "izleme işareti" "$M" "[Xx]-[Bb]ektos-[Mm]aintenance: 1"
has "başlık kaçırıldı" "$M" "Güncelleme &lt;b&gt;sürüyor&lt;/b&gt;"
ok "başlık HTML olarak çalışmaz" "$(echo "$M" | grep -c '<b>')" 0
ok "panel etkilenmez" "$(curl $CO -s -o /dev/null -w '%{http_code}' $B/)" 200
echo "--- izinli IP"
api -X PUT -d "{\"enabled\":true,\"title\":\"Güncelleme\",\"allow\":[\"127.0.0.1\"],\"confirm_domain\":\"$D\"}" $RD/maintenance | J "d.get('error') or 'ok'"
ok "izinli IP siteyi görür" "$(status /)" 200
ok "izinli IP kuralları da görür" "$(status /eski)" 302
api -X PUT -d "{\"enabled\":true,\"allow\":[\"203.0.113.9\",\"10.1.2.3/8\"],\"confirm_domain\":\"$D\"}" $RD/maintenance | J "d.get('error') or d['config']['maintenance']['allow']"
ok "başka IP bakım görür" "$(status /)" 503
ok "geçersiz IP" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"enabled\":true,\"allow\":[\"1.2.3.4;reload\"],\"confirm_domain\":\"$D\"}" $RD/maintenance)" 400
ok "geçersiz başlık" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PUT -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"enabled\":true,\"title\":\"a{b}\",\"confirm_domain\":\"$D\"}" $RD/maintenance)" 400
ok "geçersiz başlık sonrası bakım sürer" "$(status /)" 503
echo "--- kapat"
api -X PUT -d '{"enabled":false}' $RD/maintenance | J "d.get('error') or d['steps']"
ok "kapalı: ana sayfa" "$(status /)" 200
ok "ayarlar saklandı" "$(api $RD | J "(d['maintenance']['enabled'], d['maintenance']['title'], d['maintenance']['allow'])")" "(False, 'Güncelleme', ['203.0.113.9', '10.0.0.0/8'])"
ok "kapalıyken bakım yanıtı yok" "$(grep -c 'respond @bkm' $VH)" 0
ok "kayıtlı ayarla yeniden aç" "$(api -X PUT -d "{\"enabled\":true,\"confirm_domain\":\"$D\"}" $RD/maintenance | J "d.get('error') or d['config']['maintenance']['title']")" "Güncelleme"
ok "yeniden açıldı" "$(status /)" 503
api -X PUT -d '{"enabled":false}' $RD/maintenance >/dev/null

echo "=== geri alma: Caddy doğrulaması başarısız olursa"
sum_before=$(md5sum $VH | cut -d' ' -f1)
echo 'rd-bozuk.localhost { bilinmeyen_yonerge }' > /etc/caddy/sites/_rd_broken.caddy
RES=$(api -X PUT -d '{"from":"/geri","to":"/alinmali"}' $RD/rules); echo "$RES" | J "d.get('error')"
has "hata iletisi" "$RES" "geri alındı"
ok "vhost değişmedi" "$(md5sum $VH | cut -d' ' -f1)" "$sum_before"
RES=$(api -X PUT -d '{"html":"<h1>GERI</h1>"}' $RD/pages/503); has "sayfa için de geri alındı" "$RES" "geri alındı"
ok "sayfa dosyası kalmadı" "$(ls /etc/caddy/pages/$D 2>/dev/null | wc -l | tr -d ' ')" 0
RES=$(api -X PUT -d "{\"enabled\":true,\"confirm_domain\":\"$D\"}" $RD/maintenance); has "bakım için de geri alındı" "$RES" "geri alındı"
ok "bakım açılmadı" "$(status /)" 200
rm -f /etc/caddy/sites/_rd_broken.caddy
ok "bozuk dosya kalktıktan sonra çalışır" "$(api -X PUT -d '{"from":"/geri","to":"/alinmali"}' $RD/rules | J "d.get('error') or 'ok'")" ok
api -X DELETE "$RD/rules?from=/geri" >/dev/null

echo "=== askıdaki site"
api -X POST -d '{"reason":"deneme"}' $S/suspend | J "d.get('error') or d['site']['status']"
ok "askıdayken okunur" "$(api $RD | J "(len(d['rules']), d['suspended'])")" "(4, True)"
has "askıdayken yazılmaz" "$(api -X PUT -d '{"from":"/z","to":"/y"}' $RD/rules)" "askıya"
has "askıdayken bakım açılmaz" "$(api -X PUT -d "{\"enabled\":true,\"confirm_domain\":\"$D\"}" $RD/maintenance)" "askıya"
ok "askıdayken sayfa askı sayfası" "$(status /eski)" 503
api -X POST -d '{}' $S/resume | J "d.get('error') or d['site']['status']"
ok "geri açılınca kurallar sürer" "$(status /eski)" 302

echo "=== denetim kaydı"
A=$(api "$B/api/v1/audit?q=$D")
for k in redirect.set redirect.delete errorpage.set errorpage.delete maintenance.on maintenance.off redirect.set.failed; do has "denetim: $k" "$A" "$k"; done
ok "sayfa HTML'i denetime girmez" "$(echo "$A" | grep -c OZEL404)" 0

echo "=== WordPress (PHP vhost) varsa"
WP=wp.localhost
WID=$(api $B/api/v1/sites | J "([x['id'] for x in d if x['domain']=='$WP'] or [''])[0]")
if [ -n "$WID" ]; then
  W=$B/api/v1/sites/$WID/redirects
  WB=$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)
  api -X PUT -d '{"from":"/rd-test","to":"/baska","code":302}' $W/rules | J "d.get('error') or 'ok'"
  ok "wp yönlendirme" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $WP:443:127.0.0.1 https://$WP/rd-test)" 302
  api -X PUT -d "{\"enabled\":true,\"allow\":[\"203.0.113.9\"],\"confirm_domain\":\"$WP\"}" $W/maintenance | J "d.get('error') or 'ok'"
  ok "wp bakım" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $WP:443:127.0.0.1 https://$WP/)" 503
  api -X PUT -d '{"html":"<h1>WPOZEL</h1>"}' $W/pages/502 | J "d.get('error') or 'ok'"
  api -X PUT -d '{"enabled":false}' $W/maintenance >/dev/null
  ok "wp bakım kapandı" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $WP:443:127.0.0.1 https://$WP/)" 200
  api -X DELETE "$W/rules?from=/rd-test" >/dev/null; api -X DELETE $W/pages/502 >/dev/null
  # bakım ayarları yorum olarak kalır; vhost'tan tamamen temizle (yalnız bu betiğin bıraktığı blok)
  python3 - "$WP" <<'PY'
import sys,re
p="/etc/caddy/sites/%s.caddy"%sys.argv[1]
s=open(p).read()
i=s.find("\t# BEGIN bektOS redirects\n"); j=s.find("\t# END bektOS redirects\n")
if i>=0 and j>i: s=s[:i]+s[j+len("\t# END bektOS redirects\n"):]
open(p,"w").write(s)
PY
  systemctl reload caddy
  ok "wp vhost özgün hâle döndü" "$(md5sum /etc/caddy/sites/$WP.caddy | cut -d' ' -f1)" "$WB"
else
  echo "(wp.localhost yok: atlandı)"
fi

echo "=== sil"
api -X DELETE "$S?confirm_domain=$D" | J "d.get('error') or 'silindi'"
ok "vhost silindi" "$(ls /etc/caddy/sites | grep -c "^$D.caddy")" 0
ok "sayfa dizini silindi" "$(ls /etc/caddy/pages 2>/dev/null | grep -c "^$D$")" 0
echo "=== sonuç: $PASS geçti, $FAIL kaldı"
[ "$FAIL" = 0 ]
