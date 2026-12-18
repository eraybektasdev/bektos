#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh sonrası). Veritabanı araçları: tablo bakımı, SQL dökümü indirme/yükleme (büyük dosya akışı,
# kötü niyetli döküm, güvenlik yedeği), kullanıcı-yetki matrisi, uzaktan erişim (sunucu anahtarı + site bazlı izin listesi), askı, token, denetim kaydı.
# wp.localhost (WordPress) sitesi var sayılır; ek veritabanı (shop) ve zzother veritabanını kendisi kurar ve siler. Çıktı: e2e-dbtools.out
# Uzak bağlantı denemesi: konteynerin kendi adresi (172.17.x.x) üzerinden; MariaDB bağlantıyı bu adresten görür.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 900 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
dl() { local out=$1; shift; curl $CO -s -m 900 -b cj -o "$out" -w '%{http_code}' "$@"; }
code() { curl $CO -s -o /dev/null -w '%{http_code}' -m 900 "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
PASS=0; FAIL=0
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: beklenen '$3' gelen '$2'"; fi; }
has() { if echo "$2" | grep -q -- "$3"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1: '$3' yok: $(echo "$2" | head -c 300)"; fi; }
hasnt() { if echo "$2" | grep -q -- "$3"; then FAIL=$((FAIL+1)); echo "FAIL $1: '$3' VAR: $(echo "$2" | head -c 300)"; else PASS=$((PASS+1)); echo "ok   $1"; fi; }
D=wp.localhost
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='$D')")
S=$B/api/v1/sites/$SID; DB=$S/db
MAIN=$(api $DB | J "d['name']")
ADDR=$(hostname -I | awk '{print $1}')
echo "site=$SID main=$MAIN addr=$ADDR"
# Ajan PrivateTmp ile çalışır: geçici klasörler onun /var/tmp'sindedir (konteyner kökünden görünmez).
agtmp() { ls -d /proc/$(systemctl show -p MainPID --value bektos-agent)/root/var/tmp/bektos-db$1.* 2>/dev/null | wc -l; }
sq() { mysql -N -e "$1" 2>&1; }
TOK=$(api -X POST -d '{"name":"e2e-dbt","scope":"full"}' $B/api/v1/tokens | J "d['token']")
TR=$(api -X POST -d '{"name":"e2e-dbt-ro","scope":"read"}' $B/api/v1/tokens | J "d['token']")
cleanup() {
  sq "DROP DATABASE IF EXISTS zzother" >/dev/null; sq "DROP USER IF EXISTS 'zzother'@'localhost'" >/dev/null
  for i in $(api $B/api/v1/tokens | J "' '.join(str(t['id']) for t in d if t['name'].startswith('e2e-dbt'))"); do api -X DELETE $B/api/v1/tokens/$i >/dev/null; done
}
trap cleanup EXIT
api -X POST -d '{"name":"shop"}' $DB/extra | J "d.get('error') or 'ek veritabanı shop'"
SHOP=${MAIN}_shop
sq "CREATE DATABASE IF NOT EXISTS zzother; CREATE TABLE IF NOT EXISTS zzother.secret (a int); INSERT INTO zzother.secret VALUES (42)" >/dev/null

echo "=== tablolar"
R=$(api "$DB/tables"); echo "$R" | J "('tablo', len(d['tables']), d['db'])"
ok "ana veritabanı adı" "$(echo "$R" | J "d['db']")" "$MAIN"
has "wp_options listede" "$R" '"wp_options"'
ok "ek veritabanı boş" "$(api "$DB/tables?db=shop" | J "len(d['tables'])")" 0
ok "olmayan ek veritabanı 400" "$(code -b cj "$DB/tables?db=yok")" 400
ok "geçersiz db adı 400" "$(code -b cj "$DB/tables?db=a%3Bb")" 400
ok "WordPress olmayan site 400" "$(code -b cj "$B/api/v1/sites/$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['kind']!='wordpress')")/db/tables")" 400

echo "=== bakım"
for a in check analyze optimize; do
  R=$(api -X POST -d "{\"action\":\"$a\"}" $DB/maintain)
  ok "$a tüm tablolar hatasız" "$(echo "$R" | J "d.get('error') or (len(d['results'])>5 and all(r['status']=='ok' for r in d['results']))")" True
