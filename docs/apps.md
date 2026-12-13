# Uygulama mağazası (Docker)

PHP-FPM ile site olarak kurulan uygulamalar (Nextcloud, Matomo, Laravel iskeleti, statik şablonlar) için bkz. `uygulama-katalogu.md`.

Hazır uygulamaları kendi alan adınızda tek tıkla kurar: **Uptime Kuma, Vaultwarden, n8n, Gitea, Memos**.
Panel → Uygulamalar sayfası, API: `GET/POST /api/v1/apps`, `POST /api/v1/apps/{id}/start|stop|open|gate`, `DELETE /api/v1/apps/{id}[?purge=1]`.
Yalnızca yönetici kurar/kaldırır; izleyici listeyi görür; müşteri rolü erişemez. Değişiklikler yalnızca oturumla (token ile değil) yapılır.

## Nasıl çalışır
- Katalog kodda sabittir (`internal/sites/apps.go`); kullanıcı görüntü adı veya Docker bayrağı veremez.
- Konteyner `127.0.0.1:<port>` üzerinde yayınlanır (20000–29999 aralığında boş bir port, agent seçer), dışarı açılmaz.
- Güvenlik: `no-new-privileges`, `--cap-drop ALL` (yalnız `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `KILL`, `SETGID`, `SETUID`, `NET_BIND_SERVICE` geri eklenir), 512 MB bellek, 512 işlem ve CPU sınırı (`--cpus` = min(2, sunucudaki işlemci sayısı): tek vCPU'lu sunucuda `--cpus 2` Docker tarafından reddedilir ve her kurulum başarısız olurdu), ayrıcalıklı mod ve docker.sock yok. `--read-only` kullanılmaz (görüntüler kendi volume'u dışına da yazar; gerçek Docker'sız denetlenemedi).
- **Görüntüler içerik özetiyle (`etiket@sha256:...`) sabittir** (`internal/sites/apps.go`): kayan etiket (`latest`, `1`, `stable`) yeni kurulumda başka bir görüntü getiremez. Güncellemek için yeni özeti koda yazıp yayınlarsınız (`docker buildx imagetools inspect <görüntü>:<etiket>`); kurulu örnekler yeniden kurulana kadar eski konteynerini korur. Memos görüntüsü `ghcr.io/usememos/memos` (eski `neosmart/memos` Docker Hub'da yok).
- **Parola kapısı (ilk kurulum):** her katalog uygulaması ilk gelene yönetici hesabı açtırır ya da herkese kayıt açar, sertifika da Certificate Transparency günlüğüne düşer. Bu yüzden kurulum, vhost'u `basic_auth` (kullanıcı `bektos`, rastgele parola, bcrypt özeti) arkasına alır; parola kurulum yanıtında (`gate_pass`) ve arayüzde yalnız bir kez gösterilir, sunucuda düz metin saklanmaz. Uygulamada ilk hesabı oluşturunca Uygulamalar sayfasındaki **Kapıyı aç** (`POST /apps/{id}/open`, yalnız oturum + yönetici) kapıyı kaldırır; kurulu uygulama listesinde kapı açılana kadar "parola kapısında" görünür. Kapı kalıcı değildir: Vaultwarden mobil istemcisi ve Gitea git istemcileri `Authorization` başlığını kendileri kullandığından basic_auth ile çalışmaz. Vaultwarden'da kapı açılınca kayıt herkese açıktır; hesabınızı açtıktan sonra yönetici paneliyle kaydı kapatmanız gerekir (panel bunu henüz ayarlamaz). Bu özellikten önce kurulmuş uygulamalar kapısızdır; kayıtta `hardened` işareti taşımadıkları için listede **"eski kurulum"** uyarısıyla görünür ve yanlarında **Kapıyı koy** (`POST /apps/{id}/gate`, yalnız oturum) düğmesi vardır: vhost'a aynı `basic_auth` bloğunu ekler (Caddy doğrulaması ya da yeniden yükleme başarısızsa eski vhost geri yazılır), parola yine yalnız bir kez gösterilir; **Kapıyı aç** bloğu kaldırır (kapıyı açılmış herhangi bir uygulamaya da geri koyabilirsiniz). Yönetici hesabını henüz kimse oluşturmadıysa önce kapıyı koyun. Eski kurulumun konteyneri `cap-drop`/digest sabitlemesi olmadan başlatılmıştır; yenilemek için uygulamayı **veriyi saklayarak kaldırıp** yeniden kurmak gerekir (otomatik yeniden oluşturma yok, bu akış gerçek Docker'da denenmedi). `--read-only` hâlâ yok.
- Kurulum betiği (`install/install.sh`): wp-cli sürüm (`WP_CLI_VERSION`) ve sha256 ile sabit, sağlama toplamı tutmazsa kurulum durur; Caddy ve NodeSource apt anahtarları beklenen gpg parmak iziyle doğrulanmadan kabul edilmez.
- Caddy, alan adı için `reverse_proxy` sanal host'u yazar (WAF ve erişim günlüğü açıksa onlar da eklenir); SSL otomatik.
- Veri adlandırılmış Docker volume'unda durur. Kaldırırken "verileri de sil" seçilmedikçe korunur.
- **İmaj indirme ajan kilidi dışındadır** (`appPrePull`): `docker pull` yavaş bağlantıda dakikalar sürer; eskiden bütün kurulum boyunca genel kilidi tutuyor, sunucudaki diğer işlemleri bekletiyordu. Şimdi kilit alınmadan önce, yalnız kurulum reddedilmeyecekse (ad boş, kayıt sağlam, Docker hazır) indirilir; kilit altındaki kurulum `pull`ı bir kez daha çalıştırır (katmanlar önbellekte, yeniden indirme yok). Docker'ın kendisini kuran `apt` adımı kilit altında kalır (dpkg kilit zaman aşımı 120 sn, komut tavanı 10 dk). İndirme ve kurulumun kullanıcı tarafından iptali yoktur (ajan bağlantı bağlamı komutlara taşınmıyor).
- Docker yoksa ilk kurulumda `docker.io` paketi apt ile kurulur. Kurulum yarıda kalırsa konteyner, volume ve vhost geri alınır.
- Durum: `/var/lib/bektos/apps/state.json` (yalnızca root).

## Doğrulama durumu
- Birim testleri: katalog (her görüntü `@sha256` ile sabit), `docker run` argümanları (yalnız loopback, `cap-drop`, sınırlar), vhost ve parola kapısı (bcrypt, düz metin sızıntısı yok, `open` + hata durumunda geri yazma), geçersiz girdi reddi, API uçları, `install.sh` doğrulama satırları.
- **Gerçek Docker ile denenmedi.** Test ortamındaki iç içe Docker diski doldurduğu için bu özellik canlı doğrulanmadı.
  Görüntü özetleri 2026-12-11'de Docker Hub / ghcr.io kayıt defteri API'sinden alındı (etiket → çok mimarili manifest özeti); `docker pull` ile DENENMEDİ. İndirilemeyen bir görüntü kurulumu hata ile geri alır.
  **`--cap-drop ALL` + yukarıdaki kısa `--cap-add` listesinin beş uygulamayı da başlattığı denenmedi** (özellikle Gitea'nın s6 başlangıcı ve Uptime Kuma/n8n'in volume yazması); bir uygulama açılmazsa `docker logs bektos-app-<id>` ile eksik yetkiyi bulun.
  Parola kapısının ilk-kurulum sayfasını gerçekten koruduğu (Caddy `basic_auth` + WAF/günlük içe aktarmalarıyla birlikte `caddy validate`) gerçek Caddy ile DENENMEDİ.
  Gerçek bir VPS'te her uygulamayı bir kez kurup açarak doğrulayın.

## Hata durumları (denetim 10. küme)

- **Kaldırma:** `docker rm -f` başarısız olursa kayıt silinmez ve vhost kalır ("kayıt korundu, yeniden deneyin"); eskiden hata yok sayılıp kayıt silinir, konteyner çalışmaya ve portu tutmaya devam ederdi. Vhost silme, Caddy yeniden yükleme ve `docker volume rm` hataları "UYARI" adımı olarak görünür; başarısız veri silme artık "veri silindi" diye yazılmaz.
- **Kurulum:** `docker run` başarısız olursa (ör. port bağlama hatası konteyneri "Created" bırakır) konteyner geri alma listesine **çalıştırmadan önce** eklenir, yarım konteyner temizlenir. Önceden var olan volume (önceki kaldırmada korunan veri) başarısız kurulumda silinmez; yalnız bu kurulumun yeni açtığı volume silinir.
- **Kayıt dosyası** (`/var/lib/bektos/apps/state.json`) okunamıyor ya da bozuksa liste/kurulum/kaldırma hata verir ve dosyaya DOKUNMAZ (eskiden boş liste sayılıp bir sonraki kayıt tüm kayıtların üzerine yazardı).
- Gerçek Docker'da DENENMEDİ (yalnız sahte-host testleri).
