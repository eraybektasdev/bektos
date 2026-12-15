# Ağ çıkışını sınırlama planı (site kullanıcıları)

Bu belge bir **plandır**; hiçbir şey uygulanmadı ve sunucuda denenmedi. "Bugün" bölümü kod okunarak yazıldı, "tasarım" bölümü denenmemiş önerilerdir. Kaynaklar: `internal/agent/firewall.go` (`renderRuleset`), `node.go`, `apps.go`, `catalog.go`, `maillocal.go`, [firewall.md](firewall.md), [cron-hardening-plan.md](cron-hardening-plan.md), [sftp-hardening-plan.md](sftp-hardening-plan.md).

## 1. Bugün ne oluyor

- Güvenlik duvarı yalnızca **gelen** trafiği ele alır: `inet bektos` tablosunda tek zincir `input` (`type filter hook input`). `output` zinciri yoktur. Katı mod bile çıkışa dokunmaz.
- Her site kendi sistem kullanıcısıyla çalışır (`useradd --create-home`, ortak grup yok, kullanıcılar 1000+ aralığında rastgele). PHP-FPM çalışanları, Node birimleri ve cron görevleri (artık sandbox'ta) bu kullanıcıyla ağa çıkabilir.
- Dolayısıyla bir site kullanıcısının koyduğu kod (ele geçirilmiş bir eklenti, kötü niyetli müşteri) şunları yapabilir:

| Hedef | Neden önemli |
|---|---|
| Dış dünyaya, her porta | Spam (25/465/587), tarama, DDoS, veri sızdırma, kripto madenciliği havuzu; IP itibarı ve sağlayıcı şikâyeti |
| `127.0.0.1:<port>` üzerindeki **başka sitelerin uygulamaları** | Node ve katalog (Docker) uygulamaları loopback'te kimlik doğrulamasız yayımlanır (`reverse_proxy 127.0.0.1:<port>`); başka kiracı doğrudan bağlanıp Caddy'nin sunduğu kapıyı (basic auth, WAF) atlayabilir |
| `127.0.0.1:8443` (panel) | Panel yalnızca oturum çerezi/parola ile korunur, ama kiracı koduna açık bir giriş yüzeyi (parola deneme, hata yüzeyi) |
| `127.0.0.1:6379` (Redis, ortak) | Hesap başına ACL var; ACL'e güvenir, ağ katmanında ayrıca kapalı değil |
| `127.0.0.1:3306` (MariaDB TCP) | Hesap başına parola var; yine ağ katmanında kapalı değil |
| Özel ağlar, sağlayıcının iç hizmetleri, `169.254.169.254` (bulut meta veri) | Sağlayıcının iç ağı ve meta veri hizmeti (bazı sağlayıcılarda sunucu yapılandırması/anahtar bilgisi). UpCloud'da erişilebilirliği **doğrulanmadı** |
| Aynı alt ağdaki diğer sunucular | Yanal hareket |

(Bilinen ve belgelenmiş iyi taraf: SFTP girişinin tüneli yok, [sftp.md](sftp.md); panelin kendi giden istekleri ayrı olarak özel adreslere karşı korunur, [notifications.md](notifications.md). Bu plan **site kullanıcılarının** çıkışıdır.)

## 2. Hedef

Meşru işleri bozmadan, en yüksek değerli üç şeyi kapatmak:

1. **Loopback'te başka kiracıya erişimi** kesmek (en büyük gerçek açık: kimlik doğrulamasız uygulamalar).
2. **Spam portlarını** (25/465/587) site kullanıcılarına kapatmak. Posta, panelin kendi gönderim hattından (`bektos-sendmail` sarmalayıcısı → yerel MTA, ayrıca bkz. [mail.md](mail.md)) gider; siteler doğrudan SMTP'ye çıkmak zorunda olmamalı.
3. **Özel ağlara ve meta veri adresine** çıkışı kesmek.

Tam bir "yalnızca izin listesi" (yalnız belirli alan adları) hedef **değildir**: WordPress güncellemeleri, eklenti lisansları, ödeme sağlayıcıları, CDN'ler alan adıyla anılır ama IP'leri sürekli değişir; nftables IP/port ile çalışır, alan adıyla değil. Alan adı bazlı izin listesi için ayrı bir vekil (proxy) gerekir; bu kapsam dışıdır (bkz. 6).

## 3. Tasarım seçenekleri

### A. nftables `output` zinciri, `meta skuid` ile (önerilen)

`inet bektos` tablosuna bir `output` zinciri eklenir (`type filter hook output priority -10`) ve yalnızca **site kullanıcılarından** çıkan paketlere kural uygulanır:

```
set site_uids { type uid; elements = { 1001, 1002, ... } }   # nft "meta skuid" kümesi; ajan günceller
chain output {
    type filter hook output priority -10; policy accept;
    meta skuid != @site_uids accept                 # root, caddy, bektos, mysql, sistem: dokunulmaz
    ct state established,related accept
    # 1) loopback: yalnızca gerçekten gereken hizmetler (aşağıda "açık sorular")
    oif lo tcp dport { 3306, 6379 } accept
    oif lo udp dport 53 accept
    oif lo drop                                     # başka kiracı uygulamaları, panel, vb.
    # 2) özel ağlar, bağlantı-yerel, meta veri
    ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 100.64.0.0/10 } drop
    ip6 daddr { fc00::/7, fe80::/10 } drop
    # 3) spam
    tcp dport { 25, 465, 587 } drop
}
```

- Artı: tüm site yollarını (PHP-FPM, Node, cron) tek yerde ve aynı biçimde kapsar. Mevcut tablo, onay ve geri alma düzeniyle ([firewall.md](firewall.md), 90 saniyelik onay) aynı yerde yaşar. Yalnızca `skuid` kümesindeki kullanıcılar etkilenir, yönetici kendini kilitleyemez.
- Eksi: `site_uids` kümesinin her site oluşturma, silme, klonlama ve taşıma ile **tutarlı** kalması gerekir. Küme bayat kalırsa yeni site korumasız çalışır (güvensiz yöne hata). Çözüm: ajan açılışında ve her site işleminden sonra `/etc/passwd`'den (ev dizini `/srv/sites/*`) yeniden üretir; ek olarak testte "site oluştur → kümede mi" denetimi.
- Eksi: loopback'te "yalnızca 3306/6379" kuralı, sitenin **kendi** Node portuna (örneğin sağlık denetimi için) bağlanmasını da keser. Node birimleri kendi portlarına dışarıdan bağlanmaz; ama bazı uygulamalar kendi içinde `localhost:<port>` çağırır. Bu, açık sorularda.

### B. systemd `IPAddressDeny=` / `IPAddressAllow=` birim başına

Node ve cron birimlerine uygulanır, çekirdek ayarlarına dokunmaz. **PHP-FPM'i kapsamaz** (FPM havuzları ortak ana süreçten, kök olarak çatallanır; birim ayarı tek tek site için verilemez). WordPress en büyük yüzey olduğundan tek başına yetersiz. A'yı tamamlayıcı olarak düşünülebilir, ama gerek yok.

### C. Ağ ad alanı / siteye özel `PrivateNetwork`

En sağlam yalıtım ama FPM ve Node için büyük mimari değişiklik. Önerilmez.

**Öneri:** A. Üç kural grubu ayrı ayrı açılıp kapatılabilir ve her biri ayrı denenir.

## 4. Açık sorular (uygulamadan önce cevaplanmalı)

1. **Loopback'te hangi hizmetler gerçekten gerekli?** MariaDB (WordPress `localhost` ile Unix soketi kullanır; TCP gerekmez olabilir), Redis (TCP 6379, WP Redis eklentisi), sistem çözücü `127.0.0.53:53`. `skip-networking` ya da Unix soketine geçilirse 3306 kuralı gerekmez. Gerçek sunucuda `ss -ltnp` ve bir WordPress + Redis + Node denemesiyle çıkarılmalı. **Denenmedi.**
2. **Siteler kendi Node portlarına bağlanıyor mu?** (SSR çağrıları, `fetch('http://localhost:3000/api')`.) Bu kuralla kırılırsa, ya sitenin kendi portu için kullanıcı başına istisna (`meta skuid <uid> tcp dport <port> accept`), ya da loopback kuralı kapsam dışı bırakılır.
3. **Docker katalog uygulamaları** konteynerde çalışır; trafiği `forward` zincirinden geçer, ana makinedeki site kullanıcısı değildir ve `skuid` kuralı onları kapsamaz. Bu uygulamaların kendi ağ kuralı ayrı bir iş.
4. **Meta veri adresi** (`169.254.169.254`) UpCloud'da var mı ve site kullanıcıları erişebiliyor mu? Gerçek sunucuda `curl` ile denenmeli; varsa bulgunun önemi yükselir.
5. **Posta** (koddan okundu, denenmedi): `bektos-sendmail` sarmalayıcısı gerçek `/usr/sbin/sendmail`i çalıştırır; Postfix postayı `smtpd`yi atlayıp yerel `pickup` ile alır (`maillocal.go`). Yani site kullanıcısı posta için ağa **çıkmaz**; 25/465/587 kuralı yerel gönderimi kırmamalı. Kırabilecek tek durum, sitenin kendi kodunun doğrudan harici SMTP'ye bağlanmasıdır (ör. bir eklenti Mailgun/SendGrid 587'ye bağlanıyorsa). Bu **kasıtlı** olarak engellenir ama müşteri açısından kırıcı olabilir; bu yüzden spam portları grubu ayrı bir anahtar olmalı ve belge "eklentinizin SMTP'si kırılır, sunucunun gönderim hattını kullanın" demeli. Not: aynı sarmalayıcı `NoNewPrivileges` altında (cron) denenmedi, bkz. [cron.md](cron.md).
6. **IPv6**: tablo `inet`, yani ikisini de kapsar; ama IPv6 özel aralıkları ve `::1` ayrıca denenmeli.
7. **Cron ve `wp-cli`**: `wp core update`, eklenti kurulumu 443'e çıkar; engellenmez. Doğrulanmalı.
8. **Mevcut katı mod ile etkileşim**: `input` zincirindeki `udp sport 53 accept` gibi DNS kuralları, yeni `output` zinciriyle çelişmemeli; yeni zincir yalnızca site uid'lerine uyguladığı için sistem DNS'i etkilenmez.
9. **UI**: üç grup için açık/kapalı anahtar, varsayılan **kapalı**; belge ve arayüz metinleri Türkçe, `en.json` karşılığı gerekir. "Kuru deneme" (yalnızca `counter log`) kipi: kuralları uygulamadan önce neyin düşeceğini sayar (günlükte `bektos-egress:` öneki), böylece meşru bir trafik varsa kullanıcı kuralı açmadan görür.

