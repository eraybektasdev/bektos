# Klonlama, staging ve "yeni isimle geri yükle"

Panel → WordPress sitesi → *Klonla* (API: `POST /sites/{id}/clone`, MCP: `clone_site`, önce önizler).

- **Kaynak:** sitenin şu anki hali **ya da** bir yedeği ("yeni isimle geri yükle": canlı siteye dokunmadan eski bir hali başka adreste açar).
- **Ne olur:** yeni sistem kullanıcısı, PHP-FPM havuzu, veritabanı ve Caddy ayarı kurulur; dosyalar ve veritabanı kopyalanır; `https://eski`, `http://eski` ve `//eski` adresleri tüm tablolarda (serileştirilmiş veri dahil, `wp search-replace`) yeni adresle değiştirilir. Yönetici hesapları kaynakla aynıdır.
- **Test (staging) modu:** arama motorlarına kapatılır (`blog_public=0`, `X-Robots-Tag: noindex`) ve siteye parola konur (kullanıcı `staging`, parola bir kez gösterilir; Caddy'de yalnızca bcrypt özeti durur).
- Kaynak site değişmez. Bir adım başarısız olursa kurulan her şey (kullanıcı, veritabanı, havuz, Caddy dosyası) geri alınır.

## Güvenlik kararları
- **`wp-config.php` kopyalanmaz, yeniden yazılır:** klon kendi veritabanı kullanıcısı/parolasıyla çalışır; kaynağın veritabanına erişemez (testle doğrulandı). Böylece test sitesinde yapılan bir hata canlı veriyi bozamaz. Tablo öneki korunur.
- Kopyalanan dosyaların ACL'leri sıfırlanıp yeni sitenin sahibiyle yeniden kurulur; `wp-config.php`'ye web sunucusu erişemez.
- Hedef alan adı kaynakla başlamamalı (`a.com` → `a.com.tr` adres değişimini kendi çıktısı üzerinde tekrar uygulardı).

## Sınırlar (dürüst liste)
- **Test sitesinden canlıya aktarma (push) yok.** Staging'de yaptığınız değişikliği canlıya taşımak şimdilik elle.
- `wp-config.php` içindeki özel sabitler (bellek sınırı, multisite vb.) **taşınmaz**; panelin yazdığı standart yapı kullanılır.
- **Test sitesi gerçek e-posta gönderebilir** (kopya, canlı sitenin eklentilerini ve müşteri verisini içerir). E-posta/ödeme eklentilerini test modunda kapatın.
- Yeni alan adının A kaydı sunucuya yönlenmiş olmalı (SSL için). Staging'de WordPress'in kendine yaptığı bazı istekler (cron/site sağlığı) parola yüzünden uyarı verebilir.
- Staging parolası koruma içindir, yedek/sır saklama yerine kullanılmamalı.
- Yalnızca WordPress; Next.js/Node siteleri klonlanmaz.
- Büyük sitelerde kopya, kaynağın boyutu kadar ek disk ve süre gerektirir; boş yer denetlenmez.
