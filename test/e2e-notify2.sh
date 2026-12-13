#!/usr/bin/env bash
# Bildirimler (olay matrisi, e-posta kanalı, sessiz saatler, zil kutusu). Konteynerde (test/deploy-container.sh sonrası) çalıştırılır.
# Gerekenler: app.localhost statik sitesi (Caddy sanal host'u geçici olarak 503 döndürülür), port 25 boş (python SMTP alıcı).
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
rm -f cj
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
wait_for() { for i in $(seq 1 "$2"); do if eval "$1"; then return 0; fi; sleep 1; done; return 1; }

CADDY=/etc/caddy/sites/app.localhost.caddy
DROPIN=/etc/systemd/system/bektos.service.d
cleanup() {
  [ -f /tmp/app.caddy.bak ] && cp /tmp/app.caddy.bak $CADDY && systemctl reload caddy 2>/dev/null
  pkill -f e2e-smtp-sink 2>/dev/null
  rm -rf $DROPIN; systemctl daemon-reload; systemctl restart bektos 2>/dev/null
}
trap cleanup EXIT

echo "=== yoklama aralığını kısalt (yalnızca test): BEKTOS_WATCH_EVERY=3s"
mkdir -p $DROPIN; printf '[Service]\nEnvironment=BEKTOS_WATCH_EVERY=3s\n' > $DROPIN/watch.conf
systemctl daemon-reload; systemctl restart bektos
wait_for "curl -s -o /dev/null localhost:8443/" 20
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null

echo "=== yerel SMTP alıcı (127.0.0.1:25)"
cat > /tmp/e2e-smtp-sink.py <<'PY'
import socketserver, sys
class H(socketserver.StreamRequestHandler):
    def handle(self):
        w = lambda s: self.wfile.write((s + "\r\n").encode())
        w("220 sink ESMTP")
        while True:
            l = self.rfile.readline()
            if not l: return
            c = l.decode(errors="replace").strip().upper()
            if c.startswith("DATA"):
                w("354 go"); body = []
                while True:
                    x = self.rfile.readline().decode(errors="replace")
                    if x == ".\r\n" or not x: break
                    body.append(x)
                open("/tmp/sink.mbox", "a").write("".join(body) + "\n=====\n"); w("250 queued")
            elif c.startswith("QUIT"): w("221 bye"); return
            else: w("250 ok")
socketserver.TCPServer.allow_reuse_address = True
socketserver.ThreadingTCPServer(("127.0.0.1", 25), H).serve_forever()
PY
rm -f /tmp/sink.mbox; touch /tmp/sink.mbox
(python3 /tmp/e2e-smtp-sink.py >/dev/null 2>&1 &); sleep 1
mails() { grep -c '^Subject:' /tmp/sink.mbox; }
subjects() { python3 - <<'PY'
import email, email.header
for m in open("/tmp/sink.mbox").read().split("=====\n"):
    if m.strip():
        msg = email.message_from_string(m)
        print(str(email.header.make_header(email.header.decode_header(msg["Subject"]))))
PY
}

echo "=== varsayilan durum"
ok "olay sayisi" "$(api $B/api/v1/notify | J "len(d['events'])")" 10
ok "varsayilan matris" "$(api $B/api/v1/notify | J "'ok' if all(v['panel'] and v['webhook'] and v['email'] for v in d['prefs']['events'].values()) else d['prefs']")" ok
ok "e-posta bagli degil" "$(api $B/api/v1/notify | J "d['email']['configured']")" False

