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
`list_sites`, `get_system_info`, `scan_site`, `get_last_scan`, `get_vulnerability_db_status`, `update_vulnerability_db`, `get_site_logs`, `get_audit_log`, `list_backups`, `get_remote_backup_status` (okuma) ·
`create_site`, `deploy_site`, `create_backup`, `restore_backup`, `delete_backup`, `delete_site` (yazma, tam yetkili token gerekir).

## Güvenlik tasarımı
- **Token kapsamı:** salt okunur token yalnızca okur ve tarama yapar. Tam yetkili token site oluşturur/siler. Hiçbir token, token oluşturamaz veya API anahtarlarını (Wordfence) değiştiremez; bunlar yalnızca tarayıcı oturumuyla yapılır.
- **Önizleme önce:** `create_site` `confirm=true` verilmedikçe yalnızca ne yapılacağını listeler (dry run).
- **Geri yükleme de çift onaylı:** `restore_backup` sitenin alan adını `confirm_domain` olarak ister; öncesinde otomatik güvenlik yedeği alınır.
- **Silme çift onaylı:** `delete_site` silinecek sitenin alan adını `confirm_domain` olarak ister ve panelde kayıtlı adla karşılaştırır, yanlış `site_id` başka siteyi silemez.
- **İz bırakır:** ajan işlemleri denetim kaydında `token:<ad>` olarak görünür. Token iptal edilince anında geçersiz olur.
- Token yalnızca bir kez gösterilir, panelde yalnızca özeti (hash) saklanır.
