#!/usr/bin/env bash
# Yerel bağlantı sınırı (egress_block_local) AÇIKKEN gerçek uygulamaların çalıştığını gerçek sunucuda (root) dener:
# Next.js sitesi (npm build + next start, kendine HTTP isteği), katalog PHP uygulamaları (Nextcloud, Matomo, Laravel) ve
# Docker uygulama mağazasının beş uygulaması (kur, kapıdan geç, kaldır). Meşru iş yükü hiçbir bağlantıyı engellememelidir:
# egr_lo_blocked sayacı bu aşamalarda 0 kalmalı. Sonda bilerek yapılan yetkisiz bağlantı sayaçla kanıtlanır.
# Panel kurulu ve yönetici hesabı oluşturulmuş olmalı; PANEL_PASSWORD verilir. Docker yoksa docker.io kurulur (test sunucusu).
set -u
cd /tmp
B=http://127.0.0.1:8443
H='Content-Type: application/json'
curl -s -c cj -H "$H" -d "{\"username\":\"admin\",\"password\":\"${PANEL_PASSWORD:?PANEL_PASSWORD gerekli}\"}" $B/api/v1/login >/dev/null
api() { curl -s -m 1500 -b cj -H "$H" -H 'X-Requested-With: x' "$@"; }
J() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
sid() { api $B/api/v1/sites | J "next((x['id'] for x in d if x['domain']=='$1'),0)"; }
sleep_() { python3 -c "import time;time.sleep($1)"; }
FAILS=0
chk() { if [ "$1" = "$2" ]; then echo "OK   $3"; else echo "FAIL $3 (beklenen '$2', gelen '$1')"; FAILS=$((FAILS+1)); fi; }
okcode() { case "$1" in 2*|3*) echo "OK   $2 ($1)";; *) echo "FAIL $2 (2xx/3xx beklenirdi, gelen '$1')"; FAILS=$((FAILS+1));; esac; }
fw() { api -X PUT -d "$1" $B/api/v1/firewall; }
cnt() { api $B/api/v1/firewall | J "d.get('egress_counts',{}).get('$1',0)"; }
tcp() { # kullanıcı host port -> baglandi|olmadi
  runuser -u "$1" -- python3 -c "
import socket,sys
s=socket.socket(); s.settimeout(3)
try:
    s.connect((sys.argv[1],int(sys.argv[2]))); print('baglandi')
except Exception: print('olmadi')" "$2" "$3" 2>/dev/null
}
via() { curl -sk -m 30 --resolve "$1:443:127.0.0.1" -o /dev/null -w '%{http_code}' "${@:2}" "https://$1/"; }   # Caddy üzerinden
waitcode() { # alan [curl bayrakları] -> 502/503/000 dışındaki ilk kod (en çok ~150 sn)
  local c=000 i
  for i in $(seq 1 75); do c=$(via "$@"); case $c in 000|502|503|504) sleep_ 2;; *) break;; esac; done
  echo "$c"
}
NX=nx.localhost; NC=nc.localhost; MT=mt.localhost; LV=lv.localhost
SITES="$NX $NC $MT $LV"

echo "=== 0) hazırlık: Docker, sınır açılır"
for _ in $(seq 1 90); do fuser /var/lib/dpkg/lock-frontend >/dev/null 2>&1 || break; sleep_ 5; done   # ilk açılıştaki unattended-upgrades
command -v docker >/dev/null 2>&1 || DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker.io >/dev/null 2>&1
chk "$(command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1 && echo var || echo yok)" var "Docker çalışıyor"
fw '{"default_deny":false,"ports":[],"blocked":[],"egress_log":true,"egress_block_local":true,"egress_lo_ports":[]}' >/dev/null
chk "$(api $B/api/v1/firewall | J "d['config']['egress_block_local']")" True "yerel sınır açık"
C0=$(cnt egr_lo_blocked)

