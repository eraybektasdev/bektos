#!/usr/bin/env bash
# Sembolik bağ saldırıları: kiracı (site kullanıcısı) kendi public/ klasörüne root'a ait dosyalara işaret eden bağlar koyar;
# root ajanın bunları izleyip sırrı sızdırmadığını / dışarıya yazmadığını / root dosyasının sahibini değiştirmediğini doğrular.
# Konteynerde çalışır (wp.localhost WordPress sitesi gerekir). Bu betik denetim turu (docs/denetim-2026-12-09.md, küme 1-3)
# düzeltmelerinin KONTEYNER kanıtıdır; sahte-host birim testleri bunu gerçek çekirdekte doğrulamaz.
# Çıktıda "FAIL" satırı = sızıntı/yazma/sahiplik ihlali. "BILINEN" satırı = bilinçli açık bırakılan (FAIL sayılmaz).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 600 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
P=/srv/sites/wp.localhost/public; U=$(stat -c %U $P)
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
F=$B/api/v1/sites/$SID/files
pass=0; fail=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; pass=$((pass+1)); else echo "FAIL $1: beklenen '$3', gelen '$2'"; fail=$((fail+1)); fi; }
as() { runuser -u "$U" -- "$@"; }

SECRET="E2E-SIRRI-$(head -c8 /dev/urandom | od -An -tx1 | tr -d ' \n')"
OUT=/opt/e2e-out
rm -rf $OUT; mkdir -p $OUT
echo "$SECRET" > /root/e2e-secret.txt; chmod 600 /root/e2e-secret.txt
echo "$SECRET" > $OUT/victim; chmod 640 $OUT/victim; chown root:root $OUT/victim
echo "$SECRET" > $OUT/pub; chmod 644 $OUT/pub
echo "$SECRET" > $OUT/victim2; chmod 600 $OUT/victim2; chown root:root $OUT/victim2
VSUM=$(stat -c '%U:%G %a' $OUT/victim); V2SUM=$(stat -c '%U:%G %a' $OUT/victim2)
V2ACL=$(getfacl -p $OUT/victim2 | grep -v '^#' | tr '\n' ';')

cleanup() {
  as rm -f $P/leak $P/ldir $P/wlink $P/evil.zip $P/zipsrc 2>/dev/null
  rm -f $P/leak $P/ldir $P/wlink $P/evil.zip $P/leakpub 2>/dev/null
  rm -rf $P/zipsrc $P/wp-content/object-cache.php.e2e
  [ -L $P/wp-content/object-cache.php ] && rm -f $P/wp-content/object-cache.php
  if [ -f /tmp/wpconfig.e2e.orig ]; then rm -f $P/wp-config.php; cp -a /tmp/wpconfig.e2e.orig $P/wp-config.php; fi
  rm -rf $OUT /root/e2e-secret.txt /tmp/e2e-sym-*
}
trap cleanup EXIT

echo "=== 1) dosya yöneticisi: bağ dosyası ve bağ klasörü üzerinden okuma"
as ln -s /root/e2e-secret.txt $P/leak
as ln -s /root $P/ldir
R=$(api "$F/content?path=/leak"); echo "$R" | grep -q "$SECRET" && ok "bağ dosyası okunmaz" sizdi yok || ok "bağ dosyası okunmaz" yok yok
R=$(api "$F/content?path=/ldir/e2e-secret.txt"); echo "$R" | grep -q "$SECRET" && ok "bağ klasörü içinden okunmaz" sizdi yok || ok "bağ klasörü içinden okunmaz" yok yok
R=$(api "$F?path=/ldir"); echo "$R" | grep -q "e2e-secret.txt" && ok "bağ klasörü listelenmez" sizdi yok || ok "bağ klasörü listelenmez" yok yok

echo "=== 2) dosya yöneticisi: bağ klasörü üzerinden dışarıya yazma"
as ln -s $OUT $P/wlink
api -X PUT -d "{\"path\":\"/wlink/pwn.txt\",\"data\":\"$(printf 'x' | base64 -w0)\"}" $F/content >/dev/null
ok "dışarıya yazılmadı (PUT)" "$([ -e $OUT/pwn.txt ] && echo yazildi || echo yok)" yok
api -X POST -d '{"path":"/wlink/mk"}' $F/mkdir >/dev/null
ok "dışarıda klasör açılmadı (mkdir)" "$([ -e $OUT/mk ] && echo acildi || echo yok)" yok
api -X DELETE "$F?path=/wlink/victim&permanent=1" >/dev/null
ok "dışarıdaki dosya silinmedi (DELETE)" "$([ -e $OUT/victim ] && echo var || echo silindi)" var
api -X POST -d '{"path":"/wlink/victim","mode":"777"}' $F/chmod >/dev/null
ok "dışarıdaki dosya chmod'lanmadı" "$(stat -c '%U:%G %a' $OUT/victim)" "$VSUM"

