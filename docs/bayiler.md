# Bayiler (reseller)

**Bayi** rolü, kendi müşterilerini (rol `client`) ve onların sitelerini yöneten hesaptır. Yönetici her bayiye kota (site, müşteri, disk, trafik) ve isteğe bağlı panel adı/logosu (beyaz etiket) verir. Bayi yalnızca kendi verisini görür; başka bayinin ya da yöneticinin verisine, kullanıcı/token/ayar yönetimine giremez.

> Bayi rolü [e2e-reseller2](../test/e2e-reseller2.sh) ile konteynerde ve gerçek VPS üzerinde denendi. Marka ve logo ayarları tarayıcıda elle doğrulanmadı. [Doğrulama kapsamı](STATUS.md)

## Veri modeli
- `resellers` (kullanıcı kimliği, kotalar, `panel_name`, `logo_url`), `reseller_sites` (site kimliği → bayi), `users.owner_id` (müşteri → bayi). Eski veritabanı açılışta `ALTER TABLE` ile yükseltilir.
- **Müşterisi ya da sitesi olan bayi silinemez** (409). Önce müşteriler ve siteler silinmelidir (sitelerin başka hesaba devri yok).
- **Süren site kurulumu olan bayi de silinemez** (409, hem `DELETE /resellers/{rid}` hem `DELETE /users/{id}`): kurulum dakikalar sürebilir; bitince site bayiye bağlanır, sonra silme yeniden denenir.
- Site kaydı ve bayi sahipliği **tek veritabanı işleminde** yazılır. Sahiplik yazılamazsa (ör. bayi kaydı kurulum sırasında yok olduysa) kurulum sunucudan geri alınır (`Deprovision`), site kaydı kalmaz, istek 500 döner ve `site.create.failed` denetim kaydına "kurulum geri alındı" (ya da geri alma başarısızsa nedeni) yazılır. Geri alma da başarısız olursa sunucuda yarım kurulum kalabilir; denetim kaydındaki ayrıntıya bakın.

## Bayinin yapabildikleri
| Yapabilir | Yapamaz |
|---|---|
| Kendi müşterilerini açar, e-posta/parolasını değiştirir, siler | Müşteriyi askıya alamaz, "müşteri olarak gir" yok, paket atayamaz |
| WordPress ve statik site açar (kota izin verdikçe) | Node ve Next.js sitesi, katalog uygulaması, içe aktarma, klonlama, canlıya aktarma |
| Kendi sitelerini yönetir (yedek, dosya, veritabanı, PHP, zamanlı görev…) | Siteyi askıya alma/geri açma (yönetici kararı) |
| Müşterilerine **kendi sitelerinden** site atar | Başkasının sitesini atayamaz; kendi sitesi olmayan kimliği atayamaz |
| Panel adı ve logosunu ayarlar | Kota, rol, kullanıcı, token, ayarlar, güvenlik duvarı, sistem güncellemeleri |
| Çalışma süresi, trafik, SSL listelerini görür (yalnız kendi siteleri) | Başka bayinin müşterisine/sitesine erişemez (404/403) |

Müşteri hesabına yetki yükseltme yolu yoktur: bayi müşteri açarken `role` gibi bilinmeyen alanlar 400 döner; hesabın rolü hep `client`'tır. Kullanıcı yönetimi uçları bayiye 403 verir.

