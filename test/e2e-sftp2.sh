#!/usr/bin/env bash
# sftp2: site başına çoklu SFTP hesabı (klasöre kilitli, parola/anahtar, salt okunur, kota) + dosya yöneticisi
# (zip/unzip, chmod, çöp kutusu) + Node/Next sitesi dosya yöneticisi. Konteynerde (test/deploy-container.sh sonrası) çalışır.
# Gerekenler: wp.localhost (WordPress), internet (apt: openssh-server sshpass zip unzip; Node sitesi için git/npm).
set -u
cd /tmp
export DEBIAN_FRONTEND=noninteractive
FAIL=0
aud() { api "$B/api/v1/audit?action=$1&per_page=1" | J "'ok' if (d['total'] if isinstance(d,dict) else len(d))>0 else 'yok'"; }
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
has() { if printf '%s' "$2" | grep -q -- "$3"; then echo "PASS $1"; else echo "FAIL $1: '$3' yok: $(printf '%s' "$2" | head -c 200)"; FAIL=$((FAIL+1)); fi; }
hasnt() { if printf '%s' "$2" | grep -q -- "$3"; then echo "FAIL $1: '$3' olmamalıydı: $(printf '%s' "$2" | head -c 200)"; FAIL=$((FAIL+1)); else echo "PASS $1"; fi; }
wait_for() { for i in $(seq 1 "$2"); do if eval "$1"; then return 0; fi; sleep 1; done; return 1; }

echo "=== 0) araçlar"
if command -v dnf >/dev/null 2>&1; then SSHU=sshd; else SSHU=ssh; fi   # RHEL ailesinde birim adı "sshd", paketler dnf (sshpass EPEL'de)
if ! command -v sshd >/dev/null || ! command -v sshpass >/dev/null || ! command -v zip >/dev/null || ! command -v unzip >/dev/null; then
  if command -v dnf >/dev/null 2>&1; then dnf -y -q install openssh-server openssh-clients sshpass zip unzip >/dev/null 2>&1
  else apt-get update -qq >/dev/null 2>&1; apt-get install -y -qq openssh-server openssh-client sshpass zip unzip >/dev/null 2>&1; fi
fi
mkdir -p /run/sshd; systemctl start $SSHU 2>&1 | head -2; sleep 1; ok "sshd çalışıyor" "$(systemctl is-active $SSHU)" active
for c in zip unzip sshpass; do ok "$c kurulu" "$(command -v $c >/dev/null && echo yes)" yes; done

if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
rm -f cj
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
code() { api -o /dev/null -w '%{http_code}' "$@"; }
ID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
S=$B/api/v1/sites/$ID; F=$S/files; A=$S/sftp/accounts
P=/srv/sites/wp.localhost; SU=$(stat -c %U $P/public); SUID=$(id -u $SU)
SO="-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"
sf() { sshpass -p "$1" sftp $SO "$2@127.0.0.1" 2>&1; }   # sf PAROLA KULLANICI <<komutlar (-b parola sormayı kapatır, o yüzden stdin)
cleanup() {
  for n in $(api $A 2>/dev/null | python3 -c "import sys,json;print(' '.join(a['name'] for a in json.load(sys.stdin).get('accounts',[])))" 2>/dev/null); do api -X DELETE "$A/$n?confirm=$n" >/dev/null 2>&1; done
  rm -rf $P/public/e2e-sftp2 $P/public/disarida /tmp/k2 /tmp/k2.pub /tmp/e2e-zip
  if [ -f /etc/systemd/system/bektos.service.d/watch.conf ]; then
    rm -rf /etc/systemd/system/bektos.service.d/watch.conf; rmdir /etc/systemd/system/bektos.service.d 2>/dev/null
    systemctl daemon-reload; systemctl restart bektos   # kısaltılmış yoklama aralığını geri al
  fi
}
trap cleanup EXIT
cleanup
mkdir -p $P/public/e2e-sftp2/alt $P/public/disarida
chown -R $SU:$SU $P/public/e2e-sftp2 $P/public/disarida
runuser -u $SU -- bash -c "echo gizli-disarida > $P/public/disarida/d.txt; echo icerik > $P/public/e2e-sftp2/a.txt; echo ic > $P/public/e2e-sftp2/alt/b.txt"

echo "=== 1) liste / doğrulama / yetki"
ok "liste boş" "$(api $A | J "(d['ssh_installed'],len(d['accounts']))")" "(True, 0)"
has "geçersiz ad (büyük harf)" "$(api -X POST -d '{"name":"Ab","dir":"public"}' $A)" "hesap adı"
has "geçersiz klasör (..)" "$(api -X POST -d '{"name":"tasarim","dir":"../etc"}' $A)" "klasör"
has "geçersiz klasör (gizli)" "$(api -X POST -d '{"name":"tasarim","dir":".trash"}' $A)" "klasör"
has "geçersiz klasör (mutlak)" "$(api -X POST -d '{"name":"tasarim","dir":"/etc"}' $A)" "klasör"
has "geçersiz anahtar" "$(api -X POST -d '{"name":"tasarim","dir":"public","auth":"key","key":"command=\"id\" ssh-ed25519 AAAA"}' $A)" "error"
has "geçersiz kota" "$(api -X POST -d '{"name":"tasarim","dir":"public","quota_mb":-5}' $A)" "kota"
ok "yazma yalnız oturumla (token yazamaz)" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer yok' -H "$H" -X POST -d '{}' $A)" 401

