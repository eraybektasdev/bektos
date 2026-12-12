#!/usr/bin/env bash
# Uygulama kataloğu + Docker uygulama mağazası. Konteynerde root olarak çalışır (test/e2e-all.sh).
# Bölüm 1 (Docker gerekmez): GET /catalog, kurulum doğrulamaları, dry_run, statik girişin gerçek kurulumu, silme.
# Bölüm 2 (Docker gerekir): GET /apps; Docker yoksa ya da imaj indirilemezse "SKIP" yazar (FAIL değil). Docker YOKSA kurulum
#   denenmez (ajan docker.io'yu apt ile kurardı). Kurulum: parola kapısı (401), kapı parolasıyla vekil (proxy), stop/start,
#   open (kapıyı kaldır), remove?purge=1.
# E2E_APP=<slug> ile Docker uygulaması değiştirilebilir (varsayılan memos: katalogdaki küçük imajlardan biri).
# "FAIL" ile başlayan satır koşuyu başarısız sayar; "SKIP" sayılmaz.
set -u
cd /tmp
if systemctl cat bektos | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi; H='Content-Type: application/json'
curl $CO -s -c cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
api() { curl $CO -s -m 590 -b cj -c cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
pass=0; fail=0; skip=0
ok() { if [ "$2" = "$3" ]; then echo "PASS $1"; pass=$((pass+1)); else echo "FAIL $1: beklenen '$3', gelen '$2'"; fail=$((fail+1)); fi; }
has() { if printf '%s' "$2" | grep -q -- "$3"; then echo "PASS $1"; pass=$((pass+1)); else echo "FAIL $1: '$3' yok: $(printf '%s' "$2" | head -c 200)"; fail=$((fail+1)); fi; }

N=$(head -c3 /dev/urandom | od -An -tx1 | tr -d ' \n')
SD=e2ecat-$N.localhost    # statik katalog sitesi
AD=e2eapp-$N.localhost    # Docker uygulaması alan adı
APP=${E2E_APP:-memos}
SID=""; AID=""

cleanup() {
  if [ -z "$AID" ]; then AID=$(api $B/api/v1/apps | J "next((i['id'] for i in d['installed'] if i['domain']=='$AD'),'')" 2>/dev/null); fi
  [ -n "$AID" ] && api -X DELETE "$B/api/v1/apps/$AID?purge=1" >/dev/null 2>&1
  if [ -z "$SID" ]; then SID=$(api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$SD'),'')" 2>/dev/null); fi
  [ -n "$SID" ] && api -X DELETE "$B/api/v1/sites/$SID?confirm_domain=$SD" >/dev/null 2>&1
  # artıklar: bu koşunun adlarını taşıyan vhost / site klasörü
  rm -f /etc/caddy/sites/$AD.caddy 2>/dev/null
}
trap cleanup EXIT
# önceki yarım kalmış koşuların artığı (aynı önek, farklı rastgele ad)
for old in $(api $B/api/v1/sites | J "' '.join(x['domain'] for x in d if x['domain'].startswith('e2ecat-'))" 2>/dev/null); do
  oid=$(api $B/api/v1/sites | J "next(x['id'] for x in d if x['domain']=='$old')"); api -X DELETE "$B/api/v1/sites/$oid?confirm_domain=$old" >/dev/null
done

echo "== 1. katalog listesi"
L=$(api $B/api/v1/catalog)
ok "katalog dolu (apps >= 1)" "$(printf '%s' "$L" | J "len(d['apps'])>=1")" True
ok "static-landing katalogda" "$(printf '%s' "$L" | J "any(a['id']=='static-landing' for a in d['apps'])")" True
ok "her girişte fit/plan/installed alanı" "$(printf '%s' "$L" | J "all('fit' in a and 'plan' in a and isinstance(a['installed'],list) for a in d['apps'])")" True
ok "host.known alanı var" "$(printf '%s' "$L" | J "'known' in d['host']")" True
ok "yetkisiz katalog 401" "$(curl $CO -s -o /dev/null -w '%{http_code}' $B/api/v1/catalog)" 401

echo "== 2. kurulum doğrulamaları"
ok "bilinmeyen kimlik 404" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"domain\":\"$SD\"}" $B/api/v1/catalog/yok-boyle-app/install)" 404
ok "geçersiz alan adı 400" "$(api -o /dev/null -w '%{http_code}' -X POST -d '{"domain":"a b;rm"}' $B/api/v1/catalog/static-landing/install)" 400
ok "bilinmeyen alan 400" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"domain\":\"$SD\",\"url\":\"http://x/y.zip\"}" $B/api/v1/catalog/static-landing/install)" 400
ok "statik girişe PHP sürümü 400" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"domain\":\"$SD\",\"php_version\":\"8.2\"}" $B/api/v1/catalog/static-landing/install)" 400
ok "statik girişe yönetici adı 400" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"domain\":\"$SD\",\"admin_user\":\"root1\"}" $B/api/v1/catalog/static-landing/install)" 400
DR=$(api -X POST -d "{\"domain\":\"$SD\",\"dry_run\":true}" $B/api/v1/catalog/static-landing/install)
ok "dry_run dry_run=true" "$(printf '%s' "$DR" | J "d.get('dry_run')")" True
ok "dry_run plan dolu" "$(printf '%s' "$DR" | J "len(d['plan'])>0")" True
ok "dry_run site oluşturmadı" "$(api $B/api/v1/sites | J "any(x['domain']=='$SD' for x in d)")" False
ok "dry_run klasör bırakmadı" "$([ -e /srv/sites/$SD ] && echo var || echo yok)" yok