done
ok "seçili tablo" "$(api -X POST -d '{"action":"check","tables":["wp_options","wp_posts"]}' $DB/maintain | J "sorted(r['table'] for r in d['results'])")" "['wp_options', 'wp_posts']"
for bad in '{"action":"drop"}' '{"action":"check","tables":["wp_options; DROP DATABASE x"]}' '{"action":"check","tables":["wp_yok"]}' '{"action":"check","tables":["../x"]}' '{"action":"optimize","db":"A;b"}'; do
  ok "reddedilir $bad" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "$bad" $DB/maintain)" 400
done
ok "tablolar hâlâ sağlam" "$(sq "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='$MAIN'" | awk '{print ($1>5)?"ok":"az"}')" ok
BK0=$(ls /var/backups/bektos/$D 2>/dev/null | wc -l)
has "onarım onaysız 400" "$(api -X POST -d '{"action":"repair"}' $DB/maintain)" "confirm_domain"
ok "onaysız onarımda yedek alınmadı" "$(ls /var/backups/bektos/$D 2>/dev/null | wc -l)" "$BK0"
R=$(api -X POST -d "{\"action\":\"repair\",\"tables\":[\"wp_options\"],\"confirm_domain\":\"$D\"}" $DB/maintain)
ok "onarım onayla tamam" "$(echo "$R" | J "d.get('error') or d['results'][0]['status']")" ok
has "onarım güvenlik yedeği adımı" "$R" "güvenlik yedeği"
ok "onarımdan önce yedek alındı" "$(ls /var/backups/bektos/$D 2>/dev/null | wc -l)" "$((BK0+1))"
ok "site ayakta" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200

echo "=== yetki matrisi"
R=$(api $DB/privileges)
ok "ana kullanıcı ana DB'de tam yetki" "$(echo "$R" | J "next(u for u in d['users'] if u['user']=='$MAIN')['grants']['main']")" all
ok "ek kullanıcı shop'ta tam yetki" "$(echo "$R" | J "next(u for u in d['users'] if u['user']=='$SHOP')['grants']['shop']")" all
ok "başka siteler matriste yok" "$(echo "$R" | J "all(u['user'].startswith('$MAIN') for u in d['users'])")" True
ok "temiz kurulumda uyarı yok" "$(echo "$R" | J "sum(len(u.get('warnings') or []) for u in d['users'])")" 0
sq "GRANT SELECT ON zzother.* TO '$MAIN'@'localhost'" >/dev/null
R=$(api $DB/privileges)
has "sitenin dışına yetki uyarısı" "$R" "sitenin dışındaki"
has "dışarıdaki şema adı" "$R" "zzother"
sq "REVOKE SELECT ON zzother.* FROM '$MAIN'@'localhost'" >/dev/null
sq "GRANT SELECT ON $MAIN.* TO '$SHOP'@'localhost'" >/dev/null
has "başka veritabanına yetki uyarısı" "$(api $DB/privileges)" "başka bir veritabanına da yetkili"
sq "REVOKE SELECT ON \`$MAIN\`.* FROM '$SHOP'@'localhost'" >/dev/null
ok "uyarılar kalkınca temiz" "$(api $DB/privileges | J "sum(len(u.get('warnings') or []) for u in d['users'])")" 0
ok "viewer olmayan token da okur" "$(code -H "Authorization: Bearer $TR" $DB/privileges)" 200

echo "=== döküm indirme"
rm -f dump.sql.gz dump2.sql.gz
ok "indirme 200" "$(dl dump.sql.gz "$DB/dump/download")" 200
ok "gzip geçerli" "$(gzip -t dump.sql.gz && echo ok)" ok
ok "wp_options tablosu dökümde" "$(zcat dump.sql.gz | grep -c 'CREATE TABLE `wp_options`' | awk '{print ($1>=1)?"ok":"yok"}')" ok
ok "Content-Length dosya boyutuyla aynı" "$(curl $CO -s -b cj -D- -o /dev/null "$DB/dump/download" | tr -d '\r' | awk 'tolower($1)=="content-length:"{print $2}')" "$(stat -c %s dump.sql.gz)"
ok "ek veritabanı dökümü" "$(dl dump2.sql.gz "$DB/dump/download?db=shop")" 200
ok "sunucuda geçici döküm kalmadı" "$(agtmp dump)" 0
ok "token döküm indiremez" "$(code -H "Authorization: Bearer $TOK" "$DB/dump/download")" 403
ok "salt okunur token indiremez" "$(code -H "Authorization: Bearer $TR" "$DB/dump/download")" 403
ok "olmayan ek veritabanı 400" "$(code -b cj "$DB/dump/download?db=yok")" 400
ok "oturumsuz 401" "$(code "$DB/dump/download")" 401