echo "=== 2) hesap ekle (parola, public/e2e-sftp2 klasörüne kilitli)"
R=$(api -X POST -d '{"name":"tasarim","dir":"public/e2e-sftp2","auth":"password"}' $A)
echo "$R" | J "d.get('error') or (d['account']['user'],d['account']['dir'],d['account']['has_password'],d['account']['mounted'],len(d['password']))"
U=$(echo "$R" | J "d['account']['user']"); PW=$(echo "$R" | J "d['password']")
ok "oturum adı <site>_tasarim" "$(echo $U | grep -c '_tasarim$')" 1
ok "listede parola düz metin yok" "$(api $A | grep -c "$PW")" 0
ok "sshd yapılandırması geçerli" "$(sshd -t 2>&1 | wc -l)" 0
has "Match bloğu chroot + internal-sftp" "$(cat /etc/ssh/sshd_config.d/bektos-sftp-accounts.conf)" "ChrootDirectory"
echo "--- giriş: yalnız kendi klasörünü görür"
O=$(sf "$PW" $U <<S
pwd
ls
ls alt
S
)
echo "$O" | head -8
has "başlangıç dizini /files" "$O" "/files"
has "a.txt görünür" "$O" "a.txt"
has "alt klasör görünür" "$O" "b.txt"
O=$(sf "$PW" $U <<S
ls ..
cd ../..
ls
S
)
hasnt "disarida görünmez" "$O" "disarida"
hasnt "wp-config görünmez" "$O" "wp-config"
O=$(sf "$PW" $U <<S
get /etc/passwd /tmp/pw-stolen
get ../../disarida/d.txt /tmp/d-stolen
S
)
ok "chroot dışına okuma yok" "$(ls /tmp/pw-stolen /tmp/d-stolen 2>/dev/null | wc -l)" 0
echo "--- yükleme: sahip site kullanıcısı, kök yazamaz kullanıcıya dönüşmez"
echo merhaba > /tmp/up2.txt
sf "$PW" $U <<S >/dev/null
put /tmp/up2.txt up2.txt
mkdir yenidizin
S
ok "dosya klasöre düştü" "$(cat $P/public/e2e-sftp2/up2.txt 2>&1)" merhaba
ok "dosya sahibi site kullanıcısı" "$(stat -c %U $P/public/e2e-sftp2/up2.txt)" "$SU"
ok "klasör sahibi site kullanıcısı" "$(stat -c %U $P/public/e2e-sftp2/yenidizin)" "$SU"
echo "--- kabuk ve tünel reddedilmeli"
ok "kabuk yok" "$(sshpass -p "$PW" ssh $SO $U@127.0.0.1 id 2>&1 | grep -ciE 'uid=')" 0
sshpass -p "$PW" ssh $SO -f -N -L 9998:127.0.0.1:8443 $U@127.0.0.1 >/dev/null 2>&1; sleep 1
ok "tünel veri iletmez" "$(curl -sk -m 5 -o /dev/null -w '%{http_code}' https://127.0.0.1:9998/)" 000
pkill -f 'L 9998:127.0.0.1' 2>/dev/null
ok "yanlış parola" "$(sf yanlis $U <<<'ls' | grep -ci denied)" 1
echo "--- aynı uid: site kullanıcısıyla aynı kimlik"
ok "uid site kullanıcısıyla aynı" "$(id -u $U)" "$SUID"

echo "=== 3) ana SFTP girişi bozulmadı (aynı anda)"
R=$(api -X POST -d '{}' $S/sftp); MU=$(echo "$R" | J "d.get('user','')"); MPW=$(echo "$R" | J "d.get('password','')")
O=$(sf "$MPW" $MU <<<$'pwd\nls')
has "ana hesap site klasörünü görür" "$O" "public"
api -X DELETE $S/sftp >/dev/null

echo "=== 4) salt okunur hesap"
R=$(api -X POST -d '{"name":"okur","dir":"public/e2e-sftp2","read_only":true}' $A)
UR=$(echo "$R" | J "d['account']['user']"); PR=$(echo "$R" | J "d['password']")
ok "read_only işaretli" "$(echo "$R" | J "d['account']['read_only']")" True
echo veri > /tmp/ro.txt
O=$(sf "$PR" $UR <<S
get a.txt /tmp/ro-get.txt
put /tmp/ro.txt ro.txt
rm a.txt
mkdir rodir
S
)
echo "$O" | tail -5
ok "okuma çalışır" "$(cat /tmp/ro-get.txt 2>&1)" icerik
ok "yazma reddedilir" "$(ls $P/public/e2e-sftp2/ro.txt 2>/dev/null | wc -l)" 0
ok "silme reddedilir" "$(ls $P/public/e2e-sftp2/a.txt | wc -l)" 1
ok "klasör açma reddedilir" "$(ls -d $P/public/e2e-sftp2/rodir 2>/dev/null | wc -l)" 0