echo "== 3. statik katalog girişi gerçek kurulum"
R=$(api -X POST -d "{\"domain\":\"$SD\",\"title\":\"E2E Katalog\"}" $B/api/v1/catalog/static-landing/install)
SID=$(printf '%s' "$R" | J "d['site']['id']" 2>/dev/null)
ok "kurulum app=static-landing" "$(printf '%s' "$R" | J "d.get('app') or d.get('error')")" static-landing
ok "site türü static" "$(printf '%s' "$R" | J "d['site']['kind']")" static
ok "katalog dizini açıldı" "$([ -f /srv/sites/$SD/public/index.html ] && echo var || echo yok)" var
ok "var olan alan adı dry_run da 409" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"domain\":\"$SD\",\"dry_run\":true}" $B/api/v1/catalog/static-landing/install)" 409
ok "aynı alan adına ikinci kurulum 409" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"domain\":\"$SD\"}" $B/api/v1/catalog/static-landing/install)" 409
BODY=$(curl -sk --resolve $SD:443:127.0.0.1 https://$SD/ 2>/dev/null)
has "site HTTPS ile sayfayı sunuyor" "$BODY" "<html"
ok "katalogda installed listesinde" "$(api $B/api/v1/catalog | J "any(i['domain']=='$SD' for a in d['apps'] if a['id']=='static-landing' for i in a['installed'])")" True
ok "audit kaydı catalog.install" "$(api "$B/api/v1/audit?action=catalog.install&domain=$SD&per_page=1" | J "d['total']>=1")" True
ok "site silinir" "$(api -o /dev/null -w '%{http_code}' -X DELETE "$B/api/v1/sites/$SID?confirm_domain=$SD")" 200
SID=""
ok "silince klasör yok" "$([ -e /srv/sites/$SD ] && echo var || echo yok)" yok
ok "silince installed kaydı yok" "$(api $B/api/v1/catalog | J "any(i['domain']=='$SD' for a in d['apps'] for i in a['installed'])")" False

echo "== 4. Docker uygulama mağazası"
AL=$(api $B/api/v1/apps)
ok "uygulama listesi katalog dolu" "$(printf '%s' "$AL" | J "len(d['catalog'])>=1")" True
ok "katalogda $APP var" "$(printf '%s' "$AL" | J "any(a['slug']=='$APP' for a in d['catalog'])")" True
ok "imajlar özetle (sha256) sabit" "$(printf '%s' "$AL" | J "all('@sha256:' in a['image'] for a in d['catalog'])")" True
ok "bilinmeyen uygulama 400" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"app\":\"yok\",\"domain\":\"$AD\"}" $B/api/v1/apps)" 400
ok "geçersiz alan adı 400" "$(api -o /dev/null -w '%{http_code}' -X POST -d "{\"app\":\"$APP\",\"domain\":\"a b\"}" $B/api/v1/apps)" 400
ok "geçersiz uygulama kimliği 400" "$(api -o /dev/null -w '%{http_code}' -X POST $B/api/v1/apps/BOZUK/stop)" 400
ok "olmayan uygulama durdurma 400" "$(api -o /dev/null -w '%{http_code}' -X POST $B/api/v1/apps/nope-abcdef/stop)" 400

if [ "$(printf '%s' "$AL" | J "d['docker_installed']")" != True ] || ! command -v docker >/dev/null 2>&1; then
  echo "SKIP Docker uygulaması kurulumu: bu ortamda Docker yok/yanıt vermiyor (ajan apt ile kurmasın diye denenmedi)"; skip=$((skip+1))
