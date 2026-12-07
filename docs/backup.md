# Yedekleme ve geri yükleme

| Site türü | Yedeğe giren |
|---|---|
| WordPress | `public/` (dosyalar, eklentiler, yüklemeler, `wp-config.php`) + MariaDB dökümü (`mysqldump --single-transaction`) |
| Next.js / Node | `.env`, `releases/` (kod ve derlenmiş sürümler), `current` |

- **Otomatik (genel varsayılan):** `paneld`, **kendi zamanlaması olmayan** siteleri her gün tam yedekler (`-auto-backup=false` ile kapatılır). İlk çalışma açılıştan 10 dk sonradır. Bir site için zamanlama kaydedilince (açık ya da kapalı) o site bu genel varsayılandan çıkar ve yalnızca kendi zamanlaması geçerli olur.
- **Zamanlı (site başına):** aşağıda "Yedek zamanlama".
- **Elle:** Panel → *Yedek yöneticisi* (ya da site → *Yedekler → Şimdi yedekle*), `POST /api/v1/sites/{id}/backups` (isteğe bağlı `{"scope":"all|files|db"}`), MCP `create_backup`.
- **Saklama:** site başına en yeni **N** yedek (varsayılan 7, en çok 60; aşağıya bakın). Eskiler yeni yedekten (ve geri yüklemeden) sonra silinir. Yalnız dosya / yalnız veritabanı yedekleri de sayıya dahildir.
- **Konum:** `/var/backups/bektos/<alan-adı>/<YYYYMMDDHHMMSS>[-files|-db].tar.gz`, yalnızca root okur (içinde veritabanı parolası ve `.env` vardır). Ad eki kapsamı taşır: ek yok = tam, `-files` = yalnız dosyalar, `-db` = yalnız veritabanı.

## Kapsam: tam, yalnız dosyalar, yalnız veritabanı
| Kapsam | İçerik | Hangi siteler |
|---|---|---|
| `all` (varsayılan) | dosyalar + veritabanı (WordPress: `public/`, `db.sql`, `extra-<ad>.sql`; uygulama: `.env`, `releases/`, `current`) | hepsi |
| `files` | yalnız dosyalar (`public/` ya da uygulama kodu) | hepsi |
| `db` | yalnız `db.sql` ve ek veritabanı dökümleri | yalnız WordPress (diğerlerinde 400) |

Geri yükleme yalnız yedekte olan kısmı değiştirir: veritabanı yedeği dosyalara, dosya yedeği veritabanına dokunmaz; güvenlik yedeği de aynı kapsamda alınır (`db` geri yüklemesi için `-db`, dosya geri yüklemesi için `-files`). Klonlama (`clone`) yalnız tam yedekten yapılabilir (hem veritabanı hem `wp-config.php` gerekir).

## Yedek zamanlama (site başına)
Panel → **Yedek yöneticisi** → site → *Zamanlamayı düzenle*, ya da `GET/PUT /api/v1/sites/{id}/backups/schedule`, MCP `get_backup_schedule` / `set_backup_schedule`.

| Alan | Anlamı |
|---|---|
| `enabled` | otomatik yedek açık mı (kapalıyken de saklama sayısı geçerlidir) |
| `freq` | `hourly` (saatlik), `daily` (günlük), `weekly` (haftalık) |
| `every` | yalnız `hourly`: 1, 2, 3, 4, 6, 8 ya da 12 saatte bir; gün içinde 00:00'dan hizalanır (6 → 00, 06, 12, 18) |
| `hour`, `minute` | `daily`/`weekly` için saat (0-23); `hourly` için yalnız dakika (0-59). **Zamanlar UTC'dir** |
| `weekday` | yalnız `weekly`: 0 = Pazar … 6 = Cumartesi |
| `scope` | `all`, `files`, `db` |
| `keep` | sunucuda saklanacak yedek sayısı (1-60) |

Davranış:
- Zamanlayıcı her dakika bakar; planlı anı geçmiş ve son çalışmadan sonra çalışmamış olan zamanlamayı çalıştırır. Kaydedince (ya da kapalıyken açınca) "son çalışma" şimdiye çekilir: geçmiş planlı anlar için hemen yedek alınmaz, ilk yedek bir sonraki planlı anda alınır.
- `paneld` kapalıyken kaçırılan çalışmalar için açılışta **tek** yedek alınır (kaçırılan her an için değil).
- Askıdaki site atlanır; geri açılınca kaçırılan yedek bir kez alınır.
- Bir çalışma başarısız olursa sonuç kaydedilir (`last_status`, `last_error`), denetim günlüğüne `backup.failed` yazılır, bildirim olayı (`backup_failed`) gönderilir ve aynı planlı an için yeniden denenmez (dakikada bir deneme fırtınası olmaz). Uzak depo (S3) tanımlıysa zamanlı yedek de uzağa kopyalanır.
- Sonuç ve sonraki çalışma zamanı `GET .../schedule` yanıtında (`last_run`, `last_status`, `last_backup`, `next_run`); `configured:false` siteyi genel varsayılana tabi gösterir.
- Denetim günlüğü: `backup.schedule` (kim, hangi ayar), zamanlı yedekler `backup.create` (kullanıcı: `zamanlayıcı`).

