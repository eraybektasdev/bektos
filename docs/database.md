# Veritabanı yönetimi (WordPress)

Panel → WordPress sitesi → *Veritabanı*. API: `GET /sites/{id}/db`, `POST /sites/{id}/db/clean {"op":…}`. MCP: `get_database_info`, `clean_database`.

**Görünen:** toplam boyut, en büyük tablolar, eski revizyon / spam yorum / çöpteki yorum / önbellek (transient) sayıları, autoload boyutu (1000 KB üstü siteyi yavaşlatır).

**Yapılabilen (sabit liste):**
| op | Ne yapar | Önce yedek |
|---|---|---|
| `revisions` | eski yazı sürümlerini siler (`wp post delete`, ilişkili meta ile) | evet |
| `spam` / `trash` | spam / çöpteki yorumları siler | evet |
| `transients` | yalnızca **süresi dolmuş** önbellek kayıtlarını siler | hayır |
| `optimize` | `wp db optimize` | hayır |

## Güvenlik
- **Ham SQL çalıştırma bilerek yok.** İşlemler sabit bir listedir; API ve MCP başka bir şey kabul etmez.
- Her şey wp-cli ile sitenin **kendi kullanıcısı** olarak çalışır; tablo öneki doğrulanır, silinen kimlikler yalnızca sayı olarak komuta girer.
- Silme işlemlerinden önce otomatik yedek alınır; alınamazsa hiçbir şey silinmez. Salt okunur token yalnızca bilgiyi görür.

## Sınırlar
- phpMyAdmin/Adminer **yok**: internete açık bir veritabanı arayüzü büyük saldırı yüzeyidir. Ham erişim gerekirse sunucuda `mysql` kullanın.
- SQL dışa/içe aktarma yok (yedeğin içindeki `db.sql` kökte durur; indirme yok).
- Autoload şişkinliği yalnızca raporlanır; hangi eklentiden geldiğini otomatik bulmaz.
- `optimize` bazı InnoDB tablolarında boyutu bir miktar **artırabilir** (yeniden yazım); küçülme garanti değildir.
- "Transient" sayısı süresi dolmamışları da içerir, silinecek sayıdan büyük olabilir.
