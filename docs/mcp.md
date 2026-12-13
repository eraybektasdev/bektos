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
`list_sites`, `get_system_info`, `scan_site`, `get_last_scan`, `list_scan_reports` (tüm sitelerin son tarama özeti), `get_vulnerability_db_status`, `update_vulnerability_db`, `get_site_logs`, `get_audit_log`, `list_notifications`, `check_site_dns` (DNS kaydı bu sunucuyu gösteriyor mu), `list_backups`, `get_remote_backup_status`, `get_backup_schedule`, `list_backup_files`, `get_redirects`, `list_trash` (çöp kutusu), `list_sftp_accounts` (ek SFTP hesapları) (okuma) ·
`create_site`, `deploy_site`, `create_backup` (`scope`: all/files/db), `set_backup_schedule`, `restore_backup`, `restore_backup_path`, `delete_backup`, `set_redirect`, `delete_redirect`, `set_error_page`, `delete_error_page`, `set_maintenance`, `block_ip`, `unblock_ip`, `allow_ip`, `remove_allowed_ip`, `set_ip_allow_only`, `set_hotlink_protection`, `chmod_file`, `zip_files`, `unzip_file`, `restore_trash_item`, `suspend_site`, `resume_site`, `delete_site` (yazma, tam yetkili token gerekir).

- **Dosya araçları:** `delete_file` artık dosyayı **çöp kutusuna** taşır (30 gün içinde `restore_trash_item` ile geri gelir); kalıcı silme ve çöpü boşaltma bilerek MCP'de yoktur. `unzip_file` var olan dosyaların üzerine yazmaz (üzerine yazma yalnız panelde, alan adı onayıyla). `chmod_file` herkese yazma izni ve setuid bitlerini sunucuda reddeder. Dosya araçları Node.js / Next.js sitelerinde de çalışır (kök: yayındaki güncel sürüm). SFTP hesabı açma, parola ve anahtar yönetimi MCP'de yoktur (yalnız `list_sftp_accounts`). Ayrıntı: files.md, sftp.md.

