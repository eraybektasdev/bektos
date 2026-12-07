# SFTP erişimi

İki katman vardır: sitenin **ana SFTP girişi** (aşağıda, tüm site klasörü) ve **ek SFTP hesapları** (bu belgenin sonunda: tek klasöre kilitli, salt okunur / kotalı olabilen, site başına en çok 10).

Siteler sayfasında bir sitenin ⋯ menüsünden **SFTP erişimi**. FileZilla, Cyberduck, WinSCP gibi programlarla dosya yüklemek için.

- Açınca sitenin kendi sistem kullanıcısına yalnızca-SFTP girişi verilir; panel 20 karakterlik bir parola üretir ve **yalnızca o anda** gösterir (yenilenebilir, eskisi geçersiz olur).
- İsteğe bağlı olarak SSH ortak anahtarı (`ssh-ed25519 AAAA…`) eklenebilir. Yalnızca düz `algoritma anahtar [yorum]` biçimi kabul edilir; `command=` gibi seçenekler reddedilir. Anahtar dosyaları root'a ait bir klasörde durur, site kullanıcısı kendine anahtar ekleyemez.
- Giriş **dosya aktarımıyla sınırlıdır**: kabuk (terminal), TTY, port yönlendirme ve tünel kapalıdır (`ForceCommand internal-sftp`).
- Kapatınca hesap kilitlenir, parola ve anahtar silinir, sshd ayarı kaldırılır. `sshd -t` doğrulaması başarısız olursa ya da sshd yeniden yüklenemezse değişiklik geri alınır (yönetici girişi etkilenmez).
- Açma/kapama yalnızca tarayıcı oturumuyla yapılır (müşteri rolü kendi sitesinde yapabilir); AI ajan token'ı durumu okuyabilir, parolayı asla alamaz.
- Brute-force koruması: fail2ban'ın sshd koruması bu girişleri de kapsar.

## Gereksinimler ve sınırlar
- Sunucuda `openssh-server` kurulu ve `/etc/ssh/sshd_config` içinde `Include /etc/ssh/sshd_config.d/*.conf` olmalı (Ubuntu 22.04+/Debian 12'de varsayılan); aksi hâlde panel açıklayıcı bir hata verir.
- Ana giriş chroot'lanmaz (ek hesaplar chroot'ludur, aşağıya bakın): site klasörüne ek olarak sistemde herkesin okuyabildiği dosyaları görebilir (PHP kodu zaten bunu yapabilir). Diğer sitelerin klasörleri kendi kullanıcılarına aittir ve erişilemez.
- Güvenlik duvarı katı modunda SSH portu hep açıktır.

# Ek SFTP hesapları (site başına çoklu hesap)

Panel → **SFTP hesapları** ekranı (menü: Araçlar; site sayfası → Dosya ve veri → SFTP hesapları). Tasarımcıya yalnız tema klasörünü, müşteriye yalnız `uploads` klasörünü, dağıtım aracına salt okunur erişim vermek için.

