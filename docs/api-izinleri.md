# Ayrıntılı API izinleri

Ayarlar → API token'ları → "Özel (ayrıntılı izinler)". Her kaynak için **Yok / Okuma / Okuma + yazma** seçilir; token yalnızca izin verilen
kaynaklara ve işlemlere ulaşır, gerisi `403` döner. "Salt okunur" ve "Tam yetki" seçenekleri eskisi gibi çalışır.

| Kaynak | Kapsadığı API yolları |
|---|---|
| sites | `/sites`, `/sites/{id}`, deploy, logs, php, cron, cache, hook, protect, update, clone, push, sftp, `/import` |
| files | `/sites/{id}/files*` (dosya içeriği dahil) |
| database | `/sites/{id}/db*` |
| backups | `/sites/{id}/backups*`, `/remote*` |
| security | `/sites/{id}/scan`, `malware-scan`, `quarantine`, `/security*`, `/vuln*` |
| firewall / mail / dns / apps | `/firewall*`, `/mail*`, `/dns*`, `/apps*` |
| server | `/system*`, `/updates*`, `/ssl`, `/audit`, `/notify*` |

- **Okuma**: yalnızca GET (ve yalnızca bakan tarama istekleri). **Okuma + yazma**: her şey.
- Kullanıcılar, token yönetimi, parola, 2FA ve asistan ayarları **hiçbir özel token'la** erişilemez (zaten yalnızca tarayıcı oturumu).
- Olumsuz taraf: izin kaynak düzeyindedir; belirli bir siteyle sınırlama yoktur (bir token tüm sitelerde aynı izni taşır).
- MCP araçları aynı token'la çalışır; izin dışı araç çağrısı "403" hatası döner.
- Doğrulama: yol→kaynak eşlemesi ve izin kuralı birim testlerle, uçtan uca bir özel token (okuma/yazma/yasak yollar) API testiyle denendi.
  Eşleme elle yazıldığı için yeni bir uç eklenirse `internal/api/perms.go` güncellenmelidir; eşlenmeyen yollar varsayılan olarak **reddedilir**.
