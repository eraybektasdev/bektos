# Site yönetim ekranı, kurulum sihirbazı ve WordPress araçları

Siteler sayfasında bir alan adına tıklayınca o sitenin kendi yönetim ekranı açılır. Sol menü de aynı mantıkla gruplanır: **Genel** (Anasayfa), **Web** (Siteler, Uygulamalar, Alan adı/DNS, E-posta, Yedekleme), **Güvenlik**, **Sunucu**, **Hesap**. Anasayfadaki "Hızlı başlangıç" kartları sık işlere (yeni WordPress, içe aktarma, e-posta, DNS, yedek, güvenlik taraması) tek tıkla götürür.

## Yeni site sihirbazı
`Siteler → Yeni site`: önce tür (WordPress, Next.js, Node.js, **Statik site**), sonra o türün ayarları.

WordPress için seçilebilenler (`GET /api/v1/wizard/options` sunucuda kurulu olanı söyler):
- **PHP sürümü**: sunucuda kurulu php-fpm sürümleri. Tek sürüm kuruluysa ekranda nasıl yenisini kuracağınız yazar. Panelden PHP sürümü *kurmak* yoktur (Ubuntu'da ek depo gerekir).
- **WordPress sürümü**: "en son" ya da wordpress.org'un yayımladığı bir sürüm.
- **Site dili**, **site başlığı**, **yönetici kullanıcı adı / e-posta / parola** (boş bırakılırsa parola otomatik üretilir ve bir kez gösterilir).

Aynı alanlar API'de `POST /api/v1/sites` gövdesinde `php_version`, `wp_version`, `locale`, `title`, `admin_user`, `admin_email`, `admin_password` olarak gelir; sunucu tarafında doğrulanır (sürüm ve dil kalıpları, yönetici adı). Hatalı seçimde site kurulmaz.

**Statik site**: PHP ve veritabanı yok. Caddy `public/` klasörünü doğrudan sunar; örnek bir `index.html` yazılır, `www` adresi ana adrese 301 ile yönlenir. Dosyalar, yedek/geri yükleme, zararlı yazılım taraması ve silme çalışır; kaynak limiti ve cron anlamsız olduğu için reddedilir.

## Site sayfasındaki sekmeler
| Sekme | İçeriği |
|---|---|
| Genel | Durum, disk, bellek/işlemci, SSL, son yedek, hızlı işlemler |
| WordPress | Sürüm ve güncellemeler, PHP sürümü/limitleri, **Site ayarları**, eklenti ve tema listesi, araçlar (önbellek, klonla, canlıya aktar) |
| Uygulama | (Next.js/Node) yeniden yayınla, uygulama günlüğü, Git webhook |
| Alan adları | Ana adres ve **yönlendirilen alan adları** |
| Günlükler | Son istekler (erişim günlüğü) ve WordPress hata ayıklama günlüğü |
| Dosya ve veri | Dosya yöneticisi, veritabanı, SFTP, cron |
| Yedekler | Yedek al, geri yükle |
| Güvenlik | Zafiyet taraması, zararlı yazılım taraması, dizin koruması |
| Gelişmiş | Kaynak limitleri, siteyi silme |

## WordPress araçları
- **WordPress paneline gir** (`POST /sites/{id}/wp/login`): tek kullanımlık giriş. Sunucu site klasörüne rastgele adlı bir PHP dosyası yazar, 2 dakika geçerlidir, kullanılınca ya da süresi dolunca kendini siler (artık dosyalar temizlenir); parolayı bilmenize gerek kalmaz. Yalnızca oturumla çalışır (token ile değil).
- **Site ayarları** (`GET /wp/settings`, `POST /wp/setting` `{name, value}`):
  - `maintenance`: bakım modu (ziyaretçi 503 sayfası görür, yönetici girişi sürer);
  - `search_visible`: arama motorlarında görünme (`blog_public`);
  - `debug`: `WP_DEBUG` + `WP_DEBUG_LOG` açılır, `WP_DEBUG_DISPLAY` her zaman kapalı kalır — hatalar ziyaretçiye değil `wp-content/debug.log` dosyasına yazılır (Günlükler sekmesinde görünür).
- **Eklenti / tema** (`POST /wp/plugin`, `/wp/theme`, `{action, slug}`): eklenti için `activate`, `deactivate`, `update`, `delete`; tema için `activate`, `update`, `delete`. Etkin tema silinmez. Etkinleştirme sonrası site HTTP 5xx'e düşerse etkinleştirme otomatik geri alınır.

## Yönlendirilen alan adları
`Alan adları` sekmesi (`GET/POST/DELETE /sites/{id}/domains`, ekleme/silme yalnızca yönetici): eski alan adınızı ya da yazım varyantlarını bu siteye **301** ile yönlendirir; yol ve parametreler korunur. Her yönlendirme `/etc/caddy/sites/_redir-<alias>.caddy` dosyasıdır ve ilk satırı hedef siteyi gösterir (başka siteye ait ya da var olan bir site alan adı üzerine yazılamaz). Caddy yeniden yüklenemezse değişiklik geri alınır. Site silinince yönlendirmeleri de silinir. Alan adının A kaydı bu sunucuyu göstermelidir; SSL otomatik alınır.

## Günlükler
- **Son istekler** (`GET /sites/{id}/logs/site`): bu siteye gelen son 200 istek (zaman, durum, yöntem, adres, IP, boyut). Veri Caddy erişim günlüğünden gelir; bu günlük **yalnızca Güvenlik duvarı sayfasında "WordPress giriş koruması" açıkken** tutulur (tüm siteler için ortak anahtar). Kapalıysa sayfa bunu söyler ve oraya yönlendirir.
- **WordPress hata ayıklama günlüğü**: `wp-content/debug.log` dosyasının son 200 satırı (Site ayarlarında "Hata ayıklama" açıkken dolar).

## Bilinen sınırlar
Panelden PHP sürümü kurma, WordPress staging'i için arama-değiştirme, site başına ayrı SSL sekmesi, ek veritabanı/kullanıcı oluşturma, bayi (reseller) rolü, disk/trafik kotası ve siteyi askıya alma yoktur.
