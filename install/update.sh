#!/usr/bin/env bash
# bektOS güncelleme: yeni paneld + panel-agent binary'lerini kurar; açılmazsa eskisine döner.
# Kullanım: sudo ./update.sh <bin-dizini>            (dizinde paneld, panel-agent; isteğe bağlı SHA256SUMS)
#           sudo ./update.sh <https://.../bektos-<sürüm>-linux-<arch>.tar.gz> <beklenen-sha256>
set -euo pipefail
[ "$(id -u)" -eq 0 ] || { echo "root olarak çalıştırın (sudo)"; exit 1; }
SRC="${1:-}"; [ -n "$SRC" ] || { sed -n 2,5p "$0"; exit 1; }
TMP="$(mktemp -d /var/tmp/bektos-update.XXXXXX)"; trap 'rm -rf "$TMP"' EXIT

if [[ "$SRC" == https://* ]]; then
  SUM="${2:-}"; [ -n "$SUM" ] || { echo "İndirme için beklenen SHA-256 değeri zorunlu (ikinci argüman)"; exit 1; }
  curl -fsSL --proto '=https' --max-filesize 300000000 -o "$TMP/pkg.tar.gz" "$SRC"
  echo "$SUM  $TMP/pkg.tar.gz" | sha256sum -c - >/dev/null || { echo "SHA-256 uyuşmuyor; güncelleme iptal edildi"; exit 1; }
  mkdir "$TMP/new"; tar -xzf "$TMP/pkg.tar.gz" -C "$TMP/new" --no-same-owner --no-same-permissions
  BIN="$(dirname "$(find "$TMP/new" -name paneld -type f | head -1)")"
else
  BIN="$SRC"
  if [ -f "$BIN/SHA256SUMS" ]; then (cd "$BIN" && sha256sum -c SHA256SUMS >/dev/null) || { echo "SHA256SUMS doğrulanamadı"; exit 1; }; fi
fi
for b in paneld panel-agent; do [ -x "$BIN/$b" ] || { echo "Bulunamadı: $BIN/$b"; exit 1; }; done
# yeni binary çalışabilir mi (mimari/bağımlılık kontrolü)
"$BIN/paneld" -h >/dev/null 2>&1 || [ $? -le 2 ] || { echo "Yeni paneld çalıştırılamıyor"; exit 1; }

# >>> bektos-update-helpers (install/scripts_test.go bu bloğu çıkarıp dener; üst düzey komut içermemeli)
# Panelin gerçek dinleme adresi: kurulumda systemd biriminin ExecStart satırına (-addr) gömülür.
panel_addr_from_unit() { # $1: birim dosyası; stdout: -addr değeri (yoksa boş)
  sed -n 's/^ExecStart=.*[[:space:]]-addr[= ]\([^[:space:]]*\).*/\1/p' "$1" 2>/dev/null | head -1 || true
}
health_url() { # $1: dinleme adresi (":8443", "0.0.0.0:8443", "[::]:8443" curl için loopback'e çevrilir)
  local a="$1"
  case "$a" in
    :*) a="127.0.0.1$a" ;;
    0.0.0.0:*) a="127.0.0.1:${a#0.0.0.0:}" ;;
    "[::]:"*) a="[::1]:${a#\[::\]:}" ;;
  esac
  echo "http://$a/api/v1/health"
}
# Tutarlı SQLite yedeği: canlı dosya WAL kipinde olduğundan düz cp son işlemleri (-wal) kaçırır.
# sqlite3 .backup canlı veritabanından tutarlı bir kopya alır; yoksa/başarısızsa 2 döner (çağıran servisi durdurup kopyalar).
db_backup() { # $1: kaynak db, $2: hedef db
  command -v sqlite3 >/dev/null 2>&1 || return 2
  rm -f "$2"
  sqlite3 "$1" ".timeout 5000" ".backup '$2'" >/dev/null 2>&1 || { rm -f "$2"; return 2; }
  [ "$(sqlite3 "$2" 'PRAGMA quick_check;' 2>/dev/null)" = "ok" ] || { rm -f "$2"; return 2; }
}
# Servis DURMUŞKEN çağrılır: db ile varsa -wal/-shm dosyalarını kopyalar.
db_copy_files() { # $1: kaynak db, $2: hedef db
  local s
  cp -p "$1" "$2" || return 1
  for s in -wal -shm; do if [ -f "$1$s" ]; then cp -p "$1$s" "$2$s" || return 1; fi; done
}
# Yedeği canlı konuma geri koyar (servis durmuşken). Canlı -wal/-shm silinir: yeni sürümün yazdıkları eski dosyayla karışmasın.
db_restore() { # $1: yedek db, $2: canlı db
  local s
  rm -f "$2" "$2-wal" "$2-shm"
  cp -p "$1" "$2" || return 1
  for s in -wal -shm; do if [ -f "$1$s" ]; then cp -p "$1$s" "$2$s" || return 1; fi; done
  for s in "" -wal -shm; do if [ -f "$2$s" ]; then chown bektos:bektos "$2$s" 2>/dev/null || true; fi; done
}
# Zaman damgalı yedek dizinlerinden en yeni N tanesini bırakır.
prune_backups() { # $1: kök dizin, $2: tutulacak sayı
  local d
  for d in $(ls -1d "$1"/[0-9]*-[0-9]* 2>/dev/null | sort -r | awk -v n="$2" 'NR>n'); do rm -rf "$d"; done
}
# <<< bektos-update-helpers

