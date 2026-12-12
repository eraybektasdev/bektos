# Arayüz deneyimi

Panel arayüzü (`web/`, Next.js statik dışa aktarım, `paneld` içine gömülü) şu ortak davranışlara sahiptir. Yeni ekran eklerken bunları kullanın; yeni backend gerektirmez.

## Adres tabanlı yönlendirme
Sayfa durumu adresin `#/...` parçasındadır (statik dışa aktarım olduğundan sunucu yolu yerine hash; sunucuda ek yönlendirme gerekmez). Kural ve ayrıştırıcı: `web/app/route.mjs` (`parseHash`, `buildHash`).

| Adres | Anlamı |
|---|---|
| `#/home`, `#/sites`, `#/dns` … | Yerleşik sayfa |
| `#/audit`, `#/api_tokens` … | Ekran kayıt defterindeki (`web/app/screens/index.js`) ekran kimliği |
| `#/site/12` | Site yönetimi (site kimliği 12), `#/site/12/domains` o sitenin Alan adları sekmesi |
| `#/settings/security`, `/sessions`, `/notifications`, `/api` | Ayarlar sekmeleri |

- Her sayfa değişikliği geçmişe kayıt ekler: geri/ileri düğmesi, sayfayı yenileme ve bağlantıyı paylaşma çalışır.
- Bilinmeyen ya da rolün göremediği sayfa güvenli varsayılana düşer (müşteri: Siteler, diğerleri: Anasayfa); geçmişe kayıt eklenmez (adres değiştirilir).
- Adres doğrudan açılınca site listesi yüklenene kadar "Okunuyor…" gösterilir; olmayan siteye "Site bulunamadı" çıkar.
- Sekme başlığı sayfayı gösterir (`Siteler · bektOS`, site sayfasında alan adı).
- Yeni ekran: `screens/index.js`'e kayıt eklemek yeterlidir, adres (`#/<anahtar>`) otomatik çalışır. Ekran içi sekme için `sub` değerini kullanın (site ve Ayarlar örnekleri `page.js`/`sitepage.js`).

## Oturum düşmesi (401)
Tüm API çağrıları `web/app/apiclient.js` üzerinden geçer (`api` ve JSON olmayanlar için `apiFetch`). Giriş yapılmışken `/login` ve `/setup` dışındaki bir istek 401 dönerse (oturum süresi doldu, başka yerden kapatıldı, parola değişti) panel giriş ekranına döner ve "Oturumunuz sona erdi…" uyarısı gösterir. Açık onay pencereleri iptal edilir. Adres çubuğundaki sayfa korunur; yeniden girişten sonra kullanıcı kaldığı yere döner. Sekmeye geri dönüldüğünde `/me` ile oturum sessizce doğrulanır. Hatalı parola (`/login` 401) oturum düşmesi sayılmaz.

## Onay ve giriş pencereleri
`confirm()`/`prompt()` kullanılmaz (`npm test` ve Go testi yasaklar). `web/app/dialogs.js`:

```js
if (!(await confirmDialog("Silinsin mi?", { danger: true, okLabel: "Sil" }))) return;
const ad = await promptDialog("Yeni klasör adı:", { title: "Yeni klasör" });                 // iptalde null
const onay = await promptDialog("Onay için adı yazın", { expect: site.domain });            // eşleşmeden düğme açılmaz
const secim = await choiceDialog("Veriler ne olsun?", [{ value: "keep", label: "Sakla", primary: true }, { value: "purge", label: "Sil", danger: true }]);
```

- Seçenekler: `title`, `okLabel`, `cancelLabel`, `danger` (kırmızı düğme, odak "Vazgeç"te), `label`, `placeholder`, `type` (parola kırpılmaz), `minLength`, `defaultValue`, `expect`.
- Escape ve dış tıklama iptaldir; Enter onaylar. Pencere drawer'ların üstünde açılır, ekran okuyucuya `dialog`/`alertdialog` olarak bildirilir. Aynı anda tek pencere gösterilir, gerisi sıraya girer.
- Yıkıcı işlemde yine sunucu tarafı doğrulama (ör. `confirm_domain`) geçerlidir; pencere yalnızca kullanıcı onayıdır.
- Metinler DOM'da göründüğü için TR/EN çevirisi `en.json` ile aynı şekilde çalışır.

## Tablolar (DataTable)
Tüm listeler `DataTable` kullanır: varsayılan sayfa boyutu 15, arama, sıralama (`aria-sort`), sayfa göstergesi ("Sayfa 1 / 3"; tek sayfa varsa düğmeler gizlenir), `loading` (yüklenirken "Okunuyor…"), `empty`. Satır menüsü `fixed` konumlanır: tablonun kaydırma kutusunda kırpılmaz, altta yer yoksa yukarı açılır, ekrana sığmazsa kaydırılır (eski `min-height: 460px` yaması kaldırıldı, küçük tablolar artık kısa). Onay-kutusu matrisi gibi veri listesi olmayan tablolar `ig-table` sınıfını kullanır.

