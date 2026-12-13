# Site yönetim ekranı, kurulum sihirbazı ve WordPress araçları

Siteler sayfasında bir alan adına tıklayınca o sitenin kendi yönetim ekranı açılır. Sol menü de aynı mantıkla gruplanır: **Genel** (Anasayfa), **Web** (Siteler, Uygulamalar, Alan adı/DNS, E-posta, Yedekleme), **Güvenlik**, **Sunucu**, **Hesap**. Anasayfadaki "Hızlı başlangıç" kartları sık işlere (yeni WordPress, içe aktarma, e-posta, DNS, yedek, güvenlik taraması) tek tıkla götürür.

## Yeni site sihirbazı
`Siteler → Yeni site`: önce tür (WordPress, Next.js, Node.js, **Statik site**), sonra o türün ayarları.

WordPress için seçilebilenler (`GET /api/v1/wizard/options` sunucuda kurulu olanı söyler):
- **PHP sürümü**: sunucuda kurulu php-fpm sürümleri. Tek sürüm kuruluysa ekranda nasıl yenisini kuracağınız yazar. Panelden PHP sürümü *kurmak* yoktur (Ubuntu'da ek depo gerekir).
- **WordPress sürümü**: "en son" ya da wordpress.org'un yayımladığı bir sürüm.
- **Site dili**, **site başlığı**, **yönetici kullanıcı adı / e-posta / parola** (boş bırakılırsa parola otomatik üretilir ve bir kez gösterilir).

Aynı alanlar API'de `POST /api/v1/sites` gövdesinde `php_version`, `wp_version`, `locale`, `title`, `admin_user`, `admin_email`, `admin_password` olarak gelir; sunucu tarafında doğrulanır (sürüm ve dil kalıpları, yönetici adı). Hatalı seçimde site kurulmaz.

**Statik site**: PHP ve veritabanı yok. Caddy `public/` klasörünü doğrudan sunar; örnek bir `index.html` yazılır, `www` adresi ana adrese 301 ile yönlenir. Dosyalar, yedek/geri yükleme, zararlı yazılım taraması ve silme çalışır; kaynak limiti ve cron anlamsız olduğu için reddedilir.

## Site sayfasındaki sekmeler
| Sekme | İçeriği |
|---|---|
| Genel | Durum, disk, bellek/işlemci, SSL, son yedek, hızlı işlemler |
| WordPress | Sürüm ve güncellemeler, PHP sürümü/limitleri, **Site ayarları**, eklenti ve tema listesi, araçlar (önbellek, klonla, canlıya aktar) |
| Uygulama | (Next.js/Node) yeniden yayınla, uygulama günlüğü, Git webhook |
| Alan adları | Ana adres ve **yönlendirilen alan adları** |
| Günlükler | Son istekler (erişim günlüğü) ve WordPress hata ayıklama günlüğü |
| Dosya ve veri | Dosya yöneticisi (zip, izin, çöp kutusu; Node/Next dahil, bkz. `files.md`), veritabanı, SFTP, **SFTP hesapları** (klasöre kilitli ek hesaplar, bkz. `sftp.md`), cron |
| Yedekler | Yedek al, geri yükle |
| Güvenlik | Zafiyet taraması (son rapor ve yeniden tarama, bkz. `tarama-raporlari.md`), zararlı yazılım taraması, dizin koruması |
| Gelişmiş | Kaynak limitleri, siteyi askıya alma / geri açma (yalnızca yönetici, bkz. `askiya-alma.md`), siteyi silme |

## WordPress araçları
- **WordPress paneline gir** (`POST /sites/{id}/wp/login`): tek kullanımlık giriş. Sunucu site klasörüne rastgele adlı bir PHP dosyası yazar, 2 dakika geçerlidir, kullanılınca ya da süresi dolunca kendini siler (artık dosyalar temizlenir); parolayı bilmenize gerek kalmaz. Yalnızca oturumla çalışır (token ile değil).
- **Site ayarları** (`GET /wp/settings`, `POST /wp/setting` `{name, value}`):
  - `maintenance`: bakım modu (ziyaretçi 503 sayfası görür, yönetici girişi sürer);
  - `search_visible`: arama motorlarında görünme (`blog_public`);
  - `debug`: `WP_DEBUG` + `WP_DEBUG_LOG` açılır, `WP_DEBUG_DISPLAY` her zaman kapalı kalır — hatalar ziyaretçiye değil `wp-content/debug.log` dosyasına yazılır (Günlükler sekmesinde görünür).
- **Eklenti / tema** (`POST /wp/plugin`, `/wp/theme`, `{action, slug}`): eklenti için `activate`, `deactivate`, `update`, `delete`; tema için `activate`, `update`, `delete`. Etkin tema silinmez. Etkinleştirme sonrası site HTTP 5xx'e düşerse etkinleştirme otomatik geri alınır.

## Yönlendirilen alan adları
`Alan adları` sekmesi (`GET/POST/DELETE /sites/{id}/domains`, ekleme/silme yalnızca yönetici): eski alan adınızı ya da yazım varyantlarını bu siteye **301** ile yönlendirir; yol ve parametreler korunur. Her yönlendirme `/etc/caddy/sites/_redir-<alias>.caddy` dosyasıdır ve ilk satırı hedef siteyi gösterir (başka siteye ait ya da var olan bir site alan adı üzerine yazılamaz). Caddy yeniden yüklenemezse değişiklik geri alınır. Site silinince yönlendirmeleri de silinir. Alan adının A kaydı bu sunucuyu göstermelidir; SSL otomatik alınır. Sekmede ana adres, `www` ve her takma ad için **DNS göstergesi** vardır (`GET /sites/{id}/dns-check`: bu sunucuyu gösteriyor / başka adrese gidiyor / kayıt yok / Cloudflare proxy açık / IP bilinmiyor); "DNS'i yeniden denetle" düğmesi sorguyu yeniler. Genel sekmesindeki Durum kartında ana adresin DNS durumu da görünür. Ayrıntı: [dns.md](dns.md).

## Günlükler
- **Son istekler** (`GET /sites/{id}/logs/site`): bu siteye gelen son 200 istek (zaman, durum, yöntem, adres, IP, boyut). Veri Caddy erişim günlüğünden gelir; bu günlük **yalnızca Güvenlik duvarı sayfasında "WordPress giriş koruması" açıkken** tutulur (tüm siteler için ortak anahtar). Kapalıysa sayfa bunu söyler ve oraya yönlendirir.
- **WordPress hata ayıklama günlüğü**: `wp-content/debug.log` dosyasının son 200 satırı (Site ayarlarında "Hata ayıklama" açıkken dolar).

## Günlükler (tüm siteler)

Sol menüde "Günlükler" (Sunucu grubu) bir site seçici ve günlük türü sekmeleriyle çalışır: **Erişim** (`GET /sites/{id}/logs/site`), **Uygulama** (`GET /sites/{id}/logs`, yalnız Next.js/Node.js), **WordPress hata ayıklama** (aynı yanıttaki `debug` alanı) ve **Panel denetim kaydı** (`GET /audit?domain=…`, son 100 kayıt; seçili sitenin alan adına göre süzülür; tam denetim ekranı için bkz. `denetim-kaydi.md`).

- Arama kutusu, "Yalnız hatalar (4xx/5xx)" ve IP süzgeci istemci tarafındadır. "Yenile", "Panoya kopyala", "İndir (.txt)" (tarayıcıda Blob; yalnız görünen satırlar) ve 10 saniyelik otomatik yenileme (ekrandan çıkınca durur) vardır. En fazla 500 satır gösterilir; daha eskisi için indirilir.
- Yüklü satırlardan istemci tarafında "en çok istek alan yollar" ve "404 yolları" özeti hesaplanır.
- Erişim günlüğü kapalıysa ekran bunu açıklar ve "Güvenlik duvarına git" düğmesi sunar (günlük yalnız Güvenlik duvarı > WordPress giriş koruması açıkken tutulur).
- Roller: yönetici ve izleyici tüm sekmeleri görür; müşteri yalnız kendi sitelerinin Erişim/Uygulama günlüğünü görür, Panel denetim sekmesi gizlidir (denetim kaydı tüm kullanıcıları gösterir).
- Yeni backend yoktur. v2 (ertelendi): ayrı Caddy/PHP-FPM hata günlüğü, bağımsız günlük anahtarı, IP'ye tek tıkla engelleme.

## Bilinen sınırlar
Panelden PHP sürümü kurma, site başına ayrı SSL sekmesi, disk/trafik kotası yalnız bayi rolünde (yeni açılışı engeller, bkz. bayiler.md) vardır. Adminer, trafik/servis izleme, kaynak limitleri, ek veritabanı, paketler ve "müşteri olarak gir" vardır.

## Menü ve gezinti
Ekranlar `web/app/screens/index.js` kayıt defterine eklenir (etiket, simge, grup, roller, bileşen); `page.js`'e dokunmak gerekmez. **Ayarlar** artık Hesap grubunda menüde de görünür (müşteri ve izleyici dahil); API token ve bildirim kartları yalnız yöneticiye açıktır. Ctrl/Cmd+K paleti menü sayfalarını, her siteyi (alan adı yazıp açın) ve "Yeni site ekle"yi içerir. Bilinmeyen ya da yetkisiz sayfa kimliği anasayfaya (müşteri için Siteler'e) düşer. Menüde zamanlı görevler, PHP, veritabanları, SFTP/Git ve dosya/disk ekranları ayrı **Araçlar** grubunda toplanır; kayıt defterindeki isteğe bağlı `keywords` alanı Ctrl/Cmd+K aramasında ek eşleşme sözcüğü verir (ör. "cron", "ssl"). Müşteri rolü sistem geneli uçları (`/vuln`, `/remote`, `/system*`, `/notify`, `/notifications`, `/tokens`) çağırmaz.

