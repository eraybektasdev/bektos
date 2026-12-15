#!/usr/bin/env bash
# Çıkış ölçüm kipini (docs/egress-plan.md, adım 1) gerçek sunucuda (root) dener: sayar ve günlüğe yazar, hiçbir şeyi düşürmez.
# Panel kurulu ve yönetici hesabı oluşturulmuş olmalı; PANEL_PASSWORD verilir. İki statik site kurar ve siler.
set -u
cd /tmp
B=http://127.0.0.1:8443
H='Content-Type: application/json'
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 300 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAILS=0
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; FAILS=$((FAILS+1)); fi; }
ge() { if [ "${1:-0}" -ge "$2" ] 2>/dev/null; then echo "OK   $3 ($1)"; else echo "FAIL $3 (en az $2 beklenirdi, gelen '$1')"; FAILS=$((FAILS+1)); fi; }
fw() { api -X PUT -d "$1" $B/api/v1/firewall; }
cnt() { api $B/api/v1/firewall | J "d.get('egress_counts',{}).get('$1',0)"; }
mk() { api -X POST -d "{\"domain\":\"$1\",\"kind\":\"static\"}" $B/api/v1/sites >/dev/null; stat -c %u /srv/sites/$1; }
sock() { # kullanıcı host port: o kullanıcıyla bağlanmayı dener, bağlandı/olmadi yazar
  runuser -u "$1" -- python3 -c "
import socket,sys
s=socket.socket(); s.settimeout(2)
try:
    s.connect((sys.argv[1],int(sys.argv[2]))); print('baglandi')
except Exception: print('olmadi')" "$2" "$3" 2>/dev/null
}

echo "=== A) açma: onay istemez, tablo yüklenir, site uid'i kümede"
D1=egr1.localhost; D2=egr2.localhost
U1=$(mk $D1); ID1=$(stat -c %U /srv/sites/$D1)
chk "$([ -n "$U1" ] && [ "$U1" -ge 1000 ] && echo evet || echo hayir)" evet "site klasörü site kullanıcısına ait (uid $U1)"
R=$(fw '{"default_deny":false,"ports":[],"blocked":[],"egress_log":true}')
chk "$(echo "$R" | J "d.get('error') or 'ok'")" ok "ölçüm kipi uygulandı"
chk "$(echo "$R" | J "d['pending']")" False "onay beklemiyor (hiçbir şeyi düşürmez)"
chk "$(echo "$R" | J "d['active']")" True "tablo yüklü"
nft list ruleset > /tmp/egr.rules
chk "$(grep -c 'chain egress_measure' /tmp/egr.rules)" 1 "alt zincir var"
chk "$(grep -c 'meta skuid @site_uids jump egress_measure' /tmp/egr.rules)" 1 "yalnızca site kullanıcıları ölçülüyor"
chk "$(nft list set inet bektos site_uids | grep -c "\b$U1\b")" 1 "site uid'i kümede"
chk "$(sed -n '/chain egress_measure/,/^\t}/p' /tmp/egr.rules | grep -ciE 'drop|reject')" 0 "ölçüm zincirinde düşürme/reddetme yok"
chk "$(nft -c -f /etc/bektos/firewall.nft >/dev/null 2>&1; echo $?)" 0 "kalıcı kural dosyası geçerli"

echo "=== B) sayma ve günlük (site kullanıcısıyla)"
python3 -m http.server 19999 --bind 127.0.0.1 >/dev/null 2>&1 & LP=$!
python3 -c "import time;time.sleep(1)"
L0=$(cnt egr_lo_other); DB0=$(cnt egr_lo_db); PR0=$(cnt egr_private); SM0=$(cnt egr_smtp)
chk "$(sock $ID1 127.0.0.1 19999)" baglandi "yerel porta bağlantı DÜŞMEDİ (ölçüm kipi engellemez)"
sock $ID1 127.0.0.1 3306 >/dev/null
sock $ID1 169.254.169.254 80 >/dev/null
sock $ID1 203.0.113.1 25 >/dev/null
python3 -c "import time;time.sleep(2)"
ge "$(( $(cnt egr_lo_other) - L0 ))" 1 "yerel başka port sayıldı"
ge "$(( $(cnt egr_lo_db) - DB0 ))" 1 "yerel veritabanı portu sayıldı"
ge "$(( $(cnt egr_private) - PR0 ))" 1 "meta veri/özel adres sayıldı"
ge "$(( $(cnt egr_smtp) - SM0 ))" 1 "e-posta portu sayıldı"
KL=$(journalctl -k --no-pager -n 400 | grep -c 'bektos-egress')
ge "$KL" 1 "kernel günlüğünde bektos-egress satırı"
echo "(bilgi: meta veri adresi site kullanıcısına $(sock $ID1 169.254.169.254 80))"
echo "(bilgi: son günlük satırları)"; journalctl -k --no-pager -n 400 | grep 'bektos-egress' | tail -3 | cut -c1-220

echo "=== C) site kullanıcısı olmayanlar ölçülmüyor"
L1=$(cnt egr_lo_other)
python3 - <<'PY'
import socket
for _ in range(3):
    s=socket.socket(); s.settimeout(2)
    try: s.connect(("127.0.0.1",19999))
    except Exception: pass
    s.close()
PY
python3 -c "import time;time.sleep(1)"
chk "$(( $(cnt egr_lo_other) - L1 ))" 0 "root'un yerel bağlantısı sayılmadı"

echo "=== D) normal trafik etkilenmiyor"
chk "$(runuser -u $ID1 -- getent hosts github.com >/dev/null 2>&1; echo $?)" 0 "site kullanıcısı DNS çözebiliyor"
chk "$(runuser -u $ID1 -- curl -s -m 15 -o /dev/null -w '%{http_code}' https://github.com | grep -c '^[23]')" 1 "site kullanıcısı HTTPS ile dışarı çıkabiliyor"
kill $LP 2>/dev/null

