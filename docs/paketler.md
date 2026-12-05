# Paketler ve "müşteri olarak gir"

- **Paketler** (Kullanıcılar sayfası, `GET/POST/DELETE /api/v1/packages`): ad, izin verilen site sayısı, PHP işçisi, veritabanı bağlantısı, bellek ve işlemci limiti. 0 = sınırsız / değiştirme.
- **Paket atama** (`PUT /api/v1/users/{id}/package`, `{"package_id": n}`, 0 = kaldır): yalnızca müşteri kullanıcılarına. Kullanıcının site sayısı paketi aşıyorsa reddedilir. Paketteki limitler müşterinin her sitesine uygulanır (WordPress: PHP-FPM + MariaDB, uygulamalar: cgroup). Sonradan site atandığında (`PUT /users/{id}/sites`) limitler yeniden uygulanır ve site sayısı denetlenir.
- **Müşteri olarak gir** (`POST /api/v1/users/{id}/impersonate`): yalnızca yönetici, yalnızca müşteri hesapları için. Yöneticinin oturumu ayrı bir HttpOnly çerezde saklanır; üstte "Yönetici hesabıma dön" bandı çıkar (`POST /api/v1/impersonate/stop`). Başlangıç ve dönüş denetim kaydına yazılır. Token ile çalışmaz.
- Kapsam notu: ayrı bir "bayi (reseller)" rolü yoktur; paketleri ve hesapları yalnızca yönetici yönetir. Disk ve trafik kotası uygulanmaz.
