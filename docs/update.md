# Panel güncelleme

`install/update.sh` yeni `paneld` ve `panel-agent` binary'lerini kurar, servisleri yeniden başlatır ve panel
20 saniye içinde `/api/v1/health` yanıtı vermezse **eski sürüme otomatik döner**.

`/api/v1/health` kimliksizdir ve artık ajan soketini de yoklar: `{"status":"ok","agent_ok":true}`. Ajan yanıt vermiyorsa (`panel-agent` durmuş, soket yok ya da takılı) `{"status":"degraded","agent_ok":false}` döner; HTTP durumu **yine 200**'dür, çünkü `update.sh` yalnız HTTP başarısına bakar ve ajanın o an yeniden başlıyor olması geri dönüşü tetiklememelidir. İzleme araçlarınız `agent_ok` alanını denetlemelidir. Ajan yoklaması 5 saniye önbelleğe alınır, 3 saniyede zaman aşımına uğrar ve hata metni dışarı verilmez. Ajan bağlı olmayan (kuru çalışma) panelde `agent_ok` alanı yoktur.

```bash
sudo ./install/update.sh ./bin                      # derlenmiş binary'ler (SHA256SUMS varsa doğrulanır)
sudo ./install/update.sh https://…/bektos.tar.gz <sha256>   # indirme: beklenen SHA-256 zorunludur
```

Eski binary'ler ve veritabanı `/var/lib/bektos/update-backup/<YYYYAAGG-SSDDSS>/` altına (yalnız root okur) yedeklenir; her güncelleme kendi dizinini açar, son 5 yedek saklanır. Veritabanı WAL kipinde olduğundan yedek `sqlite3 .backup` ile tutarlı alınır (`install.sh` `sqlite3` paketini kurar); `sqlite3` yoksa panel birkaç saniye durdurulup `bektos.db` (+ `-wal`/`-shm`) kopyalanır. Sağlık denetimi adresi `PANEL_ADDR` verilmişse ondan, yoksa kurulu `bektos.service` birimindeki `-addr` değerinden okunur.

## Sınırlar (dürüst durum)
- **Henüz yayınlanmış bir sürüm kanalı yok**: projenin imzalı release'leri ya da güncelleme sunucusu yok; paneldeki bir "Güncelle" düğmesi bu yüzden eklenmedi. Betik elinizdeki binary'yi (kendi derlemeniz ya da ileride yayınlanacak bir arşiv) güvenle kurar.
- İndirme modu yalnızca SHA-256 doğrular; **imza doğrulaması yok**. Özeti güvenilir bir kanaldan alın.
- Geri dönüş binary'leri **ve** veritabanını güncelleme öncesi yedekten geri koyar (yeni sürümün bu arada yazdıkları kaybolur; başarısız sürümün veritabanı `bektos.db.basarisiz-surum` olarak yedek dizininde kalır). Veritabanı geri yüklenemezse betik uyarır ve yedek yolunu yazar.
- Doğrulanan: test konteynerinde başarılı güncelleme ve bozuk binary ile otomatik geri dönüş (binary'ler; bu turdaki DB yedeği/geri yükleme, zaman damgalı dizin ve birimden adres okuma yardımcıları `install/scripts_test.go` ile birim düzeyinde sınanır, betiğin tamamı bu haliyle gerçek sunucuda/konteynerde DENENMEDİ). Gerçek VPS'te ve indirme modu (https + özet) denenmedi.

## Yeniden kurulum
`install.sh` yeniden çalıştırıldığında `PANEL_ADDR`/`PANEL_DOMAIN` verilmemişse kurulu birimden `-addr`, `-secure-cookies`, `-trust-proxy` ve `_panel.caddy`'deki alan adı korunur (eskiden bayraklar sessizce düşerdi). `/etc/caddy/Caddyfile` siteler dizinini zaten içe aktarıyorsa dokunulmaz; değilse önce `Caddyfile.bektos-bak-<zaman>` olarak yedeklenir. Panel HTTPS yayınını kaldırmak için `/etc/caddy/sites/_panel.caddy` dosyasını elle silin.
