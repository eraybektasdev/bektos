# bektOS yol haritası

[v0.1.0](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0) sonrasında öncelik site yalıtımı ve kurulum güvenilirliğidir. Aşağıdaki çalışmalar için yayın tarihi belirlenmedi. Tamamlanan çalışmalar [değişiklik geçmişinde](CHANGELOG.md), deneme sonuçları [durum belgesinde](docs/STATUS.md) yer alır.

## Site yalıtımı ve veri koruması

- Caddy’nin site dışındaki dosyaları sembolik bağlantılar üzerinden sunmasını önlemek. Ayrı bir dosya sistemi görünümünü ve sınırlı yetkiyle çalışan ikinci bir süreci değerlendirmek. [SFTP ve site yalıtımı planı](docs/sftp-hardening-plan.md)
- Ana SFTP kilidini (site başına isteğe bağlı) varsayılan yapmak ve cron görevlerinin ağ çıkışını sınırlamak (dosya sistemi ve kaynak sınırı uygulandı: [docs/cron-hardening-plan.md](docs/cron-hardening-plan.md)).
- Docker uygulamalarında salt okunur kök dosya sistemi, ilk yönetici hesabı ve imaj özetlerinin güncellenmesi için kurallar belirlemek.
- Panel açılışında askı durumunu eşitlemek, MCP araç listesini token izinlerine göre süzmek ve uzak yedek kimlik bilgilerinin saklanmasını gözden geçirmek.
- Site silmeden önce otomatik yedek almak, ek veritabanlarını klonlama ve canlıya aktarma kapsamına eklemek. Statik ve uygulama sitelerinde taşıma sırasında yazma işlemlerini sınırlamak.

## Kurulum ve doğrulama

- Temiz VPS üzerinde `get.sh` ile ilk kurulumu ve arm64 paketlerini doğrulamak.
- `e2e-hosts` betiğindeki panel alan adı varsayımını ve `e2e-sftp2` betiğinin çalışma sırasına bağımlılığını gidermek.
- Dosya işlemlerinde yarış koşullarını ve periyodik bağlantı taramasını gerçek sunucuda sınamak.
- Gerçek Cloudflare hesabı, giden e-posta teslimi, Docker mağazası, PHP katalog uygulamaları ve ek PHP sürümü kurulumu için uçtan uca kontrolleri tamamlamak.
- `www` kaydının sonradan eklenmesini ve bulunmamasını gerçek DNS ile sınamak.

## Kullanım ve belgeler

- Arayüzün tarayıcıda açıldığını ve temel işlemlerin çalıştığını otomatik olarak denetlemek.
- Belge adlarında ortak bir dil ve adlandırma düzeni belirlemek.
- Ülke ve ağ numarasına göre IP engelleme, dış noktadan erişilebilirlik ölçümü, bayiye paket atama ve müşteri olarak giriş seçeneklerini değerlendirmek.
