#!/usr/bin/env bash
# Konteyner içinde (test/deploy-container.sh); wp.localhost WordPress sitesi var sayılır. Çıktı: e2e-extradb.out
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
ID=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='wp.localhost')")
U=$B/api/v1/sites/$ID/db/extra
echo "=== 1) olustur"
R=$(api -X POST -d '{"name":"shop"}' $U); echo "$R" | J "(d.get('error') or (d['created']['db'],len(d['password'])))"
DB=$(echo "$R" | J "d['created']['db']"); PW=$(echo "$R" | J "d['password']")
echo "=== 2) ek kullanici: kendi DB'sinde tablo olusturur, ana DB'ye erisemez"
MAIN=${DB%%_*}
mysql -u "$DB" -p"$PW" "$DB" -e 'CREATE TABLE t(a int); INSERT INTO t VALUES (1); SELECT * FROM t;' 2>&1 | tail -2
mysql -u "$DB" -p"$PW" "$MAIN" -e 'SELECT 1' 2>&1 | head -1
echo "=== 3) parola sifirla: eski calismaz"
N=$(api -X POST -d '{}' $U/shop/password | J "d['password']")
mysql -u "$DB" -p"$PW" -e 'SELECT 1' 2>&1 | head -1; mysql -u "$DB" -p"$N" "$DB" -e 'SELECT 1' 2>&1 | tail -1
echo "=== 4) liste (parola yok)"; api $U | J "(d['dbs'][0]['name'],d['dbs'][0]['tables'],'password' in d)"
echo "=== 5) yedek: arsivde extra-shop.sql"
BN=$(api -X POST -d '{}' $B/api/v1/sites/$ID/backups | J "d.get('name')")
tar -tzf /var/backups/bektos/wp.localhost/$BN 2>/dev/null | grep extra- || echo "extra-*.sql YOK"
echo "=== 6) enjeksiyon adlari 400"
for n in 'a`;DROP DATABASE x;--' 'A' 'a_b' "$MAIN" ''; do printf '%s -> ' "$n"; api -o /dev/null -w '%{http_code}\n' -X POST -d "$(python3 -c "import json,sys;print(json.dumps({'name':sys.argv[1]}))" "$n")" $U; done
echo "=== 7) onaysiz silme 400, onayli silme"
api -o /dev/null -w '%{http_code}\n' -X DELETE $U/shop
api -X DELETE "$U/shop?confirm=shop" | J "d.get('error') or d['steps']"
mysql -N -e "SHOW DATABASES LIKE '$MAIN%'"
echo "=== 8) site silinince ek DB kalmaz"
api -X POST -d '{"name":"blog"}' $U >/dev/null
api -X DELETE "$B/api/v1/sites/$ID?confirm_domain=wp.localhost" -o /dev/null -w '%{http_code}\n'
mysql -N -e "SHOW DATABASES LIKE '$MAIN%'"; echo "(bos olmali)"
