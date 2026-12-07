# Veritabanı yönetimi (WordPress)

Tablo bakımı (denetle/optimize/onar), SQL dökümü indirme/yükleme, yetki matrisi ve uzaktan erişim izin listesi için bkz. [veritabani-araclari.md](veritabani-araclari.md). Panel → WordPress sitesi → *Veritabanı*. API: `GET /sites/{id}/db`, `POST /sites/{id}/db/clean {"op":…}`. MCP: `get_database_info`, `clean_database`.

**Görünen:** toplam boyut, en büyük tablolar, eski revizyon / spam yorum / çöpteki yorum / önbellek (transient) sayıları, autoload boyutu (1000 KB üstü siteyi yavaşlatır).

**Yapılabilen (sabit liste):**
| op | Ne yapar | Önce yedek |
|---|---|---|
| `revisions` | eski yazı sürümlerini siler (`wp post delete`, ilişkili meta ile) | evet |
| `spam` / `trash` | spam / çöpteki yorumları siler | evet |
| `transients` | yalnızca **süresi dolmuş** önbellek kayıtlarını siler | hayır |
| `optimize` | `wp db optimize` | hayır |

## Ek veritabanları
Dosya ve veri sekmesi → **Ek veritabanları** (yalnızca WordPress siteleri). Siteye ek MariaDB veritabanı + kullanıcı açar.
- **Ad:** siz yalnızca son eki verirsiniz (`[a-z][a-z0-9]{0,15}`, ayrılmış: `main`, `mysql`, `test`); tam ad `<site öneki>_<ek>` olur ve veritabanı ile kullanıcı **aynı adı** taşır. Önek sunucuda eklenir, `_` içermeyen ana veritabanı bu kalıba uymaz.
- **Sınır:** site başına en çok 5. Kullanıcı yalnızca kendi veritabanında yetkilidir, varsayılan olarak yalnızca `localhost`'tan bağlanır (uzaktan erişim için bkz. veritabani-araclari.md: sunucu anahtarı + adres izin listesi; sunucu `localhost`, port 3306). Bağlantı sınırı ana kullanıcıyla aynıdır ve **Kaynak limitleri** değişince ek kullanıcılara da uygulanır.
- **Parola:** sunucuda üretilir (24 karakter), yalnızca oluşturma/sıfırlama cevabında bir kez gösterilir; panelde saklanmaz, denetim kaydına ve günlüğe yazılmaz, cevap `Cache-Control: no-store` taşır. Kaybolursa sıfırlayın.
- **Silme:** adı yazarak onaylanır (`confirm`); ana WordPress veritabanı bu yoldan **asla** silinemez. Site silinince ek veritabanları ve kullanıcıları da silinir.
- **Yedek:** ek veritabanları aynı arşive `extra-<ad>.sql` olarak girer; geri yüklemede hâlâ varsa içine yüklenir, silinmişse atlanır (yeniden oluşturulmaz). **Klonlama ve canlıya aktarma ek veritabanlarını kapsamaz.**
- API: `GET /api/v1/sites/{id}/db/extra` (token okuyabilir, parola içermez), `POST …/db/extra {"name"}`, `POST …/db/extra/{ad}/password`, `DELETE …/db/extra/{ad}?confirm={ad}` (son üçü yalnızca tarayıcı oturumu). MCP: yalnızca `list_extra_databases`.
- Adminer ile ek kullanıcı da giriş yapabilir (Adminer sunucusu `localhost`'a bağlanır); bu bilerek ayrıca sınırlanmadı.

## Güvenlik
- **Ham SQL çalıştırma bilerek yok.** İşlemler sabit bir listedir; API ve MCP başka bir şey kabul etmez.
- Her şey wp-cli ile sitenin **kendi kullanıcısı** olarak çalışır; tablo öneki doğrulanır, silinen kimlikler yalnızca sayı olarak komuta girer.
- Silme işlemlerinden önce otomatik yedek alınır; alınamazsa hiçbir şey silinmez. Salt okunur token yalnızca bilgiyi görür.

## Sınırlar
- Site ekranında ham SQL arayüzü yok (Adminer ayrı, bkz. `adminer-whmcs.md`). Ham erişim gerekirse sunucuda `mysql` kullanın.
- Veritabanı boyutu için disk kotası uygulanmaz (disk ölçümü yalnızca dosya/yedekleri sayar); ek veritabanları diski doldurabilir, 5 sınırı yalnızca kısmi önlemdir.
- SQL dışa/içe aktarma artık **Veritabanı araçları** ekranındadır (`veritabani-araclari.md`); yedeğin içindeki `db.sql` ayrıca arşivde durur.
- Autoload şişkinliği yalnızca raporlanır; hangi eklentiden geldiğini otomatik bulmaz.
- `optimize` bazı InnoDB tablolarında boyutu bir miktar **artırabilir** (yeniden yazım); küçülme garanti değildir.
- "Transient" sayısı süresi dolmamışları da içerir, silinecek sayıdan büyük olabilir.

## Tüm siteler: Veritabanları ekranı
Menü: Web → Veritabanları. Tüm WordPress sitelerinin veritabanı adı, kullanıcısı, boyutu (MB), tablo sayısı ve ek veritabanı sayısı tek tabloda görünür (`GET /sites/{id}/db` + `GET /sites/{id}/db/extra`). Node/Next/statik siteler DB kullanmadığı için varsayılan olarak gizlidir ("Tümünü göster" ile soluk satır olarak görünür). Satırdan temizlik/optimize (`POST /sites/{id}/db/clean`, silen işlemlerde onaylı) ve "Ek veritabanları" penceresi (oluştur, parola sıfırla, adını yazarak sil) kullanılabilir. İzleyici salt okunurdur; müşteri yalnız kendi sitelerini görür. Okunamayan site "okunamadı" rozeti alır. Tablo bakımı, döküm, yetki matrisi ve uzaktan erişim için menüde **Araçlar → Veritabanı araçları** vardır.
