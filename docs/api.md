# API ve yapay zekâ ajanları

- **Şema:** `GET /api/v1/openapi.json` (giriş gerektirmez). Şema, kayıtlı tüm yollardan çalışma anında üretilir; yollar değişince kendiliğinden güncellenir.
- **llms.txt:** `GET /llms.txt` ajanlar için kısa tanıtım ve kurallar.
- **Kimlik:** tarayıcı oturumu (çerez) ya da `Authorization: Bearer bk_…` (Ayarlar → API token'ları). Okuma kapsamlı token yalnızca GET (ve tarama) yapar.
- **Yalnızca insan:** parola/anahtar/komut içeren ve tehlikeli işlemler token ile 403 döner (güvenlik duvarı, e-posta, DNS, kullanıcılar, cron, SFTP, karantina, bildirim, token yönetimi).
- **MCP:** `bektos-mcp` aynı API'yi MCP araçları olarak sunar.

Sınırlar: şema yalnızca yolları ve yöntemleri tanımlar; istek/yanıt gövdelerinin alanları şemada yoktur (ilgili `docs/*.md` dosyalarına bakın).