## Güvenlik tasarımı
- **Token kapsamı:** salt okunur token yalnızca okur ve tarama yapar. Tam yetkili token site oluşturur/siler. Hiçbir token, token oluşturamaz veya API anahtarlarını (Wordfence) değiştiremez; bunlar yalnızca tarayıcı oturumuyla yapılır. Token tek siteye (veya site listesine) kısıtlanmışsa `list_sites` yalnızca izinli siteleri gösterir; başka sitelerdeki ve genel araçlardaki (sistem, güvenlik duvarı, denetim, site oluşturma/silme) çağrılar `panel HTTP 403` ile döner. Ayrıntı: api-izinleri.md.
- **Önizleme önce:** `create_site` `confirm=true` verilmedikçe yalnızca ne yapılacağını listeler (dry run).
- **Geri yükleme de çift onaylı:** `restore_backup` ve `restore_backup_path` (tek dosya/klasör) sitenin alan adını `confirm_domain` olarak ister; öncesinde otomatik güvenlik yedeği alınır. `set_backup_schedule` saklama sayısını mevcut yedek sayısının altına indirirse sunucu `409` döner; kullanıcıdan onay alıp `confirm_prune=true` verin. Yedek **indirme** MCP'de yoktur (arşiv parola içerir; yalnızca tarayıcı oturumu).
- **Yönlendirme ve bakım araçları:** `set_maintenance enabled=true` ve `/` yolunu önekle yönlendiren `set_redirect` siteyi ziyaretçiye kapatır: `confirm_domain` (alan adı) ister, kullanıcıdan açık onay almadan çağırmayın. Kural, sayfa ve bakım ayarları sunucuda doğrulanır; Caddy yapılandırması geçersiz olursa otomatik geri alınır. Ayrıntı: yonlendirmeler.md.
- **WordPress Toolkit araçları:** `search_wp_extensions` (wordpress.org'da eklenti/tema arar; salt okunur), `list_wp_users` (parola hash'i yok), `preview_wp_search_replace` (yalnız önizleme: hiçbir şey değişmez), `get_wp_update_policy`, `set_wp_update_policy` (otomatik güncelleme politikası; `core:"all"` için `confirm_domain`). Eklenti/tema kurma, WordPress parolası sıfırlama, rol değiştirme ve arama-değiştirmeyi uygulama bilerek MCP'de yoktur (bkz. `wp-toolkit.md`).
- **Uygulama kataloğu:** `list_app_catalog` (salt okunur: uygulamalar, uygunluk, plan) ve `install_catalog_app` (`app`, `domain`, isteğe bağlı `php_version`, `title`, `admin_user`; `confirm=true` verilmedikçe yalnız önizleme yapar; kurulum için yönetici ya da `sites:write` izinli token gerekir). Parola yalnız yanıtta bir kez döner, kullanıcıya iletin. Serbest adres alanı yoktur. Kullanıcıdan açık onay almadan `confirm=true` vermeyin. Ayrıntı: `uygulama-katalogu.md`.
- **PHP sürümü araçları (yönetici yetkisi):** `get_php_versions` ve `get_php_install_status` (salt okunur), `install_php_version` ve `remove_php_version` (`version` yalnız izinli listeden, `confirm: "php<sürüm>"` ister; arka planda sürer, ilerleme `get_php_install_status` ile). Kaldırma, bir site/webmail/Adminer o sürümü kullanıyorsa ya da sürüm varsayılan `php` ise reddedilir. Kullanıcıdan açık onay almadan çağırmayın. Ondřej deposunu etkinleştirmek MCP'de yoktur (üçüncü taraf güven kararı; yalnızca tarayıcı oturumu). Ayrıntı: php.md.
- **IP engeli araçları:** `get_ipblock` (salt okunur), `block_ip` (IP/CIDR, `note`), `unblock_ip`, `allow_ip`, `remove_allowed_ip`, `set_ip_allow_only`, `set_hotlink_protection`. Kendi IP'nizi ya da /8 (IPv6 /32) ve daha geniş bir aralığı engellemek ve `set_ip_allow_only allow_only=true` siteyi ziyaretçiye kapatabilir: `confirm_domain` (alan adı) ister, kullanıcıdan açık onay almadan çağırmayın. Ülke/ASN engeli yoktur. Ayrıntı: ip-engeli.md.
- **E-posta araçları (salt okunur):** `get_mail` (kutular, kota, yönlendirme, otomatik yanıt, gereken DNS kayıtları; parola yok), `get_mail_usage` (kutu başına disk kullanımı), `check_mail_auth` (alan adı için MX/SPF/DKIM/DMARC/PTR denetimi). Kota, yönlendirme, otomatik yanıt ve parola sıfırlama MCP'de yoktur: yalnızca insanın tarayıcı oturumuyla yapılır; kullanıcıya ne yapacağını söyleyin. Bkz. `eposta-yonetimi.md`.
- **Trafik aracı:** `get_site_traffic` (salt okunur): `site_id` verilmezse tüm siteler özeti, verilirse istek sayısı, durum kodu dağılımı, bant genişliği, günlük seri ve en çok istenen yollar; `days`: 7, 30 ya da 90. Erişim günlüğü kapalıysa `enabled:false` döner. IP/User-Agent verisi yoktur. Ayrıntı: trafik.md.
- **Veritabanı araçları:** `list_db_tables` (tablolar, boyut, boş alan), `maintain_db_tables` (`action`: check | analyze | optimize | repair; `tables` boşsa tümü; repair tabloları yeniden yazar ve satır silebilir: önce otomatik yedek alınır, `confirm_domain` ister, kullanıcıdan açık onay almadan çağırmayın), `get_db_privileges` (kullanıcı-yetki matrisi), `get_db_remote_access` (uzak erişim izin listesi ve sunucu durumu). Döküm indirme/yükleme, uzak hesap açma/silme ve sunucu anahtarı MCP'de YOKTUR (veri ya da parola içerir; yalnızca tarayıcı oturumu). Ayrıntı: veritabani-araclari.md.
- **Ek adres araçları:** `list_hosts`, `add_host` (`kind`: subdomain | parked | addon, `host`, `root`), `set_host_root`, `delete_host` (`confirm_host` ister: ziyaretçiler adrese ulaşamaz olur, kullanıcıdan onay almadan çağırmayın; dosyalar silinmez). `dns=true` Cloudflare kaydını da yazar/siler (tam yetkili ya da `dns:write` izinli token gerekir). Park ve ek alan adı için `sites` yazma izinli bir token yeterlidir (token'ı veren yönetici bu kararı vermiş sayılır). Ayrıntı: alt-alan-adlari.md.
- **Denetim kaydı aracı:** `get_audit_log` isteğe bağlı `q`, `actor`, `action`, `status`, `ip`, `from`, `to`, `page`, `per_page` alır (salt okunur; `server` okuma izni gerekir). Parametresiz son 100 kaydı dizi olarak döner.
- **Bildirim aracı:** `list_notifications` (`limit` 1-200, `offset`) bildirim kutusunu okur; salt okunurdur, kanal/olay ayarı ve okundu/silme MCP'de yoktur (`server` okuma izni gerekir).
- **DNS aracı:** `check_site_dns` (`site_id`) sitenin alan adı/www/takma adlarının DNS durumunu söyler; salt okunurdur, DNS kaydı yazan MCP aracı yoktur (kayıt değişikliği insanın tarayıcı oturumuyla yapılır; `sites` okuma izni yeter).
- **Askıya alma önizlemeli:** `suspend_site` / `resume_site` `confirm=true` verilmedikçe yalnızca ne olacağını söyler. Dahili asistana verilmez (salt okunur).
- **Silme çift onaylı:** `delete_site` silinecek sitenin alan adını `confirm_domain` olarak ister ve panelde kayıtlı adla karşılaştırır, yanlış `site_id` başka siteyi silemez.
- **İz bırakır:** ajan işlemleri denetim kaydında `token:<ad>` olarak görünür. Token iptal edilince ya da süresi dolunca anında geçersiz olur (süre dolumu `panel HTTP 401`, izinli IP dışı kullanım `403`); IP kısıtı ve son kullanma tarihi için bkz. api-izinleri.md.
- Token yalnızca bir kez gösterilir, panelde yalnızca özeti (hash) saklanır.

## Bayi araçları

`list_resellers`, `get_reseller` (salt okunur) ve `set_reseller_limits` (kota/marka; `confirm=true` verilmedikçe önizleme) yalnız yönetici ya da tam yetkili token'da çalışır; salt okunur, özel ve siteye kısıtlı token'lar reddedilir. Bayi hesabı açma/silme MCP'de yoktur. Ayrıntı: [bayiler.md](bayiler.md).
