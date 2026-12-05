# Redis nesne önbelleği (WordPress)

Site menüsünden **Önbellek (Redis)** → anahtarı aç. Panel şunları yapar:

1. Redis ve `php-redis` kurulu değilse `apt` ile kurar (yalnızca 127.0.0.1'i dinler, 256 MB, `allkeys-lru`).
2. Siteye özel bir Redis kullanıcısı üretir. Bu kullanıcı yalnızca `<kullanıcı>:*` anahtarlarına erişebilir; `FLUSHALL`, `CONFIG`, `KEYS` gibi yönetim ve tehlikeli komutlar kapalıdır. Yönetici parolası ve site parolaları yalnızca root'un okuyabildiği `/var/lib/bektos/redis/state.json` içinde durur.
3. `wp-config.php` içine `// BEGIN bektOS redis … // END` bloğunu yazar.
4. **Redis Object Cache** eklentisini kurar/etkinleştirir ve `object-cache.php` dosyasını yerleştirir. Bağlantı doğrulanamazsa her şey geri alınır.

Kapatınca blok, drop-in ve Redis kullanıcısı silinir. Eklenti dosyaları yerinde kalır.

API: `GET/POST/DELETE /api/v1/sites/{id}/cache`, `POST /api/v1/sites/{id}/cache/flush` (değiştirenler yalnızca oturumla çalışır, token ile değil).

## Sınırlar
- `wp redis enable` bir `FLUSHDB` çalıştırır; site kullanıcısına bu yetki verilmediği için drop-in doğrudan kopyalanır. "Temizle" yalnızca sitenin kendi önekini siler (`WP_REDIS_SELECTIVE_FLUSH`).
- Konteynerde Ubuntu 24.04 üzerinde denendi (`test/e2e-cache.sh`); gerçek bir VPS'te trafik altında ölçülmedi.
