# Panelin kendi güvenliği

## HTTPS
```bash
PANEL_DOMAIN=panel.ornek.com sudo ./install/install.sh
```
Panel `127.0.0.1`'de dinlemeye devam eder; Caddy önüne geçip otomatik SSL (Let's Encrypt) alır, HSTS ekler. `-secure-cookies` ve `-trust-proxy` kendiliğinden açılır. Alan adının A kaydı sunucuya yönlenmiş olmalı. **Hesabı hemen oluşturun:** ilk kurulumda hesabı ilk giren oluşturur.
`-trust-proxy` yalnızca bağlantı loopback'ten (Caddy) geldiğinde `X-Forwarded-For`'un en sağ değerine güvenir; dışarıdan sahte başlık işe yaramaz.

## 2FA (TOTP)
Panel → *Hesap güvenliği → 2FA'yı kur*. RFC 6238 (SHA-1, 6 hane, 30 sn); ±1 adım saat farkı tolere edilir, aynı kod iki kez kullanılamaz. Açılınca 8 tek kullanımlık kurtarma kodu bir kez gösterilir (yalnızca özetleri saklanır). Girişte parola doğruysa kod istenir; yanlış kod giriş denemesi sayılır ve hız sınırına takılır.
Kapatmak ve parola değiştirmek mevcut parola + kod ister. Parola değişince diğer tüm oturumlar kapanır. API token'ları 2FA/parola işlemlerini yapamaz.

## Sınırlar
- QR kod yok: anahtar elle girilir (veya `otpauth://` bağlantısı uygulamaya verilir).
- TOTP gizli anahtarı SQLite'ta düz metin saklanır (dosyaya yalnızca `bektos` kullanıcısı ve root erişir). Disk şifrelemesi yoksa veritabanını okuyan 2FA'yı da aşar.
- Tek yönetici; çoklu kullanıcı/rol yok. 2FA'yı kaybeden ve kurtarma kodu olmayan kullanıcı için sunucuda veritabanından sıfırlama gerekir.
- WebAuthn/passkey yok.
