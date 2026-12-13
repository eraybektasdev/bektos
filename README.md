# bektOS — ücretsiz, modern, AI-uyumlu hosting paneli

Durum: **geliştirme sürümü, henüz yayınlanmış sürüm yok** (`paneld -version` derlemedeki sürümü yazar). Panel API + arayüz ve root `panel-agent` (gerçek sağlayıcı) birlikte çalışır; `make run` ise ajan olmadan **dry-run** başlatır (sunucuda hiçbir şey değişmez). Gerçek sunucuda doğrulama durumu için `docs/DURUM.md`'ye bakın; değişiklik geçmişi `CHANGELOG.md`.

```bash
make build   # UI + Go binary → bin/paneld
make test
make run     # http://127.0.0.1:8443
```

Mimari özeti aşağıda; güncel durum ve doğrulama matrisi: [docs/DURUM.md](docs/DURUM.md).

## Gerçek sunucuya kurulum (Ubuntu 24.04 / Debian 12, temiz VPS)
```bash
make build
scp -r bin/linux install kullanici@SUNUCU:~/bektos/
ssh kullanici@SUNUCU 'cd ~/bektos && sudo bash install/install.sh ./linux'
```
Mimari: `paneld` (yetkisiz kullanıcı, API+UI) → unix socket → `panel-agent` (root, yalnızca tipli işlemler). WordPress: site başına Unix kullanıcısı, PHP-FPM havuzu (open_basedir), MariaDB kullanıcısı, Caddy + otomatik SSL, wp-cli.
**Uyarı:** Gerçek VPS'lerde (UpCloud) Ubuntu 24.04, Debian 12 ve Ubuntu 22.04 üzerinde kurulum ve e2e paketleri denendi (ayrıntı `docs/DURUM.md`); gerçek alan adıyla Let's Encrypt çalıştı. Henüz denenmeyenler: giden e-posta teslimi (SPF/DKIM/PTR), Cloudflare DNS, Docker uygulama mağazası, arm64. Üretimde kullanmadan önce bir test VPS'inde deneyin.

## Güvenlik taraması ve bektoswp
WordPress siteleri panelden taranır (zafiyetli eklenti/tema, değiştirilmiş çekirdek dosyası, yüklemelerde PHP dosyası). Zafiyet verisi bizim ücretsiz veritabanımız **bektoswp**'tan gelir (NVD + topluluk kayıtları, anahtar gerekmez). Ayrıntı, kayıt ekleme ve sınırlar: [docs/bektoswp.md](docs/bektoswp.md).

## Yapay zekâ ajanları
Panel API-first'tür: token'larla ve `bektos-mcp` (MCP sunucusu) ile ajanlar siteleri yönetebilir, tarayabilir. Ayrıntı: [docs/mcp.md](docs/mcp.md).

## Site askıya alma
Yönetici bir siteyi askıya alıp geri açabilir: 503 sayfası, PHP havuzu/uygulama servisi durur, zamanlı görevler ve otomatik yedekler atlanır, veri silinmez. Ayrıntı: [docs/askiya-alma.md](docs/askiya-alma.md).

Denetim kaydı sayfalanır; kullanıcı, işlem, durum, IP ve tarih aralığına göre süzülür, IP sütunu gösterir ve CSV olarak indirilir. Ayrıntı: [docs/denetim-kaydi.md](docs/denetim-kaydi.md).

Zafiyet taraması raporları Güvenlik sayfasındaki Tarama merkezinde ve site Güvenlik sekmesinde görünür (tarih, puan, önem derecesine göre bulgular); "Tüm siteleri tara" WordPress sitelerini sırayla tarar. Ayrıntı: [docs/tarama-raporlari.md](docs/tarama-raporlari.md).

## Kullanıcı erişimi
Yönetici başka kullanıcının e-posta, rol ve parolasını düzenleyebilir, hesabı askıya alıp etkinleştirebilir, açık oturumları listeleyip sonlandırabilir ve giriş geçmişini (zaman, IP, başarı) inceleyebilir; her kullanıcı kendi oturumlarını görür. Kendinizi kilitleyemez, son aktif yöneticiyi düşüremezsiniz. Ayrıntı: [docs/users.md](docs/users.md).

## Yönlendirmeler ve bakım
Site başına yola dayalı 301/302 yönlendirme, özel 403/404/500/502/503 sayfaları ve bakım modu (503 + Retry-After, izinli IP listesi). Her değişiklik `caddy validate` ile doğrulanır; geçersizse otomatik geri alınır. Ayrıntı: [docs/yonlendirmeler.md](docs/yonlendirmeler.md).

## IP engeli ve hotlink koruması
Site başına IP/CIDR engel listesi, izin listesi ("yalnız izinli IP'ler" kipi, istenirse yalnız `/wp-admin` gibi yollar için) ve hotlink koruması (başka sitelerden resim/video çalmayı 403 ile keser): Caddy `remote_ip` / `Referer` eşleştiricileri, `caddy validate` ile doğrulanır, hata olursa geri alınır; kendi IP'nizi ya da geniş bir aralığı engellemek alan adı onayı ister. Günlükler ekranından tek tıkla "IP engelle". Ülke/ASN engeli yoktur. Ayrıntı: [docs/ip-engeli.md](docs/ip-engeli.md).

