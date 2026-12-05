#!/usr/bin/env bash
# Konteyner içinde: fakes3 127.0.0.1:9000'de çalışmalı (bkz. docs/backup.md). wp.localhost = site 1.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 900 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
S3=/tmp/s3data/bkt
cfg() { echo "{\"endpoint\":\"http://127.0.0.1:9000\",\"region\":\"us-east-1\",\"bucket\":\"bkt\",\"prefix\":\"$1\",\"access_key\":\"$2\",\"secret_key\":\"s3cr3t-KEY\",\"passphrase\":\"$3\",\"keep\":$4}"; }

echo "=== 1) yanlis anahtar: kaydedilmemeli"
api -X PUT -d "$(cfg p wrongkey '' 3)" $B/api/v1/remote; echo
api $B/api/v1/remote; echo
echo "=== 2) dogru anahtar, sifreli, keep=2"
api -X PUT -d "$(cfg srv testkey 'long passphrase 123' 2)" $B/api/v1/remote; echo
echo "--- gizli anahtar diskte root-only, API'de yok"
stat -c '%a %U' /etc/bektos/remote.json; api $B/api/v1/remote | grep -c s3cr3t || true
echo "=== 3) yedek al -> uzaga gitmeli"
R=$(api -X POST -d '{}' $B/api/v1/sites/1/backups); echo "$R"
NAME=$(echo "$R" | python3 -c 'import sys,json;print(json.load(sys.stdin)["name"])')
find $S3 -type f | head
echo "--- sifreli: duz metin yok (SQL basligi / gzip magic aranir)"
F=$(find $S3 -name "$NAME.enc" | head -1); head -c 8 "$F"; echo; (zcat "$F" 2>/dev/null | head -c 20) || true; grep -ac "CREATE TABLE" "$F" || true
echo "=== 4) yerel arsivi sil, sadece uzaktan geri yukle"
rm -f /var/backups/bektos/wp.localhost/$NAME
api $B/api/v1/sites/1/backups | python3 -c 'import sys,json;[print(b["name"],b["local"],b["remote"]) for b in json.load(sys.stdin)]'
api -X POST -d '{"confirm_domain":"wp.localhost"}' $B/api/v1/sites/1/backups/$NAME/restore | cut -c1-400; echo
echo "=== 5) keep=2 budama: 3 yedek daha"
for i in 1 2 3; do sleep 1; api -X POST -d '{}' $B/api/v1/sites/1/backups >/dev/null; done
find $S3 -type f | wc -l
echo "=== 6) silme hem yerel hem uzak"
N2=$(api $B/api/v1/sites/1/backups | python3 -c 'import sys,json;print(json.load(sys.stdin)[0]["name"])')
api -X DELETE $B/api/v1/sites/1/backups/$N2; echo
find $S3 -type f | wc -l
echo "=== 7) uzak servis kapaliyken yerel liste ve yedek calismali"
pkill fakes3; sleep 1
api $B/api/v1/sites/1/backups | python3 -c 'import sys,json;print(len(json.load(sys.stdin)),"yedek listelendi")'
api -X POST -d '{}' $B/api/v1/sites/1/backups | python3 -c 'import sys,json;d=json.load(sys.stdin);print("remote:",d["remote"],"| hata:",d["remote_error"][:100])'
echo "=== 8) token ile ayar degistirme reddedilmeli"
TOK=$(api -X POST -d '{"name":"e2e","scope":"full"}' $B/api/v1/tokens | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
curl $CO -s -H "Authorization: Bearer $TOK" -H "$H" -X PUT -d "$(cfg evil testkey '' 3)" $B/api/v1/remote; echo
curl $CO -s -H "Authorization: Bearer $TOK" $B/api/v1/remote | cut -c1-120; echo
echo "=== 9) kapat"
api -X DELETE $B/api/v1/remote; echo; ls /etc/bektos/remote.json 2>&1 | tail -1
