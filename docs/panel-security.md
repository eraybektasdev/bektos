# Panelin kendi güvenliği

## HTTPS
```bash
PANEL_DOMAIN=panel.ornek.com sudo ./install/install.sh
```
Panel `127.0.0.1`'de dinlemeye devam eder; Caddy önüne geçip otomatik SSL (Let's Encrypt) alır, HSTS ekler. `-secure-cookies` ve `-trust-proxy` kendiliğinden açılır. Alan adının A kaydı sunucuya yönlenmiş olmalı.

## İlk kurulum belirteci
Hiç kullanıcı yokken `POST /api/v1/setup` tek kullanımlık bir **kurulum belirteci** ister (`setup_token`). `install.sh` belirteci `/var/lib/bektos/setup-token` (0600, `bektos`) dosyasına yazar ve son mesajda gösterir; dosya yoksa `paneld` açılışta kendisi üretir (`-setup-token-file`, varsayılan veritabanıyla aynı dizin). İlk yönetici oluşunca dosya silinir; kullanıcı varken açılışta kalmış dosya da silinir. Yanlış belirteç denemeleri giriş hız sınırına sayılır. Belirteci göremeyen biri (internetten gelen ziyaretçi ya da başka kullanıcı olarak çalışan site kodu) ilk yönetici hesabını alamaz.

## X-Forwarded-For ve vekil sırrı
`-trust-proxy` açıkken panel `X-Forwarded-For`'u yalnız şu üç koşul birlikte sağlanınca okur: bağlantı loopback'ten gelir, istek Caddy'nin eklediği `X-Bektos-Proxy` başlığında paylaşılan sırrı taşır (`/var/lib/bektos/proxy-secret`, `-proxy-secret-file`; Caddy `header_up` ile istemcinin aynı adlı başlığını ezer) ve değer sağdan sola, loopback atlamaları geçilerek bulunan ilk adrestir. Sır dosyası okunamazsa başlık hiç okunmaz (istemci adresi 127.0.0.1 görünür). `_panel.caddy` sırrı içerdiği için `root:caddy 0640`'tır. `update.sh` eski kurulumların panel vhost'una sırrı ekler.

## Caddy yönetim API'si
Caddy'nin yönetim API'si varsayılan olarak `127.0.0.1:2019`'da kimliksiz dinler: sunucudaki her yerel süreç (bir sitenin ele geçirilmiş PHP'si dahil) yapılandırmayı okuyup değiştirebilir. `install.sh` bunu `admin unix//run/caddy/admin.sock|0600` ile yalnız `caddy` kullanıcısına (ve root'a) açık bir unix sokete taşır (`/run/caddy` 0750 `caddy`; systemd drop-in `caddy.service.d/bektos-admin.conf` ile `RuntimeDirectory`). Panel Caddy'yi yalnız `systemctl reload caddy` ile yeniden yükler; `caddy reload` adresi Caddyfile'dan okur. **Gerçek sunucuda (UpCloud, Ubuntu 22.04, Caddy 2.11.9) denendi:** reload çalışıyor, 2019 portu kapalı, site kullanıcısı sokete erişemiyor. Eski kurulumlar `install.sh`'i yeniden çalıştırınca taşınır.

## Hız sınırı
Parola, 2FA kodu, parola değiştirme ve kurulum belirteci denemelerinde hak, denetimle aynı kilit altında bcrypt'ten **önce** ayrılır; başarıda iade edilir. Böylece eşzamanlı istekler sınırı aşamaz. Sınırlar 10 dakikalık pencerede: istemci adresi başına 10 (IPv6'da /64 başına), kullanıcı adı başına 30 başarısız deneme (girişte tüm adreslerden toplam; büyük/küçük harf duyarsız). Kullanıcı adı sınırı, saldırganın bir hesabı 10 dakika kilitleyebilmesi anlamına da gelir (bilinçli ödünleşim). API token'ı ve webhook sırrı tahmin edilemez olduğundan orada yalnız adres başına denetim + başarısızlık kaydı vardır (geçerli eşzamanlı istekler engellenmez).

## 2FA (TOTP)
Panel → *Hesap güvenliği → 2FA'yı kur*. RFC 6238 (SHA-1, 6 hane, 30 sn); ±1 adım saat farkı tolere edilir, aynı kod iki kez kullanılamaz. Açılınca 8 tek kullanımlık kurtarma kodu bir kez gösterilir (yalnızca özetleri saklanır). Girişte parola doğruysa kod istenir; yanlış kod giriş denemesi sayılır ve hız sınırına takılır.
Kapatmak ve parola değiştirmek mevcut parola + kod ister. Parola değişince diğer tüm oturumlar kapanır. API token'ları 2FA/parola işlemlerini yapamaz.

## Sınırlar
- QR kod yok: anahtar elle girilir (veya `otpauth://` bağlantısı uygulamaya verilir).
- Panel sırları (Cloudflare token'ı, asistan ve Wordfence anahtarları, bildirim webhook'u, site dağıtım kancası sırrı, TOTP tohumları) SQLite'ta AES-256-GCM ile şifrelidir (`enc1:` öneki, `internal/store/secrets.go`); anahtar `/var/lib/bektos/secrets.key` (0600, `bektos`). **Kapsam:** anahtar da paneld kullanıcısına aittir; bu yalnızca veritabanı dosyasının tek başına sızmasına (anahtar dosyasını içermeyen bir yedek gibi) karşı korur, ele geçirilmiş paneld'e karşı korumaz. Anahtar dosyası kaybolursa şifreli sırlar çözülemez (Cloudflare token'ını vb. yeniden girmek gerekir); yedeğinizde `secrets.key`'i veritabanından ayrı tutun. Eski düz metin değerler ilk açılışta otomatik şifrelenir. Uzak yedek hedefi kimlik bilgileri bu kapsamda değildir (kendi saklama yeri `docs/backup.md`).
- Panel yönetici, bayi, müşteri ve izleyici rollerini destekler. 2FA etkinse kurtarma kodlarınızı ayrı bir yerde saklayın. [Kullanıcı yönetimi](users.md)
- WebAuthn/passkey yok.
