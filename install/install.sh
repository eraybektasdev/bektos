#!/usr/bin/env bash
# bektOS kurulum scripti (Ubuntu 24.04 / Debian 12+ ve AlmaLinux/Rocky 9+ [deneysel], temiz sunucu). Kullanım: sudo ./install.sh [bin-dizini]
set -euo pipefail
[ "$(id -u)" -eq 0 ] || { echo "root olarak çalıştırın (sudo)"; exit 1; }
. /etc/os-release
# PKG: paket yöneticisi ailesi. apt = Ubuntu/Debian; dnf = RHEL ailesi (AlmaLinux, Rocky; ID_LIKE içinde rhel/fedora).
PKG=""
case "$ID" in
  ubuntu|debian) PKG=apt ;;
  *) case " ${ID_LIKE:-} " in *" rhel "*|*" fedora "*) PKG=dnf ;; esac ;;
esac
[ -n "$PKG" ] || { echo "Desteklenmeyen OS: $ID (Ubuntu/Debian ve AlmaLinux/Rocky 9+)"; exit 1; }
if [ "$PKG" = dnf ]; then
  [ "${VERSION_ID%%.*}" -ge 9 ] 2>/dev/null || { echo "RHEL ailesinde en az sürüm 9 gerekir (bulunan: ${VERSION_ID:-?})"; exit 1; }
  echo "UYARI: AlmaLinux/Rocky desteği deneyseldir (docs/almalinux.md): yalnızca denenen özellikler çalışır."
fi

# >>> bektos-install-helpers (install/scripts_test.go bu bloğu çıkarıp dener; üst düzey komut içermemeli)
# Yeniden çalıştırmada mevcut kurulumun ayarları ortam değişkeni verilmediyse korunur: aksi halde birim
# -secure-cookies/-trust-proxy bayraklarını ve -addr değerini kaybeder, panel vhost'u bayat kalırdı.
panel_addr_from_unit() { # $1: birim dosyası; stdout: -addr değeri (yoksa boş)
  sed -n 's/^ExecStart=.*[[:space:]]-addr[= ]\([^[:space:]]*\).*/\1/p' "$1" 2>/dev/null | head -1 || true
}
unit_has_flag() { # $1: birim dosyası, $2: bayrak (örn. -trust-proxy)
  grep -Eq "^ExecStart=.*[[:space:]]$2([[:space:]]|\$)" "$1" 2>/dev/null
}
panel_domain_from_caddy() { # $1: _panel.caddy; stdout: ilk "alan.adı {" satırındaki alan adı (yoksa boş)
  sed -n 's/^\([A-Za-z0-9.-][A-Za-z0-9.-]*\)[[:space:]]*{[[:space:]]*$/\1/p' "$1" 2>/dev/null | head -1 | tr 'A-Z' 'a-z' || true
}
# <<< bektos-install-helpers

BINDIR="${1:-./bin}"
UNIT_F=/etc/systemd/system/bektos.service
PANEL_CADDY=/etc/caddy/sites/_panel.caddy
ADDR="${PANEL_ADDR:-127.0.0.1:8443}"
PANEL_DOMAIN="${PANEL_DOMAIN:-}"        # örn. panel.ornek.com: panel HTTPS ile (Caddy, otomatik SSL) yayınlanır
PANEL_FLAGS=""
if [ -z "${PANEL_ADDR:-}" ]; then
  PREV_ADDR="$(panel_addr_from_unit "$UNIT_F")"
  if [ -n "$PREV_ADDR" ]; then ADDR="$PREV_ADDR"; echo "Mevcut panel adresi korundu: $ADDR (değiştirmek için PANEL_ADDR verin)"; fi
fi
if [ -z "$PANEL_DOMAIN" ]; then
  PREV_DOMAIN="$(panel_domain_from_caddy "$PANEL_CADDY")"
  if [ -n "$PREV_DOMAIN" ]; then PANEL_DOMAIN="$PREV_DOMAIN"; echo "Mevcut panel alan adı korundu: $PANEL_DOMAIN (değiştirmek için PANEL_DOMAIN verin)"; fi
fi
if [ -n "$PANEL_DOMAIN" ]; then
  echo "$PANEL_DOMAIN" | grep -Eq '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$' || { echo "Geçersiz PANEL_DOMAIN"; exit 1; }
  case "$ADDR" in 127.0.0.1:*|"[::1]:"*) ;; *) echo "PANEL_DOMAIN ile PANEL_ADDR loopback olmalı (127.0.0.1:PORT)"; exit 1;; esac
  PANEL_FLAGS="-secure-cookies -trust-proxy"
