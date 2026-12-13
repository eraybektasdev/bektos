# E-posta yönetimi (kota, yönlendirme, otomatik yanıt, parola sıfırlama, DNS denetimi)

Posta kutuları, takma adlar, DKIM ve webmail zaten vardı (`mail.md`, `webmail.md`). Bu sayfa onlara eklenenleri anlatır. Ekran: **Web → E-posta yönetimi** (4 sekme: *Kutular ve kota*, *Yönlendirme*, *Otomatik yanıt*, *SPF / DKIM / DMARC*). Kutu/alan adı ekleme ve kurulum **E-posta** sayfasında kalır.

## Ne vardı, ne eklendi
| İstek | Önceden | Şimdi |
|---|---|---|
| Kutu kotası ve kullanımı | yoktu | kota (MB) ve disk kullanımı |
| Yönlendirme (forwarder) | yalnız **takma ad** (gerçek kutusu olmayan adres → bir hedef) ve "tümünü yakala" | **mevcut kutu** için 1-5 hedef, isteğe bağlı kopya kutuda kalır |
| Otomatik yanıt | yoktu | Sieve `vacation` (konu, metin, son gün, tekrar aralığı) |
| Parola sıfırlama | yönetici elle yeni parola yazabiliyordu (`PUT /mail/boxes`) | **panelin ürettiği** rastgele parola, bir kez gösterilir; açık oturumlar kapanır (elle parola belirleme de duruyor) |
| SPF/DKIM/DMARC durumu | gereken kayıtlar listeleniyordu, DNS'te var mı bakılmıyordu | DNS sorgusuyla denetim + MX, posta adı A kaydı, PTR |

Tüm işlemler tek tiplenmiş ajan işlemidir (`sites.MailOp`; doğrulama `internal/sites/mail.go` ve ajanda). Arka uç `internal/agent/mailx.go`.

## Kota ve kullanım
- Kutu başına **MB** cinsinden kota; `0` = sınırsız, en çok 1 048 576 MB. Kutu oluştururken ya da sonradan verilir (`quota_mb`).
- Uygulama **Dovecot'un `quota` eklentisiyle** yapılır (`quota = maildir:User quota`, kural kutu başına `userdb_quota_rule` olarak `/etc/dovecot/bektos-users` içinde). Kota dolunca LMTP `552 5.2.2 Quota exceeded` döner (Postfix göndericiye geri ileti yollar), IMAP yeni ileti kaydetmez; silme çalışır. Çöp kutusuna `+10%` pay verilir.
- **Eski kurulumlar:** `dovecot.conf` panelce üretilir; kota/Sieve eklentisi eski sürümde yoktu. İlk değişiklikte (ör. bir kutunun kotası) dosya yeniden yazılır, `userdb` `static`'ten `passwd-file`'a geçer ve **Dovecot yeniden başlar** (açık IMAP oturumları bir an kesilir). Yeni dosya doğrulanmazsa (`doveconf -n`) eskisi geri konur. Ekran, kota eklentisi yokken bunu uyarı olarak gösterir.
- **Kullanım** `du -sb` ile kutu klasörünün bayt boyutudur: **yaklaşık**; Dovecot'un kendi kota sayacından (maildirsize) biraz farklı olabilir. Ayrı uç (`GET /mail/usage`): kutu çoksa pahalıdır, `GET /mail` içinde gelmez. Ekran onu her açılışta kendiliğinden çağırır. `du` **ajan kilidinin dışında** çalışır (yedek, veritabanı, cron gibi öteki ajan işlemleri ölçüm boyunca beklemez) ve tüm alan adları için toplam **60 sn** sınırı vardır: aşılırsa hata döner, ekran bunu kutu listesinin üstünde gösterir. Aynı anda yalnız **bir** ölçüm çalışır; ikinci istek "zaten ölçülüyor" hatası alır (beklemez). Sonuç önbelleğe alınmaz.

