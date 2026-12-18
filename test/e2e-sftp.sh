#!/usr/bin/env bash
# Konteyner içinde; openssh-server ve sshpass kurulur (internet gerekir).
set -u
cd /tmp
export DEBIAN_FRONTEND=noninteractive
# Debian/Ubuntu: apt + birim "ssh"; RHEL ailesi (AlmaLinux/Rocky): dnf (sshpass EPEL'de) + birim "sshd"
if command -v dnf >/dev/null 2>&1; then SSHU=sshd; command -v sshpass >/dev/null || dnf -y -q install openssh-server openssh-clients sshpass >/dev/null 2>&1
else SSHU=ssh; command -v sshd >/dev/null || { apt-get update -qq >/dev/null; apt-get install -y -qq openssh-server openssh-client sshpass >/dev/null 2>&1; }
  command -v sshpass >/dev/null || apt-get install -y -qq sshpass >/dev/null 2>&1; fi
mkdir -p /run/sshd; systemctl start $SSHU 2>&1 | head -2; sleep 1; systemctl is-active $SSHU
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
ID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
SO="-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"
echo "=== 1) kapaliyken: durum"; api $B/api/v1/sites/$ID/sftp | J "(d['ssh_installed'],d['enabled'],d['port'])"
echo "=== 2) ac"
R=$(api -X POST -d '{}' $B/api/v1/sites/$ID/sftp); echo "$R" | J "(d.get('error') or (d['enabled'],d['user'],len(d['password'])))"
U=$(echo "$R" | J "d['user']"); PW=$(echo "$R" | J "d['password']")
cat /etc/ssh/sshd_config.d/bektos-sftp.conf | head -4; sshd -T -C user=$U,host=x,addr=127.0.0.1 | grep -E "^(forcecommand|permittty|allowtcpforwarding|authorizedkeysfile) "
echo "=== 3) parola ile sftp: dosya listele + yukle"
echo merhaba > /tmp/up.txt
sshpass -p "$PW" sftp $SO $U@127.0.0.1 <<S 2>&1 | tail -8
pwd
ls
put /tmp/up.txt public/up.txt
ls public
S
ls -l /srv/sites/wp.localhost/public/up.txt; curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/up.txt
echo "=== 4) kabuk ve tunel reddedilmeli"
sshpass -p "$PW" ssh $SO $U@127.0.0.1 id 2>&1 | head -2
timeout 10 sshpass -p "$PW" ssh $SO -N -L 9999:127.0.0.1:8443 -o ExitOnForwardFailure=yes $U@127.0.0.1 2>&1 | head -2; echo "tunel cikis: $?"
echo "=== 5) yanlis parola"
sshpass -p "yanlis" sftp $SO $U@127.0.0.1 </dev/null 2>&1 | tail -1
echo "=== 6) anahtar ile giris"
rm -f k k.pub; ssh-keygen -q -t ed25519 -N '' -f k
api -X POST -d "{\"key\":\"$(cat k.pub)\"}" $B/api/v1/sites/$ID/sftp/key | J "d.get('error') or ('has_key',d['has_key'])"
api -X POST -d '{"key":"command=\"id\" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"}' $B/api/v1/sites/$ID/sftp/key; echo
echo ls | sftp $SO -i k -o PasswordAuthentication=no -b - $U@127.0.0.1 2>&1 | tail -2
echo "=== 7) siteye kendi anahtarini ekleyemez (anahtar dizini root'un)"
ls -ld /etc/ssh/bektos-keys; ls -l /etc/ssh/bektos-keys/
echo "=== 8) parola yenile: eski parola calismamali"
NP=$(api -X POST -d '{}' $B/api/v1/sites/$ID/sftp/password | J "d['password']")
sshpass -p "$PW" sftp $SO $U@127.0.0.1 </dev/null 2>&1 | tail -1
echo pwd | sshpass -p "$NP" sftp $SO $U@127.0.0.1 2>&1 | tail -2
echo "=== 8b) site klasorune kilitle (chroot): /etc, /tmp gorunmez, oturum site klasorunde baslar"
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; fi; }
chk "$(api -X POST -d '{}' $B/api/v1/sites/$ID/sftp/chroot | J "d.get('error') or d['chroot']")" "True" "chroot acildi"
chk "$(sshd -T -C user=$U,host=x,addr=127.0.0.1 | grep -c '^chrootdirectory /srv/sites$')" "1" "sshd -T ChrootDirectory /srv/sites"
chk "$(echo pwd | sshpass -p "$NP" sftp $SO $U@127.0.0.1 2>&1 | grep -c 'Remote working directory: /wp.localhost$')" "1" "oturum /wp.localhost icinde basliyor"
for p in /etc/passwd /etc/caddy/sites /proc/1/cmdline /tmp; do
  OUT=$(echo "ls $p" | sshpass -p "$NP" sftp $SO $U@127.0.0.1 2>&1); chk "$(echo "$OUT" | grep -ciE 'not found|no such file|couldn.t')" "1" "$p gorunmuyor"
done
echo chroot-up > /tmp/up2.txt
echo "put /tmp/up2.txt public/up2.txt" | sshpass -p "$NP" sftp $SO $U@127.0.0.1 >/dev/null 2>&1
chk "$(curl -sk --resolve wp.localhost:443:127.0.0.1 https://wp.localhost/up2.txt)" "chroot-up" "yuklenen dosya siteden sunuluyor"
chk "$(stat -c %U /srv/sites/wp.localhost/public/up2.txt)" "$U" "dosya sahibi site kullanicisi"
OUT=$(printf 'cd ..\nls\n' | sshpass -p "$NP" sftp $SO $U@127.0.0.1 2>&1); echo "$OUT" | tail -4
OUT=$(echo "symlink /etc/passwd public/ln" | sshpass -p "$NP" sftp $SO $U@127.0.0.1 2>&1); chk "$(echo "$OUT" | grep -ciE 'permission denied|failure|not supported')" "1" "chroot icinde de baglanti olusturulamiyor"
chk "$(api -X DELETE $B/api/v1/sites/$ID/sftp/chroot | J "d.get('error') or d['chroot']")" "False" "kilit kaldirildi"
chk "$(echo pwd | sshpass -p "$NP" sftp $SO $U@127.0.0.1 2>&1 | grep -c 'Remote working directory: /srv/sites/wp.localhost$')" "1" "kilitsiz oturum gercek yolda"
chk "$(sshd -T -C user=$U,host=x,addr=127.0.0.1 | grep -c '^chrootdirectory none$')" "1" "sshd -T ChrootDirectory none"
rm -f /srv/sites/wp.localhost/public/up2.txt
echo "=== 9) kapat: giris olmaz, ayar silinir"
api -X DELETE $B/api/v1/sites/$ID/sftp | J "d.get('error') or d['enabled']"
ls /etc/ssh/sshd_config.d/ ; ls /etc/ssh/bektos-keys/
sshpass -p "$NP" sftp $SO $U@127.0.0.1 </dev/null 2>&1 | tail -1
sshpass -p "$NP" ssh -o PubkeyAuthentication=no $SO $U@127.0.0.1 id 2>&1 | tail -1
rm -f /srv/sites/wp.localhost/public/up.txt
