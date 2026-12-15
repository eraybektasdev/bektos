# Zamanlı görevler (cron)

Siteler sayfasında bir sitenin ⋯ menüsünden **Zamanlı görevler**. WordPress, Next.js ve Node siteleri için çalışır.

- Her görev yalnızca o sitenin **kendi kullanıcısıyla** çalışır (root değil, başka sitenin kullanıcısı değil). WordPress'te `public/`, uygulamalarda site ana klasöründe çalışır.
- Her görev bir **systemd sandbox**'ı içinde çalışır (aşağıda "Sınırlar ve sandbox"). Komut `/etc/bektos-cron/<kimlik>-<görev>.sh` betiğinde tutulur; `cron.d` satırı yalnızca bu betiği çalıştırır.
- Çıktı (hata dahil) sitenin `cron.log` dosyasına eklenir; panelden **Çıktıyı göster** ile son 20 KB okunur. Dosya 1 MiB'ı geçince bir sonraki işlemde sıfırlanır.
- Zamanlama: 5 alanlı standart ifade (`*/15 * * * *`, `0 3 * * 1-5`) ya da `@hourly @daily @weekly @monthly`. Gün adları (`mon`) ve başka biçimler reddedilir. En fazla 20 görev, komut tek satır ve 500 karakter.
- Görev listesi `/var/lib/bektos/cron/<alan>.json` içinde (yalnızca root) tutulur; `/etc/cron.d/bektos-<kullanıcı>` dosyası bundan **yeniden üretilir**, elle düzenlemeyin. Site silinince ikisi de silinir.

## WordPress için gerçek cron
Açınca `wp-config.php`'ye `DISABLE_WP_CRON=true` yazılır ve 5 dakikada bir `wp cron event run --due-now` çalışır. WordPress'in sayfa ziyaretiyle tetiklemesi gecikmeli (az trafik) ya da yük bindirici (çok trafik) olduğundan önerilir. Sıra güvenlidir: önce cron işi eklenir, sonra WordPress'in kendi tetikleyicisi kapanır; bir adım başarısız olursa önceki hâl korunur. Klonlama `wp-config.php`'yi yeniden yazdığından klon sitede bu ayar kapalı başlar.

## Güvenlik
- Görev eklemek/silmek bir komutu çalıştırmak demektir; bu yüzden **yalnızca tarayıcı oturumuyla** yapılır, API token'ı (AI ajan) ile yapılamaz. Ajanlar görevleri ve çıktıyı okuyabilir (`list_cron_jobs`, `get_cron_log`).
- Zamanlama doğrulanır, komut ise **cron satırına hiç girmez**: tek satırlık betiğe yazılır. Bu yüzden komuttaki tırnak, `;`, `$()` ya da `%` cron satırını bozamaz (birim testlerde denir). Satır sonu ve kontrol karakterleri yine reddedilir.
- Satırı root çalıştırır ama komutu `systemd-run` ile site kullanıcısı olarak sandbox içinde başlatır. Betik dosyaları herkesçe okunabilir (eski `cron.d` dosyası da öyleydi); komuta parola yazmayın, `.env` kullanın.
- Komut, site kullanıcısının zaten yapabildiklerinin ötesinde yetki vermez; yine de panele erişimi olan biri o kullanıcı olarak kod çalıştırabilir (zaten Git'ten dağıtımla da yapabilir).

## Sınırlar ve sandbox
Her görev şu sınırlarla çalışır (Node uygulamalarının birimiyle aynı aile):
- Site klasörü dışına **yazamaz** (`ProtectSystem=strict`, yazma yalnızca site klasöründe); `/etc`, `/usr` salt okunur.
- Her çalışmanın **kendi `/tmp`'si** vardır (çalışma bitince silinir); başka sitelerin ya da sunucunun geçici dosyaları görünmez. Çalışmalar arası durum tutmak için site klasörünü kullanın.
- Başka kullanıcıların süreçleri görünmez (`ProtectProc=invisible`).
- Yeni yetki kazanamaz (`NoNewPrivileges`), çekirdek ayarlarına dokunamaz.
- **Bellek 1 GB, görev sayısı 512, CPU bir çekirdek, süre en fazla 1 saat**; aşılırsa görev sonlandırılır.
- Ağa çıkış kısıtlanmaz.
- E-posta: `bektos-sendmail` sayaç dizinine yazma açıktır, ama görev içinden posta gönderimi (PHP `mail()`, WP-CLI bildirimleri) **denenmedi**; `NoNewPrivileges` gerçek `sendmail`in kullandığı `postdrop`u engelleyebilir. Bir görevden e-posta gönderiyorsanız SMTP kullanın ya da sonucu bize bildirin.
- Aynı görevin bir önceki çalışması sürüyorsa yenisi **atlanır** (üst üste binmez); bu ve hatayla biten (çıkış kodu sıfırdan farklı) görevler sistem günlüğüne `bektos-cron` etiketiyle yazılır: `journalctl -t bektos-cron`.
- Süreye ya da bellek sınırına takılan işler için komutu parçalayın; sınırlar şimdilik ayarlanamaz.
- Başarısız/çalışmayan görev için bildirim yok; yalnızca `cron.log` var.
- Sunucu saat dilimi neyse ona göre çalışır (genelde UTC).
- Sunucuda `cron` paketi gerekir (kurulum betiği ekler).
