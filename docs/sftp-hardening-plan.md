# Ana SFTP girişi: chroot ve sertleştirme planı

Durum: yalnızca analiz ve plan. Bu belge kodu değiştirmez. Aşağıdaki hiçbir madde gerçek bir sunucuda denenmedi. Konteyner (`bektos-test`) kanıtı yalnızca ek hesapların (`sftpx`) chroot'u için vardır (`test/e2e-sftp2.sh`). Ana girişin chroot'suz olması belgelenmiş bir tasarım kararıdır (`docs/sftp.md`, denetim DOSY-GUV-3).

Kaynaklar: `internal/agent/sftp.go` (`sftpBlock`), `internal/agent/sftpx.go` (jail + bind-mount modeli), `internal/agent/static.go` ve `wordpress.go` (site kullanıcısı, izinler, FPM havuzu), `docs/sftp.md`, `docs/history/audit-2026-12.md` (3. küme ve DOSY-GUV-3), `SECURITY.md`. Sunucuda hiçbir şey çalıştırılmadı. Linux davranışı olarak yazılanlar kodun ürettiği izinlerden ve genel Debian/Ubuntu varsayılanlarından çıkarılmıştır (aşağıda "Doğrulanmadı" işaretli olanlar).

## 1. Bugün ana giriş neyi yapabilir

Ana giriş şöyle kurulur (`sftpBlock`): `Match User <site kimliği>` altında `ForceCommand internal-sftp -P symlink,hardlink`, `PermitTTY no`, tüm yönlendirmeler kapalı, `ChrootDirectory` yok. Oturum sitenin Unix kullanıcısıyla (kabuk `nologin`, ev dizini `/srv/sites/<alan>`) çalışır. Yani `sftp-server` süreci chroot'suz, site uid'siyle tüm dosya sistemini görür. Sınırı yalnızca Unix izinleri ve ACL'ler koyar. Aşağıdaki liste kodun yazdığı izinlerden türetilmiştir.

Site dizini düzeni: `/srv/sites` root'a ait 0755 (`install.sh`). `/srv/sites/<alan>`, `public/` ve `tmp/` site kullanıcısına ait 0750; ev dizinine `u:caddy:x`, `public/` ağacına `u:caddy:rX` ACL'i verilir (`static.go`). `wp-config.php` 0640 ve caddy ACL'i kaldırılmış (`wordpress.go:221-225`).

### 1.1 Okuyabilir (diğer siteler ve sunucu bilgisi)

