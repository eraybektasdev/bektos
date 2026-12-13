#!/usr/bin/env bash
# API anahtarı sınırları: son kullanma, IP/CIDR kısıtı, izin matrisi (özel token) ve PATCH. Konteynerde gerçek panelle
# (Caddy -> paneld -trust-proxy) çalıştırılır; e2e-tokensite.sh kalıbı. Önce: test/deploy-container.sh both
set -u
T0=$(date -u +%s)
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
rm -f cj
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
code() { curl $CO -s -m 60 -o /dev/null -w '%{http_code}' "$@"; }
# önceki (yarım kalmış) çalıştırmalardan artan e2e-t2* anahtarları temizle
sweep() { for i in $(api $B/api/v1/tokens | J "' '.join(str(t['id']) for t in d if t['name'].startswith('e2e-t2'))"); do api -X DELETE $B/api/v1/tokens/$i >/dev/null; done; }
sweep
mk() { # gövde -> "token id" (alt kabukta çalışır; temizlik adla yapılır)
  R=$(api -X POST -d "$1" $B/api/v1/tokens)
  T=$(echo "$R" | J "d.get('token','')"); I=$(echo "$R" | J "d.get('info',{}).get('id','')")
  echo "$T $I"
}
SOON=$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ)

echo "=== gecersiz girdiler 400"
for body in '{"name":"x","scope":"read","expires_at":"2020-01-01T00:00:00Z"}' '{"name":"x","scope":"read","expires_at":"yarin"}' \
  '{"name":"x","scope":"read","allowed_ips":["0.0.0.0/0"]}' '{"name":"x","scope":"read","allowed_ips":["::/0"]}' '{"name":"x","scope":"read","allowed_ips":["abc"]}' \
  '{"name":"x","scope":"custom","perms":{"users":"write"}}' '{"name":"x","scope":"custom","perms":{"sites":"none"}}'; do
  ok "400: $body" "$(code -X POST -b cj -H "$H" -H 'X-Requested-With: x' -d "$body" $B/api/v1/tokens)" 400
done

echo "=== kaynak matrisi katalogu"
ok "resources 10 kaynak" "$(api $B/api/v1/tokens/resources | J "len(d['resources'])")" 10
ok "client_ip dolu" "$(api $B/api/v1/tokens/resources | J "'ok' if d['client_ip'] else d")" ok

echo "=== ozel token: matris + IP (yerel adres) + son kullanma"
read TK TID <<<"$(mk "{\"name\":\"e2e-t2\",\"scope\":\"custom\",\"perms\":{\"sites\":\"read\",\"server\":\"read\",\"files\":\"none\"},\"allowed_ips\":[\"127.0.0.0/8\"],\"expires_at\":\"$SOON\"}")"
tk() { curl $CO -s -m 60 -H "Authorization: Bearer $TK" -H "$H" "$@"; }
ok "token olustu" "$([ -n "$TK" ] && echo ok)" ok
ok "liste: IP + sure + gizli yok" "$(api $B/api/v1/tokens | J "'ok' if any(t['id']==$TID and t['allowed_ips']==['127.0.0.0/8'] and t['expires_at'] and not t.get('expired') for t in d) and '$TK' not in json.dumps(d) else d")" ok
ok "izinli IP + okuma" "$(code -H "Authorization: Bearer $TK" $B/api/v1/sites)" 200
ok "matris: files yok -> 403" "$(code -H "Authorization: Bearer $TK" $B/api/v1/sites/1/files)" 403
ok "matris: sites yazma yok -> 403" "$(code -X POST -H "Authorization: Bearer $TK" -H "$H" -d '{"domain":"x.localhost","kind":"static"}' $B/api/v1/sites)" 403
ok "token kendini PATCH edemez" "$(code -X PATCH -H "Authorization: Bearer $TK" -H "$H" -d '{"allowed_ips":[],"expires_at":""}' $B/api/v1/tokens/$TID)" 403
ok "token resources goremez" "$(code -H "Authorization: Bearer $TK" $B/api/v1/tokens/resources)" 403
ok "matris PATCH (files okuma)" "$(api -X PATCH -d '{"perms":{"sites":"read","files":"read"}}' $B/api/v1/tokens/$TID | J "sorted(d['perms'].items())")" "[('files', 'read'), ('sites', 'read')]"
ok "matris degisti: files artik 200/404 (403 degil)" "$([ "$(code -H "Authorization: Bearer $TK" $B/api/v1/sites/1/files)" != 403 ] && echo ok)" ok

