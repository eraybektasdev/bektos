# Değişiklik geçmişi

Biçim [Keep a Changelog](https://keepachangelog.com/tr/1.1.0/) düzenindedir. Henüz etiketli bir sürüm yoktur.
Güncel durum ve doğrulama bilgisi için `docs/STATUS.md`.

## [Unreleased]

### Güvenlik
- Go 1.27.5'e geçildi (govulncheck: `net/http`, `http2`, `encoding/json` standart kütüphane açıkları); `postcss` >= 8.5.35 zorlandı (npm audit, yüksek).
- CI artık `gofmt`, `govulncheck`, `npm audit` ve `shellcheck` çalıştırıyor.

### Eklendi
- Sürüm altyapısı: `v*` etiketinde GitHub Actions ile linux/amd64 ve linux/arm64 paketleri, `SHA256SUMS` ve GitHub Sürümü (`.github/workflows/release.yml`); `install/get.sh` tek satırlık kurucu (SHA-256 doğrulamalı); `make release-tarball`, `make version`. Bu hat henüz gerçek bir etiketle denenmedi; depo özel olduğu için tek satırlık kurulum sürümler herkese açılana kadar çalışmaz. arm64 deneyseldir.

### Güvenlik
- Caddy yönetim API'si `127.0.0.1:2019` yerine yalnız `caddy` kullanıcısına açık unix sokette (`/run/caddy/admin.sock`, 0600); `install.sh` eski kurulumları da taşır.
- Panel sırları (Cloudflare/asistan/Wordfence anahtarları, webhook, dağıtım kancası sırrı, 2FA tohumları) SQLite'ta AES-256-GCM ile şifreli; anahtar `/var/lib/bektos/secrets.key`. Eski düz metin değerler açılışta otomatik şifrelenir.
- Caddy site yapılandırmaları `0640 root:caddy` (dizin 0750), PHP-FPM havuzları `0640 root:root`: site kullanıcıları (SFTP ana girişi, cron, ele geçirilmiş PHP) başka sitelerin yapılandırmasını ve panel sırlarını okuyamaz. panel-agent açılışta mevcut dosyaları aynı kurala çeker.
- `www.` vhost bloğu, `www` kesin NXDOMAIN ise yazılmıyor (Caddy'nin olmayan ad için sertifika denemesi kalktı).

### Değişti
- Yedek, geri yükleme, tekil geri yükleme ve uzak kopya ajanda arka plan işi oldu (iş kimliği, `GET /sites/{id}/backups/job`, 202 + yoklama): panel bağlantısı kopsa da sonuç okunuyor, ajan yeniden başlarsa iş "yarıda kaldı" görünüyor. Yedek süresi artık ajan kilidi alındıktan sonra başlıyor; uzak yükleme sabit tavan yerine hareketsizlikle kesiliyor; S3 bağlantısında bir yöndeki ilerleme diğer yönün bekleme süresini yeniliyor (yavaş yükleme ortadan kesilmiyor); geri yüklemede arşivi okuyan yavaş adımlar ajan kilidi dışında (`docs/backup.md`).
- E-posta: PHP `mail()`/`sendmail` ile yerel gönderim artık site (kullanıcı) başına saatte 300 alıcıyla sınırlı ve syslog'a yazılıyor; webmail girişleri gerçek istemci adresiyle günlüğe yazılıp `bektos-webmail-auth` fail2ban jail'ine bağlandı; e-posta değişikliklerinde Dovecot artık gereksiz yere yeniden başlatılmıyor (`docs/mail.md`, `docs/webmail.md`). `From:` başlığı/DKIM kimlik bağı açık.
- E-posta (düzeltme): yerel gönderim sarmalayıcısı artık site ortamındaki `TMPDIR` ile atlatılamıyor ve siteden tetiklenebilen hatalarda postayı reddediyor; `Resent-*`, `Bcc :` ve boşluk-satırlı başlıklar sayılıyor, `-bs`/`-bp` reddediliyor; webmail fail2ban filtresi kullanıcı adı ve `X-Forwarded-For` ile başka adres yasaklatmaya karşı satır başı/sonuna bağlandı.
- Zararlı yazılım taraması arka plan işi oldu (`POST`/`GET /sites/{id}/malware-scan`, ajan `scan_start`/`scan_status`): saatler süren tarama 15 dakikalık ajan bağlantısında genel hataya düşmüyor, sonuç bağlantı kopsa da okunuyor, tüm tarama için tek 3 saatlik üst sınır var (`docs/malware.md`).
- `paneld -version` bayrağı eklendi (derlemede `-X main.version`, Makefile `VERSION`).
- Parola kuralı 10-72 bayt (bcrypt sınırı); uzun parola artık genel 500 yerine anlaşılır 400 döner.
- `update.sh`: tutarlı (WAL farkında) veritabanı yedeği, zaman damgalı yedek dizinleri, geri dönüşte veritabanını geri yükleme, sağlık adresini kurulu birimden okuma.
- `install.sh`: yeniden çalıştırmada mevcut adres/bayrak/alan adı korunur; Caddyfile yedeklenmeden ezilmez.

## [0.1.0] - taslak (yayınlanmadı)

İlk sürüm adayı; tarih ve etiket belirlenmedi. Özet:

### Eklendi
- Go + Next.js hosting paneli: `paneld` (API + arayüz) ile root çalışan `panel-agent` unix soketi üzerinden konuşur; ayrıca `bektos-mcp` ve `bektoswp`.
- Site yönetimi (WordPress, statik, Node), alan adları/alt alan adları, yönlendirmeler, SSL, veritabanı (ek veritabanı/kullanıcı), SFTP, dosya yöneticisi, cron, yedek, e-posta/webmail, güvenlik duvarı, IP engeli, trafik, uptime, uygulama kataloğu, bayi rolü, paketler ve kaynak limitleri.
- Site askıya alma/geri açma, tek siteye kısıtlanabilen ve kaynak bazında izinli API token'ları.
- `install.sh` (Ubuntu/Debian), doğrulamalı `update.sh` (otomatik geri dönüş).
- Lisans: AGPL-3.0; `SECURITY.md`; CI iş akışı.

### Güvenlik
- Denetim turlarında bulunan bulgular düzeltildi (`docs/denetim-2026-12-09.md`).

### Doğrulama durumu
- Go birim/API testleri ve konteyner e2e (Ubuntu 24.04) geçti; gerçek sunucuda (UpCloud) kurulum ve birçok e2e koşuldu. Ayrıntı ve eksikler: `docs/STATUS.md`. Gerçek sunucuda denenmemiş bölümler çalışıyor sayılmamalı; linux/arm64 hiç denenmedi.

[Unreleased]: https://github.com/eraybektasdev/bektos/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0