echo "=== 1) Next.js sitesi (npm build + next start)"
api -X POST -d "{\"domain\":\"$NX\",\"kind\":\"node\",\"repo_url\":\"https://github.com/staticwebdev/nextjs-starter\",\"branch\":\"main\"}" $B/api/v1/sites | head -c 300; echo
NXPORT=$(api $B/api/v1/sites | J "next((x['port'] for x in d if x['domain']=='$NX'),0)")
chk "$([ "$NXPORT" -gt 0 ] && echo var || echo yok)" var "Next.js sitesi kuruldu, portu var ($NXPORT)"
NXU=$(stat -c %U /srv/sites/$NX 2>/dev/null)
sleep_ 25
okcode "$(waitcode $NX)" "Next.js Caddy üzerinden sunuluyor"
chk "$(tcp "$NXU" 127.0.0.1 "$NXPORT")" baglandi "Next.js kullanıcısı kendi portuna bağlanıyor"
okcode "$(runuser -u "$NXU" -- curl -s -m 10 -o /dev/null -w '%{http_code}' http://127.0.0.1:$NXPORT/)" "Next.js kendine HTTP isteği (SSR benzeri)"
okcode "$(runuser -u "$NXU" -- curl -s -m 10 -o /dev/null -w '%{http_code}' http://localhost:$NXPORT/)" "Next.js kendine localhost ile HTTP isteği"
echo "   --- Next.js günlüğünün sonu"; journalctl -u "bektos-node-$(basename $(readlink -f /srv/sites/$NX 2>/dev/null) 2>/dev/null)" -n 3 --no-pager -o cat 2>/dev/null | cut -c1-150

command -v composer >/dev/null 2>&1 || DEBIAN_FRONTEND=noninteractive apt-get install -y -qq composer >/dev/null 2>&1   # Laravel iskeleti composer ister
phpwait() { # arka plan PHP işi bitene kadar (en çok ~15 dk); biten işin durumunu yazar
  local st=running i
  for i in $(seq 1 180); do st=$(api $B/api/v1/system/php/status | J "(d.get('job') or {}).get('state','yok')"); [ "$st" != running ] && break; sleep_ 5; done
  echo "$st"
}
NOPHP=0
if ! command -v php8.3 >/dev/null 2>&1; then   # Nextcloud/Laravel PHP 8.3 ister
  api -X POST -d '{"version":"8.3","confirm":"php8.3"}' $B/api/v1/system/php/install >/dev/null
  if [ "$(phpwait)" != done ]; then
    if grep -q '^ID=debian' /etc/os-release; then   # panel Debian'a üçüncü taraf PHP deposu eklemez (docs/php.md): Debian 12'de yalnız PHP 8.2 var
      echo "SKIP Nextcloud ve Laravel: Debian'ın kendi deposunda PHP 8.3 yok (panel Ondřej deposunu yalnız Ubuntu'ya ekler)"; NOPHP=1
    else
      echo "FAIL PHP 8.3 kurulamadı (PHP yöneticisi)"; FAILS=$((FAILS+1)); NOPHP=1
    fi
  fi
fi
echo "=== 2) katalog PHP uygulamaları (Nextcloud, Matomo, Laravel)"
for p in "nextcloud $NC" "matomo $MT" "laravel $LV"; do
  set -- $p
  [ "$NOPHP" = 1 ] && case "$1" in nextcloud|laravel) continue;; esac
  R=$(api -X POST -d "{\"domain\":\"$2\",\"title\":\"E2E\"}" $B/api/v1/catalog/$1/install)
  chk "$(printf '%s' "$R" | J "d.get('app') or d.get('error')")" "$1" "$1 kuruldu"
done
sleep_ 25
okcode "$(waitcode $MT)" "Matomo sayfası açılıyor"
if [ "$NOPHP" = 0 ]; then
okcode "$(waitcode $NC -H 'X-Forwarded-Proto: https')" "Nextcloud sayfası açılıyor"
okcode "$(waitcode $LV)" "Laravel sayfası açılıyor"
NCU=$(stat -c %U /srv/sites/$NC)
curl -sk -m 120 --resolve $NC:443:127.0.0.1 -o /dev/null "https://$NC/index.php/login" || true   # otomatik kurulumu tetikler
for _ in $(seq 1 60); do
  NCSTAT=$(runuser -u "$NCU" -- php /srv/sites/$NC/public/occ status 2>&1 | head -5 | tr '\n' ' ')
  case "$NCSTAT" in *"installed: true"*) break;; esac; sleep_ 3