## Site özeti (toplu durum ekranı)

Sol menüde Siteler'in altındaki "Site özeti" tüm siteleri tek tabloda gösterir: tür, durum (askıda rozeti), PHP sürümü (yalnız WordPress), disk / yedek / bellek / CPU (`GET /system/usage`, 5 dk önbellekli; "Yenile" `?fresh=1` ile taze veri çeker), SSL durumu ve kalan gün (`GET /ssl`), son yedek tarihi (7 günden eski ya da yoksa sarı rozet) ve bekleyen WordPress güncelleme sayısı.

- Veri `fanOut` yardımcısıyla (en fazla 4 eşzamanlı istek) site başına toplanır; gelen veri satırı doldurur, tek istek hatası o hücreyi `?` yapar ve üstte "Bazı veriler alınamadı" notu çıkar.
- Toplu eylemler (satır seçimi ile): "Seçilileri yedekle" (sırayla, `3/12` ilerleme), "Seçili WordPress sitelerini güncelle" (onay modali; her güncelleme öncesi otomatik yedek), "Askıya al" / "Geri aç" (yalnız yönetici). Askıdaki siteler yedek/güncellemede atlanır; her işlem sonunda başarılı/başarısız/atlandı özeti gösterilir.
- Roller: yönetici tüm eylemler; izleyici yalnız okuma; müşteri yalnız kendi siteleri ve yalnız yedekleme.
- Yeni backend yoktur. Çok sayıda sitede (30+) fan-out yavaşsa `GET /sites?expand=usage,ssl` gibi toplu bir uç düşünülebilir.

