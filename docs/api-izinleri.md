# Ayrıntılı API izinleri

Hesap → **API anahtarları** ekranı (Ayarlar'daki kart bu ekrana yönlendirir) → "Özel (kaynak bazında izinler)". Her kaynak için **Yok / Okuma / Okuma + yazma** seçilir; token yalnızca izin verilen
kaynaklara ve işlemlere ulaşır, gerisi `403` döner. "Salt okunur" ve "Tam yetki" seçenekleri eskisi gibi çalışır.

| Kaynak | Kapsadığı API yolları |
|---|---|
| sites | `/sites`, `/sites/{id}`, `/sites/{id}/dns-check`, deploy, logs, php, cron, cache, hook, protect, redirects (yönlendirme, özel hata sayfası, bakım modu), ipblock (IP engeli, izin listesi, hotlink), traffic (`/sites/{id}/traffic` tek site trafiği; salt okuma), `/catalog` (uygulama kataloğu: liste okuma; **kurma yalnızca yönetici oturumu ya da `sites:write` izinli kısıtsız token**, tek siteye kısıtlı token kuramaz), wp/* (WordPress Toolkit: arama, kullanıcı listesi, politika okuma/yazma token ile; **eklenti/tema kurma, parola sıfırlama, rol değiştirme ve arama-değiştirmeyi uygulama yalnızca oturumla**; toplu `/wp/update-policy` kaynaksız yoldur: yalnız yönetici ya da kısıtsız token), hosts (alt alan adı, park ve ek alan adı; `dns:true` ayrıca `dns` yazma izni ister), update, clone, push, sftp (ana giriş ve ek hesaplar `sftp/accounts*`: token yalnız listeyi okur, **oluşturma/parola/anahtar/silme yalnızca oturumla**), suspend/resume, `/import` |
| files | `/sites/{id}/files*` (dosya içeriği, `chmod`, `zip`, `unzip` ve çöp kutusu `files/trash*` dahil; çöp kutusunda **kalıcı silme ve boşaltma** `confirm_domain` ister) |
| database | `/sites/{id}/db*` (ek veritabanı `/db/extra*`: okuma token ile, yazma/parola yalnızca oturumla; veritabanı araçları: tablo listesi, bakım, yetki matrisi, uzak erişim listesi token ile; **döküm indirme, döküm yükleme, içe aktarma ve uzak hesap açma/silme yalnızca oturumla**; sunucu geneli `/system/db-remote` yalnızca yönetici oturumu) |
| backups | `/sites/{id}/backups*` (zamanlama `/backups/schedule`, gezinti `/backups/{ad}/files`, tekil geri yükleme `/backups/{ad}/restore-path`; **indirme `/backups/{ad}/download` yalnızca oturumla**), `/remote*` |
| security | `/sites/{id}/scan`, `malware-scan`, `quarantine`, `/security*` (`/security/scans` dahil), `/vuln*` |
| firewall / mail / dns / apps | `/firewall*`, `/mail*`, `/dns*`, `/apps*` (DNS kaydı düzenleme/toplu ekleme yalnızca oturumla; e-posta: durum, `/mail/usage` ve `/mail/check/{alan}` token ile okunur, kutu/kota/yönlendirme/otomatik yanıt/parola sıfırlama yalnızca oturumla) |
| server | `/system*`, `/updates*`, `/ssl`, `/audit`, `/notify*`, `/notifications*`, `/traffic*` (sunucu geneli trafik ve tüm siteler özeti `/traffic/sites`), `/services`, `/uptime`; PHP sürümü kurma/kaldırma `/system/php*` (yazma izni + yönetici; depo ekleme `/system/php/repo` yalnızca oturumla) |

- **Okuma**: yalnızca GET (ve yalnızca bakan tarama istekleri). **Okuma + yazma**: her şey.
- Kullanıcılar (düzenleme, askıya alma, oturumlar, giriş geçmişi dahil), token yönetimi, parola, 2FA ve asistan ayarları **hiçbir özel token'la** erişilemez (zaten yalnızca tarayıcı oturumu).
- Kaynak izinleri site bazında değildir; belirli sitelere kısıtlamak için aşağıdaki **Site kısıtı** kullanılır.
- MCP araçları aynı token'la çalışır; izin dışı araç çağrısı "403" hatası döner.
- Doğrulama: yol→kaynak eşlemesi ve izin kuralı birim testlerle, uçtan uca bir özel token (okuma/yazma/yasak yollar) API testiyle denendi.
  Eşleme elle yazıldığı için yeni bir uç eklenirse `internal/api/perms.go` güncellenmelidir; eşlenmeyen yollar varsayılan olarak **reddedilir**.

## Site kısıtı

Token oluştururken (`POST /api/v1/tokens`) isteğe bağlı `sites: [id, ...]` alanı verilirse token yalnızca bu sitelere erişir. Kısıt, `read`, `full` ve `custom` kapsamlarının hepsine ek bir eksen olarak uygulanır; kaynak izinleriyle birlikte (VE) değerlendirilir.

- `GET /sites` yalnızca izinli siteleri döndürür; `GET /me` izinli site listesini gösterir.
- `/sites/{id}/...` altındaki tüm uçlar (dosya, veritabanı, yedek, cron, WordPress, tarama vb.) yalnızca izinli id'ler için çalışır; başkaları 403 döner.
- Varsayılan red: site yolu olmayan uçlar (`/system*`, `/traffic`, `/ssl`, `/audit`, `/updates`, `/security`, `/vuln`, `/remote`, `/firewall`, `/mail`, `/dns`, `/apps`, `/import` vb.) kısıtlı token'a kapalıdır; bunlar tüm siteleri sızdırabilir.
- Site oluşturma, silme, klonlama, push ve askıya alma/geri açma kısıtlı token için reddedilir. Sonradan açılan siteler otomatik kapsama alınmaz.
- Kısıt `token_sites` tablosunda tutulur (yabancı anahtar, `ON DELETE CASCADE`): site silinince kayıt de silinir. İzinli sitelerin hepsi silinse bile token kısıtlı kalır, hiçbir siteye erişemez (boş liste kısıtsız demek değildir); site id'si yeniden kullanılsa da erişim vermez.
- Oluşturma: boş liste veya var olmayan site 400 döner. Denetim kaydına `sites=1,2` yazılır.

## Son kullanma tarihi ve IP kısıtı

Her token (`read`, `full`, `custom`; site kısıtlı olsun olmasın) iki ek sınır alabilir. Sınırlar kapsam, kaynak matrisi ve site kısıtıyla birlikte (VE) uygulanır; hiçbiri diğerini gevşetmez ve **kapsam denetiminden önce** değerlendirilir (reddedilen istek, yolun var olup olmadığı gibi ayrıntı sızdırmaz).

| Alan | Anlam | Hata |
|---|---|---|
| `expires_at` | RFC 3339 zaman (ör. `2027-01-31T23:59:59Z`). Gelecekte ve en çok 5 yıl sonrasında olmalı; verilmezse süresiz. | Süre dolunca her uç `401 token süresi dolmuş` |
| `allowed_ips` | IP veya CIDR listesi (IPv4/IPv6, en çok 50). Boş/yok = her yerden. | İzinli aralık dışından `403 bu token bu IP adresinden kullanılamaz` |

- **Oluşturma:** `POST /api/v1/tokens` gövdesine `expires_at` ve `allowed_ips` eklenir. Girdi doğrulanır: bozuk tarih, geçmiş/çok uzak tarih, bozuk IP/CIDR, `0.0.0.0/0` ve `::/0` ("her yer" kısıt sayılmaz), 50'den fazla girdi `400` döner. Çıplak IP `/32` ya da `/128` olur, CIDR ağ adresine maskelenir (`10.1.2.3/8` → `10.0.0.0/8`), IPv4-eşlemeli IPv6 (`::ffff:1.2.3.4`) IPv4'e indirgenir, yinelenenler atılır.
- **Değiştirme:** `PATCH /api/v1/tokens/{id}` (yalnızca yönetici oturumu): `{"expires_at": "<RFC3339>" | ""}` (boş = süresiz yap), `{"allowed_ips": [...]}` (`[]` = kısıtı kaldır), `{"perms": {...}}` (yalnızca `custom` token). Alan yoksa o ayara dokunulmaz; en az bir alan şart, bilinmeyen alan `400`. Süresi dolmuş token yeni bir tarihle yeniden açılabilir. Kapsam ve site kısıtı sonradan değişmez (yeni token açıp eskisini iptal edin). Hiçbir token bu uca ulaşamaz.
- **Listeleme:** `GET /api/v1/tokens` her token için `expires_at`, `allowed_ips` ve süresi dolmuşsa `expired: true` döndürür. `GET /api/v1/tokens/resources` izin matrisi kataloğunu (`resources[{key,label,paths}]`), istek yapanın panelce görünen IP'sini (`client_ip`), `trust_proxy` ve `max_ips` değerlerini verir (arayüz bundan çizilir; yalnızca oturum).
- **İstemci IP'si:** panelin `clientIP` değeri kullanılır. Ters vekil (Caddy) önündeyse `paneld -trust-proxy` ile çalışmalıdır; o zaman yalnızca eş adres loopback ise `X-Forwarded-For`'un **en sağdaki** değeri (kendi vekilimizin eklediği) esas alınır, istemcinin gönderdiği sol değerler ve loopback olmayan eşlerin başlığı yok sayılır. `-trust-proxy` yokken vekil arkasında her istek `127.0.0.1` görünür; arayüz bu durumu uyarır. Çözülemeyen adres reddedilir.
- **Denetim:** `token.create` ve `token.update` (değişen alanlar: `expires=…`, `ips=…`, `perms:…`) kayda geçer. Reddedilen kullanım `token.auth.failed` olarak (kimlik `token:<ad>`, neden "süresi doldu" / "izinli IP listesi dışında", IP sütunu dolu) yazılır; aynı token/neden/IP için 10 dakikada en çok bir satır (kayıt seli olmaz).
- **Hız sınırı:** süresi dolmuş ya da yanlış IP'den gelen istek geçerli bir sırla yapıldığı için giriş hız sınırına **sayılmaz** (yanlış yapılandırılmış bir betik yöneticinin girişini kilitlemesin). Bilinmeyen token denemeleri eskisi gibi 10 dakikada 10 ile sınırlıdır.
- **Son kullanım zamanı:** yalnızca süre, IP, kapsam ve site denetimlerinin hepsini geçen istek `last_used` değerini günceller; reddedilen istek etkinlik gibi görünmez.
- **MCP / asistan:** MCP aynı token'la çalışır; süresi dolan token `panel HTTP 401`, IP dışı `403` alır. Asistanın kendi içsel okuma token'ı süresiz ve IP kısıtsızdır, kullanıcıya gösterilmez.
- **Taşıma:** eski veritabanları açılışta `expires_at` ve `allowed_ips` sütunlarını alır; mevcut token'lar süresiz ve kısıtsız kalır.

Arayüz: Hesap → API anahtarları. Yeni anahtar penceresinde ad, kapsam, kaynak başına **Yok / Okuma / Okuma + yazma** matrisi ("hepsi okuma"/"hepsini kapat" kısayolları), site kısıtı, son kullanma (90 gün varsayılan, 7/30/365 gün, tarih ya da süresiz) ve IP listesi ("şu anki IP'mi ekle") bulunur. Süresiz seçimi ve süresiz+IP kısıtsız tam yetki uyarılır. Tabloda her anahtarın kapsamı, IP kısıtı, kalan süresi ve son kullanımı görünür; "Sınırları düzenle" PATCH'i, "İptal et" (onaylı) silmeyi çağırır. Anahtar değeri yalnızca oluşturulurken bir kez gösterilir.

Doğrulama: `internal/api/tokens_access_test.go` (CIDR/IP/süre ayrıştırma tabloları, vekil başlığı sahteciliği, IPv6, dolmuş token'ın hiçbir uca açık olmaması, PATCH ile uzatma/daraltma, sınırların birlikte VE'lenmesi, token'ın kendi sınırını değiştirememesi, viewer reddi, hız sınırı etkileşimi), `internal/store/tokens_test.go` (eski veritabanı taşıması, güncelleme, `last_used`) ve konteynerde gerçek panelle `test/e2e-tokens2.sh` (Caddy üzerinden sahte `X-Forwarded-For`, gerçek süre dolumu, matris, site kısıtıyla birlikte, denetim kaydı).

Bayi uçları (`/resellers*`) kaynak eşlemesinde yoktur: özel (custom) ve salt okunur (read) token'lar bu adreslere giremez (okuma dahil); yalnız tam yetkili token okur/değiştirir (hesap açma/silme yalnız oturum). Bkz. [bayiler.md](bayiler.md).