echo "=== döküm yükleme ve içe aktarma"
ok "yanlış uzantı 400" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' --data-binary 'x' $DB/uploads/x.exe)" 400
ok "yol geçişi reddedilir" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' --data-binary 'x' "$DB/uploads/..%2F..%2Fetc%2Fx.sql")" 400
ok "token yükleyemez" "$(code -X PUT -H "Authorization: Bearer $TOK" -H "$H" --data-binary 'x' $DB/uploads/t.sql)" 403
# işaretli döküm: özgün döküm + bir işaret tablosu
{ zcat dump.sql.gz; echo "CREATE TABLE e2e_marker (a int); INSERT INTO e2e_marker VALUES (7);"; } | gzip > marked.sql.gz
R=$(api -X PUT --data-binary @marked.sql.gz $DB/uploads/marked.sql.gz); ok "yükleme" "$(echo "$R" | J "d.get('error') or d['name']")" marked.sql.gz
ok "liste yüklenen dosyayı gösterir" "$(api $DB/uploads | J "[f['name'] for f in d['files']]")" "['marked.sql.gz']"
ok "dosya yalnız sahibine açık" "$(stat -c %a /var/lib/bektos/incoming/sql-$SID-marked.sql.gz)" 600
has "onaysız içe aktarma 400" "$(api -X POST -d '{"file":"marked.sql.gz"}' $DB/import)" "confirm_domain"
ok "onaysız içe aktarma tablo oluşturmadı" "$(sq "SELECT COUNT(*) FROM information_schema.tables WHERE table_name='e2e_marker'")" 0
ok "olmayan dosya 400" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "{\"file\":\"yok.sql\",\"confirm_domain\":\"$D\"}" $DB/import)" 400
BK1=$(ls /var/backups/bektos/$D 2>/dev/null | wc -l)
R=$(api -X POST -d "{\"file\":\"marked.sql.gz\",\"confirm_domain\":\"$D\"}" $DB/import)
ok "içe aktarma" "$(echo "$R" | J "d.get('error') or 'ok'")" ok
has "güvenlik yedeği adımı" "$R" "güvenlik yedeği"
ok "işaret tablosu yüklendi" "$(sq "SELECT a FROM $MAIN.e2e_marker")" 7
ok "içe aktarmadan önce yedek alındı" "$(ls /var/backups/bektos/$D 2>/dev/null | wc -l)" "$((BK1+1))"
ok "yüklenen dosya tüketildi" "$(ls /var/lib/bektos/incoming 2>/dev/null | grep -c "sql-$SID-")" 0
ok "geçici kullanıcı kalmadı" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'bkimp\_%'")" 0
ok "geçici klasör kalmadı" "$(agtmp imp)" 0
ok "site ayakta" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
echo "--- wipe: tablolar silinip döküm yüklenir (işaret tablosu kaybolur)"
api -X PUT --data-binary @dump.sql.gz $DB/uploads/orig.sql.gz >/dev/null
R=$(api -X POST -d "{\"file\":\"orig.sql.gz\",\"wipe\":true,\"confirm_domain\":\"$D\"}" $DB/import)
ok "wipe içe aktarma" "$(echo "$R" | J "d.get('error') or 'ok'")" ok
has "silinen tablo adımı" "$R" "mevcut tablo silindi"
ok "işaret tablosu silindi" "$(sq "SELECT COUNT(*) FROM information_schema.tables WHERE table_name='e2e_marker'")" 0
ok "özgün tablolar geri" "$(sq "SELECT COUNT(*) FROM $MAIN.wp_options" | awk '{print ($1>0)?"ok":"bos"}')" ok
ok "site ayakta (özgün veri)" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
echo "--- kötü niyetli döküm: root değil, yalnız bu veritabanı"
cat > evil1.sql <<'EOF'
CREATE USER 'evil1'@'%' IDENTIFIED BY 'x';
EOF
cat > evil2.sql <<'EOF'
CREATE TABLE zzother.hacked (a int);
EOF
cat > evil3.sql <<'EOF'
INSERT INTO zzother.secret VALUES (666);
EOF
cat > evil4.sql <<'EOF'
GRANT ALL PRIVILEGES ON *.* TO 'w000000000000'@'localhost';
EOF
cat > evil5.sql <<'EOF'
DROP DATABASE zzother;
EOF
cat > evil6.sql <<'EOF'
SELECT LOAD_FILE('/etc/passwd') INTO OUTFILE '/tmp/e2e-evil-out.txt';
EOF
for n in 1 2 3 4 5 6; do
  api -X PUT --data-binary @evil$n.sql $DB/uploads/evil$n.sql >/dev/null
  R=$(api -X POST -d "{\"file\":\"evil$n.sql\",\"confirm_domain\":\"$D\"}" $DB/import)
  has "kötü döküm $n reddedildi" "$R" "yüklenemedi"
  has "kötü döküm $n: dönüş yedeği bildirildi" "$R" "güvenlik yedeği"
