#!/usr/bin/env bash
# Tüm konteyner e2e betiklerini (test/e2e-*.sh) sırayla koşturur; biri başarısızsa sıfırdan farklı çıkar.
# Ana makineden çalıştırılır (docker gerekir). Önce: bash test/build-ui.sh && bash test/deploy-container.sh both
#
#   bash test/e2e-all.sh            # koş, çıktıları geçici dizine yaz, özet bas
#   bash test/e2e-all.sh --update   # BAŞARILI betiklerin test/<ad>.out dosyasını yenile (başarısızlarınki eski kalır)
#   E2E_ONLY="e2e-suspend e2e-cron" bash test/e2e-all.sh     # yalnız bunlar
#   E2E_SKIP="e2e-import2" bash test/e2e-all.sh              # bunlar hariç
#   E2E_CONTAINER=bektos-test E2E_TIMEOUT=900 (betik başına saniye)
#
# Başarı ölçütü: çıkış kodu 0 VE çıktıda "FAIL" ile başlayan satır yok VE çıktı boş değil. Eski betiklerin çoğu yalnız
# echo yazar (çıkış kodu hep 0); onların doğruluğunu hâlâ gözle okumak gerekir, bu betik yalnız açık hataları yakalar.
# Önkoşul: panelde wp.localhost (WordPress) ve app.localhost siteleri. e2e-extradb.sh wp.localhost'u SİLER; bu yüzden
# en sona konur, ondan sonra siteyi yeniden kurmak gerekir.
# DURUM: bu betik yazıldı ama gerçek konteynerde koşturulmadı (docs/DURUM.md "Doğrulama durumu").
set -u
cd "$(dirname "$0")"
C=${E2E_CONTAINER:-bektos-test}
TMO=${E2E_TIMEOUT:-900}
UPDATE=0
[ "${1:-}" = "--update" ] && UPDATE=1

command -v docker >/dev/null 2>&1 || { echo "docker bulunamadı" >&2; exit 2; }
docker exec "$C" true >/dev/null 2>&1 || { echo "konteyner '$C' çalışmıyor (test/deploy-container.sh)" >&2; exit 2; }

# önkoşul: wp.localhost ve app.localhost kayıtlı mı
pre=$(docker exec -i "$C" bash -s <<'PRE'
cd /tmp
if systemctl cat bektos 2>/dev/null | grep -q secure-cookies; then B=https://panel.localhost; CO='-k --resolve panel.localhost:443:127.0.0.1'; else B=http://localhost:8443; CO=''; fi
H='Content-Type: application/json'
rm -f /tmp/e2eall.cj
curl $CO -s -c /tmp/e2eall.cj -H "$H" -d '{"username":"admin","password":"correct-horse-battery"}' $B/api/v1/login >/dev/null
curl $CO -s -b /tmp/e2eall.cj -H 'X-Requested-With: x' $B/api/v1/sites | python3 -c "
import sys,json
try: d=json.load(sys.stdin)
except Exception: print('giris-yok'); sys.exit()
have={x['domain'] for x in d}
print(','.join(sorted({'wp.localhost','app.localhost'}-have)) or 'tamam')"
rm -f /tmp/e2eall.cj
PRE
)
if [ "$pre" != "tamam" ]; then
  echo "önkoşul eksik ($pre): panelde yönetici girişi ve wp.localhost + app.localhost siteleri gerekir" >&2
  exit 2
fi

list=""
for f in e2e-*.sh; do
  n=${f%.sh}
  [ "$n" = "e2e-all" ] && continue
  [ "$n" = "e2e-extradb" ] && continue # en sonda
  list="$list $n"
done
list="$list e2e-extradb"
if [ -n "${E2E_ONLY:-}" ]; then list=" $E2E_ONLY"; fi

OUT=$(mktemp -d "${TMPDIR:-/tmp}/e2e-all.XXXXXX")
pass=0; fail=0; failed=""
for n in $list; do
  case " ${E2E_SKIP:-} " in *" $n "*) echo "ATLANDI $n"; continue;; esac
  [ -f "$n.sh" ] || { echo "YOK     $n.sh"; fail=$((fail+1)); failed="$failed $n"; continue; }
  docker cp "$n.sh" "$C:/tmp/$n.sh" >/dev/null 2>&1 || { echo "KOPYALANAMADI $n"; fail=$((fail+1)); failed="$failed $n"; continue; }
  docker exec "$C" timeout "$TMO" bash "/tmp/$n.sh" >"$OUT/$n.out" 2>&1
  rc=$?
  bad=""
  [ "$rc" -ne 0 ] && bad="çıkış kodu $rc"
  [ -s "$OUT/$n.out" ] || bad="${bad:+$bad, }çıktı boş"
  grep -q '^FAIL' "$OUT/$n.out" && bad="${bad:+$bad, }FAIL satırı var"
  if [ -n "$bad" ]; then
    echo "BAŞARISIZ $n ($bad)"; fail=$((fail+1)); failed="$failed $n"
  else
    echo "GEÇTİ     $n"; pass=$((pass+1))
    [ "$UPDATE" = 1 ] && cp "$OUT/$n.out" "$n.out"
  fi
done
echo "---"
echo "geçen: $pass, başarısız: $fail; çıktılar: $OUT"
[ -n "$failed" ] && echo "başarısızlar:$failed"
[ "$fail" -eq 0 ]
