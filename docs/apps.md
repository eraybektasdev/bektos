# Uygulama mağazası (Docker)

PHP-FPM ile site olarak kurulan uygulamalar (Nextcloud, Matomo, Laravel iskeleti, statik şablonlar) için bkz. `uygulama-katalogu.md`.

Hazır uygulamaları kendi alan adınızda tek tıkla kurar: **Uptime Kuma, Vaultwarden, n8n, Gitea, Memos**.
Panel → Uygulamalar sayfası, API: `GET/POST /api/v1/apps`, `POST /api/v1/apps/{id}/start|stop`, `DELETE /api/v1/apps/{id}[?purge=1]`.
Yalnızca yönetici kurar/kaldırır; izleyici listeyi görür; müşteri rolü erişemez. Değişiklikler yalnızca oturumla (token ile değil) yapılır.

## Nasıl çalışır
- Katalog kodda sabittir (`internal/sites/apps.go`); kullanıcı görüntü adı veya Docker bayrağı veremez.
- Konteyner `127.0.0.1:<port>` üzerinde yayınlanır (20000–29999 aralığında boş bir port, agent seçer), dışarı açılmaz.
- Güvenlik: `no-new-privileges`, 512 MB bellek ve 512 işlem sınırı, ayrıcalıklı mod ve docker.sock yok.
- Caddy, alan adı için `reverse_proxy` sanal host'u yazar (WAF ve erişim günlüğü açıksa onlar da eklenir); SSL otomatik.
- Veri adlandırılmış Docker volume'unda durur. Kaldırırken "verileri de sil" seçilmedikçe korunur.
- Docker yoksa ilk kurulumda `docker.io` paketi apt ile kurulur. Kurulum yarıda kalırsa konteyner, volume ve vhost geri alınır.
- Durum: `/var/lib/bektos/apps/state.json` (yalnızca root).

## Doğrulama durumu
- Birim testleri: katalog, `docker run` argümanları (yalnız loopback, sınırlar), vhost, geçersiz girdi reddi, API uçları.
- **Gerçek Docker ile denenmedi.** Test ortamındaki iç içe Docker diski doldurduğu için bu özellik canlı doğrulanmadı.
  Görüntü etiketleri (`:latest`, `:1`, `:stable`) elle seçildi; indirilemeyen bir etiket kurulumu hata ile geri alır.
  Gerçek bir VPS'te her uygulamayı bir kez kurup açarak doğrulayın.