echo "=== 5) anahtar ile giriş (yalnız anahtar hesabı: parola kapalı)"
rm -f /tmp/k2 /tmp/k2.pub; ssh-keygen -q -t ed25519 -N '' -f /tmp/k2
R=$(api -X POST -d "{\"name\":\"anahtar\",\"dir\":\"public/e2e-sftp2/alt\",\"auth\":\"key\",\"key\":\"$(cat /tmp/k2.pub)\"}" $A)
UK=$(echo "$R" | J "d['account']['user']")
ok "parola üretilmedi" "$(echo "$R" | J "'password' in d")" False
ok "anahtar var, parola yok" "$(echo "$R" | J "(d['account']['has_key'],d['account']['has_password'])")" "(True, False)"
O=$(echo ls | sftp $SO -i /tmp/k2 -o PasswordAuthentication=no -b - $UK@127.0.0.1 2>&1)
has "anahtarla giriş: b.txt görünür" "$O" "b.txt"
hasnt "yalnız alt klasör (a.txt yok)" "$O" "a.txt"
ok "anahtar dosyası root'un" "$(stat -c %U /etc/ssh/bektos-keys/$UK)" root
ok "parolayla giriş kapalı" "$(sshpass -p x sftp $SO -o PubkeyAuthentication=no $UK@127.0.0.1 <<<ls 2>&1 | grep -ci 'denied')" 1
has "tek giriş yöntemi olan anahtar silinemez" "$(api -X DELETE $A/anahtar/key)" "tek giriş yöntemi"
ok "anahtar duruyor: giriş sürüyor" "$(echo ls | sftp $SO -i /tmp/k2 -o PasswordAuthentication=no -b - $UK@127.0.0.1 2>&1 | grep -c b.txt)" 1
NPK=$(api -X POST -d '{}' $A/anahtar/password | J "d['password']")
ok "parola eklenince anahtar silinebilir" "$(api -X DELETE $A/anahtar/key | J "d.get('error') or d['account']['has_key']")" False
ok "anahtar silince anahtarla giriş yok" "$(echo ls | sftp $SO -i /tmp/k2 -o PasswordAuthentication=no -b - $UK@127.0.0.1 2>&1 | grep -c b.txt)" 0
ok "parolayla giriş açık" "$(sf "$NPK" $UK <<<ls | grep -c b.txt)" 1
api -X POST -d "{\"key\":\"$(cat /tmp/k2.pub)\"}" $A/anahtar/key | J "d.get('error') or 'anahtar geri'"
ok "anahtar geri ekleme" "$(echo ls | sftp $SO -i /tmp/k2 -o PasswordAuthentication=no -b - $UK@127.0.0.1 2>&1 | grep -c b.txt)" 1

echo "=== 6) güncelle (klasör değiştir) + parola yenile"
api -X PUT -d '{"dir":"public/e2e-sftp2/alt"}' $A/tasarim | J "d.get('error') or d['account']['dir']"
O=$(sf "$PW" $U <<<'ls'); has "yeni klasör: b.txt" "$O" "b.txt"; hasnt "eski klasör içeriği görünmez" "$O" "a.txt"
api -X PUT -d '{"dir":"public/e2e-sftp2"}' $A/tasarim >/dev/null
NP=$(api -X POST -d '{}' $A/tasarim/password | J "d['password']")
ok "eski parola geçersiz" "$(sf "$PW" $U <<<'ls' | grep -ci denied)" 1
ok "yeni parola geçerli" "$(sf "$NP" $U <<<'ls' | grep -c a.txt)" 1
PW=$NP
ok "boş güncelleme reddedilir" "$(code -X PUT -d '{}' $A/tasarim)" 400

echo "=== 7) kota: sınırı aşınca yazma kapanır, silme serbest, altına inince açılır"
mkdir -p /etc/systemd/system/bektos.service.d; printf '[Service]\nEnvironment=BEKTOS_WATCH_EVERY=3s\n' > /etc/systemd/system/bektos.service.d/watch.conf
systemctl daemon-reload; systemctl restart bektos; wait_for "curl -s -o /dev/null localhost:8443/" 20
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
R=$(api -X POST -d '{"name":"kotali","dir":"public/e2e-sftp2/alt","quota_mb":1}' $A)
UQ=$(echo "$R" | J "d['account']['user']"); PQ=$(echo "$R" | J "d['password']")
head -c 2200000 /dev/zero > $P/public/e2e-sftp2/alt/dolgu.bin; chown $SU:$SU $P/public/e2e-sftp2/alt/dolgu.bin
wait_for "[ \"\$(api $A | J \"next(a['over_quota'] for a in d['accounts'] if a['name']=='kotali')\")\" = True ]" 40
ok "over_quota işaretlendi" "$(api $A | J "next(a['over_quota'] for a in d['accounts'] if a['name']=='kotali')")" True
grep -q 'sftpx\|-P' /etc/ssh/sshd_config.d/bektos-sftp-accounts.conf && has "kısıtlı mod (denylist)" "$(grep -A3 "User $UQ" /etc/ssh/sshd_config.d/bektos-sftp-accounts.conf | grep ForceCommand)" "\-P"
echo ek > /tmp/ek.txt
O=$(sf "$PQ" $UQ <<S
put /tmp/ek.txt ek.txt
rm dolgu.bin
S
)
ok "kota aşılınca veri yazılamaz (en çok boş dosya oluşur)" "$(stat -c %s $P/public/e2e-sftp2/alt/ek.txt 2>/dev/null || echo 0)" 0
rm -f $P/public/e2e-sftp2/alt/ek.txt
ok "kota aşılınca silme serbest" "$(ls $P/public/e2e-sftp2/alt/dolgu.bin 2>/dev/null | wc -l)" 0
wait_for "[ \"\$(api $A | J \"next(a['over_quota'] for a in d['accounts'] if a['name']=='kotali')\")\" = False ]" 40
ok "yer açılınca over_quota kalkar" "$(api $A | J "next(a['over_quota'] for a in d['accounts'] if a['name']=='kotali')")" False
sf "$PQ" $UQ <<S >/dev/null
put /tmp/ek.txt ek.txt
S
ok "yazma yeniden açık" "$(ls $P/public/e2e-sftp2/alt/ek.txt 2>/dev/null | wc -l)" 1
ok "denetim: kota aşıldı kaydı" "$(aud sftp.quota.exceeded)" ok
ok "bildirim olayı sftp_quota" "$(api "$B/api/v1/notifications" | J "'ok' if any(n.get('kind')=='sftp_quota' for n in d.get('items',d if isinstance(d,list) else [])) else 'yok'")" ok

