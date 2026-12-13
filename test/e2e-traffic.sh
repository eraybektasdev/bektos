#!/usr/bin/env bash
# Site trafik istatistikleri (docs/trafik.md): Caddy erişim günlüğü -> GET /sites/{id}/traffic, /traffic/sites; müşteri rolü erişim kontrolü.
# Konteyner içinde root olarak (test/e2e-all.sh). Kendi geçici statik sitesini ve iki müşteri kullanıcısını açar; sonunda hepsini siler
# ve gerekirse "WordPress giriş koruması"nı (erişim günlüğü) eski haline getirir. "Başkasının sitesi" için app.localhost okunur;
# yoksa ikinci bir geçici statik site (e2etr2.localhost) açılıp silinir.
set -u
W=$(mktemp -d /tmp/e2etr.XXXXXX); cd "$W"
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
cli() { curl $CO -s -m 60 -b cc -c cc -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
D=e2etr.localhost; D2=e2etr2.localhost; U1=e2etr_musteri1; U2=e2etr_musteri2
PW="Tr-$(head -c 12 /dev/urandom | base64 | tr -dc 'A-Za-z0-9')-x9"
WPLOG_WAS=""; SID=""; UID1=""; UID2=""
ip() { curl -sk -o /dev/null -w '%{http_code}' --resolve $D:443:127.0.0.1 "$@"; }
sid_of() { api $B/api/v1/sites | J "next((str(x['id']) for x in d if x['domain']=='$1'),'')"; }
uid_of() { api $B/api/v1/users | J "next((str(x['id']) for x in d if x['username']=='$1'),'')"; }
cleanup() {
  for u in $U1 $U2; do i=$(uid_of $u); [ -n "$i" ] && api -X DELETE $B/api/v1/users/$i >/dev/null; done
  for d in $D $D2; do i=$(sid_of $d); [ -n "$i" ] && api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$d" >/dev/null; done
  if [ "$WPLOG_WAS" = "False" ]; then api -X POST -d '{"enabled":false}' $B/api/v1/firewall/wplogin >/dev/null; fi
  cd /tmp; rm -rf "$W"
}
trap cleanup EXIT
# önceki yarım kalmış çalıştırmadan artanlar
for u in $U1 $U2; do i=$(uid_of $u); [ -n "$i" ] && api -X DELETE $B/api/v1/users/$i >/dev/null; done
for d in $D $D2; do i=$(sid_of $d); [ -n "$i" ] && api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$d" >/dev/null; done

echo "=== erişim günlüğünü aç (gerekirse)"
WPLOG_WAS=$(api $B/api/v1/firewall | J "d.get('wp_login_protection')")
if [ "$WPLOG_WAS" != "True" ]; then
  ok "wplogin açıldı" "$(api -X POST -d '{"enabled":true}' $B/api/v1/firewall/wplogin | J "d.get('error') or d['wp_login_protection']")" True
fi

echo "=== kendi statik sitemi kur (günlük açıldıktan SONRA, vhost günlüğe yazsın)"
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"static\"}" $B/api/v1/sites)
SID=$(echo "$R" | J "d['site']['id']" 2>/dev/null)
ok "site kuruldu" "$([ -n "$SID" ] && echo ok)" ok
[ -z "$SID" ] && { echo "FAIL site kurulamadı: $R"; echo "SONUÇ: FAIL"; exit 1; }
put() { api -X PUT -d "{\"path\":\"$1\",\"data\":\"$(head -c $2 /dev/zero | tr '\0' 'x' | base64 -w0)\"}" $B/api/v1/sites/$SID/files/content | J "d.get('error') or 'ok'"; }
ok "a.txt yazıldı" "$(put /a.txt 1000)" ok
ok "b.txt yazıldı" "$(put /b.txt 500)" ok
ok "a.txt 1000 bayt" "$(curl -sk --resolve $D:443:127.0.0.1 https://$D/a.txt | wc -c)" 1000

