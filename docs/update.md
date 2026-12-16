# Panel güncelleme

`install/update.sh` yeni `paneld` ve `panel-agent` binary'lerini kurar, servisleri yeniden başlatır ve panel
20 denemede `/api/v1/health` üzerinden başarılı HTTP yanıtı vermezse **eski sürüme otomatik döner**.

`/api/v1/health` kimliksizdir ve artık ajan soketini de yoklar: `{"status":"ok","agent_ok":true}`. Ajan yanıt vermiyorsa (`panel-agent` durmuş, soket yok ya da takılı) `{"status":"degraded","agent_ok":false}` döner; HTTP durumu **yine 200**'dür, çünkü `update.sh` yalnız HTTP başarısına bakar ve ajanın o an yeniden başlıyor olması geri dönüşü tetiklememelidir. İzleme araçlarınız `agent_ok` alanını denetlemelidir. Ajan yoklaması 5 saniye önbelleğe alınır, 3 saniyede zaman aşımına uğrar ve hata metni dışarı verilmez. Ajan bağlı olmayan (kuru çalışma) panelde `agent_ok` alanı yoktur.

```bash
sudo ./install/update.sh ./bin                      # derlenmiş binary'ler (SHA256SUMS varsa doğrulanır)
sudo ./install/update.sh https://…/bektos.tar.gz <sha256>   # indirme: beklenen SHA-256 zorunludur
```

Eski binary'ler ve veritabanı `/var/lib/bektos/update-backup/<YYYYAAGG-SSDDSS>/` altına (yalnız root okur) yedeklenir; her güncelleme kendi dizinini açar, son 5 yedek saklanır. Veritabanı WAL kipinde olduğundan yedek `sqlite3 .backup` ile tutarlı alınır (`install.sh` `sqlite3` paketini kurar); `sqlite3` yoksa panel birkaç saniye durdurulup `bektos.db` (+ `-wal`/`-shm`) kopyalanır. Sağlık denetimi adresi `PANEL_ADDR` verilmişse ondan, yoksa kurulu `bektos.service` birimindeki `-addr` değerinden okunur.

## Dağıtım ve geri dönüş

- [GitHub Releases](https://github.com/eraybektasdev/bektos/releases) sayfasından mimarinize uygun arşivi ve `SHA256SUMS` dosyasını indirebilirsiniz. Panelde otomatik sürüm güncelleme düğmesi yoktur: panel kendini güncellemez. Bunun yerine **yeni sürüm bildirimi** vardır: panel günde bir kez GitHub'ın herkese açık "en son sürüm" sayfasını (`api.github.com/repos/eraybektasdev/bektos/releases/latest`) okur; yeni bir kararlı sürüm varsa yöneticiye Genel bakış'ta bir uyarı gösterir ve **Sunucu → Panel sürümü** kartında kurulu/son sürümü ve sürüm notları bağlantısını verir (`GET /api/v1/version`). İstek kimlik, alan adı ya da kurulu sürüm göndermez, yalnızca genel bir `User-Agent` taşır; yine de sunucunuzun IP adresi GitHub'a görünür. Kapatmak için `paneld`'yi `-update-check=false` ile başlatın (systemd biriminin `ExecStart` satırı). Geliştirme derlemeleri (`dev`) hiç sormaz. Sürümü sunucuda `paneld --version` ile de görebilirsiniz.
- İndirme modu yalnızca SHA-256 doğrular; **imza doğrulaması yok**. Özeti güvenilir bir kanaldan alın.
- Geri dönüş binary'leri **ve** veritabanını güncelleme öncesi yedekten geri koyar (yeni sürümün bu arada yazdıkları kaybolur; başarısız sürümün veritabanı `bektos.db.basarisiz-surum` olarak yedek dizininde kalır). Veritabanı geri yüklenemezse betik uyarır ve yedek yolunu yazar.
- v0.1.1 → v0.1.2 güncellemesi de aynı betikle denendi (2026-12-16): 25 kontrol, 0 başarısız; `get.sh`'ın mevcut kurulumun üstünde yeniden çalıştırılması da veriyi bozmadı.
- v0.1.0 → v0.1.1 güncellemesi Ubuntu 24.04 VPS üzerinde indirme kipiyle (SHA-256 doğrulamalı) denendi (2026-12-16, `test/e2e-upgrade.sh`): siteler, veritabanı, yedekler, güvenlik duvarı ve cron görevleri korundu; cron dosyası yeni biçime otomatik geçti. Ubuntu 24.04 VPS üzerinde yerel ikili dosyalarla güncelleme de denendi. Bozuk ikili dosyalarla geri dönüş konteynerde, veritabanı yedekleme ve geri yükleme yardımcıları birim testlerinde denendi. HTTPS adresinden güncelleme ve VPS üzerinde tam geri dönüş henüz doğrulanmadı. [Doğrulama kapsamı](STATUS.md)

## Yeniden kurulum
`install.sh` yeniden çalıştırıldığında `PANEL_ADDR` ve `PANEL_DOMAIN` belirtilmezse mevcut adres, HTTPS ve vekil ayarları korunur. Kurucu, gerektiğinde Caddyfile dosyasını yedekleyerek site yapılandırmalarını veya yönetim soketini ekler. Eski kurulumlarda Caddy yönetim soketine geçiş için [kurulum betiğinin](../install/install.sh) yeniden çalıştırılması gerekir. Yalnızca `update.sh` çalıştırmak bu geçişi yapmaz.
