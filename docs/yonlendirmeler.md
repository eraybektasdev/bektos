# Site yönlendirmeleri, özel hata sayfaları ve bakım modu

Her site için üç ayar, sitenin kendi Caddy yapılandırmasında (`/etc/caddy/sites/<alan>.caddy`) tek bir yönetilen blokta durur. Ekran: sol menü **Yönlendirmeler ve bakım** (ya da Site sayfası → Güvenlik → "Yönlendirme, hata sayfaları ve bakım modu").

## 1. Yola dayalı yönlendirme (301 / 302)
- **Kaynak yol** sitenin kendi adresidir (`/eski-sayfa`): `/` ile başlar; harf, rakam, `. _ ~ - /` içerir; joker (`*`), `..`, `//`, boşluk ve sorgu dizesi (`?`) yoktur; en fazla 200 karakter.
- **Hedef** `/` ile başlayan bir yol ya da `http(s)://alan.adi/...` tam adresidir (adres geçerli bir alan adı olmalı; IP adresi, `kullanıcı:parola@` ve `//hedef` biçimi kabul edilmez). Boşluk, tırnak, ters tırnak, `\`, `{ }` (Caddy yer tutucusu) ve satır sonu içeremez; en fazla 500 karakter.
- **Tür:** `301` kalıcı (varsayılan), `302` geçici. 301 tarayıcıda ve arama motorlarında önbelleğe alınır; önce 302 ile deneyin.
- **Önek (`prefix`):** kapalıysa yalnız o yol (büyük/küçük harf fark etmez; `/eski/` ayrı bir adrestir). Açıksa yol ve altındaki her adres eşleşir (`/blog`, `/blog/yazi`; `/blogger` eşleşmez).
- **Alt yolu ekle (`keep_rest`, yalnız önekle):** `/docs/v1/a/b` → `hedef/a/b`. Taşınan kısım yalnızca `harf rakam . _ ~ + -` içeren yol parçalarıdır (`//`, `%`, boşluk içeren adresler eşleşmez), böylece ziyaretçinin gönderdiği bir yol hedefi başka bir sunucuya çeviremez. Hedef `?`/`#` içeremez ve tek başına `/` olamaz. Sorgu dizesi hedefe taşınmaz.
- **Sıra önemli değildir:** önce tam eşleşmeler (uzun yol önce), sonra önekler (en uzun önce) uygulanır; aynı kaynak yol için tek kural olabilir (yenisi eskisinin yerine geçer). En fazla **50** kural.
- **Döngü denetimi:** kural kümesi kaydedilmeden önce sitenin kendi yolları üzerinde izlenir; birbirine dönen kurallar (`/a → /b → /a`, `/blog → /blog/arsiv` önekle) reddedilir.
- `/` yolunu önekle yönlendiren kural tüm siteyi başka yere taşır: arayüz ve API alan adı onayı (`confirm_domain`) ister.
- Kural `route { ... }` içinde yazıldığı için Caddy dosyayı yeniden sıralamaz; `basic_auth` (dizin koruması) bu bloktan önce çalışır, `www` → ana alan yönlendirmesi ayrı bloktur ve korunur.

## 2. Özel hata sayfaları (403 / 404 / 500 / 502 / 503)
- Her kod için bir HTML sayfası (UTF-8, en fazla 64 KB). Sayfa `/etc/caddy/pages/<alan>/<kod>.html` dosyasıdır (kök sahipli, herkese okunur: Caddy kullanıcısı okuyabilsin diye `/var/lib/bektos` dışında) ve **Caddy yapılandırmasına girmez**; yalnızca `handle_errors` bloğu dosyaya işaret eder. Durum kodu korunur.
- **Kapsam:** web sunucusunun ürettiği hatalar: statik sitede olmayan dosya (404), çalışmayan uygulama / PHP-FPM (502, 503). WordPress'in kendi 404 sayfası (tema) ve uygulamaların kendi ürettiği hata yanıtları, ayrıca Caddy'nin sabit `404` verdiği engelli yollar (`/wp-config.php`, `.env`, `.git` vb.) **değişmez**; bunlar için `intercept` kullanılmadı (WordPress REST/ajax JSON hata yanıtlarını bozabilirdi).
- Panel her kod için başlangıç şablonu sunar ("Varsayılan şablonu yükle"); önizleme `sandbox` çerçevesinde, betiksiz gösterilir. Sayfa tek başına çalışmalıdır (satır içi stil, tam görsel adresi).