echo "=== denetim: başlangıçta bu siteye ait istek sayısı"
# Yukarıdaki üç doğrulama isteği de günlüğe girdi; taban değeri bekleyip okuyarak saymak yerine, tüm bilinen istekleri toplam beklentisine kat.
# Baz: 1 (a.txt kontrolü). Bu noktadan sonra: a.txt x5 (2'si sorgulu), b.txt x3, yok.txt x2 (404).
sleep 2
for q in "" "" "" "?token=GIZLI123" "?x=1&token=GIZLI123"; do ip -o /dev/null "https://$D/a.txt$q" >/dev/null; done
for i in 1 2 3; do ip "https://$D/b.txt" >/dev/null; done
for i in 1 2; do ip "https://$D/yok-$i.txt" >/dev/null; done
ok "404 yanıtı" "$(ip https://$D/yok-3.txt)" 404
# toplam: 1 (ilk a.txt) + 5 + 3 + 2 + 1 (yok-3) = 12 istek; 2xx: 1+5+3 = 9; 4xx: 3
# panelin kendi uptime yoklaması (UA bektOS-uptime) artık sayılmaz (trafficx.go); sayım tam 12 olmalı
EXP_REQ=12; EXP_2XX=9; EXP_4XX=3; EXP_BYTES_MIN=$((6*1000 + 3*500))
sleep 2

echo "=== API toplamları günlükle eşleşene dek bekle (toplama en çok dakikada bir)"
GOT=0
for n in $(seq 1 24); do
  api "$B/api/v1/sites/$SID/traffic?days=7" > t7.json
  GOT=$(J "d['totals']['requests']" < t7.json 2>/dev/null || echo 0)
  [ "$GOT" -ge "$EXP_REQ" ] 2>/dev/null && break
  sleep 10
done
api "$B/api/v1/sites/$SID/traffic?days=7" > t7.json; GOT=$(J "d['totals']['requests']" < t7.json 2>/dev/null || echo 0)
ok "enabled (günlük açık)" "$(J "d['enabled']" < t7.json)" True
ok "istek sayısı" "$GOT" $EXP_REQ
ok "2xx" "$(J "d['totals']['s2xx']" < t7.json)" $EXP_2XX
ok "4xx" "$(J "d['totals']['s4xx']" < t7.json)" $EXP_4XX
ok "5xx" "$(J "d['totals']['s5xx']" < t7.json)" 0
ok "bayt >= gövde toplamı (6x1000 + 3x500)" "$(J "'ok' if d['totals']['bytes']>=$EXP_BYTES_MIN and d['totals']['bytes']<$EXP_BYTES_MIN+4096 else d['totals']['bytes']" < t7.json)" ok
ok "seri 7 gün, bugün = toplam" "$(J "'ok' if len(d['series'])==7 and d['series'][-1]['requests']==$EXP_REQ and d['series'][-1]['day']==__import__('datetime').datetime.utcnow().strftime('%Y-%m-%d') else d['series']" < t7.json)" ok
ok "top_paths /a.txt = 6 (sorgu dizgesi atıldı)" "$(J "next((p['requests'] for p in d['top_paths'] if p['path']=='/a.txt'),None)" < t7.json)" 6
ok "top_paths /b.txt = 3" "$(J "next((p['requests'] for p in d['top_paths'] if p['path']=='/b.txt'),None)" < t7.json)" 3
ok "top_paths /a.txt baytı" "$(J "next((p['bytes'] for p in d['top_paths'] if p['path']=='/a.txt'),None)" < t7.json)" 6000
ok "sorgu dizgesi/jeton yanıtta yok" "$(grep -c 'GIZLI123\|token=' t7.json)" 0
ok "yanıtta IP/User-Agent alanı yok" "$(J "'ok' if not any(k in json.dumps(d).lower() for k in ('user-agent','remote_ip','client_ip','curl/')) else 'sizdi'" < t7.json)" ok
ok "days=30 -> 30 günlük seri, aynı toplam" "$(api "$B/api/v1/sites/$SID/traffic?days=30" | J "(len(d['series']),d['totals']['requests'])")" "(30, $EXP_REQ)"
ok "days=5 geçersiz -> 7" "$(api "$B/api/v1/sites/$SID/traffic?days=5" | J "(d['days'],len(d['series']))")" "(7, 7)"
ok "olmayan site 404" "$(api -o /dev/null -w '%{http_code}' $B/api/v1/sites/99999999/traffic)" 404
ok "oturumsuz 401" "$(curl $CO -s -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/traffic)" 401

