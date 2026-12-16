#!/usr/bin/env bash
# Sürüm güncellemesini gerçek sunucuda (root) dener: eski sürümde veri kurulur (PHASE=pre), update.sh ile yeni sürüme geçilir,
# sonra aynı veri sağlam mı bakılır (PHASE=post). Panel kurulu ve yönetici hesabı oluşturulmuş olmalı; PANEL_PASSWORD verilir.
#   PHASE=pre  PANEL_PASSWORD=... bash e2e-upgrade.sh     (eski sürümde)
#   <update.sh çalıştırılır>
#   PHASE=post PANEL_PASSWORD=... bash e2e-upgrade.sh     (yeni sürümde)
# pre: WordPress (+cron görevi, yedek), Node (heroku örneği) ve statik site kurar, güvenlik duvarına bir engel yazar, durumu
# /root/upg.state altına kaydeder. post: karşılaştırır, yeni sürümün özelliklerini açıp dener, her şeyi siler.
set -u
cd /tmp
B=http://127.0.0.1:8443
H='Content-Type: application/json'
PHASE=${PHASE:?PHASE=pre|post gerekli}
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
sid() { api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$1'),0)"; }
sleep_() { python3 -c "import time;time.sleep($1)"; }
FAILS=0
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; FAILS=$((FAILS+1)); fi; }
via() { curl -sk -m 30 --resolve "$1:443:127.0.0.1" -o /dev/null -w '%{http_code}' "https://$1/"; }
WP=wp.localhost; APP=app.localhost; ST=st.localhost; S=/root/upg.state
STATE_DOMAINS="$WP $APP $ST"

if [ "$PHASE" = pre ]; then
  echo "=== ESKİ SÜRÜM: veri kurulur ($(/usr/local/bin/paneld --version 2>&1 | head -1))"
  api -X POST -d "{\"domain\":\"$WP\",\"kind\":\"wordpress\",\"admin_email\":\"t@example.com\"}" $B/api/v1/sites >/dev/null
  api -X POST -d "{\"domain\":\"$ST\",\"kind\":\"static\"}" $B/api/v1/sites >/dev/null
  api -X POST -d "{\"domain\":\"$APP\",\"kind\":\"node\",\"repo_url\":\"https://github.com/heroku/node-js-getting-started\",\"branch\":\"main\"}" $B/api/v1/sites >/dev/null
  WPID=$(sid $WP)
  for d in $STATE_DOMAINS; do chk "$([ "$(sid $d)" != 0 ] && echo var || echo yok)" var "$d kuruldu"; done
  WPU=$(stat -c %U /srv/sites/$WP/public)
  api -X POST -d '{"schedule":"* * * * *","label":"upg-test","command":"date +%s >> $HOME/cron-upg.log"}' $B/api/v1/sites/$WPID/cron >/dev/null
  chk "$(api $B/api/v1/sites/$WPID/cron | J "any(j['label']=='upg-test' for j in d['jobs'])")" True "cron görevi eklendi"
  api -X PUT -d '{"default_deny":false,"ports":[],"blocked":["203.0.113.7"]}' $B/api/v1/firewall >/dev/null
  chk "$(api $B/api/v1/firewall | J "d['config']['blocked']")" "['203.0.113.7']" "güvenlik duvarı engeli yazıldı"
  api -X POST -d '{}' $B/api/v1/sites/$WPID/backups >/dev/null
  chk "$(api $B/api/v1/sites/$WPID/backups | J "len(d)>=1 if isinstance(d,list) else len(d.get('backups',[]))>=1")" True "yedek alındı"
  # kullanıcı verisi: yazı ve statik dosya
  runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public post create --post_title=GuncellemeTesti --post_status=publish --porcelain >/dev/null 2>&1
  echo upg-marker > /srv/sites/$ST/public/marker.txt; chown "$(stat -c %U /srv/sites/$ST)": /srv/sites/$ST/public/marker.txt
  sleep_ 70   # cron en az bir kez çalışsın
  {
    echo "WPID=$WPID"; echo "WPU=$WPU"
    echo "SITES=\"$(api $B/api/v1/sites | J "sorted((x['domain'],x['id'],x.get('port',0)) for x in d)")\""
    echo "CRON_LINES=$(wc -l < /srv/sites/$WP/cron-upg.log 2>/dev/null || echo 0)"
    echo "BACKUPS=$(ls /var/backups/bektos/$WP 2>/dev/null | wc -l)"
    echo "POSTS=$(runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public post list --post_type=post --format=count 2>/dev/null)"
  } > $S
  for d in $STATE_DOMAINS; do echo "# HTTP $d $(via $d)" >> $S; done
  cat $S
  echo "=== HAZIR: şimdi update.sh çalıştırın, sonra PHASE=post"
  exit 0
