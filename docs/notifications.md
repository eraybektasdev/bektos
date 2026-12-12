# Bildirimler

Önemli olaylar **Bildirimler** sayfasında (Sunucu grubu) ve üst çubuktaki **zilde** toplanır; isterseniz webhook ve e-postayla da size ulaşır. Ayarlar yalnızca yöneticiye açıktır; izleyici kutuyu okur ve kendi okundu durumunu değiştirir; müşteri rolü bildirimleri görmez.

## Olaylar ve kanal matrisi
Her olay için üç kanal ayrı ayrı açılıp kapatılır: **panel zili**, **webhook**, **e-posta**. Hepsi kapalı olay hiç bildirilmez. Varsayılan: hepsi açık (kanal bağlı değilse o kanal zaten gitmez).

| Olay | Ne zaman |
|---|---|
| `backup_failed` Yedek hatası | Otomatik yedek ya da uzak (S3) yedek yüklemesi başarısız olunca |
| `site_down` Site erişilemiyor | Aktif bir site, dakikalık yoklamalarda **art arda 2 kez** yanıt vermezse (kritik); düzelince "yeniden çalışıyor" (bilgi). Aynı turda 5'ten fazla site düşerse (Caddy ya da sunucu ağı gibi ortak neden) tek toplu olay üretilir ("N site aynı anda yanıt vermiyor", ilk 10 alan adı listelenir); aynısı toparlanma için de geçerlidir. Eşzamanlı webhook/e-posta gönderimi en çok 6 ile sınırlıdır |
| `security_scan` Güvenlik taraması | WordPress taraması orta ve üstü bulgu verirse ya da zararlı yazılım taraması şüpheli dosya / değişmiş çekirdek dosyası bulursa |
| `ssl_expiry` SSL süresi | Sertifikanın bitmesine 14 gün (uyarı) / 7 gün (kritik) kala ve süre dolunca; aynı sertifika için günde en çok bir kez |
| `disk_full` Disk dolu | Disk %85 (uyarı) ya da %95 (kritik) |
| `memory_high` Bellek yüksek | Bellek %92 |
| `login_failed` Başarısız girişler | Aynı IP'den 10 dakikada 5 başarısız giriş ya da geçersiz token denemesi (pencere başına bir kez) |
| `sftp_quota` SFTP kotası | Kotalı bir ek SFTP hesabı sınırı aşıp yazmaya kapanınca (uyarı; aynı hesap için saatte en çok bir kez); yer açılınca denetim kaydına `sftp.quota.ok` düşer. Bkz. `sftp.md` |
| `site_link` Site dışına çıkan bağ | Bir sitenin `public/` klasöründe, site dışında ve kullanıcının okuyamadığı bir yere giden sembolik bağ bulunup silinince (uyarı; silinemediyse kritik; site başına saatte en çok bir kez); ayrıca bağ taraması tamamlanamayınca (zaman aşımı, `readlink -m` yok, ajan yanıtsız; uyarı, saatte bir). Bkz. `sftp.md` |
| `wp_update` WordPress güncellemesi | Zamanlı güncelleme politikası bir sitede başarısız olunca (kritik; site bozulduysa yedekten geri yüklenmiştir, bkz. `wp-toolkit.md`) |

- **Site yoklaması:** `paneld` her dakika, durumu `active` olan her siteye bu sunucudaki Caddy üzerinden (`127.0.0.1:443`, SNI ve `Host` = alan adı; olmazsa `:80`) `GET /` atar. Bağlantı hatası ya da HTTP 5xx = kapalı; 2xx-4xx (yönlendirme ve parola koruması dahil) = açık. Sertifika doğrulanmaz (amaç erişilebilirlik). Askıya alınmış siteler yoklanmaz. Paneli ya da Caddy'yi yeniden başlatınca ilk yoklama 90 sn sonra olur.
- **SSL:** 6 saatte bir ajanın sertifika listesi okunur. Caddy'nin **yerel CA'sı** (`.localhost`, iç ağ adları) kendini saatler içinde yenileyen sertifika verir; bunlar bildirilmez.
- **Yinelenme:** disk/bellek uyarısı seviye değiştirince, site kapanınca/düzelince, tarama aynı sonucu yeniden verirse (24 saat) tekrar gönderilmez.

## Sessiz saatler
Başlangıç/bitiş saati (`SS:DD`) ve saat dilimi (IANA adı, ör. `Europe/Istanbul`) girilir; bitiş başlangıçtan küçükse aralık gece yarısını aşar (23:00-07:00). Bu aralıkta **webhook ve e-posta gönderilmez**; olay yine zilde görünür ve "sessiz saatte gönderilmedi" diye işaretlenir. Sessiz saat bitince **sonradan gönderilmez** (özet yok). "Kritik olaylar sessiz saatte de gönderilsin" seçeneği (varsayılan açık) site kapalı, disk %95, yedek hatası gibi kritik olayları susturmaz.

## Zil ve bildirim kutusu
- Zil okunmamış sayısını gösterir (dakikada bir ve her işlemden sonra yenilenir); bir bildirime tıklamak onu okundu yapar, "Hepsini okundu say" hepsini.
- Okundu durumu **kullanıcı başınadır** (bir yöneticinin okuması diğerininkini değiştirmez). Token'da kullanıcı olmadığından API'den hepsi okunmamış görünür ve token okundu yapamaz.
- Kutu `notifications` tablosundadır: en çok 500 olay ve 90 gün tutulur. **Geçmişi temizle** herkes için siler (onay ister, geri alınamaz, denetim kaydına yazılır).
- Her satırda gönderim durumu görünür: webhook/e-posta ile gitti, gönderilemedi, sessiz saatte gönderilmedi.

