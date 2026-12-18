#!/usr/bin/env bash
# Site kaynak limitleri (internal/api/ext.go limitsGet/limitsSet, internal/agent/limits.go): PHP-FPM pm.max_children ve MariaDB
# MAX_USER_CONNECTIONS gerçekten değişir mi, geçersiz değerler, statik site, müşteri rolü (yalnızca yönetici yükseltir), varsayılana dönüş.
# Konteyner içinde root olarak (test/deploy-container.sh sonrası). Kendi geçici WordPress sitesini (e2elimits.localhost) ve müşteri kullanıcısını açar/siler.
set -u
W=$(mktemp -d /tmp/e2elim.XXXXXX); cd "$W"
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
cli() { curl $CO -s -m 60 -b cc -c cc -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
D=e2elimits.localhost; DS=e2elimits-static.localhost; UN=e2elimits_musteri
PW="Lm-$(head -c 12 /dev/urandom | base64 | tr -dc 'A-Za-z0-9')-x9"
SID=""; SSID=""
ID="w$(printf '%s' "$D" | sha256sum | cut -c1-11)"
sid_of() { api $B/api/v1/sites | J "next((str(x['id']) for x in d if x['domain']=='$1'),'')"; }
uid_of() { api $B/api/v1/users | J "next((str(x['id']) for x in d if x['username']=='$1'),'')"; }
# site silme alan adı onayı ister (internal/api/api.go deleteSite: ?confirm_domain=)
delsite() { api -X DELETE "$B/api/v1/sites/$1?confirm_domain=$2" >/dev/null; }
cleanup() {
  i=$(uid_of $UN); [ -n "$i" ] && api -X DELETE $B/api/v1/users/$i >/dev/null
  for d in $D $DS; do i=$(sid_of $d); [ -n "$i" ] && delsite $i $d; done
  cd /tmp; rm -rf "$W"
}
trap cleanup EXIT
cleanup_prev() { i=$(uid_of $UN); [ -n "$i" ] && api -X DELETE $B/api/v1/users/$i >/dev/null
  for d in $D $DS; do i=$(sid_of $d); [ -n "$i" ] && delsite $i $d; done; }
cleanup_prev
pool() { ls /etc/php/*/fpm/pool.d/$ID.conf /etc/php-fpm.d/$ID.conf 2>/dev/null | head -1; }   # Debian/Ubuntu | RHEL ailesi
conf_mc() { grep -E '^pm\.max_children' "$(pool)" | grep -oE '[0-9]+'; }
dbconn() { mysql -N -e "SELECT max_user_connections FROM mysql.user WHERE User='$ID' AND Host='localhost'" 2>/dev/null; }
LU() { api $B/api/v1/sites/$SID/limits; }

echo "=== geçici WordPress sitesi"
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"wordpress\",\"admin_email\":\"a@b.com\"}" $B/api/v1/sites)
SID=$(echo "$R" | J "d['site']['id']" 2>/dev/null)
ok "site kuruldu" "$([ -n "$SID" ] && echo ok)" ok
[ -z "$SID" ] && { echo "FAIL site kurulamadı: $R"; echo "SONUÇ: FAIL"; exit 1; }
ok "havuz dosyası var" "$([ -n "$(pool)" ] && echo ok)" ok

echo "=== varsayılanlar (geri yüklemek için kaydedilir)"
LU > l0.json
ok "tür wordpress" "$(J "d['kind']" < l0.json)" wordpress
MC0=$(J "d['max_children']" < l0.json); DB0=$(J "d.get('db_connections',0)" < l0.json)
ok "max_children dosyayla aynı" "$MC0" "$(conf_mc)"
ok "max_children 1-64 aralığında" "$(python3 -c "print('ok' if 1<=$MC0<=64 else 'disarida')")" ok

echo "=== ayarla: max_children 7, db_connections 13"
R=$(api -X PUT -d '{"max_children":7,"db_connections":13}' $B/api/v1/sites/$SID/limits)
ok "PUT yanıtı max_children" "$(echo "$R" | J "d.get('error') or d['max_children']")" 7
ok "havuz dosyası pm.max_children = 7" "$(conf_mc)" 7
ok "GET max_children 7" "$(LU | J "d['max_children']")" 7
ok "GET db_connections 13" "$(LU | J "d['db_connections']")" 13
ok "MariaDB MAX_USER_CONNECTIONS 13" "$(dbconn)" 13
ok "havuz yapılandırması geçerli" "$(for f in /usr/sbin/php-fpm[0-9]* /usr/sbin/php-fpm; do [ -x "$f" ] || continue; $f -t >/dev/null 2>&1 || echo bad; done | head -1)" ""
echo "=== yalnız max_children (0 = değişmez)"
api -X PUT -d '{"max_children":9}' $B/api/v1/sites/$SID/limits >/dev/null
ok "max_children 9" "$(conf_mc)" 9
ok "db_connections 13 kaldı" "$(dbconn)" 13

echo "=== geçersiz değerler reddedilir, dosya değişmez"
for p in '{"max_children":65}' '{"max_children":-1}' '{"db_connections":201}' '{"db_connections":-5}' '{"memory_mb":127}' '{"cpu_percent":9}' '{"io_weight":10001}' '{"max_children":"x"}' 'bozuk'; do
  ok "reddedildi $p" "$(api -o /dev/null -w '%{http_code}' -X PUT -d "$p" $B/api/v1/sites/$SID/limits)" 400
done
ok "geçersiz sonrası max_children 9" "$(conf_mc)" 9
ok "geçersiz sonrası db_connections 13" "$(dbconn)" 13
ok "olmayan site GET 404" "$(api -o /dev/null -w '%{http_code}' $B/api/v1/sites/99999999/limits)" 404
ok "olmayan site PUT 404" "$(api -o /dev/null -w '%{http_code}' -X PUT -d '{"max_children":3}' $B/api/v1/sites/99999999/limits)" 404
ok "oturumsuz 401" "$(curl $CO -s -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/limits)" 401

echo "=== müşteri rolü: kendi limitini okuyabilir, yükseltemez"
UID1=$(api -X POST -d "{\"username\":\"$UN\",\"password\":\"$PW\",\"role\":\"client\",\"sites\":[$SID]}" $B/api/v1/users | J "d.get('error') or d['id']")
ok "müşteri oluştu" "$(echo "$UID1" | grep -qE '^[0-9]+$' && echo ok)" ok
ok "müşteri girişi" "$(curl $CO -s -c cc -H "$H" -d "{\"username\":\"$UN\",\"password\":\"$PW\"}" $B/api/v1/login | J "d.get('role')")" client
ok "müşteri PUT 403" "$(cli -o /dev/null -w '%{http_code}' -X PUT -d '{"max_children":64,"db_connections":200}' $B/api/v1/sites/$SID/limits)" 403
ok "müşteri PUT sonrası max_children 9" "$(conf_mc)" 9
ok "müşteri PUT sonrası db_connections 13" "$(dbconn)" 13
ok "müşteri kendi sitesini okur" "$(cli $B/api/v1/sites/$SID/limits | J "d['max_children']")" 9
api -X PUT -d '{"sites":[]}' $B/api/v1/users/$UID1/sites >/dev/null
ok "atamasız müşteri GET 403" "$(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/limits)" 403

echo "=== statik site için sınır ayarlanamaz"
SSID=$(api -X POST -d "{\"domain\":\"$DS\",\"kind\":\"static\"}" $B/api/v1/sites | J "d['site']['id']" 2>/dev/null)
ok "statik site kuruldu" "$([ -n "$SSID" ] && echo ok)" ok
ok "statik GET 400" "$(api -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SSID/limits)" 400
ok "statik PUT 400" "$(api -o /dev/null -w '%{http_code}' -X PUT -d '{"max_children":3}' $B/api/v1/sites/$SSID/limits)" 400

echo "=== varsayılanlara dön"
api -X PUT -d "{\"max_children\":$MC0,\"db_connections\":$([ "${DB0:-0}" -gt 0 ] && echo $DB0 || echo 200)}" $B/api/v1/sites/$SID/limits >/dev/null
ok "max_children varsayılan" "$(conf_mc)" "$MC0"
ok "GET varsayılan" "$(LU | J "d['max_children']")" "$MC0"

echo "=== temizlik: site silinince havuz dosyası gider"
delsite $SID $D
ok "havuz dosyası silindi" "$([ -z "$(pool)" ] && echo ok)" ok
ok "silinen site limits 404" "$(api -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/limits)" 404
delsite $SSID $DS
echo "SONUÇ: $([ $FAIL = 0 ] && echo PASS || echo "FAIL ($FAIL)")"
exit $FAIL
