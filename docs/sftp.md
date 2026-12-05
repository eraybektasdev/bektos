# SFTP erişimi

Siteler sayfasında bir sitenin ⋯ menüsünden **SFTP erişimi**. FileZilla, Cyberduck, WinSCP gibi programlarla dosya yüklemek için.

- Açınca sitenin kendi sistem kullanıcısına yalnızca-SFTP girişi verilir; panel 20 karakterlik bir parola üretir ve **yalnızca o anda** gösterir (yenilenebilir, eskisi geçersiz olur).
- İsteğe bağlı olarak SSH ortak anahtarı (`ssh-ed25519 AAAA…`) eklenebilir. Yalnızca düz `algoritma anahtar [yorum]` biçimi kabul edilir; `command=` gibi seçenekler reddedilir. Anahtar dosyaları root'a ait bir klasörde durur, site kullanıcısı kendine anahtar ekleyemez.
- Giriş **dosya aktarımıyla sınırlıdır**: kabuk (terminal), TTY, port yönlendirme ve tünel kapalıdır (`ForceCommand internal-sftp`).
- Kapatınca hesap kilitlenir, parola ve anahtar silinir, sshd ayarı kaldırılır. `sshd -t` doğrulaması başarısız olursa ya da sshd yeniden yüklenemezse değişiklik geri alınır (yönetici girişi etkilenmez).
- Açma/kapama yalnızca tarayıcı oturumuyla yapılır (müşteri rolü kendi sitesinde yapabilir); AI ajan token'ı durumu okuyabilir, parolayı asla alamaz.
- Brute-force koruması: fail2ban'ın sshd koruması bu girişleri de kapsar.

## Gereksinimler ve sınırlar
- Sunucuda `openssh-server` kurulu ve `/etc/ssh/sshd_config` içinde `Include /etc/ssh/sshd_config.d/*.conf` olmalı (Ubuntu 22.04+/Debian 12'de varsayılan); aksi hâlde panel açıklayıcı bir hata verir.
- Kullanıcı chroot'lanmaz: site klasörüne ek olarak sistemde herkesin okuyabildiği dosyaları görebilir (PHP kodu zaten bunu yapabilir). Diğer sitelerin klasörleri kendi kullanıcılarına aittir ve erişilemez.
- Güvenlik duvarı katı modunda SSH portu hep açıktır.