## Webhook kanalı
Slack, Discord, Mattermost ya da `{"text": ...}` kabul eden herhangi bir alıcı.

- Kaydetmeden önce test mesajı gönderilir; ulaşmazsa adres kaydedilmez.
- Yalnızca `https://` kabul edilir. Panelin sunucusundan iç ağ, loopback ve özel adreslere (127.x, 10.x, 192.168.x, 169.254.x …) gönderim **reddedilir** (bağlantı anında çözülmüş IP kontrol edilir); yönlendirmeler izlenmez.
- Adresin yolu genelde gizli anahtardır: panel yalnızca alan adını gösterir, tamamını bir daha göstermez.

## E-posta kanalı
Panelin kendi SMTP istemcisi düz metin ileti gönderir (konu Q-kodlu UTF-8, gövde quoted-printable). İki yol:

1. **Harici SMTP sunucusu:** sunucu, kapı, güvenlik (STARTTLS 587 önerilir / TLS 465 / şifresiz), isteğe bağlı kullanıcı + parola (AUTH PLAIN; yalnızca şifreli bağlantıda gönderilir). Panel iç ağ/loopback adreslerindeki SMTP sunucularına **bağlanmaz** (webhook'la aynı koruma, bağlantı anında IP denetimi).
2. **Bu sunucunun posta servisi:** `127.0.0.1:25` (e-posta modülündeki Postfix), kimliksiz. Yalnızca bu seçenek yerel adrese gider. Postfix'in dışarıya gönderebilmesi ve gönderen alan adının SPF/DKIM'i size aittir (belge: mail.md).

Gönderen ve 1-5 alıcı adresi doğrulanır (satır sonu, `<>`, adlı biçim reddedilir: başlık enjeksiyonu yok). Kaydetmeden önce alıcılara bir test iletisi gönderilir; ulaşmazsa kaydedilmez. Parola boş bırakılırsa (aynı sunucu ve kullanıcıyla) mevcut parola korunur; parola API'de ve denetim kaydında asla geri dönmez, panel veritabanında (webhook adresi gibi) saklanır.

## API
Hepsi `server` kaynağındandır (özel token'da `server` izni). Değiştirenler yalnızca tarayıcı oturumuyla çalışır (token 403).

| Uç | Açıklama |
|---|---|
| `GET /notify` | `{configured, host}` (eski webhook alanları), `webhook`, `email` (parolasız), `events`, `prefs` (`events` matrisi + `quiet`), `quiet_now` |
| `PUT /notify` / `DELETE /notify` | Webhook adresi (test mesajıyla) / kaldır |
| `PUT /notify/email` / `DELETE /notify/email` | E-posta kanalı `{local}` ya da `{host,port,security,username,password,from,to[]}` (test iletisiyle) / kaldır |
| `PUT /notify/prefs` | `{"events":{"site_down":{"panel":true,"webhook":false,"email":true}},"quiet":{"enabled":true,"start":"23:00","end":"07:00","tz":"Europe/Istanbul","critical_bypass":true}}`; gönderilmeyen alan değişmez |
| `POST /notify/test` | `{"channel":"webhook"|"email"}` (boş nesne = webhook) |
| `GET /notifications?limit=&offset=&unread=1` | `{items,total,unread}`; `limit` 1-200 (varsayılan 30) |
| `POST /notifications/read` | `{"ids":[…≤200]}` ya da `{"all":true}`; yalnızca çağıranın durumu (izleyici de yapabilir) |
| `DELETE /notifications?confirm=1` | Geçmişi herkes için siler (`confirm=1` yoksa 400) |

Denetim kaydı: `notify.set/clear`, `notify.email.set/clear/failed`, `notify.prefs`, `notify.test`, `notifications.clear`; gönderim hataları `notify.failed` (parolasız). MCP: salt okunur `list_notifications` aracı.

## Sınırlar (dürüstçe)
- Bildirim kutusu ve eşleme **tek panelde** tutulur; sessiz saatte engellenen webhook/e-posta daha sonra yeniden gönderilmez (yalnızca zilde kalır).
- Site yoklaması yalnızca bu sunucudaki Caddy'yi dener: DNS yanlışlığı, güvenlik duvarı ya da dış ağ kesintisi gibi "dışarıdan erişilemez" durumlar görülmez (harici izleme için Uygulamalar'daki Uptime Kuma kullanılabilir). Bağlantı reddi ve 5xx dışındaki bozuk sayfalar (ör. 200 dönen hata sayfası) açık sayılır.
- Güvenlik taraması bildirimi yalnızca panelden/API'den çalıştırılan tarama için üretilir; zamanlanmış otomatik tarama yoktur. Yedek hatası yalnızca zamanlı (günlük) yedek ve uzak yükleme içindir; elle alınan yedeğin hatası zaten ekranda gösterilir.
- Başarısız giriş bildirimi IP başına 10 dakikalık pencerede bir kez gelir; çok sayıda IP'den dağıtık deneme tek tek bildirilir ama toplanmaz.
- E-posta gönderimi bir kez denenir (kuyruk/yeniden deneme yok); hata olayın satırında ve denetim kaydında görünür. Gönderen alan adı SPF/DKIM/DMARC doğrulaması yapılmamışsa iletiler spam klasörüne düşebilir.
- Alıcıya HTML ya da ek gönderilmez; çok dilli e-posta yok (metinler Türkçe).
- SMTP parolası düz metin olarak panel veritabanındadır (webhook adresi ve diğer panel ayarları gibi); veritabanı dosyasına erişen biri okuyabilir.