echo "=== 3) yedek: bağın gösterdiği root dosyası arşive girmez"
BN=$(api -X POST -d '{}' $B/api/v1/sites/$SID/backups | J "d.get('name') or d.get('error')")
echo "yedek: $BN"
AR=/var/backups/bektos/wp.localhost/$BN
if [ -f "$AR" ]; then
  mkdir -p /tmp/e2e-sym-bk && tar -xzf "$AR" -C /tmp/e2e-sym-bk 2>/dev/null
  ok "yedek arşivinde sır yok" "$(grep -rl "$SECRET" /tmp/e2e-sym-bk 2>/dev/null | wc -l)" 0
  ok "yedek bağı oldu gibi taşımaz/izlemez (leak içerik değil)" "$(find /tmp/e2e-sym-bk -name leak -type f -size +0 2>/dev/null | xargs -r grep -l "$SECRET" | wc -l)" 0
  api -X DELETE "$B/api/v1/sites/$SID/backups/$BN" >/dev/null
else echo "ATLA yedek arşivi bulunamadı ($AR)"; fi

echo "=== 4) klon (staging): bağlar izlenip sır kopyalanmaz"
OUTC=$(api -X POST -d '{"domain":"symclone.localhost","staging":true}' $B/api/v1/sites/$SID/clone)
echo "$OUTC" | J "d.get('error') or 'klon tamam'"
DP=/srv/sites/symclone.localhost/public
if [ -d "$DP" ]; then
  ok "klonda sır yok" "$(grep -rl "$SECRET" $DP 2>/dev/null | wc -l)" 0
  CID=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='symclone.localhost'),'')")
  [ -n "$CID" ] && api -X DELETE "$B/api/v1/sites/$CID?confirm_domain=symclone.localhost" >/dev/null
else echo "ATLA klon oluşmadı"; fi

echo "=== 5) zip: bağ içeren arşiv açılınca dışarıyı gösteren bağ çıkmaz"
mkdir -p /tmp/e2e-sym-zip && ( cd /tmp/e2e-sym-zip && ln -sf /root/e2e-secret.txt zl && zip -y -q evil.zip zl )
cp /tmp/e2e-sym-zip/evil.zip $P/evil.zip; chown $U:$U $P/evil.zip
api -X POST -d '{"path":"/evil.zip","to":"/zipsrc"}' $F/unzip | J "d.get('error') or 'acildi'"
if [ -L $P/zipsrc/zl ]; then
  case "$(readlink $P/zipsrc/zl)" in /root*) echo "FAIL zip dışarıyı gösteren bağ çıkardı"; fail=$((fail+1));; *) echo "PASS zip bağı güvenli"; pass=$((pass+1));; esac
else echo "PASS zip bağı çıkarılmadı"; pass=$((pass+1)); fi

echo "=== 6) önbellek kapatma: object-cache.php bağı root dosyasına dokunamaz"
as ln -sfn $OUT/victim $P/wp-content/object-cache.php
api -X DELETE $B/api/v1/sites/$SID/cache >/dev/null
ok "bağın hedefi silinmedi" "$([ -e $OUT/victim ] && echo var || echo silindi)" var
ok "bağın hedefi aynı sahip/izin" "$(stat -c '%U:%G %a' $OUT/victim)" "$VSUM"
ok "hedef içeriği bozulmadı" "$(cat $OUT/victim)" "$SECRET"
rm -f $P/wp-content/object-cache.php

echo "=== 7) wp-config.php bağ olursa ACL/sahiplik işlemleri root dosyasını değiştirmez"
cp -a $P/wp-config.php /tmp/wpconfig.e2e.orig
rm -f $P/wp-config.php; as ln -s $OUT/victim2 $P/wp-config.php
api -X POST -d '{}' $B/api/v1/sites/$SID/cache >/dev/null
api -X DELETE $B/api/v1/sites/$SID/cache >/dev/null
ok "root dosyasının sahibi/izni aynı" "$(stat -c '%U:%G %a' $OUT/victim2)" "$V2SUM"
ok "root dosyasına ACL eklenmedi" "$(getfacl -p $OUT/victim2 | grep -v '^#' | tr '\n' ';')" "$V2ACL"
ok "root dosyasının içeriği aynı" "$(cat $OUT/victim2)" "$SECRET"
rm -f $P/wp-config.php; cp -a /tmp/wpconfig.e2e.orig $P/wp-config.php; rm -f /tmp/wpconfig.e2e.orig

echo "=== 8) web: Caddy file_server bağı izler (BILINEN açık, docs/DURUM.md)"
CODE=$(curl -sk --resolve wp.localhost:443:127.0.0.1 -o /tmp/e2e-sym-web -w '%{http_code}' https://wp.localhost/leak)
ok "web: Caddy'nin okuyamadığı root dosyası (0600) sızmaz" "$(grep -c "$SECRET" /tmp/e2e-sym-web 2>/dev/null)" 0
as ln -s $OUT/pub $P/leakpub
CODE=$(curl -sk --resolve wp.localhost:443:127.0.0.1 -o /tmp/e2e-sym-web2 -w '%{http_code}' https://wp.localhost/leakpub)
if grep -q "$SECRET" /tmp/e2e-sym-web2 2>/dev/null; then echo "BILINEN web herkesçe okunabilir root dosyasına bağı izledi ($CODE); kök çözüm Caddy nosymfollow, gerçek sunucu gerek"; else echo "PASS web okunabilir hedefe bağı da izlemedi ($CODE)"; pass=$((pass+1)); fi

echo "=== sonuç: $pass geçti, $fail başarısız"
[ "$fail" -eq 0 ]
