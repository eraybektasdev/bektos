# bektOS mimarisi

Bu belge kodu okuyarak yazıldı (`cmd/`, `internal/`, `install/`, `modules/`, `test/`). Neyin gerçek sunucuda denendiği ve neyin denenmediği "Test katmanları" bölümünde ve `docs/STATUS.md` dosyasında ayrıca belirtilir. Bu belge güvenlik garantisi vermez; "Tehdit modeli" bölümü kodun amaçladığı sınırı ve bilinen sınırlamaları anlatır.

## 1. Bileşenler

| Bileşen | Kaynak | Yetki | Görev |
|---|---|---|---|
| `paneld` | `cmd/paneld`, `internal/api`, `internal/store`, `internal/ui` | `bektos` kullanıcısı (root değil) | HTTP API, gömülü Next.js arayüzü (`go:embed`, `internal/ui/dist`), SQLite durumu, oturum/token/2FA, zamanlayıcılar (yedek, uptime, WP güncelleme politikası, tarama) |
| `panel-agent` | `cmd/panel-agent`, `internal/agent`, `internal/sites` | root | `/run/bektos/agent.sock` üzerinde dinler; yalnız tiplenmiş işlemleri yapar (kullanıcı, PHP-FPM havuzu, Caddy vhost, MariaDB, cron, yedek, SFTP, posta vb.) |
| `bektos-mcp` | `cmd/bektos-mcp`, `internal/mcp` | çağıranın kullanıcısı | stdio MCP sunucusu; panelin HTTP API'sini `bk_...` token'ı ile çağırır, panelin dışında ek yetkisi yoktur |
| `bektoswp` | `cmd/bektoswp`, `internal/bektoswp`, `internal/vuln` | yok (komut satırı aracı) | WordPress zafiyet beslemesini üretir/sorgular (NVD + topluluk kayıtları). `paneld` beslemeyi günde bir günceller (`-auto-update`) |
| WHMCS modülü | `modules/whmcs/servers/bektos/bektos.php` | WHMCS tarafında | Panel API'sine yönetici hesabıyla bağlanır; site + müşteri girişi oluşturma/silme, bağlantı testi. Askıya alma/geri açma bu modülde desteklenmiyor (dosya başlığında yazar) |
| Arayüz | `web/` | tarayıcı | Next.js statik çıktısı; `bash test/build-ui.sh` ile `internal/ui/dist`'e kopyalanır (git'e girmez) |

`paneld` tek başına `-agent-socket` verilmezse dry-run modunda çalışır (`sites.DryRun`): sunucuda hiçbir şey değişmez. Yerel geliştirme `make run` ile böyle yapılır.

## 2. Diyagram

```
 tarayıcı / bektos-mcp / WHMCS
          | HTTPS
          v
   +-------------+   reverse_proxy    +----------------------+
   |    Caddy    |------------------->| paneld (user bektos) |
   | (site vhost |  127.0.0.1:8443    |  API + gömülü UI     |
   |  + panel)   |   (+X-Bektos-Proxy)|  SQLite /var/lib/... |
   +------+------+                    +----------+-----------+
          | php_fastcgi                          | JSON, 1 istek/bağlantı
          | unix sock (site başına)              | /run/bektos/agent.sock
          v                                      | (root:bektos, 0660)
   +-------------+                               v
   | PHP-FPM     |                    +----------------------+
   | havuz/site  |<-- yazar/yeniden ---|  panel-agent (root)  |
   | user=wXXXX  |    yükler           |  tiplenmiş işlemler  |
   +------+------+                    +---+------+-------+---+
          |                              |      |       |
          v                              v      v       v
   /srv/sites/<alan>              /etc/caddy  /etc/php  MariaDB, cron,
   (site kullanıcısı)             /sites/     /fpm/     useradd, nft,
                                  <alan>.caddy pool.d/  Dovecot/Postfix
```

## 3. İstek akışı