| Yol | Neden okunur | Ne sızar |
|---|---|---|
| `/srv/sites/` (liste) | 0755 | Sunucudaki tüm alan adlarının listesi (kiracı keşfi). Başka sitenin içi 0750 olduğu için görünmez, sahibi başka uid. |
| `/etc/caddy/sites/*.caddy` | Ajan 0644 yazar (`wordpress.go:231`, `static.go`, `hosts.go:318`) | Tüm sitelerin Caddy yapılandırması: alan adları, PHP soket adları, `basic_auth` bcrypt özetleri, IP kuralları, WAF ayarları. docs/history/audit-2026-12.md bunu "kapsam dışı" notuyla açık bırakmıştır. |
| `/etc/php/*/fpm/pool.d/*.conf` | Ajan 0644 yazar (`wordpress.go:186`, `php.go:196`) | Tüm sitelerin kullanıcı adları, ev dizinleri, `open_basedir`, `disable_functions`, limitler. Sır yok ama saldırı keşfini kolaylaştırır. |
| `/etc/passwd`, `/etc/group`, `/etc/ssh/sshd_config` ve `sshd_config.d/*` | Standart 0644 | Kullanıcı listesi, `bektos-sftp*.conf` ile tüm SFTP hesapları ve jail yolları. |
| `/etc/ssh/bektos-keys/` | Dizin 0755, dosyalar 0644 | Yalnızca ortak anahtarlar. Sır değil. |
| `/proc/<pid>/cmdline`, `/proc/<pid>/environ` (kendi süreçleri hariç yalnızca cmdline) | `hidepid` kullanılmıyor (kodda ve `install.sh`'de yok) | Tüm süreçlerin komut satırı. Komut satırında parola geçen bir araç varsa (ör. `mysql -p…`) sızar. Kod taramasında ajanın böyle bir çağrısı bulunmadı, ama üçüncü taraf süreçler için bu bir garanti değildir. |
| `/usr`, `/lib`, `/opt`, `/var/lib/*` (0755 olanlar), `/var/log` (dosya bazında) | Genel izinler | Sürüm bilgisi, kurulu paketler. Caddy erişim günlüklerinin izinleri doğrulanmadı. |
| `/run/mysqld/mysqld.sock` | Debian/Ubuntu'da soket 0777 (doğrulanmadı) | Bağlanabilir. Kimlik doğrulama gerekir; root `unix_socket` ile yalnızca uid 0'a açıktır. Site veritabanı parolasını bilmeden girilemez. Bilinen sınır: kaba kuvvet denemesi yapılabilir. |
| Kendi sitesi | Sahibi | Tüm dosyalar, `wp-config.php`, `.env`, `.trash`, `tmp`. |
| `/tmp`, `/var/tmp`, `/dev/shm` | Herkese yazılabilir | Diğer kiracılarla paylaşılan alan. PHP `open_basedir` `/tmp`'yi içerir. Başka sitenin geçici dosyası okunabilir ya da yer doldurulabilir. |

### 1.2 Okuyamaz / yazamaz (izinler engelliyor)

- Başka sitenin ev dizinine geçemez: 0750 ve sahibi başka uid, grup ayrı, ACL yalnızca `caddy` için.
- `/var/lib/bektos` (0750 `bektos`), `/var/lib/bektos/sftp*` ve `/var/lib/bektosjail` (root), `/etc/ssh/bektos-keys` yazma (root), yedekler `backupRoot` (0700 root), `/etc/shadow`, MariaDB veri dizini, Caddy'nin TLS özel anahtarları (`/var/lib/caddy`, `caddy` kullanıcısı), `/etc/caddy/Caddyfile` yazma.
- PHP-FPM soketleri `/run/php/<kimlik>.sock`: `listen.owner/group = caddy`, `listen.mode = 0660` (`poolConf`). Site kullanıcısı `caddy` grubunda değildir, bağlanamaz. Adminer ve webmail soketleri de aynı kalıptadır. Doğrulanmadı: soket dizini `/run/php` ve `/run/bektos` modları (ajan soketi `bektos` grubuna açık; dizin geçişi `proto.go:109` yorumuna göre ayarlanır).
- Sistem dosyalarına yazamaz.

### 1.3 Yazabilir

- Kendi ev dizini ve altı.
- `/tmp`, `/var/tmp`, `/dev/shm`: kotasız, kiracılar arası paylaşımlı. Disk doldurma ve diğer kiracıların `/tmp` dosyalarını etkileme yolu. `sftpx` kotası ana girişi kapsamaz.
- Başka site dizinlerine ve sistem dizinlerine yazamaz.

### 1.4 Bağ (symlink) kapısı

`-P symlink,hardlink` yeni bağ oluşturulmasını SFTP üzerinden kapatır. Caddy bağları kendi yetkisiyle izlediği için cron ve Node/PHP kodu aracılığıyla bağ oluşturma yolu açıktır; azaltma `links.sweep` (5 dk). Bu belgenin konusu değil, ama chroot'un neden kısmi değer sağladığını açıklar (bkz. 2.5).

### 1.5 Asıl sonuç

Ana girişin SFTP-only olması "kabuk yok" demektir, "dosya sistemi görünmez" demek değildir. Pratik zarar: (a) kiracı keşfi ve Caddy yapılandırmasından `basic_auth` bcrypt özetlerinin okunması, (b) paylaşımlı `/tmp`, (c) PHP/pool/sshd yapılandırma bilgisi. Başka sitenin içeriğine ve sırlarına doğrudan erişim izinler sayesinde kapalıdır. Bu, izin modelinin doğru kurulmasına bağlıdır. Eski ya da elle oluşturulmuş sitelerde (içe aktarma, taşıma, klon) modun gevşek kalması mümkündür ve gerçek sunucuda denetlenmemiştir.

## 2. Ana giriş için ChrootDirectory uygun mu

### 2.1 sshd kuralı

`ChrootDirectory` yolundaki her bileşen root'a ait olmalı ve grup/diğer tarafından yazılamamalıdır. Site ev dizini `/srv/sites/<alan>` site kullanıcısına aittir, bu yüzden doğrudan `ChrootDirectory %h` reddedilir ("bad ownership or modes for chroot directory"). `sftpx` bunu root'a ait `/var/lib/bektosjail/<giriş>` + içine bind mount ile çözmüştür (`sftpx.go` üst yorumu).

### 2.2 Seçenek A: ev dizinini root'a devretmek (`chown root`)

Ev dizini root:site 0750, içindeki `public/`, `tmp/` vb. site'a ait kalır. Teorik olarak sshd'yi memnun eder. Pratikte kırılan şeyler:

- Ajan ve site kullanıcısı ev dizininin kökünde dosya oluşturur: `.bektos-static`, `.trash`, `.wp-cli` ve composer/npm önbellekleri (`HOME` = ev dizini), Node sitelerinde `releases/` ve `current`, `.env`, `.bektos-*` işaretleri, `hosts.go` `mkdirOwned(home, …)` ile ek alan adı klasörleri, yedek geri yükleme, klon, taşıma, içe aktarma, `writeOwned(home, …)`. Kökte yazma hakkı olmayan site kullanıcısı bunları yapamaz (EACCES). `runuser -u <kimlik>` ile çalışan her yol etkilenir.
- Cron işleri, PHP `open_basedir=home:/tmp` ve `upload_tmp_dir=home/tmp` kökte yazma gerektirmez ama kökte yeni dosya açan eklentiler/uygulamalar (WordPress'in bazı eklentileri) bozulur.
- Mevcut her sitede `chown`/izin göçü gerekir (150 site ölçeği varsayıldı).

Karar: yüksek risk, geniş etki, geri dönüşü zor. Önerilmez.

### 2.3 Seçenek B: `sftpx` modelinin ana girişe uygulanması (jail + bind mount)

`/var/lib/bektosjail/<site kimliği>/` root'a ait, içinde `files` dizini ve `/srv/sites/<alan>` üzerine `bind` mount (systemd `.mount` birimi), `Match User <kimlik>` içine `ChrootDirectory` + `ForceCommand internal-sftp -d /files -P symlink,hardlink`. Bu, kodda ve konteyner e2e'de (`e2e-sftp2.sh`) denenmiş mekanizmadır; yeni olan yalnızca bağlanan klasörün kök ev dizini olması ve `useradd -o` ile ayrı giriş yerine **ana kullanıcının kendisi** olmasıdır.

Etkileşimler:

| Alan | Etki |
|---|---|
| PHP-FPM havuz kullanıcısı | Etkilenmez. Chroot yalnızca sshd oturumuna uygulanır, FPM ve cron aynı uid ile bağlamsız çalışır. |
| ACL (`u:caddy`) | Aynı inode üzerinde olduğu için etkilenmez. Bind mount ACL'i aynen gösterir. Caddy gerçek kökte çalışır. |
| wp-cli, deploy, backup, clone, move, import | Gerçek yolu (`/srv/sites/<alan>`) kullanırlar, chroot'u görmezler. Yalnızca dizin yeniden yaratan işlemler bind mount'u etkiler (aşağıda). |
| Taşıma (`move.go`) ve silme | Mount birimi ve jail yeni yola/silmeye göre yenilenmeli. Aksi halde eski yolu gösteren bayat mount kalır. `sftpPurgeSite` ek hesaplar için bunu yapıyor; ana giriş için eklenmeli. |
| Geri yükleme / klon / içe aktarma ev dizinini silip yeniden yaratırsa | Bind mount eski (silinmiş) inode'u gösterir; SFTP oturumu boş/yanlış dizin görür. `sftpx` bunu yalnızca alt klasör bağlayarak azaltır (`sftpxResolveDir`); ev dizininin kendisi bağlanırsa risk daha yüksektir. Çözüm: yeniden yaratan her akışta mount yenileme (restart `.mount`) ya da `rbind` yerine ev dizinini hiç silmeyip içeriğini temizleme. Mevcut kod yollarını tek tek denetlemek gerekir. |
| Askıya alma (`suspend`) | Askıya alınan sitenin SFTP girişi nasıl kapatıldığı (parola kilidi) aynı kalır. Mount'un askıda tutulması gerekmez. |
| Sembolik bağlar | Chroot içinde mutlak hedefli bağlar kök değişmiş haliyle çözülür. Caddy ise gerçek kökte çözer. `-P symlink,hardlink` zaten bağ oluşturmayı engeller. Var olan bağlar chroot içinde bozuk görünür. Kullanıcıya görünür davranış değişikliği. |
| `-d /files` | Oturum bugün ev dizininde başlıyor; chroot'ta `/files` = ev dizini, yani başlangıç yeri aynı görünür. Müşterilerin `public/up.txt` gibi göreli yolları çalışır; mutlak `/srv/sites/…` yolları çalışmaz. |
| Önyükleme | Mount birimi `WantedBy=multi-user.target` ile kalıcı; sshd `ssh.service`'ten önce mount edilmesi gerekmez, ama jail'e giriş mount'tan önce yapılırsa boş görünür. `sftpx` bu sıralamaya sahip. |
| Ölçek | Site başına bir mount birimi; yüzlerce sitede `systemctl daemon-reload` süresi ve `mount` çıktısı büyür. |
| Kısıt | Chroot'ta `/dev/log` yok; `internal-sftp` günlüğü `sftpx` hesaplarında da böyle çalışır, konteyner testi geçti (gerçek sunucuda DENENMEDİ). |

Karar: uygulanabilir ve mevcut kodun yeniden kullanımıyla en düşük yeni risk. Ancak ev dizinini silen/yeniden yaratan akışlar yüzünden bayat mount riski var; gerçek sunucuda denenmeden açılmamalı.

### 2.4 Seçenek C: chroot yok, izin ve sshd sertleştirmesi

Dosya sistemi görünürlüğünü azaltan, mevcut düzeni bozmayan önlemler (ayrıntı 3. bölümde):

- `/etc/caddy/sites/*.caddy` 0640 `root:caddy`. Caddy okumaya devam eder, site kullanıcıları okuyamaz.
- `/etc/php/*/fpm/pool.d/<kimlik>.conf` 0640 root. php-fpm ana süreç root'tur, okur.
- `/proc` için `hidepid=2` (`/etc/fstab` ya da systemd `proc` mount ayarı) ve `gid=` ile gerekli servisler (örn. izleme için `bektos`).
- `/srv/sites` 0711 (liste açılmaz, bilinen ada geçilir). Caddy için ACL gerekmez, çünkü `caddy` `u:caddy:x` ACL'iyle her ev dizinine zaten ayrı geçiyor; ancak `/srv/sites` 0711 olunca Caddy "diğer" bitiyle geçebilir. Kod `/srv/sites` 0755'i varsayıyorsa test edilmeli.
- Ana giriş `Match` bloğuna `DisableForwarding yes`, `PermitUserRC no`, `PermitUserEnvironment no`, `PermitOpen none`, `MaxSessions`, `ClientAliveInterval` eklemek.
- Paylaşımlı `/tmp` için `PrivateTmp` SFTP oturumunda uygulanamaz. FPM için `PrivateTmp`'ın etkisi ayrıca değerlendirilmeli.

Bu seçenek chroot kadar yalıtım sağlamaz ama kırılma riski düşüktür.

### 2.5 Önemli sınır: SFTP chroot'u tek başına yetmez

docs/STATUS.md ve `docs/history/audit-2026-12.md` ayrıca belirtir: cron site kullanıcısıyla serbest kabuk komutu çalıştırır; Node uygulamaları ve (kullanıcı kodu çalıştıran) her WP eklentisi de aynı uid'dir. Bu yollar `/etc/caddy/sites` okuyabilir, `ln -s` oluşturabilir, `/tmp`'yi kullanabilir. Ana giriş chroot'lansa bile aynı bilgi cron/PHP (PHP için `open_basedir` ve `disable_functions` kısmen engeller) üzerinden hâlâ okunabilir. Bu yüzden önce kaynakta kapatılacak olanlar (okunabilir yapılandırma dosyaları, `hidepid`) hem SFTP hem cron yolunu birlikte kapatır; chroot ise yalnızca SFTP yolunu kapatır. Bu, öncelik sıralamasını doğrudan belirler.

## 3. Seçenekler: risk / fayda sıralaması

| # | Seçenek | Fayda | Risk | Gerçek sunucu şart mı |
|---|---|---|---|---|
| 1 | Yapılandırma dosyası izinlerini daraltma (`.caddy` 0640 root:caddy, pool 0640 root:root) | Yüksek: SFTP ve cron yolunu birlikte kapatır, bcrypt özetleri ve kiracı yapılandırması sızmaz | Düşük-orta: yanlış sahiplik Caddy'yi ya da FPM'i düşürür; `caddy validate`/reload her yazımda var | Evet (Caddy/FPM okuma doğrulaması), ama kod ve birim testi güvenle yazılır |
| 2 | `hidepid=2` | Orta: süreç komut satırı sızıntısı kapanır | Orta: izleme (`ps`, `systemd`, `monitor`) kırılabilir; gruplama ayarı gerekir | Evet |
| 3 | `Match` bloğuna ek yönergeler (`DisableForwarding`, `PermitUserRC no`, `PermitUserEnvironment no`) | Düşük-orta: derinlemesine savunma; çoğu `ForceCommand` + `PermitTTY no` ile zaten kapalı | Çok düşük; `sshd -t` ve geri alma mevcut | Hayır (birim + konteynerde `sshd -T`) |
| 4 | `/srv/sites` 0711 | Düşük: yalnızca alan adı listesini gizler | Orta: Caddy geçişini bozabilir | Evet |
| 5 | Ana giriş için jail + bind mount (Seçenek B), site başına isteğe bağlı bayrakla | Orta-yüksek (yalnızca SFTP yolu için); cron yolu açık kalır | Yüksek: bayat mount, taşıma/yeniden yaratma akışları, ölçek, bağların chroot içinde bozuk görünmesi | Evet, zorunlu |
| 6 | Ev dizinini root'a devretme (Seçenek A) | Yüksek yalıtım | Çok yüksek: ajanın çoğu akışı kırılır | Evet |
| 7 | Ana girişi tamamen kapatıp yalnızca `sftpx` ek hesaplarına yönlendirme | Yüksek | Ürün kararı; mevcut müşteri akışları değişir | Hayır (ürün) |

Öneri sırası: 3, sonra 1, sonra 2, ardından gerçek sunucu turunda 5 (varsayılan kapalı, site başına isteğe bağlı). 6 önerilmez.

## 4. Adım adım uygulama planı

### Aşama 0: Ön ölçüm (kod yok, gerçek sunucu gerekir)
Test sunucusunda site kullanıcısı olarak aşağıdakileri çalıştırıp bu belgenin 1. bölümündeki tabloyu doğrulayın ve sonucu docs/STATUS.md'ye "denendi" olarak yazın:
`ls /srv/sites`, `cat /etc/caddy/sites/*.caddy`, `cat /etc/php/*/fpm/pool.d/*.conf`, `ls -l /run/php /run/mysqld /run/bektos`, `ps aux`, `stat /srv/sites /tmp`. Bugün bu bilgiler doğrulanmış değildir.

### Aşama 1: Güvenle yapılabilenler (gerçek sunucusuz kod ve birim testi)
1. `sftpBlock`'a `DisableForwarding yes`, `PermitUserRC no`, `PermitUserEnvironment no` ekleyin (`PermitUserEnvironment` yalnızca genel bağlamda geçerli sayılabilir; `sshd -T`/`sshd -t` ile hangi yönergelerin `Match` içinde geçerli olduğunu konteynerde doğrulayın, geçersizse eklemeyin). `sftpxBlock`'a aynısını ekleyin. `sftp_test.go`/`sftpx_test.go` metin eşleşmeleri güncellenir; `sameDropIn` yeniden yazıma yol açar, `sftpReconcile` eski ayarları yeni üretime çeker (gerçek sunucuda DENENMEDİ).
2. Yeni üretilen `.caddy` dosyaları ve havuz dosyaları için mod sabitlerini ayrı bir yerde toplayın (şu an `0o644` ve dağınık: `wordpress.go:186,231`, `static.go`, `hosts.go:318`, `php.go:196`, `clone.go`, `move.go`, `catalog.go`). Birim testi (kaynak tarayan, `apt_guard_test.go` benzeri): hiçbir yerde `.caddy` ya da `pool.d` için 0644 yazılmasın. Sahiplik `root:caddy` ve `root:root` olarak ayrı bir yardımcıdan (`writeRootConf`) yapılır. Bu aşama yalnızca kodu hazırlar; etkinleştirme Aşama 3'te yapılır.
3. `hidepid` için kod yazmayın. Yalnızca `install.sh`'e opt-in bir not ve bir kontrol komutu ekleyin (örn. `mount | grep proc`); etkinleştirme gerçek sunucuda.
4. `docs/sftp.md` içindeki "ana giriş chroot'suz" ifadesine bu belgenin 1. bölümündeki gerçek sızıntı tablosunu bağlayın ve yalnızca doğrulanmış olanları "doğrulandı" olarak işaretleyin.
5. Konteyner e2e'ye yalnızca okuma kanıtı ekleyin (aşağıdaki test planı): bugünkü durum ölçülür, düzeltme yoksa betik "AÇIK" yazar; düzeltmeyi sınar hale getirilmez.

### Aşama 2: Konteyner (`bektos-test`) turu
Aşama 1'in sshd yönergelerini ve `.caddy`/havuz izin değişikliğini konteynerde koşturun, `e2e-sftp.sh`, `e2e-sftp2.sh`, `e2e-static.sh`, `e2e-php.sh`, `e2e-secsite.sh` yeniden koşulsun. Kriter: Caddy yeniden yüklenir, siteler 200 döner, FPM havuzu açılır, `ai` panelden yeniden yazılan yapılandırma yeni mod/sahiplikle çıkar.

### Aşama 3: UpCloud (gerçek sunucu) turu
1. Mevcut siteler için izin göçü: `.caddy` ve havuz dosyaları 0640 `root:caddy`/`root:root`; `caddy validate && systemctl reload caddy` ve `php-fpm<sürüm> -t && reload`. Geri alma: eski mod. Göç `update.sh` içinde değil, ajan açılışında (idempotent) yapılmalı ve hata durumunda siteyi düşürmemelidir.
2. `hidepid=2` yalnızca izleme akışları doğrulandıktan sonra.
3. Ana giriş jail'i (Seçenek B) bir bayrak (`sftp_chroot=1`, site başına, varsayılan kapalı) arkasında; tek bir test sitesiyle: etkinleştir, giriş yap, yükle, taşı, klonla, yedekten geri yükle, sil. Bayat mount testi zorunlu (aşağıda).
4. Başarılıysa varsayılan açma kararı sahibe aittir; ayrı bir sürümde.

### Seçenek B'nin kod parçaları (Aşama 3'ten önce yazılabilir, açılmaz)
- `sftpBlock` yeni bir `chroot bool` parametresi alır: `ChrootDirectory /var/lib/bektosjail/<kimlik>` + `ForceCommand internal-sftp -d /files -P symlink,hardlink`.
- Jail oluşturma/kaldırma `sftpx` yardımcılarını yeniden kullanır (`sftpxMountUnit`, `sftpxJailDir`); ana giriş için `/var/lib/bektosjail/<kimlik>` (domain değil kimlik; `sftpxLogin` önekiyle çakışma olmamalı).
- `move.go` (alan adı değişimi), silme (`sftpPurgeSite`), geri yükleme/klon/içe aktarma (ev dizinini yeniden yaratan akışlar) için mount yenileme ya da kaldırma.
- `sftpReconcile` ana giriş durumunu da uzlaştırır.

## 5. Test planı

Mevcut betikler: `test/e2e-sftp.sh` (ana giriş), `test/e2e-sftp2.sh` (ek hesaplar, 180 kontrol; konteynerde geçti), `test/e2e-symlink.sh`, `test/e2e-static.sh`, `test/e2e-php.sh`.

`e2e-sftp.sh`'e eklenecek bölümler (Aşama 1 sonrası konteynerde, Aşama 3'te UpCloud'da):

1. Okuma ölçümü: ana giriş oturumunda `sftp` ile `get /etc/caddy/sites/<başka>.caddy`, `get /etc/php/*/fpm/pool.d/<başka>.conf`, `ls /srv/sites`, `ls /srv/sites/<başka>/public`, `ls /proc`. İzin sertleştirmesi öncesi sonucu kaydedin, sonrası "izin yok" beklenir. Başka sitenin içine `ls` her zaman reddedilmeli (bugünkü iyi durum kayıt altına alınır).
2. Yazma ölçümü: `put` ile `/tmp/x`, `/etc/x`, başka site dizini. `/etc` ve başka site reddedilir, `/tmp` kabul (bilinen).
3. Soket erişimi: `ls /run/php`, bağlanma denemesi için `nc -U` yok (SFTP ile yapılamaz); bu madde cron ya da konteynerde `runuser -u <kimlik> -- sh -c 'test -r /run/php/<başka>.sock'` ile test edilir.
4. Kabuk, TTY, tünel reddi (mevcut) artı yeni yönergeler: `sshd -T -C user=<kimlik>,host=x,addr=127.0.0.1 | grep -E "disableforwarding|permituserrc"`.
5. Bağ yasağı: `ln -s` reddi (`e2e-symlink.sh` var), yeni yönergelerle regresyon.
6. Konfigürasyon izni göçü: kurulumdan sonra `stat -c '%a %U:%G' /etc/caddy/sites/*.caddy` ve havuz dosyaları; siteler `curl` ile 200; `systemctl reload caddy` ve `php-fpm -t` hatasız; site oluştur/sil/taşı/askıya al/PHP sürümü değiştir akışları sonrası mod korunuyor.
7. Chroot (Seçenek B etkinse): `pwd` → `/files` ya da `/`; `cd ..` çıkış yok; `ls /etc` boş/yok; `put` dosyasının sahibi site uid'si; `curl` ile yüklenen dosya siteden sunuluyor; ACL korunmuş (`getfacl`); site taşınınca (`move`) mount yeni yolu gösteriyor; yedekten geri yükledikten sonra (ev dizini yeniden yaratılıyorsa) SFTP hâlâ güncel içeriği görüyor (bayat mount testi); site silinince `/var/lib/bektosjail/<kimlik>`, mount birimi ve sshd bloğu kalmıyor; yeniden başlatma (konteynerde `systemctl restart`, UpCloud'da reboot) sonrası mount yerinde; mevcut `-P symlink,hardlink` yasağı chroot içinde de geçerli.
8. Regresyon: `e2e-sftp2.sh` tamamı; `e2e-backup*.sh`, `e2e-clone.sh`, `e2e-import.sh`, `e2e-wptoolkit.sh`, `e2e-hookdeploy.sh` (deploy), çünkü yapılandırma izni ve (B etkinse) mount etkilenir.

Birim testleri: `sftp_test.go` (`sftpBlock` metni, `sftpReconcile`), kaynak tarayan izin testi (yeni `.caddy`/`pool.d` 0644 yazılmasın), mutasyon denemesi (düzeltme geri alınınca test düşmeli, mevcut kalıpla).

## 6. Şimdi güvenle yapılabilecekler (gerçek sunucu döngüsü olmadan)

- Bu belge ve `docs/sftp.md`'ye açıkça "doğrulanmamış sızıntı tablosu" bağlantısı.
- `sftpBlock`/`sftpxBlock`'a yalnızca konteynerde `sshd -t` ile geçerliliği doğrulanan ek yönergeler (`DisableForwarding yes`; diğerleri geçerli olduğu doğrulanırsa). `sshd -t` ve geri alma korunduğu için sunucuyu kilitleme riski düşüktür, ama bu da gerçek sunucuda DENENMEDİ olarak işaretlenmelidir.
- Mod sabitlerini toplayan yardımcı ve kaynak tarayan test (davranışı değiştirmeden, yalnızca mevcut 0644'leri tek yerde toplayarak). Yeni modu etkinleştirmeyin: Caddy/FPM okumasını gerçek sunucuda görmeden `.caddy` dosyalarını 0640 yapmak tüm siteleri düşürebilir.
- Konteyner e2e'ye yalnızca ölçüm (okuma) adımları ekleme.
- Jail kod parçalarını (Seçenek B) bayrağın arkasında, varsayılan kapalı yazma; etkinleştirmeden.

Şimdi yapılmaması gerekenler: `hidepid`, `/srv/sites` 0711, `.caddy`/havuz modlarını fiilen 0640 yapmak, ev dizinini root'a devretmek, chroot'u varsayılan açmak. Hepsi gerçek sunucuda doğrulama ister.

## 7. Dürüstlük notu

- Bölüm 1 koddan ve standart Linux varsayılanlarından çıkarılmıştır; hiçbir madde canlı bir sunucuda ölçülmemiştir.
- Chroot mekanizması (bind mount jail) yalnızca konteynerde ek hesaplar için denenmiştir; ana kullanıcıya uygulanması, ev dizinini yeniden yaratan akışlarla etkileşimi, taşıma ve ölçek davranışı hiç denenmemiştir.
- Cron, Node ve PHP kullanıcı kodu aynı uid'yle çalıştığı için SFTP chroot'u tek başına dosya sistemi görünürlüğünü kapatmaz. Gerçek yalıtım için ayrı bir katman (kullanıcı başına systemd sandbox, `ProtectSystem`/`InaccessiblePaths`, ayrıcalıksız Caddy) gerekir; bu ayrı ve daha büyük bir işdir.