done
ok "evil kullanıcı oluşmadı" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User IN ('evil1','w000000000000')")" 0
ok "başka veritabanına tablo yazılamadı" "$(sq "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='zzother' AND table_name='hacked'")" 0
ok "başka veritabanı verisi değişmedi" "$(sq "SELECT GROUP_CONCAT(a) FROM zzother.secret")" 42
ok "başka veritabanı silinmedi" "$(sq "SHOW DATABASES LIKE 'zzother'")" zzother
ok "dosyaya yazma yok" "$(ls /tmp/e2e-evil-out.txt 2>/dev/null | wc -l)" 0
ok "kötü dökümden sonra geçici kullanıcı yok" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'bkimp\_%'")" 0
ok "hatalı içe aktarmada geçici klasör yok" "$(agtmp imp)" 0
ok "site ayakta (kötü dökümler sonrası)" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
echo "--- büyük dosya akışı (ek veritabanına ~100 MB ham SQL)"
python3 - <<'EOF' | gzip -1 > big.sql.gz
import os
print("CREATE TABLE big (id int auto_increment primary key, v mediumtext) ENGINE=InnoDB;")
for i in range(2500):
    print("INSERT INTO big (v) VALUES " + ",".join("('%s')" % os.urandom(2000).hex() for _ in range(10)) + ";")
EOF
echo "büyük dosya: $(stat -c %s big.sql.gz) bayt (gz)"
PP=$(pgrep -x paneld | head -1)
HWM0=$(awk '/VmHWM/{print $2}' /proc/$PP/status)
T0=$(date +%s)
R=$(api -X PUT --data-binary @big.sql.gz $DB/uploads/big.sql.gz); ok "büyük yükleme" "$(echo "$R" | J "d.get('error') or d['size']>1000000")" True
HWM1=$(awk '/VmHWM/{print $2}' /proc/$PP/status)
echo "paneld en yüksek bellek: ${HWM0} kB -> ${HWM1} kB, yükleme $(( $(date +%s)-T0 )) sn"
ok "yükleme belleğe alınmadı (artış < 60 MB)" "$([ $((HWM1-HWM0)) -lt 61440 ] && echo ok || echo "$((HWM1-HWM0)) kB")" ok
R=$(api -X POST -d "{\"db\":\"shop\",\"file\":\"big.sql.gz\",\"confirm_domain\":\"$D\"}" $DB/import)
ok "büyük içe aktarma (shop)" "$(echo "$R" | J "d.get('error') or 'ok'")" ok
ok "büyük tablo satırları" "$(sq "SELECT COUNT(*) FROM $SHOP.big")" 25000
ok "ana veritabanına dokunulmadı" "$(sq "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='$MAIN' AND table_name='big'")" 0
api -X POST -d '{"action":"analyze","db":"shop"}' $DB/maintain >/dev/null
R=$(api "$DB/tables?db=shop"); ok "tablo listesi büyük tabloyu boyutla gösterir" "$(echo "$R" | J "next(t for t in d['tables'] if t['name']=='big')['data_kb']>50000")" True
ok "büyük dökümü indir (shop)" "$(dl big2.sql.gz "$DB/dump/download?db=shop")" 200
ok "indirilen büyük döküm satır içerir" "$(zcat big2.sql.gz | grep -c 'INSERT INTO `big`' | awk '{print ($1>0)?"ok":"yok"}')" ok
R=$(api -X POST -d '{"action":"optimize","db":"shop"}' $DB/maintain); ok "büyük tabloyu optimize et" "$(echo "$R" | J "d.get('error') or d['results'][0]['status']")" ok
rm -f big.sql.gz big2.sql.gz