1. İstemci Caddy'ye gelir; Caddy panel alan adı için `reverse_proxy` ile `paneld`'e iletir. `-trust-proxy` açıkken `X-Forwarded-For` yalnız loopback'ten gelen ve `X-Bektos-Proxy` vekil sırrını taşıyan istekte dikkate alınır (`/var/lib/bektos/proxy-secret`).
2. `internal/api` içinde `auth` ara katmanı oturum çerezini (SameSite=Strict; sunucuda yalnız SHA-256 özeti saklanır, TTL 24 saat) ya da `Authorization: Bearer bk_...` token'ını doğrular. Rol (yönetici, bayi, müşteri, izleyici), token izin kapsamı (`internal/api/perms.go`) ve token'ın site kısıtı burada uygulanır. Parola bcrypt; giriş denemeleri IP ve kullanıcı başına sınırlıdır; isteğe bağlı TOTP vardır.
3. İşleyici girdiyi doğrular (alan adı, sayı, enum; çoğu doğrulama `internal/sites/*.go` içindedir), site sahipliğini kontrol eder, askı durumunu bakar, denetim kaydı (`audit` tablosu) yazar.
4. Sistemde değişiklik gerekiyorsa `sites.Provisioner` arayüzünün `agent.Client` uygulaması (`internal/agent/proto.go`) unix sokete bağlanır ve tek bir JSON `Request` gönderir. Ajan `DisallowUnknownFields` ile çözer, `op` alanına göre `switch` yapar, `Response` döner ve bağlantıyı kapatır. Bazı işlemler yanıtta ham bayt akıtır (`backupdl`, `dbdump`).
5. Ajan, işlemi `Host` arayüzü (`internal/agent/host.go`) üzerinden yürütür. `Host.Run` komutları kabuk olmadan, argv olarak çalıştırır; çıktı baş/kuyruk sınırlıdır, varsayılan süre 10 dakikadır (içe aktarma/yedek gibi uzun işlemler için 3 saat). Her bağlantı için 15 dakikalık süre sınırı vardır; uzun işlemler açıkça uzatılır.
6. Ajan içinde bir işlem panik ederse yalnız o bağlantı hata yanıtı alır (`recoverHandler`); süreç yaşar.

Eşzamanlılık: ajan site başına kilit (`lockSite`) ve genel kilit (`l.mu`) kullanır; `paneld` tarafında `createMu` provision/yedek/askı işlemlerini sıraya dizer.

## 4. Yetki sınırı ve tehdit modeli

### Sınır nerede
- Root yetkisi yalnız `panel-agent`'tadır. `paneld` root değildir; systemd birimi `NoNewPrivileges=true`, `ProtectSystem=strict`, `ProtectHome=true`, `PrivateTmp=true` ve yalnız `ReadWritePaths=/var/lib/bektos` ile çalışır (`install/install.sh`).
- Ajan soketi `root:bektos` sahipli ve `0660`'tır; dizini `0750`. Sokete yalnız root ve `bektos` grubu (yani `paneld` ile aynı gruptakiler) yazabilir. Soket üzerinde ayrıca bir kimlik doğrulama YOKTUR: erişim, dosya izniyle sınırlıdır.
- Ajan keyfi komut kabul etmez. Protokol `Request` yapısındaki tipli alanlardır (`internal/agent/proto.go`); her `op` kendi doğrulamasını yapar. Komut adları koda gömülüdür, kullanıcı girdisi yalnız argv öğesi olarak ya da doğrulanmış/türetilmiş değer olarak girer. Yapılandırma şablonları (`poolConf`, `caddyConf`) doğrulanmış/türetilmiş değerlerle doldurulur.

