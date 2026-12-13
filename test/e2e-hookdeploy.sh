#!/usr/bin/env bash
# Git dağıtım web kancası (internal/api/hook.go): POST /api/v1/hooks/deploy/{id}; GitHub HMAC (X-Hub-Signature-256) ve GitLab
# (X-Gitlab-Token) kimlik doğrulaması, sır yalnız bir kez gösterilir, başka dala push yok sayılır (202 ignored), yanlış sır / bilinmeyen
# id / kapalı kanca / askıdaki site hep 404. GERÇEK DAĞITIM TETİKLENMEZ: yalnız başka dal ("ref") ya da reddedilen istekler gönderilir.
# Konteyner içinde root olarak (test/e2e-all.sh). Node sitesi için internet gerekir (git clone); açılamazsa betik durur.
# Hız sınırı (aynı IP'den 10 dakikada 10 başarısız) paneli 10 dk kilitler; o yüzden yalnız RATELIMIT=1 ile ve en sonda denenir.
# Not: site başına çoklu SFTP hesabının klasöre kilitlenmesi test/e2e-sftp2.sh'de (bölüm 2-3) zaten sınanır; burada tekrarlanmaz.
set -u
W=$(mktemp -d /tmp/e2ehookdeploy.XXXXXX); cd "$W"
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 120 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
FAIL=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1: beklenen '$3', gelen '$2'"; FAIL=$((FAIL+1)); fi; }
has() { if printf '%s' "$2" | grep -q -- "$3"; then echo "PASS $1"; else echo "FAIL $1: '$3' yok: $(printf '%s' "$2" | head -c 200)"; FAIL=$((FAIL+1)); fi; }
D=e2ehookdeploy.localhost
sid_of() { api $B/api/v1/sites | J "next((str(x['id']) for x in d if x['domain']=='$1'),'')"; }
# hook ID [başlık...] -> HTTP kodu; gövde $W/body dosyasına, yanıt gövdesi $W/out dosyasına yazılır
hook() { local id=$1; shift; curl $CO -s -o out -w '%{http_code}' -X POST -H "$H" "$@" --data-binary @body $B/api/v1/hooks/deploy/$id; }
sig() { printf '%s' "$(cat body)" | openssl dgst -sha256 -hmac "$1" | sed 's/^.* //'; }
rmsite() {
  i=$(sid_of $D); if [ -n "$i" ]; then api -X DELETE "$B/api/v1/sites/$i/hook" >/dev/null; api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$D" >/dev/null; fi
}
cleanup() { rmsite; cd /tmp; rm -rf "$W"; }
trap cleanup EXIT
rmsite

echo "=== 0) Node sitesi (kanca yalnız nextjs/node sitelerinde)"
R=$(api -m 900 -X POST -d "{\"domain\":\"$D\",\"kind\":\"node\",\"repo_url\":\"https://github.com/heroku/node-js-getting-started\",\"branch\":\"main\"}" $B/api/v1/sites --max-time 900)
echo "$R" | J "d.get('error') or d['steps'][-1]"
ID=$(sid_of $D)
if [ -z "$ID" ]; then echo "FAIL site açılamadı (internet?)"; exit 1; fi
S=$B/api/v1/sites/$ID/hook

echo "=== 1) kapalı kanca"
ok "durum: kapalı" "$(api $S | J "d['enabled']")" False
ok "durum yolu" "$(api $S | J "d['path']")" "/api/v1/hooks/deploy/$ID"
ok "durum dalı" "$(api $S | J "d['branch']")" main
printf '{"ref":"refs/heads/other"}' > body
ok "kapalıyken 404" "$(hook $ID -H 'X-Gitlab-Token: x')" 404
has "kapalıyken gövde" "$(cat out)" "bulunamadı"
ok "kapalı kancayı kapatmak zararsız" "$(api -X DELETE $S | J "d['enabled']")" False

echo "=== 2) etkinleştir: sır yalnız bir kez"
R=$(api -X POST $S)
SEC=$(echo "$R" | J "d['secret']")
ok "etkin" "$(echo "$R" | J "d['enabled']")" True
ok "sır uzunluğu >= 32" "$(printf '%s' "$SEC" | wc -c | awk '{print ($1>=32)?"yes":"no"}')" yes
ok "yanıtta yol" "$(echo "$R" | J "d['path']")" "/api/v1/hooks/deploy/$ID"
R2=$(api $S)
ok "durum: açık" "$(echo "$R2" | J "d['enabled']")" True
ok "durumda sır yok" "$(echo "$R2" | J "'secret' in d")" False
has "etkinleştirme denetimi" "$(api "$B/api/v1/audit?action=hook.enable&per_page=5")" "hook.enable"
# Not: geçersiz Bearer token da IP hız sınırına sayıldığı için "token yazamaz" (403) denemesi burada yok (api birim testlerinde var).
NEW=$(api -X POST $S | J "d['secret']")
[ "$NEW" != "$SEC" ] && echo "PASS yeniden etkinleştirme yeni sır üretir" || { echo "FAIL yeniden etkinleştirme aynı sır"; FAIL=$((FAIL+1)); }
SEC=$NEW

