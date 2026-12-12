# Başka sunucudan site içe aktarma (cPanel ve genel arşiv)

Siteler sayfası → **İçe aktar**. Desteklenen arşivler: `.tar.gz`, `.tgz`, `.tar`, `.zip`.

- **cPanel tam yedeği** (`cpmove-kullanıcı.tar.gz`): WordPress klasörü `homedir/public_html` içinde, veritabanı dökümü `mysql/<veritabanı>.sql` içinde bulunur. Hesap çapındaki `mysql.sql` (kullanıcılar/yetkiler) asla içe aktarılmaz.
- **Genel arşiv** (Plesk, DirectAdmin, elle alınmış yedek): içinde `wp-config.php` olan WordPress klasörü ve tek bir `.sql` (veya `.sql.gz`) dosyası olmalı.

## Ne olur
1. Yeni alan adı için normal bir WordPress sitesi kurulur (kendi kullanıcı, veritabanı, PHP havuzu).
2. Arşiv geçici bir klasöre açılır; **sembolik bağlantılar ve özel dosyalar silinir**.
3. Veritabanı dökümü sitenin **kendi veritabanı kullanıcısıyla** içe aktarılır (döküm başka veritabanlarına ya da yetkilere dokunamaz).
4. Dosyalar yerleştirilir, sahiplik ve izinler düzeltilir. `wp-config.php` **yeniden yazılır** (yeni veritabanı bilgileri, yeni güvenlik anahtarları, eski tablo öneki korunur). Eski sunucudan kalan `object-cache.php` ve `advanced-cache.php` silinir.
5. Eski site adresi her yerde yeni alan adıyla değiştirilir (`wp search-replace`).
6. Başarısız olursa yeni site silinir; arşiv sunucuda kalır, tekrar deneyebilirsiniz. Başarılıysa arşiv silinir.

## API
`PUT /api/v1/import/files/{ad}` (ham gövde; `Content-Type: application/json` başlığı gerekir, içerik JSON olmak zorunda değil), `GET /api/v1/import/files`, `DELETE /api/v1/import/files/{ad}`, `POST /api/v1/import` `{"file","domain","admin_email"}`. Hepsi yalnızca oturumla (token ile değil) ve yalnızca yönetici.

```bash
curl -b cookies -H 'Content-Type: application/json' -X PUT --data-binary @cpmove-ben.tar.gz https://panel/api/v1/import/files/cpmove-ben.tar.gz
```

## Sınırlar
- **Plesk'in kendi yedek biçimi (.tar/.zip içinde XML) doğrudan okunmaz**; Plesk'ten WordPress klasörünü ve dökümü kendiniz arşivleyin. Yalnızca WordPress; çoklu site (multisite), e-posta hesapları, cron işleri, DNS kayıtları ve ek alan adları aktarılmaz.
- **Arşiv bağ denetimi:** root'un açtığı arşivlerde (`.tar*` ve `.zip`) açmadan ÖNCE içerik dökümü okunur; bir bağın altına yazılan üye ya da `..` içeren yol varsa arşiv hiç açılmaz (yaprak bağlar, ör. uploads bağı, serbest). `.zip` için `zipinfo -s` dökümü kullanılır (satır biçimi tanınmazsa arşiv reddedilir; ters eğik çizgi `/` sayılır). Döküm akışla satır satır okunur: çok büyük arşivlerde de kırpılmadan, bellek tüketmeden tamamı denetlenir (yalnız klasör/bağ adlarının özeti tutulur; 3 milyondan fazla ayrı klasör/bağ varsa açık hata).
- `wp-config.php` içindeki özel sabitler (bellek sınırı, özel çerez alanları vb.) taşınmaz.
- Eski sunucuya özgü eklentiler (önbellek, güvenlik duvarı) sorun çıkarabilir; panelden kapatılabilir.
- Konteynerde sahte bir cPanel arşiviyle denendi (`test/e2e-import.sh`); gerçek bir cPanel yedeğiyle denenmedi.
