#!/usr/bin/env bash
# Kullanıcı erişimi: başkasının e-posta/rol/parolası, askıya alma, oturum listesi/sonlandırma, giriş geçmişi, kendini kilitleme korumaları.
# Konteynerde (test/deploy-container.sh sonrası) çalıştırılır: docker exec -i bektos-test bash < test/e2e-users2.sh
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
rm -f cj u2a u2b u2c
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 60 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
ua() { curl $CO -s -m 60 -b u2a -H "$H" -H 'X-Requested-With: x' "$@"; }
code() { curl $CO -s -m 60 -o /dev/null -w '%{http_code}' -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
PW=uzun-bir-parola-1

# onceki kosudan kalan hesaplari temizle
for n in e2eayse e2eali; do
  id=$(api $B/api/v1/users | J "next((x['id'] for x in d if x['username']=='$n'),'')")
  [ -n "$id" ] && api -X DELETE $B/api/v1/users/$id >/dev/null
done
AID=$(api $B/api/v1/users | J "next(x['id'] for x in d if x['username']=='admin')")

echo "=== hesaplar: izleyici (e2eayse) + ikinci yonetici (e2eali)"
AY=$(api -X POST -d "{\"username\":\"e2eayse\",\"password\":\"$PW\",\"role\":\"viewer\",\"email\":\"e2e.ayse@example.com\"}" $B/api/v1/users | J "d['id']")
AL=$(api -X POST -d "{\"username\":\"e2eali\",\"password\":\"$PW\",\"role\":\"admin\"}" $B/api/v1/users | J "d['id']")
ok "e-posta kaydi" "$(api $B/api/v1/users | J "next(x['email'] for x in d if x['id']==$AY)")" "e2e.ayse@example.com"
ok "yinelenen e-posta (harf duyarsiz) 409" "$(code -b cj -X POST -d "{\"username\":\"e2eayse2\",\"password\":\"$PW\",\"role\":\"viewer\",\"email\":\"E2E.AYSE@example.com\"}" $B/api/v1/users)" 409

echo "=== duzenleme ve dogrulama"
ok "e-posta degistir" "$(api -X PATCH -d '{"email":"yeni.ayse@example.com"}' $B/api/v1/users/$AY | J "d['email']")" "yeni.ayse@example.com"
ok "gecersiz e-posta 400" "$(code -b cj -X PATCH -d '{"email":"x"}' $B/api/v1/users/$AY)" 400
ok "gecersiz rol 400" "$(code -b cj -X PATCH -d '{"role":"root"}' $B/api/v1/users/$AY)" 400
ok "kisa parola 400" "$(code -b cj -X PATCH -d '{"password":"kisa"}' $B/api/v1/users/$AY)" 400
ok "bos govde 400" "$(code -b cj -X PATCH -d '{}' $B/api/v1/users/$AY)" 400
ok "olmayan kullanici 404" "$(code -b cj -X PATCH -d '{"email":"a@example.com"}' $B/api/v1/users/999999)" 404
ok "rol degistir (viewer->client)" "$(api -X PATCH -d '{"role":"client"}' $B/api/v1/users/$AY | J "d['role']")" client
api -X PATCH -d '{"role":"viewer"}' $B/api/v1/users/$AY >/dev/null

echo "=== oturumlar"
curl $CO -s -c u2a -H "$H" -H 'User-Agent: Mozilla/5.0 (Macintosh) Chrome/120.0' -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
curl $CO -s -c u2b -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "2 oturum" "$(api $B/api/v1/users/$AY/sessions | J "len(d)")" 2
ok "oturum alanlari" "$(api $B/api/v1/users/$AY/sessions | J "'ok' if all(len(s['id'])==16 and s['ip'] and s['created_at'] for s in d) else d")" ok
ok "kullanici listesinde sayac" "$(api $B/api/v1/users | J "next(x['sessions'] for x in d if x['id']==$AY)")" 2
ok "izleyici baskasinin oturumunu goremez" "$(code -b u2a $B/api/v1/users/$AY/sessions)" 403
SID=$(ua $B/api/v1/me/sessions | J "next(s['id'] for s in d if s['current'])")
ok "kendi oturumum: current" "$(ua $B/api/v1/me/sessions | J "sum(1 for s in d if s['current'])")" 1
ok "gecerli oturum kapatilamaz 400" "$(code -b u2a -X DELETE $B/api/v1/me/sessions/$SID)" 400
ok "gecersiz sid 400" "$(code -b cj -X DELETE $B/api/v1/users/$AY/sessions/zz)" 400
ok "bilinmeyen sid 404" "$(code -b cj -X DELETE $B/api/v1/users/$AY/sessions/0123456789abcdef)" 404
SB=$(api $B/api/v1/users/$AY/sessions | J "next(s['id'] for s in d if not s['current'] and s['id']!='$SID')")
ok "tek oturum sonlandir" "$(code -b cj -X DELETE $B/api/v1/users/$AY/sessions/$SB)" 200
ok "o oturum olu" "$(code -b u2b $B/api/v1/me)" 401
ok "digeri calisiyor" "$(code -b u2a $B/api/v1/me)" 200
curl $CO -s -c u2b -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "diger cihazlari kapat (revoked=1)" "$(ua -X DELETE $B/api/v1/me/sessions | J "d['revoked']")" 1
ok "kendi oturumum duruyor" "$(code -b u2a $B/api/v1/me)" 200
ok "digeri olu" "$(code -b u2b $B/api/v1/me)" 401
curl $CO -s -c u2b -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "yonetici tum oturumlari kapatir (revoked=2)" "$(api -X DELETE $B/api/v1/users/$AY/sessions | J "d['revoked']")" 2
ok "ikisi de olu" "$(code -b u2a $B/api/v1/me)/$(code -b u2b $B/api/v1/me)" "401/401"

echo "=== parola sifirlama: oturumlar kapanir"
curl $CO -s -c u2a -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "yeni oturum calisir" "$(code -b u2a $B/api/v1/me)" 200
ok "parola degistir" "$(code -b cj -X PATCH -d '{"password":"yepyeni-parola-22"}' $B/api/v1/users/$AY)" 200
ok "eski oturum olu" "$(code -b u2a $B/api/v1/me)" 401
ok "eski parola girmez" "$(code -X POST -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login)" 401
ok "yeni parola girer" "$(code -X POST -d '{"username":"e2eayse","password":"yepyeni-parola-22"}' $B/api/v1/login)" 200
PW=yepyeni-parola-22

echo "=== askiya alma"
curl $CO -s -c u2a -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "uzun neden 400" "$(code -b cj -X POST -d "{\"reason\":\"$(python3 -c "print('x'*201)")\"}" $B/api/v1/users/$AY/suspend)" 400
ok "askiya al" "$(api -X POST -d '{"reason":"e2e odeme bekleniyor"}' $B/api/v1/users/$AY/suspend | J "d['disabled']")" True
ok "acik oturum oldu" "$(code -b u2a $B/api/v1/me)" 401
ok "giris 403" "$(code -X POST -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login)" 403
ok "giris govdesi disabled" "$(curl $CO -s -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login | J "d.get('disabled')")" True
ok "yanlis parola genel 401" "$(code -X POST -d '{"username":"e2eayse","password":"yanlis-parola-xx"}' $B/api/v1/login)" 401
ok "listede askida + neden" "$(api $B/api/v1/users | J "next((x['disabled'],x['disabled_reason']) for x in d if x['id']==$AY)")" "(True, 'e2e odeme bekleniyor')"
ok "etkinlestir" "$(api -X POST -d '{}' $B/api/v1/users/$AY/resume | J "d.get('disabled','yok')")" yok
ok "giris yeniden calisir" "$(code -X POST -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login)" 200

echo "=== giris gecmisi"
ok "kullanici gecmisi" "$(api "$B/api/v1/users/$AY/logins?per_page=50" | J "'ok' if d['total']>=4 and all(x['ip'] and x['at'] for x in d['items']) else d")" ok
ok "basarisiz nedenler" "$(api "$B/api/v1/users/$AY/logins?status=failed&per_page=50" | J "sorted(set(x['reason'] for x in d['items']))")" "['bad_password', 'disabled']"
ok "basarili filtre" "$(api "$B/api/v1/users/$AY/logins?status=ok&per_page=50" | J "'ok' if d['items'] and all(x['ok'] for x in d['items']) else d")" ok
curl $CO -s -o /dev/null -H "$H" -d '{"username":"e2e-hayali","password":"yanlis-parola-xx"}' $B/api/v1/login
ok "bilinmeyen kullanici tum listede" "$(api "$B/api/v1/logins?username=e2e-hayali" | J "d['items'][0]['reason']")" unknown_user
ok "bilinmeyen ad denetimde aktor degil" "$(api "$B/api/v1/audit?actor=e2e-hayali" | J "d['total'] if isinstance(d,dict) else len(d)")" 0
ok "son giris dolu" "$(api $B/api/v1/users | J "'ok' if next(x for x in d if x['id']==$AY).get('last_login') else 'yok'")" ok
for q in "status=x" "ip=1.2.3" "page=0" "per_page=201"; do ok "400 $q" "$(code -b cj "$B/api/v1/users/$AY/logins?$q")" 400; done
curl $CO -s -c u2c -H "$H" -d "{\"username\":\"e2eayse\",\"password\":\"$PW\"}" $B/api/v1/login >/dev/null
ok "kendi gecmisim" "$(curl $CO -s -b u2c $B/api/v1/me/logins | J "'ok' if d['total']>=1 and all(x['username']=='e2eayse' for x in d['items']) else d")" ok
ok "izleyici /logins goremez" "$(code -b u2c $B/api/v1/logins)" 403
ok "izleyici askiya alamaz" "$(code -b u2c -X POST -d '{}' $B/api/v1/users/$AL/suspend)" 403
ok "izleyici PATCH yapamaz" "$(code -b u2c -X PATCH -d '{"email":"a@example.com"}' $B/api/v1/users/$AL)" 403

echo "=== kendini kilitleme ve son yonetici korumalari"
ok "kendini askiya alma 400" "$(code -b cj -X POST -d '{}' $B/api/v1/users/$AID/suspend)" 400
ok "kendi rolunu dusurme 400" "$(code -b cj -X PATCH -d '{"role":"viewer"}' $B/api/v1/users/$AID)" 400
ok "kendi parolasini panelden degistirme 400" "$(code -b cj -X PATCH -d '{"password":"yepyeni-parola-33"}' $B/api/v1/users/$AID)" 400
ok "kendini silme 400" "$(code -b cj -X DELETE $B/api/v1/users/$AID)" 400
# Yarisan iki yoneticinin birbirini dusurmesi birim testle (TestLastAdminCannotBeLocked) denenir:
# burada panelin tek gercek yoneticisini riske atmayiz.
ok "e2eali askiya (baska yonetici)" "$(code -b cj -X POST -d '{}' $B/api/v1/users/$AL/suspend)" 200
ok "askidaki yonetici silinebilir" "$(code -b cj -X DELETE $B/api/v1/users/$AL)" 200

echo "=== denetim kaydi"
for a in user.update user.suspend user.resume user.session.revoke user.sessions.revoke session.revoke_others user.update.failed user.suspend.failed login.failed; do
  ok "audit $a" "$(api "$B/api/v1/audit?action=$a&per_page=1" | J "'ok' if d['total']>=1 else d['total']")" ok
done
ok "parola denetime sizmadi" "$(api "$B/api/v1/audit?q=yepyeni&per_page=1" | J "d['total']")" 0

echo "=== token ile erisilemez"
api -X POST -d '{"name":"e2e-u2","scope":"full"}' $B/api/v1/tokens >/tmp/u2tok.json
TK=$(J "d['token']" </tmp/u2tok.json); TID=$(J "d['info']['id']" </tmp/u2tok.json)
for p in /api/v1/logins /api/v1/users/$AY/sessions /api/v1/users/$AY/logins /api/v1/me/sessions /api/v1/me/logins; do
  ok "token 403 $p" "$(curl $CO -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TK" $B$p)" 403
done
ok "token PATCH 403" "$(curl $CO -s -o /dev/null -w '%{http_code}' -X PATCH -H "Authorization: Bearer $TK" -H "$H" -d '{"email":"a@example.com"}' $B/api/v1/users/$AY)" 403
api -X DELETE $B/api/v1/tokens/$TID >/dev/null

echo "=== temizlik"
api -X DELETE $B/api/v1/users/$AY >/dev/null
rm -f u2a u2b u2c /tmp/u2tok.json
echo "---"
if [ $FAIL = 0 ]; then echo "TUMU GECTI"; else echo "$FAIL BASARISIZ"; exit 1; fi
