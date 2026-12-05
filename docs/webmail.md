# Webmail (Roundcube)

E-posta sayfasında **Webmail** anahtarını açın. Panel:

1. Roundcube'u dağıtımın paketinden kurar (`roundcube-core` + `roundcube-sqlite3`, Apache gerekmez; veritabanı SQLite).
2. `/etc/roundcube/bektos.inc.php` ile Roundcube'u yerel Dovecot (993) ve Postfix (587) sunucularına bağlar; her kullanıcı kendi posta kutusu parolasıyla girer.
3. Ayrı bir PHP-FPM havuzu (`bektos-webmail`, `www-data`) ve posta sunucusu adı için Caddy sitesi oluşturur. `config`, `logs`, `SQL`, `bin`, `vendor` ve belge dosyaları 404 döner.

Adres: `https://<posta sunucusu adı>` (örn. `https://mail.alan.com`). Kullanıcı adı tam e-posta adresidir.

Kapatınca Caddy sitesi ve PHP havuzu kaldırılır; Roundcube paketi ve posta kutuları olduğu gibi kalır.

API: `POST` / `DELETE /api/v1/mail/webmail` (yalnızca oturumla).

## Sınırlar
- Yerel IMAP/SMTP bağlantısında sertifika doğrulaması kapalıdır (aynı makine içi, 127.0.0.1).
- Sürüm, dağıtımın paketindeki Roundcube'dur (Ubuntu 24.04: 1.6.x); güvenlik güncellemeleri `apt` ile gelir.
- Konteynerde denendi (`test/e2e-webmail.sh`): giriş, yanlış parola reddi, korunan yollar. Gerçek bir alan adı ve VPS'te denenmedi.
