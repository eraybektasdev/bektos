# Site bazlı IP engeli, izin listesi ve hotlink koruması

Her site için üç ayar, sitenin kendi Caddy yapılandırmasında (`/etc/caddy/sites/<alan>.caddy`) tek bir yönetilen blokta (`# BEGIN bektOS ipblock` … `# END bektOS ipblock`) durur. Ekran: sol menü **Güvenlik → IP engeli ve hotlink** (ya da Site sayfası → Güvenlik → "IP engeli ve hotlink koruması"; **Günlükler** ekranında erişim günlüğünden "Bu IP'yi engelle" ve "En çok istek yapan IP adresleri → Engelle" kısayolları).

Bu özellik **web sunucusu katmanındadır** (Caddy `remote_ip`): yalnızca o sitenin ana adresine gelen HTTP isteklerini 403 ile reddeder; panel, diğer siteler, SSH, e-posta etkilenmez. Sunucuya her ağ erişimini kesmek için **Güvenlik duvarı** sayfasını (nftables) kullanın.

## 1. Engelli IP'ler (deny)
- Girdi bir **IP adresi** (`203.0.113.9`, IPv6 `2001:db8::1`) ya da **CIDR aralığı**dır (`203.0.113.0/24`). Aralık kanonik yazılır (`198.51.100.77/24` → `198.51.100.0/24`), tek adreslik önek adres olarak saklanır; IPv4-eşlemeli IPv6 ve `%bölge` kabul edilmez. En fazla **200** girdi; her girdiye en fazla 60 karakterlik **not** eklenebilir (satır sonu ve denetim karakteri yok).
- Tüm internet (`0.0.0.0/0`, `::/0`), belirsiz (`0.0.0.0`, `::`) ve multicast adresler reddedilir; siteyi herkese kapatmak için "yalnız izinli IP'ler" kipini kullanın.
- Engelli adresten gelen **her** istek (her yol, her yöntem) `403 Forbidden` alır. Aynı değeri yeniden eklemek notu günceller.
- **Onay gerektirenler** (`confirm_domain`, arayüzde alan adını yazdırır): **kendi IP adresinizi** (panele bağlandığınız adres) kapsayan girdi ve çok geniş aralıklar (IPv4 `/8` ve daha geniş, IPv6 `/32` ve daha geniş).

## 2. İzin listesi (allow) ve "yalnız izinli IP'ler" kipi
- İzin listesi (en fazla **50** girdi) iki iş yapar. **(a)** Engel listesinden muaftır: bir aralığı engelleyip içinden tek bir adresi izinli yapabilirsiniz; izinli adres her zaman geçer. **(b)** *Yalnız izinli IP'ler* kipi açıkken siteye girebilen tek adreslerdir.
- **Yalnız izinli IP'ler kipi (`allow_only`):** izin listesindeki adresler dışında herkes 403 alır. İsteğe bağlı **yollar** (`/wp-admin`, `/wp-login.php`; en fazla 10; joker, `..`, `//` yok) verilirse yalnız o yollar ve altındakiler kapanır; boşsa tüm site kapanır (`/` verilirse de tüm site). Yol eşleşmesi büyük/küçük harf duyarsızdır; `/wp-adminx` `/wp-admin` altında sayılmaz.
- Kip açıkken `/wp-admin/admin-ajax.php` **her zaman açık** kalır (WordPress ön yüzü ziyaretçiler için çağırır).
- Açmak için izin listesinde **en az bir IP** olmalı ve **alan adı onayı** (`confirm_domain`) gerekir; kip açıkken son izinli girdi silinemez; kendi IP'nizi kapsayan izinli girdiyi kip açıkken silmek de onay ister. Kapatmak onay istemez; izin listesi saklanır.
- Tüm site kipinde **sunucunun kendi IP adresini** de izinli listeye ekleyin: uptime izleme ve WordPress zamanlanmış görevleri (wp-cron) siteye sunucunun kendi adresinden bağlanır ve aksi halde 403 alır.
- Değerlendirme sırası (ilk eşleşen kazanır): izin listesi → engel listesi → yalnız-izinli kipi.