echo "=== 3) kimlik doğrulama (başka dal -> 202 ignored; gerçek dağıtım yok)"
printf '{"ref":"refs/heads/e2ehookdeploy-baska"}' > body
ok "GitHub HMAC doğru" "$(hook $ID -H "X-Hub-Signature-256: sha256=$(sig $SEC)")" 202
has "GitHub: ignored" "$(cat out)" '"ignored"'
ok "GitLab token doğru" "$(hook $ID -H "X-Gitlab-Token: $SEC")" 202
has "GitLab: ignored" "$(cat out)" '"ignored"'
ok "X-Bektos-Token doğru" "$(hook $ID -H "X-Bektos-Token: $SEC")" 202
ok "yanlış HMAC (başka sırla)" "$(hook $ID -H "X-Hub-Signature-256: sha256=$(sig yanlis-sir)")" 404
ok "HMAC başka gövde için" "$(hook $ID -H "X-Hub-Signature-256: sha256=$(printf '{"ref":"refs/heads/x"}' | openssl dgst -sha256 -hmac "$SEC" | sed 's/^.* //')")" 404
ok "yanlış GitLab token" "$(hook $ID -H 'X-Gitlab-Token: yanlis')" 404
has "404 gövdesi aynı mesaj" "$(cat out)" "bulunamadı"
ok "'sha256=' önekisiz imza" "$(hook $ID -H "X-Hub-Signature-256: $(sig $SEC)")" 404
ok "bilinmeyen site id" "$(hook 99999999 -H "X-Gitlab-Token: $SEC")" 404
ok "sayısal olmayan id" "$(hook abc -H "X-Gitlab-Token: $SEC")" 404
WPID=$(sid_of wp.localhost)
if [ -n "$WPID" ]; then
  ok "statik/WordPress sitesinde kanca açılamaz" "$(api -o /dev/null -w '%{http_code}' -X POST $B/api/v1/sites/$WPID/hook)" 400
  ok "WordPress sitesi için kanca yolu 404" "$(hook $WPID -H "X-Gitlab-Token: $SEC")" 404
fi

echo "=== 4) askıdaki site: doğru sırla bile 404"
api -X POST -d '{"reason":"kanca denemesi"}' $B/api/v1/sites/$ID/suspend >/dev/null
ok "askıda: doğru sır 404" "$(hook $ID -H "X-Gitlab-Token: $SEC")" 404
ok "askıdayken kanca etkinleştirilemez" "$(api -o /dev/null -w '%{http_code}' -X POST $S)" 400
api -X POST -d '{}' $B/api/v1/sites/$ID/resume >/dev/null
ok "geri açılınca yine 202" "$(hook $ID -H "X-Gitlab-Token: $SEC")" 202

echo "=== 5) kapat: eski sır geçersiz"
ok "kapat" "$(api -X DELETE $S | J "d['enabled']")" False
ok "kapalı: eski sır 404" "$(hook $ID -H "X-Gitlab-Token: $SEC")" 404
ok "durum: kapalı" "$(api $S | J "d['enabled']")" False
has "kapatma denetimi" "$(api "$B/api/v1/audit?action=hook.disable&per_page=5")" "hook.disable"
NEW=$(api -X POST $S | J "d['secret']")
ok "yeniden açınca eski sır geçersiz" "$(hook $ID -H "X-Gitlab-Token: $SEC")" 404
ok "yeni sır geçerli" "$(hook $ID -H "X-Gitlab-Token: $NEW")" 202
SEC=$NEW

if [ "${RATELIMIT:-0}" = "1" ]; then
  echo "=== 6) hız sınırı (RATELIMIT=1; aynı IP'yi 10 dk kilitler)"
  for i in $(seq 1 12); do c=$(hook $ID -H 'X-Gitlab-Token: yanlis'); done
  ok "10 başarısızdan sonra 429" "$c" 429
  ok "sınırlıyken doğru sır da 429" "$(hook $ID -H "X-Gitlab-Token: $SEC")" 429
  echo "  (uyarı: bu IP için giriş/kanca denemeleri ~10 dk kilitli; oturum çerezi çalışmaya devam eder)"
else
  echo "=== 6) hız sınırı atlandı (RATELIMIT=1 ile çalıştırın; paneli 10 dk kilitler)"
fi

echo "=== sonuç"
if [ $FAIL -eq 0 ]; then echo "TÜMÜ GEÇTİ"; else echo "$FAIL BAŞARISIZ"; exit 1; fi
