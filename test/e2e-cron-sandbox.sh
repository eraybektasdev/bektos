#!/usr/bin/env bash
# Zamanlı görevlerin systemd-run sandbox'ı altında çalıştığını gerçek sunucuda (root) dener.
# Panel kurulu ve yönetici hesabı oluşturulmuş olmalı; PANEL_PASSWORD verilir. WordPress sitesini bu betik kurar ve siler.
set -u
cd /tmp
B=http://127.0.0.1:8443
H='Content-Type: application/json'
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAILS=0
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; FAILS=$((FAILS+1)); fi; }
D=cronx.localhost
api -X POST -d "{\"domain\":\"$D\",\"kind\":\"wordpress\",\"admin_email\":\"t@example.com\"}" $B/api/v1/sites >/dev/null
SID=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$D'),0)")
chk "$([ "$SID" != 0 ] && echo var || echo yok)" var "WordPress sitesi kuruldu"
ID=$(stat -c %U /srv/sites/$D/public); HOME_=/srv/sites/$D; LOG=$HOME_/cron.log
add() { api -X POST -d "$1" $B/api/v1/sites/$SID/cron | J "d.get('error') or 'ok'"; }
addj() { python3 -c "import json,sys;print(json.dumps({'schedule':sys.argv[1],'label':sys.argv[2],'command':sys.argv[3]}))" "$1" "$2" "$3" | api -X POST -d @- $B/api/v1/sites/$SID/cron | J "d.get('error') or 'ok'"; }
jid_of() { api $B/api/v1/sites/$SID/cron | J "next((j['id'] for j in d['jobs'] if j['label']=='$1'),'')"; }
CD=/etc/cron.d/bektos-$ID

echo "=== A) sandbox içi davranış (cron satırı elle çalıştırılır)"
mkdir -p /var/cronx-acik && chmod 777 /var/cronx-acik; echo gizli > /tmp/disarida-dosya
# Görev komutu en fazla 500 karakter olabilir; denemeler iki göreve bölünür. Her biri cron.d satırıyla (zamanlama hariç) elle çalıştırılır.
runjob() { # etiket komut: görevi ekler, satırını çalıştırır, günlüğü $LOG'a bırakır
  chk "$(addj '0 0 1 1 *' "$1" "$2")" ok "görev eklendi ($1, ${#2} karakter)"
  JID=$(jid_of "$1"); LINE=$(grep "$ID-$JID " $CD | sed 's/^0 0 1 1 \* root //')
  rm -f $LOG; sh -c "$LINE"; echo "($1: satır çıkış kodu $?)"
}
out() { grep "^$1=" $LOG | head -1 | cut -d= -f2; }
CMD1='echo user=$(id -un); echo home=$HOME; touch /etc/x 2>/dev/null && echo etc=yazildi || echo etc=reddedildi; touch /var/cronx-acik/x 2>/dev/null && echo acik=yazildi || echo acik=reddedildi; echo nnp=$(sed -n s/NoNewPrivs:.//p /proc/self/status); echo hi > $HOME/y.txt && echo site=yazildi; ls /tmp | wc -l | sed s/^/tmp_girdi=/; echo t > /tmp/benim; ps -e --no-headers | wc -l | sed s/^/surec=/'
CMD2='wp --info >/dev/null 2>&1 && echo wp=ok || echo wp=hata; wp option get siteurl >/dev/null 2>&1 && echo db=ok || echo db=hata; mkdir -p $HOME/.cache/x && touch $HOME/.cache/x/y && echo cache=ok; cat /etc/caddy/sites/* >/dev/null 2>&1 && echo caddy=okundu || echo caddy=reddedildi; echo %yuzde'
install -d -m 0700 -o root -g root /etc/bektos # güvenlik duvarı bu dizini 0700 tutar; görevler yine de çalışmalı
runjob sandbox1 "$CMD1"
chk "$(grep -c "systemd-run" $CD)" 1 "cron.d satırı systemd-run kullanıyor"
chk "$(grep -c 'echo user' $CD)" 0 "komut cron satırında yok"
chk "$(stat -c '%U:%a' /etc/bektos-cron/$ID-$JID.sh)" root:644 "betik root sahipli"
chk "$(out user)" "$ID" "görev site kullanıcısıyla çalıştı"
chk "$(out home)" "$HOME_" "HOME site klasörü"
chk "$(out etc)" reddedildi "/etc'ye yazma reddedildi"
chk "$(out acik)" reddedildi "herkese yazılabilir ama site dışı dizine yazma reddedildi (sandbox olmasa yazılırdı)"
chk "$(out nnp)" 1 "NoNewPrivileges etkin"
chk "$(out site)" yazildi "site klasörüne yazma serbest"
chk "$(out tmp_girdi)" 0 "/tmp özel (dışarıdaki dosyalar görünmüyor)"
chk "$([ -e /tmp/benim ] && echo var || echo yok)" yok "görevin /tmp'si ana /tmp'ye karışmadı"
PS=$(out surec); chk "$([ "${PS:-999}" -lt 15 ] && echo az || echo cok)" az "başka süreçler görünmüyor (süreç sayısı $PS)"
api -X DELETE $B/api/v1/sites/$SID/cron/$JID >/dev/null
runjob sandbox2 "$CMD2"
chk "$(out wp)" ok "wp-cli çalışıyor"
chk "$(out db)" ok "veritabanına bağlanıyor"
chk "$(out cache)" ok "HOME altında önbellek yazılabiliyor"
chk "$(out caddy)" reddedildi "/etc/caddy/sites okunamıyor"
chk "$(grep -c '^%yuzde$' $LOG)" 1 "% işareti komutta olduğu gibi çalıştı"
api -X DELETE $B/api/v1/sites/$SID/cron/$JID >/dev/null