echo "=== E) yeni site kümeye girer, silinen çıkar (en geç ~70 sn)"
U2=$(mk $D2)
OK2=no; for i in $(seq 1 14); do nft list set inet bektos site_uids | grep -q "\b$U2\b" && OK2=yes && break; python3 -c "import time;time.sleep(5)"; done
chk "$OK2" yes "yeni sitenin uid'i kümeye eklendi"
SID2=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$D2'),0)")
api -X DELETE "$B/api/v1/sites/$SID2?confirm_domain=$D2" >/dev/null
chk "$([ -e /srv/sites/$D2 ] && echo var || echo yok)" yok "ikinci site silindi"
GONE=no; for i in $(seq 1 14); do nft list set inet bektos site_uids | grep -q "\b$U2\b" || { GONE=yes; break; }; python3 -c "import time;time.sleep(5)"; done
chk "$GONE" yes "silinen sitenin uid'i kümeden çıktı"

echo "=== F) başka bir güvenlik duvarı değişikliği ölçümü korur; kapatınca tablo kalkar"
R=$(fw '{"default_deny":false,"ports":[],"blocked":["203.0.113.50"],"egress_log":true}')
chk "$(echo "$R" | J "d.get('error') or 'ok'")" ok "engel listesi + ölçüm birlikte"
chk "$(nft list table inet bektos | grep -c 'chain egress_measure')" 1 "ölçüm zinciri duruyor"
chk "$(nft list table inet bektos | grep -c 203.0.113.50)" 1 "engel listesi de yüklü"
R=$(fw '{"default_deny":false,"ports":[],"blocked":[],"egress_log":false}')
chk "$(echo "$R" | J "d['config']['egress_log']")" False "ölçüm kapatıldı"
chk "$(nft list table inet bektos >/dev/null 2>&1; echo $?)" 1 "başka kural kalmadı: tablo kaldırıldı"
chk "$(journalctl -k --no-pager -n 5 >/dev/null; systemctl is-enabled bektos-firewall 2>/dev/null | grep -c '^enabled')" 0 "kalıcılık birimi kapatıldı"

echo "=== H) meta veri engeli (yalnızca site kullanıcıları)"
ROOT_META=$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://169.254.169.254/ || true)
echo "(bilgi: root için meta veri HTTP $ROOT_META)"
R=$(fw '{"default_deny":false,"ports":[],"blocked":[],"egress_log":false,"egress_block_meta":true}')
chk "$(echo "$R" | J "d.get('error') or 'ok'")" ok "meta veri engeli uygulandı"
chk "$(echo "$R" | J "d['pending']")" False "onay beklemiyor"
chk "$(nft list table inet bektos | grep -c 'egress_measure')" 0 "yalnızca engel: ölçüm zinciri yok"
chk "$(nft list table inet bektos | grep -c 'reject')" 2 "iki reject kuralı"
chk "$(sock $ID1 169.254.169.254 80)" olmadi "site kullanıcısı meta veriye bağlanamıyor"
chk "$(runuser -u $ID1 -- curl -s -m 6 -o /dev/null -w '%{http_code}' http://169.254.169.254/ ; true)" 000 "curl ile de erişemiyor"
ge "$(cnt egr_meta_blocked)" 1 "engellenen bağlantı sayıldı"
if [ "$ROOT_META" != "000" ] && [ -n "$ROOT_META" ]; then
  chk "$(curl -s -m 5 -o /dev/null -w '%{http_code}' http://169.254.169.254/)" "$ROOT_META" "root hâlâ ulaşıyor (yalnızca site kullanıcıları engelli)"
fi
chk "$(runuser -u $ID1 -- curl -s -m 15 -o /dev/null -w '%{http_code}' https://github.com | grep -c '^[23]')" 1 "site kullanıcısının normal HTTPS çıkışı çalışıyor"
chk "$(runuser -u $ID1 -- getent hosts github.com >/dev/null 2>&1; echo $?)" 0 "DNS çalışıyor"
R=$(fw '{"default_deny":false,"ports":[],"blocked":[],"egress_log":true,"egress_block_meta":true}')
chk "$(echo "$R" | J "d.get('error') or 'ok'")" ok "ölçüm + engel birlikte"
chk "$(sock $ID1 169.254.169.254 80)" olmadi "birlikteyken de engelli"
PR1=$(cnt egr_private); sock $ID1 169.254.169.254 80 >/dev/null; python3 -c "import time;time.sleep(1)"
chk "$(( $(cnt egr_private) - PR1 ))" 0 "engellenen paket ayrıca 'özel ağ' diye sayılmadı"
R=$(fw '{"default_deny":false,"ports":[],"blocked":[],"egress_log":false,"egress_block_meta":false}')
chk "$(nft list table inet bektos >/dev/null 2>&1; echo $?)" 1 "ikisi de kapalı: tablo kalktı"
if [ "$ROOT_META" != "000" ] && [ -n "$ROOT_META" ]; then chk "$(sock $ID1 169.254.169.254 80)" baglandi "kapatınca site kullanıcısı yeniden ulaşıyor"; fi

echo "=== G) temizlik"
SID1=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$D1'),0)")
api -X DELETE "$B/api/v1/sites/$SID1?confirm_domain=$D1" >/dev/null
chk "$([ -e /srv/sites/$D1 ] && echo var || echo yok)" yok "siteler gerçekten silindi"
rm -f /tmp/egr.rules cj
echo "=== SONUÇ: $FAILS başarısız"
exit $FAILS
