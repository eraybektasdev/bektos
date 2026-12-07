#!/usr/bin/env bash
# Arayüz sözleşmeleri: oturum düşünce 401 (arayüz giriş ekranına döner), gömülü arayüzün yeni özellikleri
# (adres tabanlı yönlendirme, modal pencereler, ayarlar sekmeleri) ve sekmelerin dayandığı uç noktalar.
# Konteynerde (test/build-ui.sh + test/deploy-container.sh sonrası) çalıştırılır:
#   docker cp test/e2e-ux.sh bektos-test:/tmp/ && docker exec bektos-test bash /tmp/e2e-ux.sh
# Tarayıcı davranışı (geri/ileri, modal, mobil menü) için web/ altında: npm test (yönlendirme birim testi,
# menü simgeleri, yerel confirm/prompt yasağı) ve elle tarayıcı denemesi (docs/arayuz.md).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
code() { curl $CO -s -o /dev/null -w '%{http_code}' "$@"; }
login() { rm -f "$1"; curl $CO -s -c "$1" -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null; }

echo "=== oturum düşünce 401 sözleşmesi"
login cj1
ok "oturumlu /me" "$(code -b cj1 $B/api/v1/me)" 200
ok "çerezsiz /sites" "$(code $B/api/v1/sites)" 401
ok "çerezsiz /sites gövdesi" "$(curl $CO -s $B/api/v1/sites | python3 -c "import sys,json;print('ok' if json.load(sys.stdin).get('error') else 'yok')")" ok
curl $CO -s -b cj1 -X POST -H "$H" -H 'X-Requested-With: x' -d '{}' $B/api/v1/logout >/dev/null
ok "çıkıştan sonra eski çerez /sites" "$(code -b cj1 $B/api/v1/sites)" 401
ok "çıkıştan sonra eski çerez /notifications" "$(code -b cj1 $B/api/v1/notifications)" 401
ok "hatalı parola /login 401 (arayüz bunu oturum düşmesi saymaz)" "$(code -H "$H" -d '{"username":"admin","password":"yanlis-parola-123"}' $B/api/v1/login)" 401

echo "=== gömülü arayüz"
HTML=$(curl $CO -s $B/)
ok "ana sayfa" "$(echo "$HTML" | grep -c '<html')" 1
JS=$(echo "$HTML" | grep -o '/_next/static/[^"]*\.js' | sort -u)
CSS=$(echo "$HTML" | grep -o '/_next/static/[^"]*\.css' | sort -u)
ALLJS=""; for u in $JS; do ALLJS="$ALLJS$(curl $CO -s $B$u)"; done
ALLCSS=""; for u in $CSS; do ALLCSS="$ALLCSS$(curl $CO -s $B$u)"; done
has() { if printf '%s' "$2" | grep -q -- "$3"; then echo "PASS $1"; else echo "FAIL $1: '$3' yok"; FAIL=$((FAIL+1)); fi; }
has "oturum düştü iletisi" "$ALLJS" "Oturumunuz sona erdi"
has "hashchange yönlendirmesi" "$ALLJS" "hashchange"
has "modal pencere sınıfı (js)" "$ALLJS" "ig-dialog"
has "ayar sekmeleri" "$ALLJS" "ig-tabs-scroll"
has "mobil menü (css)" "$ALLCSS" "ig-scrim"
has "modal stili (css)" "$ALLCSS" "ig-dialog-msg"
if printf '%s' "$ALLCSS" | grep -q 'min-height:460px'; then echo "FAIL tablo min-height kalıntısı"; FAIL=$((FAIL+1)); else echo "PASS tablo min-height yok"; fi

echo "=== ayar sekmelerinin uç noktaları (yönetici)"
login cj2
ok "/me/sessions (Oturumlar sekmesi)" "$(code -b cj2 $B/api/v1/me/sessions)" 200
ok "/me/logins" "$(code -b cj2 $B/api/v1/me/logins)" 200
ok "/system (API sekmesi)" "$(code -b cj2 $B/api/v1/system)" 200
ok "/openapi.json" "$(code -b cj2 $B/api/v1/openapi.json)" 200
ok "/tokens (API anahtarları)" "$(code -b cj2 $B/api/v1/tokens)" 200
ok "/notify (Bildirimler sekmesi)" "$(code -b cj2 $B/api/v1/notify)" 200

echo "=== müşteri rolü: yalnız kendi ayar sekmeleri"
capi() { curl $CO -s -b cj2 -H "$H" -H 'X-Requested-With: x' "$@"; }
uid() { capi $B/api/v1/users | python3 -c "import sys,json;print(next((u['id'] for u in json.load(sys.stdin) if u['username']=='uxclient'),''))"; }
OLD=$(uid); [ -n "$OLD" ] && capi -X DELETE $B/api/v1/users/$OLD >/dev/null
capi -d '{"username":"uxclient","password":"uxclient-pass-1234","role":"client"}' $B/api/v1/users >/dev/null
rm -f cj3; curl $CO -s -c cj3 -H "$H" -d '{"username":"uxclient","password":"uxclient-pass-1234"}' $B/api/v1/login >/dev/null
ok "müşteri /me/sessions" "$(code -b cj3 $B/api/v1/me/sessions)" 200
ok "müşteri /notify yasak" "$([ "$(code -b cj3 $B/api/v1/notify)" != 200 ] && echo ok)" ok
ok "müşteri /tokens yasak" "$([ "$(code -b cj3 $B/api/v1/tokens)" != 200 ] && echo ok)" ok
NEW=$(uid); [ -n "$NEW" ] && capi -X DELETE $B/api/v1/users/$NEW >/dev/null

echo
if [ "$FAIL" = 0 ]; then echo "TUM KONTROLLER GECTI"; else echo "$FAIL KONTROL BASARISIZ"; exit 1; fi