echo "=== 8) hesap silme: onay ister, giriş ve bağlama temizlenir"
ok "onaysız silme reddedilir" "$(code -X DELETE $A/tasarim)" 400
ok "yanlış onay reddedilir" "$(code -X DELETE "$A/tasarim?confirm=baska")" 400
ok "silme" "$(api -X DELETE "$A/tasarim?confirm=tasarim" | J "d.get('error') or len(d['accounts'])")" 3
ok "oturum açılamaz" "$(sf "$PW" $U <<<'ls' | grep -ci denied)" 1
ok "kullanıcı kalktı" "$(id $U >/dev/null 2>&1 && echo var || echo yok)" yok
ok "kapı bağlama kalktı" "$(mount | grep -c "bektosjail/$U")" 0
ok "site dosyaları yerinde" "$(cat $P/public/e2e-sftp2/up2.txt)" merhaba
ok "site kullanıcısı silinmedi" "$(id $SU >/dev/null 2>&1 && echo var)" var
ok "denetim: sftp.account.delete" "$(aud sftp.account.delete)" ok
ok "denetimde parola yok" "$(api "$B/api/v1/audit?per_page=200" | grep -c "$NP")" 0
for n in okur kotali anahtar; do api -X DELETE "$A/$n?confirm=$n" >/dev/null; done
ok "hepsi silindi" "$(api $A | J "len(d['accounts'])")" 0
ok "yapılandırma dosyası kalktı" "$(ls /etc/ssh/sshd_config.d/bektos-sftp-accounts.conf 2>/dev/null | wc -l)" 0
ok "sshd geçerli" "$(sshd -t 2>&1 | wc -l)" 0

