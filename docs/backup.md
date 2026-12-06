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

## WordPress güncelleme güvenlik ağı
Panel → site → *Güncelle* (ya da `POST /api/v1/sites/{id}/update`, MCP `update_wordpress`): çekirdek, eklenti ve temaları günceller.
1. Önce tam yedek alınır; alınamazsa hiçbir şey değişmez.
2. wp-cli ile güncellenir (bir adım başarısızsa dururlar).
3. WordPress eklentileri ve temalarıyla birlikte yüklenmeyi dener; ölümcül hata varsa site otomatik olarak güncelleme öncesi yedeğe geri yüklenir.
Sınır: kontrol wp-cli yüklemesidir, ön yüzde (tema şablonu, JavaScript) görsel bozulmayı yakalamaz. Güncellemeden sonra siteye bakın; sorun varsa *Yedekler*'den geri dönebilirsiniz.

## Uzak yedek (sunucu dışına kopya)

Yedekler aynı diskte kalırsa disk/sunucu giderken onlar da gider. Panelin **Uzak yedek** kartından
S3 uyumlu bir depo (Amazon S3, Cloudflare R2, Backblaze B2, Hetzner Object Storage, MinIO…) tanımlayınca:

- her yedek (elle ya da günlük otomatik) alındıktan sonra uzağa da kopyalanır; uzak yükleme başarısız olsa bile yerel yedek geçerlidir ve hata denetim günlüğüne yazılır,
- **Yedekler** listesi yerel ve uzak kopyaları birleştirir (`sunucuda` / `uzakta` etiketi); uzak depo ulaşılamazsa yerel liste yine görünür,
- yalnızca uzakta kalan bir yedek **Uzaktan geri yükle** ile (ya da klonlama kaynağı olarak) otomatik indirilir, şifresi çözülür ve geri yüklenir,
- uzakta son `keep` (varsayılan 14) yedek tutulur; yedeği silmek hem yerel hem uzak kopyayı siler.

Ayarlar kaydedilmeden önce depoya deneme dosyası yazılıp okunur; çalışmayan ayar kaydedilmez.

**Şifreleme.** Parola girerseniz dosya yüklenmeden önce AES-256-GCM ile şifrelenir (anahtar scrypt ile
parolanızdan türetilir; 64 KiB parçalar, kesilme/yer değiştirme/değiştirme algılanır). Uzak depo sağlayıcısı
site dosyalarınızı ve veritabanı parolalarınızı göremez. **Parolayı kaybederseniz uzak yedekler açılamaz;
kurtarma yolu yoktur.** Parola ve gizli anahtar yalnızca root'a açık `/etc/bektos/remote.json` dosyasında
durur; panel onları ayarlayabilir ama geri okuyamaz (API yalnızca "şifreli mi" bilgisini verir).

**Güvenlik kuralları.** Ayarı değiştirmek/kapatmak yalnızca tarayıcı oturumuyla yapılır, API token'ı (AI ajan)
ile yapılamaz: ele geçirilmiş bir token yedeklerin akacağı yeri değiştiremesin. Adres `https://` olmalı
(yalnızca döngü adresinde `http://` kabul edilir, link-local adresler engelli). Ajanlar durumu okuyabilir
(`get_remote_backup_status`), listeyi görebilir ve geri yükleme isteyebilir.

**Sınırlar (dürüstçe).**
- WordPress yedeği ek veritabanlarını da içerir (`extra-<ad>.sql`); geri yüklemede silinmiş ek veritabanı yeniden oluşturulmaz, atlanır.
- Yalnızca S3 uyumlu depo; SFTP/Google Drive yok.
- Tek PUT ile yükleme (en çok ~5 GB arşiv); şifreleme için geçici olarak arşiv boyutunda ek disk gerekir.
- Panel ele geçirilirse saldırgan oturumla ayarı başka depoya yönlendirebilir; bu yüzden yönetici hesabında 2FA açın.
- Güvenlik yedekleri (geri yükleme/güncelleme öncesi otomatik alınanlar) da diğerleri gibi uzağa gider.
- Tüm sunucunun sıfırdan kurtarılması (yeni sunucuda uzak yedekten site listesini geri getirme) henüz yok: önce siteyi panelde yeniden oluşturup sonra uzak yedeği geri yüklersiniz.
- Entegrasyon testi, kendi yazdığımız küçük bir S3 taklidiyle (`test/fakes3`) yapıldı; gerçek AWS S3/MinIO/R2 ile henüz denenmedi. İmzalama kodu AWS'nin yayımladığı test vektöründen geçer.