echo "=== girdi dogrulama (400)"
code() { curl $CO -s -o /dev/null -w '%{http_code}' -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
ok "bilinmeyen olay" "$(code -X PUT -d '{"events":{"x":{"panel":true,"webhook":true,"email":true}}}' $B/api/v1/notify/prefs)" 400
ok "bozuk saat" "$(code -X PUT -d '{"quiet":{"enabled":true,"start":"25:00","end":"07:00","tz":"UTC"}}' $B/api/v1/notify/prefs)" 400
ok "bilinmeyen dilim" "$(code -X PUT -d '{"quiet":{"enabled":true,"start":"23:00","end":"07:00","tz":"Mars/X"}}' $B/api/v1/notify/prefs)" 400
ok "e-posta basligi enjeksiyonu" "$(code -X PUT -d '{"local":true,"from":"a@example.com","to":["b@example.com\r\nBcc: x@y.com"]}' $B/api/v1/notify/email)" 400
ok "ic ag SMTP reddi" "$(code -X PUT -d '{"host":"127.0.0.1","port":25,"security":"none","from":"a@example.com","to":["b@example.com"]}' $B/api/v1/notify/email)" 400
ok "silme onaysiz" "$(code -X DELETE $B/api/v1/notifications)" 400
ok "limit gecersiz" "$(code $B/api/v1/notifications?limit=999)" 400

echo "=== e-posta kanali (bu sunucunun posta servisi = 127.0.0.1:25)"
ok "kaydet + test iletisi" "$(api -X PUT -d '{"local":true,"from":"bektos@panel.localhost","to":["ops@example.com"]}' $B/api/v1/notify/email | J "d['email']['configured'] and d['email']['local']")" True
ok "test iletisi alindi" "$(mails)" 1
ok "konu on eki" "$(subjects | grep -c '^\[bektOS\] e-posta bildirimleri bağlandı')" 1
ok "test e-postasi" "$(code -X POST -d '{"channel":"email"}' $B/api/v1/notify/test)" 200
ok "mail sayisi 2" "$(mails)" 2

echo "=== login_failed: 5 hatali giris"
for i in 1 2 3 4 5; do curl $CO -s -o /dev/null -H "$H" -d '{"username":"admin","password":"yanlis-parola-1"}' $B/api/v1/login; done
last() { api "$B/api/v1/notifications?limit=1" | J "d['items'][0]['$1']"; }
ok "login_failed bildirimi" "$(wait_for "[ \"\$(last kind)\" = login_failed ]" 10 && echo ok)" ok
ok "delivered=email" "$(wait_for "[ \"\$(last delivered)\" = email ]" 10 && echo email)" email
ok "yerel CA sertifikalari (0 gun) bildirilmedi" "$(api "$B/api/v1/notifications?limit=100" | J "len([x for x in d['items'] if x['kind']=='ssl_expiry'])")" 0
ok "e-posta konusu (cozulmus)" "$(subjects | grep -c 'Çok sayıda başarısız giriş')" 1

kill_site() { printf 'app.localhost {\n\ttls internal\n\trespond "kapali" 503\n}\n' > $CADDY; systemctl reload caddy; }
heal_site() { cp /tmp/app.caddy.bak $CADDY; systemctl reload caddy; }
down_count() { api "$B/api/v1/notifications?limit=100" | J "len([x for x in d['items'] if x['kind']=='site_down' and x['level']=='crit' and x['site']=='app.localhost'])"; }
cp $CADDY /tmp/app.caddy.bak

echo "=== matris: site_down icin e-posta kapali, zil acik"
api -X PUT -d '{"events":{"site_down":{"panel":true,"webhook":true,"email":false}}}' $B/api/v1/notify/prefs >/dev/null
M0=$(mails)
kill_site
ok "site 503" "$(curl -sk -o /dev/null -w '%{http_code}' --resolve app.localhost:443:127.0.0.1 https://app.localhost/)" 503
ok "site_down zilde (2 yoklama)" "$(wait_for "[ \"\$(down_count)\" = 1 ]" 40 && echo ok)" ok
ok "e-posta gitmedi (matris)" "$(mails)" "$M0"
ok "delivered bos" "$(api "$B/api/v1/notifications?limit=100" | J "[x for x in d['items'] if x['kind']=='site_down' and x['level']=='crit'][0].get('delivered','')")" ""
heal_site
ok "toparlanma bildirimi" "$(wait_for "[ \"\$(last level)\" = info ]" 30 && echo ok)" ok
ok "toparlanma e-postasi yok" "$(mails)" "$M0"

echo "=== matris acik: site_down e-postayla gelir; tekrar bildirilmez"
api -X PUT -d '{"events":{"site_down":{"panel":true,"webhook":true,"email":true}}}' $B/api/v1/notify/prefs >/dev/null
kill_site
ok "ikinci site_down" "$(wait_for "[ \"\$(down_count)\" = 2 ]" 40 && echo ok)" ok
ok "e-posta gitti" "$(wait_for "[ \"\$(mails)\" -gt $M0 ]" 10 && echo ok)" ok
ok "konu: site yanit vermiyor" "$(subjects | grep -c 'Site yanıt vermiyor: app.localhost')" 1
sleep 9
ok "yinelenmedi" "$(down_count)" 2

echo "=== sessiz saatler: kritik bypass kapaliyken e-posta susar"
NOW=$(date -u +%H:%M); S=$(date -u -d '-1 hour' +%H:%M); E=$(date -u -d '+1 hour' +%H:%M)
ok "sessiz saat kaydi" "$(api -X PUT -d "{\"quiet\":{\"enabled\":true,\"start\":\"$S\",\"end\":\"$E\",\"tz\":\"UTC\",\"critical_bypass\":false}}" $B/api/v1/notify/prefs | J "d['quiet_now']")" True
M0=$(mails)
heal_site   # toparlanma (info) bildirimi sessiz saatte susar
ok "toparlanma bildirimi quiet" "$(wait_for "api '$B/api/v1/notifications?limit=3' | J \"'ok' if d['items'][0]['level']=='info' and d['items'][0]['delivered']=='quiet' else ''\" | grep -q ok" 30 && echo ok)" ok
ok "sessizde e-posta gitmedi" "$(mails)" "$M0"
api -X PUT -d '{"quiet":{"enabled":false,"start":"23:00","end":"07:00","tz":"UTC","critical_bypass":true}}' $B/api/v1/notify/prefs >/dev/null

