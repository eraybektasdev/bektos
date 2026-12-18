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
| 2 — e-posta | e-posta sunucusu (Postfix, Dovecot, OpenDKIM), süzgeçler ve otomatik yanıt (Sieve), Webmail (Roundcube), PHP `mail()` | AlmaLinux 10.2'de denendi; ayrıntı aşağıda ve `STATUS.md` |
| 3 — isteğe bağlı | Docker uygulama mağazası, Nextcloud/Laravel, Adminer, Redis nesne önbelleği | **bu kolda henüz yok**; çağrılınca "AlmaLinux/Rocky'de henüz desteklenmiyor" hatası döner (apt hatası değil) |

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

- Docker uygulamaları, Nextcloud/Laravel, Adminer ve Redis önbelleği bu kolda **yok**.
- **PHP `mail()` yalnızca panelden e-posta sunucusu kurulduktan sonra çalışır.** İmajdaki `exim` etkin değildir ve
  SELinux `httpd_t` içindeki `sendmail`'in spool'a yazmasını reddeder; panel posta kurulumunda `httpd_can_sendmail`
  booleanını açar (Postfix kurulu olmadan açmak işe yaramaz). Posta kurulmadan WordPress'in e-posta gönderimi çalışmaz.
- Testlerin bir kısmı (`test/e2e-*.sh`) Debian/konteyner varsayar; hangileri bu kolda koştu `STATUS.md` içinde yazar.

## E-posta ve Webmail (AlmaLinux 10)

Mantık (Postfix/Dovecot/OpenDKIM yapılandırması) Debian koluyla ortaktır; farklar `internal/agent/mailrhel.go` içindedir:

| Konu | Debian/Ubuntu | AlmaLinux/Rocky |
|---|---|---|
| Paketler | `postfix dovecot-imapd dovecot-lmtpd opendkim opendkim-tools` | `postfix dovecot opendkim opendkim-tools` (imap/lmtp ana pakette); Sieve için `dovecot-pigeonhole`; opendkim ve Roundcube **EPEL**'den |
| Postfix haritaları | `hash:` (Berkeley DB) | `lmdb:` — EL10 Postfix'i Berkeley DB ile derlenmez, `hash:` türü yoktur |
| Dinleme | varsayılan `inet_interfaces = all` | varsayılan yalnız `localhost`; panel `all` yapar (25/587 dışarı açılabilsin) |
| Posta günlüğü | `/var/log/mail.log` | `/var/log/maillog` (fail2ban jail'i buna bakar; dosya yoksa journal'a düşer) |
| DKIM dizini | `keys/` panelin açtığı dizin | paket `/etc/opendkim/keys` dizinini `root:root 0750` bırakır; opendkim içine giremez ve ileti `451 4.7.1` ile reddedilir. Panel `opendkim:opendkim` yapar |
| SELinux | yok | `/var/lib/postfix` (`postfix_data_t`) ve `/var/vmail` (`mail_home_rw_t`) politikanın kendi etiketleriyle; `httpd_can_sendmail` açılır. Politika modülü yüklenmez |
| Webmail | `roundcube-core` + dbconfig | EPEL `roundcubemail` 1.6; `config.inc.php` pakette yoktur, panel üretir (SQLite: `/var/lib/roundcubemail/sqlite.db`, `des_key` rastgele); şema `sqlite3` ile yüklenir (`bin/initdb.sh` şemayı kurar ama çıkışta yanlış "table users already exists" hatası verir); PHP-FPM havuzu `apache` kullanıcısıyla |
