# Denetim kaydı

Panelde yapılan her değiştirici işlem (giriş, site oluşturma/silme, askıya alma, yedek, SSL, token, parola değişimi vb.) `audit` tablosuna yazılır: kullanıcı (ya da `token:<ad>`), işlem adı, ayrıntı, **istemci IP adresi** ve zaman. Zamanlayıcı, izleme ve bildirim gibi arka plan işleri IP'siz yazılır (IP sütunu "—"). Token sınırları: `token.create`/`token.update` (süre, IP listesi, matris değişimi) ve reddedilen kullanım için `token.auth.failed` (süresi dolmuş token ya da izinli IP listesi dışı; aynı ret 10 dakikada bir yazılır, durum sütununda "başarısız" görünür). Bkz. `api-izinleri.md`.

Sol menüde **Sunucu > Denetim kaydı** ekranı (yönetici ve izleyici) bu kayıtları sunucu tarafında sayfalayarak gösterir.

## IP adresi

- Adres, bağlantının eş adresidir. `X-Forwarded-For` yalnızca `TrustProxy` açıkken ve eş adres loopback ise (Caddy arkasında) kullanılır; istemci başlığı sahteleyemez.
- IP, bu özellikten sonra yazılan kayıtlarda bulunur. Eski kayıtlar IP'siz kalır (açılışta `audit.ip` sütunu otomatik eklenir, veri kaybı olmaz).
- Webhook ile tetiklenen dağıtım (`site.deploy`) çağıran adresle kaydedilir.

## GET /api/v1/audit

Yetki: `server` kaynağı (tam yetkili/salt okunur token, ya da `server: read` içeren kısıtlı token). Siteye kısıtlı token'lar ve yalnız `sites` izni olanlar 403 alır; denetim kaydı tüm siteleri gösterebilir.

| Parametre | Anlam |
|---|---|
| `q` | işlem, ayrıntı, kullanıcı ve IP içinde alt dizgi (büyük/küçük harf duyarsız, en çok 200 karakter) |
| `actor` | kullanıcı adı, tam eşleşme (`token:ajan` gibi) |
| `action` | işlem adı, tam eşleşme; sonu `*` ise önek (`site.*`) |
| `status` | `ok` ya da `failed` (işlem adı `.failed` ile bitenler) |
| `ip` | IPv4/IPv6 adresi, tam eşleşme |
| `from`, `to` | unix saniye, RFC3339 ya da `YYYY-MM-DD` (UTC; yalnızca tarih verilen `to` o günü kapsar) |
| `domain` | alan adı tam sözcük olarak geçen kayıtlar (`a.com`, `data.com` ya da `mail.a.com` ile eşleşmez) |
| `order` | `desc` (varsayılan, yeniden eskiye) ya da `asc` |
| `page`, `per_page` | sayfalama; `per_page` 1-500, varsayılan 50 |
| `facets=1` | yanıta kullanıcı/işlem/IP seçenek listelerini ekler |
| `format=csv` | süzgeçlere uyan tüm kayıtlar CSV olarak (en çok 100000 satır; aşılırsa `X-Truncated: 1`) |

Yanıt biçimi:

- `page`, `per_page` ya da `facets` verilirse: `{"items":[{id,actor,action,detail,ip,at}], "total", "page", "per_page", "pages"[, "facets":{actors,actions,ips}]}`
- Hiçbiri verilmezse (eski istemciler, MCP varsayılanı): son 100 (alan adı süzgeciyle en çok 200) kaydın dizisi.
- Geçersiz parametre (`page=0`, `per_page=501`, bilinmeyen `status`, bozuk IP/tarih, `from > to`) 400 döner; hiçbir değer SQL'e birleştirilmez (hepsi bağlı parametre).

## CSV dışa aktarma

`format=csv` sütunları: `id, zaman_utc, kullanici, islem, durum, ip, ayrinti`. Dosya `Content-Disposition: attachment` ile iner. Elektronik tablo formülü enjeksiyonuna karşı `=`, `+`, `-`, `@`, sekme ya da satır başı karakteriyle başlayan hücrelerin başına `'` eklenir.

Dışa aktarma da denetlenir: `audit.export` kaydı kimin, hangi süzgeçle kaç satır aldığını içerir. Ekrandaki "CSV olarak indir" düğmesi o anda uygulanmış süzgeçleri kullanır.

## Ekran

Arama kutusu (gecikmeli), kullanıcı / işlem / durum seçicileri, IP kutusu, başlangıç-bitiş tarihi (yerel gün sınırları), sayfa boyutu, ilk/önceki/sonraki/son düğmeleri ve toplam kayıt sayacı. Süzgeç değişince 1. sayfaya dönülür; eski yanıtların yeni sonuçların üstüne yazılması bir sayaçla engellenir.

## MCP

`get_audit_log` aynı süzgeçleri (`q`, `actor`, `action`, `status`, `ip`, `from`, `to`, `page`, `per_page`) kabul eder.

## Sınırlar

- Saklama: 365 günden eski kayıtlar ve son 1.000.000 satırın dışında kalanlar silinir (panel açılırken ve her 1000 kayıttan sonra budanır). Tablo `at`, `actor`, `ip` ve `action` üzerinde indekslidir. Arama ve süzgeç seçenekleri ayrı bir salt okunur veritabanı bağlantısıyla ve 20 saniyelik süre sınırıyla çalışır; yavaş bir arama oturum/token doğrulamasını bekletmez, süre aşılırsa arama hata verir.
- `ip` süzgeci tam eşleşmedir (CIDR yok); `facets` en çok 200 ayrık değer döner.
- Tarih süzgeci sunucu saatinin unix zamanına göre çalışır; arayüz yerel günü RFC3339'a çevirir.
