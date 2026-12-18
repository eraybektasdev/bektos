#!/usr/bin/env bash
# bektOS tek satırlık kurucu.
#   curl -fsSL https://github.com/eraybektasdev/bektos/releases/latest/download/get.sh | sudo bash
#   PANEL_DOMAIN=panel.ornek.com BEKTOS_VERSION=v0.1.0 sudo -E bash get.sh
#
# Betik GitHub Sürümü'nden tarball + SHA256SUMS indirir, SHA-256'yı DOĞRULAR (uyuşmazlıkta durur), geçici dizine
# açar ve paketin içindeki install/install.sh'ı çalıştırır. Bu betiğin kendisi dışında doğrulanmamış içerik çalıştırılmaz.
# Ortam: BEKTOS_VERSION (örn. v0.1.0; yoksa en son sürüm), BEKTOS_REPO (varsayılan eraybektasdev/bektos), PANEL_DOMAIN, PANEL_ADDR.
# Doğrulanan işletim sistemleri: Ubuntu 22.04/24.04, Debian 12. AlmaLinux/Rocky 9+ deneyseldir (docs/almalinux.md). Diğerlerinde uyarı verilir. arm64 deneyseldir (denenmedi).
set -euo pipefail
[ "$(id -u)" -eq 0 ] || { echo "root olarak çalıştırın (sudo)" >&2; exit 1; }
[ "$(uname -s)" = Linux ] || { echo "Yalnız Linux desteklenir" >&2; exit 1; }

REPO="${BEKTOS_REPO:-eraybektasdev/bektos}"
VERSION="${BEKTOS_VERSION:-}"
BASE="https://github.com/$REPO/releases"

if [ -r /etc/os-release ]; then
  # os-release VERSION değişkenini ezer; alt kabukta oku
  OS_ID="$(. /etc/os-release; echo "${ID:-}")"; OS_VER="$(. /etc/os-release; echo "${VERSION_ID:-}")"; OS_PRETTY="$(. /etc/os-release; echo "${PRETTY_NAME:-${ID:-}}")"
  case "$OS_ID:$OS_VER" in
    ubuntu:22.04|ubuntu:24.04|debian:12) ;;
    ubuntu:*|debian:*) echo "UYARI: $OS_PRETTY doğrulanmış sürümler arasında değil (Ubuntu 22.04/24.04, Debian 12); devam ediliyor." >&2 ;;
    *)
      OS_LIKE="$(. /etc/os-release; echo "${ID_LIKE:-}")"
      case " $OS_LIKE " in
        *" rhel "*|*" fedora "*)
          case "${OS_VER%%.*}" in
            9|10) echo "UYARI: $OS_PRETTY (RHEL ailesi) desteği deneyseldir; yalnızca denenen özellikler çalışır (docs/almalinux.md)." >&2 ;;
            *) echo "Desteklenmeyen sürüm: $OS_PRETTY (RHEL ailesinde 9 ve 10 denenir)" >&2; exit 1 ;;
          esac ;;
        *) echo "Desteklenmeyen OS: ${OS_ID:-bilinmiyor} (Ubuntu/Debian ve AlmaLinux/Rocky 9+)" >&2; exit 1 ;;
      esac ;;
  esac
else
  echo "/etc/os-release yok; desteklenmeyen sistem" >&2; exit 1
fi

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64; echo "UYARI: arm64 deneyseldir ve gerçek sunucuda denenmedi." >&2 ;;
  *) echo "Desteklenmeyen mimari: $(uname -m)" >&2; exit 1 ;;
esac

command -v curl >/dev/null || { echo "curl gerekli" >&2; exit 1; }
command -v sha256sum >/dev/null || { echo "sha256sum gerekli" >&2; exit 1; }

if [ -z "$VERSION" ]; then
  # /releases/latest yönlendirmesinin son adresinden etiketi oku (API anahtarı gerekmez)
  LOC="$(curl -fsSL --proto '=https' -o /dev/null -w '%{url_effective}' "$BASE/latest")" || { echo "En son sürüm çözülemedi (depo özel olabilir)" >&2; exit 1; }
  VERSION="${LOC##*/}"
fi
echo "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([-+.][0-9A-Za-z.-]+)?$' || { echo "Geçersiz sürüm etiketi: $VERSION" >&2; exit 1; }

NAME="bektos-${VERSION}-linux-${ARCH}"
TMP="$(mktemp -d /var/tmp/bektos-get.XXXXXX)"; trap 'rm -rf "$TMP"' EXIT
echo "İndiriliyor: $NAME.tar.gz"
curl -fsSL --proto '=https' --max-filesize 400000000 -o "$TMP/$NAME.tar.gz" "$BASE/download/$VERSION/$NAME.tar.gz"
curl -fsSL --proto '=https' --max-filesize 1000000 -o "$TMP/SHA256SUMS" "$BASE/download/$VERSION/SHA256SUMS"

# SHA-256 doğrulaması: SHA256SUMS içinde bu dosyaya ait satır ZORUNLU; uyuşmazlıkta kurulum iptal edilir.
WANT="$(awk -v f="$NAME.tar.gz" '$2==f || $2=="*"f {print $1; exit}' "$TMP/SHA256SUMS")"
[ -n "$WANT" ] || { echo "SHA256SUMS içinde $NAME.tar.gz yok; iptal" >&2; exit 1; }
echo "$WANT  $TMP/$NAME.tar.gz" | sha256sum -c - >/dev/null || { echo "SHA-256 uyuşmuyor; kurulum iptal edildi" >&2; exit 1; }
echo "SHA-256 doğrulandı."

mkdir "$TMP/x"
tar -xzf "$TMP/$NAME.tar.gz" -C "$TMP/x" --no-same-owner --no-same-permissions
SRC="$TMP/x/$NAME"
[ -x "$SRC/install/install.sh" ] || [ -f "$SRC/install/install.sh" ] || { echo "Pakette install/install.sh yok" >&2; exit 1; }
# PANEL_DOMAIN / PANEL_ADDR ortamdan install.sh'a aynen geçer
cd "$SRC"
exec bash install/install.sh "$SRC/bin"