echo "=== 9) dosya yöneticisi: zip / unzip"
mkdir -p $P/public/e2e-sftp2/z/sub; chown -R $SU:$SU $P/public/e2e-sftp2; runuser -u $SU -- bash -c "cd $P/public/e2e-sftp2/z; echo bir > bir.txt; echo iki > sub/iki.txt; ln -s /etc/passwd sym; echo anahtar=1 > .gizli"
ok "zip oluştur" "$(api -X POST -d '{"paths":["/e2e-sftp2/z"],"to":"/e2e-sftp2/z.zip"}' $F/zip | J "d.get('error') or d['status']")" ok
ok "zip dosyası var" "$(unzip -l $P/public/e2e-sftp2/z.zip | grep -c 'iki.txt')" 1
ok "zip sahibi site kullanıcısı" "$(stat -c %U $P/public/e2e-sftp2/z.zip)" "$SU"
ok "symlink arşive girmez ya da link olarak kalır (içerik sızmaz)" "$(unzip -p $P/public/e2e-sftp2/z.zip 'e2e-sftp2/z/sym' 2>/dev/null | grep -c root:)" 0
has "var olan zip üzerine yazılmaz" "$(api -X POST -d '{"paths":["/e2e-sftp2/z"],"to":"/e2e-sftp2/z.zip"}' $F/zip)" "error"
has "wp-config zip'e alınmaz" "$(api -X POST -d '{"paths":["/wp-config.php"],"to":"/e2e-sftp2/cfg.zip"}' $F/zip)" "error"
ok "kök zip'lenir ama wp-config.php içermez" "$(api -X POST -d '{"paths":["/"],"to":"/kok.zip"}' $F/zip >/dev/null; unzip -l $P/public/kok.zip | grep -c wp-config.php; rm -f $P/public/kok.zip)" 0
ok "zip adı .zip olmalı" "$(code -X POST -d '{"paths":["/e2e-sftp2/z"],"to":"/e2e-sftp2/z.tar"}' $F/zip)" 400
ok "dışarıdan yol zip'lenemez" "$(api -X POST -d '{"paths":["/../../etc"],"to":"/e2e-sftp2/etc.zip"}' $F/zip | J "'hata' if 'error' in d else d['status']")" hata
has "symlink içeren arşiv açılmaz (güvenlik)" "$(api -X POST -d '{"path":"/e2e-sftp2/z.zip","to":"/e2e-sftp2/cikar-sym"}' $F/unzip)" "sembolik"
ok "reddedilen arşivden hiçbir şey çıkmadı" "$(ls $P/public/e2e-sftp2/cikar-sym 2>/dev/null | wc -l)" 0
rm -f $P/public/e2e-sftp2/z/sym $P/public/e2e-sftp2/z.zip
ok "temiz klasörü yeniden zip'le" "$(api -X POST -d '{"paths":["/e2e-sftp2/z"],"to":"/e2e-sftp2/z.zip"}' $F/zip | J "d.get('error') or d['status']")" ok
ok "unzip yeni klasöre" "$(api -X POST -d '{"path":"/e2e-sftp2/z.zip","to":"/e2e-sftp2/cikar"}' $F/unzip | J "d.get('error') or d['status']")" ok
ok "çıkan dosya" "$(cat $P/public/e2e-sftp2/cikar/e2e-sftp2/z/bir.txt 2>&1)" bir
ok "çıkan dosyanın sahibi site kullanıcısı" "$(stat -c %U $P/public/e2e-sftp2/cikar/e2e-sftp2/z/bir.txt)" "$SU"
echo degisti > $P/public/e2e-sftp2/cikar/e2e-sftp2/z/bir.txt
has "unzip var olanı ezmez (varsayılan)" "$(api -X POST -d '{"path":"/e2e-sftp2/z.zip","to":"/e2e-sftp2/cikar"}' $F/unzip)" "error\|status"
ok "var olan dosya korunur" "$(cat $P/public/e2e-sftp2/cikar/e2e-sftp2/z/bir.txt)" degisti
has "üzerine yazma alan adı onayı ister" "$(api -X POST -d '{"path":"/e2e-sftp2/z.zip","to":"/e2e-sftp2/cikar","overwrite":true}' $F/unzip)" "confirm_domain"
ok "onayla üzerine yaz" "$(api -X POST -d '{"path":"/e2e-sftp2/z.zip","to":"/e2e-sftp2/cikar","overwrite":true,"confirm_domain":"wp.localhost"}' $F/unzip | J "d.get('error') or d['status']")" ok
ok "üzerine yazıldı" "$(cat $P/public/e2e-sftp2/cikar/e2e-sftp2/z/bir.txt)" bir
echo "--- zip bombası / tuzaklı arşiv"
python3 - <<'PY'
import zipfile
z=zipfile.ZipFile('/tmp/e2e-evil.zip','w')
z.writestr('../../evil-traversal.txt','x'); z.writestr('/abs-evil.txt','x'); z.writestr('ok.txt','ok')
z.writestr('wp-config.php','<?php evil'); z.close()
PY
mv /tmp/e2e-evil.zip $P/public/e2e-sftp2/evil.zip; chown $SU:$SU $P/public/e2e-sftp2/evil.zip
R=$(api -X POST -d '{"path":"/e2e-sftp2/evil.zip","to":"/e2e-sftp2/evil-out"}' $F/unzip); echo "$R" | head -c 200; echo
ok "traversal: site dışına yazılmadı" "$(ls $P/evil-traversal.txt /srv/evil-traversal.txt /abs-evil.txt 2>/dev/null | wc -l)" 0
ok "wp-config.php üzerine yazılmadı" "$(grep -c evil $P/public/wp-config.php 2>/dev/null; true)" 0
echo "--- arşivdeki wp-config.php köke açılırken (üzerine yazma açık olsa bile) atlanır"
python3 - <<'PY'
import zipfile
z=zipfile.ZipFile('/tmp/e2e-wpc.zip','w'); z.writestr('wp-config.php','<?php /* SALDIRGAN */'); z.writestr('public/e2e-wpc-ok.txt','ok'); z.close()
PY
mv /tmp/e2e-wpc.zip $P/public/e2e-sftp2/wpc.zip; chown $SU:$SU $P/public/e2e-sftp2/wpc.zip
CFG0=$(md5sum < $P/public/wp-config.php)
R=$(api -X POST -d '{"path":"/e2e-sftp2/wpc.zip","to":"/","overwrite":true,"confirm_domain":"wp.localhost"}' $F/unzip); echo "$R" | head -c 200; echo
ok "wp-config.php değişmedi" "$(md5sum < $P/public/wp-config.php)" "$CFG0"
rm -rf $P/public/public
echo "--- zip olmayan dosya"
echo "düz" > $P/public/e2e-sftp2/degil.zip; chown $SU:$SU $P/public/e2e-sftp2/degil.zip
has "bozuk zip reddedilir" "$(api -X POST -d '{"path":"/e2e-sftp2/degil.zip","to":"/e2e-sftp2/degil-out"}' $F/unzip)" "error"