done
echo "   Nextcloud occ status: $NCSTAT" | cut -c1-200
chk "$(printf '%s' "$NCSTAT" | grep -c 'installed: true')" 1 "Nextcloud veritabanıyla kurulmuş (occ status)"
chk "$(printf '%s' "$NCSTAT" | grep -c 'maintenance: false')" 1 "Nextcloud bakım kipinde değil"
fi

echo "=== 3) Docker uygulama mağazası (beş uygulama, sınır açıkken)"
LOCALPORTS=""
for slug in memos uptime-kuma vaultwarden gitea n8n; do
  D=$slug-e2e.localhost
  IR=$(api -X POST -d "{\"app\":\"$slug\",\"domain\":\"$D\"}" $B/api/v1/apps)
  ERR=$(printf '%s' "$IR" | J "d.get('error','')" 2>/dev/null)
  if printf '%s' "$ERR" | grep -q 'Docker sürümü eski'; then   # Debian 12 docker.io 20.10 zstd katmanlarını açamaz: bilinen sınır, panel nedenini söyler
    echo "SKIP $slug: $(docker version --format '{{.Server.Version}}') sürümü görüntü katmanlarını açamıyor (panel ipucu verdi)"; continue
  fi
  chk "$ERR" "" "$slug kurulumu hatasız"
  [ -n "$ERR" ] && { printf '   %s\n' "$ERR" | cut -c1-300; continue; }
  AID=$(printf '%s' "$IR" | J "next((i['id'] for i in d['installed'] if i['domain']=='$D'),'')")
  GU=$(printf '%s' "$IR" | J "d.get('gate_user','')"); GP=$(printf '%s' "$IR" | J "d.get('gate_pass','')")
  chk "$(docker ps --filter name=bektos-app-$AID --format '{{.Names}}' | grep -c .)" 1 "$slug konteyneri çalışıyor (cap-drop ALL ile)"
  chk "$(via $D)" 401 "$slug parola kapısı parolasız 401"
  okcode "$(waitcode $D -u "$GU:$GP")" "$slug kapı parolasıyla Caddy üzerinden açılıyor"
  PORT=$(docker port bektos-app-$AID 2>/dev/null | head -1 | sed 's/.*://')
  [ -n "$PORT" ] && LOCALPORTS="$LOCALPORTS $PORT"
  docker logs --tail 3 bektos-app-$AID 2>&1 | cut -c1-160 | sed 's/^/   log: /'
  api -X DELETE "$B/api/v1/apps/$AID?purge=1" >/dev/null
  chk "$(docker ps -a --filter name=bektos-app-$AID --format '{{.Names}}' | grep -c .)" 0 "$slug kaldırıldı"
  docker image prune -af >/dev/null 2>&1   # disk
done

echo "=== 4) meşru iş yükü hiçbir bağlantıyı engellemedi mi"
C1=$(cnt egr_lo_blocked)
chk "$((C1 - C0))" 0 "uygulamalar çalışırken engellenen yerel bağlantı yok (sayaç farkı)"
if [ "$((C1 - C0))" -gt 0 ]; then echo "   engellenenler:"; dmesg | grep 'bektos-egress lo-block' | tail -5 | cut -c1-230; fi

echo "=== 5) bilerek yetkisiz bağlantı: sayaç ve engel çalışıyor"
chk "$(tcp "$NXU" 127.0.0.1 8443)" olmadi "Next.js kullanıcısı panele bağlanamıyor"
sleep_ 1
chk "$([ "$(cnt egr_lo_blocked)" -gt "$C1" ] && echo artti || echo ayni)" artti "yetkisiz bağlantı sayıldı"

echo "=== 6) temizlik"
api -X PUT -d '{"default_deny":false,"ports":[],"blocked":[]}' $B/api/v1/firewall >/dev/null
for d in $SITES; do i=$(sid $d); [ "$i" != 0 ] && api -X DELETE "$B/api/v1/sites/$i?confirm_domain=$d" >/dev/null; done
chk "$(for d in $SITES; do [ -e /srv/sites/$d ] && echo x; done | wc -l)" 0 "siteler silindi"

echo "=== SONUÇ: $FAILS başarısız"
