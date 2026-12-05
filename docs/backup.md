# Yedekleme ve geri yükleme

| Site türü | Yedeğe giren |
|---|---|
| WordPress | `public/` (dosyalar, eklentiler, yüklemeler, `wp-config.php`) + MariaDB dökümü (`mysqldump --single-transaction`) |
| Next.js / Node | `.env`, `releases/` (kod ve derlenmiş sürümler), `current` |

- **Otomatik:** `paneld` her gün tüm siteleri yedekler (`-auto-backup=false` ile kapatılır). İlk çalışma açılıştan 10 dk sonradır.
- **Elle:** Panel → site → *Yedekler → Şimdi yedekle*, ya da `POST /api/v1/sites/{id}/backups`, ya da MCP `create_backup`.
- **Saklama:** site başına en yeni 7 yedek; eskiler yeni yedekten sonra silinir.
- **Konum:** `/var/backups/bektos/<alan-adı>/<YYYYMMDDHHMMSS>.tar.gz`, yalnızca root okur (içinde veritabanı parolası ve `.env` vardır).
- **Geri yükleme:** mevcut siteyi değiştirir, bu yüzden alan adını yazarak onaylatır. Önce mevcut durumun **güvenlik yedeği** alınır (alınamazsa geri yükleme hiç başlamaz), sonra arşiv açılır, veritabanı ve dosyalar değiştirilir; uygulamalar durdurulup yeniden başlatılır. Arşiv site türüyle uyuşmuyorsa hiçbir şeye dokunulmaz.

## Sınırlar (dürüst liste)
- **Yedekler aynı diskte.** Sunucu diski giderse yedekler de gider. Uzak hedef (S3/SFTP) henüz yok; önemli siteler için `/var/backups/bektos` klasörünü başka yere kopyalayın.
- **Yeni isimle geri yükleme / klonlama yok.** Yalnızca aynı siteye geri yüklenir.
- **WordPress döküm sırasında dosyalar ile veritabanı tam aynı anda alınmaz** (önce veritabanı, sonra dosyalar). Çok yoğun yazılan sitelerde küçük tutarsızlık olabilir.
- Node uygulamasının kendi dışındaki veriler (harici veritabanı vb.) yedeğe girmez.
- Büyük sitelerde yedek sırasında diskte arşiv boyutu kadar boş yer gerekir; disk doluluğu henüz denetlenmez.
