# bektOS — Ücretsiz ve açık kaynaklı hosting yönetim paneli

bektOS ile tek sunucuda WordPress, statik site ve Node.js uygulamalarını yönetebilir, yedek alabilir ve müşteri hesaplarına erişim verebilirsiniz. Panel bir REST API ve yapay zekâ araçları için bir MCP sunucusu içerir.

**[v0.1.0](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0) · 13 Aralık 2026 · Alfa.** Birbirine güvenmeyen müşterilerin aynı sunucuyu paylaştığı ortamlarda site yalıtımı henüz tamamlanmadı. [Bilinen sınırlamalar ve doğrulama sonuçları](docs/STATUS.md) kurulumdan önce incelenmelidir.

## Yerel geliştirme

`make run` paneli simülasyon modunda açar. Root yetkisiyle çalışan `panel-agent` bağlanmadığı için sunucuda site veya servis oluşturulmaz. Derleme gereksinimleri [katkı rehberinde](CONTRIBUTING.md) yer alır.

```bash
make build   # UI + Go binary → bin/paneld
make test
make run     # http://127.0.0.1:8443
```

Mimari: [ARCHITECTURE.md](ARCHITECTURE.md). Güncel durum ve doğrulama matrisi: [docs/STATUS.md](docs/STATUS.md). Yol haritası: [ROADMAP.md](ROADMAP.md). Tüm belgeler: [docs/README.md](docs/README.md). Katkı: [CONTRIBUTING.md](CONTRIBUTING.md). Güvenlik bildirimi: [SECURITY.md](SECURITY.md).

## Özellikler
Tablo, gerçek bir VPS üzerinde yapılan denemeleri özetler. Bir özelliğin API üzerinden denenmesi, ilgili ekranın da elle denendiği anlamına gelmez. [Ayrıntılı doğrulama sonuçları](docs/STATUS.md)

