# Zamanlı görevler: erişimi daraltma planı

Bu belge bir **plandır**; hiçbir şey uygulanmadı ve gerçek sunucuda denenmedi. Aşağıdaki "bugün" bölümü kod okunarak yazıldı, "tasarım" bölümü ise denenmemiş önerilerdir. Kaynaklar: `internal/agent/cron.go` (`cronFile`), `internal/agent/node.go` (`appUnit`), [cron.md](cron.md), [sftp-hardening-plan.md](sftp-hardening-plan.md).

## 1. Bugün ne oluyor

`cronFile` her görev için `/etc/cron.d/bektos-<kimlik>` dosyasına şu satırı yazar:

```
<zamanlama> <site kullanıcısı> cd <klasör> && ( <komut> ) >> <klasör>/cron.log 2>&1
```

- Komut **site kullanıcısıyla** ve `SHELL=/bin/sh` ile çalışır; root değildir ve başka sitenin kullanıcısı değildir. Bu iyi taraf.
- Ama süreç **hiçbir kısıt altında değildir**: dosya sistemi, `/tmp`, `/proc`, ağ ve tüm çekirdek arayüzleri sıradan bir oturum kullanıcısı gibi açıktır.
- Aynı site kullanıcısı PHP-FPM'de `open_basedir` ve `disable_functions` ile sınırlıdır; cron'daki `php` (CLI) ve kabuk ise bu sınırların **dışındadır**. Yani cron, web üzerinden çalışan koddan daha geniş yetkidir.
- Node uygulamaları bunun tersine zaten sandbox'lı systemd birimiyle çalışır (`appUnit`: `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=strict`, `ReadWritePaths=<site>`, bellek/CPU/görev limiti). Cron için böyle bir sınır yok.

### Neyi okuyabilir (kod okunarak; sunucuda ölçülmedi)

[sftp-hardening-plan.md](sftp-hardening-plan.md) §1.1'deki liste cron için de geçerli: `/srv/sites` alan adı listesi, `/etc/caddy/sites` içindeki herkesçe okunabilen dosyalar (v0.1.0 güncellemesine göre artık 0640 root:caddy; [sftp-hardening-plan.md](sftp-hardening-plan.md) başındaki nota bakın), `/etc/passwd`, tüm süreçlerin komut satırı (`hidepid` yok), `/tmp` paylaşımı. Başka sitenin klasörü 0750 ve başka uid olduğu için okunamaz.

### Neyi yapabilir

- Ağa serbestçe çıkabilir (veri sızdırma, tarama, spam). Bu bu planın kapsamı dışındadır: [güvenlik duvarında](firewall.md) çıkış kuralı ayrı iş.
- Site klasörünün **dışına yazabilir** (`/tmp`, `/var/tmp`, `/dev/shm`): paylaşılan alanı doldurabilir.
- Sınırsız CPU, bellek ve süreç kullanabilir. Bir döngü ya da çatal bombası tüm sunucuyu etkiler. Görevler ayrıca bir önceki çalışmayı beklemediği için üst üste binebilir ([cron.md](cron.md) "Sınırlar").

## 2. Hedef

Cron görevi, site kullanıcısının **web üzerinden** yapabildiğinden fazlasını yapamasın ve diğer kiracıları ve sunucuyu etkileyemesin. Amaç tam yalıtım değil, Node birimiyle aynı düzeyde bir sınır:

- yazma yalnızca site klasörüne (ve gerekiyorsa kendine ait geçici alana),
- `/tmp` her görev için özel,
- yeni yetki kazanamaz,
- bellek, CPU ve görev sayısı sınırlı,
- sunucunun yapılandırma ve süreç bilgisi görünmez.

## 3. Tasarım seçenekleri

### A. `cron.d` satırı `systemd-run` ile sarılır (önerilen başlangıç)

`cron.d` zamanlayıcı olarak kalır, satırın kullanıcısı **root** olur ve komut geçici bir birimde çalışır:

```
<zamanlama> root systemd-run --quiet --wait --collect --pipe \
    -p User=<kimlik> -p Group=<kimlik> -p WorkingDirectory=<klasör> -p Environment=HOME=<klasör> \
    -p NoNewPrivileges=true -p PrivateTmp=true -p ProtectSystem=strict -p ReadWritePaths=<klasör> \
    -p ProtectKernelTunables=true -p ProtectControlGroups=true -p ProtectProc=invisible -p ProcSubset=pid \
    -p MemoryMax=1G -p CPUQuota=100% -p TasksMax=512 -p RuntimeMaxSec=3600 \
    /bin/sh -c '<komut>' >> <klasör>/cron.log 2>&1
```

