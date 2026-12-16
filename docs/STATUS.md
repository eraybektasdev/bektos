# bektOS v0.1.1 doğrulama durumu

[İlk sürüm](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0) 13 Aralık 2026’da, [v0.1.1](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.1) 16 Aralık 2026’da yayımlandı. Proje alfa aşamasında. Geliştirme `main` dalında sürüyor. [Yol haritası](../ROADMAP.md) planlanan çalışmaları, [değişiklik geçmişi](../CHANGELOG.md) yayımlanan özellikleri listeler.

## Kurulum

- **Temiz sunucu** — `install.sh` Ubuntu 22.04, Ubuntu 24.04 ve Debian 12 üzerinde denendi.
- **Mevcut kurulum** — Ubuntu 24.04’te `get.sh` ile v0.1.0 arşivinin SHA-256 özeti doğrulandı. Kurulum başarıyla tamamlandı, servisler çalıştı ve mevcut site HTTP 200 döndürdü.
- **Temiz kurulum** — Yeni açılmış Ubuntu 24.04 (amd64) sunucuda `get.sh` ile ilk kurulum denendi (2026-12-15). SHA-256 doğrulandı, `bektos`, `bektos-agent`, Caddy, MariaDB, PHP-FPM ve fail2ban çalıştı, Caddy yönetim soketi 0600 oldu. Gerçek alan adıyla oluşturulan siteye Let’s Encrypt sertifikası alındı ve HTTPS 200 döndü. İlk kullanım kontrol listesinin okuduğu DNS, SSL ve yedek verileri bu sitede API üzerinden doğrulandı; arayüzde görünüşü yalnızca yerel dry-run panelde denendi.
- **Doğrulanmayanlar** — arm64 üzerinde çalıştırma (UpCloud’da ARM planı bulunmadığı için denenemedi). arm64 paketi deneyseldir.

## Bilinen sınırlamalar

- Caddy sembolik bağlantıları izler. Beş dakikada bir yapılan tarama, bağlantı üzerinden dosya sunulmasını anında engellemez. Ana SFTP hesabında chroot varsayılan olarak kapalıdır; site başına açılabilir. Cron görevleri site kullanıcısıyla, systemd sandbox'ı içinde çalışır (site klasörü dışına yazamaz, özel `/tmp`, başka süreçleri görmez, bellek, görev sayısı ve süre sınırı var); ağa çıkışı kısıtlanmaz. Birbirine güvenmeyen müşteriler için tam dosya sistemi yalıtımı sağlanmaz.
- Şifreleme anahtarı panel hizmeti tarafından okunabilir. Uzak yedek hedefinin kimlik bilgileri bu şifrelemeye dahil değildir. [Panel güvenliği](panel-security.md)
- Panel yeniden başlarken askı durumu otomatik eşitlenmez. MCP, kısıtlı token’ın kullanamadığı araçları da listeler. API izinleri ayrıca denetlenir.
- Klonlama ve canlıya aktarma ek veritabanlarını taşımaz. Site silinmeden önce otomatik yedek alınmaz.
- Docker uygulamalarının kök dosya sistemi salt okunur değildir. İmaj özetleri elle güncellenir. Önceden kurulmuş uygulamalara otomatik olarak giriş koruması eklenmez.
- `www` kaydı için DNS kesin olarak NXDOMAIN döndürürse yönlendirme yapılandırması oluşturulmaz. Kayıt daha sonra eklenirse yapılandırma yeniden üretilmelidir. [www yönlendirmesi](www-vhost.md)

## Özelliklere göre doğrulama

Tablo 12–13 Aralık 2026 tarihlerindeki denemeleri özetler. **VPS** gerçek sunucudaki elle veya uçtan uca (e2e) kontrolleri, **konteyner** yerel Linux ortamını, **birim** ise izole testleri gösterir. Her satır kendi deneme tarihindeki derlemeyi kapsar. Tüm senaryolar yayımlanan paketle yeniden çalıştırılmadı.

