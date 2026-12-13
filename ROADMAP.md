# bektOS yol haritası

Güncel doğrulama durumu: `docs/STATUS.md`. Bu dosya sıradaki işleri ve açık teknik boşlukları listeler; hiçbiri taahhüt değildir. Karar (2026-12-07): yeni özellik dondurulur, sağlamlık önce gelir (denetim, düzeltme, gerçek sunucu doğrulaması).

## Sıradaki adımlar
1. Tüm `test/e2e-*.sh` betiklerini konteynerde yeniden koş (regresyon); düzeltmelerden sonra UpCloud'a güncel ikilileri dağıt ve gerçek ortamda dene.
2. İş bitince ücretli UpCloud sunucusunu sil.
3. Sürüm süreci: ilk herkese açık sürüm (`.github/workflows/release.yml`), depo herkese açılınca `install/get.sh` tek satırlık kurulumunu gerçek sürümle dene.
4. Yan dallar `feat/g3-izleme` ve `feat/g3-kurulum` (alternatif uygulamalar): karşılaştırma raporuna göre birleştirme kararı (ionCube gibi parçalar alınabilir).
5. Dokümantasyon: belge adlarının tutarlılığı (P2, henüz yapılmadı).
6. Arayüz: ilk kullanım kontrol listesi ve aranabilir "Tüm araçlar" sayfası.
7. Test: `e2e-hosts` (panel alan adı varsayımı) ve `e2e-sftp2` (betik sırası) ortam bağımlılıklarını gider.

## Açık teknik boşluklar
- **Caddy sembolik bağı izler** (kök çözüm yok): `/srv/sites` için `nosymfollow` ya da ayrıcalıksız ikinci Caddy süreci düşünüldü, gerçek sunucuda denenmeden uygulanmadı. Ayrıntılı plan, saldırı yüzeyi tablosu ve doğrulama adımları: [docs/sftp-hardening-plan.md](docs/sftp-hardening-plan.md).
- Ana SFTP girişi chroot'suz; cron serbest kabuk komutu çalıştırır.
- TOCTOU yarış zamanlaması ve SFTP bağ taramasının izleme döngüsü e2e'de denenmedi.
- Docker uygulama mağazası: `--read-only`, ortam değişkeniyle kapalı kayıt/yönetici tohumlama, görüntü özetlerinin otomatik yenilenmesi yok; hiçbiri gerçek Docker'da denenmedi.
- Uygulama kataloğu ve PHP sürümü kurma: gerçek `apt`/ek PHP sürümü ile doğrulanmadı.
- Giden e-posta teslimi (SPF/DKIM/PTR), Cloudflare DNS gerçek hesapla, arm64: denenmedi.
- paneld açılışında askı durumu eşitlemesi; kısıtlı token'ın MCP'de yasak araçları gizlemesi; ek veritabanlarının klon/push ile taşınması; silmeden önce otomatik yedek.
- Ülke/ASN IP engeli, dış nokta uptime yoklaması, bayiye paket atama/impersonation: yapılmadı.
- Statik/uygulama sitelerinde taşıma sırasında yazma engellenmiyor; bakım modu WordPress'in 10 dakika kuralıyla sınırlı.
- `www.` vhost'u: NXDOMAIN ise artık yazılmıyor (yalnız birim testli, gerçek sunucuda DNS'li/DNS'siz senaryo denenmedi); DNS sonradan eklenirse vhost yeniden üretilene kadar `www` yönlenmez.
- Sertleştirme turu sonrası kalanlar (2026-12-13): ana SFTP girişi hâlâ chroot'suz (yalnız yapılandırma dosyaları ve sırlar okunamaz hale geldi; `/proc` komut satırları, paylaşımlı `/tmp` ve alan adı varlığı açık: `docs/sftp-hardening-plan.md`); cron site kullanıcısıyla serbest kabuk komutu çalıştırır (systemd sandbox gerekir); Caddy `/var/lib/caddy` altındaki TLS özel anahtarlarını sembolik bağ üzerinden sunabilecek yetkidedir (bağ taraması 5 dakikada bir, kök çözüm ayrı Caddy süreci/yalıtım); secrets.key aynı kullanıcıya ait olduğundan ele geçirilmiş paneld sırları yine okur; uzak yedek kimlik bilgileri bu şifrelemenin kapsamı dışında.
- Eksik e2e: arayüz ekranlarının gerçek render duman testi (jsdom/Playwright kurulu değil).
- Tarihsel "KAPATILMADI" listeleri: `docs/history/audit-2026-12.md`.