| Özellik | Belge | Gerçek VPS'te denendi mi? |
|---|---|---|
| WordPress/statik/Node site kurulumu, SSL | [site-yonetimi.md](docs/site-yonetimi.md) | Evet (Ubuntu 24.04/22.04, Debian 12; Let's Encrypt gerçek alan adıyla) |
| Site askıya alma | [askiya-alma.md](docs/askiya-alma.md) | Evet |
| Yedekleme, zamanlama, tekil geri yükleme | [backup.md](docs/backup.md) | Evet (e2e); yedek yöneticisi arayüzü elle denenmedi |
| Yönlendirme, özel hata sayfası, bakım modu | [yonlendirmeler.md](docs/yonlendirmeler.md) | Evet (e2e) |
| Alt alan adı, park/ek alan adı | [alt-alan-adlari.md](docs/alt-alan-adlari.md) | Evet (e2e); Cloudflare DNS yalnız sahte API |
| IP engeli, hotlink koruması | [ip-engeli.md](docs/ip-engeli.md) | Evet (e2e) |
| Veritabanı araçları | [veritabani-araclari.md](docs/veritabani-araclari.md) | Evet (e2e) |
| WordPress Toolkit | [wp-toolkit.md](docs/wp-toolkit.md) | Evet (e2e); bekleyen bir çekirdek güncellemesiyle denenmedi |
| Dosya yöneticisi, ek SFTP hesapları | [files.md](docs/files.md), [sftp.md](docs/sftp.md) | Evet (e2e); ek hesap ekranı elle denenmedi |
| E-posta yönetimi | [eposta-yonetimi.md](docs/eposta-yonetimi.md) | Kısmen (e2e); giden teslim denenmedi |
| Site trafiği, uptime geçmişi | [trafik.md](docs/trafik.md), [uptime.md](docs/uptime.md) | Evet (e2e) |
| Bayi (reseller) rolü | [bayiler.md](docs/bayiler.md) | Evet (e2e); marka arayüzü elle denenmedi |
| Uygulama kataloğu (PHP/statik) | [uygulama-katalogu.md](docs/uygulama-katalogu.md) | Kısmen. Statik şablon denendi. Nextcloud, Matomo ve Laravel kurulumu doğrulanmadı. |
| Docker uygulama mağazası | [apps.md](docs/apps.md) | Hayır (sunucuda Docker yok) |
| PHP sürümü kurma/kaldırma | [php.md](docs/php.md) | Hayır (yalnız birim testi) |
| Güvenlik taraması, bektoswp | [bektoswp.md](docs/bektoswp.md), [tarama-raporlari.md](docs/tarama-raporlari.md) | Evet (tarama elle denendi) |
| Kullanıcılar, oturumlar, denetim kaydı | [users.md](docs/users.md), [denetim-kaydi.md](docs/denetim-kaydi.md) | Evet (e2e) |
| API, token’lar ve MCP | [api.md](docs/api.md), [mcp.md](docs/mcp.md) | Kısmen. Token izinleri denendi. Gerçek bir dil modeliyle uçtan uca kullanım doğrulanmadı. |

## Linux sunucusuna kurulum

`install.sh` ile temiz kurulum Ubuntu 22.04, Ubuntu 24.04 ve Debian 12 üzerinde denendi. İlk deneme için ayrı bir amd64 VPS kullanın. **arm64 paketi deneyseldir.**

### Yayımlanan sürümü kurma

Aşağıdaki komut en son sürümün kurucusunu çalıştırır. Kurucu, işlemci mimarisine uygun arşivi indirir ve SHA-256 özetini doğrular.

```bash
curl -fsSL https://github.com/eraybektasdev/bektos/releases/latest/download/get.sh | sudo bash
```

`get.sh` ile v0.1.0 kurulumu Ubuntu 24.04’te mevcut bir kurulum üzerinde denendi. Temiz sunucuda bu yöntemle ilk kurulum henüz doğrulanmadı. Belirli bir sürüm için [v0.1.0 paketlerini ve kurulum adımlarını](https://github.com/eraybektasdev/bektos/releases/tag/v0.1.0) inceleyin. Mevcut sunucular için [güncelleme rehberine](docs/update.md) bakın.

### Kaynaktan derleyerek kurma

Aşağıdaki örnek amd64 içindir.

```bash
make build
ssh kullanici@SUNUCU 'mkdir -p ~/bektos'
scp -r bin/linux install kullanici@SUNUCU:~/bektos/
ssh kullanici@SUNUCU 'cd ~/bektos && sudo bash install/install.sh ./linux'
```

### İlk giriş

Varsayılan kurulumda panel yalnızca sunucunun yerel adresinde dinler. Kendi bilgisayarınızda `ssh -L 8443:127.0.0.1:8443 kullanici@SUNUCU` komutuyla tünel açın. Bağlantı açıkken [yerel paneli](http://localhost:8443) ziyaret edin. İlk yönetici hesabını oluştururken kurulum çıktısındaki tek kullanımlık belirteci girin. Alan adı ve HTTPS ayarları için [panel güvenliği rehberine](docs/panel-security.md) bakın.

## Güvenlik taraması ve bektoswp
WordPress siteleri panelden taranır (zafiyetli eklenti/tema, değiştirilmiş çekirdek dosyası, yüklemelerde PHP dosyası). Zafiyet verisi bizim ücretsiz veritabanımız **bektoswp**'tan gelir (NVD + topluluk kayıtları, anahtar gerekmez). Ayrıntı, kayıt ekleme ve sınırlar: [docs/bektoswp.md](docs/bektoswp.md).

## Yapay zekâ ajanları
Ajanlar, API token’ının izinleri kapsamında `bektos-mcp` üzerinden siteleri yönetebilir ve tarayabilir. Ayrıntı: [docs/mcp.md](docs/mcp.md).

## Site askıya alma
Yönetici bir siteyi askıya alıp geri açabilir: 503 sayfası, PHP havuzu/uygulama servisi durur, zamanlı görevler ve otomatik yedekler atlanır, veri silinmez. Ayrıntı: [docs/askiya-alma.md](docs/askiya-alma.md).

## Denetim kaydı
Denetim kaydı sayfalanır; kullanıcı, işlem, durum, IP ve tarih aralığına göre süzülür, IP sütunu gösterir ve CSV olarak indirilir. Ayrıntı: [docs/denetim-kaydi.md](docs/denetim-kaydi.md).

## Tarama raporları
Zafiyet taraması raporları Güvenlik sayfasındaki Tarama merkezinde ve site Güvenlik sekmesinde görünür (tarih, puan, önem derecesine göre bulgular); "Tüm siteleri tara" WordPress sitelerini sırayla tarar. Ayrıntı: [docs/tarama-raporlari.md](docs/tarama-raporlari.md).

## Kullanıcı erişimi
Yönetici başka kullanıcının e-posta, rol ve parolasını düzenleyebilir, hesabı askıya alıp etkinleştirebilir, açık oturumları listeleyip sonlandırabilir ve giriş geçmişini (zaman, IP, başarı) inceleyebilir; her kullanıcı kendi oturumlarını görür. Kendinizi kilitleyemez, son aktif yöneticiyi düşüremezsiniz. Ayrıntı: [docs/users.md](docs/users.md).

## Yönlendirmeler ve bakım
Site başına yola dayalı 301/302 yönlendirme, özel 403/404/500/502/503 sayfaları ve bakım modu (503 + Retry-After, izinli IP listesi). Her değişiklik `caddy validate` ile doğrulanır; geçersizse otomatik geri alınır. Ayrıntı: [docs/yonlendirmeler.md](docs/yonlendirmeler.md).

## IP engeli ve hotlink koruması
Site başına IP/CIDR engel listesi, izin listesi ("yalnız izinli IP'ler" kipi, istenirse yalnız `/wp-admin` gibi yollar için) ve hotlink koruması (başka sitelerden resim/video çalmayı 403 ile keser): Caddy `remote_ip` / `Referer` eşleştiricileri, `caddy validate` ile doğrulanır, hata olursa geri alınır; kendi IP'nizi ya da geniş bir aralığı engellemek alan adı onayı ister. Günlükler ekranından tek tıkla "IP engelle". Ülke/ASN engeli yoktur. Ayrıntı: [docs/ip-engeli.md](docs/ip-engeli.md).

## E-posta yönetimi
Posta kutusu kotası ve kullanımı (Dovecot quota), kutu başına yönlendirme (kopya kutuda kalabilir; döngü denetimli), otomatik yanıt (Sieve `vacation`, `sievec` ile denetlenir), panelin ürettiği tek seferlik parolayla sıfırlama ve DNS sorgusuyla SPF/DKIM/DMARC/MX/PTR denetimi. Değişiklikte Postfix/Dovecot doğrulanır, reddederse önceki durum geri konur. Ekran: **E-posta yönetimi**. Belge: `docs/eposta-yonetimi.md` (sınırlar orada; giden e-posta teslimi gerçek sunucuda denenmedi).

## Site trafiği
Site başına istek sayısı, durum kodu dağılımı (2xx/3xx/4xx/5xx), bant genişliği, en çok istenen yollar ve 7/30/90 günlük seri: Caddy erişim günlüğünü ajan okur, panel günlük toplamları 90 gün saklar. IP adresi, tarayıcı bilgisi ve sorgu dizgesi saklanmaz. Erişim günlüğü yalnız Güvenlik duvarında "WordPress giriş koruması" açıkken tutulur. Gerçek sunucuda uçtan uca denendi. Ayrıntı: [docs/trafik.md](docs/trafik.md).

## Bayi rolü
Bayi (reseller) rolü: yönetici bayi hesabı açar ve kota verir (site, müşteri, disk, trafik; yalnız yeni açılışı engeller) ve isteğe bağlı panel adı/logosu tanımlar; bayi kendi müşterilerini ve WordPress/statik sitelerini yönetir, başka bayinin verisini göremez. Gerçek sunucuda e2e ile denendi; arayüz (marka/logo) elle denenmedi. Ayrıntı: [docs/bayiler.md](docs/bayiler.md).

## Dosya yöneticisi ve SFTP hesapları
Dosya yöneticisi (WordPress, statik, Node.js ve Next.js siteleri) zip'leme / zip açma, izin (chmod; 777 ve setuid reddedilir) ve **çöp kutusu** içerir: silinen öğe 30 gün geri getirilebilir, kalıcı silme alan adı onayı ister. Site başına en çok 10 **ek SFTP hesabı**: tek klasöre kilitli (chroot), parola ve/veya SSH anahtarı, salt okunur, kota (aşılınca yazma kapanır, silme serbest). Ayrıntı: [docs/files.md](docs/files.md), [docs/sftp.md](docs/sftp.md).

## WordPress Toolkit
WordPress siteleri için otomatik güncelleme politikası (çekirdek küçük sürümleri / tümü, eklentiler, temalar; günlük ya da haftalık, UTC; yalnız bekleyen güncelleme varsa önce yedek alır, site bozulursa yedekten döner; toplu uygulama), wordpress.org'dan eklenti/tema arama ve kurma (yalnız ad ile; etkinleştirme siteyi bozarsa geri alınır), WordPress kullanıcı listesi, parola sıfırlama (tek seferlik parola) ve rol değiştirme (son yönetici korunur), ve staging için serialize güvenli arama-değiştirme (önizleme, yedek, geri alma). Ekran: **Web → WordPress Toolkit**. Ayrıntı: `docs/wp-toolkit.md`.

## Alt alan adları ve takma adlar
Site başına alt alan adı (kendi belge kökü), park alan adı (ana sitenin aynı içeriği) ve ek alan adı (ayrı belge kökü): her adres kendi Caddy dosyasıdır, `caddy validate` ile doğrulanır, hata olursa geri alınır; SSL otomatik, Cloudflare bağlıysa DNS kaydı da yazılır. Adresi kaldırmak için alan adını yazarak onay verirsiniz. Site dosyaları korunur. Ayrıntı: [docs/alt-alan-adlari.md](docs/alt-alan-adlari.md).

## Veritabanı araçları
WordPress siteleri için tablo bakımı (denetle, analiz, optimize, onar; onarım önce yedek alır), akışlı SQL dökümü indirme ve yükleme (içe aktarma yalnız hedef veritabanına yetkili tek kullanımlık MariaDB kullanıcısıyla çalışır, önce güvenlik yedeği alır, alan adı onayı ister), MariaDB kullanıcı-yetki matrisi ve uzaktan erişim izin listesi (varsayılan kapalı: yönetici sunucu anahtarını açar, site bazında yalnız tek IP/CIDR ≤ /24 için hesap oluşur). Serbest SQL yoktur. Ayrıntı: [docs/veritabani-araclari.md](docs/veritabani-araclari.md).

## Arayüz deneyimi
Sayfa durumu adres çubuğundaki `#/...` parçasında tutulur: geri/ileri düğmesi, yenileme ve derin bağlantı (`#/site/12/domains`, `#/settings/api`) çalışır. Oturum düşerse (süre dolması, başka yerden kapatma) panel giriş ekranına döner ve girişten sonra kaldığınız sayfaya geri getirir. Silme ve geri alınamaz işlemler tarayıcı penceresi yerine uygulama içi onay penceresi açar. Dar ekranda menü soldan açılan çekmecedir; Ayarlar sekmelere (Güvenlik, Oturumlar, Bildirimler, API) ayrılmıştır. Ayrıntı: [docs/arayuz.md](docs/arayuz.md).

## Lisans ve güvenlik
GNU AGPL-3.0 ([LICENSE](LICENSE)). Güvenlik açığı bildirimi için [SECURITY.md](SECURITY.md).