echo "=== IP kisiti: izinsiz adres"
read TK2 TID2 <<<"$(mk '{"name":"e2e-t2-ip","scope":"full","allowed_ips":["203.0.113.9"]}')"
ok "yanlis IP -> 403" "$(code -H "Authorization: Bearer $TK2" $B/api/v1/sites)" 403
ok "X-Forwarded-For sahteciligi (Caddy ezer) -> 403" "$(code -H "X-Forwarded-For: 203.0.113.9" -H "Authorization: Bearer $TK2" $B/api/v1/sites)" 403
ok "acik uc (me) de 403" "$(code -H "Authorization: Bearer $TK2" $B/api/v1/me)" 403
ok "403 govdesi IP mesaji" "$(curl $CO -s -H "Authorization: Bearer $TK2" $B/api/v1/sites | J "'ok' if 'IP' in d['error'] else d")" ok
ok "PATCH bozuk IP 400" "$(code -X PATCH -b cj -H "$H" -H 'X-Requested-With: x' -d '{"allowed_ips":["bozuk"]}' $B/api/v1/tokens/$TID2)" 400
ok "bozuk PATCH kisiti gevsetmedi" "$(code -H "Authorization: Bearer $TK2" $B/api/v1/sites)" 403
api -X PATCH -d '{"allowed_ips":["127.0.0.1","203.0.113.9/32"]}' $B/api/v1/tokens/$TID2 >/dev/null
ok "PATCH ile adres eklendi -> 200" "$(code -H "Authorization: Bearer $TK2" $B/api/v1/sites)" 200
api -X PATCH -d '{"allowed_ips":[]}' $B/api/v1/tokens/$TID2 >/dev/null
ok "kisit kaldirildi -> 200" "$(code -H "Authorization: Bearer $TK2" $B/api/v1/sites)" 200

echo "=== son kullanma: gercek sure dolumu"
EXP=$(date -u -d '+4 seconds' +%Y-%m-%dT%H:%M:%SZ)
read TK3 TID3 <<<"$(mk "{\"name\":\"e2e-t2-exp\",\"scope\":\"read\",\"expires_at\":\"$EXP\"}")"
ok "dolmadan once 200" "$(code -H "Authorization: Bearer $TK3" $B/api/v1/sites)" 200
sleep 6
ok "dolunca 401" "$(code -H "Authorization: Bearer $TK3" $B/api/v1/sites)" 401
ok "dolunca yazma da 401" "$(code -X POST -H "Authorization: Bearer $TK3" -H "$H" -d '{}' $B/api/v1/sites)" 401
ok "liste expired:true" "$(api $B/api/v1/tokens | J "'ok' if any(t['id']==$TID3 and t.get('expired') for t in d) else d")" ok
ok "gecmis tarihle PATCH 400" "$(code -X PATCH -b cj -H "$H" -H 'X-Requested-With: x' -d '{"expires_at":"2020-01-01T00:00:00Z"}' $B/api/v1/tokens/$TID3)" 400
ok "hala 401" "$(code -H "Authorization: Bearer $TK3" $B/api/v1/sites)" 401
api -X PATCH -d "{\"expires_at\":\"$SOON\"}" $B/api/v1/tokens/$TID3 >/dev/null
ok "uzatinca 200" "$(code -H "Authorization: Bearer $TK3" $B/api/v1/sites)" 200
api -X PATCH -d '{"expires_at":""}' $B/api/v1/tokens/$TID3 >/dev/null
ok "sure kaldirilinca expires_at yok" "$(api $B/api/v1/tokens | J "'ok' if any(t['id']==$TID3 and 'expires_at' not in t for t in d) else d")" ok

echo "=== site kisiti ile birlikte (VE)"
WP=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='wp.localhost'), 0)")
AP=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='app.localhost'), 0)")
if [ "$WP" != 0 ] && [ "$AP" != 0 ]; then
  read TK4 TID4 <<<"$(mk "{\"name\":\"e2e-t2-site\",\"scope\":\"full\",\"sites\":[$WP],\"allowed_ips\":[\"127.0.0.0/8\"],\"expires_at\":\"$SOON\"}")"
  ok "izinli site 200" "$(code -H "Authorization: Bearer $TK4" $B/api/v1/sites/$WP/backups)" 200
  ok "baska site 403" "$(code -H "Authorization: Bearer $TK4" $B/api/v1/sites/$AP/backups)" 403
  ok "sistem 403" "$(code -H "Authorization: Bearer $TK4" $B/api/v1/system/usage)" 403
else echo "ATLA site kisiti (wp.localhost/app.localhost yok)"; fi

echo "=== denetim kaydi"
ok "token.auth.failed IP ile" "$(api "$B/api/v1/audit?action=token.auth.failed&per_page=20" | J "'ok' if d['items'] and all(i['ip'] for i in d['items']) else d")" ok
ok "ayni ret tekrarlanmaz (bu kosuda en fazla 1 kayit)" "$(api "$B/api/v1/audit?action=token.auth.failed&actor=token:e2e-t2-ip&per_page=50" | J "(lambda n: 'ok' if n<=1 else n)(sum(1 for i in d['items'] if __import__('datetime').datetime.now(__import__('datetime').timezone.utc)-__import__('datetime').datetime.fromisoformat(i['at'].replace('Z','+00:00'))<__import__('datetime').timedelta(seconds=$(( $(date -u +%s) - T0 + 2 )))))")" ok
ok "token.update kaydi" "$(api "$B/api/v1/audit?action=token.update&per_page=5" | J "'ok' if d['items'] else d")" ok

echo "=== arayuz paketinde API anahtarlari ekrani"
ok "ui paketi" "$(curl $CO -s $B/ | grep -o '_next/static/[^"]*\.js' | sort -u | while read f; do curl $CO -s $B/$f; done | grep -c 'API anahtarlar' | python3 -c "import sys;print('ok' if int(sys.stdin.read())>0 else 'yok')")" ok

echo "=== temizlik"
sweep
ok "iptal sonrasi 401" "$(code -H "Authorization: Bearer $TK" $B/api/v1/sites)" 401
echo "BITTI: $FAIL basarisiz"
exit $FAIL