fi
# Önceki birimde olup yukarıda yeniden üretilmeyen bayraklar (alan adsız elle kurulmuş vekil düzeni) düşürülmez.
for f in -secure-cookies -trust-proxy; do
  case " $PANEL_FLAGS " in *" $f "*) ;; *) if unit_has_flag "$UNIT_F" "$f"; then PANEL_FLAGS="${PANEL_FLAGS:+$PANEL_FLAGS }$f"; echo "Mevcut bayrak korundu: $f"; fi ;; esac
done
for b in paneld panel-agent; do [ -x "$BINDIR/$b" ] || { echo "Bulunamadı: $BINDIR/$b"; exit 1; }; done

if [ "$PKG" = apt ]; then
  export DEBIAN_FRONTEND=noninteractive
  # Yeni açılmış sunucuda unattended-upgrades apt kilidini dakikalarca tutabilir (gerçek sunucuda "E: Could not get lock",
  # çıkış kodu 100): kilit düşene kadar bekle, hemen vazgeçme.
  apt-get() { command apt-get -o DPkg::Lock::Timeout=600 "$@"; }
  apt-get update -y
  apt-get install -y curl acl cron nftables fail2ban mariadb-server sqlite3 php-cli php-fpm php-mysql php-curl php-gd php-mbstring php-xml php-zip php-intl php-imagick zip unzip \
    debian-keyring debian-archive-keyring apt-transport-https gpg
  # Üçüncü taraf apt anahtarını yalnız beklenen parmak iziyle kabul eder (kök olarak paket kurulumunu bu anahtar yönetir).
  # Kullanım: fetch_apt_key URL PARMAK_İZİ ÇIKTI_DOSYASI [curl-seçenekleri...]
  fetch_apt_key() {
    local url="$1" want="$2" out="$3" tmp got; shift 3
    tmp="$(mktemp)"
    curl -fsSL "$@" "$url" -o "$tmp" || { rm -f "$tmp"; echo "Anahtar indirilemedi: $url"; exit 1; }
    got="$(gpg --show-keys --with-colons "$tmp" 2>/dev/null | awk -F: '$1=="pub"{p=1;next} p&&$1=="fpr"{print $10; exit}')"
    if [ "$got" != "$want" ]; then rm -f "$tmp"; echo "Anahtar parmak izi uyuşmuyor ($url): beklenen $want, gelen ${got:-yok}"; exit 1; fi
    gpg --dearmor < "$tmp" > "$out"; rm -f "$tmp"
  }
  if ! command -v caddy >/dev/null; then
    fetch_apt_key 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' 65760C51EDEA2017CEA2CA15155B6D79CA56EA34 /usr/share/keyrings/caddy-stable-archive-keyring.gpg -1
    curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > /etc/apt/sources.list.d/caddy-stable.list
    apt-get update -y && apt-get install -y caddy
  fi
  if ! command -v node >/dev/null || [ "$(node -p 'process.versions.node.split(".")[0]')" -lt 20 ]; then
    apt-get install -y git
    fetch_apt_key https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key 6F71F525282841EEDAF851B42F59B5F99B1BE0B4 /usr/share/keyrings/nodesource.gpg
    echo "deb [signed-by=/usr/share/keyrings/nodesource.gpg] https://deb.nodesource.com/node_22.x nodistro main" > /etc/apt/sources.list.d/nodesource.list
    apt-get update -y && apt-get install -y nodejs
  fi
  apt-get install -y git
