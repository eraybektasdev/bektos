# Klonlama, staging ve "yeni isimle geri yükle"

Panel → WordPress sitesi → *Klonla* (API: `POST /sites/{id}/clone`, MCP: `clone_site`, önce önizler).

- **Kaynak:** sitenin şu anki hali **ya da** bir yedeği ("yeni isimle geri yükle": canlı siteye dokunmadan eski bir hali başka adreste açar).
- **Ne olur:** yeni sistem kullanıcısı, PHP-FPM havuzu, veritabanı ve Caddy ayarı kurulur; dosyalar ve veritabanı kopyalanır; `https://eski`, `http://eski` ve `//eski` adresleri tüm tablolarda (serileştirilmiş veri dahil, `wp search-replace`) yeni adresle değiştirilir. Yönetici hesapları kaynakla aynıdır.
- **Test (staging) modu:** arama motorlarına kapatılır (`blog_public=0`, `X-Robots-Tag: noindex`) ve siteye parola konur (kullanıcı `staging`, parola bir kez gösterilir; Caddy'de yalnızca bcrypt özeti durur).
- Kaynak site değişmez. Bir adım başarısız olursa kurulan her şey (kullanıcı, veritabanı, havuz, Caddy dosyası) geri alınır.

## Güvenlik kararları
- **`wp-config.php` kopyalanmaz, yeniden yazılır:** klon kendi veritabanı kullanıcısı/parolasıyla çalışır; kaynağın veritabanına erişemez (testle doğrulandı). Böylece test sitesinde yapılan bir hata canlı veriyi bozamaz. Tablo öneki korunur.
- **Canlı siteden klonlamada** kaynak dosyalar root ile değil, kaynak sitenin kullanıcısıyla okunup (`tar`) yeni sitenin kullanıcısıyla yazılır; kaynakta `public` klasörü ya da `wp-config.php` başka bir sitenin dosyasına sembolik bağlantı olsa bile root o dosyaları okumaz. Kaynak kullanıcının okuyamadığı bir dosya (örn. başka bir kullanıcıya ait) varsa klonlama hata verir. Yedekten klonlamada arşiv zaten root'a ait bir klasöre açılır, `cp -a` ile kopyalanır.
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

# Test sitesinden canlıya aktarma (push)

Panel → test sitesi → *Canlıya aktar* (API: `POST /sites/{id}/push`, MCP: `push_to_live`). Hedef canlı siteyi seçer, ne aktarılacağını belirler ve **canlı sitenin alan adını yazarak** onaylarsınız (kaynağın adı sayılmaz).

| Seçim | Ne olur |
|---|---|
| `code` | `wp-content/themes`, `plugins`, `mu-plugins` klasörleri test sitesindekiyle değiştirilir. Kopyalama root ile değil, test sitesinin kullanıcısıyla okunup canlı sitenin kullanıcısıyla yazılır (wp-content içindeki sembolik bağlantılar başka siteye ya da sistem dosyalarına ulaşamaz) |
| `db` | canlı veritabanı tabloları test sitesininkiyle değiştirilir, adresler (`test → canlı`) düzeltilir |
| `all` | ikisi birden |

## Güvenlik ağı
1. **Önce canlı sitenin tam yedeği alınır**; alınamazsa hiçbir şey değişmez.
2. Aktarım sonrası WordPress eklenti/temalarla birlikte yüklenmeyi dener; **yüklenemezse canlı site otomatik olarak aktarım öncesi yedeğe geri yüklenir** (testle doğrulandı: siteyi bozan eklenti canlıya girmedi).
3. **Hiçbir zaman aktarılmayanlar:** canlı sitenin `wp-config.php`'si (veritabanı bilgileri), `uploads` (canlıda yüklenen görseller), WordPress çekirdeği.
4. Canlının arama motoru görünürlüğü korunur (test sitesindeki `blog_public=0` canlıya geçmez). Test sitesinin parolası/`noindex` başlığı Caddy ayarında olduğu için canlıya taşınmaz.
5. Tablo önekleri farklıysa veritabanı aktarımı reddedilir.

## Sınırlar (dürüst liste)
- **Veritabanı aktarımı canlıdaki yeni içeriğin üzerine yazar:** kopyadan sonra canlıda gelen siparişler, yorumlar, form kayıtları, yeni yazılar kaybolur (yedekte durur). Sık güncellenen/e-ticaret sitelerinde yalnızca `code` kullanın.
- Tablo bazında/seçmeli veritabanı birleştirme yok. Canlıda olup test sitesinde olmayan tablolar silinmez, aynı adlı tablolar değiştirilir.
- Kod aktarımı **klasörü tümüyle değiştirir**: canlıda olup test sitesinde olmayan eklenti/temalar silinir.
- **Test sitesinde `wp-content/themes`, `plugins` ya da `mu-plugins` kendisi sembolik bağlantıysa kod aktarımı reddedilir** (yedek, bakım modu, hiçbir değişiklik yapılmadan; hata hangi klasör olduğunu söyler). Sebep: tar bağlantıyı bağlantı olarak paketler, `--strip-components=1` onu atar ve canlıdaki klasör BOŞ bir klasörle değişirdi. Bağlantıyı gerçek bir klasörle değiştirip yeniden deneyin. Klasörlerin İÇİNDEKİ bağlantılar olduğu gibi (bağlantı olarak) kopyalanır, izlenmez. Canlıdaki klasör bağlantıysa bağlantı yeni gerçek klasörle değişir, hedefine dokunulmaz.
- **Salt-okunur (0555) alt klasörler:** önceki aktarımdan kalan ya da kopyalanan ağaçta yazma izni olmayan klasör `rm -rf`'yi başarısız kılar. Silmeden önce canlı site kullanıcısı o ağaçta kendine `u+rwX` verir (`chmod -R`, içerideki bağlantıları izlemez), sonra siler. Eski klasör yine de silinemezse aktarım başarılı sayılır, adım listesine uyarı düşer, artık sonraki aktarımda temizlenir. Test sitesinde okunamayan (0000) bir alt klasör varsa kopyalama hata verir ve canlı site yedeğe döner.
- Sağlık kontrolü wp-cli yüklemesidir; ön yüzde görsel bozulmayı yakalamaz. Aktarımdan sonra siteye bakın, gerekirse *Yedekler*'den geri dönün.
- Kaynak ve hedefin ilişkisi izlenmez; panel herhangi iki WordPress sitesi arasında aktarmaya izin verir (yön yanlışsa canlıyı test sitesiyle ezersiniz: onay alanındaki alan adına dikkat).

**Bakım modu (denetim 10. küme):** canlı site, yedeğinden önce WordPress bakım moduna alınır ve aktarım (başarısızsa otomatik geri yükleme dahil) bitince çıkarılır; yedek ile geri yükleme arasında gelen yazmalar böylece silinmez. Ayrıntı ve sınır (WordPress 10 dakikadan eski bakım dosyasını yok sayar): `docs/wp-toolkit.md`. Site taşıma/yeniden adlandırma da eski WordPress sitesini yedekten önce bakıma alır (statik/uygulama sitelerinde bu mod yok, önizleme uyarır). Gerçek sunucuda DENENMEDİ.