echo "=== uzaktan erişim (sunucu anahtarı + izin listesi)"
R=$(api $B/api/v1/system/db-remote); ok "varsayılan kapalı" "$(echo "$R" | J "(d['listening'], d['accounts'])")" "(False, 0)"
ok "3306 yalnız yerel" "$(ss -H -ltn sport = :3306 | awk '{print $4}')" "127.0.0.1:3306"
ok "site görünümü kapalı" "$(api $DB/remote | J "(d['listening'], len(d['entries']))")" "(False, 0)"
has "kapalıyken adres eklenemez" "$(api -X POST -d "{\"address\":\"$ADDR\"}" $DB/remote)" "kapalı"
ok "kapalıyken hesap açılmadı" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'w%' AND Host NOT IN ('localhost','127.0.0.1','::1')")" 0
has "sunucu anahtarı onaysız 400" "$(api -X PUT -d '{"enabled":true}' $B/api/v1/system/db-remote)" "mariadb"
ok "token sunucu anahtarını okuyamaz" "$(code -H "Authorization: Bearer $TOK" $B/api/v1/system/db-remote)" 403
ok "token sunucu anahtarını açamaz" "$(code -X PUT -H "Authorization: Bearer $TOK" -H "$H" -d '{"enabled":true,"confirm":"mariadb"}' $B/api/v1/system/db-remote)" 403
ok "anahtar hâlâ kapalı" "$(ss -H -ltn sport = :3306 | awk '{print $4}')" "127.0.0.1:3306"
R=$(api -X PUT -d '{"enabled":true,"confirm":"mariadb"}' $B/api/v1/system/db-remote)
ok "sunucu anahtarı açıldı" "$(echo "$R" | J "d.get('error') or (d['listening'], d['managed'])")" "(True, True)"
ok "3306 ağdan dinleniyor" "$(ss -H -ltn sport = :3306 | awk '{print $4}')" "0.0.0.0:3306"
ok "yapılandırma dosyası" "$(cat /etc/mysql/mariadb.conf.d/99-bektos-remote.cnf /etc/my.cnf.d/99-bektos-remote.cnf 2>/dev/null | grep -c 'bind-address = 0.0.0.0')" 1
ok "MariaDB yeniden başladı, site ayakta" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200
has "zaten açıkken tekrar açılmaz" "$(api -X PUT -d '{"enabled":true,"confirm":"mariadb"}' $B/api/v1/system/db-remote)" "zaten"
for bad in '%' '0.0.0.0' '0.0.0.0/0' '10.0.0.0/8' '172.17.0.0/16' 'localhost' 'example.com' '127.0.0.1' '::1' '224.0.0.1' '1.2.3.4;DROP' "1.2.3.%" ''; do
  ok "geçersiz adres reddedilir '$bad'" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "$(python3 -c "import json,sys;print(json.dumps({'address':sys.argv[1]}))" "$bad")" $DB/remote)" 400