## Kotalar
Alanlar: `max_sites`, `max_clients`, `disk_mb`, `traffic_gb` (0 = sınırsız). Hesap açılırken dördü de zorunludur.
- **Yalnızca yeni açılışı engeller**: `max_sites`, disk ya da bu ayın trafiği dolunca yeni **site** açılamaz; `max_clients` dolunca yeni **müşteri** açılamaz. Disk ve trafik kotası müşteri açmayı engellemez. Var olan siteler kesilmez, kota dosya sistemi kotası değildir.
- Site kotası denetimi site oluşturma kilidinin içindedir; eşzamanlı istekler son hakkı birlikte aşamaz (`TestResellerQuotaConcurrent`: 8 eşzamanlı istek, kota 2 → tam 2 site). Müşteri kotası tek veritabanı işleminde denetlenir.
- **Disk** = bayinin sitelerinin dizinleri + yerel yedekleri. Veritabanı ve e-posta dahil değil. Ölçüm izleme ekranıyla ortak önbellekten gelir (en çok 5 dakika eski); ölçüm yoksa disk kotası o an denetlenmez (arayüz "ölçülemedi" der).
- **Trafik** = takvim ayının (UTC) toplamı; Caddy erişim günlüğünden toplanır ve günlük yalnız "WordPress giriş koruması" açıkken tutulur (bkz. `docs/trafik.md`). Günlük kapalıysa trafik 0 görünür ve trafik kotası fiilen işlemez.
- Kotayı kullanımın altına çekmek var olan hiçbir şeyi silmez.

## Beyaz etiket
- `panel_name`: en çok 40 karakter, harf/rakamla başlar; yalnız harf, rakam, boşluk ve `. _ & ' + ( ) ! -`. Metin düğümü olarak çizilir (HTML yorumlanmaz).
- `logo_url`: yalnız `https`, kullanıcı bilgisi yok, IP/`localhost`/noktasız ana makine yok, tırnak, `<>`, ters eğik çizgi, boşluk ve kontrol karakteri yok, en çok 300 karakter. Arayüz `<img referrerPolicy="no-referrer">` ile yükler; açılmazsa baş harf rozeti gösterilir.
- Marka bayinin ve **müşterilerinin** paneline `/me` ile gelir (üst köşe adı/logosu, üst çubuk, sekme başlığı). Panel adı kullanıcı verisidir: İngilizce arayüzde çeviri katmanından geçmez (`data-no-i18n`), her yerde yazıldığı gibi görünür.