### Ele geçirilmiş `paneld` ne yapabilir
`paneld` ele geçirilirse saldırgan ajan soketine yazabilir; yani ajanın sunduğu TÜM tiplenmiş işlemleri çağırabilir (site oluşturma/silme, yedek geri yükleme, dosya işlemleri, DB araçları, güvenlik duvarı, posta, SFTP hesabı vb.) ve SQLite dosyasındaki her şeyi okur/yazar (kullanıcılar, token özetleri, ayarlar). Yani sınır "paneld'in yapamayacağı bir şey" değil, "paneld'in keyfi komut ve keyfi dosya yazamaması"dır: ajan işlemlerinin kendi doğrulamalarına bağlıdır. Bu doğrulamaların tamamının kusursuz olduğu kanıtlanmış değildir; ajan işlemlerinin her biri ayrı bir saldırı yüzeyidir ve `docs/denetim-2026-12-09.md` bunların bir kısmının denetim bulgularını içerir.

Ek olarak: panel ayarları (Cloudflare token'ı, asistan anahtarı, bildirim adresleri, site için dağıtım kancası sırrı gibi anahtarlar) SQLite `settings` tablosundadır; bu değerler AES-256-GCM ile şifreli saklanır (`internal/store/secrets.go`, anahtar `secrets.key`); anahtar da paneld kullanıcısına ait olduğundan ele geçirilmiş paneld bunları yine okuyabilir.

### Ele geçirilmiş site kullanıcısı (örn. zafiyetli WordPress eklentisi) ne yapabilir
Site kodu `wXXXXXXXXXXX` kullanıcısıyla ve o siteye ait PHP-FPM havuzunda çalışır. Amaçlanan sınır:
- Yalnız kendi `/srv/sites/<alan>` dizinine ve `/tmp`'ye (`open_basedir`) PHP üzerinden erişir; başka sitenin dosyalarına PHP ile erişemez. Süreç düzeyinde farklı Unix kullanıcısı olduğundan dizin izinleri de ayırır.
- `exec`, `passthru`, `shell_exec`, `system`, `proc_open`, `popen` kapalıdır (`disable_functions`); `expose_php` kapalı.
- Kendi veritabanına, yalnız o veritabanına yetkili kendi MariaDB kullanıcısıyla bağlanır; başka sitenin veritabanına yetkisi yoktur.
- Ajan soketine ve `paneld`'in veri dizinine erişemez: soket grubu `bektos`'tur ve site kullanıcıları o grupta değildir; `/var/lib/bektos` `0750 bektos:bektos`'tur.
- Parola/anahtar gibi site dışı kayıtlar (örn. posta kullanıcı kayıtları) `open_basedir` dışında, site koduna kapalı dizinlerde tutulur (`internal/agent/maillocal.go` tasarım notu).

Bilinen sınırlar: `disable_functions` listesi tam bir sandbox değildir (ör. `pcntl_*`, `mail`, `putenv` gibi işlevler listede yok); `open_basedir` yalnız PHP düzeyindedir, bir PHP RCE'den sonra çekirdek/ayrıcalık yükseltme açıkları kapsam dışıdır. Ek SFTP hesapları site kullanıcısıyla aynı uid'yi paylaşır; ayrım yalnız chroot iledir. Dosya sistemi kotası yoktur. Bu yalıtımın gerçek çok-kiracılı saldırı koşulları altında denendiğini iddia etmiyoruz.

### Token ve rol sınırları
- Oturum yalnız insan içindir; bazı uçlar (kullanıcı/token/2FA yönetimi, parola, asistan ayarları, dosya/yedek indirme, uzak DB hesapları) yalnız oturumla çalışır.
- Token'lar `bk_` önekiyle verilir, sunucuda özeti saklanır, kapsamlıdır (`permCatalog`: sites, files, database, ...), salt okunur olabilir ve tek siteye kısıtlanabilir (`token_sites`). Katalogda olmayan hiçbir şeye özel token erişemez.
- Müşteri rolü yalnız atanmış sitelerini görür; bayi rolü kendi müşterileri ve kotasıyla sınırlıdır.

### Kapsam dışı
Panelin önüne konan TLS/Caddy yapılandırması, işletim sistemi sertleştirmesi, hosting sağlayıcıdaki ağ güvenliği ve dış servisler (Cloudflare, NVD, wordpress.org) bu modelin dışındadır. Güvenlik açığı bildirimi için `SECURITY.md`.

## 5. Site başına yalıtım

`internal/agent/wordpress.go` (provision) bir site için şunları oluşturur; diğer site türleri (`static`, `node`, `php`, katalog uygulamaları) aynı çerçeveyi kendi dosyalarında kullanır:

| Katman | Nasıl |
|---|---|
| Unix kullanıcısı | `ident(alan)`: alan adının SHA-256'sından türetilen `w` + 11 hex karakter (12 karakter). `useradd --create-home --home-dir /srv/sites/<alan> --shell /usr/sbin/nologin` |
| Dizin | `/srv/sites/<alan>/` (belge kökü `public/`, `tmp/`) |
| PHP-FPM havuzu | `/etc/php/<sürüm>/fpm/pool.d/<id>.conf`; `user/group=<id>`, soket `/run/php/<id>.sock` (sahibi web kullanıcısı `caddy`, `0660`), `pm=ondemand`, `max_children=8`, `open_basedir=<home>:/tmp`, `upload_tmp_dir=<home>/tmp`, `disable_functions=...` |
| MariaDB | Aynı `<id>` adıyla veritabanı ve kullanıcı (`'<id>'@'localhost'`, yalnız o veritabanına yetkili), parola rastgele üretilir ve site yapılandırmasına (WordPress'te `wp-config.php`) yazılır |
| Caddy vhost | `/etc/caddy/sites/<alan>.caddy` (Caddy `import /etc/caddy/sites/*.caddy`); `php_fastcgi unix/<soket>`; `wp-config.php`, `xmlrpc.php`, `*.sql`, `*.log`, `.git/` yolları 404. Ek alan adları, yönlendirme, IP engeli blokları aynı dosyada işaretli bloklardır |
| Askıya alma | Vhost/havuz `/var/lib/bektos/suspended/` altına taşınır, Caddy 503 döner, cron ve yedek atlanır, veri silinmez (`internal/agent/suspend.go`) |

Provision adımları hata verirse o ana kadar yapılanlar geri alınır (adım adım `step`/geri alma düzeni). Yedekler `/var/backups/bektos` altında yalnız root'a açıktır (arşivler DB parolalarını içerir).

## 6. Veri depoları

- **SQLite** (`/var/lib/bektos/bektos.db`, `modernc.org/sqlite`, cgo yok): `users`, `site_users`, `sessions` (token özeti), `tokens` (özet) ve `token_sites`, `sites`, `settings` (anahtar/değer; çeşitli yapılandırmalar ve sırlar), `audit`, `metrics`, `packages`, `scans`, `logins`, ayrıca yedek zamanlama, bildirim, uptime, trafik, bayi, WP politikası tabloları (`internal/store/*.go`). Tek yazma bağlantısı ve denetim aramaları için ayrı salt okunur bağlantı kullanılır. Şema `store.Open` içinde `CREATE TABLE IF NOT EXISTS` ve yükseltme adımlarıyla kurulur.
- **Dosya sırları**: `/var/lib/bektos/setup-token` (ilk yönetici oluşunca silinir) ve `/var/lib/bektos/proxy-secret`.
- **`internal/crypt`**: yedek arşivlerini sunucudan çıkmadan önce şifreler (AES-256-GCM, 64 KiB parçalar, scrypt ile paroladan anahtar, kesme/yeniden sıralama tespiti). `internal/remote` uzak yedek yüklemesinde kullanır.
- **Ajan durumu**: dosya sistemindedir (`/var/lib/bektos/suspended/`, `/var/backups/bektos/`, vhost ve havuz dosyaları, SFTP jail'i `/var/lib/bektosjail/`); ajanın kendi veritabanı yoktur. Ajan yeniden başlarsa bellekteki iş kayıtları (ör. PHP kurulumu) kaybolur.

## 7. Sunucudaki kurulum düzeni

`install/install.sh` (Ubuntu 22.04/24.04, Debian 12 üzerinde denendi; bkz. docs/STATUS.md) şunları kurar ve yapılandırır:

| Yol | İçerik |
|---|---|
| `/usr/local/bin/paneld`, `panel-agent` | ikililer |
| `/etc/systemd/system/bektos-agent.service` | root; `ExecStart=panel-agent -socket /run/bektos/agent.sock -group bektos`; `RuntimeDirectory=bektos` (`0750`), `PrivateTmp=true`, `Restart=on-failure` |
| `/etc/systemd/system/bektos.service` | `User=bektos`; `Requires=bektos-agent.service`; sertleştirme bayrakları yukarıda |
| `/run/bektos/agent.sock` | ajan soketi |
| `/var/lib/bektos/` | `bektos.db`, `setup-token`, `proxy-secret`, `suspended/` |
| `/etc/caddy/Caddyfile`, `/etc/caddy/sites/*.caddy` | panel vhost'u ve site vhost'ları |
| `/etc/php/<sürüm>/fpm/pool.d/<id>.conf` | site havuzları |
| `/srv/sites/<alan>/` | site dosyaları |
| `/var/backups/bektos/` | yedekler (root) |
| `/var/lib/bektosjail/` | SFTP chroot bind-mount'ları |

Ek paketler: Caddy, MariaDB, PHP-FPM ve eklentileri, nftables, fail2ban, wp-cli (`/usr/local/bin/wp`), zip/unzip. Panel varsayılan olarak yalnız `127.0.0.1:8443` dinler; dışarıya Caddy açar. `install/update.sh` ikilileri günceller.

## 8. Ajana yeni tiplenmiş işlem ekleme (mevcut koddan çıkarılan kontrol listesi)

Küçük işlemler için en az sürtünmeli yol `sites.ExtOp` üzerinden `Ext` dağıtımıdır (örnek: askıya alma). Yeni bir `Request` alanı yalnız ayrı bir protokol türü gerekiyorsa açılır.

1. **Doğrulama ve tipler**: `internal/sites/` altında op/sonuç tipi ve doğrulama işlevleri (düzenli ifade, enum, sınırlar). Kullanıcı girdisi bu katmanı geçmeden ajana ulaşmamalı.
2. **Arayüz**: `sites.Provisioner`'a metot ekleyiyorsan `sites.DryRun` ve `agent.Client` (`proto.go`, `Client` tipi) uygulamalarını da güncelle; `Ext` kullanıyorsan gerek yok.
3. **Ajan**: `internal/agent/<özellik>.go` içinde işlemi yaz; yan etkileri yalnız `l.H` (`Host`) üzerinden yap (`Run` argv, `WriteFile`, `Remove`), kabuk satırı birleştirme yok. Site yazan işlemlerde `l.lockSite(domain)`, askı durumunu `guardSuspended` ile kontrol et, adım başarısız olursa geri alma ekle, uzun sürecekse bağlantı süresini `handle` içinde uzat.
4. **Dağıtım**: `Ext` için `internal/agent/ext.go` içindeki `switch op.Op` kaydına op adını ekle. Yeni üst düzey `op` ise `Request`/`Response` alanlarını (`proto.go`) ve `handle` içindeki `case`'i ekle; `req.XOp == nil` kontrolü ve `"geçersiz istek"` yanıtı mevcut düzeni izler.
5. **API**: `internal/api/<özellik>.go` içinde işleyici; `api.go`'daki `mux.Handle` kaydı doğru ara katmanlarla (`auth`, `sessionOnly`/`adminOnly`/`adminOrToken`); yazma uçları için `s.createMu` gerekiyorsa al; `s.audit(...)` çağır; tehlikeli işlemlerde `confirm_domain` benzeri onay iste.
6. **Token kapsamı**: yeni yol `internal/api/perms.go` `permCatalog` yollarından hangisine girer karar ver (girmiyorsa özel token erişemez, bu güvenli varsayılandır).
7. **MCP** (isteniyorsa): `internal/mcp/mcp.go` içine araç; yazma yetkisini tokenın izin modeliyle uyumlu tut.
8. **Arayüz ve çeviri**: `web/app/...`; her yeni Türkçe metin için `web/app/en.json` girişi; `python3 web/scripts/i18n-missing.py` ile kontrol.
9. **Testler**: ajan sahte-host testi (`internal/agent/*_test.go`), API testi, gerekiyorsa MCP testi; mümkünse `test/e2e-<özellik>.sh`.
10. **Belgeler**: `docs/<özellik>.md` ve `docs/STATUS.md` doğrulama durumu. Gerçek sunucuda denenmediyse bunu yaz.

## 9. Test katmanları

Komut: `go vet ./... && go test ./...` (`make test`); arayüz: `bash test/build-ui.sh`, `cd web && npm test`; çeviri: `python3 web/scripts/i18n-missing.py`.

1. **Birim testleri** (`*_test.go`): doğrulama, store (geçici SQLite), API (`httptest`, sahte sağlayıcı), MCP, crypt.
2. **Sahte host testleri** (`internal/agent/*_test.go`): `Host` arayüzü sahte bir uygulamayla değiştirilir (ör. `fakeHost`); çalıştırılan komutlar, yazılan dosyalar ve geri alma davranışı doğrulanır. Gerçek `useradd`, Caddy, MariaDB ve PHP-FPM davranışını KANITLAMAZ.
3. **Konteyner e2e** (`test/e2e-*.sh`): Ubuntu 24.04 + systemd Docker konteyneri (`test/Dockerfile`, `test/deploy-container.sh`) içinde gerçek Caddy, MariaDB, PHP-FPM, wp-cli ile. `bash test/e2e-all.sh` hepsini koşturur. Çoğu betiğin başarı ölçütü çıktı okumasına dayanır; `e2e-all.sh` yalnız açık `FAIL` satırlarını ve çıkış kodunu yakalar. `e2e-all.sh`'nin kendi başlığında konteynerde koşturulmadığı notu vardır; güncel durum için `docs/STATUS.md`.
4. **Gerçek VPS**: UpCloud üzerinde kurulum ve e2e paketlerinin Ubuntu 24.04, Debian 12 ve Ubuntu 22.04'te koşturulduğu, arayüzün elle denendiği ve gerçek alan adıyla Let's Encrypt'in denendiği `docs/STATUS.md`'de kayıtlıdır. Aynı dosya denenmeyenleri de listeler (giden e-posta teslimi, Cloudflare DNS, Docker uygulama mağazası, arm64); bu alanlar için bu belge de doğrulama iddia etmez. Özellik başına doğrulama düzeyi farklıdır, her özelliğin durumu `docs/STATUS.md` "Doğrulama durumu"nda.
5. **CI**: `.github/workflows/ci.yml` (arayüz derleme, `npm test`, `go vet`, `go test`; e2e betikleri CI'da KOŞMAZ). `test/e2e_hygiene_test.go` betikleri koşturmaz, yalnız betik/çıktı dosyalarının bakım düzenini denetler.

## 10. Bilinen sınırlamalar (mimari düzeyinde)

- Ajan soketinde ek kimlik doğrulama yok; sınır dosya izni ve ajan işlemlerinin doğrulamalarıdır.
- Panel ayarlarındaki sırlar SQLite'ta AES-256-GCM ile şifrelidir, ama anahtar (`secrets.key`) aynı kullanıcıya aittir: yalnız veritabanı dosyası sızarsa korur, ele geçirilmiş paneld'e karşı değil (bkz. `docs/panel-security.md`).
- Çok kiracılı yalıtım Unix kullanıcısı + `open_basedir` + ayrı havuz/DB kullanıcısı düzeyindedir; konteyner/VM düzeyinde yalıtım değildir.
- WHMCS modülü askıya alma/geri açmayı desteklemiyor.
- Ajan yeniden başlayınca bellekteki iş kayıtları kaybolur.
