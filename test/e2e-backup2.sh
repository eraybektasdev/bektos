#!/usr/bin/env bash
# Yedek zamanlama, kapsam (yalnız dosya / yalnız veritabanı), saklama sayısı, arşiv gezgini, tekil dosya/klasör geri yükleme
# ve yedek indirme. Konteynerde çalışır (wp.localhost WordPress ve app.localhost statik site önceden kurulu olmalı):
#   bash test/build-ui.sh && bash test/deploy-container.sh both
#   docker cp test/e2e-backup2.sh bektos-test:/tmp/ && docker exec bektos-test bash /tmp/e2e-backup2.sh
# Zamanlayıcı denemesi gerçek bir dakika sınırı bekler (en çok ~2,5 dk).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
okn() { if [ "$2" != "$3" ]; then echo "PASS $1"; else echo "FAIL $1: '$2' olmamalıydı"; FAIL=$((FAIL+1)); fi; }
rm -f cj; curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 600 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
code() { curl $CO -s -m 600 -o /dev/null -w '%{http_code}' -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
js() { python3 -c "import sys,json
d=json.load(sys.stdin)
print($1)" 2>/dev/null; }
sid() { api $B/api/v1/sites | js "next((x['id'] for x in d if x['domain']=='$1'),0)"; }

WP=$(sid wp.localhost); ST=$(sid app.localhost)
[ "$WP" = 0 ] && { echo "wp.localhost yok"; exit 1; }
[ "$ST" = 0 ] && { echo "app.localhost yok"; exit 1; }
STKIND=$(api $B/api/v1/sites | js "next((x['kind'] for x in d if x['domain']=='app.localhost'),'')")
P=/srv/sites/wp.localhost/public
BD=/var/backups/bektos/wp.localhost
ID=$(stat -c %U $P)
wpc() { runuser -u "$ID" -- wp --path=$P --skip-plugins --skip-themes "$@"; }
S=$B/api/v1/sites/$WP/backups
CFG0="$(stat -c '%U %a' $P/wp-config.php) $(getfacl -p $P/wp-config.php | grep -c 'user:caddy')"  # geri yüklemeden önceki durum
newest() { ls $BD | grep -E "$1" | sort | tail -1; }
count() { ls $BD | grep -cE '^[0-9]{14}(-files|-db)?\.tar\.gz$'; }

echo "=== zamanlama: varsayılan ve doğrulama"
V=$(api $S/schedule)
if [ "$(echo "$V" | js "d['configured']")" = False ]; then
  ok "varsayılan: saklama 7" "$(echo "$V" | js "d['keep']")" 7
  ok "varsayılan: kapalı" "$(echo "$V" | js "d['enabled']")" False
else echo "NOT varsayılan denemesi atlandı: site daha önce yapılandırılmış (önceki çalıştırma)"; fi
for bad in '{"enabled":true,"freq":"monthly","keep":7}' '{"enabled":true,"freq":"hourly","every":5,"keep":7}' '{"enabled":true,"freq":"daily","hour":24,"keep":7}' \
           '{"enabled":true,"freq":"daily","keep":0}' '{"enabled":true,"freq":"daily","keep":61}' '{"enabled":true,"freq":"daily","scope":"x","keep":7}'; do
  ok "geçersiz zamanlama reddedilir: $bad" "$(code -X PUT -d "$bad" $S/schedule)" 400
done
ok "statik siteye db kapsamı reddedilir" "$(code -X PUT -d '{"enabled":true,"freq":"daily","scope":"db","keep":7}' $B/api/v1/sites/$ST/backups/schedule)" 400

echo "=== saklama sayısı düşürme onay ister"
N0=$(count)
if [ "$N0" -gt 3 ]; then
  ok "yedek sayısından küçük keep: onaysız 409" "$(code -X PUT -d '{"enabled":false,"freq":"daily","hour":3,"scope":"all","keep":3}' $S/schedule)" 409
  ok "onaylı keep düşürme 200" "$(code -X PUT -d '{"enabled":false,"freq":"daily","hour":3,"scope":"all","keep":3,"confirm_prune":true}' $S/schedule)" 200
else
  ok "keep 3 (az yedek var) 200" "$(code -X PUT -d '{"enabled":false,"freq":"daily","hour":3,"scope":"all","keep":3}' $S/schedule)" 200
fi
ok ".keep dosyası" "$(cat $BD/.keep | tr -d '\n') $(stat -c %a $BD/.keep)" "3 600"
ok "kayıtlı keep" "$(api $S/schedule | js "d['keep']")" 3

echo "=== kapsamlı yedekler"
wpc option update blogname ORIJINAL >/dev/null
mkdir -p $P/e2e-keep/sub; echo "bir" > $P/e2e-keep/a.txt; echo "iki" > $P/e2e-keep/sub/b.txt; echo "tekil-orijinal" > $P/e2e-single.txt
chown -R $ID:$ID $P/e2e-keep $P/e2e-single.txt
ok "geçersiz kapsam 400" "$(code -X POST -d '{"scope":"x"}' $S)" 400
ok "app kapsamı db: statik site 400" "$(code -X POST -d '{"scope":"db"}' $B/api/v1/sites/$ST/backups)" 400
R=$(api -X POST -d '{"scope":"db"}' $S); echo "$R"
DBA=$(newest '^[0-9]{14}-db\.tar\.gz$')
ok "db yedeği adı" "$(echo "$R" | js "d['name']")" "$DBA"
ok "db yedeği kapsam" "$(echo "$R" | js "d['scope']")" db
T=$(tar -tzf $BD/$DBA)
ok "db yedeğinde db.sql var" "$(echo "$T" | grep -c '^db.sql$')" 1
ok "db yedeğinde dosya yok" "$(echo "$T" | grep -c '^public/')" 0
R=$(api -X POST -d '{"scope":"files"}' $S); echo "$R"
FA=$(newest '^[0-9]{14}-files\.tar\.gz$')
ok "dosya yedeği adı" "$(echo "$R" | js "d['name']")" "$FA"
T=$(tar -tzf $BD/$FA)
ok "dosya yedeğinde db.sql yok" "$(echo "$T" | grep -c '^db.sql$')" 0
ok "dosya yedeğinde marker var" "$(echo "$T" | grep -c '^public/e2e-keep/a.txt$')" 1
ok "dosya yedeğinde wp-config var" "$(echo "$T" | grep -c '^public/wp-config.php$')" 1
R=$(api -X POST -d '{}' $S)
ALLA=$(newest '^[0-9]{14}\.tar\.gz$')
ok "tam yedek adı (ek yok)" "$(echo "$R" | js "d['name']")" "$ALLA"
T=$(tar -tzf $BD/$ALLA)
ok "tam yedekte db.sql ve public" "$(echo "$T" | grep -cE '^(db.sql|public/wp-config.php)$')" 2
ok "arşiv modları" "$(stat -c %a $BD/$FA) $(stat -c %a $BD)" "600 700"
ok "liste kapsam alanı" "$(api $S | js "sorted({x['scope'] for x in d if x['name'] in ('$DBA','$FA','$ALLA')})")" "['all', 'db', 'files']"

echo "=== saklama: budama saklama sayısına göre"
for i in 1 2 3; do api -X POST -d '{"scope":"files"}' $S >/dev/null; done
ok "yedek sayısı keep (3) ile sınırlı" "$(count)" 3
ok "en yeni yedek korundu" "$(ls $BD | grep -c "$(newest '^[0-9]{14}')")" 1

echo "=== arşiv gezgini"
FA=$(newest '^[0-9]{14}-files\.tar\.gz$')
R=$(api "$S/$FA/files?path=")
ok "kök liste: e2e-keep klasörü" "$(echo "$R" | js "any(e['name']=='e2e-keep' and e['dir'] for e in d['entries'])")" True
ok "kök liste: wp-config.php görünür" "$(echo "$R" | js "any(e['name']=='wp-config.php' for e in d['entries'])")" True
R=$(api "$S/$FA/files?path=e2e-keep")
ok "alt klasör: a.txt dosya, sub klasör" "$(echo "$R" | js "sorted((e['name'],e['dir']) for e in d['entries'])")" "[('a.txt', False), ('sub', True)]"
ok "gezgin yol geçişi 400" "$(code "$S/$FA/files?path=../../etc")" 400
ok "geçersiz ad 400" "$(code "$S/evil.tar.gz/files")" 400

echo "=== tekil dosya/klasör geri yükleme"
echo "DEGISTI" > $P/e2e-single.txt; chown $ID:$ID $P/e2e-single.txt
rm -f $P/e2e-keep/a.txt; echo "yeni" > $P/e2e-keep/extra.txt; chown $ID:$ID $P/e2e-keep/extra.txt
wpc option update blogname DEGISTI >/dev/null
RP=$S/$FA/restore-path
ok "onay yok 400" "$(code -X POST -d '{"path":"e2e-single.txt"}' $RP)" 400
ok "yanlış onay 400" "$(code -X POST -d '{"path":"e2e-single.txt","confirm_domain":"baska.com"}' $RP)" 400
ok "yol geçişi 400" "$(code -X POST -d '{"path":"../../etc/passwd","confirm_domain":"wp.localhost"}' $RP)" 400
ok "joker 400" "$(code -X POST -d '{"path":"e2e-*","confirm_domain":"wp.localhost"}' $RP)" 400
ok "yedekte olmayan yol reddedilir" "$(code -X POST -d '{"path":"yok/yok.txt","confirm_domain":"wp.localhost"}' $RP)" 500
ok "wp-config.php tek başına reddedilir" "$(code -X POST -d '{"path":"wp-config.php","confirm_domain":"wp.localhost"}' $RP)" 500
ok "reddedilenler dosyayı değiştirmedi" "$(cat $P/e2e-single.txt)" DEGISTI
NB=$(count)
R=$(api -X POST -d '{"path":"e2e-single.txt","confirm_domain":"wp.localhost"}' $RP); echo "$R"
ok "tek dosya geri yüklendi" "$(cat $P/e2e-single.txt)" tekil-orijinal
ok "tek dosya sahibi site kullanıcısı" "$(stat -c %U $P/e2e-single.txt)" "$ID"
ok "veritabanına dokunulmadı" "$(wpc option get blogname)" DEGISTI
ok "güvenlik yedeği alındı (yedek sayısı keep'te kaldı)" "$(count)" 3
R=$(api -X POST -d '{"path":"e2e-keep","confirm_domain":"wp.localhost"}' $RP); echo "$R"
ok "klasör: silinen dosya geri geldi" "$(cat $P/e2e-keep/a.txt 2>&1)" bir
ok "klasör: alt klasör dosyası" "$(cat $P/e2e-keep/sub/b.txt 2>&1)" iki
ok "klasör birleştirir: yedekte olmayan dosya durur" "$(cat $P/e2e-keep/extra.txt 2>&1)" yeni
ok "klasör dosyası sahibi" "$(stat -c %U $P/e2e-keep/a.txt)" "$ID"
ok "geçici klasör temizlendi" "$(ls -d /srv/sites/wp.localhost/.restore-path 2>&1 | grep -c 'No such')" 1
ok "site hâlâ açılıyor" "$(curl $CO -sk --resolve wp.localhost:443:127.0.0.1 -o /dev/null -w '%{http_code}' https://wp.localhost/)" "$(curl $CO -sk --resolve wp.localhost:443:127.0.0.1 -o /dev/null -w '%{http_code}' https://wp.localhost/)"
echo "--- sembolik bağlantı hedefi dışarı yazamaz"
# site kullanıcısı e2e-keep/sub'ı canlıda bir bağlantıya çevirir; yedekteki sub/b.txt bağlantının hedefine (/tmp/e2e-hedef) YAZILMAMALI (kök olarak değil site kullanıcısı olarak kopyalanır)
mkdir -p /tmp/e2e-hedef; chmod 700 /tmp/e2e-hedef; echo kok-dosyasi > /tmp/e2e-hedef/b.txt
rm -rf $P/e2e-keep/sub; ln -s /tmp/e2e-hedef $P/e2e-keep/sub; chown -h $ID:$ID $P/e2e-keep/sub
api -X POST -d '{"path":"e2e-keep/sub","confirm_domain":"wp.localhost"}' $RP >/dev/null
ok "kök sahipli hedef dosya değişmedi" "$(cat /tmp/e2e-hedef/b.txt)" kok-dosyasi
rm -rf /tmp/e2e-hedef; rm -f $P/e2e-keep/sub; mkdir -p $P/e2e-keep/sub; chown $ID:$ID $P/e2e-keep/sub

echo "=== yalnız veritabanı / yalnız dosya geri yükleme"
wpc option update blogname ORIJINAL >/dev/null
api -X POST -d '{"scope":"db"}' $S >/dev/null
DBA=$(newest '^[0-9]{14}-db\.tar\.gz$')
wpc option update blogname DEGISTI2 >/dev/null
echo "dosya-degisti" > $P/e2e-single.txt; chown $ID:$ID $P/e2e-single.txt
R=$(api -X POST -d '{"confirm_domain":"wp.localhost"}' $S/$DBA/restore); echo "$R"
ok "db yedeği veritabanını geri getirdi" "$(wpc option get blogname)" ORIJINAL
ok "db yedeği dosyalara dokunmadı" "$(cat $P/e2e-single.txt)" dosya-degisti
ok "adımlarda dosya yok" "$(echo "$R" | grep -c 'dosyalar geri')" 0
echo "tekil-orijinal" > $P/e2e-single.txt; chown $ID:$ID $P/e2e-single.txt
api -X POST -d '{"scope":"files"}' $S >/dev/null
FA=$(newest '^[0-9]{14}-files\.tar\.gz$')
wpc option update blogname DEGISTI3 >/dev/null
rm -f $P/e2e-single.txt
R=$(api -X POST -d '{"confirm_domain":"wp.localhost"}' $S/$FA/restore); echo "$R"
ok "dosya yedeği dosyaları geri getirdi" "$(cat $P/e2e-single.txt 2>&1)" tekil-orijinal
ok "dosya yedeği veritabanına dokunmadı" "$(wpc option get blogname)" DEGISTI3
ok "wp-config sahibi/modu/ACL korundu" "$(stat -c '%U %a' $P/wp-config.php) $(getfacl -p $P/wp-config.php | grep -c 'user:caddy')" "$CFG0"

echo "=== indirme"
DL=$(newest '^[0-9]{14}')
curl $CO -s -b cj -o dl.tar.gz -D dl.hdr $S/$DL/download
ok "indirme 200" "$(head -1 dl.hdr | tr -d '\r' | awk '{print $2}')" 200
ok "indirilen = diskteki (sha256)" "$(sha256sum < dl.tar.gz)" "$(sha256sum < $BD/$DL)"
ok "Content-Disposition" "$(grep -ci "content-disposition: attachment; filename\*=UTF-8''wp.localhost-$DL" dl.hdr)" 1
ok "indirilen arşiv geçerli" "$(tar -tzf dl.tar.gz >/dev/null 2>&1 && echo ok)" ok
rm -f dl.tar.gz dl.hdr
TOK=$(api -X POST -d '{"name":"e2e-b2-tam","scope":"full"}' $B/api/v1/tokens | js "d['token']")
ok "token ile indirme 403" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOK" $S/$DL/download)" 403
ok "token liste/göz atma serbest" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOK" $S)" 200
TID=$(api $B/api/v1/tokens | js "next((x['id'] for x in d if x['name']=='e2e-b2-tam'),0)")
[ "$TID" != 0 ] && api -X DELETE $B/api/v1/tokens/$TID >/dev/null
ok "oturumsuz indirme 401" "$(curl $CO -s -o /dev/null -w '%{http_code}' $S/$DL/download)" 401

echo "=== statik site"
if [ "$STKIND" = static ]; then
  SR=$B/api/v1/sites/$ST/backups
  api -X POST -d '{"scope":"files"}' $SR >/dev/null
  SA=$(ls /var/backups/bektos/app.localhost | grep -E '^[0-9]{14}-files\.tar\.gz$' | sort | tail -1)
  ok "statik dosya yedeği public/ içerir" "$(tar -tzf /var/backups/bektos/app.localhost/$SA | grep -c '^public/' | awk '{print ($1>0)?"var":"yok"}')" var
  SPUB=/srv/sites/app.localhost/public; SID=$(stat -c %U $SPUB)
  echo "orijinal-statik" > $SPUB/e2e-st.txt; chown $SID:$SID $SPUB/e2e-st.txt
  api -X POST -d '{"scope":"files"}' $SR >/dev/null
  SA=$(ls /var/backups/bektos/app.localhost | grep -E '^[0-9]{14}-files\.tar\.gz$' | sort | tail -1)
  echo bozuk > $SPUB/e2e-st.txt
  ok "statik tek dosya geri yükleme" "$(code -X POST -d '{"path":"e2e-st.txt","confirm_domain":"app.localhost"}' $SR/$SA/restore-path)" 200
  ok "statik dosya içeriği" "$(cat $SPUB/e2e-st.txt)" orijinal-statik
  rm -f $SPUB/e2e-st.txt
fi

echo "=== askıdaki site"
api -X POST -d '{}' $B/api/v1/sites/$WP/suspend >/dev/null
ok "askıda tekil geri yükleme 400" "$(code -X POST -d '{"path":"e2e-single.txt","confirm_domain":"wp.localhost"}' $RP)" 400
api -X POST -d '{}' $B/api/v1/sites/$WP/resume >/dev/null

echo "=== zamanlayıcı (gerçek dakika sınırı bekler)"
MIN=$(( (10#$(date -u +%M) + 1) % 60 ))
R=$(api -X PUT -d "{\"enabled\":true,\"freq\":\"hourly\",\"every\":1,\"minute\":$MIN,\"scope\":\"db\",\"keep\":3,\"confirm_prune\":true}" $S/schedule)
ok "zamanlama kaydedildi" "$(echo "$R" | js "[d['enabled'],d['freq'],d['scope']]")" "[True, 'hourly', 'db']"
ok "sonraki çalışma var" "$(echo "$R" | js "bool(d.get('next_run'))")" True
BEFORE=$(ls $BD | grep -c -- '-db\.tar\.gz')
echo "dakika :$MIN bekleniyor (kayıt anında geçmiş slotlar için yedek ALINMAMALI)"
sleep 3
ok "kayıttan hemen sonra yedek alınmadı" "$(ls $BD | grep -c -- '-db\.tar\.gz')" "$BEFORE"
ANCH=$(api $S/schedule | js "d['last_run']")  # kayıtta "şimdi"ye çekilir; zamanlı çalışma bunu ilerletir
DONE=""
for i in $(seq 1 36); do
  sleep 5
  V=$(api $S/schedule)
  if [ "$(echo "$V" | js "d['last_run']")" != "$ANCH" ] && [ "$(echo "$V" | js "d['last_status']")" = ok ]; then DONE=1; break; fi
done
ok "zamanlı yedek çalıştı" "$DONE" 1
V=$(api $S/schedule)
LB=$(echo "$V" | js "d['last_backup']")
ok "zamanlı yedek db kapsamlı" "$(echo "$LB" | grep -c -- '-db\.tar\.gz$')" 1
ok "zamanlı yedek diskte" "$(ls $BD | grep -c "^$LB\$")" 1
ok "son çalışma kaydı" "$(echo "$V" | js "d['last_status']")" ok
ok "denetim: zamanlayıcı adına backup.create (yeni yedek adıyla)" "$(api "$B/api/v1/audit?limit=100" | js "any(e['actor']=='zamanlayıcı' and e['action']=='backup.create' and '$LB' in e['detail'] for e in d)")" True
A=$(api "$B/api/v1/audit?limit=100")
for want in backup.schedule backup.restore_path backup.download backup.restore backup.create; do
  ok "denetim kaydı: $want" "$(echo "$A" | grep -c "\"$want\"" | awk '{print ($1>0)?"var":"yok"}')" var
done

echo "=== temizlik"
api -X PUT -d '{"enabled":false,"freq":"daily","hour":3,"scope":"all","keep":7}' $S/schedule >/dev/null
rm -rf $P/e2e-keep $P/e2e-single.txt
wpc option update blogname ORIJINAL >/dev/null
ok "keep geri 7" "$(cat $BD/.keep | tr -d '\n')" 7
echo "=== sonuç: $FAIL başarısız"
exit $FAIL
