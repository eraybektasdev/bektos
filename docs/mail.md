# E-posta

**E-posta** sayfası kendi alan adlarınız için posta kutuları kurar: **Postfix** (SMTP) + **Dovecot** (IMAP) + **OpenDKIM** (imza). Telefon, Thunderbird, Outlook gibi istemcilerle kullanılır. Kota, yönlendirme, otomatik yanıt ve SPF/DKIM/DMARC denetimi: **E-posta yönetimi** ekranı (`eposta-yonetimi.md`). Webmail (tarayıcıdan okuma) için `webmail.md`.

## Kurulum
1. Posta sunucusunun adını seçin (örn. `mail.alan.com`) ve DNS'te bu sunucunun IP adresine yönlendirin (Alan adı / DNS sayfası).
2. **E-postayı kur**: paketler kurulur (yalnızca **Dovecot 2.3** desteklenir: Ubuntu 24.04, Debian 12), Caddy bu ad için sertifika alır, servisler ayarlanır. Sertifika alınamazsa geçici kendinden imzalı sertifika kullanılır ve sayfa uyarır.
3. **Alan adı ekle**: alan adı için DKIM anahtarı üretilir; sayfa gerekli DNS kayıtlarını (MX, SPF, DKIM, DMARC, posta sunucusu A kaydı) gösterir. Cloudflare bağlıysa **tek tıkla yazılır**.
4. Posta kutuları ve takma adlar ekleyin.

## İstemci ayarları
Sunucu: posta sunucusu adı · IMAP 993 (SSL/TLS) · SMTP 587 (STARTTLS) · kullanıcı adı: tam adres.

## Güvenlik
- Parolalar bcrypt ile saklanır (`/etc/dovecot/bektos-users`, root:dovecot 0640); durum dosyası yalnızca root. Parola hiçbir komut satırına, audit günlüğüne ya da API yanıtına yazılmaz.
- Gönderim yalnızca kimlik doğrulamayla (587, TLS zorunlu) ve yalnızca bu makineden yapılabilir; `mynetworks` yalnızca loopback'tir (açık relay yok, dış arayüzden denendi).
- Sistem kullanıcıları IMAP'e giremez (yalnızca panelin tanımladığı kutular).
- Yapılandırma dosyaları panelden üretilir, elle düzenlemeyin; geçersiz yapılandırma servis yeniden yüklenmeden önce yakalanır.
- Kutu/alan adı değişiklikleri yalnızca tarayıcı oturumuyla yapılır; API token'ı (AI ajan) durumu ve DNS gereksinimlerini okuyabilir.

## Sınırlar
- Spam filtresi (rspamd/SpamAssassin) ve virüs taraması yok. Kota, yönlendirme, otomatik yanıt, parola sıfırlama ve DNS denetimi için `eposta-yonetimi.md`; webmail için `webmail.md`.
- Birçok bulut sağlayıcı 25. portu kapatır ve ters DNS (PTR) kaydını sizden ister; olmazsa giden postalar spam'e düşer. Sıkı güvenlik duvarı modunda 25, 587, 993 portlarını açın.
- Posta kutularının yedeği alınmıyor (`/var/vmail`).
- Gerçek bir sunucuda, dış dünyayla posta alışverişi denenmedi; test konteyner içinde (587/IMAP/takma ad/DKIM imzası) yapıldı.
