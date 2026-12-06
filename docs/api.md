# API ve yapay zekâ ajanları

- **Şema:** `GET /api/v1/openapi.json` (giriş gerektirmez). Şema, kayıtlı tüm yollardan çalışma anında üretilir; yollar değişince kendiliğinden güncellenir.
- **llms.txt:** `GET /llms.txt` ajanlar için kısa tanıtım ve kurallar.
- **Kimlik:** tarayıcı oturumu (çerez) ya da `Authorization: Bearer bk_…` (Ayarlar → API token'ları). Okuma kapsamlı token yalnızca GET (ve tarama) yapar.
- **Yalnızca insan:** parola/anahtar/komut içeren ve tehlikeli işlemler token ile 403 döner (güvenlik duvarı, e-posta, DNS, kullanıcılar, cron, SFTP, karantina, bildirim, token yönetimi).
- **SSL yeniden deneme:** `POST /sites/{id}/ssl/retry` (yalnızca yönetici oturumu, aynı alan adı için 5 dakikada 1, aşılırsa 429). Yanıt `{cert, steps}`. Bkz. `site-yonetimi.md`.
- **Site askıya alma:** `POST /sites/{id}/suspend` ve `POST /sites/{id}/resume` (yalnızca yönetici oturumu veya tam yetkili/`sites:write` token; gövde `{}` ya da `{"reason":"…"}`). Bkz. `askiya-alma.md`.
- **Tarama raporları:** `GET /security/scans` tüm WordPress sitelerinin son zafiyet taraması özetini verir; ayrıntı `GET /sites/{id}/scan`. Bkz. `tarama-raporlari.md`.
- **Denetim kaydı:** `GET /audit` sayfalama, süzgeç (`q`, `actor`, `action`, `status`, `ip`, `from`, `to`) ve `format=csv` dışa aktarma destekler; kayıtlarda istemci IP'si vardır. Bkz. `denetim-kaydi.md`.
- **Bildirimler:** `GET /notifications` (kutu, `limit`/`offset`/`unread`), `POST /notifications/read`, `DELETE /notifications?confirm=1`, `GET /notify`, `PUT /notify/prefs` (olay matrisi + sessiz saatler), `PUT|DELETE /notify/email`, `POST /notify/test`. Token yalnızca `GET` yapar (okuma için `server` izni); değiştirenler yönetici oturumu ister. Bkz. `notifications.md`.
- **API anahtarı sınırları:** `POST /tokens` gövdesinde `expires_at` (RFC 3339) ve `allowed_ips` (IP/CIDR listesi); `PATCH /tokens/{id}` ile süre, IP listesi ve (özel token için) izin matrisi değişir; `GET /tokens/resources` matris kataloğu. Süresi dolan token `401`, izinli IP dışı `403` alır (denetim: `token.auth.failed`). Yalnızca yönetici oturumu; token ile 403. Bkz. `api-izinleri.md`.
- **Kullanıcı erişimi:** `PATCH /users/{id}`, `POST /users/{id}/suspend|resume`, `GET|DELETE /users/{id}/sessions[/{sid}]`, `GET /users/{id}/logins`, `GET /logins` (yalnızca yönetici oturumu) ve kendi hesabınız için `/me/sessions`, `/me/logins` (her rol, yalnızca oturum). Token ile 403. Bkz. `users.md`.
- **MCP:** `bektos-mcp` aynı API'yi MCP araçları olarak sunar.

Sınırlar: şema yalnızca yolları ve yöntemleri tanımlar; istek/yanıt gövdelerinin alanları şemada yoktur (ilgili `docs/*.md` dosyalarına bakın).

## Panel: SFTP ve Git dağıtımı ekranı

Panelin "SFTP ve Git dağıtımı" ekranı yeni uç eklemez; mevcut `GET/POST/DELETE /sites/{id}/sftp`, `/sftp/password`, `/sftp/key`, `GET/POST/DELETE /sites/{id}/hook` ve `POST /sites/{id}/deploy` uçlarını kullanır. Yazma uçları (`sftp`, `hook`) yalnız oturumla çalışır. Parola ve secret yalnız yanıtta bir kez döner. Ayrıntı: [site-yonetimi.md](site-yonetimi.md).
