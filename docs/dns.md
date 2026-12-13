# Alan adı / DNS (Cloudflare)

**Alan adı / DNS** sayfası, Cloudflare hesabınızdaki DNS kayıtlarını panelden yönetir.

1. Cloudflare'de *Zone → DNS → Edit* izinli bir API anahtarı oluşturun, panele yapıştırın. Anahtar kaydedilmeden önce doğrulanır; kaydedildikten sonra bir daha gösterilmez.
2. Bu sunucunun genel IP adresini girin.
3. **Yönlendir**: `alan.com` ve `www.alan.com` için A/AAAA kaydı yazar ya da var olanı günceller. Proxy kapalı yazılır; Caddy'nin SSL sertifikasını otomatik alabilmesi için.
4. Kayıt listesinden A, AAAA, CNAME, TXT, MX, CAA kayıtları eklenip silinebilir.

## DNS kayıt düzenleyici (Web > DNS kayıt düzenleyici)
Üç sekme:
- **Kayıtlar:** bölge seçilir, kayıtlar aranır/sıralanır. **Düzenle**: tür, ad, değer, TTL, proxy ve (MX için) öncelik değiştirilir; kaydın tamamı Cloudflare'e `PUT` ile gönderilir. **Sil** onay penceresi ister.
- **Toplu ekle** (yönetici): satır başına bir kayıt, en çok 100. Biçim: `TÜR AD DEĞER [TTL]` (ör. `A www 203.0.113.5 300`), MX için `MX AD ÖNCELİK SUNUCU [TTL]` (`MX @ 10 mx.alan.com`), TXT için değer satır sonuna kadar (`TXT _dmarc v=DMARC1; p=none`). Ad `@` (bölgenin kendisi), görece (`www`) ya da tam ad olabilir; TTL boşsa otomatik. `#` ile başlayan ve boş satırlar atlanır. **Önizle** hiçbir şey yazmaz: her satırın durumunu (eklenecek / zaten var / listede yinelendi / geçersiz) gösterir. **Uygula** yalnızca güncel önizlemeden sonra açılır ve ek bir onay penceresi ister. Biri geçersizse hiçbiri yazılmaz; zaten var olan (tür+ad+değer aynı) ve listede yinelenen kayıtlar atlanır. Cloudflare yazma sırasında bir kaydı reddederse o satır "hata" olarak bildirilir, diğerleri yazılmış kalır.
- **Sunucuya yönlenme:** her sitenin alan adı, `www` karşılığı ve yönlendirme takma adları için sunucunun DNS çözümleyicisiyle A/AAAA sorgulanır ve bu sunucuyu gösterip göstermediği söylenir. Durumlar: *DNS bu sunucuda*, *DNS başka adrese gidiyor*, *DNS kaydı yok*, *Cloudflare proxy açık* (görünen adresler Cloudflare'in olduğundan doğrulanamaz), *Sunucu IP'si bilinmiyor*, *denetlenemedi*. Cloudflare bağlıysa uyuşmayan satırlarda "Cloudflare ile bu sunucuya yönlendir" (`POST /dns/point`, onaylı) çıkar. Aynı gösterge **site yönetim ekranında** (Genel sekmesindeki Durum kartı ve Alan adları sekmesi, ana adres/www/takma adlar için) da vardır; müşteri rolü de kendi sitesinde görür.

Karşılaştırma: ayarlı sunucu IP'si (Alan adı / DNS sayfası) ve sunucunun arayüzlerindeki genel (özel/loopback olmayan) adresler. IP girilmemiş ve sunucu NAT arkasındaysa durum "Sunucu IP'si bilinmiyor" olur; yanlış "uyuşmuyor" denmez.

## API
| Uç | Kim | Açıklama |
|---|---|---|
| `PUT /api/v1/dns/zones/{zone}/records/{id}` | yalnızca yönetici oturumu | Kaydı güncelle. Gövde: `{type,name,content,ttl,proxied,priority}`. 400 geçersiz, 404 bölge/kayıt bu hesapta yok. Eski ve yeni değer denetim kaydına (`dns.update`) yazılır. |
| `POST /api/v1/dns/zones/{zone}/bulk` | yalnızca yönetici oturumu | `{"records":[…],"dry_run":bool}`; en çok 100. `dry_run:true` yazmaz, `results[]` (`planned/exists/duplicate/invalid`) döner. Gerçek çalıştırmada biri geçersizse 400 ve hiçbiri yazılmaz. Yanıt: `created`, `planned`, `skipped`, `failed`, `invalid`. Denetim: `dns.bulk`. |
| `GET /api/v1/sites/{id}/dns-check` | herkes (site kapsamı geçerli) | `{domain, server_ip, status, rows:[{domain, role: primary/www/alias, status, addrs, note}]}`. Yalnızca panelde kayıtlı site alan adları sorgulanır. MCP: `check_site_dns`. |

Ad kuralı: noktasız ad bölgeye görecedir (`mail.eu` → `mail.eu.alan.com`); bölge dışı bir adı mutlak yazmak için sonuna nokta koyun (bölge dışı olduğu için reddedilir).

## Güvenlik
- Kayıt ekleme/düzenleme/silme, toplu ekleme, yönlendirme ve anahtar değişimi yalnızca tarayıcı oturumuyla yapılır; API token'ı (AI ajan) kayıtları **okuyabilir** ve `dns-check` çağırabilir, değiştiremez. MCP'de DNS yazan araç yoktur.
- A kaydı geçerli bir IPv4, AAAA geçerli bir IPv6 olmalı; MX önceliği 0-65535.
- Yalnızca `api.cloudflare.com` ile konuşulur; bölge/kayıt kimlikleri 32 karakterlik onaltılık olmalıdır, ad ve değerde satır sonu reddedilir.

## Sınırlar
- Yalnızca Cloudflare. Başka DNS sağlayıcıları ve gömülü DNS sunucusu yok.
- Cloudflare'in 50'den fazla bölge ve 200'den fazla kayıt için sayfalaması desteklenmiyor.
- Gerçek Cloudflare hesabıyla denenmedi; sahte bir API sunucusuyla test edildi.
- Toplu ekleme metin biçimidir (CSV/BIND bölge dosyası içe aktarma yok). Kayıt düzenlemede Cloudflare'in diğer alanları (yorum, etiket) korunmaz/değiştirilmez.
- `dns-check` sunucunun kendi çözümleyicisini kullanır: önbelleğe bağlı olarak değişiklik TTL kadar geç görünebilir; yalnızca A/AAAA bakılır (CNAME zinciri çözümleyici tarafından izlenir).