- Artı: zamanlama ve doğrulama hattı (`ValidateSchedule`, `ValidateCronCommand`, `cron.d` yeniden üretimi) değişmez; yalnızca satır biçimi değişir. `ProtectProc=invisible` başkalarının süreçlerini gizler (`hidepid` yerine). `RuntimeMaxSec` sonsuz döngüyü keser.
- Eksi: satır artık **root olarak** çalışır; komutun kabuk ve `systemd-run` argümanlarına **güvenli** geçirilmesi şart (tırnaklama hatası = root'ta komut enjeksiyonu). Bu yüzden komut satırda değil, kök sahipli bir dosyada tutulup `sh <dosya>` ile çalıştırılması daha güvenli (aşağıda "açık sorular").
- `cron.log` root tarafından açılacağı için sembolik bağ saldırısı riski vardır ([cron.go](../internal/agent/cron.go) `cronTrimLog` bunu bugün site kullanıcısıyla çözüyor). Günlük de birimin içinde yazılmalı ya da `journald`'a gitmeli.

### B. Her görev için ayrı systemd birimi ve zamanlayıcı

`cron.d` yerine `bektos-cron-<kimlik>-<görev>.service` ve `.timer`. En temiz sınır ve günlük (`journalctl`), ama cron ifadesi `OnCalendar` ile birebir eşleşmez (gün/ay ve haftanın günü birleşimi cron'da "veya", `OnCalendar`'da "ve"), bu yüzden çeviri hataları görev zamanlamasını sessizce değiştirir. Daha büyük ve riskli.

### C. `cron.d` kalır, sınır `bwrap`/`unshare` ile

Site kullanıcısıyla çalışan satır içinde kullanıcı alanı yalıtımı. Ubuntu 24.04'te yetkisiz kullanıcı alanları AppArmor ile kısıtlı olduğundan güvenilir değil. Önerilmez.

**Öneri:** A, çünkü Node birimiyle aynı yöntemi (systemd sınırları) kullanır, zamanlama hattına dokunmaz. B ancak A sınırları yetmezse düşünülür.

## 4. Açık sorular (uygulamadan önce cevaplanmalı)

1. **Komutu nasıl geçirmeli?** Satıra gömmek yerine `/var/lib/bektos/cron/run/<kimlik>-<görev>.sh` (root 0600, içeriğini ajan yazar) ve satırda yalnızca `sh <dosya>` olması, tırnaklama sorununu ortadan kaldırır. Hangisi seçilirse seçilsin enjeksiyon testi (`'`, `"`, `$()`, `;`, `%`, satır sonu) zorunlu.
2. **WordPress görevi** (`wp cron event run --due-now`) ve kullanıcı komutları `ProtectSystem=strict` altında çalışır mı? `wp`, `php`, `composer`, `node`, `npm` `/usr` altında okunur; ama WP-CLI önbelleği, Composer önbelleği ve `npm` önbelleği `HOME` altına yazar. `HOME` site klasörüne işaret etmeli (Node birimindeki gibi) ve yazma izni `ReadWritePaths` içinde olmalı. **Denenmedi.**
3. **MariaDB bağlantısı**: WordPress `localhost` soketi (`/run/mysqld/mysqld.sock`) kullanır. `ProtectSystem=strict` `/run` okumayı engellemez ama soketin erişilebilir kaldığı doğrulanmalı.
4. **`ProtectProc=invisible` ve `ProcSubset=pid`**: bazı araçlar `/proc` altında başka dosyalar ister. Hangi komutların bozulduğu ölçülmeli. Bu ayarlar zorunlu değilse bırakılabilir.
5. **`PrivateTmp=true`** görevin `flock -n /tmp/kilit` önerisini ([cron.md](cron.md)) bozar: her çalışmada `/tmp` yenidir ve kilit paylaşılmaz. Belgede kilit önerisi site klasörüne taşınmalı (`flock -n ~/kilit`).
6. **Mevcut görevler**: güncellemeden sonra `cron.d` dosyaları yeniden yazılmalı (bir kerelik geçiş). Askıya alınmış sitelerde dosya zaten yoktur ([askiya-alma.md](askiya-alma.md)); devam ettirmede doğru biçimle yazılmalı.
7. **Geri dönüş**: yeni biçim bozulursa görevler sessizce çalışmaz. Çıkış kodu ve başlatma hatası `cron.log`'a düşmeli; gerçek sunucuda "görev gerçekten çalıştı" kontrolü (log satırı) test içinde olmalı.

## 5. Uygulama sırası ve doğrulama (öneri)

1. Birim testi: `cronFile` yeni biçimi üretir; tüm zararlı komut örnekleri satıra **hiçbir zaman** kabuk komutu olarak karışmaz (`cron_test.go` genişletilir).
2. Gerçek sunucuda (Ubuntu 24.04): WordPress sitesi + Node sitesi + özel görev. Her biri için: görev çalışıyor mu, `cron.log` doluyor mu, site klasörü dışına yazma reddediliyor mu, `/tmp` özel mi, başka sürecin komut satırı görünüyor mu, bellek sınırı aşılınca görev öldürülüyor mu, `wp cron event run` ve `composer`/`npm` çalışıyor mu.
3. Ancak ondan sonra `SECURITY.md` ve `STATUS.md` güncellenir. Debian ve arm64 ayrıca "denenmedi" kalır.

## 6. Kapsam dışı

- Ağ çıkışını sınırlamak (güvenlik duvarında ayrı iş).
- PHP-FPM, SFTP ve Node'un yalıtımı (ayrı belgeler).
- Diğer kiracının süreçlerinden tam gizlenme: `hidepid` sunucu geneli bir ayardır ve bu planın dışındadır.