fi

echo "=== YENİ SÜRÜM: veri sağlam mı ($(/usr/local/bin/paneld --version 2>&1 | head -1))"
[ -f $S ] || { echo "FAIL durum dosyası yok"; exit 1; }
# shellcheck disable=SC1090
. $S
chk "$(systemctl is-active bektos bektos-agent | tr '\n' ' ')" "active active " "iki servis çalışıyor"
chk "$(curl -s $B/api/v1/health | J "d['status']+'/'+str(d['agent_ok'])")" ok/True "health ok, ajan yanıt veriyor"
chk "$(api $B/api/v1/me | J "d.get('username','?')")" admin "aynı parolayla giriş çalışıyor"
NOW=$(api $B/api/v1/sites | J "sorted((x['domain'],x['id'],x.get('port',0)) for x in d)")
chk "$NOW" "$SITES" "site listesi, kimlikleri ve portları aynı"
for d in $STATE_DOMAINS; do
  want=$(awk -v d="$d" '$2=="HTTP" && $3==d {print $4}' $S); chk "$(via $d)" "$want" "$d güncellemeden sonra aynı HTTP kodu ($want)"
done
chk "$(curl -sk --resolve $ST:443:127.0.0.1 https://$ST/marker.txt)" upg-marker "statik dosya içeriği duruyor"
chk "$(runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public post list --post_type=post --format=count 2>/dev/null)" "$POSTS" "WordPress yazı sayısı aynı ($POSTS)"
chk "$(runuser -u "$WPU" -- wp --path=/srv/sites/$WP/public db check 2>&1 | grep -c 'Success')" 1 "wp db check: veritabanı sağlam"
chk "$(ls /var/backups/bektos/$WP | wc -l)" "$BACKUPS" "yedek dosyaları duruyor"
chk "$(api $B/api/v1/sites/$WPID/backups | J "len(d)>=1 if isinstance(d,list) else len(d.get('backups',[]))>=1")" True "yedek listesi API'de"
chk "$(api $B/api/v1/firewall | J "d['config']['blocked']")" "['203.0.113.7']" "güvenlik duvarı engeli korundu"
chk "$(nft list ruleset 2>/dev/null | grep -c 203.0.113.7)" 1 "engel nftables'ta yüklü"
chk "$(api $B/api/v1/firewall | J "(d['config'].get('egress_log'),d['config'].get('egress_block_local'),d['config'].get('egress_block_meta'))")" "(False, False, False)" "yeni anahtarlar kapalı gelir"
echo "--- cron: eski biçimden yeni sandbox biçimine geçiş"
CD=/etc/cron.d/bektos-$WPU
chk "$(grep -c 'systemd-run' $CD 2>/dev/null)" 1 "cron dosyası yeni biçimde (systemd-run)"
chk "$(api $B/api/v1/sites/$WPID/cron | J "any(j['label']=='upg-test' for j in d['jobs'])")" True "cron görevi listede"
sleep_ 130
NEWL=$(wc -l < /srv/sites/$WP/cron-upg.log 2>/dev/null || echo 0)
chk "$([ "$NEWL" -gt "$CRON_LINES" ] && echo artti || echo ayni)" artti "cron güncellemeden sonra çalışmaya devam ediyor ($CRON_LINES -> $NEWL)"
echo "--- yeni sürümün özellikleri eski veriyle çalışıyor"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":["203.0.113.7"],"egress_log":true,"egress_block_local":true,"egress_lo_ports":[]}' $B/api/v1/firewall >/dev/null
sleep_ 25
for d in $STATE_DOMAINS; do chk "$(via $d)" "$(awk -v d="$d" '$2=="HTTP" && $3==d {print $4}' $S)" "$d yerel sınır açıkken de aynı"; done
chk "$(api $B/api/v1/firewall | J "d.get('egress_counts',{}).get('egr_lo_blocked',0)")" 0 "meşru iş yükü engellenmedi"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":[]}' $B/api/v1/firewall >/dev/null
NS=upg-new.localhost
api -X POST -d "{\"domain\":\"$NS\",\"kind\":\"static\"}" $B/api/v1/sites >/dev/null
chk "$(sleep_ 3; via $NS)" 200 "güncellemeden sonra yeni site kurulabiliyor"
echo "--- temizlik"
for d in $STATE_DOMAINS $NS; do i=$(sid $d); [ "$i" != 0 ] && api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$d" >/dev/null; done
chk "$(for d in $STATE_DOMAINS $NS; do [ -e /srv/sites/$d ] && echo x; done | wc -l)" 0 "siteler silindi"
echo "=== SONUÇ: $FAILS başarısız"
