# bektOS + yapay zekâ ajanları (MCP)

Panelin tüm işlemleri bir REST API'dir; `bektos-mcp` aynı API'yi [MCP](https://modelcontextprotocol.io) araçları olarak Claude gibi ajanlara açar.

## Kurulum
1. Panelde **API token'ları** bölümünden token oluşturun (başta **salt okunur** önerilir).
2. Ajanınızın MCP ayarına ekleyin (Claude Desktop örneği):

```json
{
  "mcpServers": {
    "bektos": {
      "command": "/yol/bektos-mcp",
      "env": { "BEKTOS_URL": "http://127.0.0.1:8443", "BEKTOS_TOKEN": "bk_..." }
    }
  }
}
```

Uzak sunucudaki paneli SSH tüneliyle (`ssh -L 8443:127.0.0.1:8443 ...`) yerelden erişilebilir yapın.

## Araçlar
`list_sites`, `get_system_info`, `scan_site`, `get_last_scan`, `list_scan_reports` (tüm sitelerin son tarama özeti), `get_vulnerability_db_status`, `update_vulnerability_db`, `get_site_logs`, `get_audit_log`, `list_notifications`, `check_site_dns` (DNS kaydı bu sunucuyu gösteriyor mu), `list_backups`, `get_remote_backup_status` (okuma) ·
`create_site`, `deploy_site`, `create_backup`, `restore_backup`, `delete_backup`, `suspend_site`, `resume_site`, `delete_site` (yazma, tam yetkili token gerekir).

## Güvenlik tasarımı
- **Token kapsamı:** salt okunur token yalnızca okur ve tarama yapar. Tam yetkili token site oluşturur/siler. Hiçbir token, token oluşturamaz veya API anahtarlarını (Wordfence) değiştiremez; bunlar yalnızca tarayıcı oturumuyla yapılır. Token tek siteye (veya site listesine) kısıtlanmışsa `list_sites` yalnızca izinli siteleri gösterir; başka sitelerdeki ve genel araçlardaki (sistem, güvenlik duvarı, denetim, site oluşturma/silme) çağrılar `panel HTTP 403` ile döner. Ayrıntı: api-izinleri.md.
- **Önizleme önce:** `create_site` `confirm=true` verilmedikçe yalnızca ne yapılacağını listeler (dry run).
- **Geri yükleme de çift onaylı:** `restore_backup` sitenin alan adını `confirm_domain` olarak ister; öncesinde otomatik güvenlik yedeği alınır.
- **Denetim kaydı aracı:** `get_audit_log` isteğe bağlı `q`, `actor`, `action`, `status`, `ip`, `from`, `to`, `page`, `per_page` alır (salt okunur; `server` okuma izni gerekir). Parametresiz son 100 kaydı dizi olarak döner.
- **Bildirim aracı:** `list_notifications` (`limit` 1-200, `offset`) bildirim kutusunu okur; salt okunurdur, kanal/olay ayarı ve okundu/silme MCP'de yoktur (`server` okuma izni gerekir).
- **DNS aracı:** `check_site_dns` (`site_id`) sitenin alan adı/www/takma adlarının DNS durumunu söyler; salt okunurdur, DNS kaydı yazan MCP aracı yoktur (kayıt değişikliği insanın tarayıcı oturumuyla yapılır; `sites` okuma izni yeter).
- **Askıya alma önizlemeli:** `suspend_site` / `resume_site` `confirm=true` verilmedikçe yalnızca ne olacağını söyler. Dahili asistana verilmez (salt okunur).
- **Silme çift onaylı:** `delete_site` silinecek sitenin alan adını `confirm_domain` olarak ister ve panelde kayıtlı adla karşılaştırır, yanlış `site_id` başka siteyi silemez.
- **İz bırakır:** ajan işlemleri denetim kaydında `token:<ad>` olarak görünür. Token iptal edilince ya da süresi dolunca anında geçersiz olur (süre dolumu `panel HTTP 401`, izinli IP dışı kullanım `403`); IP kısıtı ve son kullanma tarihi için bkz. api-izinleri.md.
- Token yalnızca bir kez gösterilir, panelde yalnızca özeti (hash) saklanır.
