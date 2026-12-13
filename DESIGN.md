# bektOS arayüz sistemi

Görsel temel mevcut Ingot UI Loopo shell, kart, tablo, sekme, rozet ve simge bileşenleridir. Site yönetimi ve PHP ayarları konuya göre gruplandırılır. Arayüz yalnızca sunucunun desteklediği işlevleri ve ölçülen durumları gösterir.

## Görsel dil

Geist yazı tipi yerelden sunulur. Açık gri çalışma zemini, beyaz yüzeyler, 12–13 px kart köşeleri, ince sınırlar ve belirgin odak halkaları kullanılır. Başlık, açıklama, içerik ve işlem sırası tüm ekranlarda aynıdır. Uzun sayfa açıklamalarının ayrıntısı açılabilir.

Renkler işlev belirtir: barındırma ve ana işlemler turuncu, dosya/veritabanı/e-posta mavi, çalışma ortamı ve sunucu mor, DNS turkuaz, yedek ve başarılı durumlar yeşil, zamanlama ve dikkat sarı, güvenlik ve hatalar kırmızıdır. Durumlar yalnız renkle ifade edilmez; metin ve gerektiğinde simge/nokta eşlik eder.

`web/components/ingot/shell/visuals.tsx` ekran ve konu eşleştirmelerini, `experience.css` ortak görünümü taşır. `IconBadge`, `ActionButton`, `StatCard`, `EmptyState`, `PageHeader`, `Card`, `DataTable`, `Modal` ve `Drawer` ortak bileşenlerdir. Ana sayfa kaydı `web/app/screens/index.js` içinde tutulur.

## Akışlar

- Site oluşturma: tür → yapılandırma → kontrol ve kurulum. Alan doğrulaması ilgili alanın yanında gösterilir. Giriş bilgileri özet ekranında açık olarak tekrarlanmaz.
- Site yönetimi: durum/kaynak özeti ve dosya, geliştirme, güvenlik araç grupları; diğer işlevler sekmelerde.
- PHP: site içinde ayrı sekme; kurulu sürüm kartları, kaynak sınırları, dosya yükleme sınırları ve değişiklik durumu. Sürüm geçişi mevcut onay akışını korur.
- PHP yöneticisi: site ayarları ve sunucu sürümleri ayrı sekmelerde. Sunucuya kurulum ve kaldırma mevcut izin/onay kurallarına bağlıdır.
- Boş tablolar ve siteye bağlı ekranlar: bağlamsal açıklama; yetkili kullanıcı için site oluşturma bağlantısı.
- Pencereler ve çekmeceler: klavye odağı içeride tutulur, kapanınca çağıran öğeye döner. İç içe onay penceresi önceliklidir.

## Dar ekran

Menü çekmece olarak açılır. İçerik ve menü bağımsız kayar. Kartlar uygun yerde iki veya tek sütuna iner. Tablolar ve sekmeler kendi alanlarında kayar; sayfa yatay taşmaz. PHP ve kurulum özetleri ana akışın altına geçer.

## Doğrulama sınırı

Yerel panel simülasyon modundadır. 40 ana ekran + kurulum ekranı masaüstü/mobil düzen taramasından geçti. Dolu site/PHP ekranları ayrıca geçici ve ayrı bir fixture sunucusunda denendi. Bu testler gerçek Linux PHP kurulumu, sunucuya dağıtım veya canlı site işlemi doğrulaması değildir.
