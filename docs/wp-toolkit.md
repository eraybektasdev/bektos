# WordPress Toolkit

Yalnız **WordPress siteleri** için dört araç. Ekran: sol menü **Web → WordPress Toolkit** (site sayfasındaki WordPress sekmesinin "Araçlar" kartından da açılır; site önceden seçili gelir). Hepsi tiplenmiş ajan işlemidir (`wpkit`: `internal/agent/wpkit.go`, doğrulama `internal/sites/wpkit.go`, güncelleme politikası `internal/store/wp_policy.go`, API `internal/api/wpkit.go`); serbest wp-cli komutu ya da SQL çalıştırılmaz. wp-cli her zaman site kullanıcısı olarak, `--skip-plugins --skip-themes` ile (bozuk bir eklenti araçları kilitlemesin diye) çalışır; yalnızca "site hâlâ yükleniyor mu" denetimi eklenti ve temalarla yüklenir.

Rol kuralları: yönetici her şeyi yapar; müşteri yalnız kendi sitelerinde; izleyici yalnız okur. Askıdaki sitede değiştiren işlemler 400 döner (önizleme ve okuma çalışır).

## 1. Güncelleme politikası (otomatik küçük sürüm)
- Site başına bir politika: **açık/kapalı**, **çekirdek** (`off` dokunma, `minor` yalnız küçük sürümler (önerilen), `all` büyük sürüm dahil), **eklentiler** ve **temalar** (aç/kapa), **sıklık** (`daily` her gün, `weekly` haftada bir + gün), **saat** (0-23, **UTC**).
- Zamanlayıcı yedek zamanlayıcısı gibi çalışır (`Server.StartWPPolicyScheduler`, dakikada bir bakar). Politika ilk açıldığında "son çalışma" şimdiye ayarlanır (hemen çalışmaz); kaçırılan zaman (panel kapalıyken, askıdayken) geri açılınca **bir kez** çalışır, birikmez.
- Çalıştığında **yalnızca bekleyen bir güncelleme varsa** iş yapar: `wp core check-update` (`minor` için `--minor`) ve eklenti/tema `update` listesine bakar. Hiçbiri yoksa yedek bile alınmaz (`last_status: nothing`). Varsa mevcut korumalı güncelleme akışı çalışır: **tam yedek** → çekirdek (küçük sürümde `--minor`) → `update-db` → eklentiler → temalar → site eklenti ve temalarla yüklenerek denetlenir → sorun varsa **yedekten geri yüklenir** (`last_status: failed`, bildirim). Başarılıysa `ok`.
- Askıdaki ve WordPress olmayan siteler atlanır (`skipped`). Başarısızlık `wp_update` bildirim olayını tetikler (kritik; Bildirimler ekranında, bkz. [notifications.md](notifications.md)).
- **`core: "all"` onay ister:** tek sitede `confirm_domain`, toplu uygulamada `confirm: "major"`. Büyük sürümler eklenti/tema uyumsuzluğuyla siteyi bozabilir; bozulursa yedekten dönülür ama o sürede site kesinti yaşar.
- **Şimdi çalıştır** kayıtlı politikayı hemen uygular (aynı korumalı akış).
- **Toplu:** `GET /wp/update-policy` tüm WordPress sitelerini ve politikalarını listeler; `PUT /wp/update-policy` (yalnız yönetici, kısıtsız token da kullanabilir) aynı ayarı birden çok siteye ya da `all:true` ile hepsine yazar; her sitenin son çalışma bilgisi korunur. Yanıt `{applied[], skipped[]}`.

## 2. Eklenti ve tema arama / kurma (wordpress.org)
- Arama: `wp plugin|theme search` (sayfa başına 12). Yanıttaki ad/açıklama HTML'den temizlenir; slug biçimi dışındaki sonuçlar atılır; her sonuç için sitede **kurulu mu / etkin mi** bilgisi eklenir. En az 2, en çok 100 karakter; `-` ile başlayamaz.
- Kurma yalnızca **wordpress.org adıyla (slug)** yapılır: `^[a-z0-9][a-z0-9-]{0,99}$`. Adres (`https://…`), zip yolu, nokta, eğik çizgi geçmez; ek seçenek geçirilemez. İsteğe bağlı `version` (`1.5`, `2.0.1` biçimi). Premium (ücretli) eklentiler wordpress.org'da olmadığı için bu yolla kurulamaz.
- `activate:true` ise etkinleştirmeden önce ve sonra site yüklenme kodu karşılaştırılır: etkinleştirme siteyi bozarsa **geri alınır** (eklenti: devre dışı bırakılıp silinir; tema: önceki tema yeniden etkinleştirilip yeni tema silinir) ve hata adımlarıyla döner. `activate:false` yalnızca kurar.
- Zaten kurulu olan yeniden kurulmaz (400). Olmayan ad wp-cli'nin hatasıyla döner ve hiçbir şey kurulmaz.
- Kurulum **yalnızca tarayıcı oturumuyla** yapılır (token 403): üçüncü taraf kod çalıştıran bir işlemdir. Token yalnızca **arayabilir** (`search_wp_extensions`).

