# Güvenlik duvarı ve fail2ban

Panelde **Güvenlik duvarı** sayfası. Kurallar yalnızca kendi nftables tablosuna (`inet bektos`) yazılır; sunucudaki başka kurallara dokunulmaz.

## Katı mod
Açıkken dışarıdan yalnızca şu portlar açıktır, gerisi düşürülür:
- SSH (sshd'nin dinlediği portlar), 80/443 (TCP+UDP, HTTP/3), panel doğrudan dışarı açıksa panel portu — bunlar hiçbir zaman kapatılamaz.
- Sizin eklediğiniz ek portlar.

**Onay mekanizması:** katı mod değişikliği 90 saniyelik bir geri alma zamanlayıcısıyla uygulanır. Sayfa bağlantınız kesilmediyse "Onayla"ya basın; basmazsanız (ya da bağlantınız koptuysa) önceki ayara kendiliğinden dönülür. Kalıcılık için `bektos-firewall.service` kuralları açılışta yükler.

## Engellenen adresler
IP ya da CIDR aralığı. Katı mod kapalıyken de çalışır. Bağlandığınız adres engellenemez.

## fail2ban
Kuruluysa jail listesi, elle ban/unban görünür. **WordPress giriş koruması:** siteler Caddy erişim günlüğü tutar (`/var/log/caddy`), `wp-login.php`'ye 10 dakikada 8 başarısız deneme 1 saat engellenir. Yeni siteler/klonlar otomatik dahil edilir.

## Çıkış ölçümü
Site kullanıcılarının (PHP, Node, cron) sunucudan **dışarı** çıkan trafiğini yalnızca sayar ve günlüğe yazar; hiçbir şeyi engellemez, onay süresi istemez. Varsayılan kapalı. Sayılanlar: başka yerel porta bağlantı (diğer siteler, panel), yerel veritabanı/Redis, yerel DNS, özel ağlar ve meta veri adresi (`169.254.169.254`), e-posta portları (25/465/587). Sayaçlar sayfada görünür; hangi kullanıcının hangi porta bağlandığı kernel günlüğünde: `journalctl -k | grep bektos-egress` (saniyede en fazla 10 satır). Yeni bir site en geç bir dakika içinde ölçülür. Amaç, [docs/egress-plan.md](egress-plan.md)'deki düşüren filtreyi açmadan önce meşru trafiği görmektir. Günlük satırları gönderen uid'i de içerir (`UID=`). Gerçek sunucuda ilk denemede UpCloud meta veri hizmetine site kullanıcısının erişebildiği görüldü.

### Meta veri adresini engelle
Ayrı bir anahtar (varsayılan kapalı). Açıkken yalnızca **site kullanıcılarının** `169.254.0.0/16` (bulut sağlayıcısının sunucu bilgisi hizmeti, ör. `169.254.169.254`) ve `fd00:ec2::254` adreslerine bağlantıları reddedilir (hızlı hata, zaman aşımı beklenmez). Root, Caddy, panel ve yönetici etkilenmez; onay süresi istemez. Ölçüm kipiyle birlikte de kullanılabilir. Sitelerin bu adrese gitmesi gerekmez; ancak bazı sağlayıcı ajanlarına dayanan özel bir uygulamanız varsa önce ölçüm kipiyle bakın. Özel ağ aralıkları (10/8, 172.16/12, 192.168/16) **engellenmez**: sitelerin özel ağdaki bir veritabanına bağlanması meşrudur; önce ölçülmelidir.

### Yerel bağlantıları sınırla (siteler arası yalıtım)
Ayrı bir anahtar (varsayılan kapalı). Site kodu (PHP, Node, cron) bu sunucudaki yerel hizmetlere yalnızca şuralara bağlanabilir: web (80/443, sitenin kendi kendine isteği dahil), DNS (53), MariaDB (3306), Redis (6379), **kendi uygulama portu** (Node/Next.js sitesinin kendi `127.0.0.1:<port>`'u) ve "Ek izinli yerel portlar" listesindekiler. Diğer her bağlantı (başka sitenin uygulaması, panel `8443`, katalog uygulamalarının yerel portları, Caddy yönetim API'si) hızlıca reddedilir, sayılır ve `bektos-egress lo-block` önekiyle günlüğe yazılır. Root, Caddy ve panel etkilenmez; onay süresi istemez. Önce "Çıkış ölçümü"nü açıp sitelerinizin yerel porta ihtiyaç duyup duymadığına bakmanız önerilir (ör. bir uygulama kendi yan hizmetine `localhost:9200` ile bağlanıyorsa o port "ek izinli" listesine eklenmelidir).
Gerçek uygulamalarla denendi (Ubuntu 24.04): Next.js, Nextcloud, Matomo, Laravel ve Docker uygulama mağazasının beş uygulaması sınır açıkken çalıştı, hiçbir meşru bağlantı engellenmedi. Docker uygulamaları root (docker-proxy) üzerinden yayınlandığı için sınırdan etkilenmez; yalnız site kullanıcılarının onlara bağlanması kapanır.
Sınırlar: site uid'leri ve kendi portları ajan tarafından 20 saniyede bir yenilenir; yeni bir Node sitesinin kendi kendine bağlantısı ilk saniyelerde reddedilebilir. Kendi portu Caddy vhost'unun `reverse_proxy 127.0.0.1:<port>` satırından okunur.

## Güvenlik ve sınırlar
- Değişiklikler yalnızca tarayıcı oturumuyla yapılır; API token'ı (AI ajan) durumu okuyabilir (`get_firewall_status`) ama değiştiremez.
- Bulut sağlayıcınızın kendi güvenlik duvarı ayrıdır ve bundan önce çalışır.
- Test yalnızca konteynerde yapılmıştır, gerçek VPS'te yapılmamıştır.