done
ok "geçersiz adreslerle hesap açılmadı" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'w%' AND Host NOT IN ('localhost','127.0.0.1','::1')")" 0
R=$(api -X POST -d "{\"address\":\"$ADDR\"}" $DB/remote)
PW=$(echo "$R" | J "d.get('password','')"); RU=$(echo "$R" | J "d.get('user','')")
ok "uzak hesap oluşturuldu" "$(echo "$R" | J "(d.get('error') or d['user'], len(d['password'])>=20)")" "('$MAIN', True)"
ok "izin verilen adresten bağlanır" "$(mysql -h $ADDR -u $RU -p"$PW" $MAIN -N -e 'SELECT 1' 2>&1)" 1
ok "kendi veritabanında tablo görür" "$(mysql -h $ADDR -u $RU -p"$PW" $MAIN -N -e 'SELECT COUNT(*) FROM wp_options' 2>&1 | awk '{print ($1>0)?"ok":$0}')" ok
has "başka veritabanına erişemez" "$(mysql -h $ADDR -u $RU -p"$PW" zzother -N -e 'SELECT 1' 2>&1)" "denied"
has "yanlış parola reddedilir" "$(mysql -h $ADDR -u $RU -pyanlis $MAIN -N -e 'SELECT 1' 2>&1)" "denied"
has "ikinci aynı adres reddedilir" "$(api -X POST -d "{\"address\":\"$ADDR\"}" $DB/remote)" "zaten"
ok "listede görünür, parola yok" "$(api $DB/remote | J "(len(d['entries']), d['entries'][0]['address']=='$ADDR', 'password' in json.dumps(d))")" "(1, True, False)"
ok "yetki matrisi uzak hesabı uyarır" "$(api $DB/privileges | J "any(u['remote'] and 'uzak adresten bağlanabilir' in u['warnings'] for u in d['users'])")" True
ok "token uzak hesap açamaz" "$(code -X POST -H "Authorization: Bearer $TOK" -H "$H" -d "{\"address\":\"$ADDR\"}" $DB/remote)" 403
OLDLIM=$(sq "SELECT max_user_connections FROM mysql.user WHERE User='$MAIN' AND Host='localhost'"); [ "$OLDLIM" -gt 0 ] || OLDLIM=20  # ayarsızsa uzak hesap 20 alır
ok "uzak hesap ana kullanıcıyla aynı bağlantı sınırında" "$(sq "SELECT max_user_connections FROM mysql.user WHERE User='$RU' AND Host='$ADDR'")" "$OLDLIM"
api -X PUT -d '{"db_connections":7}' $S/limits >/dev/null
ok "bağlantı sınırı değişince uzak hesaba da uygulanır" "$(sq "SELECT max_user_connections FROM mysql.user WHERE User='$RU' AND Host='$ADDR'")" 7
api -X PUT -d "{\"db_connections\":$OLDLIM}" $S/limits >/dev/null
echo "--- başka adrese izin verilen hesap bu adresten bağlanamaz"
R=$(api -X POST -d '{"db":"shop","address":"172.17.250.77"}' $DB/remote); SPW=$(echo "$R" | J "d.get('password','')")
ok "shop için başka adres hesabı" "$(echo "$R" | J "d.get('error') or d['user']")" "$SHOP"
has "izinli olmayan adresten reddedilir" "$(mysql -h $ADDR -u $SHOP -p"$SPW" $SHOP -N -e 'SELECT 1' 2>&1)" "not allowed\|denied"
has "ek hesap izin adresi CIDR gösterir" "$(api -X POST -d '{"db":"shop","address":"192.0.2.0/24"}' $DB/remote)" "192.0.2.0/24"
ok "mysql.user host biçimi" "$(sq "SELECT Host FROM mysql.user WHERE User='$SHOP' AND Host LIKE '192.0.2%'")" "192.0.2.0/255.255.255.0"
ok "CIDR girdisi listede CIDR olarak" "$(api $DB/remote | J "sorted(e['address'] for e in d['entries'] if e['db']=='shop')")" "['172.17.250.77', '192.0.2.0/24']"
ok "kaldır onaysız 400" "$(code -X DELETE -b cj -H 'X-Requested-With: x' "$DB/remote?db=shop&address=192.0.2.0/24")" 400
ok "kaldır yanlış onay 400" "$(code -X DELETE -b cj -H 'X-Requested-With: x' "$DB/remote?db=shop&address=192.0.2.0/24&confirm=baska")" 400
ok "CIDR girdisi kaldırıldı" "$(api -X DELETE "$DB/remote?db=shop&address=192.0.2.0%2F24&confirm=192.0.2.0%2F24" | J "d.get('error') or 'ok'")" ok
ok "hesap silindi" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User='$SHOP' AND Host LIKE '192.0.2%'")" 0
ok "olmayan girdi silinemez" "$(code -X DELETE -b cj -H 'X-Requested-With: x' "$DB/remote?db=shop&address=192.0.2.0%2F24&confirm=192.0.2.0%2F24")" 400
echo "--- açık bağlantı kaldırılınca kesilir"
( mysql -h $ADDR -u $RU -p"$PW" $MAIN -N -e 'SELECT SLEEP(40)' >/tmp/sleep.out 2>&1 ) &
sleep 3
ok "açık bağlantı var" "$(sq "SELECT COUNT(*) FROM information_schema.processlist WHERE user='$RU'")" 1
ok "uzak erişim kaldırıldı" "$(api -X DELETE "$DB/remote?address=$ADDR&confirm=$ADDR" | J "d.get('error') or 'ok'")" ok
sleep 2
ok "açık bağlantı kesildi" "$(sq "SELECT COUNT(*) FROM information_schema.processlist WHERE user='$RU'")" 0
has "eski parola artık çalışmaz" "$(mysql -h $ADDR -u $RU -p"$PW" $MAIN -N -e 'SELECT 1' 2>&1)" "not allowed"
wait
has "kesilen bağlantı istemciye bildirildi" "$(cat /tmp/sleep.out)" "ERROR 2013\|ERROR 1927\|Lost connection\|Connection was killed"
ok "yerel bağlantı etkilenmedi (ana kullanıcı localhost)" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User='$MAIN' AND Host='localhost'")" 1
echo "--- ek veritabanı silinince uzak hesapları da gider; sunucu kapatma"
api -X POST -d '{"db":"shop","address":"198.51.100.9"}' $DB/remote >/dev/null
has "hesap varken kapatma reddedilir" "$(api -X PUT -d '{"enabled":false,"confirm":"mariadb"}' $B/api/v1/system/db-remote)" "uzak erişim hesabı var"
ok "reddedilince hesap duruyor" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'w%' AND Host NOT IN ('localhost','127.0.0.1','::1')")" 2
ok "ek veritabanı siliniyor" "$(api -X DELETE "$DB/extra/shop?confirm=shop" | J "d.get('error') or 'ok'")" ok
ok "ek veritabanının uzak hesapları silindi" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User='$SHOP'")" 0
ok "shop veritabanı yok" "$(sq "SHOW DATABASES LIKE '$SHOP'")" ""
api -X POST -d "{\"address\":\"$ADDR\"}" $DB/remote >/dev/null
R=$(api -X PUT -d '{"enabled":false,"drop_entries":true,"confirm":"mariadb"}' $B/api/v1/system/db-remote)
ok "hesaplarla birlikte kapatıldı" "$(echo "$R" | J "d.get('error') or (d['listening'], d['accounts'])")" "(False, 0)"
ok "3306 yeniden yalnız yerel" "$(ss -H -ltn sport = :3306 | awk '{print $4}')" "127.0.0.1:3306"
ok "yapılandırma dosyası silindi" "$(ls /etc/mysql/mariadb.conf.d/99-bektos-remote.cnf /etc/my.cnf.d/99-bektos-remote.cnf 2>/dev/null | wc -l)" 0
ok "uzak hesap kalmadı" "$(sq "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'w%' AND Host NOT IN ('localhost','127.0.0.1','::1')")" 0
ok "site ayakta" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 https://$D/)" 200