- Her hesap sitenin **tek bir klasörüne kilitlidir** (chroot): bağlanınca `/files` altında yalnız o klasörü ve altını görür, yukarı çıkamaz; sitenin başka dosyalarını, `wp-config.php`'yi, `.env`'yi, çöp kutusunu ve başka siteleri göremez. Klasör site klasörüne göre göreli yazılır (`public`, `public/wp-content/themes`); gizli klasörler (`.env`, `.trash`), `..`, mutlak yol ve sembolik bağlantı reddedilir.
- Giriş adı `<site kimliği>_<ad>` biçimindedir (ör. `w0974e152d9f_tasarim`); `<ad>` 2-12 karakter, küçük harf ve rakam, harfle başlar. Site başına en çok 10 hesap.
- Giriş yöntemi: **parola** (20 karakter üretilir, yalnızca oluşturma/yenileme yanıtında bir kez gösterilir; sunucuda düz metin tutulmaz), **SSH anahtarı** (aynı kurallar: yalnız düz `algoritma anahtar [yorum]`) ya da ikisi. Tek giriş yöntemi olan hesabın o yöntemi silinemez. Kabuk, TTY, port yönlendirme ve tünel kapalıdır (`ForceCommand internal-sftp`).
- **Salt okunur** hesap indirebilir, yükleyemez, silemez, klasör açamaz (`internal-sftp -R`).
- **Kota** (MB; boş/0 sınırsız): panel her birkaç dakikada (varsayılan 10 dk) hesabın klasörünün boyutunu ölçer. Kota aşılırsa hesap **yazmaya kapanır** (`internal-sftp -P`: veri yazma, klasör açma, yeniden adlandırma reddedilir; **silmek serbest** kalır, böylece yer açılabilir), açık oturumları kapatılır, denetim kaydına `sftp.quota.exceeded` düşer ve `sftp_quota` bildirimi gider; altına inince yazma yeniden açılır (`sftp.quota.ok`). Kota dosya sistemi kotası değildir: bu yüzden anlık değildir (ölçüm aralığı kadar fazla yazılabilir) ve boş dosya oluşturulabilir.
- Hesaplar sitenin sistem kullanıcısıyla **aynı uid'yi paylaşır** (`useradd -o`): yükledikleri dosyaların sahibi site kullanıcısıdır, PHP/Caddy onları normal okur ve site kendi dosyalarını düzenleyebilir. Bunun bedeli: sahiplikle ayırt edilemezler; ayrım yalnızca chroot ve istemci kısıtıdır.
- Klasör, chroot dizinine **bind mount** (`/var/lib/bektosjail/<giriş>/files`; yeniden başlatmada kalıcı bir systemd mount birimi) olarak bağlanır; sshd chroot için tüm yol bileşenlerinin root'a ait olmasını ister, bu yüzden jail `/var/lib/bektos` altında değildir. sshd ayarı (`/etc/ssh/sshd_config.d/bektos-sftp-accounts.conf`) durum dosyasından üretilir, `sshd -t` ile doğrulanır; geçersizse ya da yeniden yüklenemezse önceki ayar geri konur.
- Hesap silinince giriş, bağlama, jail, anahtar ve açık oturumlar kalkar; **sitenin dosyalarına dokunulmaz** (jail asla `rm -rf` ile silinmez). Site silinince ek hesaplar da temizlenir. Hesap adını yazarak onaylanır (`?confirm=<ad>`).
- Askıdaki sitede hesap eklenemez/değiştirilemez (kapatmak ve silmek serbest).
- **Node.js / Next.js** sitelerinde `current` bir sembolik bağlantı olduğundan seçilemez; hesap belirli bir sürüm klasörüne (`releases/<zaman>`) kilitlenir ve yeni dağıtımdan sonra eski sürümü görmeye devam eder. Sürekli erişim için WordPress / statik site kullanın.
- İzinler: oluşturma/değiştirme/parola/anahtar/silme yalnızca tarayıcı oturumuyla yapılır (müşteri rolü kendi sitesinde yapabilir; izleyici göremez değiştiremez); token yalnızca listeyi okuyabilir (`sites` kaynağı), parolayı asla alamaz. Parola ve anahtar denetim kaydına yazılmaz.

API (`/api/v1/sites/{id}/sftp/accounts`):

| Yöntem ve yol | İş |
|---|---|
| `GET …/sftp/accounts` | Hesaplar (ad, giriş adı, klasör, `read_only`, `quota_mb`, `used_kb`, `over_quota`, `has_password`, `has_key`, `mounted`), önerilen klasörler (`dirs`), port, `ssh_installed` |
| `POST …/sftp/accounts` | `{name, dir, auth: password\|key\|both, key?, read_only?, quota_mb?}`; yanıtta `password` bir kez |
| `PUT …/sftp/accounts/{ad}` | `{dir?, read_only?, quota_mb?}` |
| `POST …/sftp/accounts/{ad}/password` | Parolayı yenile (yanıtta bir kez) |
| `POST|DELETE …/sftp/accounts/{ad}/key` | Anahtarı ayarla / sil |
| `DELETE …/sftp/accounts/{ad}?confirm={ad}` | Hesabı sil |

MCP: yalnız `list_sftp_accounts` (salt okunur). Test: `test/e2e-sftp2.sh`.
