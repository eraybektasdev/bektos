#!/usr/bin/env bash
# Yerel bağlantı sınırını (egress_block_local, docs/egress-plan.md) gerçek sunucuda (root) dener: site kullanıcısı başka kiracının
# uygulamasına ve panele bağlanamaz; web, DNS, MariaDB, Redis, kendi sitesi ve kendi uygulama portu çalışır.
# Panel kurulu ve yönetici hesabı oluşturulmuş olmalı; PANEL_PASSWORD verilir. WordPress, Node (heroku örneği) ve statik site kurar/siler.
set -u
cd /tmp
B=http://127.0.0.1:8443
H='Content-Type: application/json'
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
sid() { api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$1'),0)"; }
sleep_() { python3 -c "import time;time.sleep($1)"; }
FAILS=0
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; FAILS=$((FAILS+1)); fi; }
ge() { if [ "${1:-0}" -ge "$2" ] 2>/dev/null; then echo "OK   $3 ($1)"; else echo "FAIL $3 (en az $2 beklenirdi, gelen '$1')"; FAILS=$((FAILS+1)); fi; }
fw() { api -X PUT -d "$1" $B/api/v1/firewall; }
cnt() { api $B/api/v1/firewall | J "d.get('egress_counts',{}).get('$1',0)"; }
tcp() { # kullanıcı host port -> baglandi|olmadi
  runuser -u "$1" -- python3 -c "
import socket,sys
s=socket.socket(socket.AF_INET6 if ':' in sys.argv[1] else socket.AF_INET); s.settimeout(3)
try:
    s.connect((sys.argv[1],int(sys.argv[2]))); print('baglandi')
except Exception: print('olmadi')" "$2" "$3" 2>/dev/null
}
http() { runuser -u "$1" -- curl -sk -m 8 -o /dev/null -w '%{http_code}' "${@:2}"; }
WP=wp.localhost; APP=app.localhost; ST=st.localhost
OFF='"default_deny":false,"ports":[],"blocked":[]'

echo "=== 1) siteler kurulur (WordPress + Redis önbelleği, Node, statik)"
api -X POST -d "{\"domain\":\"$WP\",\"kind\":\"wordpress\",\"admin_email\":\"t@example.com\"}" $B/api/v1/sites >/dev/null
api -X POST -d "{\"domain\":\"$ST\",\"kind\":\"static\"}" $B/api/v1/sites >/dev/null
api -X POST -d "{\"domain\":\"$APP\",\"kind\":\"node\",\"repo_url\":\"https://github.com/heroku/node-js-getting-started\",\"branch\":\"main\"}" $B/api/v1/sites >/dev/null
WPID=$(sid $WP); APPID=$(sid $APP)
PORT=$(api $B/api/v1/sites | J "next((x['port'] for x in d if x['domain']=='$APP'),0)")
WPU=$(stat -c %U /srv/sites/$WP/public); APPU=$(stat -c %U /srv/sites/$APP); STU=$(stat -c %U /srv/sites/$ST)
chk "$([ "$PORT" -gt 0 ] && echo var || echo yok)" var "Node sitesinin portu var ($PORT)"
for _ in $(seq 1 90); do fuser /var/lib/dpkg/lock-frontend >/dev/null 2>&1 || break; sleep_ 5; done   # ilk açılıştaki unattended-upgrades apt kilidini tutabilir
chk "$(api -X POST -d '{}' $B/api/v1/sites/$WPID/cache | J "d.get('error') or ('ok' if d['connected'] else 'baglanmadi')")" ok "Redis nesne önbelleği bağlı"
chk "$(curl -sk --resolve $APP:443:127.0.0.1 -o /dev/null -w '%{http_code}' https://$APP/)" 200 "Node sitesi Caddy üzerinden açılıyor"
python3 -m http.server 25000 --bind 127.0.0.1 >/dev/null 2>&1 & FAKE=$!   # katalog (Docker) uygulamasının 127.0.0.1 üzerinde yayımlanmış portunu temsil eder
sleep_ 1

echo "=== 2) sınır KAPALIYKEN: bugünkü açık (kanıt)"
chk "$(tcp $WPU 127.0.0.1 $PORT)" baglandi "WordPress kullanıcısı başka kiracının Node portuna bağlanabiliyor"
chk "$(tcp $WPU 127.0.0.1 8443)" baglandi "...ve panele"
chk "$(tcp $WPU 127.0.0.1 25000)" baglandi "...ve katalog uygulaması portuna"

echo "=== 3) sınır açılır (ölçümle birlikte)"
R=$(fw "{$OFF,\"egress_log\":true,\"egress_block_local\":true}")
chk "$(echo "$R" | J "d.get('error') or 'ok'")" ok "uygulandı"
chk "$(echo "$R" | J "d['pending']")" False "onay beklemiyor"
sleep_ 25   # uid ve port kümeleri ajan tarafından senkronlanır (20 sn)
nft list set inet bektos site_own_ports > /tmp/own.set
chk "$(grep -c "$PORT" /tmp/own.set)" 1 "Node sitesinin kendi portu kümede"
B0=$(cnt egr_lo_blocked)
chk "$(tcp $WPU 127.0.0.1 $PORT)" olmadi "WordPress kullanıcısı başka kiracının Node portuna BAĞLANAMIYOR"
chk "$(tcp $WPU 127.0.0.1 8443)" olmadi "panele bağlanamıyor"
chk "$(tcp $WPU 127.0.0.1 25000)" olmadi "katalog uygulaması portuna bağlanamıyor"
chk "$(tcp $WPU ::1 $PORT)" olmadi "IPv6 loopback'ten de bağlanamıyor"
chk "$(tcp $STU 127.0.0.1 $PORT)" olmadi "statik site kullanıcısı da bağlanamıyor"
chk "$(http $WPU http://127.0.0.1:$PORT/ ; true)" 000 "curl ile de erişemiyor (hızlı reddedildi)"
ge "$(( $(cnt egr_lo_blocked) - B0 ))" 4 "engellenen bağlantılar sayıldı"
KL=$(journalctl -k --no-pager -n 300 -o cat | grep -c 'bektos-egress lo-block'); ge "$KL" 1 "günlükte lo-block satırı"
journalctl -k --no-pager -n 300 -o cat | grep 'bektos-egress lo-block' | tail -1 | grep -o 'DPT=[0-9]* .*UID=[0-9]*' | cut -c1-120

