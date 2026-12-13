# Uygulama kataloğu

WordPress dışında hazır uygulamaları ve site şablonlarını alan adı girerek kurar; kurulan uygulama panelde **site olarak** görünür.
Ekran: Web > **Uygulama kataloğu**. API: `GET /api/v1/catalog`, `POST /api/v1/catalog/{id}/install`. MCP: `list_app_catalog`, `install_catalog_app`.
Docker tabanlı "Uygulama mağazası" (`apps.md`) ayrı bir özelliktir: orada uygulama konteynerde çalışır, burada PHP-FPM + MariaDB ile site olarak kurulur.

## Katalog
| Kimlik | Uygulama | Sürüm | Tür | Kaynak |
|---|---|---|---|---|
| `nextcloud` | Nextcloud | 35.0.3 | PHP (zip) | `download.nextcloud.com` sabit adres + sha256 |
| `matomo` | Matomo | 6.0.0 | PHP (zip) | `builds.matomo.org` sabit adres + sha256 |
| `laravel` | Laravel iskeleti | 13.11.0 | composer | resmi `laravel/laravel` paketi, sabit sürüm |
| `static-landing` | Tanıtım sayfası | 1 | statik | panele gömülü şablon (ağ yok) |
| `static-soon` | Yakında sayfası | 1 | statik | panele gömülü şablon (ağ yok) |

Katalog kodda sabittir (`internal/sites/catalog.go`). **Serbest adres yoktur:** istek gövdesindeki `url`, `sha256`, `package` gibi alanlar kabul edilmez; yalnızca `domain`, `php_version`, `title`, `admin_user` okunur.
Her kayıtta ad, açıklama, tür, gereksinimler (PHP sürümü ve eklentileri, composer, unzip, boş disk, veritabanı), sürüm ve kaynak vardır. Tutarlılık birim testle denetlenir (çalışma sırasında değil): `latest`, `http://`, sha256'sız arşiv, sürüm aralığı reddedilir (`TestCatalogIsConsistent`, `TestCheckCatalogRejectsUnpinned`); katalog koda gömülü olduğundan çalışırken değişmez.

## Kurulum akışı
1. **Ön denetim** (sunucuda hiçbir değişiklik yapmaz): PHP sürümü ve `php -m` eklentileri, composer, unzip, boş disk, MariaDB erişimi. Eksik varsa API 400 + `blockers` döner, ekran kurma düğmesini kapatır.
2. **İndirme ve doğrulama**: yalnız https, boyut sınırlı, sha256 hesaplanır; **özet uyuşmazsa sistemde hiçbir şey değişmeden durur.** Statik şablonlarda indirme yoktur.
3. Site kullanıcısı, PHP-FPM havuzu, MariaDB veritabanı + kullanıcı (parola stdin ile, komut satırında değil), arşivi açma ya da `composer create-project` (site kullanıcısı olarak), uygulama yapılandırması, Caddy sanal host'u (doğrula + yeniden yükle), `.bektos-app` işareti.
4. Herhangi bir adım hata verirse yapılanlar ters sırayla geri alınır (kullanıcı, dizin, havuz, veritabanı, vhost). Kurulum iptal edilirse de (süre doldu ya da panel ajan bağlantısını kapattı) çalışan komut sonlandırılır, sonraki adımlara geçilmez ve aynı geri alma yapılır; geri alma komutları iptalden etkilenmeyen ayrı bir bağlamla çalışır.
5. Panel `CreateSite` ile siteyi kaydeder (tür `php` ya da `static`) ve kurulum kaydını (`catalog_installs` ayarı: alan adı, uygulama, sürüm) tutar. Panel kaydı yazılamazsa sunucudaki kurulum `Deprovision` ile geri alınır. Site silinince kurulum kaydı da silinir.

Hata kodları: geçersiz istek ve sunucunun uygun olmaması 400 (`blockers`), panelde zaten ekli alan adı 409 (`dry_run` önizlemesinde de), ajanın kurulumdan önceki retleri de aynı sözleşmeyle döner: alan adı bir sitenin alt alan adı / park / ek alan adı olarak kullanılıyorsa 409, ön denetim (PHP sürümü/eklenti, composer) 400. Kurulum sırasındaki hatalar (indirme, sha256, bir adımın başarısızlığı, iptal) 500'dür. Önizleme yalnız panel kayıtlarına bakar; alt alan adı/park çakışmasını ancak gerçek kurulumda ajan görür.