## 3. Bakım modu
- Açıkken ziyaretçiler sitenin yerine bakım sayfasını **503** ile görür: `Retry-After` (60-86400 sn, varsayılan 3600), `Cache-Control: no-store`, `X-Robots-Tag: noindex`. Tüm yöntemler (POST dahil) ve yollar kapsanır; yönlendirme kuralları bakım açıkken çalışmaz.
- **İzinli IP / CIDR** (en fazla 10): bu adresler siteyi normal görür. Kendi adresinizi eklemezseniz siz de bakım sayfasını görürsünüz (arayüzde "Bu bilgisayarın IP adresini ekle" düğmesi vardır). Panel etkilenmez.
- Sayfa sabit bir şablondan üretilir: **başlık** (en fazla 100) ve **ileti** (en fazla 500, satır sonu yeni paragraf) HTML olarak kaçırılır ve `{ } \`` içeremez (Caddy bunları yer tutucu sayardı). Görünüm `light` / `dark`.
- Kapatınca ayarlar saklanır (vhost'ta yorum olarak). Açmak için alan adı onayı (`confirm_domain`) gerekir; açıkken ayarı güncellemek yeni onay istemez (arayüz bunu kendisi gönderir).
- Uptime izleme (`internal/api/watch.go`) bakım sayfasının `X-Bektos-Maintenance` başlığını tanır ve bu 503'ü kesinti saymaz (bildirim gitmez).

## Güvenlik ve geri alma
- Kullanıcı girdisi Caddy söz dizimine yalnızca `sites.NormRedirectRule` / `NormMaintenance` doğrulamasından sonra, dar bir karakter kümesiyle girer; ajan aynı doğrulamayı yeniden yapar. Ajan işlemi tiplidir (`get`, `rule_set`, `rule_del`, `page_set`, `page_del`, `maint_on`, `maint_off`); vhost'tan geri okunan kural / ayar satırları da yeniden doğrulanır, geçersizi atılır.
- Her değişiklikte vhost (ve sayfa dosyası) yazılır, `caddy validate` çalışır, `systemctl reload caddy` yapılır. Doğrulama ya da yeniden yükleme başarısızsa vhost ve sayfa dosyası **eski haline döner** (yeniden yükleme başarısızsa eski yapılandırma tekrar yüklenir) ve hata API'den döner.
- Askıdaki sitede yazma reddedilir ("site askıya alınmış; önce geri açın"); okuma, askı sırasında saklanan asıl yapılandırmadan yapılır. Geri açınca ayarlar olduğu gibi döner.
- Site silinince sayfa dizini de silinir. Klonlama ve canlıya aktarma yönlendirme ayarlarını taşımaz.

## API
Hepsi `sites` kaynağına girer (salt okunur token yalnız GET; site kısıtlı token yalnız kendi sitesi; müşteri kendi siteleri; izleyici yalnız okur). Hatalar `400 {"error": "…"}`.

| Yöntem ve yol | Açıklama |
|---|---|
| `GET /sites/{id}/redirects` | `rules`, `pages` (kod + html), `maintenance`, `defaults` (kod başına başlangıç HTML), `maintenance_preview`, `client_ip`, `suspended`, `limits` |
| `PUT /sites/{id}/redirects/rules` | `{from, to, code, prefix, keep_rest, confirm_domain?}`; aynı `from` varsa değiştirir. `from:"/"` + `prefix` için `confirm_domain` zorunlu |
| `DELETE /sites/{id}/redirects/rules?from=/yol` | Kuralı siler |
| `PUT /sites/{id}/redirects/pages/{kod}` | `{html}`; kod 403/404/500/502/503 |
| `DELETE /sites/{id}/redirects/pages/{kod}` | Özel sayfayı siler |
| `PUT /sites/{id}/redirects/maintenance` | `{enabled, title, message, style, retry_after, allow[], confirm_domain}`; verilmeyen alan kayıtlı değerini korur, `allow:[]` listeyi temizler; `enabled:true` için `confirm_domain` zorunlu |

Yanıtlar `{steps, config}` döner. Denetim kaydı: `redirect.set`, `redirect.delete`, `errorpage.set`, `errorpage.delete`, `maintenance.on`, `maintenance.off` (ve hata olursa `….failed`); sayfa HTML'i kayda yazılmaz.

MCP araçları: `get_redirects`, `set_redirect`, `delete_redirect`, `set_error_page`, `delete_error_page`, `set_maintenance` (bkz. [mcp.md](mcp.md); bakım açma ve tüm-site kuralı `confirm_domain` ister).

## Sınırlar
- WordPress / uygulama kaynaklı 404-500 yanıtları özel sayfayla değiştirilmez (yukarıya bakın).
- Joker ya da düzenli ifade ile kaynak eşleştirme, sorgu dizesine göre yönlendirme, ana makine (alan adı) bazlı yönlendirme bu özelliğin kapsamında değildir; alan adı yönlendirmesi için Alan adları sekmesi (`docs/site-yonetimi.md`).
- Sorgu dizesi hedefe taşınmaz.
- Bakım modu uygulama sürecini durdurmaz; yalnızca Caddy'de istekleri karşılar (arka plandaki cron / kuyruklar çalışır).

## Sınama
`go test ./internal/sites ./internal/agent ./internal/api ./internal/mcp` (agent: sahte ana makineyle vhost üretimi, geri alma, askı, silme; API: doğrulama, onay, rol/token, denetim); konteynerde gerçek Caddy ile `test/e2e-redirects.sh` (99 denetim: 301/302, önek, alt yol, açık yönlendirme denemesi, özel 404, bakım + izinli IP, Caddy doğrulaması bozukken geri alma, askı, WordPress vhost'u).