else
  IR=$(api -X POST -d "{\"app\":\"$APP\",\"domain\":\"$AD\"}" $B/api/v1/apps)
  ERR=$(printf '%s' "$IR" | J "d.get('error','')" 2>/dev/null)
  if printf '%s' "$ERR" | grep -qi 'indirilemedi\|pull'; then
    echo "SKIP Docker uygulaması kurulumu: imaj indirilemedi (ağ yok?): $ERR"; skip=$((skip+1))
  else
    AID=$(printf '%s' "$IR" | J "next((i['id'] for i in d['installed'] if i['domain']=='$AD'),'')" 2>/dev/null)
    ok "kurulum hatasız" "$ERR" ""
    ok "uygulama kimliği döndü" "$([ -n "$AID" ] && echo var || echo yok)" var
    GU=$(printf '%s' "$IR" | J "d.get('gate_user','')"); GP=$(printf '%s' "$IR" | J "d.get('gate_pass','')")
    ok "kapı parolası bir kez döndü" "$([ -n "$GP" ] && echo var || echo yok)" var
    ok "liste: running+gated+hardened" "$(printf '%s' "$IR" | J "next((i['running'] and i['gated'] and i['hardened'] for i in d['installed'] if i['id']=='$AID'),False)")" True
    ok "konteyner çalışıyor (docker ps)" "$(docker ps --filter name=bektos-app-$AID --format '{{.Names}}' | grep -c .)" 1
    ok "vhost dosyası var" "$([ -f /etc/caddy/sites/$AD.caddy ] && echo var || echo yok)" var
    ok "listede parola düz metin yok" "$(api $B/api/v1/apps | grep -c "$GP")" 0
    ok "aynı alan adına ikinci kurulum reddedilir" "$(api -X POST -d "{\"app\":\"$APP\",\"domain\":\"$AD\"}" $B/api/v1/apps | J "'error' in d")" True
    U=https://$AD/; R2="-sk --resolve $AD:443:127.0.0.1 -o /dev/null -w %{http_code}"
    ok "kapı: parolasız 401" "$(curl $R2 $U)" 401
    ok "kapı: yanlış parola 401" "$(curl $R2 -u "$GU:yanlis" $U)" 401
    c=000
    for i in $(seq 1 45); do c=$(curl $R2 -u "$GU:$GP" $U); case $c in 2*|3*|4[0-9][0-9]) [ "$c" != 401 ] && [ "$c" != 502 ] && [ "$c" != 503 ] && break;; esac; sleep 2; done
    case $c in 2*|3*) echo "PASS kapı parolasıyla vekil uygulamaya ulaşır ($c)"; pass=$((pass+1));; *) echo "FAIL vekil: beklenen 2xx/3xx, gelen $c"; fail=$((fail+1));; esac
    ok "stop" "$(api -X POST $B/api/v1/apps/$AID/stop | J "next(i['running'] for i in d['installed'] if i['id']=='$AID')")" False
    ok "stop: docker ps boş" "$(docker ps --filter name=bektos-app-$AID --format '{{.Names}}' | grep -c .)" 0
    ok "durmuşken vekil 502/503" "$(curl $R2 -u "$GU:$GP" $U | grep -c '^50[23]$')" 1
    ok "start" "$(api -X POST $B/api/v1/apps/$AID/start | J "next(i['running'] for i in d['installed'] if i['id']=='$AID')")" True
    ok "open: kapı kalkar" "$(api -X POST $B/api/v1/apps/$AID/open | J "next(i['gated'] for i in d['installed'] if i['id']=='$AID')")" False
    ok "open ikinci kez hata" "$(api -X POST $B/api/v1/apps/$AID/open | J "'error' in d")" True
    c=000; for i in $(seq 1 30); do c=$(curl $R2 $U); [ "$c" != 502 ] && [ "$c" != 503 ] && break; sleep 2; done
    case $c in 2*|3*) echo "PASS kapı açıkken parolasız ulaşılır ($c)"; pass=$((pass+1));; *) echo "FAIL açık vekil: gelen $c"; fail=$((fail+1));; esac
    ok "gate: kapı yeniden kapanır, yeni parola" "$(api -X POST $B/api/v1/apps/$AID/gate | J "bool(d.get('gate_pass'))")" True
    ok "gate sonrası parolasız 401" "$(curl $R2 $U)" 401
    api -X DELETE "$B/api/v1/apps/$AID?purge=1" >/dev/null; RID=$AID; AID=""
    ok "remove: konteyner yok" "$(docker ps -a --filter name=bektos-app-$RID --format '{{.Names}}' | grep -c .)" 0
    ok "remove: volume silindi (purge)" "$(docker volume ls -q --filter name=bektos-app-$RID | grep -c .)" 0
    ok "remove: vhost silindi" "$([ -f /etc/caddy/sites/$AD.caddy ] && echo var || echo yok)" yok
    ok "remove: listeden çıktı" "$(api $B/api/v1/apps | J "any(i['id']=='$RID' for i in d['installed'])")" False
  fi
fi

echo "== özet: PASS=$pass FAIL=$fail SKIP=$skip"
[ "$fail" -eq 0 ]