| Özellik | En yüksek düzey | Not |
|---|---|---|
| Kurulum ve güncelleme | VPS | Temiz kurulumda `install.sh`, mevcut kurulumda `update.sh` ve `get.sh` denendi. Ayrıntılar yukarıda. |
| WordPress sitesi, SSL (Let's Encrypt, gerçek alan adı) | VPS | Gerçek alt alan adlarıyla; `www.` için kesin NXDOMAIN yanıtı alınırsa vhost bloğu artık yazılmıyor (bu değişiklik yalnız birim testli) |
| Askıya alma, kısıtlı token, ek veritabanı | VPS | e2e geçti |
| Site sekmeleri (WP, PHP ayarı, yedek, dosya, klon, push, geri yükleme, cron, SFTP ana giriş, IP engeli, Redis, webhook, silme) | VPS | UpCloud panelinde tarayıcıdan elle |
| Çıkış ölçüm kipi (`e2e-egress-measure.sh`) | VPS (Ubuntu 24.04, 2026-12-15) | İki statik siteyle denendi: site kullanıcılarının yerel port, yerel veritabanı, özel ağ/meta veri ve e-posta portu bağlantıları sayıldı ve kernel günlüğüne `bektos-egress` önekiyle yazıldı; bağlantılar düşmedi; root ölçülmedi; DNS ve HTTPS etkilenmedi; yeni site en geç bir dakikada kümeye girdi, silinen çıktı; engel listesiyle birlikte çalıştı, kapatınca tablo kalktı. **Bulgu:** UpCloud meta veri hizmeti (`169.254.169.254`) site kullanıcısından erişilebilir. WordPress/Node/Redis ve cron ile gerçek iş yükünde ölçülmedi; Debian ve arm64 denenmedi. Düşüren filtre henüz yok |
| Yerel bağlantı sınırı (`e2e-egress-isolation.sh`) | VPS (Ubuntu 24.04, 2026-12-15) | WordPress (Redis önbelleği), Node (heroku örneği), statik site: sınır kapalıyken WordPress kullanıcısı başka kiracının Node portuna, panele ve yerel bir "katalog" portuna bağlandı; açıkken üçüne de bağlanamadı (IPv4 ve `::1`), engellenenler sayıldı ve günlüğe yazıldı. Çalışmaya devam edenler: Redis, MariaDB (soket ve TCP), WordPress'in kendine istekleri (127.0.0.1 ve genel IP), `wp_remote_get`, DNS, internet HTTPS, Node kullanıcısının kendi portuna ve `::1`e bağlanması, ek izinli port, root'un erişimi, üç sitenin Caddy üzerinden açılması. Kapatınca eski hâl. **Denenmedi:** yeni sitenin ilk 20 saniyesi, arm64 (gerçek Docker/Next.js/katalog uygulamaları ve Debian için sonraki iki satıra bakın) |
| Yerel sınır açıkken gerçek uygulamalar (`e2e-egress-apps.sh`) | VPS (Ubuntu 24.04, 2026-12-16) | Sınır açıkken: gerçek Next.js sitesi (`npm build` + `next start`, Caddy 200, kendine `127.0.0.1` ve `localhost` ile HTTP isteği), Nextcloud (`occ status`: kurulu, bakım kipinde değil), Matomo, Laravel iskeleti, ve Docker uygulama mağazasının beş uygulaması (Memos, Uptime Kuma, Vaultwarden, Gitea, n8n: `--cap-drop ALL` ile başladı, parola kapısı 401, kapı parolasıyla Caddy üzerinden 200/302, kaldırma). Bu iş yükleri boyunca `egr_lo_blocked` sayacı 0 kaldı (hiçbir meşru bağlantı engellenmedi); bilerek yapılan yetkisiz bağlantı sayıldı. 44 kontrol, 0 başarısız. **Denenmedi:** uygulamalarla uzun süreli kullanım (yalnız kurulum ve açılış), Vaultwarden/Gitea istemcileri, e-posta gönderen uygulamalar |
| Debian 12 turu (`e2e-egress-measure.sh`, `e2e-cron-sandbox.sh`, `e2e-egress-isolation.sh`, `e2e-egress-apps.sh`) | VPS (Debian 12, 2026-12-16) | Çıkış ölçümü, cron sandbox'ı ve yerel bağlantı sınırı betikleri Ubuntu ile aynı sonucu verdi (0 başarısız). Uygulama betiği: Next.js, Matomo ve Memos/Uptime Kuma/Vaultwarden/Gitea geçti; sınır açıkken engellenen meşru bağlantı yok. **Bulunan ve düzeltilen hata:** Debian 12'de `docker.io` AppArmor paketi olmadan kurulunca (panelin `--no-install-recommends` kurulumu) hiçbir konteyner başlamıyordu ("AppArmor enabled on system but the docker-default profile could not be loaded"); panel artık `apparmor` paketini de kurar, eksikse sonradan kurar ve Docker'ı yeniden başlatır. **Bilinen sınırlar (Debian 12):** n8n görüntüsü inmez (`invalid tar header`; Debian'ın Docker 20.10'u büyük olasılıkla zstd katmanlarını açamıyor, panel artık bunu hata iletisinde söyler); Nextcloud ve Laravel kurulmaz (Debian 12'de PHP 8.3 yok, panel Debian'a üçüncü taraf PHP deposu eklemez, hata iletisi bunu söyler) |
| Çıkış ölçümü, gerçek iş yükü (`e2e-egress-workload.sh`) | VPS (Ubuntu 24.04, 2026-12-15) | WordPress (Redis önbelleği, cron görevi, `wp-cli` güncellemeleri, `wp_mail`), Node (heroku örneği) ve statik site, yaklaşık 4 dakika: özel ağ ve e-posta portu bağlantısı 0; Redis 79, yerel DNS 21, sitenin kendine istekleri 4 (`::1` ve genel IP üzerinden `lo`). Site kullanıcısının başka kiracının Node portuna ve panele yerel porttan ulaştığı doğrulandı (HTTP 200). Kısa ve küçük bir iş yükü; gerçek SSR Next.js, katalog uygulamaları, Debian ve arm64 ölçülmedi. Düşüren yerel port filtresi yok |
| Meta veri adresi engeli (`e2e-egress-measure.sh` bölüm H) | VPS (Ubuntu 24.04, 2026-12-15) | Site kullanıcısı `169.254.169.254`e bağlanamadı (bağlantı reddedildi, `curl` hemen hata verdi), sayaç arttı, root hâlâ ulaştı, normal HTTPS ve DNS çalıştı, ölçüm kipiyle birlikte engellenen paket ayrıca "özel ağ" sayılmadı, kapatınca erişim geri geldi. Yalnızca UpCloud'da denendi; AWS/Azure/DigitalOcean meta veri hizmetleri denenmedi. IPv6 adresi (`fd00:ec2::254`) denenmedi. Özel ağ filtresi yok |
| Cron görevlerinin systemd-run sandbox'ı (`e2e-cron-sandbox.sh`) | VPS (Ubuntu 24.04, 2026-12-15) | WordPress sitesinde denendi: sınırlar (site dışı yazma, özel `/tmp`, süreç görünürlüğü, `NoNewPrivileges`, bellek sınırı), gerçek `cron` tetiklemesi, üst üste binme, `wp-cli` ve veritabanı erişimi, `wp cron event run`, eski biçimden otomatik geçiş, silme temizliği. Node/Next.js sitesinin cron görevi, Debian ve arm64 denenmedi; `composer` ve `npm` önbelleği denenmedi |
| Yedek zamanlama / kapsam / tekil geri yükleme | VPS (e2e) | yedek yöneticisi arayüzü gerçek veriyle elle denenmedi |
| Yönlendirmeler / bakım, alt alan adı / park / ek alan adı | VPS (e2e) | arayüz gerçek ajanla elle denenmedi; Cloudflare DNS yalnız sahte API |
| IP engeli / izin listesi / hotlink | VPS (e2e) | proxy/CDN arkasında `remote_ip` proxy adresidir |
| Veritabanı araçları, WordPress Toolkit | VPS (e2e) | Bekleyen bir WordPress çekirdek güncellemesiyle deneme yapılmadı. |
| Ana SFTP site klasörüne kilitleme (`chroot_on/off`) | VPS (Ubuntu 24.04, `e2e-sftp.sh` 8b bölümü, 2026-12-15) | API üzerinden denendi: oturum `/wp.localhost` içinde başlıyor, `/etc`, `/proc`, `/tmp` görünmüyor, yükleme sunuluyor, bağ yasağı sürüyor, kilit kaldırılınca eski davranış dönüyor. Panel arayüzündeki anahtar yerel dry-run panelde tarayıcıda denendi (2026-12-15): not, "Kilitleniyor…" durumu ve açma/kapatma istekleri doğru; ancak dry-run SFTP açamadığı için sunucu yanıtı taklit edildi, gerçek sunucuda arayüzden denenmedi. Debian ve arm64 denenmedi. Kilit açıkken yedekten geri yükleme, klon, silme ve (SFTP kapatıldıktan sonra) yeniden adlandırma `test/e2e-sftp-chroot-flows.sh` ile Ubuntu 24.04'te denendi (2026-12-15, 0 başarısız). Yeniden adlandırma panel API'sine bağlı olmadığı için ajan soketinden denendi |
| Çoklu SFTP + dosya yöneticisi (zip, chmod, çöp) | VPS (e2e `sftp2`) | ek hesap ekranı elle denenmedi; kota ölçümü 10 dk gecikir |
| Sembolik bağ düzeltmeleri | VPS (`e2e-symlink` 18/18) | TOCTOU yarış zamanlaması ve SFTP bağ taraması izleme döngüsü denenmedi |
| E-posta yönetimi (kota, yönlendirme, otomatik yanıt, DNS denetimi) | VPS (e2e `mail2`) | giden teslim (SPF/DKIM/PTR) denenmedi: UpCloud SMTP'yi kapatıyor |
| Trafik istatistikleri, uptime geçmişi | VPS (e2e) | trafik yalnız erişim günlüğü açıkken dolar |
| Bayi (reseller) rolü | VPS (`e2e-reseller2`) | marka/logo arayüzü elle denenmedi |
| Uygulama kataloğu | VPS (kısmi) | [Katalog betiği](../test/e2e-catalog.sh) statik şablonu (`static-landing`) kurar ve siler. Nextcloud, Matomo ve Laravel kurulumu doğrulanmadı. |
| Uygulama kataloğu: Docker uygulama mağazası | Birim; VPS (Ubuntu 24.04 ve Debian 12, 2026-12-16) | Birim testinde Docker yoktu. Gerçek Docker'da `e2e-egress-apps.sh` ile beş uygulama kurulup kaldırıldı (Ubuntu: hepsi; Debian 12: n8n hariç, ayrıntı yukarıda). Yedekten geri yükleme, güncelleme, "eski kurulum" yenileme akışları gerçek Docker'da denenmedi |
| PHP sürümü kurma/kaldırma | Birim | `e2e-phpinst` SKIP (depo ek sürüm sunmadı); gerçek `apt` yok |
| Cloudflare DNS otomasyonu | Birim (sahte API) | gerçek hesap yok |
| Panel kendi HTTPS'i (`PANEL_DOMAIN`), HSTS, Secure çerez | VPS | Debian 12'de |
| Denetim kümeleri 1-12 düzeltmeleri | Karışık | çoğu birim; sembolik bağ kümesi VPS; kalan bölümler `docs/history/audit-2026-12.md` |

## Sunucuda güvenlik kontrolleri

Caddy yönetim soketinin izinleri, site kullanıcısının yapılandırma dosyalarına erişememesi ve mevcut panel sırlarının şifrelenmesi kontrol edildi. Dağıtıma göre kapsam farklıydı.

- **Ubuntu 22.04** — Caddy yeniden yükleme, 2019 portunun kapanması, soket erişimi, şifreleme ve site oluşturma/silme denendi. Panel alan adı varsayımına bağlı `e2e-hosts` dışında pakette hata kaydedilmedi.
- **Ubuntu 24.04** — 12 betikte hata kaydedilmedi. Gerçek alan adına sahip site kurulum öncesi ve sonrasında HTTP 200 döndürdü.
- **Debian 12** — Temiz kurulum, soket izinleri ve anahtar dosyası kontrol edildi. `e2e-hosts` içinde 6, `e2e-sftp2` içinde 3 kontrol başarısız oldu. Kayıtlar ilk grubu panel alan adı varsayımına, ikinciyi test sitesinin önceki betik tarafından silinmesine bağlıyor. Bu kontroller başarılı sayılmadı.

Gerçek GitHub/GitLab webhook gönderimi, WHMCS kurulumu ve harici dil modeliyle uçtan uca kullanım henüz doğrulanmadı.

## Test ortamı

Komutlar ve önkoşullar [katkı rehberinde](../CONTRIBUTING.md) yer alır. Konteyner paketi Ubuntu 24.04 ve systemd kullanır. Betiklerin bazıları `wp.localhost` ve `app.localhost` sitelerine ihtiyaç duyar. `e2e-extradb.sh` çalıştığında `wp.localhost` silinir. Bu nedenle yalnızca silinebilir test verisi kullanın.

Yerel simülasyonda `make run` paneli ajan bağlantısı olmadan başlatır. İlk yönetici hesabı için gereken `setup-token` dosyası varsayılan olarak veritabanıyla aynı dizindedir.