echo "=== 10) chmod"
ok "dosya 640" "$(api -X POST -d '{"path":"/e2e-sftp2/a.txt","mode":"640"}' $F/chmod | J "d.get('error') or d['status']")" ok
ok "mod uygulandı" "$(stat -c %a $P/public/e2e-sftp2/a.txt)" 640
for m in 777 666 4755 2755 1777 07 abc 0000 200 060; do printf 'mod %s -> ' $m; R=$(api -X POST -d "{\"path\":\"/e2e-sftp2/a.txt\",\"mode\":\"$m\"}" $F/chmod); echo "$R" | head -c 120; echo; done
ok "777 reddedilir" "$(code -X POST -d '{"path":"/e2e-sftp2/a.txt","mode":"777"}' $F/chmod)" 400
ok "setuid reddedilir" "$(code -X POST -d '{"path":"/e2e-sftp2/a.txt","mode":"4755"}' $F/chmod)" 400
ok "sahip okuma+yazma yok reddedilir" "$(code -X POST -d '{"path":"/e2e-sftp2/a.txt","mode":"400"}' $F/chmod)" 400
ok "değişmedi" "$(stat -c %a $P/public/e2e-sftp2/a.txt)" 640
ok "klasör 700 (sahip 7)" "$(api -X POST -d '{"path":"/e2e-sftp2/alt","mode":"750"}' $F/chmod | J "d.get('error') or d['status']")" ok
ok "klasör sahip 6 reddedilir" "$(code -X POST -d '{"path":"/e2e-sftp2/alt","mode":"644"}' $F/chmod)" 400
ok "özyinelemeli (dosya 644, klasör 755)" "$(api -X POST -d '{"path":"/e2e-sftp2/z","mode":"644","dir_mode":"755","recursive":true}' $F/chmod | J "d.get('error') or d['status']")" ok
ok "alt dosya 644" "$(stat -c %a $P/public/e2e-sftp2/z/sub/iki.txt)" 644
ok "alt klasör 755" "$(stat -c %a $P/public/e2e-sftp2/z/sub)" 755
ok "symlink hedefi (/etc/passwd) değişmedi" "$(stat -c %a /etc/passwd)" 644
ok "wp-config chmod reddedilir" "$(code -X POST -d '{"path":"/wp-config.php","mode":"600"}' $F/chmod)" 400
ok "kök chmod reddedilir" "$(code -X POST -d '{"path":"/","mode":"755"}' $F/chmod)" 400
ok "dışarı çıkan yol chmod'lanamaz" "$(stat -c %a /etc >/dev/null; api -X POST -d '{"path":"/../../../etc","mode":"755"}' $F/chmod | J "'hata' if 'error' in d else 'ok'"; stat -c %a /etc)" "$(echo hata; stat -c %a /etc)"
runuser -u $SU -- ln -s /etc/hostname $P/public/e2e-sftp2/lnk
ok "symlink chmod reddedilir" "$(code -X POST -d '{"path":"/e2e-sftp2/lnk","mode":"600"}' $F/chmod)" 400
ok "hedef dosya modu değişmedi" "$(stat -c %a /etc/hostname)" 644
ok "geçerli chmod 644 kabul" "$(code -X POST -d '{"path":"/e2e-sftp2/a.txt","mode":"644"}' $F/chmod)" 200

