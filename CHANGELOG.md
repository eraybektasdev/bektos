# Değişiklik geçmişi

Her sürümün kapsamı ve doğrulama sınırları [durum belgesinde](docs/STATUS.md) açıklanır.

## [Unreleased]

### Eklendi

- **AlmaLinux / Rocky Linux 9+ için deneysel destek** (`install.sh` dnf kolu, `docs/almalinux.md`): EPEL'den Caddy ve fail2ban, dağıtımın PHP/MariaDB/Node paketleri, SELinux **enforcing** kalacak şekilde `semanage fcontext` etiketleri, dnf ile sistem güncellemeleri listesi, `sshd` birim adı. Yalnızca AlmaLinux 10.2'de denendi ([durum belgesi](docs/STATUS.md)); Docker uygulamaları, Adminer ve Redis önbelleği bu kolda yoktur ve açık bir hata döner.
- **AlmaLinux 10'da e-posta ve Webmail** (deneysel): Postfix (`lmdb:` haritalar), Dovecot 2.3, OpenDKIM, Sieve (`dovecot-pigeonhole`) ve EPEL Roundcube; SELinux enforcing kalır, PHP `mail()` için `httpd_can_sendmail` açılır, fail2ban `/var/log/maillog` okur. AlmaLinux 10.2'de `e2e-mail`, `e2e-mail2` (80/80) ve `e2e-webmail` ile denendi; dışarıya teslim denenmedi. Debian/Ubuntu davranışı değişmedi.
- `get.sh` RHEL ailesini (9 ve 10) deneysel uyarısıyla kabul eder.

### Düzeltildi

- Yalnız RHEL kolunda geçerli, yeni kolla birlikte kapatıldı: MariaDB'nin tüm arayüzlerde dinlemesi (`bind-address = 127.0.0.1` ile sabitlendi), minimal imajda eksik `tar`.

## [0.1.3] - 2026-12-18

### Düzeltildi

- `install.sh` mevcut kurulumun üstünde yeniden çalışınca, yönetici zaten varken de "İlk açılışta yönetici hesabını oluşturun" yazıyordu; bu satırlar artık yalnızca kurulum belirteci varsa (yani henüz yönetici yoksa) gösterilir.

## [0.1.2] - 2026-12-16

### Eklendi

- Panelde yeni sürüm bildirimi: Genel bakış'ta uyarı ve Sunucu sayfasında "Panel sürümü" kartı (kurulu sürüm, son sürüm, sürüm notları bağlantısı). Panel günde bir kez GitHub'ın herkese açık son sürüm sayfasını okur (kimlik göndermez); `-update-check=false` ile kapatılır. Panel kendini güncellemez, yalnızca bildirir.

### Düzeltildi

- `install.sh` yeni açılmış sunucuda `unattended-upgrades` apt kilidini tuttuğunda "Could not get lock" ile hemen çıkıyordu (çıkış kodu 100); artık kilidin düşmesini 10 dakikaya kadar bekler.

## [0.1.1] - 2026-12-16

### Düzeltildi

- Debian 12'de Docker uygulama mağazası hiçbir uygulamayı başlatmıyordu: `docker.io` AppArmor paketi olmadan kuruluyordu. Panel artık `apparmor` paketini de kurar, eksikse sonradan kurup Docker'ı yeniden başlatır.
- Docker görüntüsü indirilemediğinde `invalid tar header` hatası için nedeni söyleyen ipucu (Debian 12'nin eski Docker'ı); Debian'da PHP sürümü kurulamadığında yanıltıcı "Ondřej deposunu etkinleştirin" yönergesi yerine gerçek neden yazılıyor.

### Eklendi

- Güvenlik duvarı sayfasında "Yerel bağlantıları sınırla" anahtarı (varsayılan kapalı): site kodu başka sitelerin yerel uygulamalarına, panele ve katalog uygulamalarına bağlanamaz; web, DNS, MariaDB, Redis, sitenin kendi uygulama portu ve ek izinli portlar çalışır.
- Güvenlik duvarı sayfasında "Bulut meta veri adresini engelle" anahtarı (varsayılan kapalı): site kullanıcılarının `169.254.0.0/16` adresine bağlantıları reddedilir; root, panel ve yönetici etkilenmez. Özel ağlar engellenmez.
- Güvenlik duvarı sayfasında "Çıkış ölçümü": site kullanıcılarının sunucudan dışarı çıkan trafiğini (başka sitelerin yerel portları, özel ağlar ve meta veri adresi, e-posta portları) yalnızca sayar ve kernel günlüğüne yazar; hiçbir şeyi engellemez. Varsayılan kapalı. Plan: [docs/egress-plan.md](docs/egress-plan.md).
- Zamanlı görevler artık systemd sandbox'ı içinde çalışır: site klasörü dışına yazma yok, her görevin kendi `/tmp`'si var, başka süreçler görünmez, yeni yetki kazanılamaz, bellek 1 GB, görev sayısı 512 ve süre 1 saatle sınırlı. Komut cron satırına girmez, kök sahipli bir betikte tutulur. Önceki çalışması süren görev atlanır ve sistem günlüğüne yazılır. Mevcut görevler ajan açılırken otomatik yeni biçime çevrilir. Ubuntu 24.04'te `test/e2e-cron-sandbox.sh` ile denendi.
- Ana SFTP girişi için site başına isteğe bağlı "Yalnızca site klasörünü göster" kilidi. Oturum `/srv/sites` içine kilitlenir ve sitenin kendi klasöründe başlar. Varsayılan kapalıdır. Ubuntu 24.04'te gerçek sunucuda `test/e2e-sftp.sh` ile denendi. Kilit açıkken yedekten geri yükleme, klon ve silme akışları da `test/e2e-sftp-chroot-flows.sh` ile denendi.

