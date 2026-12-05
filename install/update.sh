#!/usr/bin/env bash
# bektOS güncelleme: yeni paneld + panel-agent binary'lerini kurar; açılmazsa eskisine döner.
# Kullanım: sudo ./update.sh <bin-dizini>            (dizinde paneld, panel-agent; isteğe bağlı SHA256SUMS)
#           sudo ./update.sh <https://.../bektos-linux-ARCH.tar.gz> <beklenen-sha256>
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

BAK=/var/lib/bektos/update-backup; mkdir -p "$BAK"
for b in paneld panel-agent; do cp -p "/usr/local/bin/$b" "$BAK/$b"; done
[ -f /var/lib/bektos/bektos.db ] && cp -p /var/lib/bektos/bektos.db "$BAK/bektos.db"
echo "Eski sürüm yedeklendi: $BAK"

for b in paneld panel-agent; do install -m 0755 "$BIN/$b" "/usr/local/bin/$b.new"; mv "/usr/local/bin/$b.new" "/usr/local/bin/$b"; done
systemctl restart bektos-agent bektos

ok=0
for i in $(seq 1 20); do
  sleep 1
  if curl -fsS -m 3 "http://${PANEL_ADDR:-127.0.0.1:8443}/api/v1/health" >/dev/null 2>&1; then ok=1; break; fi
done
if [ "$ok" -ne 1 ]; then
  echo "Yeni sürüm yanıt vermedi; eski sürüme dönülüyor…"
  for b in paneld panel-agent; do install -m 0755 "$BAK/$b" "/usr/local/bin/$b.new"; mv "/usr/local/bin/$b.new" "/usr/local/bin/$b"; done
  systemctl restart bektos-agent bektos
  echo "Eski sürüme dönüldü. (Veritabanı yedeği: $BAK/bektos.db — yeni sürüm şemayı değiştirdiyse gerekebilir.)"
  exit 1
fi
echo "Güncelleme tamam. Geri dönmek için: cp -p $BAK/paneld $BAK/panel-agent /usr/local/bin/ && systemctl restart bektos-agent bektos"