echo "=== B) gerçek cron tetiklemesi"
api -X DELETE $B/api/v1/sites/$SID/cron/$JID >/dev/null
chk "$(addj '* * * * *' tetik 'echo cron-tetikledi $(date +%s)')" ok "her dakika görevi eklendi"
rm -f $LOG
for i in $(seq 1 14); do sleep 5; grep -q cron-tetikledi $LOG 2>/dev/null && break; done
chk "$(grep -c cron-tetikledi $LOG 2>/dev/null)" 1 "cron görevi kendi başına çalıştı"
chk "$(stat -c %U $LOG)" "$ID" "günlük dosyasını site kullanıcısı açtı"

echo "=== C) üst üste binme ve başarısızlık"
TJ=$(jid_of tetik); api -X DELETE $B/api/v1/sites/$SID/cron/$TJ >/dev/null
addj '* * * * *' uzun 'sleep 100' >/dev/null; UJ=$(jid_of uzun)
addj '* * * * *' basarisiz 'exit 3' >/dev/null; FJ=$(jid_of basarisiz)
sleep 135
chk "$(systemctl is-active bektos-cron-$ID-$UJ 2>/dev/null)" active "uzun görev hâlâ çalışıyor"
chk "$([ "$(journalctl -t bektos-cron --no-pager 2>/dev/null | grep -c "$ID/$UJ")" -ge 1 ] && echo var || echo yok)" var "üst üste binen çalışma atlandı ve sistem günlüğüne yazıldı"
chk "$([ "$(journalctl -t bektos-cron --no-pager 2>/dev/null | grep -c "$ID/$FJ")" -ge 1 ] && echo var || echo yok)" var "başarısız görev sistem günlüğüne yazıldı"
systemctl stop bektos-cron-$ID-$UJ 2>/dev/null
api -X DELETE $B/api/v1/sites/$SID/cron/$UJ >/dev/null; api -X DELETE $B/api/v1/sites/$SID/cron/$FJ >/dev/null

echo "=== D) bellek sınırı"
addj '0 0 1 1 *' bellek 'php -d memory_limit=-1 -r '"'"'$a=str_repeat("x",1500*1024*1024); echo "bellek-asildi\n";'"'"'; echo cikis=$?' >/dev/null
MJ=$(jid_of bellek); LINE=$(grep "$ID-$MJ" $CD | sed 's/^0 0 1 1 \* root //')
rm -f $LOG; sh -c "$(echo "$LINE" | sed 's/-p MemoryMax=1G/-p MemoryMax=3G/')"
chk "$(grep -c bellek-asildi $LOG)" 1 "kontrol: sınır yeterliyken 1,5 GB ayıran görev çalıştı"
rm -f $LOG; sh -c "$LINE"
chk "$(grep -c bellek-asildi $LOG)" 0 "bellek sınırı (1G) aşan görev öldürüldü ($(grep cikis $LOG))"
api -X DELETE $B/api/v1/sites/$SID/cron/$MJ >/dev/null

echo "=== E) WordPress cron anahtarı"
chk "$(api -X POST -d '{"enabled":true}' $B/api/v1/sites/$SID/cron/wp | J "d.get('error') or d['wpcron']")" True "WP cron açıldı"
LINE=$(grep wpcron $CD | sed 's/^\*\/5 \* \* \* \* root //'); rm -f $LOG; sh -c "$LINE"; RC=$?
chk "$RC" 0 "wp cron event run sandbox içinde çıkış kodu 0"
chk "$(grep -ci 'error\|fatal' $LOG)" 0 "wp cron günlüğünde hata yok ($(head -c 80 $LOG | tr '\n' ' '))"

echo "=== F) eski biçimden geçiş (ajan yeniden başlayınca)"
JS=$(cat /var/lib/bektos/cron/$D.json)
printf '# eski\n* * * * * %s cd %s/public && ( echo eski-biçim ) >> %s 2>&1\n' "$ID" "$HOME_" "$LOG" > $CD
systemctl restart bektos-agent; sleep 3
chk "$(grep -c systemd-run $CD)" "$(echo "$JS" | J 'len(d)')" "eski cron dosyası yeni biçime çevrildi (görev sayısı kadar satır)"
chk "$(grep -c eski $CD)" 0 "eski satır kalmadı"
chk "$(ls /etc/bektos-cron/$ID-*.sh | wc -l)" "$(echo "$JS" | J 'len(d)')" "her görev için betik var"

echo "=== G) temizlik"
api -X POST -d '{"enabled":false}' $B/api/v1/sites/$SID/cron/wp >/dev/null
chk "$(ls /etc/bektos-cron/$ID-*.sh 2>/dev/null | wc -l)" 0 "görevler silinince betikler de gitti"
chk "$([ -e $CD ] && echo var || echo yok)" yok "görevler silinince cron.d dosyası gitti"
addj '@daily' son true >/dev/null
api -X DELETE "$B/api/v1/sites/$SID?confirm_domain=$D" >/dev/null
chk "$(ls /etc/bektos-cron/$ID-*.sh 2>/dev/null | wc -l)" 0 "site silinince betikler gitti"
chk "$([ -e $CD ] && echo var || echo yok)" yok "site silinince cron.d dosyası gitti"
rm -rf /tmp/disarida-dosya /var/cronx-acik

echo "=== SONUÇ: $FAILS başarısız"
exit $((FAILS>0))