else
  # RHEL ailesi: yalnızca dağıtımın kendi depoları (AppStream/BaseOS) + EPEL (yalnız caddy ve fail2ban için).
  # PHP/Node/MariaDB dağıtımın sunduğu tek sürümdür; panel Remi gibi üçüncü taraf PHP deposu eklemez.
  dnf() { command dnf -y -q "$@"; }
  dnf install epel-release
  dnf install dnf-plugins-core
  dnf config-manager --set-enabled crb 2>/dev/null || /usr/bin/crb enable >/dev/null 2>&1 || true
  dnf install curl acl tar gzip procps-ng iproute openssl which cronie nftables fail2ban mariadb-server sqlite php-cli php-fpm php-mysqlnd php-gd php-mbstring php-xml php-intl php-pecl-zip php-pecl-imagick zip unzip \
    caddy nodejs git policycoreutils-python-utils dnf-utils
  if [ "$(node -p 'process.versions.node.split(".")[0]')" -lt 20 ]; then echo "Node.js 20+ gerekir (dağıtımın nodejs paketi: $(node -v))"; exit 1; fi
  # Debian'ın MariaDB paketi yalnızca 127.0.0.1'i dinler; RHEL ailesinde varsayılan 0.0.0.0'dır (3306 internete açık kalırdı).
  # 98-... , panelin isteğe bağlı 99-bektos-remote.cnf dosyasından önce okunur (uzaktan erişim açılırsa o kazanır).
  mkdir -p /etc/my.cnf.d
  printf '# bektOS: MariaDB yalnızca yerel dinler; uzaktan erişim panelden açılır (99-bektos-remote.cnf)\n[mysqld]\nbind-address = 127.0.0.1\n' > /etc/my.cnf.d/98-bektos-local.cnf
fi
# wp-cli sürüm ve sha256 ile sabitlenir (değişebilen bir daldan indirilmez); sağlama toplamı tutmazsa kurulum durur.
# Sürüm yükseltmek için: https://github.com/wp-cli/wp-cli/releases adresindeki .phar.sha256 değerini buraya yazın.
WP_CLI_VERSION=3.0.1
WP_CLI_SHA256=9fa301a5a49818abc77f5a0c70656978487cefc53150c1abc3ac2562d733a161
if ! command -v wp >/dev/null; then
  WP_TMP="$(mktemp)"
  curl -fsSL -o "$WP_TMP" "https://github.com/wp-cli/wp-cli/releases/download/v${WP_CLI_VERSION}/wp-cli-${WP_CLI_VERSION}.phar" || { rm -f "$WP_TMP"; echo "wp-cli indirilemedi"; exit 1; }
  echo "${WP_CLI_SHA256}  ${WP_TMP}" | sha256sum -c --status - || { rm -f "$WP_TMP"; echo "wp-cli sağlama toplamı uyuşmuyor; kurulum durduruldu"; exit 1; }
  install -m 0755 "$WP_TMP" /usr/local/bin/wp; rm -f "$WP_TMP"
fi

mkdir -p /srv/sites /etc/caddy/sites
chmod 0755 /srv/sites
if [ "$PKG" = dnf ]; then
  # SELinux zorlayıcı KALIR (kapatılmaz). Site dizinleri web sunucusu/PHP-FPM bağlamında okunup yazılabilsin diye
  # etiketlenir; PHP'nin giden bağlantı ve veritabanı bağlantısı boolean'larla açılır. Politika modülü yazılmaz.
  if command -v getenforce >/dev/null && [ "$(getenforce)" != Disabled ]; then
    semanage fcontext -a -t httpd_sys_rw_content_t '/srv/sites(/.*)?' 2>/dev/null || semanage fcontext -m -t httpd_sys_rw_content_t '/srv/sites(/.*)?' 2>/dev/null
    # systemd (init_t) httpd_sys_rw_content_t dosyasını okuyamaz; Node birimlerinin EnvironmentFile'ı (site kökündeki .env) ve `current` bağlantısı etc_t olmalı
    semanage fcontext -a -t etc_t '/srv/sites/[^/]+/(\.env|current)' 2>/dev/null || semanage fcontext -m -t etc_t '/srv/sites/[^/]+/(\.env|current)' 2>/dev/null
    # Caddy (httpd_t) erişim günlüğünü /var/log/caddy altına yazar; varsayılan var_log_t'ye yazamaz (yeniden yükleme 'permission denied' ile düşer)
    semanage fcontext -a -t httpd_log_t '/var/log/caddy(/.*)?' 2>/dev/null || semanage fcontext -m -t httpd_log_t '/var/log/caddy(/.*)?' 2>/dev/null
    mkdir -p /var/log/caddy; restorecon -RF /var/log/caddy 2>/dev/null || true
    restorecon -RF /srv/sites
    setsebool -P httpd_can_network_connect=1 httpd_can_network_connect_db=1
  fi
  # PHP-FPM site soketleri /run/php altında durur (Debian düzeni; panel kodu bu yolu bekler). RHEL'de bu dizin yoktur:
  # her açılışta tmpfiles ile oluşturulur ve SELinux'ta /run/php-fpm ile aynı etiketi alır (httpd_var_run_t).
  printf 'd /run/php 0755 root root -\n' > /etc/tmpfiles.d/bektos-php.conf
  if command -v getenforce >/dev/null && [ "$(getenforce)" != Disabled ]; then
    semanage fcontext -a -e /run/php-fpm /run/php 2>/dev/null || true
  fi
  systemd-tmpfiles --create /etc/tmpfiles.d/bektos-php.conf
  command -v restorecon >/dev/null && restorecon -R /run/php || true
  # firewalld açıksa web portlarını aç (kapalıysa dokunulmaz; panelin kendi nftables tablosu ayrı çalışır).
  if systemctl is-active --quiet firewalld; then
    firewall-cmd --permanent --add-service=http --add-service=https >/dev/null && firewall-cmd --reload >/dev/null
  fi