## 4b. Uygulama durumu (ölçüm kipi, adım 1)

Ölçüm kipi uygulandı ve Ubuntu 24.04'te `test/e2e-egress-measure.sh` ile denendi (0 başarısız): [firewall.md](firewall.md). Bu, 4. soruyu cevapladı: **UpCloud meta veri hizmeti site kullanıcısından erişilebilir** (`/metadata/v1/` açıldı; içinde `public_keys`, `network/`, `storage/` var; kullanıcı verisi alanı bakılmadı). Düşüren filtre ve gerçek iş yükünde (WordPress + Redis + Node + cron) ölçüm henüz yapılmadı; 1-3. sorular açık.

Meta veri engeli de uygulandı (ayrı anahtar, `169.254.0.0/16` + `fd00:ec2::254`, yalnızca site uid'leri, `reject`): [firewall.md](firewall.md). Özel ağ aralıkları bilerek **engellenmedi**: meşru özel ağ veritabanı/Redis bağlantılarını bozabilir; önce gerçek iş yükünde ölçülmeli. Yerel port (kiracılar arası) filtresi de henüz yok.

## 4c. Gerçek iş yükü ölçümü (2026-12-15, Ubuntu 24.04, `test/e2e-egress-workload.sh`)

Bir WordPress sitesi (Redis nesne önbelleği açık, dakikalık cron görevi sandbox içinde), bir Node sitesi (heroku örnek uygulaması) ve bir statik site; yaklaşık 4 dakika HTTPS trafiği, `wp-cli` (güncelleme denetimi, eklenti/tema kurma ve güncelleme, `wp_mail`), sitenin kendi kendine istekleri. Ölçüm kipi açık, günlükte gönderen uid ile. Ne kadar kısa ve küçük bir iş yükü olduğu not edilmeli; aşağıdakiler **bu iş yükünde** görülenlerdir.

| Sınıf | Sayı | Kim, nereye |
|---|---|---|
| `egr_private` (özel ağ, meta veri) | 0 | hiç |
| `egr_smtp` (25/465/587) | 0 | hiç; `wp_mail` yerel `sendmail` yoluyla gitti, ağa çıkmadı |
| `egr_lo_db` | 79 | WordPress → `127.0.0.1:6379` (Redis nesne önbelleği). MariaDB TCP hiç kullanılmadı (WordPress Unix soketiyle bağlanıyor) |
| `egr_lo_dns` | 21 | WordPress → yerel DNS çözücü |
| `egr_lo_other` | 4 | WordPress → **kendi sitesi**, `::1:443` / `::1:80` (sitenin kendine HTTP isteği: Site Health, REST, zamanlayıcı) |

Ek elle denemeler (site kullanıcısı olarak):
- **Kendi sitesine genel IP üzerinden** (gerçek alan adı gibi) `curl`: HTTP 200 ve günlükte `OUT=lo SRC=<genel IP> DST=<genel IP> DPT=443`. Yani sunucunun kendi adresine giden bağlantı da `lo` arayüzünden çıkar; "yerel bağlantıyı yasakla" kuralı WordPress'in kendine isteklerini kırar.
- **Başka kiracının Node uygulamasına** `127.0.0.1:20000`: HTTP 200 (kimlik doğrulaması yok). **Panele** `127.0.0.1:8443`: HTTP 200. Kiracılar arası erişimin bugün açık olduğu kanıtlandı.

Sonuçlar (1-3. sorular):
1. Loopback'te gereken hizmetler: Redis (6379) ve DNS kesin; sitenin kendi 80/443'ü (kendine istek) kesin; MariaDB TCP bu iş yükünde gerekmedi (yine de uzak bir bağlantı kütüphanesi `127.0.0.1:3306` kullanabilir, izin verilmeli).
2. Siteler kendi Node portlarına bağlanıyor mu: bu denemede **ölçülmedi** (örnek uygulama kendine istek yapmıyor). Sunucu tarafı render eden gerçek bir Next.js uygulamasıyla ayrıca denenmeli.
3. Meta veri/özel ağ: bu iş yükünde hiç görülmedi; meta veri engeli güvenli görünüyor, özel ağ filtresi için kanıt yok (iş yükü özel ağa hiç gitmedi, bu "güvenli" demek değil).

**Uygulandı** ("Yerel bağlantıları sınırla", bkz. [firewall.md](firewall.md)): aşağıdaki tasarım birebir yapıldı; ek olarak sitenin kendi portu `uid . port` kümesiyle (Caddy vhost'undan okunur) ve "ek izinli port" listesiyle serbest bırakıldı, sınır ölçümle birlikte açılabilir. Ubuntu 24.04'te `test/e2e-egress-isolation.sh` ile denendi.

**Tasarıma etkisi (uygulamadan önceki gerekçe):** loopback'te genel yasak yerine **hedef port temelli** bir kural uygun: site kullanıcıları için `oif lo` + `tcp dport` değerleri 80, 443, 3306, 6379, 53 serbest; panel portu (8443) ve Node/katalog uygulama portu aralığı reddedilir; bir sitenin **kendi** uygulama portu için uid başına istisna. Bu, WordPress'in kendine isteklerini ve Redis'i bozmaz, kiracılar arası ve panele erişimi keser. Hâlâ yapılmadı; uygulamadan önce gerçek Next.js (SSR) ve katalog uygulamasıyla ölçülmeli.

## 5. Uygulama sırası ve doğrulama (öneri)

1. **Ölçüm kipi önce.** `site_uids` kümesi + `output` zincirinde yalnızca `counter log prefix "bektos-egress "` kuralları (düşürme yok). Gerçek sunucuda WordPress, Redis, Node ve cron ile bir gün çalıştırıp neyin eşleştiğine bakılır. Bu, açık soruların çoğunu **ölçerek** kapatır.
2. Kümenin tutarlılığı: birim testi (site oluştur/sil/klonla/taşı sonrası küme), gerçek sunucuda `nft list set inet bektos site_uids`.
3. Kural grupları tek tek: önce özel ağlar + meta veri (en az riskli), sonra spam portları, en son loopback.
4. Her grup için gerçek sunucuda **olumlu ve olumsuz** denemeler: kiracı A'nın kodu kiracı B'nin Node portuna bağlanamaz; site `wp core update` yapabilir; `smtp 587` reddedilir; yönetici SSH'si ve panel etkilenmez.
5. Yalnızca bundan sonra `SECURITY.md` ve `STATUS.md` güncellenir. Debian ve arm64 ayrıca "denenmedi" kalır.

## 6. Kapsam dışı

- Alan adı bazlı izin listesi (vekil gerekir).
- Konteynerli katalog uygulamalarının ağ yalıtımı (`forward` zinciri).
- Gelen trafik (katı mod, mevcut).
- Hız sınırlama / bant genişliği.