Kuruluma özel:
- **Nextcloud:** `config/autoconfig.php` ile yönetici hesabı (üretilmiş parola) ve veritabanı hazırlanır, ilk ziyarette Nextcloud kurulumu kendisi bitirir. Veri klasörü public dizinin dışındadır. Her 5 dakikada `cron.php` çalıştıran bir `cron.d` kaydı eklenir.
- **Matomo:** kurulum sihirbazını **siz tarayıcıda** tamamlarsınız; veritabanı bilgileri sonuç penceresinde bir kez gösterilir. Sihirbaz bitene kadar adrese ilk giren yönetici oluşturabilir: hemen tamamlayın. Caddy yalnızca giriş noktası PHP dosyalarını çalıştırır (`/index.php`, `/matomo.php`, `/piwik.php`, `/js/index.php`, `/plugins/HeatmapSessionRecording/configs.php`; Matomo'nun resmi nginx örneğindeki liste); `plugins/`, `misc/` gibi klasörlerdeki diğer `.php` dosyaları doğrudan çağrılınca 404 döner (Apache'deki `.htaccess` kurallarının karşılığı).
- **Yapılandırma klasörü (Nextcloud, Matomo):** `config/` Caddy'de sunulmaz; ayrıca dosya izniyle de kapatılır: web sunucusu kullanıcısının ACL girdisi silinir **ve** `chmod -R o-rwx` ile "diğer" izinleri kaldırılır (yalnız ACL girdisini silmek reddetmez; web kullanıcısı "diğer" sınıfına düşer ve arşivden gelen 0644 dosyaları okuyabilirdi). Klasöre girilemediği için uygulamanın sonradan yazdığı dosyalar (Matomo sihirbazının `config.ini.php`'si gibi) da web sunucusuna kapalı kalır; PHP havuzu site kullanıcısıyla çalıştığından uygulama okumaya devam eder.
- **Laravel:** `.env` (veritabanı hazır, `APP_ENV=production`, `APP_DEBUG=false`), `artisan key:generate` ve `migrate`. Belge kökü `public/public`; `.env`, `vendor` ve kaynak kod Caddy tarafından sunulmaz.
- **Statik şablonlar:** başlık ve alan adı HTML kaçışlı yerleştirilir; kurulumdan sonra `public/index.html` kendi içeriğinizle değiştirilir.

Yönetici parolası ve veritabanı bilgileri yalnızca kurulum yanıtında bir kez döner; panelde saklanmaz, denetim kaydına ve günlüğe yazılmaz (testle denetlendi).

## İzinler
`/catalog` yolları `sites` kaynağına bağlıdır. Listeyi izleyici ve okuma token'ı görür. **Kurma:** yönetici oturumu ya da `sites:write` izinli kısıtsız token; izleyici, müşteri, salt okunur ve tek siteye kısıtlı token 403 alır. Ekranda kurma düğmesi yalnız yöneticiye görünür. Her kurulum denetim kaydına `catalog.install` (başarısızsa `catalog.install.failed`) olarak yazılır, parola olmadan.
MCP `install_catalog_app` önce **önizleme** yapar (`dry_run`; plan ve uygunluk döner, hiçbir şey kurulmaz); gerçek kurulum için `confirm=true` gerekir, kullanıcıdan açık onay almadan çağırmayın.