fi
# Mevcut Caddyfile siteler dizinini zaten içe aktarıyorsa (yönetici global seçenekleri eklemiş olabilir) dokunulmaz;
# aksi halde (paket varsayılanı gibi) önce yedeklenir, sonra bizim şablon yazılır.
if ! grep -Eqs '^[[:space:]]*import[[:space:]]+/etc/caddy/sites/\*\.caddy' /etc/caddy/Caddyfile; then
  [ ! -f /etc/caddy/Caddyfile ] || cp -p /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.bektos-bak-$(date +%Y%m%d-%H%M%S)"
  cat > /etc/caddy/Caddyfile <<CADDY
{
	# global seçenekler buraya
}
import /etc/caddy/sites/*.caddy
CADDY
fi
# Caddy yönetim API'si varsayılan olarak 127.0.0.1:2019'da KİMLİKSİZ dinler (sunucudaki her yerel süreç yapılandırmayı,
# sırlar dahil, okuyup değiştirebilir). Yalnız caddy kullanıcısına (ve root'a) açık bir unix sokete taşınır; panel Caddy'yi
# yalnız `systemctl reload caddy` ile yeniden yükler, o da `caddy reload` ile bu adresi Caddyfile'dan okur.
mkdir -p /etc/systemd/system/caddy.service.d
printf '[Service]\nRuntimeDirectory=caddy\nRuntimeDirectoryMode=0750\n' > /etc/systemd/system/caddy.service.d/bektos-admin.conf
CADDY_ADMIN_CHANGED=0
if ! grep -Eqs '^[[:space:]]*admin[[:space:]]' /etc/caddy/Caddyfile; then
  cp -p /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.bektos-bak-$(date +%Y%m%d-%H%M%S)"
  if grep -Eqs '^\{[[:space:]]*$' /etc/caddy/Caddyfile; then
    sed -i '0,/^{[[:space:]]*$/s||{\n\tadmin unix//run/caddy/admin.sock\|0600|' /etc/caddy/Caddyfile
  else
    printf '{\n\tadmin unix//run/caddy/admin.sock|0600\n}\n' | cat - /etc/caddy/Caddyfile > /etc/caddy/Caddyfile.tmp && mv /etc/caddy/Caddyfile.tmp /etc/caddy/Caddyfile
  fi
  CADDY_ADMIN_CHANGED=1
fi
systemctl daemon-reload
# Kiracı site yapılandırmaları (basic_auth özetleri, tüm alan adları) ve PHP-FPM havuzları yalnız root/caddy okusun;
# panel-agent açılışta ve her yazımda aynısını uygular, bu yalnız ilk kurulum ve eski dosyalar için.
if getent group caddy >/dev/null; then
  chown root:caddy /etc/caddy/sites && chmod 0750 /etc/caddy/sites
  find /etc/caddy/sites -maxdepth 1 -name '*.caddy' -exec chown root:caddy {} + -exec chmod 0640 {} + 2>/dev/null || true
fi
id bektos >/dev/null 2>&1 || useradd --system --home /var/lib/bektos --shell /usr/sbin/nologin bektos
install -d -o bektos -g bektos -m 0750 /var/lib/bektos
# rastgele sır üretir (onaltılık, 48 karakter); dosya yalnız bektos kullanıcısına açık (0600)
newsecret() { [ -s "$1" ] && return 0; ( umask 077; head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$1.tmp" ); chown bektos:bektos "$1.tmp"; mv "$1.tmp" "$1"; }
# Tek kullanımlık ilk kurulum belirteci: panel, hiç yönetici yokken /setup'ta bunu ister ve ilk hesap açılınca siler.
[ -f /var/lib/bektos/bektos.db ] || newsecret /var/lib/bektos/setup-token
if [ -n "$PANEL_DOMAIN" ]; then
  # Vekil sırrı: Caddy her isteğe X-Bektos-Proxy olarak ekler (istemcinin aynı adlı başlığını ezer); panel
  # yalnız bu sırrı taşıyan loopback isteğinde X-Forwarded-For'a güvenir. Sunucudaki başka süreçler
  # 127.0.0.1:PORT'a doğrudan bağlanıp sahte X-Forwarded-For yollayamaz.
  newsecret /var/lib/bektos/proxy-secret
  PROXY_SECRET="$(cat /var/lib/bektos/proxy-secret)"
  ( umask 027; cat > /etc/caddy/sites/_panel.caddy.tmp <<CADDY
${PANEL_DOMAIN} {
	encode zstd gzip
	header {
		Strict-Transport-Security "max-age=31536000"
		X-Content-Type-Options nosniff
		-Server
	}
	reverse_proxy ${ADDR} {
		header_up X-Bektos-Proxy ${PROXY_SECRET}
	}
}
CADDY
  )
  chown root:caddy /etc/caddy/sites/_panel.caddy.tmp && chmod 0640 /etc/caddy/sites/_panel.caddy.tmp
  mv /etc/caddy/sites/_panel.caddy.tmp /etc/caddy/sites/_panel.caddy
fi
systemctl enable --now caddy mariadb $(systemctl list-unit-files --no-legend "php*-fpm.service" | awk "{print \$1}")
# fail2ban paketi Ubuntu 22.04'te servisi kendiliğinden etkinleştirmiyor; panelin wp-login/posta jail'leri onsuz yüklenemez.
systemctl enable --now fail2ban
if [ "$CADDY_ADMIN_CHANGED" = 1 ] || [ ! -S /run/caddy/admin.sock ]; then systemctl restart caddy; else systemctl reload caddy || systemctl restart caddy; fi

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
systemctl enable bektos-agent bektos
# Yeniden çalıştırmada (ör. PANEL_DOMAIN eklemek) birim ve ikililer değişir; çalışan süreçler yeni bayrakları almak için yeniden başlatılmalı.
systemctl restart bektos-agent bektos
echo
# paneld hiç kullanıcı yokken belirteci kendisi de üretir; birkaç saniye bekleyip gösterilir.
for i in 1 2 3 4 5; do [ -s /var/lib/bektos/setup-token ] && break; sleep 1; done
SETUP_TOKEN=""; [ -s /var/lib/bektos/setup-token ] && SETUP_TOKEN="$(cat /var/lib/bektos/setup-token)"
if [ -n "$PANEL_DOMAIN" ]; then
  echo "Kurulum tamam. Panel: https://${PANEL_DOMAIN}  (alan adının A kaydı bu sunucuya yönlenmiş olmalı; SSL otomatik alınır)"
  # belirteç yalnız hiç kullanıcı yokken vardır; yeniden çalıştırmada yönetici zaten oluşmuştur, bu satır yanıltmasın
  [ -n "$SETUP_TOKEN" ] && echo "İlk yönetici hesabı yalnız kurulum belirteciyle oluşturulabilir. Ardından Güvenlik bölümünden 2FA açın."
else
  echo "Kurulum tamam. Panel yalnızca bu sunucuda dinliyor: http://${ADDR}"
  echo "Erişim için SSH tüneli:  ssh -L 8443:127.0.0.1:8443 kullanici@SUNUCU  → http://localhost:8443"
  echo "HTTPS ile yayınlamak için: PANEL_DOMAIN=panel.ornek.com sudo ./install/install.sh"
  [ -n "$SETUP_TOKEN" ] && echo "İlk açılışta yönetici hesabını oluşturun."
fi
if [ -n "$SETUP_TOKEN" ]; then
  echo "Kurulum belirteci (tek kullanımlık, kurulum ekranında istenir): ${SETUP_TOKEN}"
  echo "  (sunucuda /var/lib/bektos/setup-token dosyasında da var; ilk yönetici oluşunca silinir)"
fi
