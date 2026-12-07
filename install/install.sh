#!/usr/bin/env bash
# bektOS kurulum scripti (Ubuntu 24.04 / Debian 12+, temiz sunucu). Kullanım: sudo ./install.sh [bin-dizini]
set -euo pipefail
[ "$(id -u)" -eq 0 ] || { echo "root olarak çalıştırın (sudo)"; exit 1; }
. /etc/os-release
case "$ID" in ubuntu|debian) ;; *) echo "Desteklenmeyen OS: $ID (şimdilik Ubuntu/Debian)"; exit 1;; esac

BINDIR="${1:-./bin}"
ADDR="${PANEL_ADDR:-127.0.0.1:8443}"
PANEL_DOMAIN="${PANEL_DOMAIN:-}"        # örn. panel.ornek.com: panel HTTPS ile (Caddy, otomatik SSL) yayınlanır
PANEL_FLAGS=""
if [ -n "$PANEL_DOMAIN" ]; then
  echo "$PANEL_DOMAIN" | grep -Eq '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$' || { echo "Geçersiz PANEL_DOMAIN"; exit 1; }
  case "$ADDR" in 127.0.0.1:*|"[::1]:"*) ;; *) echo "PANEL_DOMAIN ile PANEL_ADDR loopback olmalı (127.0.0.1:PORT)"; exit 1;; esac
  PANEL_FLAGS="-secure-cookies -trust-proxy"
fi
for b in paneld panel-agent; do [ -x "$BINDIR/$b" ] || { echo "Bulunamadı: $BINDIR/$b"; exit 1; }; done

export DEBIAN_FRONTEND=noninteractive
apt-get update -y
apt-get install -y curl acl cron nftables fail2ban mariadb-server php-cli php-fpm php-mysql php-curl php-gd php-mbstring php-xml php-zip php-intl php-imagick zip unzip \
  debian-keyring debian-archive-keyring apt-transport-https gpg
if ! command -v caddy >/dev/null; then
  curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
  curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > /etc/apt/sources.list.d/caddy-stable.list
  apt-get update -y && apt-get install -y caddy
fi
if ! command -v node >/dev/null || [ "$(node -p 'process.versions.node.split(".")[0]')" -lt 20 ]; then
  apt-get install -y git
  curl -fsSL https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key | gpg --dearmor -o /usr/share/keyrings/nodesource.gpg
  echo "deb [signed-by=/usr/share/keyrings/nodesource.gpg] https://deb.nodesource.com/node_22.x nodistro main" > /etc/apt/sources.list.d/nodesource.list
  apt-get update -y && apt-get install -y nodejs
fi
apt-get install -y git
if ! command -v wp >/dev/null; then
  curl -fsSL -o /usr/local/bin/wp https://raw.githubusercontent.com/wp-cli/builds/gh-pages/phar/wp-cli.phar
  chmod 0755 /usr/local/bin/wp
fi

mkdir -p /srv/sites /etc/caddy/sites
chmod 0755 /srv/sites
cat > /etc/caddy/Caddyfile <<CADDY
{
	# global seçenekler buraya
}
import /etc/caddy/sites/*.caddy
CADDY
if [ -n "$PANEL_DOMAIN" ]; then
  cat > /etc/caddy/sites/_panel.caddy <<CADDY
${PANEL_DOMAIN} {
	encode zstd gzip
	header {
		Strict-Transport-Security "max-age=31536000"
		X-Content-Type-Options nosniff
		-Server
	}
	reverse_proxy ${ADDR}
}
CADDY
fi
systemctl enable --now caddy mariadb $(systemctl list-unit-files --no-legend "php*-fpm.service" | awk "{print \$1}")
systemctl reload caddy || systemctl restart caddy

id bektos >/dev/null 2>&1 || useradd --system --home /var/lib/bektos --shell /usr/sbin/nologin bektos
install -d -o bektos -g bektos -m 0750 /var/lib/bektos
install -m 0755 "$BINDIR/paneld" /usr/local/bin/paneld
install -m 0755 "$BINDIR/panel-agent" /usr/local/bin/panel-agent

cat > /etc/systemd/system/bektos-agent.service <<UNIT
[Unit]
Description=bektOS privileged agent (root)
After=network-online.target mariadb.service

[Service]
ExecStart=/usr/local/bin/panel-agent -socket /run/bektos/agent.sock -group bektos
RuntimeDirectory=bektos
RuntimeDirectoryMode=0750
Restart=on-failure
PrivateTmp=true

[Install]
WantedBy=multi-user.target
UNIT

cat > /etc/systemd/system/bektos.service <<UNIT
[Unit]
Description=bektOS hosting panel
After=bektos-agent.service
Requires=bektos-agent.service

[Service]
User=bektos
ExecStart=/usr/local/bin/paneld -addr ${ADDR} ${PANEL_FLAGS} -db /var/lib/bektos/bektos.db -agent-socket /run/bektos/agent.sock
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/bektos

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl enable --now bektos-agent bektos
echo
if [ -n "$PANEL_DOMAIN" ]; then
  echo "Kurulum tamam. Panel: https://${PANEL_DOMAIN}  (alan adının A kaydı bu sunucuya yönlenmiş olmalı; SSL otomatik alınır)"
  echo "ÖNEMLİ: yönetici hesabını hemen oluşturun, ilk açılışta hesabı ilk giren oluşturur. Ardından Güvenlik bölümünden 2FA açın."
else
  echo "Kurulum tamam. Panel yalnızca bu sunucuda dinliyor: http://${ADDR}"
  echo "Erişim için SSH tüneli:  ssh -L 8443:127.0.0.1:8443 kullanici@SUNUCU  → http://localhost:8443"
  echo "HTTPS ile yayınlamak için: PANEL_DOMAIN=panel.ornek.com sudo ./install/install.sh"
  echo "İlk açılışta yönetici hesabını oluşturun."
fi