## Sınırlar
- [Katalog betiği](../test/e2e-catalog.sh) konteynerde ve VPS üzerinde listeleme, doğrulama, önizleme ve `static-landing` şablonunu kurup silme işlemlerini kapsadı. Nextcloud, Matomo ve Laravel kurulumları gerçek sunucuda doğrulanmadı. Birim testleri işlem sırasını, geri almayı, SHA-256 uyuşmazlığında işlemin durmasını, parolaların komut satırında görünmemesini ve API izinlerini kapsıyor. Caddy vhost'unun (`php_fastcgi`, `open_basedir`, Matomo'nun `path_regexp` ile doğrudan PHP engeli), Nextcloud `autoconfig.php`, composer çalıştırma, ACL ve `config/` için `chmod o-rwx` adımlarının gerçek sunucuda çalışıp çalışmadığı bilinmiyor (`caddy validate`, `getfacl` ve `sudo -u caddy cat .../config/config.ini.php` ile doğrulanmadı).
- **Özetler:** arşiv özetleri katalog yazılırken alındı; Matomo özeti yayıncının yayımladığı bir sağlama değil, indirilen akıştan hesaplandı (ilk kullanımda güven). Yayın sayfalarından kendiniz karşılaştırmadan canlıya almayın. Sürümlerin hâlâ indirilebilir olduğu garanti değil; kalkmışsa kurulum indirme adımında hata verir ve hiçbir şey değişmez.
- **Laravel sha256 ile sabitlenmez:** yalnız iskelet sürümü sabit; bağımlılıklar `composer.lock` olmadan kurulum gününde çözülür (composer resmi paket deposundan iner). Bu yüzden iki kurulum aynı bağımlılıkları vermeyebilir.
- **`php` site türünün sınırları:** panelin site özellikleri WordPress ve statik türlere göre yazıldı. `php` türü kurulum, silme, alan adı, SSL, SFTP ve çalışma süresi izlemeyi alır; **panel yedeği (otomatik/elle), askıya alma, kaynak sınırları, zamanlı görev ekranı, dosya yöneticisi ve WordPress araçları bu sitelerde çalışmaz**. Bu işlemler site sayfasında ve Siteler listesindeki site menüsünde `php` siteler için gösterilmez (Yedekler sekmesi ve "Son yedek" kartı dahil); site sayfası bunun yerine bir not gösterir. "Site özeti" ekranındaki toplu yedek / askıya alma bu türü atlamaz: o satır API'nin reddiyle hata olarak görünür. Veriyi kendiniz yedekleyin. Statik şablon siteleri statik sitenin tüm özelliklerini alır.
- Alan adının Caddy dosyası (`/etc/caddy/sites/<alan>.caddy`) zaten varsa (ör. Docker uygulama mağazasının o alan adı için yazdığı vhost; Docker uygulamaları panel site listesinde ve hosts dizininde yoktur) kurulum **409 ile reddedilir**: eskiden vhost ezilir, kurulum sonradan başarısız olursa geri alma Docker uygulamasının vhost'unu da silerdi.
- Kurulum uzun sürebilir: ajan bağlantısı 45 dk, HTTP yanıtı 50 dk bekler. Ajan kurulumu 42 dakikada keser (3 dk geri alma payı) ve yapılanları geri alır; panel ajan bağlantısını kapatırsa (örn. `paneld` yeniden başlatıldı) ajan bunu fark eder, kurulumu durdurur ve geri alır. Böylece panelde kaydı olmayan sahipsiz site/veritabanı/kullanıcı kalmaz. Dar bir pencere kalır: kurulum son adımı bitirip yanıtı yazarken bağlantı koparsa sunucudaki kurulum durur ama panel kaydı yazılmaz; bu durumda aynı alan adıyla yeni kurulum ilk adımda (`useradd`: kullanıcı zaten var) düşer ve sunucuda elle temizlik gerekir. İptal yolu sahte host ve bellek içi bağlantıyla birim testinde denendi, gerçek sunucuda denenmedi.
- Aynı anda tek kurulum çalışır: panel kurulum boyunca site oluşturma kilidini tutar, bu sürede panelden yeni site eklemek de bekler. Ajan tarafında arşiv açma, `composer create-project` ve `artisan` adımları ajanın genel kilidi **olmadan** çalışır (yalnız bu sitenin dizinine dokunurlar); kullanıcı/havuz/veritabanı oluşturma ve ACL/Caddy/cron adımları kısa süre kilitler. Bu yüzden kurulum sürerken yedek, silme gibi diğer ajan işlemleri uzun adımlar boyunca beklemez.
- Kurulum sırasında arayüzde ilerleme çubuğu yok; sonuç tek yanıtla döner. Tarayıcı kapanırsa panel isteği sürdürür, ajandan yanıt gelince siteyi kaydeder; ama parola kaybolur (panel saklamaz): bu durumda siteyi silip yeniden kurun.
- Yükseltme yok: kurulu uygulamanın sonraki sürüme güncellenmesi panelden yapılmaz (Nextcloud ve Matomo kendi güncelleyicisini kullanır, ama dosya izinleri/ACL bu akış için denenmedi).
- Uygulama kaldırma ayrı bir işlem değil: siteyi silmek dosyaları ve veritabanını siler (`sites` silme akışı).
- Kaynak sunucular (Nextcloud, Matomo, packagist) erişilemezse kurulum hata verir; ayna yoktur.