# Yedekler zaman damgalı dizinlere alınır (her güncelleme bir öncekini ezmez); yalnız root okur (DB gizli bilgi içerir).
BAKROOT=/var/lib/bektos/update-backup
BAK="$BAKROOT/$(date +%Y%m%d-%H%M%S)"
( umask 077; mkdir -p "$BAK" ); chmod 0700 "$BAKROOT" "$BAK"
DB=/var/lib/bektos/bektos.db
for b in paneld panel-agent; do cp -p "/usr/local/bin/$b" "$BAK/$b"; done
HAVE_DB=0
if [ -f "$DB" ]; then
  if db_backup "$DB" "$BAK/bektos.db"; then
    HAVE_DB=1
  else
    echo "sqlite3 ile yedek alınamadı; tutarlı kopya için panel kısa süre durdurulup dosyalar kopyalanıyor…"
    systemctl stop bektos
    if db_copy_files "$DB" "$BAK/bektos.db"; then HAVE_DB=1; fi
    systemctl start bektos || true
    [ "$HAVE_DB" -eq 1 ] || { echo "Veritabanı yedeği alınamadı; güncelleme iptal edildi."; exit 1; }
  fi
fi
echo "Eski sürüm yedeklendi: $BAK"

# Vekil sırrı (denetim 4. küme): bu sürümden itibaren paneld X-Forwarded-For'a yalnız Caddy'nin eklediği
# X-Bektos-Proxy sırrı varsa güvenir. Eski kurulumların panel vhost'una sır eklenir; eklenemezse uyarılır
# (o durumda panel istemci adresi olarak 127.0.0.1 görür: hız sınırı ortaklaşır, IP kısıtlı token'lar reddedilir).
PC=/etc/caddy/sites/_panel.caddy
if [ -f "$PC" ] && ! grep -q 'X-Bektos-Proxy' "$PC"; then
  if [ ! -s /var/lib/bektos/proxy-secret ]; then
    ( umask 077; head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' > /var/lib/bektos/proxy-secret.tmp )
    chown bektos:bektos /var/lib/bektos/proxy-secret.tmp && mv /var/lib/bektos/proxy-secret.tmp /var/lib/bektos/proxy-secret
  fi
  SEC="$(cat /var/lib/bektos/proxy-secret)"
  cp -p "$PC" "$BAK/_panel.caddy"
  awk -v sec="$SEC" '!done && /^[ \t]*reverse_proxy [^ \t{]+[ \t]*$/ { ind=$0; sub(/reverse_proxy.*/, "", ind); a=$0; sub(/^[ \t]*reverse_proxy /, "", a); sub(/[ \t]*$/, "", a); print ind "reverse_proxy " a " {"; print ind "\theader_up X-Bektos-Proxy " sec; print ind "}"; done=1; next } { print }' "$PC" > "$PC.tmp"
  if grep -q 'X-Bektos-Proxy' "$PC.tmp"; then
    chown root:caddy "$PC.tmp" 2>/dev/null || true; chmod 0640 "$PC.tmp"; mv "$PC.tmp" "$PC"
    if caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 && systemctl reload caddy; then
      echo "Panel vhost'una vekil sırrı eklendi ($PC)."
    else
      cp -p "$BAK/_panel.caddy" "$PC"; systemctl reload caddy || true
      echo "UYARI: $PC güncellenemedi (Caddy doğrulaması başarısız), eski hali geri kondu. reverse_proxy bloğuna elle ekleyin: header_up X-Bektos-Proxy </var/lib/bektos/proxy-secret içeriği>"
    fi
  else
    rm -f "$PC.tmp"
    echo "UYARI: $PC içinde tek satırlık reverse_proxy bulunamadı; reverse_proxy bloğuna elle ekleyin: header_up X-Bektos-Proxy </var/lib/bektos/proxy-secret içeriği>"
  fi
fi

for b in paneld panel-agent; do install -m 0755 "$BIN/$b" "/usr/local/bin/$b.new"; mv "/usr/local/bin/$b.new" "/usr/local/bin/$b"; done
systemctl restart bektos-agent bektos

# Sağlık adresi: PANEL_ADDR verilmişse o, yoksa kurulu birimin -addr değeri, yoksa varsayılan.
ADDR="${PANEL_ADDR:-}"
[ -n "$ADDR" ] || ADDR="$(panel_addr_from_unit /etc/systemd/system/bektos.service)"
HEALTH="$(health_url "${ADDR:-127.0.0.1:8443}")"
ok=0
for i in $(seq 1 20); do
  sleep 1
  if curl -fsS -m 3 "$HEALTH" >/dev/null 2>&1; then ok=1; break; fi
done
if [ "$ok" -ne 1 ]; then
  echo "Yeni sürüm yanıt vermedi ($HEALTH); eski sürüme dönülüyor…"
  systemctl stop bektos bektos-agent || true
  for b in paneld panel-agent; do install -m 0755 "$BAK/$b" "/usr/local/bin/$b.new"; mv "/usr/local/bin/$b.new" "/usr/local/bin/$b"; done
  if [ "$HAVE_DB" -eq 1 ]; then
    # Yeni sürüm şemayı geçirmiş olabilir: veritabanı da güncelleme öncesi haline döner (bu arada yazılanlar kaybolur).
    [ -f "$DB" ] && cp -p "$DB" "$BAK/bektos.db.basarisiz-surum" 2>/dev/null || true
    if db_restore "$BAK/bektos.db" "$DB"; then echo "Veritabanı güncelleme öncesi yedekten geri yüklendi."; else echo "UYARI: veritabanı geri yüklenemedi; elle geri koyun: $BAK/bektos.db"; fi
  fi
  systemctl start bektos-agent bektos
  echo "Eski sürüme dönüldü. Yedek: $BAK"
  exit 1
fi
prune_backups "$BAKROOT" 5
echo "Güncelleme tamam. Geri dönmek için: systemctl stop bektos bektos-agent && cp -p $BAK/paneld $BAK/panel-agent /usr/local/bin/ && rm -f $DB $DB-wal $DB-shm && cp -p $BAK/bektos.db $DB && chown bektos:bektos $DB && systemctl start bektos-agent bektos"
