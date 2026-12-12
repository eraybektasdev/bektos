# Alt alan adları, park alan adları ve ek alan adları

Bir siteye ek adresler: ekran **Alt alan adları ve takma adlar** (sol menü, "Web" grubu) ya da Site sayfası → **Alan adları** sekmesi → "Alt alan adları, park ve ek alan adları". Üç tür vardır:

| Tür | Anlamı | Belge kökü | `www` |
|---|---|---|---|
| `subdomain` (alt alan adı) | Ana alan adının altında (`blog.ornek.com`) | Kendi klasörü (`public/<klasör>`) | yok |
| `parked` (park alan adı) | Başka bir alan adı; ana sitenin AYNI içeriğini sunar, adres çubuğunda kendi adı kalır | seçilmez (sitenin kendisi) | `www` → ada 301 |
| `addon` (ek alan adı) | Başka bir alan adı; siteye ait AYRI bir klasörle yayınlanır | Kendi klasörü (`public/<klasör>`) | `www` → ada 301 |

Hepsi sitenin kendi sistem kullanıcısı ve PHP havuzu (WordPress) ya da uygulama süreciyle çalışır; ayrı kullanıcı ya da veritabanı açılmaz (ayrı bir WordPress için Veritabanları ekranından ek veritabanı oluşturun).

