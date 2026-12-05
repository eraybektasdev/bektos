# PHP sürümü ve sınırları (WordPress siteleri)

Siteler → ⋯ → **PHP ayarları**. Site başına:

- **Sınırlar:** bellek (`memory_limit`), en büyük yükleme (`upload_max_filesize`), en büyük POST (`post_max_size`), çalışma süresi (`max_execution_time`), `max_input_vars`. Boş alan PHP varsayılanıdır (128M / 2M / 8M / 30 sn / 1000). Değerler sıkı doğrulanır (ör. `256M`); POST sınırı yükleme sınırından küçük olamaz.
- **Sürüm:** sunucuda kurulu PHP-FPM sürümleri arasından seçilir.

Değerler sitenin FPM havuz dosyasındaki `php_admin_value[...]` satırlarıdır; sitenin `ini_set` ile aşamayacağı sınırlar. Havuzun diğer satırları (kullanıcı, `open_basedir`, `disable_functions`) olduğu gibi kalır.

## Güvenli değişiklik
Her değişiklikte: değerler doğrulanır → yeni havuz yazılır → `php-fpm<sürüm> -t` ile yapılandırma denenir → FPM yeniden yüklenir → siteye gerçek bir istek atılır. Test ya da istek başarısızsa (site değişiklikten önce yanıt veriyordu, sonra vermiyorsa) eski havuz geri konur. Sürüm geçişinde eski havuz önce kaldırılır, sonra yenisi başlatılır; iki FPM aynı soketi hiç birlikte sahiplenmez. Gerekli eklentileri (`mysqli curl mbstring xml gd`) olmayan sürüme geçiş, eksikleri söyleyen bir hatayla reddedilir.

## Başka PHP sürümü kurmak
Ubuntu/Debian'ın kendi deposu genellikle tek sürüm sunar. Panel **kendisi üçüncü taraf depo eklemez**. Birden çok sürüm istiyorsanız (ör. Ondřej Surý'nin PHP deposu) bunu kendiniz eklemeye karar verip şunu kurun, sonra panelde görünür:

```bash
apt install php8.2-fpm php8.2-mysql php8.2-curl php8.2-gd php8.2-mbstring php8.2-xml php8.2-zip php8.2-intl
```

## Sınırlar (dürüstçe)
- Sürüm geçişi gerçek bir ikinci PHP ile bu geliştirme ortamında denenemedi (kutuda tek sürüm var); mantık (taşıma, sıra, geri alma, eksik eklenti) birim testlerle sınandı. Sınırlar ve geçersiz girdi reddi gerçek sunucuda uçtan uca sınandı.
- Panelin kullandığı wp-cli (güncelleme, cron, tarama) sistemin varsayılan `php`'siyle çalışır; sitenin FPM sürümünden farklı olabilir.
- Yeni oluşturulan siteler ve klonlar sistemin varsayılan PHP sürümüyle başlar.
- Sunucu geneli (php.ini) ayarı yok; yalnızca site başına sınırlar.
