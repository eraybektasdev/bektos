# Webmail (Roundcube)

E-posta sayfasında **Webmail** anahtarını açın. Panel:

1. Roundcube'u dağıtımın paketinden kurar (`roundcube-core` + `roundcube-sqlite3`, Apache gerekmez; veritabanı SQLite).
2. `/etc/roundcube/bektos.inc.php` ile Roundcube'u yerel Dovecot (993) ve Postfix (587) sunucularına bağlar; her kullanıcı kendi posta kutusu parolasıyla girer.
3. Ayrı bir PHP-FPM havuzu (`bektos-webmail`, `www-data`) ve posta sunucusu adı için Caddy sitesi oluşturur. `config`, `logs`, `SQL`, `bin`, `vendor` ve belge dosyaları 404 döner.

Adres: `https://<posta sunucusu adı>` (örn. `https://mail.alan.com`). Kullanıcı adı tam e-posta adresidir.

Kapatınca Caddy sitesi ve PHP havuzu kaldırılır; Roundcube paketi ve posta kutuları olduğu gibi kalır.

API: `POST` / `DELETE /api/v1/mail/webmail` (yalnızca oturumla).

## Giriş denemeleri ve gönderim sınırı
- Webmail Dovecot'a 127.0.0.1'den bağlanır; bu yüzden Dovecot günlüğünde her giriş denemesinin adresi 127.0.0.1'dir ve E-posta sayfasındaki `bektos-mail-auth` jail'i webmail üzerinden yapılan parola tahminini göremez. Roundcube bu yüzden başarısız girişleri **syslog'a** (`roundcube`, tesis `mail`) gerçek tarayıcı adresiyle yazar (`log_driver = syslog`, `log_logins = true`; PHP-FPM'in `REMOTE_ADDR`'ı Caddy'den gelen gerçek istemci adresidir, hiçbir vekile güvenilmez, `X-Forwarded-For` sahtecilikle yazılamaz) ve webmail açılırken `bektos-webmail-auth` fail2ban jail'i yazılır: 10 dakikada 8 başarısız giriş satırı → 1 saat engel, `http`/`https` portları. Filtre yalnız Roundcube'un `Failed login for … from <adres> in session <id> (error: n)` satırını tanır ve satırın başına ve sonuna bağlıdır: kullanıcı adı (Roundcube kaçışsız yazar) ve `X-Forwarded-For`/`X-Real-IP` değerleri istemci tarafından seçilebildiğinden, bağlanmamış bir ifade `x from 8.8.8.8 in session q` gibi bir kullanıcı adıyla başka bir adresi (yönetici, başka müşteri, Let's Encrypt) yasaklatmaya izin verirdi; adres her zaman satırdaki SON `from`dur ve vekil grubu yalnız adres karakterlerini taşıyabilir. Webmail sanal sunucusu gelen `X-Forwarded-For`/`X-Real-IP` başlıklarını siler. `log_logins` açıkken Roundcube `IMAP Error: Login failed` satırını yazmaz (ve o satırın kuyruğu da enjeksiyona açıktı), bu yüzden o ifade çıkarıldı: bir başarısız deneme tek satır yazar, eşik **8 denemedir**. Satır biçimi gerçek Roundcube sürümünde doğrulanmadı; biçim farklıysa jail hiçbir şeyi yasaklamaz (güvenli yön), `fail2ban-client status bektos-webmail-auth` ile kontrol edin. Webmail kapatılınca jail kaldırılır; fail2ban kurulu değilse sonuçta uyarı çıkar. Mevcut bir webmail kurulumunda jail ve Roundcube ayarları için **Webmail**'i kapatıp yeniden açın (ya da `webmail_enable` yeniden çalıştırın).
- Engel, o adresin bu sunucudaki TÜM sitelere http/https erişimini keser (ortak NAT arkasındaki masum kullanıcılar da etkilenir). Posta sunucusu adı bir CDN/vekil arkasındaysa (Cloudflare turuncu bulut) Roundcube vekilin adresini görür ve jail o adresi yasaklar: posta sunucusu adını yalnız DNS (gri bulut) tutun.
- Webmail'den gönderilen tüm postalar Postfix'e 127.0.0.1'den ulaştığı için `smtpd_client_*_rate_limit` sayacını paylaşır. Roundcube'ta `sendmail_delay = 3` (kullanıcı başına iki ileti arası en az 3 sn) ve `max_recipients = 50` (ileti başına) ayarlıdır.

## Sınırlar
- Yerel IMAP/SMTP bağlantısında sertifika doğrulaması kapalıdır (aynı makine içi, 127.0.0.1).
- Sürüm, dağıtımın paketindeki Roundcube'dur (Ubuntu 24.04: 1.6.x); güvenlik güncellemeleri `apt` ile gelir.
- Giriş-engelleme jail'i, Roundcube'un günlük satırı biçimi ve `REMOTE_ADDR` davranışı gerçek bir Roundcube/fail2ban ile DENENMEDİ: filtre örnek satırlara karşı birim testindedir, gerçek satır biçimi sürüme göre değişebilir.
- Konteynerde denendi (`test/e2e-webmail.sh`): giriş, yanlış parola reddi, korunan yollar. Gerçek bir alan adı ve VPS'te denenmedi.