## Zamanlı görevler (tüm siteler)

Sol menüde "Zamanlı görevler" (Web grubu) tüm sitelerin cron görevlerini tek tabloda gösterir: site, zamanlama (`@daily` gibi adlar "Her gün" olarak, 5 alanlı ifade ham), komut (kısaltılmış, tamamı ipucunda), etiket ve WordPress için gerçek cron rozeti. Üstte özet kartları: toplam görev, görevi olan site, gerçek cron açık WordPress, askıda olup görevi olan site.

- Veri `GET /sites/{id}/cron` ile site başına (en fazla 4 eşzamanlı) toplanır; hata veren site satır içinde "okunamadı" rozetiyle görünür, diğerleri etkilenmez. Statik sitelerde cron olmadığından listelenmez.
- Eylemler: "Çıktıyı göster" (`/cron/log`), "Sil" (alan adını yazdıran onay), "Görev ekle" (site seçici, zamanlama, komut), "Gerçek cron'a geç/dön" (`/cron/wp`), "Siteyi yönet" (site cron çekmecesi). Her site en fazla 20 görev alır; kalan hak gösterilir.
- Askıdaki siteler "askıda: çalışmıyor" rozetiyle gösterilir; ekleme, silme ve cron geçişi kapalıdır.
- Roller: yönetici tam; izleyici ve müşteri yalnız okur (müşteri yalnız kendi siteleri). Komut eklemek site kullanıcısı olarak çalıştığı için yalnızca yönetici düğmeleri görür; API zaten oturum ister.
- Yeni backend yoktur. v2 (ertelendi): toplu `GET /api/v1/cron` ucu ile agent'ta son çalışma zamanı ve çıkış kodu (şu an yalnızca günlük sonu gösterilir).