echo "=== askı: yazma kapalı, okuma açık"
api -X POST -d '{"reason":"deneme"}' $S/suspend >/dev/null
ok "askıda tablolar okunur" "$(code -b cj "$DB/tables")" 200
ok "askıda bakım reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"action":"optimize"}' $DB/maintain)" 400
ok "askıda yükleme reddedilir" "$(code -X PUT -b cj -H "$H" -H 'X-Requested-With: x' --data-binary 'SELECT 1;' $DB/uploads/s.sql)" 400
ok "askıda uzak adres reddedilir" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d '{"address":"203.0.113.9"}' $DB/remote)" 400
api -X POST -d '{}' $S/resume >/dev/null
ok "geri açılınca bakım çalışır" "$(api -X POST -d '{"action":"check","tables":["wp_options"]}' $DB/maintain | J "d.get('error') or 'ok'")" ok

echo "=== denetim kaydı ve gizli bilgi"
A=$(api "$B/api/v1/audit?q=$D&per_page=200")
for act in db.maintain db.upload db.import db.dump.download db.remote.add db.remote.delete; do has "denetim: $act" "$A" "\"$act\""; done
has "denetim: sunucu anahtarı" "$(api "$B/api/v1/audit?q=db-remote&per_page=50")" "server.db-remote.enable"
hasnt "denetimde parola yok" "$A" "$PW"
hasnt "denetimde parola yok (shop)" "$A" "$SPW"
J2=$(journalctl -u bektos -u bektos-agent --since "-30min" --no-pager 2>/dev/null)
hasnt "günlükte parola yok" "$J2" "$PW"

echo "=== sonuç: $PASS geçti, $FAIL başarısız"
[ $FAIL -eq 0 ]