## 3. WordPress kullanıcıları
- **Liste** (`GET …/wp/users`): en çok 200 kullanıcı (toplam sayı ayrıca), kimlik, giriş adı, e-posta, ad, roller, kayıt tarihi ve sitede var olan roller. **Parola hash'i hiç okunmaz.** Token okuyabilir.
- **Parola sıfırlama** (`POST …/wp/users/{uid}/password`, yalnız oturum): rastgele 20 karakterlik yeni parola üretilir, kullanıcının açık oturumları kapatılır, e-posta **gönderilmez**. Parola yalnızca **bu yanıtta** döner; panelde saklanmaz, denetim kaydına/günlüğe/adımlara/hata iletisine yazılmaz. Parola wp-cli'ya **stdin** ile gider (komut satırında görünmez). `confirm_domain` zorunludur.
- **Rol değiştirme** (`POST …/wp/users/{uid}/role`, yalnız oturum): rol sitede var olan rollerden biri olmalı; kullanıcının tüm rolleri tek bu rolle değiştirilir (`wp user set-role`). Aynı rol reddedilir. **Yönetici rolünü vermek ya da yöneticiden almak `confirm_domain` ister.** **Sitenin son yöneticisi düşürülemez** (önce başka bir yönetici atayın).
- Denetim kaydı: `wp.user.password` (yalnız kullanıcı kimliği), `wp.user.role` (giriş adı ve yeni rol).

## 4. Arama-değiştirme (staging için, serialize güvenli)
- `wp search-replace <ara> <değiştir> --all-tables-with-prefix --skip-columns=guid --report-changed-only [--precise]`. WordPress'in serialize ettiği değerler (ayarlar, widget'lar, sayfa oluşturucu verileri) wp-cli tarafından çözülüp değiştirilip yeniden serialize edilir; `s:N:"…"` uzunlukları bozulmaz. `--precise` (varsayılan açık) her sütunu PHP ile işler (daha yavaş, serialize veride daha güvenli). Yazıların `guid` sütununa dokunulmaz.
- En çok 5 çift. **Düz metin** aranır (düzenli ifade yok); aranan en az 4, en çok 500 karakter, boşluktan ibaret olamaz, denetim karakteri ve `-` ile başlangıç yok, aynı metin iki kez aranamaz.
- **Sitenin kendi alan adı başka bir adresle değiştirilemez** (site kendi adresinde çalışmaz olurdu). Canlı sitenin kopyasında adres değiştirmek için siteyi klonlayın ve **kopyada** çalıştırın; arayüzdeki "hızlı doldur" `https://kaynak → https://hedef`, `http://kaynak → https://hedef`, `//kaynak → //hedef` çiftlerini birlikte yazar.
- **Önizleme** (`dry_run:true`): `--dry-run`, hiçbir şey değişmez, yedek alınmaz, kilit tutulmaz; tablo/sütun/sayı ve "SQL" ya da "PHP (serialize güvenli)" türü döner (en çok 200 satır; toplam sayı doğru). Token yalnızca önizleme yapabilir.
- **Uygulama** yalnız tarayıcı oturumuyla ve `confirm_domain` ile: tam yedek → değiştirme → `cache flush` → site yüklenme denetimi; sorun olursa **yedekten geri yüklenir**. Arayüz, aynı ayarlarla önizleme yapılmadan "Uygula"yı açmaz.
- Denetim kaydı `wp.searchreplace` yalnızca çift sayısı ve toplamı yazar, değiştirilen metinleri tam olarak yazmaz.