### Belgeler

- Kurulum ve güncelleme yönergeleri, özellik belgeleri ve doğrulama kayıtları v0.1.0 ile uyumlu hale getirildi.

## [0.1.0] - 2026-12-13

bektOS’un ilk herkese açık sürümüdür. Proje alfa aşamasındadır.

### Site ve sunucu yönetimi

- WordPress, statik site ve Node.js uygulamaları için kurulum, alan adı yönetimi, otomatik TLS, yönlendirme, askıya alma ve geri açma.
- WordPress Toolkit ile güncelleme, klonlama, hazırlık ortamından canlıya aktarım ve arama-değiştirme.
- MariaDB yönetimi, ek veritabanları, dosya yöneticisi, SFTP hesapları, zamanlanmış yedekler ve tekil dosya geri yükleme.
- E-posta ve webmail, güvenlik duvarı, IP engelleme, kaynak sınırları, trafik ve erişilebilirlik takibi.
- Bayi ve müşteri hesapları, denetim kaydı, kaynak ve site bazında API izinleri, MCP sunucusu ve aranabilir araç dizini.

### Güvenlik

- Kurulum betiği varsayılan Caddy yönetim arabirimini erişimi kısıtlı bir Unix soketine taşır. Caddy ve PHP-FPM yapılandırmalarının dosya izinleri daraltıldı.
- Panel, seçili API anahtarlarını, webhook sırlarını ve TOTP tohumlarını SQLite’ta AES-256-GCM ile şifreler. Eski değerler ilk açılışta dönüştürülür.
- Dosya işlemleri, arşiv açma ve SQL içe aktarma için ek kontroller getirildi. Ana SFTP hesabı chroot ile sınırlı değildir. Caddy’nin sembolik bağlantıları izlemesi ve cron görevlerinin site kullanıcısıyla kabuk komutu çalıştırabilmesi nedeniyle paylaşımlı hosting için yalıtım çalışmaları sürüyor.
- Yerel e-posta gönderimine alıcı sınırı, webmail oturum açma denemelerine fail2ban koruması eklendi. Gönderen başlığı ile DKIM kimliği arasındaki eşleştirme henüz tamamlanmadı.

### Kurulum ve bakım

- Linux amd64 ve deneysel arm64 paketleri, `get.sh` ve `SHA256SUMS` yayımlandı. Kurucudaki işletim sistemi sürümü ile paket sürümü arasındaki değişken çakışması düzeltildi.
- `paneld -version` derleme sürümünü gösterir. Güncelleme betiği, ikili dosyalarla birlikte panel veritabanını da yedekler.
- Yedekleme, geri yükleme ve zararlı yazılım taraması arka planda yürütülebilir. İş kimliğiyle sonuç sorgulanabilir.
- Go 1.27.5’e geçildi ve PostCSS bağımlılığı güncellendi. CI sürecine `gofmt`, `govulncheck`, `npm audit` ve ShellCheck eklendi.

### Doğrulama kapsamı

`install.sh` ile temiz kurulum Ubuntu 22.04, Ubuntu 24.04 ve Debian 12 üzerinde denendi. `get.sh` Ubuntu 24.04’te hem mevcut kurulum üzerinde hem temiz sunucuda ilk kurulum olarak doğrulandı. arm64, giden e-posta teslimi, gerçek Cloudflare hesabı, Docker uygulamaları ve ek PHP sürümü kurulumu henüz doğrulanmadı.

[Unreleased]: https://github.com/eraybektasdev/bektos/compare/v0.1.3...HEAD
[0.1.3]: https://github.com/eraybektasdev/bektos/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/eraybektasdev/bektos/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/eraybektasdev/bektos/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0
