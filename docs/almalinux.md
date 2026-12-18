# AlmaLinux / Rocky Linux desteği (deneysel)

> **Durum: deneysel.** AlmaLinux 10.2 üzerinde, tek bir sunucuda, SELinux **enforcing** açıkken denendi. Ubuntu/Debian
> kadar sınanmadı; hangi özelliğin gerçek sunucuda denendiği [`STATUS.md`](STATUS.md) içinde satır satır yazılıdır.
> Rocky Linux ve AlmaLinux 9 **denenmedi** (aynı paket düzenini paylaşırlar, ama "çalışıyor" demiyoruz).

## Kapsam kararları

- **Hedef:** AlmaLinux 10 (x86_64). 9 ve Rocky aynı koldan geçer ama ayrıca denenmedi.
- **SELinux açık kalır.** Panel `setenforce 0` yapmaz, özel politika modülü yüklemez; yalnızca dağıtımın kendi araçlarıyla
  (`semanage fcontext`, `restorecon`, `setsebool`) etiket verir.
- **firewalld'e dokunulmaz.** Etkinse yalnızca http/https servisleri eklenir. Panelin kendi `nftables` tablosu (`inet bektos`) ayrıdır.
- **Paketler yalnızca dağıtımın deposundan (BaseOS/AppStream/CRB) ve EPEL'den** gelir (EPEL: caddy, fail2ban,
  `php-pecl-imagick`). Remi gibi üçüncü taraf depo eklenmez.
- **PHP sürümü dağıtımınki tektir** (AlmaLinux 10: 8.3). EL10'da dnf modül akışı yoktur; panel sürüm kuramaz/kaldıramaz.
  PHP sürümü yöneticisi bu kolda salt okunurdur ve bunu açıkça söyler.

## Ne desteklenir

| Katman | Özellikler | Durum |
|---|---|---|
| 1 — gerekli | kurulum (`install.sh`), panel, statik site, Node sitesi, WordPress, cron sandbox, yedek/geri yükleme, klon, içe aktarma, veritabanı araçları, SFTP, güvenlik duvarı + fail2ban, yerel bağlantı sınırı, `update.sh`, sistem güncellemeleri (dnf, yalnızca listeleme/yenileme denendi), SELinux enforcing | AlmaLinux 10.2'de denendi; ayrıntı ve eksikler `STATUS.md` |
| 2 — isteğe bağlı | Docker uygulama mağazası, Nextcloud/Laravel, e-posta, Webmail, Adminer, Redis nesne önbelleği | **bu kolda henüz yok**; çağrılınca "AlmaLinux/Rocky'de henüz desteklenmiyor" hatası döner (apt hatası değil) |

## SELinux etiketleri (neden gerekli)

`install.sh` şu kuralları ekler; panel de çalışırken oluşturduğu dosyaları aynı kurallara göre yeniden etiketler
(`internal/agent/selinux.go`):

| Yol | Etiket | Neden |
|---|---|---|
| `/srv/sites(/.*)?` | `httpd_sys_rw_content_t` | Caddy ve php-fpm (`httpd_t`) site dosyalarını okuyup yazabilsin |
| `/srv/sites/*/.env`, `/srv/sites/*/current` | `etc_t` | systemd (`init_t`) `EnvironmentFile` ve `WorkingDirectory` için `httpd_sys_rw_content_t` dosya/bağlantıları **okuyamaz**; Node uygulaması bu yüzden başlamıyordu |
| `/var/log/caddy(/.*)?` | `httpd_log_t` | Caddy erişim günlüğüne yazabilsin; `var_log_t` ile yeniden yükleme "permission denied" ile düşer ve systemd `reload` durumunda takılır |
| `/run/php` | `httpd_var_run_t` (`/run/php-fpm` eşdeğeri) | Caddy, php-fpm soketine bağlanabilsin |
| boolean'lar | `httpd_can_network_connect`, `httpd_can_network_connect_db` | Node ters vekil, WordPress → MariaDB |

## Bilinen sınırlamalar

- Docker uygulamaları, Nextcloud/Laravel, e-posta/Webmail, Adminer ve Redis önbelleği bu kolda **yok**.
- PHP'den gönderilen e-posta (`sendmail`, `sudo`) `httpd_t` içinde SELinux tarafından reddedilir; WordPress'in
  e-posta gönderimi denenmedi/çalışmıyor sayılmalıdır.
- Testlerin bir kısmı (`test/e2e-*.sh`) Debian/konteyner varsayar; hangileri bu kolda koştu `STATUS.md` içinde yazar.