## API
Hepsi `sites` kaynağına girer (site kısıtlı token yalnız kendi sitesi; müşteri kendi siteleri; izleyici yalnız okur). Toplu `/wp/update-policy` kaynağı olmayan bir yoldur: yalnız kısıtsız (`full`) token ve yönetici kullanır. Hatalar `400 {"error": "…", "steps": […]}` (adımlar geri alma raporunu taşır).

| Yöntem ve yol | Açıklama |
|---|---|
| `GET /sites/{id}/wp/search?type=plugin\|theme&q=…&page=1` | `{items[], has_more, page}`; token okuyabilir |
| `POST /sites/{id}/wp/install` | `{type, slug, version?, activate?}`; **yalnız oturum** |
| `GET /sites/{id}/wp/users` | `{users[], total, roles[]}`; token okuyabilir |
| `POST /sites/{id}/wp/users/{uid}/password` | `{confirm_domain}` → `{login, password, steps}`; **yalnız oturum** |
| `POST /sites/{id}/wp/users/{uid}/role` | `{role, confirm_domain?}`; **yalnız oturum** |
| `POST /sites/{id}/wp/searchreplace` | `{pairs:[{search, replace}], precise?, dry_run?, confirm_domain?}` → `{replace:{dry_run,total,rows[]}, steps}`; token yalnız `dry_run:true` |
| `GET\|PUT /sites/{id}/wp/update-policy` | `{enabled, core, plugins, themes, freq, hour, weekday}`; yanıtta `configured`, `last_run`, `last_status`, `last_msg`, `next_run`; `core:"all"` için `confirm_domain` |
| `POST /sites/{id}/wp/update-policy/run` | Kayıtlı politikayı şimdi çalıştırır → `{nothing, steps}` |
| `GET /wp/update-policy` | Tüm WordPress siteleri ve politikaları |
| `PUT /wp/update-policy` | `{site_ids[]\|all, …politika, confirm?:"major"}` → `{applied[], skipped[]}`; yalnız yönetici/`full` token |

Denetim kaydı: `wp.install`, `wp.user.password`, `wp.user.role`, `wp.searchreplace`, `wp.policy`, `wp.policy.bulk`, politika çalıştırma (`wp.policy.run`); hata olursa `….failed`.

MCP araçları: `search_wp_extensions`, `list_wp_users`, `preview_wp_search_replace` (yalnız önizleme), `get_wp_update_policy`, `set_wp_update_policy` (bkz. [mcp.md](mcp.md)). Kurma, parola sıfırlama, rol değiştirme ve arama-değiştirmeyi **uygulama** bilerek MCP'de yoktur.

## Sınırlar
- Arama-değiştirme yalnız veritabanındadır; dosyalardaki (tema/eklenti kodu, `wp-config.php`) adresleri değiştirmez. Çok büyük veritabanlarında `--precise` dakikalar sürebilir (isteğin süresi sınırı 3 saat 10 dakikadır); bu sırada site kilidi tutulur.
- Politika yalnız wordpress.org'dan gelen güncellemeleri bilir; ücretli eklentilerin kendi güncelleyicileri `wp plugin update`ten çıkmıyorsa güncellenmez.
- Küçük sürüm kuralı WordPress'in sürüm numarasına bakar (`--minor`); eklenti ve temalar için "küçük sürüm" ayrımı yoktur (aç/kapa).
- Kullanıcı listesi 200 ile sınırlıdır; sayfalama ve kullanıcı oluşturma/silme yoktur (WordPress panosunu kullanın; tek tıkla giriş için bkz. [site-yonetimi.md](site-yonetimi.md)).
- Staging'e özel bir "sahne ortamı" yoktur: staging, klonlama özelliğiyle yapılan bir kopyadır ([clone.md](clone.md)).

## Sınama
`go test ./internal/sites ./internal/store ./internal/agent ./internal/api ./internal/mcp` (agent: wp-cli çıktılarını taklit eden sahte ana makine; arama temizleme, kurma ve geri alma, parola yalnız stdin'de, son yönetici, serialize değiştirme akışı ve geri yükleme, politika çalıştırma; API: doğrulama ajandan önce, rol ve token matrisi, onaylar, zamanlayıcı; ekran koruma testi `internal/api/wpkit_ui_guard_test.go`). Konteyner e2e: `test/e2e-wptoolkit.sh` (çıktı `test/e2e-wptoolkit.out`; gerçek wordpress.org ağıyla).
