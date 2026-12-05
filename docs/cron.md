# Zamanlı görevler (cron)

Siteler sayfasında bir sitenin ⋯ menüsünden **Zamanlı görevler**. WordPress, Next.js ve Node siteleri için çalışır.

- Her görev yalnızca o sitenin **kendi kullanıcısıyla** çalışır (root değil, başka sitenin kullanıcısı değil). WordPress'te `public/`, uygulamalarda site ana klasöründe çalışır.
- Çıktı (hata dahil) sitenin `cron.log` dosyasına eklenir; panelden **Çıktıyı göster** ile son 20 KB okunur. Dosya 1 MiB'ı geçince bir sonraki işlemde sıfırlanır.
- Zamanlama: 5 alanlı standart ifade (`*/15 * * * *`, `0 3 * * 1-5`) ya da `@hourly @daily @weekly @monthly`. Gün adları (`mon`) ve başka biçimler reddedilir. En fazla 20 görev, komut tek satır ve 500 karakter.
- Görev listesi `/var/lib/bektos/cron/<alan>.json` içinde (yalnızca root) tutulur; `/etc/cron.d/bektos-<kullanıcı>` dosyası bundan **yeniden üretilir**, elle düzenlemeyin. Site silinince ikisi de silinir.

## WordPress için gerçek cron
Açınca `wp-config.php`'ye `DISABLE_WP_CRON=true` yazılır ve 5 dakikada bir `wp cron event run --due-now` çalışır. WordPress'in sayfa ziyaretiyle tetiklemesi gecikmeli (az trafik) ya da yük bindirici (çok trafik) olduğundan önerilir. Sıra güvenlidir: önce cron işi eklenir, sonra WordPress'in kendi tetikleyicisi kapanır; bir adım başarısız olursa önceki hâl korunur. Klonlama `wp-config.php`'yi yeniden yazdığından klon sitede bu ayar kapalı başlar.

## Güvenlik
- Görev eklemek/silmek bir komutu çalıştırmak demektir; bu yüzden **yalnızca tarayıcı oturumuyla** yapılır, API token'ı (AI ajan) ile yapılamaz. Ajanlar görevleri ve çıktıyı okuyabilir (`list_cron_jobs`, `get_cron_log`).
- Zamanlama ve komut cron dosyasına girmeden önce doğrulanır; satır sonu ve kontrol karakterleri reddedilir (başka bir satır/kullanıcı eklenemez), `%` kaçışlanır.
- Komut, site kullanıcısının zaten yapabildiklerinin ötesinde yetki vermez; yine de panele erişimi olan biri o kullanıcı olarak kod çalıştırabilir (zaten Git'ten dağıtımla da yapabilir).

## Sınırlar
- Görevin çalışması bir önceki çalışmanın bitmesini beklemez; uzun sürebilecek işler için komutu `flock -n /tmp/kilit komut` ile sarın.
- Başarısız/çalışmayan görev için bildirim yok; yalnızca `cron.log` var.
- Sunucu saat dilimi neyse ona göre çalışır (genelde UTC).
- Sunucuda `cron` paketi gerekir (kurulum betiği ekler).