echo "=== 11) çöp kutusu"
ok "sil -> çöpe taşı" "$(api -X DELETE "$F?path=/e2e-sftp2/up2.txt" | J "d.get('error') or d['status']")" trashed
ok "dosya yerinde değil" "$(ls $P/public/e2e-sftp2/up2.txt 2>/dev/null | wc -l)" 0
ok "çöp web kökünde değil" "$(ls $P/public/.trash 2>/dev/null | wc -l)" 0
ok "çöp site klasöründe" "$(ls $P/.trash | wc -l)" 1
T=$(api $F/trash); echo "$T" | J "[(i['path'],i['type'],i['size']) for i in d['items']]"
TID=$(echo "$T" | J "d['items'][0]['id']")
ok "listede yol ve gün sayısı" "$(echo "$T" | J "(d['items'][0]['path'],d['keep_days'])")" "('/e2e-sftp2/up2.txt', 30)"
ok "geri getir" "$(api -X POST -d "{\"id\":\"$TID\"}" $F/trash/restore | J "d.get('error') or d['path']")" "/e2e-sftp2/up2.txt"
ok "geri geldi (içerik)" "$(cat $P/public/e2e-sftp2/up2.txt)" merhaba
ok "geri gelen dosyanın sahibi" "$(stat -c %U $P/public/e2e-sftp2/up2.txt)" "$SU"
ok "çöp boşaldı" "$(api $F/trash | J "len(d['items'])")" 0
echo "--- çakışma: aynı yere geri getirme"
api -X DELETE "$F?path=/e2e-sftp2/up2.txt" >/dev/null; echo yeni > $P/public/e2e-sftp2/up2.txt; chown $SU:$SU $P/public/e2e-sftp2/up2.txt
TID=$(api $F/trash | J "d['items'][0]['id']")
has "çakışmada üzerine yazılmaz" "$(api -X POST -d "{\"id\":\"$TID\"}" $F/trash/restore)" "başka bir konum"
ok "mevcut dosya korunur" "$(cat $P/public/e2e-sftp2/up2.txt)" yeni
ok "başka konuma geri getir" "$(api -X POST -d "{\"id\":\"$TID\",\"to\":\"/e2e-sftp2/up2-geri.txt\"}" $F/trash/restore | J "d.get('error') or d['path']")" "/e2e-sftp2/up2-geri.txt"
ok "başka konumdaki içerik" "$(cat $P/public/e2e-sftp2/up2-geri.txt)" merhaba
ok "geri getirme wp-config üzerine olamaz" "$(code -X POST -d "{\"id\":\"000000000-00000000\",\"to\":\"/wp-config.php\"}" $F/trash/restore)" 400
echo "--- klasör çöpe + kalıcı sil onayı"
ok "klasör çöpe" "$(api -X DELETE "$F?path=/e2e-sftp2/z" | J "d.get('error') or d['status']")" trashed
TID=$(api $F/trash | J "d['items'][0]['id']")
ok "geçersiz çöp kimliği" "$(code -X DELETE "$F/trash?id=../../etc&confirm_domain=wp.localhost")" 400
has "kalıcı silme onay ister" "$(api -X DELETE "$F/trash?id=$TID")" "confirm_domain"
has "yanlış alan adı reddedilir" "$(api -X DELETE "$F/trash?id=$TID&confirm_domain=baska.localhost")" "confirm_domain"
ok "öğe duruyor" "$(ls $P/.trash | wc -l)" 1
ok "onaylı kalıcı sil" "$(api -X DELETE "$F/trash?id=$TID&confirm_domain=wp.localhost" | J "d.get('error') or d['status']")" deleted
ok "çöp boş" "$(ls $P/.trash | wc -l)" 0
api -X DELETE "$F?path=/e2e-sftp2/a.txt" >/dev/null; api -X DELETE "$F?path=/e2e-sftp2/up2-geri.txt" >/dev/null
has "çöp boşaltma onay ister" "$(api -X DELETE "$F/trash")" "confirm_domain"
ok "çöp boşalt (onaylı)" "$(api -X DELETE "$F/trash?confirm_domain=wp.localhost" | J "d.get('error') or d['status']")" deleted
ok "çöp boş (boşaltma sonrası)" "$(api $F/trash | J "len(d['items'])")" 0
ok "kalıcı silme (permanent=1)" "$(api -X DELETE "$F?path=/e2e-sftp2/degil.zip&permanent=1" | J "d.get('error') or d['status']")" deleted
ok "kalıcı silinen çöpe gitmedi" "$(ls $P/.trash | wc -l)" 0
ok "wp-config silinemez" "$(code -X DELETE "$F?path=/wp-config.php")" 400
ok "kök silinemez" "$(code -X DELETE "$F?path=/")" 400
ok "denetim: files.trash" "$(aud files.trash)" ok
for a in files.zip files.unzip files.chmod files.trash.restore files.trash.purge files.trash.empty; do ok "denetim: $a" "$(aud $a)" ok; done

echo "=== 12) Node/Next sitesi: dosya yöneticisi kökü = güncel sürüm"
NID=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='nfm.localhost'),'')")
if [ -z "$NID" ]; then
  R=$(api -m 900 -X POST -d '{"domain":"nfm.localhost","kind":"node","repo_url":"https://github.com/heroku/node-js-getting-started","branch":"main","env":{"GREETING":"merhaba"}}' $B/api/v1/sites --max-time 900)
  echo "$R" | J "d.get('error') or d['steps'][-1]"
  NID=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='nfm.localhost'),'')")