## Yönlendirme
- Kutu başına en çok **5** hedef adres; hedefler tek ve düz adres olmalı (görünen ad, virgül, boru, satır sonu reddedilir). Hedef kutunun kendisi olamaz; kopya tutmak için **kopyayı kutuda sakla** seçilir.
- Postfix `virtual_alias_maps`'e yazılır: kopya tutulursa `ali@alan ali@alan, dis@x.com`, tutulmazsa `ali@alan dis@x.com` (o zaman posta kutuya hiç düşmez). "Tümünü yakala" varken yönlendirmesiz kutular kendilerine sabitlenir, yönlendirmeli kutular kendi satırlarını kullanır.
- **Döngü denetimi:** hedeflerden biri, bu sunucudaki başka yönlendirme/takma ad/"tümünü yakala" zinciriyle bu kutuya geri dönüyorsa kaydedilmez (derinlik 20). Aynı denetim ters sırada da yapılır: **takma ad ya da "tümünü yakala" eklenirken**, eklenen kural var olan bir yönlendirmeyle yeni bir döngü kapatıyorsa (ör. `veli` → `info@alan` yönlendirmesi varken `info` → `veli@alan` takma adı) kaydedilmez. **Silme de denetlenir:** posta kutusu ya da takma ad silinince o adres takma ad/"tümünü yakala" üzerinden çözülmeye başlar; bu yeni bir döngü kapatıyorsa silme reddedilir (önce yönlendirmeyi değiştirin). Kendi adına eşlenen adres (Postfix belgesine göre genişleme orada durur, bu durum denenmedi; ör. "tümünü yakala" → aynı alandaki olmayan bir ad) döngü sayılmaz: o posta "kullanıcı yok" diye geri döner.
- **Sınırlar:** SRS yok; yönlendirilen posta orijinal göndericinin SPF'iyle gelir ve hedef sağlayıcıda spam'e düşebilir. Yönlendirme gelen postanın tamamını dışarı taşıdığı için yalnız tarayıcı oturumuyla yapılır (token yapamaz).

