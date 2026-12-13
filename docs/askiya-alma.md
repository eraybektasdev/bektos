# Site askıya alma

Yönetici bir siteyi geçici olarak kapatıp daha sonra eski haline getirebilir. Müşteri kendi sitesini askıya alamaz ve yönetici askıya aldıysa geri açamaz.

## Askıya alınca ne olur
- **Caddy** siteye `503` + sade bir "askıya alındı" sayfası döner (`Retry-After: 3600`, `X-Robots-Tag: noindex`, `Cache-Control: no-store`). Sayfa sabit metindir; panelden girilen "neden" bu sayfaya girmez. `www` yönlendirmesi ve alan adı (SSL sertifikası) korunur.
- **WordPress:** PHP-FPM havuz dosyası kaldırılır ve ilgili PHP sürümü yeniden yüklenir (havuz tüm siteler için ortak olduğundan diğer siteler etkilenmez). Sitenin açık PHP işlemleri sonlandırılır.
- **Next.js / Node:** uygulama servisi `systemctl disable --now` ile durdurulur (birim dosyası silinmez).
- **Zamanlı görevler:** `/etc/cron.d/bektos-<id>` kaldırılır; görev listesi saklanır.
- **Yedekler:** otomatik (zamanlı) yedek turu askıdaki siteyi atlar. Elle yedek alma, yedek listeleme ve silme çalışır.
- Askıdayken siteyi değiştiren işlemler (cron, PHP ayarı, dağıtım, geri yükleme, kaynak limitleri, WordPress araçları/güncellemesi, korumalı klasör, yönlendirme / hata sayfası / bakım modu, önbellek, klonlama, canlıya aktarma) "site askıya alınmış; önce geri açın" hatası verir. Webhook ile dağıtım da reddedilir (404).

## Geri açınca
Asıl Caddy yapılandırması (güncel erişim günlüğü / istek süzgeci ayarlarına göre), PHP havuzu, uygulama servisi ve zamanlı görevler yeniden kurulur; ardından site HTTP ile denenir. Sağlık denetimi yalnız bir uyarıdır: başarısız olursa (ör. site zaten HTTP 500 veriyorsa) yanıttaki adımlarda "UYARI" görünür ama site yayında olduğu için askı durumu kaldırılır; aksi halde bozuk bir site hiç geri açılamaz ve yazma işlemleri kalıcı kilitlenirdi.

Geri açma, sağlık beklemesinden (uygulama için ~150 sn) ÖNCE ajanın genel kilidini bırakır ve askı durum dosyalarını siler: bekleme sırasında diğer sitelerin işlemleri durmaz, ajan çökse ya da iş iptal edilse bile site canlıyken "askıda" görünmez. Yalnız bu sitenin kendi kilidi yanıt hazır olana dek sürer.

## Korunanlar
Dosyalar, veritabanı, yedekler, görev listesi ve birim dosyası hiçbir adımda silinmez. Askıdaki site silinebilir; askı artıkları da temizlenir.

## Sınırlar
- E-posta, DNS, MariaDB sunucusu ve SFTP askıdan etkilenmez: askıdaki sitenin SFTP kullanıcısı ve veritabanı erişilebilir kalır (tam izolasyon için ayrıca `usermod -L` gibi bir karar gerekir; yapılmaz).
- Askıya alma / geri açma sırasında bir adım başarısız olursa yapılan adımlar geri alınır.
- Erişim günlüğü askıdayken askı sayfası için yazılmaz.

## Kullanım
- Panel: Site sayfası → Gelişmiş → "Siteyi askıya al" / "Geri aç". Site listesinde "askıda" rozeti görünür.
- API: `POST /api/v1/sites/{id}/suspend` (gövde isteğe bağlı `{"reason": "..."}`, en çok 200 karakter, yalnızca işlem kaydına yazılır) ve `POST /api/v1/sites/{id}/resume`. İkisi de yinelenebilir (idempotent) ve `{site, steps}` döner. Yalnızca yönetici oturumu ya da tam yetkili / `sites:write` izinli token; müşteri ve izleyici 403.
- MCP: `suspend_site`, `resume_site` (`confirm=true` verilmedikçe yalnızca önizleme).
- WHMCS: SuspendAccount / UnsuspendAccount bu uçları çağırır.