echo "=== tüm siteler özeti (yönetici)"
api "$B/api/v1/traffic/sites?days=7" > ts.json
ok "özette bu site doğru sayıyla" "$(J "next((x['requests'] for x in d['sites'] if x['domain']=='$D'),None)" < ts.json)" $EXP_REQ
ok "özet en çok istek alan önce" "$(J "'ok' if [x['requests'] for x in d['sites']]==sorted([x['requests'] for x in d['sites']],reverse=True) else 'sirasiz'" < ts.json)" ok
ok "days=7 karşılaştırma alanı dolu" "$(J "'ok' if d['compare'] and all(x.get('cmp_requests') is not None for x in d['sites']) else d['compare']" < ts.json)" ok
ok "days=90 karşılaştırma null" "$(api "$B/api/v1/traffic/sites?days=90" | J "(d['compare'], all(x['cmp_requests'] is None and x['prev_requests'] is None for x in d['sites']))")" "(None, True)"

echo "=== müşteri rolü erişimi"
APP=$(sid_of app.localhost)
if [ -z "$APP" ]; then
  APP=$(api -X POST -d "{\"domain\":\"$D2\",\"kind\":\"static\"}" $B/api/v1/sites | J "d['site']['id']" 2>/dev/null)
fi
ok "başkasının sitesi (app.localhost ya da geçici) var" "$([ -n "$APP" ] && echo ok)" ok
[ -z "$APP" ] && { echo "SONUÇ: FAIL (başkasının sitesi yok)"; exit 1; }
mkuser() { api -X POST -d "{\"username\":\"$1\",\"password\":\"$PW\",\"role\":\"client\",\"sites\":[$2]}" $B/api/v1/users | J "d.get('error') or d['id']"; }
UID1=$(mkuser $U1 $SID); UID2=$(mkuser $U2 $APP)
ok "müşteri 1 oluştu" "$(echo "$UID1" | grep -qE '^[0-9]+$' && echo ok)" ok
ok "müşteri 2 oluştu" "$(echo "$UID2" | grep -qE '^[0-9]+$' && echo ok)" ok
ok "müşteri 1 girişi" "$(curl $CO -s -c cc -H "$H" -d "{\"username\":\"$U1\",\"password\":\"$PW\"}" $B/api/v1/login | J "d.get('role')")" client
ok "müşteri kendi sitesi 200 + aynı sayı" "$(cli $B/api/v1/sites/$SID/traffic | J "d['totals']['requests']")" $EXP_REQ
ok "müşteri başkasının sitesi 403" "$(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$APP/traffic)" 403
ok "müşteri özeti yalnız kendi siteleri" "$(cli "$B/api/v1/traffic/sites" | J "[x['domain'] for x in d['sites']]")" "['$D']"
ok "müşteri sunucu geneli /traffic 403" "$(cli -o /dev/null -w '%{http_code}' $B/api/v1/traffic)" 403
curl $CO -s -c cc2 -H "$H" -d "{\"username\":\"$U2\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "müşteri 2 benim sitemi göremez 403" "$(curl $CO -s -b cc2 -H "$H" -H 'X-Requested-With: x' -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/traffic)" 403
ok "müşteri 2 özette benim sitem yok" "$(curl $CO -s -b cc2 -H "$H" -H 'X-Requested-With: x' $B/api/v1/traffic/sites | J "'$D' not in [x['domain'] for x in d['sites']]")" True
echo "=== atama kaldırılınca erişim kapanır"
api -X PUT -d '{"sites":[]}' $B/api/v1/users/$UID1/sites >/dev/null
ok "atamasız müşteri 403" "$(cli -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/traffic)" 403

echo "=== site silinince trafik satırları gider; aynı adla yeni site 0'dan başlar"
api -X DELETE "$B/api/v1/sites/$SID?confirm_domain=$D" >/dev/null
ok "silinen site 404" "$(api -o /dev/null -w '%{http_code}' $B/api/v1/sites/$SID/traffic)" 404
R=$(api -X POST -d "{\"domain\":\"$D\",\"kind\":\"static\"}" $B/api/v1/sites); SID=$(echo "$R" | J "d['site']['id']" 2>/dev/null)
ok "aynı adla yeniden kuruldu" "$([ -n "$SID" ] && echo ok)" ok
ok "yeni sitenin geçmişi sıfır (en çok kurulum istekleri)" "$(api $B/api/v1/sites/$SID/traffic | J "'ok' if d['totals']['requests']<$EXP_REQ else d['totals']")" ok

echo "SONUÇ: $([ $FAIL -eq 0 ] && echo "PASS (hata yok)" || echo "FAIL ($FAIL hata)")"
[ $FAIL -eq 0 ]