## Nasıl çalışır
- Her adres kendi küçük Caddy dosyasıdır: `/etc/caddy/sites/<ad>.caddy`. Sitenin kendi vhost'una dokunulmaz (öteki özellikler onu bulup düzenler). Gövde sitenin türüne göre aynı şablondan üretilir (WordPress: PHP-FPM + önbellek/güvenlik başlıkları; statik: dosya sunucusu; uygulama: ters vekil), belge kökü değiştirilir. Sitede günlük ve WAF açıksa adres için de açılır.
- Dosyanın **ilk satırı yönetilen işarettir** ve tek gerçek kaynaktır: `# bektOS host kind=<tür> site=<ana alan> host=<ad> [root=<klasör>] [www=1]`. Liste tek `grep` ile bu satırlardan okunur; her satır okunurken yeniden doğrulanır (elle bozulmuş ya da başka siteye ait satır listede görünmez, sitenin dosyasını da etkilemez).
- Her yazmada: dosya yazılır → `caddy validate` → `systemctl reload caddy`. Doğrulama ya da yeniden yükleme başarısızsa dosya (ve bu işlemin açtığı klasör) **eski haline döner**; hata API'den döner.
- **SSL:** Caddy'nin otomatik sertifikasıdır; adresin A kaydı bu sunucuya yönlenince alınır (jokersiz: her adres ayrı sertifika). Ekranda her adres için sertifika durumu, DNS denetimi ve "SSL'yi yeniden dene" (yönetici) vardır. Yeni adres `GET /sites/{id}/dns-check` ve SSL sayfalarında da görünür.
- **DNS otomasyonu (Cloudflare bağlıysa):** ekleme sırasında `dns:true` ile adresin (park/ek alan adı için `www` ile birlikte) A/AAAA kaydı bu sunucunun IP'sine, proxy kapalı olarak oluşturulur ya da güncellenir; kaldırırken `dns=1` ile yalnızca **bu sunucuyu gösteren** A/AAAA kayıtları silinir (başka yere işaret eden kayıtlar ve diğer türler korunur, adımlar bunu söyler). Adres eklendiği hâlde DNS yazılamazsa yanıt 200'dür ve `dns_error` taşır (adres durur, DNS'i elle düzeltin ya da DNS ekranından yeniden deneyin).

## Belge kökü seçimi
- Alt alan adı ve ek alan adı için seçici üç seçenek sunar: **yeni klasör** (varsayılan: adresin adı, örn. `public/blog.ornek.com`), **var olan klasör** (public altındaki 2 düzeye kadar klasörler) ya da **elle yazılan** klasör adı (`blog`, `siteler/blog`).
- Klasör adı: harf, rakam, `. _ -`; en fazla 4 düzey ve 100 karakter; `..`, boş parça, `/` ile başlama ve nokta ile bitme yoktur. WordPress'in çekirdek klasörleri (`wp-admin`, `wp-content`, `wp-includes`) belge kökü olamaz.
- Klasör yoksa site kullanıcısı sahipliğinde (`0750`) açılır ve içine örnek bir `index.html` konur; ikisi de sembolik bağlantı izlemeyen dosya tanıtıcılarıyla yapılır (root ajan, site kullanıcısının koyduğu bir bağlantı üzerinden başka yere yazamaz). Zincirdeki bir parça **sembolik bağlantı** ya da dosyaysa, ya da gerçek yol public klasörünün dışına çıkıyorsa reddedilir (site başka sitenin dosyalarını belge kökü yapamaz).
- Klasörler sitenin `public` altındadır: dosya yöneticisi, SFTP ve yedeklerde görünür; ana adresten de `/klasör` yoluyla erişilebilir (ayrı bir izolasyon değildir).
- Belge kökü sonradan değiştirilebilir (`PUT`); önceki klasördeki dosyalar silinmez.
- Uygulama (Node.js / Next.js) sitelerinde belge kökü yoktur; yalnızca **park alan adı** eklenebilir (aynı uygulamaya vekil).

## Girdi doğrulaması
Doğrulama API'de ve ajanda ayrı ayrı yapılır (`sites.NormHostName`, `sites.NormHostRoot`); Caddy söz dizimine yalnızca bu doğrulamadan geçmiş değer girer.
- **Ad:** küçük harfe çevrilir; geçerli bir alan adı olmalı (IP adresi, joker `*`, `_`, port, yol, boşluk reddedilir). API tam adı ister (`blog.ornek.com`; ekran yalnız etiketi `blog` yazdırıp tamamlar); alt alan adı ana alan adının altında olmalıdır (çok düzeyli `a.b.ornek.com` kabul edilir). Park ve ek alan adı ana alan adının altında olamaz (alt alan adı olarak ekleyin), sitenin kendi adı ve `www.` karşılığı olamaz. **Başka sitenin alan adı:** müşteri/bayi, adı bu panelde başka bir sitenin ana alan adı olan ya da onun altında kalan bir alt alan adı ekleyemez (403; `blog.ornek.com` ayrı bir siteyse `x.blog.ornek.com` ana siteye eklenemez, o sitenin ek adresi olur). **Yönetici ve tam yetkili token** bunu bilerek yapabilir: park/ek alan adı olarak başka sitenin alt alan adını eklemek, o adla ayrı bir site açmakla aynı yetkidir (sunucu yalnızca birebir aynı adın zaten kullanılıp kullanılmadığına bakar).
- **Çakışma:** ad bu sunucuda zaten başka bir sitede, yönlendirme (takma ad) olarak, webmail/panel adresi ya da başka bir ek adres olarak kullanılıyorsa reddedilir (`www.` karşılığı dahil). Aynı ad yeni bir site olarak da kurulamaz ve klonlanamaz (ad ayrılmıştır); site silinince adresleri de gider.
- **Sınır:** site başına en fazla **25** ek adres.
- Tür ve belge kökü uyumu: park alan adında `root` verilirse 400.

## İzinler
| İşlem | Kim |
|---|---|
| Listeleme | siteye erişimi olan herkes (izleyici ve müşteri dahil) |
| Alt alan adı ekleme / belge kökü / kaldırma | yönetici, müşteri (kendi sitesi), tam yetkili ya da `sites:write` token; izleyici yalnız okur |
| Park / ek alan adı ekleme / kaldırma | yalnızca yönetici oturumu ya da token (başkasının alan adını bir siteye bağlamak ev sahibi kararıdır, müşteri yapamaz: 403) |
| `dns:true` (Cloudflare kaydı yazma) | yönetici oturumu, tam yetkili token ya da `dns:write` izinli özel token; aksi hâlde 403 |
| Askıdaki site | yazma reddedilir (400, "site askıda; önce geri açın") |

Kaynak: `sites` (`/sites/{id}/hosts`); site kısıtlı token yalnızca kendi sitesinde çalışır. Ayrıntı: [api-izinleri.md](api-izinleri.md).

## Kaldırma
- Adres yazılarak onaylanır (`confirm_host`); onay yoksa API 400 döner. Arayüz adresi yazdırır.
- Yalnızca Caddy dosyası silinir: ziyaretçiler adrese artık ulaşamaz. Belge kökündeki dosyalar **silinmez**. Tek istisna: klasörde yalnızca bu özelliğin yazdığı **değiştirilmemiş örnek `index.html`** varsa ve başka adres aynı klasörü kullanmıyorsa boş klasör temizlenir. Adımlar ne yapıldığını söyler.

## Askıya alma ve silme
- Site askıya alınınca ek adresler de 503 askı sayfasını gösterir (işaret satırı kalır, liste çalışır); özgün dosyalar yalnız kök okuyabilen `/var/lib/bektos/suspended/<site>.hosts/` altında saklanır, geri açınca olduğu gibi döner. Askı sırasında ek adres eklenip kaldırılamaz.
- Site silinince (ve askıdaki site silinince) ek adresleri ve saklanan kopyaları da silinir.

## Bilinen sınırlar
- Park ve ek alan adları ana sitenin **yönlendirme kurallarını, dizin korumasını ve bakım modunu devralmaz** (bunlar ana vhost'a yazılır); bakım açıkken ek adresler normal çalışır. Alt alan adı da aynı şekilde ana adresin ayarlarından bağımsızdır.
- WordPress, `siteurl` ayarındaki ana adrese kanonik yönlendirme yapabilir; park alan adında adres çubuğu ana adrese dönebilir. Tam çok alan adlı WordPress için ek alan adına ayrı bir WordPress kurun.
- Jokersiz sertifika: `*.ornek.com` desteklenmez, her alt alan adı ayrı eklenir.
- Cloudflare proxy (turuncu bulut) açık kayıtlar için sertifika alımı zorlaşabilir; otomasyon kaydı proxy kapalı yazar, DNS denetimi proxy durumunu gösterir.
- Klonlama ve canlıya aktarma ek adresleri taşımaz.

## API
Hepsi `sites` kaynağına girer. Hatalar `400 {"error": "…"}` (yetki `403`, bulunamadı `404`).

| Yöntem ve yol | Açıklama |
|---|---|
| `GET /sites/{id}/hosts[?dns=1]` | `hosts[]` (`host`, `kind`, `root`, `docroot`, `www`, `cert`, `dns`), `info` (`site_kind`, `docroots`, `public`, `dirs`), `suspended`, `server_ip`, `dns_automation`, `can_manage_domains`, `limits` |
| `POST /sites/{id}/hosts` | `{kind, host, root?, dns?}` |
| `PUT /sites/{id}/hosts` | `{host, root}` belge kökünü değiştirir |
| `DELETE /sites/{id}/hosts?host=…&confirm_host=…[&dns=1]` | Adresi kaldırır |

Yazma yanıtları listeyi ve `steps` döner; `dns` istenmişse `dns_steps` ve (başarısızsa) `dns_error` ekler. Denetim kaydı: `host.add`, `host.root`, `host.delete`, `dns.point`, `dns.unpoint` (hata olursa `….failed`).

MCP araçları: `list_hosts`, `add_host`, `set_host_root`, `delete_host` (bkz. [mcp.md](mcp.md); `delete_host` `confirm_host` ister).

## Sınama
`go test ./internal/sites ./internal/agent ./internal/api ./internal/mcp` (agent: sahte ana makineyle her tür için dosya üretimi, belge kökü güvenliği, Caddy hatasında geri alma, askı, silme, ad ayırma; API: doğrulama, roller, token, DNS otomasyonu, denetim); konteynerde gerçek Caddy ve PHP ile `test/e2e-hosts.sh`.