echo "=== 4) izin verilenler çalışmaya devam eder"
chk "$(tcp $APPU 127.0.0.1 $PORT)" baglandi "Node kullanıcısı KENDİ uygulama portuna bağlanıyor"
chk "$(tcp $APPU ::1 $PORT)" baglandi "...::1 üzerinden de (localhost IPv6'ya çözülürse)"
chk "$(http $APPU http://127.0.0.1:$PORT/)" 200 "Node uygulaması kendine HTTP isteği yapabiliyor (SSR benzeri)"
chk "$(tcp $APPU 127.0.0.1 8443)" olmadi "Node kullanıcısı panele bağlanamıyor"
chk "$(tcp $WPU 127.0.0.1 6379)" baglandi "Redis (6379)"
chk "$(runuser -u $WPU -- wp --path=/srv/sites/$WP/public db query 'select 1' 2>&1 | tail -1)" 1 "MariaDB (WordPress soket/TCP ile)"
chk "$(tcp $WPU 127.0.0.1 3306)" baglandi "MariaDB TCP (3306) izinli"
PUB=$(ip -4 -o addr show eth0 | awk '{print $4}' | cut -d/ -f1 | head -1)
chk "$(http $WPU --resolve $WP:443:127.0.0.1 https://$WP/)" 200 "WordPress kendi sitesine 127.0.0.1:443"
chk "$(http $WPU --resolve $WP:443:$PUB https://$WP/)" 200 "WordPress kendi sitesine genel IP üzerinden (lo)"
chk "$(runuser -u $WPU -- wp --path=/srv/sites/$WP/public eval 'echo wp_remote_retrieve_response_code(wp_remote_get(home_url("/"), ["sslverify"=>false]));' 2>/dev/null)" 200 "wp_remote_get(home_url) (Site Health benzeri)"
chk "$(runuser -u $WPU -- wp --path=/srv/sites/$WP/public redis status 2>&1 | grep -ci 'connected')" 1 "wp redis status bağlı"
chk "$(runuser -u $WPU -- getent hosts github.com >/dev/null 2>&1; echo $?)" 0 "DNS"
chk "$(http $WPU https://github.com | grep -c '^[23]')" 1 "genel internet HTTPS"
echo "--- root (panel, Caddy, yönetici) etkilenmez"
chk "$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8443/)" 200 "root panele erişiyor"
chk "$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:25000/)" 200 "root katalog portuna erişiyor"
for d in $WP $APP $ST; do chk "$(curl -sk --resolve $d:443:127.0.0.1 -o /dev/null -w '%{http_code}' https://$d/)" 200 "$d Caddy üzerinden açılıyor"; done

echo "=== 5) ek izinli yerel port"
chk "$(tcp $WPU 127.0.0.1 25000)" olmadi "ek port yokken kapalı"
R=$(fw "{$OFF,\"egress_log\":true,\"egress_block_local\":true,\"egress_lo_ports\":[25000]}")
chk "$(echo "$R" | J "d.get('error') or 'ok'")" ok "ek port kaydedildi"
chk "$(tcp $WPU 127.0.0.1 25000)" baglandi "ek porta bağlanabiliyor"
chk "$(tcp $WPU 127.0.0.1 $PORT)" olmadi "diğerleri hâlâ kapalı"
R=$(fw "{$OFF,\"egress_log\":true,\"egress_block_local\":true,\"egress_lo_ports\":[0]}")
chk "$(echo "$R" | J "'hata' if d.get('error') else 'kabul'")" hata "geçersiz port reddedildi"
chk "$(tcp $WPU 127.0.0.1 $PORT)" olmadi "reddedilen istek mevcut kuralı bozmadı"

echo "=== 6) kapatınca eski hâl"
fw "{$OFF,\"egress_log\":false,\"egress_block_local\":false}" >/dev/null
chk "$(nft list table inet bektos >/dev/null 2>&1; echo $?)" 1 "başka kural kalmadı: tablo kalktı"
chk "$(tcp $WPU 127.0.0.1 $PORT)" baglandi "site kullanıcısı yeniden ulaşıyor"

echo "=== 7) temizlik"
kill $FAKE 2>/dev/null
for d in $WP $APP $ST; do api -X DELETE "$B/api/v1/sites/$(sid $d)?confirm_domain=$d" >/dev/null; done
chk "$(ls /srv/sites | wc -l)" 0 "siteler silindi"
rm -f cj /tmp/own.set
echo "=== SONUÇ: $FAILS başarısız"
exit $FAILS