## Dar ekran / mobil
760 px altında kenar çubuğu soldan açılan çekmecedir (üst çubuktaki menü düğmesi; sayfa değişince, Escape ya da dış tıklamayla kapanır). Üst çubukta yalnızca geçerli sayfa adı ve arama kalır; sekmeler yatay kaydırılır; kartlar, listeler ve modal düğmeleri alt alta sarılır; dokunma hedefleri 40 px; giriş alanları 16 px (iOS yakınlaştırmasın). Yatay taşma yok.

## Menü simgeleri
Menüdeki her öğenin kendine ait simgesi vardır (`node web/scripts/check-nav-icons.mjs`, `npm test` içinde). Yeni ekranda kullanılmamış bir simge seçin (`components/ingot/shell/icons.tsx`).

## Ayarlar sekmeleri
Ayarlar sayfası dört sekmeye ayrılır: **Güvenlik** (2FA, parola), **Oturumlar** (açık oturumlar ve giriş geçmişi; Oturumlarım ekranıyla aynı bileşenler), **Bildirimler** (yönetici ve izleyici), **API ve entegrasyon** (yönetici: anahtarlar; herkes: API belgeleri, sistem bilgisi). Sekme adreste tutulur (`#/settings/api`).

## Doğrulama
- `cd web && npm test`: yönlendirme birim testi, menü simgesi benzersizliği, yerel pencere yasağı.
- `go test ./internal/api -run TestUXGuards`: kaynak koruma testi.
- `test/e2e-ux.sh` (konteyner): 401 sözleşmesi, gömülü arayüz imzaları, sekmelerin uç noktaları, müşteri rolü kısıtı.
- Tarayıcıda elle (yerel dry-run panel): geri/ileri, derin bağlantı, modal, oturum düşünce giriş ekranı ve dönüş, 375 px menü ve Ayarlar sekmeleri denendi.


## Genel bakış ve menü düzeni (2026-12-07)

Anasayfa `web/app/overview.js` ve `overview.css` içinde, mevcut Ingot Loopo `Card`, `KpiCard`, `Tabs`, `Pill` ve simgeleriyle oluşturulur. Üstte site/CPU/bellek/disk özeti, kaynak türü ve zaman aralığı seçilebilen grafik, sistem durum listesi, hızlı işlemler, siteler ve son işlemler bulunur. Veri yokken boş durum gösterilir; eksik ölçümlerden 100/100 sağlık skoru üretilmez.

Sol menüde ana sayfalar görünür; ek ekranlar “Diğer araçlar / Tüm araçlar” altında açılır. Derin bağlantı veya komut aramasıyla seçilen ek ekranın grubu otomatik açılır. Menü ve içerik birbirinden bağımsız kayar; ayarlar, hesap ve dil seçimi menünün altında sabittir. Dar ekranda iki sütunlu özetler ve menü çekmecesi kullanılır. Geist yazı tipi yerelden sunulur (`web/public/fonts`, OFL lisansı dahil).

Doğrulama: yerel macOS simülasyon panelinde masaüstü (1440 px) ve mobil (390 px) görünüm, menü aç/kapat, ek araçlara geçiş, yeni site sihirbazına geçiş, kaynak/zaman sekmeleri ve dil değişimi denendi. Gerçek Linux kaynak ölçümleri ve dolu site listesinin yeni dashboard üzerindeki görünümü henüz gerçek sunucu verisiyle denenmedi.

## Tüm ekranlarda ortak deneyim — 2026-12-07

`experience.css` ve `visuals.tsx` tüm ana ekranlarda ortak başlık, konu simgesi/rengi, kart, alan, tablo, rozet, işlem düğmesi ve boş durum düzenini uygular. Tasarım kuralları kökteki `DESIGN.md` dosyasındadır.

Site sihirbazı üç aşamalıdır; alan/e-posta/hesap doğrulaması ve son kontrol içerir. Site genel sayfası dosyalar/veritabanları, geliştirme ve güvenlik araçlarını gruplar. WordPress sitesinin `#/site/{id}/php` sekmesi PHP sürümü ve sınırlarını yönetir; eski API ve sürüm geçişi onayı korunur. PHP yöneticisinde site ayarları ve sunucu sürümleri ayrı sekmelerdir. Ortak pencereler odak çevrimi ve odağı geri verme içerir.

Doğrulama: 40 ana ekran + yeni site ekranı 390 px dar görünümde tarandı; sayfa taşması görülmedi. Site yönetiminin 9 sekmesi fixture verisiyle açıldı. PHP formunun yükleme/POST tutarlılığı, ayar kaydı ve sürüm onayı geçici fixture sunucusunda denendi; gerçek sunucuya hiçbir işlem gönderilmedi. Rota/simge/native-dialog kontrolleri ile 11 Go arayüz koruma testi geçti. Gerçek sunucu işlemleri bu UI çalışmasının kapsamına dahil değildir.
