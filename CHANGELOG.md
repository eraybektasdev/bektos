# Değişiklik geçmişi

Henüz etiketli bir sürüm yok; bu dosya yayınlanan sürümlerden itibaren tutulacak. Güncel durum ve doğrulama
bilgisi için `docs/DURUM.md`.

## Yayınlanmamış
- Yedek, geri yükleme, tekil geri yükleme ve uzak kopya ajanda arka plan işi oldu (iş kimliği, `GET /sites/{id}/backups/job`, 202 + yoklama): panel bağlantısı kopsa da sonuç okunuyor, ajan yeniden başlarsa iş "yarıda kaldı" görünüyor. Yedek süresi artık ajan kilidi alındıktan sonra başlıyor; uzak yükleme sabit tavan yerine hareketsizlikle kesiliyor; S3 bağlantısında bir yöndeki ilerleme diğer yönün bekleme süresini yeniliyor (yavaş yükleme ortadan kesilmiyor); geri yüklemede arşivi okuyan yavaş adımlar ajan kilidi dışında (`docs/backup.md`).
- E-posta: PHP `mail()`/`sendmail` ile yerel gönderim artık site (kullanıcı) başına saatte 300 alıcıyla sınırlı ve syslog'a yazılıyor; webmail girişleri gerçek istemci adresiyle günlüğe yazılıp `bektos-webmail-auth` fail2ban jail'ine bağlandı; e-posta değişikliklerinde Dovecot artık gereksiz yere yeniden başlatılmıyor (`docs/mail.md`, `docs/webmail.md`). `From:` başlığı/DKIM kimlik bağı açık.
- E-posta (düzeltme): yerel gönderim sarmalayıcısı artık site ortamındaki `TMPDIR` ile atlatılamıyor ve siteden tetiklenebilen hatalarda postayı reddediyor; `Resent-*`, `Bcc :` ve boşluk-satırlı başlıklar sayılıyor, `-bs`/`-bp` reddediliyor; webmail fail2ban filtresi kullanıcı adı ve `X-Forwarded-For` ile başka adres yasaklatmaya karşı satır başı/sonuna bağlandı.
- Zararlı yazılım taraması arka plan işi oldu (`POST`/`GET /sites/{id}/malware-scan`, ajan `scan_start`/`scan_status`): saatler süren tarama 15 dakikalık ajan bağlantısında genel hataya düşmüyor, sonuç bağlantı kopsa da okunuyor, tüm tarama için tek 3 saatlik üst sınır var (`docs/malware.md`).
- `paneld -version` bayrağı eklendi (derlemede `-X main.version`, Makefile `VERSION`).
- Parola kuralı 10-72 bayt (bcrypt sınırı); uzun parola artık genel 500 yerine anlaşılır 400 döner.
- `update.sh`: tutarlı (WAL farkında) veritabanı yedeği, zaman damgalı yedek dizinleri, geri dönüşte veritabanını geri yükleme, sağlık adresini kurulu birimden okuma.
- `install.sh`: yeniden çalıştırmada mevcut adres/bayrak/alan adı korunur; Caddyfile yedeklenmeden ezilmez.