fi
if [ -n "$NID" ]; then
  NF=$B/api/v1/sites/$NID/files; NH=/srv/sites/nfm.localhost
  L=$(api "$NF?path=/"); echo "$L" | J "[e['name'] for e in d['entries']][:8]"
  has "kök = güncel sürüm (package.json)" "$L" "package.json"
  hasnt "sürümler klasörü görünmez" "$L" '"releases"'
  ok "dosya oku" "$(api "$NF/content?path=/package.json" | grep -c '"name"')" 1
  ok "Node sitesinde yaz" "$(api -X PUT -d "{\"path\":\"/e2e-not.txt\",\"data\":\"$(printf 'node' | base64)\"}" $NF/content | J "d.get('error') or d['status']")" ok
  ok "dosya güncel sürümde" "$(cat $NH/current/e2e-not.txt)" node
  ok "yazanın sahibi site kullanıcısı" "$(stat -c %U $NH/current/e2e-not.txt)" "$(stat -c %U $NH)"
  ok "çöpe taşı" "$(api -X DELETE "$NF?path=/e2e-not.txt" | J "d.get('error') or d['status']")" trashed
  ok "çöp site klasöründe (sürüm dışında)" "$(ls $NH/.trash | wc -l)" 1
  NT=$(api $NF/trash | J "d['items'][0]['id']")
  ok "Node: geri getir" "$(api -X POST -d "{\"id\":\"$NT\"}" $NF/trash/restore | J "d.get('error') or d['path']")" "/e2e-not.txt"
  ok "Node: chmod" "$(api -X POST -d '{"path":"/e2e-not.txt","mode":"600"}' $NF/chmod | J "d.get('error') or d['status']")" ok
  ok "Node: zip" "$(api -X POST -d '{"paths":["/e2e-not.txt"],"to":"/e2e-not.zip"}' $NF/zip | J "d.get('error') or d['status']")" ok
  ok "Node: unzip" "$(api -X POST -d '{"path":"/e2e-not.zip","to":"/e2e-cikar"}' $NF/unzip | J "d.get('error') or d['status']")" ok
  ok "Node: sitenin gerçek .env dosyası (ortam değişkenleri) okunamaz" "$(api "$NF/content?path=/../.env" | grep -c GREETING)" 0
  ok "Node: .. ile site klasörüne çıkılamaz (releases görünmez)" "$(api "$NF?path=/../" | grep -c releases)" 0
  api -X PUT -d '{"path":"/../.env","data":"eA=="}' $NF/content >/dev/null
  ok "Node: gerçek .env yazılmadı" "$(grep -c GREETING $NH/.env)" 1
  echo "--- SFTP hesabı Node sitesinde: current bir sembolik bağlantı, sürüm klasörüne kilitlenir"
  has "current (symlink) seçilemez" "$(api -X POST -d '{"name":"nodeacc","dir":"current"}' $B/api/v1/sites/$NID/sftp/accounts)" "sembolik"
  REL=$(readlink $NH/current | sed "s#$NH/##")
  R=$(api -X POST -d "{\"name\":\"nodeacc\",\"dir\":\"$REL\",\"read_only\":true}" $B/api/v1/sites/$NID/sftp/accounts); echo "$R" | J "d.get('error') or d['account']['user']"
  NU=$(echo "$R" | J "d['account']['user']"); NPW=$(echo "$R" | J "d['password']")
  has "Node hesabı package.json görür" "$(sf "$NPW" $NU <<<'ls')" "package.json"
  api -X DELETE "$B/api/v1/sites/$NID/sftp/accounts/nodeacc?confirm=nodeacc" >/dev/null
  echo "--- site silinince SFTP hesapları da temizlenir (deprovision)"
  api -X POST -d "{\"name\":\"silinecek\",\"dir\":\"$REL\"}" $B/api/v1/sites/$NID/sftp/accounts | J "d.get('error') or d['account']['user']" 
  ok "hesap durumu dosyası var" "$(ls /var/lib/bektos/sftp-accounts/nfm.localhost.json 2>/dev/null | wc -l)" 1
  api -X DELETE "$B/api/v1/sites/$NID?confirm_domain=nfm.localhost" | J "d.get('error') or d['status']"
  ok "site silinince hesap dosyası kalktı" "$(ls /var/lib/bektos/sftp-accounts/nfm.localhost.json 2>/dev/null | wc -l)" 0
  ok "kullanıcılar kalktı" "$(getent passwd | grep -c '_silinecek')" 0
  ok "bağlama kalktı" "$(mount | grep -c 'bektosjail/.*silinecek')" 0
  ok "sshd geçerli" "$(sshd -t 2>&1 | wc -l)" 0
else
  echo "FAIL Node sitesi kurulamadı"; FAIL=$((FAIL+1))
fi

echo "=== 13) askıdaki sitede hesap eklenemez"
api -X POST -d '{}' $S/suspend >/dev/null 2>&1 || api -X POST -d '{}' $B/api/v1/sites/$ID/suspend >/dev/null
has "askıda: hesap eklenemez" "$(api -X POST -d '{"name":"askida","dir":"public"}' $A)" "askıda"
api -X POST -d '{}' $B/api/v1/sites/$ID/resume >/dev/null
ok "devam sonrası site etkin" "$(api $B/api/v1/sites | J "next(x['status'] for x in d if x['id']==$ID)")" active

echo "=== 14) kısıtlı token: başka siteye erişemez, yazma işlemleri oturum ister"
AP=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='app.localhost')")
R=$(api -X POST -d "{\"name\":\"e2e-sftp2\",\"scope\":\"full\",\"sites\":[$ID]}" $B/api/v1/tokens)
TK=$(echo "$R" | J "d['token']"); TID2=$(echo "$R" | J "d['info']['id']")
tk() { curl $CO -s -m 60 -H "Authorization: Bearer $TK" -H "$H" "$@"; }
ok "token: izinli sitenin hesap listesi" "$(tk -o /dev/null -w '%{http_code}' $A)" 200
ok "token: başka sitenin hesapları" "$(tk -o /dev/null -w '%{http_code}' $B/api/v1/sites/$AP/sftp/accounts)" 403
ok "token: hesap eklemek oturum ister" "$(tk -o /dev/null -w '%{http_code}' -X POST -d '{"name":"tok","dir":"public"}' $A)" 403
ok "token: başka sitenin çöp kutusu" "$(tk -o /dev/null -w '%{http_code}' $B/api/v1/sites/$AP/files/trash)" 403
ok "token: başka sitede chmod" "$(tk -o /dev/null -w '%{http_code}' -X POST -d '{"path":"/x","mode":"644"}' $B/api/v1/sites/$AP/files/chmod)" 403
ok "token: izinli sitede çöp listesi" "$(tk -o /dev/null -w '%{http_code}' $F/trash)" 200
api -X DELETE $B/api/v1/tokens/$TID2 >/dev/null
echo "=== sonuç: $FAIL başarısız"
exit $FAIL
