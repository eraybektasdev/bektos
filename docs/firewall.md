# Güvenlik duvarı ve fail2ban

Panelde **Güvenlik duvarı** sayfası. Kurallar yalnızca kendi nftables tablosuna (`inet bektos`) yazılır; sunucudaki başka kurallara dokunulmaz.

## Katı mod
Açıkken dışarıdan yalnızca şu portlar açıktır, gerisi düşürülür:
- SSH (sshd'nin dinlediği portlar), 80/443 (TCP+UDP, HTTP/3), panel doğrudan dışarı açıksa panel portu — bunlar hiçbir zaman kapatılamaz.
- Sizin eklediğiniz ek portlar.

**Onay mekanizması:** katı mod değişikliği 90 saniyelik bir geri alma zamanlayıcısıyla uygulanır. Sayfa bağlantınız kesilmediyse "Onayla"ya basın; basmazsanız (ya da bağlantınız koptuysa) önceki ayara kendiliğinden dönülür. Kalıcılık için `bektos-firewall.service` kuralları açılışta yükler.

## Engellenen adresler
IP ya da CIDR aralığı. Katı mod kapalıyken de çalışır. Bağlandığınız adres engellenemez.

## fail2ban
Kuruluysa jail listesi, elle ban/unban görünür. **WordPress giriş koruması:** siteler Caddy erişim günlüğü tutar (`/var/log/caddy`), `wp-login.php`'ye 10 dakikada 8 başarısız deneme 1 saat engellenir. Yeni siteler/klonlar otomatik dahil edilir.

## Güvenlik ve sınırlar
- Değişiklikler yalnızca tarayıcı oturumuyla yapılır; API token'ı (AI ajan) durumu okuyabilir (`get_firewall_status`) ama değiştiremez.
- Bulut sağlayıcınızın kendi güvenlik duvarı ayrıdır ve bundan önce çalışır.
- Test yalnızca konteynerde yapılmıştır, gerçek VPS'te yapılmamıştır.