## API
Yönetici (oturum ya da **tam yetkili** token; salt okunur, özel ve siteye kısıtlı token'lar 403 alır, çünkü bayi verisi e-posta ve müşteri listesi içerir):

| Uç | İşlem |
|---|---|
| `GET /api/v1/resellers` | Liste (kota, marka, müşteri/site sayısı, kullanım) |
| `GET /api/v1/resellers/{rid}` | Ayrıntı: müşteriler (atanmış site kimlikleriyle) ve siteler |
| `PATCH /api/v1/resellers/{rid}` | Kota ve/veya marka (yalnızca verilen alanlar) |
| `POST /api/v1/resellers` | Hesap aç: `username`, `password`, `email`, dört kota — **yalnız tarayıcı oturumu**, yalnız yönetici |
| `DELETE /api/v1/resellers/{rid}` | Sil (müşterisi/sitesi varsa 409) — **yalnız oturum**, yalnız yönetici |

Bayi (yalnız tarayıcı oturumu; token bu uçlara giremez):

| Uç | İşlem |
|---|---|
| `GET /api/v1/reseller` | Kendi kotası, kullanımı ve markası |
| `PATCH /api/v1/reseller` | `panel_name`, `logo_url` |
| `GET/POST /api/v1/reseller/customers` | Müşteri listesi / yeni müşteri (`username`, `password`, `email`) |
| `PATCH /api/v1/reseller/customers/{uid}` | E-posta ve/veya parola (parola değişince oturumları kapanır) |
| `PUT /api/v1/reseller/customers/{uid}/sites` | Müşterinin sitelerini ata (`sites`: kimlik listesi; yalnız bayinin kendi siteleri, müşterinin paketi varsa paketin site sayısı da denetlenir) |
| `DELETE /api/v1/reseller/customers/{uid}` | Müşteriyi sil |

Bayinin site uçları mevcut `/api/v1/sites…` adresleridir ve yalnız kendi siteleriyle çalışır (liste süzülür; başkasının sitesi 403). Kaynak izinleri `roleAllows` içinde varsayılan-red ilkesiyle tek yerde denetlenir (`resellerAllows`); işleyiciler ayrıca rolü ve sahipliği yeniden denetler (token yolu `roleAllows`'u atladığı için).

Denetim kaydı: `reseller.create|update|delete`, `reseller.brand`, `reseller.customer.create|update|delete|sites`, başarısızlar `….failed`. `reseller.update` yalnız gerçekten değişen alanları yazar (hiçbiri değişmediyse kayıt yok).

Reddedilen bayi isteği `reseller.denied`: yalnız değiştiren yöntemler (POST/PUT/PATCH/DELETE) yazılır, **GET/HEAD retleri yazılmaz**. Aynı ret (yöntem + yol) 10 dakikada bir kez yazılır; her bayi için 10 dakikalık pencerede en çok 20 farklı ret ayrı ayrı yazılır, sonrası için bir kez "çok sayıda ret … sonrakiler yazılmıyor" özeti düşer ve pencere bitince yeniden yazılmaya başlar. Yani bir sel sırasında 20'den sonraki tekil denemeler kayıtta görünmez, ama selin kendisi görünür. Bu kısıt token ret kaydından ayrıdır (bayi seli `token.auth.failed` kayıtlarını susturamaz); bellek bayi başına en çok 20 kısa (120 karaktere kırpılmış) anahtardır.

## MCP
Yalnız yönetici ya da tam yetkili token: `list_resellers`, `get_reseller`, `set_reseller_limits` (`confirm=true` verilmedikçe yalnız ÖNİZLEME). Salt okunur (read), özel (custom) ve siteye kısıtlı token'lar bu araçlara giremez. Bayi hesabı **açma/silme/parola MCP'de yoktur**.

## Arayüz
Yönetici: **Hesap → Bayiler** (tablo, yeni bayi, kota ve marka, ayrıntı, silme). Bayi: aynı yerde **Müşterilerim** (kota/kullanım, müşteri tablosu, site atama, e-posta/parola, silme, panel görünümü). Yeni site sihirbazı bayiye yalnız WordPress ve statik türünü gösterir. Menü simgesi `Briefcase`.

## Sınırlar
- Otomatik kontroller şu dosyaları ve komutları kapsıyor.
  - `internal/api/resellers_test.go` (yetki yükseltme, bayiler arası yalıtım, kota, tür kısıtı, marka, token)
  - `internal/api/resellers_race_test.go` (eşzamanlı kota, kurulum sürerken silme, sahiplik yazılamazsa geri alma, ret kaydı seli, PATCH denetim kaydı)
  - `internal/api/resellers_ui_guard_test.go` (ekran çevirisi, panel adının çevrilmemesi)
  - `internal/store/resellers_test.go`, `internal/mcp/resellers_test.go`, `npm run build`, `npm test`, çeviri denetimi
- Yarış testleri sahte sağlayıcıyla yapıldı; gerçek WordPress kurulumu süresince silme denenmedi.
- Kotalar yalnız yeni açılışı engeller; disk ölçümü gecikmeli ve DB/e-posta hariçtir; trafik erişim günlüğüne bağlıdır; dosya sistemi kotası, CPU/RAM sınırı ve fatura yoktur.
- Paket (kaynak limiti) ataması yalnız yöneticidedir; bayi müşterisine paket veremez, müşteriyi askıya alamaz, "müşteri olarak gir" yapamaz.
- Bayinin siteleri yönetici panelinde diğer sitelerle birlikte görünür; yönetici bir siteyi sonradan bir bayiye devretme arayüzü yoktur (site, bayi tarafından açılırken ona bağlanır).
- Logo adresine **son kullanıcının tarayıcısı** bağlanır (adresin sahibi ziyaretçinin IP'sini görür); yalnız resim olarak yüklenir.
- Bayi hesabının rolü sonradan değiştirilemez; müşteri ile bayi arasında geçiş yoktur.
- Eski (legacy) arayüz parçaları bayiye "müşteri" gibi gösterilir; bayiye özgü olmayan ekranlar müşterinin gördüğü kadarını açar.
- Müşterinin e-posta/parola/rol alanlarını yönetici de Kullanıcılar sayfasından değiştirebilir; bayiye ait müşteriye site atamak o sayfadan yapılırsa yine yalnız bayinin siteleri kabul edilir.