**Saklama sayısı** ajanda (`/var/backups/bektos/<alan>/.keep`) tutulur; elle yedek, geri yükleme, WordPress güncelleme ve aktarım sonrası budamanın hepsi bu sayıyı kullanır. Sayıyı mevcut yerel yedek sayısının altına indirmek bir sonraki yedekte en eski yedekleri **siler**; bu yüzden panel/API açık onay ister (`409` ve `confirm_prune: true`). Hemen silinmez.

## Tekil dosya / klasör geri yükleme (WordPress ve statik siteler)
Panel → Yedek yöneticisi → site → *Yedekler, gezinti ve geri yükleme* → **Göz at** (web kökü altında klasör klasör gezinir) → öğenin yanında **Geri yükle**. API: `GET /api/v1/sites/{id}/backups/{ad}/files?path=<klasör>` (yalnız adlar, bir düzey, en çok 1000 öğe) ve `POST /api/v1/sites/{id}/backups/{ad}/restore-path` `{"path":"wp-content/uploads/2024","confirm_domain":"site.com"}`; MCP `list_backup_files`, `restore_backup_path`.

- Yol web köküne göredir; mutlak yol, `..`, boş/`.` bölüm, denetim karakteri ve `* ? [ ] \` reddedilir.
- Canlı dosyanın üzerine yazar; bu yüzden **alan adı yazılarak onaylanır** (`confirm_domain`). Önce dosyaların güvenlik yedeği (`-files`) alınır; alınamazsa hiçbir şeye dokunulmaz.
- Dosya: yedektekiyle değiştirilir. Klasör: **birleştirilir**; yedekteki dosyalar yazılır, şu an var olup yedekte olmayan dosyalar silinmez.
- Kopyalama sitenin **kendi kullanıcısıyla** yapılır (root ile değil): canlı klasörde sitenin koyduğu bir sembolik bağlantı, kök yetkisiyle başka yere yazmaya yol açamaz. Yedekteki sembolik bağlantılar tek başına geri yüklenmez.
- `wp-config.php` tek başına geri yüklenmez (veritabanı parolasını içerir); tam geri yüklemeyi kullanın. Askıdaki sitede reddedilir. Uygulama (Next.js/Node) sitelerinde tek dosya geri yükleme yoktur.

## Yedeği indirme
Panel → Yedek yöneticisi (ya da site Yedekler çekmecesi) → **İndir**, ya da `GET /api/v1/sites/{id}/backups/{ad}/download` (`application/gzip`, arşiv olduğu gibi akar; denetim günlüğüne `backup.download`).
- Arşiv veritabanı parolası ve `.env` içerdiği için **yalnızca tarayıcı oturumuyla** yapılır: API token'ı (tam yetkili olsa da) 403 alır; izleyici rolü de indiremez. Müşteri yalnız kendi sitesini indirir.
- Arayüz yalnızca sunucuda duran yedekler için düğme gösterir. API ile yalnız uzakta duran kopya da istenebilir: ajan onu önce yerel diske alır (şifreliyse çözer) ve oradan akıtır; bu, büyük arşivlerde uzun sürebilir.
- Akış kesilir ya da kısa kalırsa bağlantı koparılır; eksik arşiv tamammış gibi sunulmaz.
- **Geri yükleme:** mevcut siteyi değiştirir, bu yüzden alan adını yazarak onaylatır. Önce mevcut durumun **güvenlik yedeği** alınır (alınamazsa geri yükleme hiç başlamaz), sonra arşiv açılır, veritabanı ve dosyalar değiştirilir; uygulamalar durdurulup yeniden başlatılır. Arşiv site türüyle uyuşmuyorsa hiçbir şeye dokunulmaz.

## Sınırlar (dürüst liste)
- **Yedekler aynı diskte.** Sunucu diski giderse yedekler de gider. Sunucu dışına kopya için aşağıdaki "Uzak yedek"i (S3) kullanın.
- **Geri yükleme aynı siteye yapılır;** farklı bir alan adına kopya için *Klonla* (yedekten) kullanılır.
- **Zamanlama dakika çözünürlüğündedir ve UTC'dir;** yerel saat dilimi yoktur. Aynı anda çok sayıda site aynı dakikaya zamanlanırsa yedekler sırayla alınır (ilk yedekler bitene kadar sonrakiler bekler).
- **Tekil geri yükleme:** klasör geri yüklemesi birleştirir, yedekte olmayan dosyayı silmez (tam eşleme için tüm yedeği geri yükleyin); `wp-config.php` ve sembolik bağlantılar tek başına geri yüklenmez; uygulama sitelerinde yoktur; yedeğin dosya ağacı gezilirken ad dışında bilgi (boyut/tarih) gösterilmez.
- **İndirme tek parça akıştır;** kesilirse baştan indirilir (devam ettirme yok). Çok büyük yedekler için uzak depo (S3) ya da `scp` daha uygundur.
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