## 3. Hotlink koruması
- Açıkken seçili **dosya türleri** (varsayılan: `jpg jpeg png gif webp avif svg ico bmp mp4 webm mp3 ogg wav`; en fazla 30; her biri 1-8 harf/rakam, büyük/küçük harf fark etmez) için `Referer` başlığı **başka bir siteyi** gösteren istekler 403 alır. Sitenin kendi alan adı ve alt alan adları her zaman izinlidir; **ek izinli siteler** (en fazla 20 alan adı; her biri alt alan adlarını da kapsar) eklenebilir.
- `Referer` yoksa istek varsayılan olarak **geçer** (adres çubuğundan doğrudan açma, gizlilik ayarları, e-posta istemcileri). `block_empty` açılırsa Referer'sız istekler de engellenir.
- Eşleşme düzenli ifadeyle yapılır (`^https?://([a-z0-9-]+\.)*(alan|ortak…)(:port)?([/?]|$)`): `alan.com.kotu.net`, `kotu.net/https://alan.com/`, `alan.com@kotu.net` gibi taklitler **geçmez** (testlerle doğrulanır). Yanıtlara `Vary: Referer` eklenir (önbellek başka Referer'a yanıtı yeniden kullanmasın).
- **Referer taklit edilebilir:** bu koruma başkasının bant genişliğinizi kullanmasını azaltır; bir erişim denetimi değildir.
- Kapatınca ayarlar saklanır (vhost'ta yorum olarak); `PUT` isteğinde verilmeyen alan kayıtlı değerini korur (`extensions:[]` varsayılan türler, `allowed:[]` listeyi temizler).

## Sıra, kapsam ve sınırlar
- Blok `route { … }` içindedir ve vhost'un en üstüne yazılır; **yönlendirme/bakım bloğundan önce** çalışır: engelli IP ne yönlendirilir ne bakım sayfasını görür, 403 alır (yönlendirme ya da bakım ayarı sonradan değişse de sıra korunur; testli). `basic_auth` (Dizin koruması) Caddy'de bundan önce çalışır: engelli IP korumalı bir yolda 403 yerine önce parola isteğini (401) görür, içerik yine verilmez.
- Yalnız sitenin **ana adresi** kapsanır; park/ek alan adları ve alt alan adları (kendi Caddy dosyaları) bu ayarı devralmaz. Klonlama ve canlıya aktarma bu ayarları taşımaz. Site silinince vhost'la birlikte gider.
- Caddy `remote_ip` TCP bağlantısının karşı adresine bakar (erişim günlüğündeki `remote_ip` ile aynı). **Proxy/CDN arkasındaki** sitede (örn. Cloudflare turuncu bulut) bu, ziyaretçi değil proxy'nin adresidir; orada engel işe yaramaz ve bir proxy adresini engellemek herkesi engeller. `trusted_proxies` ayarı yoktur.
- **Ülke ve ASN engeli yoktur:** Caddy'nin standart derlemesinde GeoIP/ASN eşleştirici bulunmaz; ülke/ASN listeleri CIDR olarak da yüzlerce-binlerce satır eder. Çözüm bir CDN/WAF'tir ya da CIDR listesini elle girmek (en fazla 200 girdi).
- Engel kalıcıdır ama süre sınırı yoktur; otomatik (saldırı algılayıp engelleyen) bir mekanizma bu özelliğe dahil değildir, yalnız yönetici/token/müşteri eliyle eklenir (otomatik engel için Güvenlik duvarı sayfasındaki fail2ban).

## Güvenlik ve geri alma
- Kullanıcı girdisi Caddy söz dizimine yalnızca `sites.NormIPBlock` doğrulamasından sonra girer: IP/CIDR `netip` ile ayrıştırılıp yeniden yazılır, yollar ve alan adları dar bir karakter kümesinden geçer, uzantılar `[a-z0-9]{1,8}`, not yalnız yorum satırında (denetim karakteri yok). Ajan aynı doğrulamayı yeniden yapar; ajan işlemi tiplidir (`get`, `deny_add`, `deny_del`, `allow_add`, `allow_del`, `mode_set`, `hotlink_set`). Vhost'tan geri okunan satırlar da yeniden doğrulanır; izin listesi olmadan `allow_only` okunursa güvenilmez (el ile bozulmuş dosya siteyi herkese kapatamaz).
- Her değişiklikte vhost yazılır, `caddy validate` çalışır, `systemctl reload caddy` yapılır. Doğrulama ya da yeniden yükleme başarısızsa vhost **eski haline döner** (yeniden yükleme başarısızsa eski yapılandırma tekrar yüklenir) ve hata API'den döner. Değişiklik yoksa Caddy'ye dokunulmaz.
- Askıdaki sitede yazma reddedilir; okuma, askı sırasında saklanan asıl yapılandırmadan yapılır; geri açınca engeller olduğu gibi döner.

## API
Hepsi `sites` kaynağına girer (salt okunur token yalnız GET; site kısıtlı token yalnız kendi sitesi; müşteri kendi siteleri; izleyici yalnız okur). Hatalar `400 {"error": "…"}`.

| Yöntem ve yol | Açıklama |
|---|---|
| `GET /sites/{id}/ipblock` | `deny[]`, `allow[]` (`{value, note}`), `allow_only`, `only_paths[]`, `hotlink{enabled, extensions[], allowed[], block_empty}`, `client_ip`, `your_status` (`allow`\|`deny`\|`closed`\|boş: arayan adresin tüm site için durumu), `suspended`, `limits`, `default_extensions` |
| `POST /sites/{id}/ipblock/deny` | `{value, note?, confirm_domain?}`; kendi IP'nizi ya da çok geniş aralığı kapsıyorsa `confirm_domain` zorunlu |
| `DELETE /sites/{id}/ipblock/deny?value=…` | Engeli kaldırır |
| `POST /sites/{id}/ipblock/allow` | `{value, note?}` izin listesine ekler |
| `DELETE /sites/{id}/ipblock/allow?value=…[&confirm_domain=…]` | Listeden çıkarır; `allow_only` açıkken kendi IP'nizi kapsayan girdi için `confirm_domain` |
| `PUT /sites/{id}/ipblock/mode` | `{allow_only, paths?, confirm_domain?}`; `allow_only:true` için `confirm_domain` zorunlu |
| `PUT /sites/{id}/ipblock/hotlink` | `{enabled, extensions?, allowed?, block_empty?}` |

Yanıtlar `{steps, config}` döner. Denetim kaydı: `ipblock.deny.add`, `ipblock.deny.delete`, `ipblock.allow.add`, `ipblock.allow.delete`, `ipblock.mode`, `ipblock.hotlink` (ve hata olursa `….failed`); ayrıntıda IP/CIDR ve not yazılır.

MCP araçları: `get_ipblock`, `block_ip`, `unblock_ip`, `allow_ip`, `remove_allowed_ip`, `set_ip_allow_only`, `set_hotlink_protection` (bkz. [mcp.md](mcp.md); kendi IP'yi/geniş aralığı engellemek ve `allow_only` açmak `confirm_domain` ister, kullanıcıdan açık onay almadan çağırmayın).

## Sınama
`go test ./internal/sites ./internal/agent ./internal/api ./internal/mcp` (agent: sahte ana makineyle vhost üretimi, geri okuma, doğrulama, enjeksiyon denemeleri, yönlendirme/bakımla sıra, Caddy geri alma, askı; hotlink düzenli ifadesi taklit girdileriyle; API: doğrulama, onay, rol/token, denetim; arayüz kaynak korumaları); konteynerde gerçek Caddy 2.x ile `test/e2e-ipblock.sh` (133 denetim: engel/CIDR/IPv6, izin listesi önceliği, kendi IP onayı, yönlendirme ve bakımla sıra, yalnız-izinli kip ve yol kısıtı, hotlink taklit denemeleri, `Vary`, Caddy doğrulaması bozukken geri alma, askı, token, WordPress vhost'u, denetim kaydı).
