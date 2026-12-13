# bektOS — güncel durum ve doğrulama matrisi

Bu belge 13 Aralık 2026 tarihindeki doğrulama sonuçlarını özetler.

## Proje ve komutlar
bektOS: ücretsiz, AI-uyumlu, cPanel alternatifi hosting paneli. Go (`paneld` API+UI → unix socket → `panel-agent` root) + Next.js arayüz (`web/`). Ayrıntı: `README.md`, `ARCHITECTURE.md`, `docs/README.md`.
- `make build`, `make test` (`go vet ./... && go test ./...`), `make run` (yerel dry-run, `127.0.0.1:8443`).
- Arayüz derleme: `bash test/build-ui.sh`. Eksik çeviri: `python3 web/scripts/i18n-missing.py` (test/ altında DEĞİL).

## Doğrulama düzeyleri
- **VPS**: gerçek sunucuda (UpCloud: Ubuntu 24.04, Debian 12, Ubuntu 22.04) koşuldu ya da elle denendi.
- **Konteyner**: yalnız `bektos-test` konteynerinde (Ubuntu 24.04 + systemd) e2e ile; gerçek sunucuda yok.
- **Birim**: yalnız Go/JS birim testi, sahte host; konteyner ya da sunucu kanıtı yok.
"Çalışıyor" yalnız VPS sütunu için yazılır. Konteyner ya da birim testi gerçek sunucu doğrulaması yerine geçmez.

## Doğrulama matrisi (özellik başına en yüksek kanıt)
Tarih: UpCloud turları 2026-12-12/13; o turdan sonra değişen kod sonradan yeniden dağıtılmadıysa VPS kanıtı eski ikililere aittir.