echo "=== zil kutusu: okundu/okunmadi, token"
U0=$(api "$B/api/v1/notifications?limit=1" | J "d['unread']")
ok "okunmamis var" "$([ "$U0" -gt 0 ] && echo ok)" ok
FIRST=$(api "$B/api/v1/notifications?limit=1" | J "d['items'][0]['id']")
ok "tek okundu" "$(api -X POST -d "{\"ids\":[$FIRST]}" $B/api/v1/notifications/read | J "d['unread']")" $((U0-1))
ok "yalniz okunmamislar" "$(api "$B/api/v1/notifications?unread=1&limit=200" | J "len(d['items'])")" $((U0-1))
ok "hepsi okundu" "$(api -X POST -d '{"all":true}' $B/api/v1/notifications/read | J "d['unread']")" 0
api -X POST -d '{"name":"e2e-notify-tok","scope":"full"}' $B/api/v1/tokens >/tmp/tok.json
TID=$(J "d['info']['id']" </tmp/tok.json); TK=$(J "d['token']" </tmp/tok.json)
tk() { curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TK" -H "$H" -H 'X-Requested-With: x' "$@"; }
ok "token listeleyebilir" "$(tk $B/api/v1/notifications)" 200
ok "token okundu yapamaz" "$(tk -X POST -d '{"all":true}' $B/api/v1/notifications/read)" 403
ok "token silemez" "$(tk -X DELETE "$B/api/v1/notifications?confirm=1")" 403
ok "token matris degistiremez" "$(tk -X PUT -d '{}' $B/api/v1/notify/prefs)" 403
ok "token e-posta degistiremez" "$(tk -X PUT -d '{}' $B/api/v1/notify/email)" 403
api -X DELETE $B/api/v1/tokens/$TID >/dev/null

echo "=== denetim kaydi"
for a in notify.email.set notify.prefs notify.test; do ok "audit $a" "$(api "$B/api/v1/audit?action=$a&per_page=1" | J "'ok' if d['total']>0 else 'yok'")" ok; done

echo "=== kanal kaldir + gecmis temizle (onayli)"
ok "e-posta kaldir" "$(api -X DELETE $B/api/v1/notify/email | J "d['email']['configured']")" False
ok "gecmisi temizle" "$(api -X DELETE "$B/api/v1/notifications?confirm=1" | J "'ok' if d['deleted']>0 else d")" ok
ok "bos" "$(api "$B/api/v1/notifications" | J "d['total']")" 0
ok "audit notifications.clear" "$(api "$B/api/v1/audit?action=notifications.clear&per_page=1" | J "'ok' if d['total']>0 else 'yok'")" ok
echo "=== sonuc: $FAIL basarisiz"
exit $FAIL
