# Bildirimler (webhook)

**Ayarlar → Bildirimler**. Bir webhook adresi (Slack, Discord, Mattermost veya `{"text": ...}` kabul eden herhangi bir alıcı) girince, izleme sayfasındaki uyarılar (disk, CPU, bellek) ortaya çıktığı anda oraya da gönderilir. Uyarı aynı seviyede sürdüğü sürece tekrar gönderilmez.

- Kaydetmeden önce bir test mesajı gönderilir; ulaşmazsa adres kaydedilmez.
- Yalnızca `https://` kabul edilir. Panelin sunucusundan iç ağ, loopback ve özel adreslere (127.x, 10.x, 192.168.x, 169.254.x …) gönderim **reddedilir** (bağlantı anında çözülmüş IP kontrol edilir); yönlendirmeler izlenmez. Böylece panel, iç servislere istek atmak için kullanılamaz.
- Adresin yolu genelde gizli anahtardır: panel yalnızca alan adını gösterir, tamamını bir daha göstermez ve token'la (AI ajan) değiştirilemez.
- Gönderim başarısız olursa audit günlüğüne `notify.failed` yazılır.

Sınırlar: yalnızca sunucu kaynak uyarıları gönderilir (yedek hatası, giriş denemesi gibi olaylar sonraki sürümlerde eklenebilir); e-posta (SMTP) yok.