| Özellik | En yüksek düzey | Not |
|---|---|---|
| Kurulum (`install.sh`/`update.sh`) | VPS | Ubuntu 24.04/22.04, Debian 12 temiz sunucu; arm64 denenmedi; `get.sh` yayın yok, denenmedi |
| WordPress sitesi, SSL (Let's Encrypt, gerçek alan adı) | VPS | `eraybektas.dev` alt alanlarıyla; `www.` için DNS yoksa vhost bloğu artık yazılmıyor (yalnız birim testli, gerçek sunucuda denenmedi, bkz. `docs/www-vhost.md`) |
| Askıya alma, kısıtlı token, ek veritabanı | VPS | e2e geçti |
| Site sekmeleri (WP, PHP ayarı, yedek, dosya, klon, push, geri yükleme, cron, SFTP ana giriş, IP engeli, Redis, webhook, silme) | VPS | UpCloud panelinde tarayıcıdan elle |
| Yedek zamanlama / kapsam / tekil geri yükleme | VPS (e2e) | yedek yöneticisi arayüzü gerçek veriyle elle denenmedi |
| Yönlendirmeler / bakım, alt alan adı / park / ek alan adı | VPS (e2e) | arayüz gerçek ajanla elle denenmedi; Cloudflare DNS yalnız sahte API |
| IP engeli / izin listesi / hotlink | VPS (e2e) | proxy/CDN arkasında `remote_ip` proxy adresidir |
| Veritabanı araçları, WordPress Toolkit | VPS (e2e) | WP çekirdek güncellemesi gerçek bekleyen güncellemeyle denenmedi |
| Çoklu SFTP + dosya yöneticisi (zip, chmod, çöp) | VPS (e2e `sftp2`) | ek hesap ekranı elle denenmedi; kota ölçümü 10 dk gecikir |
| Sembolik bağ düzeltmeleri | VPS (`e2e-symlink` 18/18) | TOCTOU yarış zamanlaması ve SFTP bağ taraması izleme döngüsü denenmedi |
| E-posta yönetimi (kota, yönlendirme, otomatik yanıt, DNS denetimi) | VPS (e2e `mail2`) | giden teslim (SPF/DKIM/PTR) denenmedi: UpCloud SMTP'yi kapatıyor |
| Trafik istatistikleri, uptime geçmişi | VPS (e2e) | trafik yalnız erişim günlüğü açıkken dolar |
| Bayi (reseller) rolü | VPS (`e2e-reseller2`) | marka/logo arayüzü elle denenmedi |
| Uygulama kataloğu (PHP/statik) | VPS (`e2e-catalog`) | Nextcloud/Matomo/Laravel kayıtlar bu turda "PHP/statik katalog" olarak geçer; hangi uygulamaların gerçekten kurulduğu `test/e2e-catalog.sh` çıktısından teyit edilmeden "çalışıyor" yazılmaz |
| Uygulama kataloğu: Docker uygulama mağazası | Birim | sunucuda Docker yok, e2e SKIP |
| PHP sürümü kurma/kaldırma | Birim | `e2e-phpinst` SKIP (depo ek sürüm sunmadı); gerçek `apt` yok |
| Cloudflare DNS otomasyonu | Birim (sahte API) | gerçek hesap yok |
| Panel kendi HTTPS'i (`PANEL_DOMAIN`), HSTS, Secure çerez | VPS | Debian 12'de |
| Denetim kümeleri 1-12 düzeltmeleri | Karışık | çoğu birim; sembolik bağ kümesi VPS; kalan bölümler `docs/history/audit-2026-12.md` |

## Test ortamları
- **Konteyner:** docker `bektos-test` (`test/Dockerfile`). `bash test/build-ui.sh && bash test/deploy-container.sh both`, sonra betiği `docker cp` + `docker exec bektos-test bash /tmp/<betik>`; tümü: `bash test/e2e-all.sh`. Betikler `wp.localhost` (WordPress, `admin_email` zorunlu) ve `app.localhost` ister. `e2e-extradb.sh` sonunda `wp.localhost`'u SİLER; sonra yeniden kur. Konteyner yeniden başlarsa `mkdir /run/php` + php-fpm yeniden başlat. `e2e-notify2` için `systemctl stop postfix` (port 25).
- **Yerel dry-run panel (tarayıcı):** `go build -o /tmp/paneld-local ./cmd/paneld && /tmp/paneld-local -addr 127.0.0.1:8443 -db /tmp/bektos-ui.db -auto-backup=false -auto-update=false`; ajan soketi yok = simülasyon. İlk yönetici `POST /api/v1/setup` (`setup_token` zorunlu: `-db` dizinindeki `setup-token`).

## Tuzaklar
- macOS `sed -i` için `-i ''` ister; zsh'de `$VAR` içindeki boşluklar bölünmez (ssh seçeneklerini dizi/fonksiyonla ver).
- Test hesabı parolalarını gerçek sunucuda bırakma. Yanlış parolalı ardışık giriş paneli bir süre kilitler (429); e2e betiklerine parolayı enjekte etmeden koşma.
- `docs/history/` altı tarihsel kayıttır; güncel doğrulama için yalnız bu dosyaya güvenin.
- `*.out` e2e çıktıları git'e girmez; betiği olmayan eski `.out` dosyaları kanıt sayılmaz (`test/e2e_hygiene_test.go`).

## BİLİNEN AÇIKLAR (düzeltilmemiş)
- Caddy `file_server` sembolik bağı izler: herkesçe okunabilir root dosyasına işaret eden bağ sunulur (0600 sızmaz). Azaltma: 5 dk bağ taraması (`links.sweep`, kök çözüm değil). Plan: `docs/sftp-hardening-plan.md`.
- Ana SFTP girişi chroot'suzdur (belgelenmiş tasarım); `cd /` ile sunucu kökü listelenir. Cron site kullanıcısıyla serbest kabuk komutu çalıştırır.
- paneld açılışında askı durumu eşitlemesi yok; kısıtlı token MCP'de yasak araçları gizlemiyor; ek veritabanları klon/push ile taşınmıyor; silmeden önce otomatik yedek yok.
- Docker uygulamalarında `--read-only` yok; görüntü özetleri elle güncellenir; önceden kurulmuş uygulamalar kapısızdır.
- `www.` vhost bloğu, www kesin NXDOMAIN ise yazılmıyor (`internal/agent/www.go`; yalnız birim testli, gerçek sunucuda denenmedi). DNS sonradan eklenirse vhost yeniden üretilene kadar www yönlenmez; her yazımda en çok 3 sn DNS beklenir.
- Ayrıntılı sınır listeleri: `docs/history/` ve ilgili `docs/<özellik>.md`.

## Sertleştirme turu (2026-12-13, gerçek VPS: UpCloud Ubuntu 22.04)
- **Gerçek sunucuda denendi:** Caddy yönetim API'si unix sokette (reload çalışıyor, 2019 kapalı, site kullanıcısı sokete erişemiyor); panel sırlarının şifrelenmesi ve eski düz metin değerin göçü; Caddy/PHP-FPM yapılandırma izinleri 0640 (site kullanıcısı okuyamıyor, Caddy/FPM yeniden yükleniyor, site oluşturma/silme çalışıyor); sonrasında tam e2e paketi (`hosts` hariç, o bilinen ortam sorunu) 0 FAIL.
- Ubuntu 22.04 (tam paket, hosts ortam sorunu hariç 0 FAIL), Ubuntu 24.04 (12 betik 0 FAIL; gerçek alan adlı `t1.eraybektas.dev` kurulumdan önce ve sonra 200) ve **Debian 12 temiz kurulumu** (kurulum, soket 0600, izinler, `secrets.key`; tam paket) üzerinde denendi. Debian'da `e2e-hosts` (6 FAIL: panel alan adı varsayımı) ve `e2e-sftp2` (3 FAIL, `app.localhost` sitesi önceki betik tarafından silindiği için 307; panel hatası değil, betik sırası) ortam kaynaklıdır; diğer tüm betikler 0 FAIL. `install.sh`'i yeniden çalıştırmak eski kurulumları taşır.

## Denenmediği açıkça bilinenler
Giden e-posta teslimi (SPF/DKIM/PTR), Cloudflare DNS (gerçek hesap), Docker uygulama mağazası, ek PHP sürümü kurulumu (gerçek `apt`), arm64, Debian 12/Ubuntu 22.04/24.04 dışındaki dağıtımlar, `get.sh` tek satırlık kurulum (sürüm dosyaları yok), gerçek GitHub/GitLab webhook'u, TOCTOU yarış zamanlaması, bazı arayüz ekranlarının gerçek veriyle elle denenmesi (yedek yöneticisi, bayi, ek SFTP hesapları, PHP kurulum).

## Sürüm (2026-12-13)
`v0.1.0` yayımlandı (`release.yml` ilk kez gerçek etiketle koştu: amd64+arm64 tarball, `SHA256SUMS`, `get.sh`). `get.sh` tek satırı Ubuntu 24.04'te **mevcut kurulumun üzerine** (yükseltme yolu) denendi: SHA-256 doğrulandı, kurulum rc=0, servisler etkin, gerçek alan adlı site 200. Gerçek **temiz sunucuda** tek satırla ilk kurulum ve arm64 denenmedi.