## E-posta yönetimi
Posta kutusu kotası ve kullanımı (Dovecot quota), kutu başına yönlendirme (kopya kutuda kalabilir; döngü denetimli), otomatik yanıt (Sieve `vacation`, `sievec` ile denetlenir), panelin ürettiği tek seferlik parolayla sıfırlama ve DNS sorgusuyla SPF/DKIM/DMARC/MX/PTR denetimi. Değişiklikte Postfix/Dovecot doğrulanır, reddederse önceki durum geri konur. Ekran: **E-posta yönetimi**. Belge: `docs/eposta-yonetimi.md` (gerçek sunucuda denenmedi; sınırlar orada).

## Site trafiği
Site başına istek sayısı, durum kodu dağılımı (2xx/3xx/4xx/5xx), bant genişliği, en çok istenen yollar ve 7/30/90 günlük seri: Caddy erişim günlüğünü ajan okur, panel günlük toplamları 90 gün saklar. IP adresi, tarayıcı bilgisi ve sorgu dizgesi saklanmaz. Erişim günlüğü yalnız Güvenlik duvarında "WordPress giriş koruması" açıkken tutulur. Gerçek sunucuda denenmedi. Ayrıntı: [docs/trafik.md](docs/trafik.md).

Bayi (reseller) rolü: yönetici bayi hesabı açar ve kota verir (site, müşteri, disk, trafik; yalnız yeni açılışı engeller) ve isteğe bağlı panel adı/logosu tanımlar; bayi kendi müşterilerini ve WordPress/statik sitelerini yönetir, başka bayinin verisini göremez. Gerçek sunucuda ve tarayıcıda denenmedi. Ayrıntı: [docs/bayiler.md](docs/bayiler.md).

## Dosya yöneticisi ve SFTP hesapları
Dosya yöneticisi (WordPress, statik, Node.js ve Next.js siteleri) zip'leme / zip açma, izin (chmod; 777 ve setuid reddedilir) ve **çöp kutusu** içerir: silinen öğe 30 gün geri getirilebilir, kalıcı silme alan adı onayı ister. Site başına en çok 10 **ek SFTP hesabı**: tek klasöre kilitli (chroot), parola ve/veya SSH anahtarı, salt okunur, kota (aşılınca yazma kapanır, silme serbest). Ayrıntı: [docs/files.md](docs/files.md), [docs/sftp.md](docs/sftp.md).

## WordPress Toolkit
WordPress siteleri için otomatik güncelleme politikası (çekirdek küçük sürümleri / tümü, eklentiler, temalar; günlük ya da haftalık, UTC; yalnız bekleyen güncelleme varsa önce yedek alır, site bozulursa yedekten döner; toplu uygulama), wordpress.org'dan eklenti/tema arama ve kurma (yalnız ad ile; etkinleştirme siteyi bozarsa geri alınır), WordPress kullanıcı listesi, parola sıfırlama (tek seferlik parola) ve rol değiştirme (son yönetici korunur), ve staging için serialize güvenli arama-değiştirme (önizleme, yedek, geri alma). Ekran: **Web → WordPress Toolkit**. Ayrıntı: `docs/wp-toolkit.md`.

## Alt alan adları ve takma adlar
Site başına alt alan adı (kendi belge kökü), park alan adı (ana sitenin aynı içeriği) ve ek alan adı (ayrı belge kökü): her adres kendi Caddy dosyasıdır, `caddy validate` ile doğrulanır, hata olursa geri alınır; SSL otomatik, Cloudflare bağlıysa DNS kaydı da yazılır. Kaldırma adresi yazdırır ve dosyaları silmez. Ayrıntı: [docs/alt-alan-adlari.md](docs/alt-alan-adlari.md).

## Veritabanı araçları
WordPress siteleri için tablo bakımı (denetle, analiz, optimize, onar; onarım önce yedek alır), akışlı SQL dökümü indirme ve yükleme (içe aktarma yalnız hedef veritabanına yetkili tek kullanımlık MariaDB kullanıcısıyla çalışır, önce güvenlik yedeği alır, alan adı onayı ister), MariaDB kullanıcı-yetki matrisi ve uzaktan erişim izin listesi (varsayılan kapalı: yönetici sunucu anahtarını açar, site bazında yalnız tek IP/CIDR ≤ /24 için hesap oluşur). Serbest SQL yoktur. Ayrıntı: [docs/veritabani-araclari.md](docs/veritabani-araclari.md).

## Arayüz deneyimi
Sayfa durumu adres çubuğundaki `#/...` parçasında tutulur: geri/ileri düğmesi, yenileme ve derin bağlantı (`#/site/12/domains`, `#/settings/api`) çalışır. Oturum düşerse (süre dolması, başka yerden kapatma) panel giriş ekranına döner ve girişten sonra kaldığınız sayfaya geri getirir. Silme ve geri alınamaz işlemler tarayıcı penceresi yerine uygulama içi onay penceresi açar. Dar ekranda menü soldan açılan çekmecedir; Ayarlar sekmelere (Güvenlik, Oturumlar, Bildirimler, API) ayrılmıştır. Ayrıntı: [docs/arayuz.md](docs/arayuz.md).

## Lisans ve güvenlik
GNU AGPL-3.0 ([LICENSE](LICENSE)). Güvenlik açığı bildirimi için [SECURITY.md](SECURITY.md).
