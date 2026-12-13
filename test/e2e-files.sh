#!/usr/bin/env bash
# Konteyner içinde (wp.localhost = site 1, 2FA kapalı).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
P=/srv/sites/wp.localhost/public; ID=$(stat -c %U $P)
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
SID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
F=$B/api/v1/sites/$SID/files
echo "--- kok liste (wp-config.php gorunmemeli)"; api "$F?path=/" | python3 -c 'import sys,json;d=json.load(sys.stdin);print([e["name"]+":"+e["type"] for e in d["entries"]])'
echo "--- yaz (UTF-8, yeni satir) + oku"
api -X PUT -d "{\"path\":\"/merhaba.txt\",\"data\":\"$(printf 'içerik ğüşiöç\n' | base64 -w0)\"}" $F/content; echo
api "$F/content?path=/merhaba.txt" | od -c | head -3
echo "sahip: $(stat -c '%U:%G %a' $P/merhaba.txt) (site kullanicisi bekleniyor)  gecici dosya kaldi mi: $(ls $P | grep -c bektos-new)"
echo "web'den: $(curl --resolve wp.localhost:443:127.0.0.1 -sk -o /dev/null -w '%{http_code}' https://wp.localhost/merhaba.txt) (200 beklenir: caddy okuyabiliyor)"
echo "--- ikili dosya roundtrip (bayt farki 0 beklenir)"
head -c 100000 /dev/urandom > /tmp/rnd.bin
printf '{"path":"/rnd.bin","data":"%s"}' "$(base64 -w0 /tmp/rnd.bin)" > /tmp/rnd.json
api -X PUT --data-binary @/tmp/rnd.json $F/content; echo
api "$F/content?path=/rnd.bin" -o /tmp/rnd.out; cmp /tmp/rnd.bin /tmp/rnd.out && echo "ayni"
echo "--- indirme basliklari"; api -D- -o /dev/null "$F/content?path=/merhaba.txt" | grep -iE '^(content-type|content-disposition|x-content-type|content-security)'
echo "--- klasor / ad degistir / sil (DELETE artik cop kutusuna tasir; kalici silme: permanent=1)"
api -X POST -d '{"path":"/yeni-klasor"}' $F/mkdir; echo
api -X POST -d '{"path":"/merhaba.txt","to":"/yeni-klasor/selam.txt"}' $F/rename; echo
api "$F?path=/yeni-klasor" | head -c 200; echo
api -X POST -d '{"path":"/rnd.bin","to":"/yeni-klasor/selam.txt"}' $F/rename; echo "(hedef var hatasi beklenir)"
api -X DELETE "$F?path=/yeni-klasor"; echo; ls $P/yeni-klasor 2>&1 | head -1; echo "cop kutusunda: $(ls $P/../.trash | wc -l) oge (1 beklenir)"
api -X DELETE "$F?path=/rnd.bin&permanent=1"; echo
echo "--- SALDIRI: wp-config + traversal + symlink"
for p in /wp-config.php //./wp-config.php /../../../etc/passwd /../../etc/shadow; do printf '%s -> ' "$p"; api "$F/content?path=$p"; echo; done
runuser -u $ID -- ln -s /etc/passwd $P/pw-link; runuser -u $ID -- ln -s /etc $P/etc-link; runuser -u $ID -- ln -s $P/wp-config.php $P/cfg-link
for p in /pw-link /etc-link/passwd /cfg-link; do printf '%s -> ' "$p"; api "$F/content?path=$p"; echo; done
printf 'etc-link listele -> '; api "$F?path=/etc-link"; echo
printf 'etc-link icine yaz -> '; api -X PUT -d '{"path":"/etc-link/pwned.txt","data":"eA=="}' $F/content; echo "  ($(ls /etc/pwned.txt 2>&1 | head -c 50))"
printf 'wp-config yaz -> '; api -X PUT -d '{"path":"/wp-config.php","data":"eA=="}' $F/content; echo
printf 'wp-config sil -> '; api -X DELETE "$F?path=/wp-config.php"; echo
printf 'kok sil -> '; api -X DELETE "$F?path=/"; echo
printf 'link silme (hedef kalmali) -> '; api -X DELETE "$F?path=/pw-link&permanent=1"; echo "  /etc/passwd var mi: $(ls /etc/passwd)"
api -X DELETE "$F?path=/etc-link&permanent=1" >/dev/null; api -X DELETE "$F?path=/cfg-link&permanent=1" >/dev/null
api -X DELETE "$F/trash?confirm_domain=wp.localhost" >/dev/null   # cop kutusunu bosalt
echo "wp-config bozulmadi mi: $(head -c 5 $P/wp-config.php)  sistem: $(curl --resolve wp.localhost:443:127.0.0.1 -sk -o /dev/null -w '%{http_code}' https://wp.localhost/)"
echo "--- denetim"; api $B/api/v1/audit | python3 -c 'import sys,json;[print(e["action"],e["detail"]) for e in json.load(sys.stdin)[:8]]'
