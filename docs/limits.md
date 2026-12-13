# Kaynak limitleri, trafik ve servisler

- **Siteler → Kaynak limitleri** (`GET/PUT /api/v1/sites/{id}/limits`, yalnızca yönetici)
  - WordPress: PHP-FPM `pm.max_children` (1–64) ve MariaDB `MAX_USER_CONNECTIONS` (1–200). PHP-FPM yapılandırması `php-fpm -t` ile doğrulanır, başarısızsa eski dosya geri konur.
  - Node/Next/uygulamalar: systemd cgroup `MemoryMax` (128–65536 MB), `CPUQuota` (10–800 %), `IOWeight` (1–10000).
- **Trafik** (`GET /api/v1/traffic`): Caddy JSON erişim günlüğünden site başına istek, bayt ve 5xx sayısı. Günlük kapalıysa panel bunu söyler. Site başına istatistikler (durum kodu dağılımı, yollar, 90 günlük seri) için bkz. `trafik.md`.
- **Servisler** (`GET /api/v1/services`): caddy, mariadb, php-fpm vb. çalışıyor mu. Anasayfa sağlık puanına dahildir.
- Token izinlerinde bu iki okuma "server" kaynağındadır.
- Ek veritabanı kullanıcıları (bkz. `database.md`) aynı `MAX_USER_CONNECTIONS` değerini alır; sınır değişince hepsi güncellenir. Veritabanı disk boyutu için kota yoktur.

## PHP yöneticisi (Web → PHP yöneticisi)

- Tüm WordPress sitelerinin PHP sürümü, `memory_limit`, `upload_max_filesize`, `post_max_size`, `max_execution_time` ve `max_input_vars` değerleri tek tabloda. Veri `GET /api/v1/sites/{id}/php` çağrılarından (en fazla 4 eşzamanlı) gelir; ayar yoksa varsayılan değer soluk gösterilir. Yeni bir API yoktur.
- Üstteki kart, kurulu PHP sürümlerini ve her sürümü kullanan site sayısını gösterir. Kurulu en yeni sürümden iki minör geride olan siteler "eski sürüm" rozetiyle işaretlenir.
- Satır eylemleri: **Düzenle** (`PUT /sites/{id}/php`; agent yapılandırmayı dener, site yanıt vermezse geri alır, sonuç adımları gösterilir) ve **Gelişmiş** (site PHP çekmecesi). Toplu: seçili sitelerin sürümünü değiştirme ve yalnızca doldurulan sınırları uygulama; siteler sırayla işlenir, hata veren atlanır, sonunda özet çıkar.
- Roller: yönetici tam, müşteri kendi WordPress sitelerinde okuma + düzenleme, izleyici yalnız okuma. Askıdaki sitede düzenleme kapalıdır.
- Next.js/Node/statik siteler tabloda yer almaz (sayfa altında sayısı yazılır).
- Kapsam dışı (ertelendi): panelden yeni PHP sürümü kurma ve ham php.ini ayarları (`disable_functions`, `open_basedir`, OPcache). Yeni sürüm için sunucuya ilgili php-fpm paketini kurun.

## Dosyalar ve disk kullanımı ekranı

- Menü: Web > Dosyalar ve disk kullanımı. Veri `GET /system/usage` (5 dk önbellek, "Yenile" `?fresh=1`) ve isteğe bağlı `GET /system/metrics` (sunucu diski payı; okunamazsa yalnız boyut gösterilir) ile gelir; yeni API yoktur.
- Üst kartlar toplam site/yedek diskini ve en büyük 3 siteyi, tablo site başına disk, yedek, toplam ve sunucu diskindeki payı gösterir.
- Eylemler: **Dosyalar** (dosya yöneticisi çekmecesi; yalnız WordPress ve statik siteler), **Yedekleri yönet** (eski yedekleri silerek yer açmak için), **Klasör kırılımı** (kök dizin listesi ve en büyük 10 dosya).
- Roller: yönetici tam; izleyici salt okunur (çekmecede düzenle/sil/yükle düğmeleri gizlidir, yazma API'de reddedilir); müşteri yalnız kendi sitelerini görür.
- Disk kotası uygulanmaz; ekran yalnız bilgi verir. Klasör boyutları (alt dizin toplamı), alt dizine inme, zip/chmod/çöp kutusu kapsam dışıdır.
