# Kaynak izleme

Panelde **İzleme** sayfası: sunucunun işlemci, bellek, disk ve yük grafikleri (1 saat / 24 saat / 7 gün) ve her sitenin disk, yedek, bellek, işlemci kullanımı.

- **Ölçüm:** `paneld` dakikada bir `/proc` ve disk bilgisini okur (root gerekmez), SQLite'a yazar, 7 günden eskisini siler. Disk kökü `/` ölçülür. Bellek "kullanılan" değeri, geri alınabilir önbelleği saymaz (`free`'nin "available" mantığı).
- **Uyarılar:** disk ≥ %85 uyarı, ≥ %95 kritik; bellek ≥ %92 uyarı. Uyarı her sayfanın üstünde görünür ve denetim günlüğüne durum değiştiğinde **bir kez** yazılır (dakikada bir değil).
- **Site başına kullanım:** ajan `du` (site klasörü ve yedekleri) ve `ps` (site kullanıcısının süreçleri) çalıştırır; sonuç 5 dakika önbelleklenir, **Yenile** önbelleği atlar. Büyük sitelerde ölçüm birkaç saniye sürebilir.
- **AI ajanlar:** `get_resource_usage` (sistem durumu; `kind=sites` ile site başına) salt okunur token ile çağrılabilir.

## Sınırlar (dürüstçe)
- Yalnızca Linux (`/proc`); macOS'ta geliştirme sırasında ölçüm boş kalır.
- İşlemci yüzdesi dakikalık ortalamadır; saniyelik tepeleri göstermez. Site başına işlemci, her sürecin ömrü boyunca ortalamasıdır (`ps pcpu`), anlık değil.
- PHP siteleri yalnızca istek işlenirken süreç taşır (`ondemand`); boştayken bellek/işlemci "—" görünür.
- Yalnızca kök disk (`/`) izlenir; ayrı bir diske bağlanmış `/srv` ya da `/var/backups` varsa o ayrıca ölçülmez.
- Uyarılar panel açıkken görünür ve günlüğe düşer; ayrıca **Bildirimler** sayfasındaki kutuya, seçtiyseniz webhook ve e-postaya da gider (bkz. notifications.md).
- 1 dakikalık örnekleme nedeniyle panel yeniden başlayınca o dakikalık ölçüm kaybolabilir.
