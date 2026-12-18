#!/usr/bin/env bash
# Ana SFTP "site klasörüne kilitle" açıkken geri yükleme, yeniden adlandırma, klon ve silme akışlarını dener.
# Gerçek sunucuda (root) çalışır. Panel kurulu, yönetici hesabı oluşturulmuş olmalı; PANEL_PASSWORD ortam değişkeni verilir.
# Siteleri bu betik kurar ve siler. İnternet gerekir (WordPress indirilir; sshpass kurulur).
set -u
cd /tmp
export DEBIAN_FRONTEND=noninteractive
command -v sshpass >/dev/null || { if command -v dnf >/dev/null 2>&1; then dnf -y -q install sshpass >/dev/null 2>&1; else apt-get update -qq >/dev/null; apt-get install -y -qq sshpass >/dev/null 2>&1; fi; }
B=http://127.0.0.1:8443
H='Content-Type: application/json'
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SO="-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"
FAILS=0
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; FAILS=$((FAILS+1)); fi; }
# agent <json>: ajan soketine tek istek gönderir, yanıt satırını yazar
agent() { python3 - "$1" <<'PY'
import socket, sys
s = socket.socket(socket.AF_UNIX); s.settimeout(3600); s.connect("/run/bektos/agent.sock")
s.sendall(sys.argv[1].encode() + b"\n")
buf = b""
while not buf.endswith(b"\n"):
    c = s.recv(65536)
    if not c: break
    buf += c
print(buf.decode().strip())
PY
}
sftpcmd() { printf '%s\n' "$2" | sshpass -p "$PW" sftp $SO "$U@127.0.0.1" 2>&1; }
sid() { api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$1'),0)"; }

echo "=== A) statik site: kilitli oturum + yedekten geri yükleme"
A=flowa.localhost
api -X POST -d "{\"domain\":\"$A\",\"kind\":\"static\"}" $B/api/v1/sites >/dev/null
AID=$(sid $A); chk "$([ "$AID" != 0 ] && echo var || echo yok)" var "site kuruldu"
R=$(api -X POST -d '{}' $B/api/v1/sites/$AID/sftp); U=$(echo "$R" | J "d['user']"); PW=$(echo "$R" | J "d['password']")
chk "$(api -X POST -d '{}' $B/api/v1/sites/$AID/sftp/chroot | J "d.get('error') or d['chroot']")" True "kilit açıldı"
echo yedekte-olmali > /tmp/marker.txt
sftpcmd x "put /tmp/marker.txt public/marker.txt" >/dev/null
chk "$(curl -sk --resolve $A:443:127.0.0.1 https://$A/marker.txt)" yedekte-olmali "yükleme siteden sunuluyor"
api -X POST -d '{}' $B/api/v1/sites/$AID/backups >/dev/null
BK=$(ls /var/backups/bektos/$A | grep -E '^[0-9]{14}\.tar\.gz$' | sort | tail -1)
chk "$([ -n "$BK" ] && echo var || echo yok)" var "yedek alındı ($BK)"
echo sonradan > /tmp/after.txt
sftpcmd x "put /tmp/after.txt public/after.txt" >/dev/null
sftpcmd x "rm public/marker.txt" >/dev/null
OUT=$(api -X POST -d "{\"confirm_domain\":\"$A\"}" $B/api/v1/sites/$AID/backups/$BK/restore); chk "$(echo "$OUT" | J "'error' in d")" False "geri yükleme tamam"
OUT=$(sftpcmd x "pwd
ls public")
chk "$(echo "$OUT" | grep -c "Remote working directory: /$A\$")" 1 "geri yüklemeden sonra oturum /$A içinde"
chk "$(echo "$OUT" | grep -c 'marker.txt')" 1 "geri yüklenen dosya SFTP'de görünüyor"
chk "$(echo "$OUT" | grep -c 'after.txt')" 0 "yedekten sonra eklenen dosya yok"
chk "$(grep -c "ChrootDirectory /srv/sites" /etc/ssh/sshd_config.d/bektos-sftp.conf)" 1 "sshd ayarında kilit duruyor"
chk "$(sshd -T -C user=$U,host=x,addr=127.0.0.1 | grep -c '^chrootdirectory /srv/sites$')" 1 "sshd -T kilidi görüyor"
chk "$(echo ls | sshpass -p "$PW" sftp $SO $U@127.0.0.1 2>&1 | grep -c public)" 1 "yeni oturum açılıyor"

echo "=== B) yeniden adlandırma (ajan soketi; panel API'sine bağlı değil)"
NEW=flowb.localhost
OUT=$(agent "{\"op\":\"move\",\"domain\":\"$A\",\"move\":{\"op\":\"rename\",\"to\":\"$NEW\"}}")
chk "$(echo "$OUT" | grep -c 'SFTP erişimi açık')" 1 "SFTP açıkken yeniden adlandırma reddedildi"
chk "$([ -d /srv/sites/$A ] && echo var || echo yok)" var "site olduğu gibi duruyor"
api -X DELETE $B/api/v1/sites/$AID/sftp >/dev/null
chk "$(ls /var/lib/bektos/sftp 2>/dev/null | grep -c "^$A\$")" 0 "SFTP kapatılınca marker silindi"
OUT=$(agent "{\"op\":\"move\",\"domain\":\"$A\",\"move\":{\"op\":\"rename\",\"to\":\"$NEW\"}}")
chk "$(echo "$OUT" | J "d.get('ok')")" True "SFTP kapalıyken yeniden adlandırma tamam"
chk "$([ -d /srv/sites/$NEW ] && echo var || echo yok)" var "yeni klasör var"
OUT=$(agent "{\"op\":\"sftp\",\"domain\":\"$NEW\",\"sftp\":{\"op\":\"enable\"}}")
U2=$(echo "$OUT" | J "d['sftp_result']['user']" 2>/dev/null); PW2=$(echo "$OUT" | J "d['sftp_result']['password']" 2>/dev/null)
agent "{\"op\":\"sftp\",\"domain\":\"$NEW\",\"sftp\":{\"op\":\"chroot_on\"}}" >/dev/null
OUT=$(printf 'pwd\nls public\n' | sshpass -p "$PW2" sftp $SO $U2@127.0.0.1 2>&1)
chk "$(echo "$OUT" | grep -c "Remote working directory: /$NEW\$")" 1 "yeni adda kilitli oturum /$NEW içinde başlıyor"
chk "$(grep -c "Match User" /etc/ssh/sshd_config.d/bektos-sftp.conf)" 1 "sshd ayarında yalnızca yeni site var"
chk "$(grep -c "internal-sftp -d /$A " /etc/ssh/sshd_config.d/bektos-sftp.conf)" 0 "eski alan adı sshd ayarında kalmadı"
chk "$(sshd -t >/dev/null 2>&1 && echo gecerli)" gecerli "sshd -t"

echo "=== C) WordPress klonu"
W=flowc.localhost; CL=flowd.localhost
api -X POST -d "{\"domain\":\"$W\",\"kind\":\"wordpress\",\"admin_email\":\"t@example.com\"}" $B/api/v1/sites >/dev/null
WID=$(sid $W); chk "$([ "$WID" != 0 ] && echo var || echo yok)" var "WordPress kuruldu"
R=$(api -X POST -d '{}' $B/api/v1/sites/$WID/sftp); U=$(echo "$R" | J "d['user']"); PW=$(echo "$R" | J "d['password']")
api -X POST -d '{}' $B/api/v1/sites/$WID/sftp/chroot >/dev/null
chk "$(sftpcmd x 'pwd' | grep -c "Remote working directory: /$W\$")" 1 "kaynak oturumu kilitli"
OUT=$(api -X POST -d "{\"domain\":\"$CL\"}" $B/api/v1/sites/$WID/clone); chk "$(echo "$OUT" | J "'error' in d")" False "klon oluşturuldu"
CID=$(sid $CL)
chk "$(ls /var/lib/bektos/sftp | grep -c "^$CL\$")" 0 "klon SFTP kapalı başlıyor (kilit bayrağı kopyalanmadı)"
chk "$(grep -c "Match User" /etc/ssh/sshd_config.d/bektos-sftp.conf)" 2 "sshd ayarında yeniden adlandırılan + kaynak site var"
chk "$(sftpcmd x 'pwd' | grep -c "Remote working directory: /$W\$")" 1 "klondan sonra kaynak oturumu hâlâ kilitli ve kendi klasöründe"
chk "$(sftpcmd x 'ls public' | grep -c wp-config.php)" 1 "kaynak içeriği SFTP'de görünüyor"
R=$(api -X POST -d '{}' $B/api/v1/sites/$CID/sftp); U3=$(echo "$R" | J "d['user']"); PW3=$(echo "$R" | J "d['password']")
chk "$(api -X POST -d '{}' $B/api/v1/sites/$CID/sftp/chroot | J "d.get('error') or d['chroot']")" True "klonda kilit açıldı"
OUT=$(printf 'pwd\nls\n' | sshpass -p "$PW3" sftp $SO $U3@127.0.0.1 2>&1)
chk "$(echo "$OUT" | grep -c "Remote working directory: /$CL\$")" 1 "klon oturumu /$CL içinde"
chk "$([ "$U3" != "$U" ] && echo farkli || echo ayni)" farkli "klon ayrı kullanıcı"

echo "=== D) kilitli siteyi sil"
for dom in $W $CL; do
  i=$(sid $dom); api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$dom" >/dev/null
done
chk "$(ls /var/lib/bektos/sftp 2>/dev/null | grep -cE "^($W|$CL)\$")" 0 "silinen sitelerin marker'ı kalmadı"
chk "$(grep -c "internal-sftp -d /flow[cd]\.localhost" /etc/ssh/sshd_config.d/bektos-sftp.conf 2>/dev/null)" 0 "silinen siteler sshd ayarında yok"
chk "$(sshd -t >/dev/null 2>&1 && echo gecerli)" gecerli "sshd -t (silmeden sonra)"
NID=$(sid $NEW); echo "(not: $NEW panel kaydı yok; yeniden adlandırma API'ye bağlı olmadığı için kalır: $NID)"
agent "{\"op\":\"sftp\",\"domain\":\"$NEW\",\"sftp\":{\"op\":\"disable\"}}" >/dev/null

echo "=== SONUÇ: $FAILS başarısız"
exit $((FAILS>0))