## SFTP ve Git dağıtımı (tüm siteler)

Sol menüde "SFTP ve Git dağıtımı" (Web grubu) iki sekmeli bir ekrandır.

- **SFTP erişimi:** tüm siteler için `GET /sites/{id}/sftp` (en fazla 4 eşzamanlı) ile site, SFTP durumu (açık/kapalı), kullanıcı adı, port, anahtar var/yok ve SSH sunucusunun kurulu olup olmadığı tek tabloda görünür. Sunucuda `openssh-server` yoksa üstte uyarı çıkar ve "Aç" gizlenir. Eylemler: "Aç/Kapat" (`POST`/`DELETE /sites/{id}/sftp`; kapatma onaylıdır), "Parola sıfırla" (`/sftp/password`), "Anahtar ekle/kaldır" (`/sftp/key`; yalnız `ssh-ed25519`, `ssh-rsa` ya da `ecdsa-sha2-nistp*` ile başlayan tek satır, hatada API mesajı gösterilir), "Ayrıntı" (site SFTP çekmecesi).
- **Git dağıtımı:** yalnız Next.js ve Node.js siteleri. Tablo: site, dal, webhook durumu (`GET /sites/{id}/hook`) ve webhook adresi (kopyala düğmesiyle, `origin + path`). Eylemler: "Etkinleştir" (`POST /hook`), "Kapat" (`DELETE /hook`), "Şimdi yayınla" (`POST /deploy`, onaylı), "Ayrıntı". WordPress ve statik siteler için API Git dağıtımı sunmaz; bunlar tabloda tek "Git dağıtımı bu türde yok" satırında toplanır.
- Parola ve webhook secret'ı yalnız bir kez Modal'da gösterilir, panelde saklanmaz; "Kopyala"dan sonra ekrandan silinir, Modal kapanınca state'ten atılır. Değerler denetim kaydına yazılmaz.
- Roller: yönetici tam; izleyici salt okunur (aç, sıfırla, etkinleştir ve yayınla gizli, secret hiç görünmez); müşteri yalnız kendi siteleri. SFTP ve hook yazma uçları yalnız oturumla çalışır (API token'ı kabul edilmez). Askıdaki sitede eylemler kapalıdır.
- Yeni backend yoktur. v2 (ertelendi): deploy geçmişi/günlüğü, dal seçimi, SSH deploy anahtarı, geri alma.

## Alan adları ve SSL ekranı

Menü: Web > Alan adları ve SSL. İki sekme:

- **SSL sertifikaları:** `GET /ssl` ile `GET /sites` ve `GET /sites/{id}/domains` eşleştirilir; alan adı, veren, bitiş, kalan gün, durum (geçerli / yakında bitiyor / süresi doldu / bekliyor) ve site bağlantısı gösterilir. Yönlendirme takma adları "takma ad" olarak listeye katılır. "Bekliyor" satırında teşhis kartı: A kaydı sunucu IP'sine eşleşiyor mu (Cloudflare bağlıysa), 80/443 güvenlik duvarında açık mı, Let's Encrypt hız sınırı notu. Müşteri yalnızca kendi sitelerinin (ve takma adlarının) sertifikalarını görür.
- **Yönlendirme (takma ad) alan adları:** site seçip takma ad ekleme, kaldırma (alan adını yazdırma onayıyla) ve tüm takma adların tek tablosu.

Yeniden dene / yenile: `POST /sites/{id}/ssl/retry` (yalnızca yönetici oturumu; token kullanamaz). Agent `ssl.retry` Caddy yapılandırmasını doğrulayıp yeniden yükler, mevcut sertifika deposuna dokunmaz; yanıt `{cert, steps}`. Aynı alan adı için 5 dakikada 1 (aşılırsa 429 + `Retry-After`). Denetim kaydı: `ssl.retry`. Askıdaki sitede reddedilir.

Kapsam dışı (ertelendi): elle/ticari sertifika yükleme, wildcard, zorla HTTPS/HSTS anahtarı, yola dayalı 301/302 kuralları, özel hata sayfaları, alt alan/park alan adı.
