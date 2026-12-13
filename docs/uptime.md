# Çalışma süresi (uptime) geçmişi

İzleyici (`internal/api/watch.go`) her dakika etkin sitelere yoklama yapar. Bu yoklamaların **her sonucu** artık `uptime_checks` tablosuna yazılır; çalışma yüzdesi, yanıt süresi ve kesinti listesi bu satırlardan hesaplanır. Kayıtlar 30 gün tutulur (saatte bir temizlenir).

- **Yoklama:** sunucudaki Caddy'ye (127.0.0.1:443, SNI ve Host = alan adı). 5xx ya da bağlantı hatası = kapalı; 2xx-4xx = açık; bakım modundaki 503 kesinti sayılmaz (`X-Bektos-Maintenance`).
- **Kesinti:** iki ardışık başarısız yoklama (`siteDownAfter`). Aynı kural `site_down` bildirimini de üretir; yanıt süresi yalnız başarılı yoklamalarda ölçülür.
- **API:** `GET /uptime` (tüm siteler: açık mı, 24 saat/7 gün/30 gün yüzdesi, ort. yanıt, 7 günlük kesinti sayısı; kapalılar önce), `GET /sites/{id}/uptime?days=1|7|30` (yüzde, ort./p95 yanıt, kesinti listesi, en çok 48 dilimli seri). Müşteri rolü ve siteye kısıtlı token yalnız kendi sitelerini görür. Özel token izni: `server` (liste), `sites` (tek site).
- **MCP:** `get_uptime` (site_id verilmezse tümü; salt okunur).
- **Arayüz:** "Çalışma süresi" (Sunucu grubu): site tablosu + seçilen sitenin yanıt süresi çubukları ve kesinti tablosu.

## Sınırlar
- Ölçüm **sunucunun kendisinden** yapılır; DNS hatası, sunucuya giden ağın kopması ya da yalnız dışarıdan görülen sorunlar ölçülmez. Gerçek bir dış nokta (başka sunucudan yoklama) YOK.
- Panel kapalıyken yoklama yapılmaz; o aralık "kesinti" değil, boşluk olarak kalır (yüzde yalnız yapılan yoklamalardan hesaplanır).
- Özel yol, anahtar sözcük denetimi ya da yoklama aralığı ayarı yok (her zaman `/`, dakikada bir).
- Site yeniden adlandırılırsa (taşıma) eski alan adının geçmişi yeni adla birleşmez.
- [Doğrulama kayıtları](STATUS.md) erişilebilirlik geçmişi için VPS üzerinde uçtan uca deneme bildiriyor. Tarayıcıda gerçek veriyle elle doğrulama kaydı bulunmuyor. Birim ve API testleri `internal/store/uptime_test.go` ve `internal/api/uptime_test.go` dosyalarındadır.
