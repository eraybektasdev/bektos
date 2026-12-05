# Kaynak limitleri, trafik ve servisler

- **Siteler → Kaynak limitleri** (`GET/PUT /api/v1/sites/{id}/limits`, yalnızca yönetici)
  - WordPress: PHP-FPM `pm.max_children` (1–64) ve MariaDB `MAX_USER_CONNECTIONS` (1–200). PHP-FPM yapılandırması `php-fpm -t` ile doğrulanır, başarısızsa eski dosya geri konur.
  - Node/Next/uygulamalar: systemd cgroup `MemoryMax` (128–65536 MB), `CPUQuota` (10–800 %), `IOWeight` (1–10000).
- **Trafik** (`GET /api/v1/traffic`): Caddy JSON erişim günlüğünden site başına istek, bayt ve 5xx sayısı. Günlük kapalıysa panel bunu söyler.
- **Servisler** (`GET /api/v1/services`): caddy, mariadb, php-fpm vb. çalışıyor mu. Anasayfa sağlık puanına dahildir.
- Token izinlerinde bu iki okuma "server" kaynağındadır.