## Otomatik yanıt
- **Pigeonhole (dovecot-sieve)** kullanır. İlk kayıtta paket `apt-get install -y dovecot-sieve` ile kurulur (internet gerekir) ve `dovecot.conf`'a sieve eklentisi eklenir (paket yokken eklenti dosyada olmaz: eksik eklenti LMTP'yi bozardı). Kutu başına betik `/var/vmail/<alan>/<ad>/.dovecot.sieve` (vmail, 0600).
- Alanlar: konu (en çok 200 karakter, tek satır), metin (en çok 2000, UTF-8, denetim karakteri yok), isteğe bağlı **son gün** (`YYYY-AA-GG`, UTC, geçmiş olamaz; Sieve `currentdate :zone "+0000"` ile UTC'ye göre değerlendirilir, sunucunun saat diliminden bağımsız), **tekrar aralığı** (aynı gönderene en çok 1-30 günde bir).
- Betik yalnız doğrulanmış alanlardan, `\` ve `"` kaçırılarak üretilir ve etkinleştirilmeden önce **`sievec` ile derlenip denetlenir**; geçmezse hiçbir şey değişmez. Kutuya yönlendirilen takma adlar `:addresses` listesine eklenir (aksi hâlde Pigeonhole o adrese gelen postaya yanıt vermez).
- Pigeonhole toplu postaya, posta listelerine ve otomatik iletilere yanıt vermez. Son gün geçince betik durur ama dosya kalır (ekran "süresi doldu" der); kapatınca betik silinir (yeni yapılandırma yüklendikten sonra).
- Kutuya yönlendirme yapılıyor ve kopya tutulmuyorsa posta kutuya ulaşmadığı için yanıt **gitmez**; işlem bunu uyarı olarak söyler.

## Parola sıfırlama
`POST /mail/boxes/reset {domain, local}`: panel 20 karakterlik (okunaklı alfabe, `crypto/rand`) parola üretir, bcrypt ile yazar, yeni yapılandırma yazılıp Dovecot yeniden yüklendikten **sonra** `doveadm kick` ile açık oturumları kapatır (önce kapatılsaydı istemci eski parolayla hemen yeniden bağlanabilirdi; yapılandırma reddedilirse kimse atılmaz) ve parolayı **yalnızca o yanıtta** döndürür (`Cache-Control: no-store`; denetim kaydına, komut satırına, durum dosyasına düz yazılmaz; sonraki `GET /mail` göstermez). Kullanıcıya e-posta gönderilmez.

## SPF / DKIM / DMARC denetimi
`GET /mail/check/{alan}` (yalnız posta sunucusuna ekli alan adları; salt okunur, token da okur). `dns_check.go`'nun çözümleyicisi, "bu sunucu" mantığı (`expectedIPs`, `fillDNSRows`) ve Cloudflare proxy denetimi (`markProxied`) yeniden kullanılır; TXT/MX/PTR sorguları eklendi. Her satır `ok | warn | fail | unknown`, bulunan ve beklenen değeri taşır:
- **MX:** posta sunucusu adını göstermeli (başka adı gösterirse ama o ad bu sunucuya çözülüyorsa da değerlendirme MX adına bakar: başka ad = `fail`).
- **Posta sunucusu adı (A):** bu sunucuya çıkmalı; **Cloudflare proxy açıksa** `fail` (SMTP/IMAP proxy'den geçmez).
- **SPF:** kayıt yok / birden fazla = `fail`. Tek kayıtta bu sunucunun yetkili olup olmadığına bakılır (`mx` + MX doğruysa, `a`, `ip4:/ip6:` sunucu IP'sini kapsıyorsa; yalnız `+` önekli mekanizmalar). Yetki yalnız `include:`/`redirect=` ile veriliyorsa **doğrulanamaz** (`warn`). Kapanış: `-all` ok, `~all` ok (not düşer), `?all`/yok `warn`, `+all` `fail`.
- **DKIM:** `bektos._domainkey.<alan>` TXT'sindeki `p=` anahtarı sunucudaki anahtarla **aynı mı**; farklı = `fail` (eski anahtar/yanlış kopya).
- **DMARC:** kayıt yok/çoğul/`p=` yok = `fail`; `p=none` = `warn` (yalnız izleme); `quarantine`/`reject` = `ok`.
- **PTR:** ayarlı sunucu IP'sinin ters DNS'i posta adı mı; yoksa/başkaysa `warn`. Sunucu IP'si girilmemişse `unknown` (Alan adı / DNS sayfasından girin).
- Sorgu hatası (zaman aşımı, SERVFAIL) "kayıt yok" sayılmaz: `unknown`.
- **Cloudflare'e yazma** (`POST /mail/dns`, var olan uç): bu işlemde iyileştirme: aynı adda **başka bir SPF ya da DMARC** varsa ikincisi **eklenmez** (iki SPF ikisini de geçersiz kılar); adım "eklenmedi, elle birleştirin" der.

## API ve MCP
| Uç | Yetki |
|---|---|
| `GET /mail`, `GET /mail/usage`, `GET /mail/check/{alan}` | okuma (yönetici, izleyici, `mail` okuma token'ı) |
| `PUT /mail/boxes/quota`, `POST /mail/boxes/reset`, `PUT /mail/forwards`, `DELETE /mail/forwards/{alan}/{ad}`, `PUT /mail/autoresponders`, `DELETE /mail/autoresponders/{alan}/{ad}` | **yalnız yönetici + tarayıcı oturumu** (token 403) |

MCP araçları (hepsi salt okunur): `get_mail` (kutular, kota, yönlendirme, otomatik yanıt, gereken DNS kayıtları; parola yok), `get_mail_usage`, `check_mail_auth` (SPF/DKIM/DMARC/MX/PTR denetimi). Kota, yönlendirme, otomatik yanıt ve parola sıfırlama MCP'de **bilerek yok**: mevcut e-posta politikası gereği değiştirme işlemleri yalnız insan oturumuyla yapılır (yönlendirme veri sızdırabilir, sıfırlama parola üretir).

Denetim kaydı: `mail.box.quota`, `mail.box.reset`, `mail.forward.set|delete`, `mail.auto.set|delete`. Parola, konu, ileti metni ve hedef adresler kayda yazılmaz.

## Geri alınabilirlik
Her değişiklik tek durum dosyasına (`/var/lib/bektos/mail/state.json`) yazılır, Postfix/Dovecot/Sieve dosyaları ondan yeniden üretilir. `doveconf -n`, `postfix check` ya da servis yeniden yükleme başarısız olursa **önceki durum ve dosyalar geri konur** ve hata döner (kutu/alan adı silme hariç: onlar veriyi zaten kaldırmıştır). Otomatik yanıt betiği yalnız yeni yapılandırma yüklendikten sonra silinir. Daha önce otomatik yanıtı olmayan bir kutu için yazılan yeni betik geri almada **silinir** (eski durum onu yeniden üretmediği için aksi hâlde Dovecot çalıştırmaya devam ederdi); yanıtı zaten olan kutunun eski betiği eski durumdan yeniden yazılır. Bu geri alma yalnız sahte-host testleriyle denendi.

## Sınırlar
- [E-posta yönetimi betiği](../test/e2e-mail2.sh) konteynerde ve VPS üzerinde geçici test alan adlarıyla kota, yönlendirme, otomatik yanıt ve DNS denetimi işlemlerini kapsadı. İnternet üzerinden giden posta teslimi doğrulanmadı.
- Aşağıdaki ayrıntılı kontroller bir Ubuntu 24.04 konteynerinde, gerçek Dovecot 2.3.21 + Pigeonhole ile (harita biçimi için ayrıca Postfix 3.8.6) denendi: panelin ürettiği `dovecot.conf` + `passwd-file` kullanıcı dosyası geçerli (`doveconf -n`), `doveadm user` kutu başına `quota_rule` döndürüyor, 5 MB'lık kotada 6 MB'lık ileti LMTP'de `552 Quota exceeded` alıyor, ürettiğimiz Sieve betikleri (tarihli ve tarihsiz) `sievec`'ten geçiyor (2026-12-07: `:zone "+0000"` eklenmiş tarihli biçim de atılabilir bir Ubuntu 24.04 konteynerinde Pigeonhole 2.3.21 `sievec` ve `sieve-test` ile denendi; `TZ=UTC+11` iken `:zone`'suz betik UTC'ye göre geçmiş son günde yanıt verdi, `:zone`'lu vermedi) ve LMTP teslimatında `vacation` eylemi çalışıyor (yanıtı yollayan `sendmail` konteynerde olmadığı için yanıt gönderimi "temporary error" verdi: **gerçek yanıt iletisinin ulaştığı görülmedi**).
- Yönlendirme harita biçimi aynı konteynerde gerçek Postfix 3.8.6 ile (LMTP üzerinden Dovecot'a bağlı) denendi: `ali@alan ali@alan, dis@x.com` iletiyi hem kutuya teslim etti hem dış adres için kuyruğa aldı; `ali@alan dis@x.com` yalnız dış adres için kuyruğa aldı, kutuya hiçbir şey düşmedi. Dış adrese gerçek teslim (internet, SPF/spam sonucu) denenmedi; bu teslimat deneyi VPS üzerinde tekrarlanmadı.
- `apt-get install dovecot-sieve`, eski kurulumun `dovecot.conf` yükseltmesi ve Dovecot yeniden başlatması gerçek sunucuda denenmedi; yalnız sahte-host testleri (`internal/agent/mailx_test.go`) var.
- DNS denetimi test alan adıyla çağrıldı. Gerçek bir posta alan adının DNS kayıtlarıyla doğrulanmadı. Sorgular panelin sunucusunun çözümleyicisiyle yapılır; önbellek/yayılım gecikmesi olabilir. SPF'te `include:` içine inilmez. Gerçek teslim sonucu (spam klasörü) ölçülmez.
- Kota Dovecot'un maildir++ sayacıyla uygulanır; mevcut büyük kutularda ilk hesaplama kutu ilk açıldığında/teslimatta yapılır. Kullanım ölçümü yaklaşıktır. Alan adı/alt alan kotası ve toplam kota yok.
- Otomatik yanıtta gönderen başına tekrar aralığı vardır ama yanıt için ayrı "From"/"Reply-To" ayarı yok; ileti Sieve'in varsayılan biçimindedir. Yanıt metni düz metindir.
- Webmail (Roundcube) kendi Sieve/yönlendirme ekranlarını bu özelliklerle bağlamaz: Roundcube'a ManageSieve eklenmedi; kullanıcılar bu ayarları panelden değil, yalnız yönetici üzerinden yapar.
- Arayüz Go testleriyle (`mailx_ui_guard_test.go`), `npm run build` ve `npm test` ile doğrulandı; ayrıca yerel dry-run panelde tarayıcıda, **sahte (elle yazılmış) API yanıtlarıyla** denendi (menü sırası ve simge, 4 sekme, parola sıfırlama onayı ve tek seferlik parola penceresi, DNS denetimi sonuç listesi). Gerçek bir posta sunucusunun verisiyle tarayıcıda denenmedi; kota, yönlendirme ve otomatik yanıt kaydetme düğmeleri sahte yanıtla tıklanmadı.

**Silme sırası (denetim 10. küme):** posta kutusu ve alan adı silinirken önce durum kaydedilir ve Postfix/Dovecot/OpenDKIM yapılandırması yazılıp doğrulanır; posta verisi (`/var/vmail/...`) ve DKIM anahtarları **en son** silinir. Eskiden veri önce silinip kayıt sonra yazıldığından disk dolu gibi bir hatada kutu kayıtta kalır ama iletileri gitmiş olurdu. Yapılandırma reddedilirse artık silme işlemleri de (diğerleri gibi) eski duruma tamamen geri alınır. Veri silinemezse işlem başarılı sayılır ama "UYARI" adımı hangi yolların elle silinmesi gerektiğini yazar. Sahte-host testli; gerçek Postfix/Dovecot'ta DENENMEDİ.
