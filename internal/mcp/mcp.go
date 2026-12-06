// Package mcp exposes the panel's REST API as Model Context Protocol tools over stdio,
// so AI agents can manage sites. Safety rules: writes need an explicit confirmation
// argument, creation previews (dry run) unless confirmed, and everything is bounded
// by the scope of the API token the agent was given.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const protocolVersion = "2024-11-05"

type Server struct {
	BaseURL string // e.g. http://127.0.0.1:8443
	Token   string
	Client  *http.Client
}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	handler     func(s *Server, args map[string]any) (string, error)
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

var (
	str  = map[string]any{"type": "string"}
	bol  = map[string]any{"type": "boolean"}
	intg = map[string]any{"type": "integer"}
)

var tools = []tool{
	{"get_system_info", "Sunucu ve panel hakkında temel bilgi.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/system", nil) }},
	{"list_sites", "Panelde kayıtlı tüm siteleri listeler (id, alan adı, tür, durum). Token tek siteye/site listesine kısıtlıysa yalnızca izinli siteleri listeler; kısıtlı token başka sitelerde ve genel uçlarda (sistem, güvenlik duvarı, denetim, site oluşturma/silme vb.) HTTP 403 alır.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/sites", nil) }},
	{"create_site", "Yeni site oluşturur. confirm=true verilmedikçe SADECE önizleme yapar (hiçbir şey kurulmaz). kind: wordpress | nextjs | node | static. wordpress için admin_email, nextjs/node için repo_url (https) gerekir. Kurulum dakikalar sürebilir. WordPress giriş bilgileri yalnızca bir kez döner, kullanıcıya iletin.",
		obj(map[string]any{"domain": str, "kind": str, "admin_email": str, "repo_url": str, "branch": str,
			"env": map[string]any{"type": "object", "additionalProperties": str}, "confirm": bol}, "domain", "kind"),
		toolCreateSite},
	{"deploy_site", "Next.js/Node sitesini yeniden yayınlar (git'ten yeni sürüm kurar; başarısızsa önceki sürüme döner). site_id gerekir. env verilirse ortam değişkenlerinin TAMAMINI değiştirir.",
		obj(map[string]any{"site_id": intg, "env": map[string]any{"type": "object", "additionalProperties": str}}, "site_id"),
		toolDeploy},
	{"get_site_logs", "Next.js/Node uygulamasının son 200 satır günlüğü.", obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/logs", id), nil)
		}},
	{"scan_site", "WordPress sitesinde güvenlik taraması yapar (bilinen açıklar, değiştirilmiş çekirdek dosyaları, yüklemelerde PHP dosyası). Salt okunurdur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/scan", id), map[string]any{})
		}},
	{"get_last_scan", "Bir WordPress sitesinin en son kaydedilmiş tarama raporunu getirir.", obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/scan", id), nil)
		}},
	{"list_scan_reports", "Tüm WordPress sitelerinin en son zafiyet taraması özeti: tarih, puan, önem derecesine göre bulgu sayıları; hiç taranmamış siteler scanned=false. Ayrıntı için get_last_scan, yenilemek için scan_site. Salt okunurdur.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/security/scans", nil) }},
	{"get_vulnerability_db_status", "Zafiyet veritabanının (bektoswp) durumu: kayıt sayısı, son güncelleme.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/vuln", nil) }},
	{"update_vulnerability_db", "Zafiyet veritabanını arka planda günceller (birkaç dakika sürer).", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) {
			return s.api("POST", "/vuln/update", map[string]any{})
		}},
	{"update_wordpress", "WordPress sitesini günceller. target: core | plugin | theme | all; plugin/theme için slug ile tek öğe seçilebilir. Önce otomatik yedek alınır, güncelleme sonrası site yüklenmezse otomatik geri yüklenir. Önce scan_site ile neyin güncel olmadığına bakın.",
		obj(map[string]any{"site_id": intg, "target": str, "slug": str}, "site_id", "target"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			body := map[string]any{"target": strArg(a, "target")}
			if v := strArg(a, "slug"); v != "" {
				body["slug"] = v
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/update", id), body)
		}},
	{"get_database_info", "WordPress sitesinin veritabanı özeti: boyut, en büyük tablolar, eski revizyon/spam/çöp yorum/önbellek sayıları, autoload boyutu (1000 KB üstü siteyi yavaşlatır). Salt okunur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/db", id), nil)
		}},
	{"list_extra_databases", "WordPress sitesinin ek veritabanlarını listeler (ad, boyut, tablo sayısı; parola yok). Salt okunur. Oluşturma, parola sıfırlama ve silme MCP'de yoktur: parola içerir, insanın tarayıcı oturumuyla yapılır.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/db/extra", id), nil)
		}},
	{"check_site_dns", "Sitenin alan adı, www ve yönlendirme takma adlarının DNS kaydının bu sunucuyu gösterip göstermediğini söyler (ok | mismatch | proxied | none | unknown | error; çözülen adreslerle). Salt okunur. DNS kaydı eklemek/düzenlemek/silmek MCP'de yoktur: yalnızca insanın tarayıcı oturumuyla yapılır; kullanıcıya hangi kaydın gerektiğini söyleyin.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/dns-check", id), nil)
		}},
	{"clean_database", "WordPress veritabanını temizler. op: revisions (eski sürümleri sil) | spam (spam yorumları sil) | trash (çöpteki yorumları sil) | transients (süresi dolmuş önbellek) | optimize (tabloları sıkıştır). Silme işlemlerinden önce otomatik yedek alınır. Keyfi SQL çalıştırılamaz.",
		obj(map[string]any{"site_id": intg, "op": str}, "site_id", "op"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/db/clean", id), map[string]any{"op": strArg(a, "op")})
		}},
	{"clone_site", "WordPress sitesini YENİ bir alan adına kopyalar (dosyalar + veritabanı; adresler otomatik değişir). backup verilirse canlı site yerine o yedekten kopyalar (\"yeni isimle geri yükle\"). staging=true: arama motorlarına kapatır ve siteye parola koyar (parola yalnızca bir kez döner, kullanıcıya iletin). Kaynak siteyi değiştirmez. Alan adının A kaydı sunucuya yönlenmiş olmalı. confirm=true verilmedikçe SADECE önizleme yapar.",
		obj(map[string]any{"site_id": intg, "domain": str, "backup": str, "staging": bol, "confirm": bol}, "site_id", "domain"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			if ok, _ := a["confirm"].(bool); !ok {
				return fmt.Sprintf("ÖNİZLEME: site #%d, %q alan adına kopyalanacak (staging=%v, yedek=%q). Hiçbir şey yapılmadı; onay alıp confirm=true ile tekrar çağırın.",
					id, strArg(a, "domain"), a["staging"], strArg(a, "backup")), nil
			}
			body := map[string]any{"domain": strArg(a, "domain"), "staging": a["staging"] == true}
			if v := strArg(a, "backup"); v != "" {
				body["backup"] = v
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/clone", id), body)
		}},
	{"push_to_live", "Staging (test) WordPress sitesini CANLI siteye aktarır; canlı siteyi DEĞİŞTİRİR. what: code (tema/eklenti/mu-plugin dosyaları) | db (veritabanı: canlıdaki yeni sipariş/yorumların üzerine yazar!) | all. Canlı sitenin yedeği otomatik alınır, aktarım sonrası site yüklenmezse geri yüklenir. Yüklemeler (uploads), wp-config.php ve WordPress çekirdeği aktarılmaz. confirm_domain alanına CANLI sitenin alan adını aynen yazın; kullanıcıdan açık onay almadan çağırmayın. Önce list_sites ile doğru site_id'leri doğrulayın.",
		obj(map[string]any{"site_id": intg, "target_id": intg, "what": str, "confirm_domain": str}, "site_id", "target_id", "what", "confirm_domain"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			tid, err := intArg(a, "target_id")
			if err != nil {
				return "", err
			}
			if strArg(a, "confirm_domain") == "" {
				return "", fmt.Errorf("confirm_domain gerekli: CANLI sitenin alan adını aynen yazın")
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/push", id), map[string]any{"target_id": tid, "what": strArg(a, "what"), "confirm_domain": strArg(a, "confirm_domain")})
		}},
	{"list_files", "WordPress sitesinin klasörünü listeler (path: site kökünden yol, ör. / veya /wp-content/themes). wp-config.php görünmez.",
		obj(map[string]any{"site_id": intg, "path": str}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			p := strArg(a, "path")
			if p == "" {
				p = "/"
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/files?path=%s", id, url.QueryEscape(p)), nil)
		}},
	{"read_file", "WordPress sitesindeki bir metin dosyasının içeriğini okur (en fazla 100 KB gösterilir). wp-config.php okunamaz.",
		obj(map[string]any{"site_id": intg, "path": str}, "site_id", "path"),
		toolReadFile},
	{"write_file", "WordPress sitesinde dosya oluşturur ya da içeriğini DEĞİŞTİRİR (en fazla 1 MB metin). Eski içerik geri alınamaz: önce create_backup düşünün; kullanıcı onayı olmadan kod dosyalarını değiştirmeyin.",
		obj(map[string]any{"site_id": intg, "path": str, "content": str}, "site_id", "path", "content"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			c, _ := a["content"].(string)
			if len(c) > 1<<20 {
				return "", fmt.Errorf("içerik 1 MB'tan büyük")
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/files/content", id), map[string]any{"path": strArg(a, "path"), "data": base64.StdEncoding.EncodeToString([]byte(c))})
		}},
	{"delete_file", "WordPress sitesinden dosya veya klasörü (içindekilerle) KALICI siler. confirm_path alanına silinecek yolu aynen yazın; kullanıcıdan onay almadan çağırmayın.",
		obj(map[string]any{"site_id": intg, "path": str, "confirm_path": str}, "site_id", "path", "confirm_path"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			if strArg(a, "path") == "" || strArg(a, "path") != strArg(a, "confirm_path") {
				return "", fmt.Errorf("confirm_path, path ile aynı olmalı")
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/files?path=%s", id, url.QueryEscape(strArg(a, "path"))), nil)
		}},
	{"list_backups", "Bir sitenin yedeklerini listeler (en yeni önce). Son 7 yedek saklanır; paneller günde bir otomatik yedek alır.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/backups", id), nil)
		}},
	{"get_remote_backup_status", "Uzak (sunucu dışı, S3 uyumlu) yedek ayarının durumunu verir: açık mı, hangi kova, şifreli mi. Gizli anahtarlar asla döndürülmez. Ayarı yalnızca panel yöneticisi arayüzden değiştirebilir; list_backups uzaktaki kopyaları da (remote:true) gösterir ve restore_backup yalnızca uzakta kalan bir yedeği de geri yükleyebilir.",
		obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/remote", nil) }},
	{"get_firewall_status", "Güvenlik duvarının durumunu verir: katı mod, açık portlar, engelli IP'ler, fail2ban'ın engellediği adresler ve WordPress giriş koruması. Değiştirmek kilitlenme riski taşıdığı için yalnızca panel yöneticisi arayüzden yapabilir.",
		obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/firewall", nil) }},
	{"get_resource_usage", "Sunucunun son CPU/bellek/disk durumunu ve uyarıları (disk dolu vb.) verir; kind=sites ile her sitenin disk, yedek, bellek kullanımını listeler.",
		obj(map[string]any{"kind": str}),
		func(s *Server, a map[string]any) (string, error) {
			if strArg(a, "kind") == "sites" {
				return s.api("GET", "/system/usage", nil)
			}
			return s.api("GET", "/system/metrics?hours=1", nil)
		}},
	{"get_php_settings", "WordPress sitesinin PHP sürümünü, sunucuda kurulu sürümleri ve bellek/yükleme sınırlarını verir.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/php", id), nil)
		}},
	{"set_php_settings", "WordPress sitesinin PHP sınırlarını (memory_limit, upload_max_filesize, post_max_size, max_execution_time, max_input_vars) ve/veya PHP sürümünü değiştirir. Boş/0 değer = PHP varsayılanı; verilmeyen alanlar da varsayılana döner, bu yüzden önce get_php_settings ile mevcut değerleri alın. Sürüm değişimi sonrası site yanıt vermezse otomatik geri alınır.",
		obj(map[string]any{"site_id": intg, "version": str, "memory_limit": str, "upload_max_filesize": str, "post_max_size": str, "max_execution_time": intg, "max_input_vars": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			num := func(k string) int { n, _ := intArg(a, k); return int(n) }
			return s.api("PUT", fmt.Sprintf("/sites/%d/php", id), map[string]any{"version": strArg(a, "version"), "settings": map[string]any{
				"memory_limit": strArg(a, "memory_limit"), "upload_max_filesize": strArg(a, "upload_max_filesize"), "post_max_size": strArg(a, "post_max_size"),
				"max_execution_time": num("max_execution_time"), "max_input_vars": num("max_input_vars")}})
		}},
	{"list_cron_jobs", "Bir sitenin zamanlı görevlerini (cron) listeler. Görev eklemek/silmek komut çalıştırdığı için yalnızca panel yöneticisi arayüzden yapabilir.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/cron", id), nil)
		}},
	{"get_cron_log", "Sitenin zamanlı görev çıktısının (cron.log) son kısmını verir.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/cron/log", id), nil)
		}},
	{"create_backup", "Sitenin yedeğini hemen alır (WordPress: dosyalar + veritabanı; Next.js/Node: kod, sürümler, .env). Mevcut siteyi değiştirmez.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/backups", id), map[string]any{})
		}},
	{"restore_backup", "Siteyi bir yedeğe GERİ YÜKLER: mevcut dosya ve veritabanının üzerine yazar (öncesinde otomatik güvenlik yedeği alınır). confirm_domain alanına sitenin alan adını aynen yazmalısınız; kullanıcıdan açık onay almadan çağırmayın.",
		obj(map[string]any{"site_id": intg, "name": str, "confirm_domain": str}, "site_id", "name", "confirm_domain"),
		toolRestore},
	{"delete_backup", "Tek bir yedeği siler (geri alınamaz).",
		obj(map[string]any{"site_id": intg, "name": str}, "site_id", "name"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/backups/%s", id, url.PathEscape(strArg(a, "name"))), nil)
		}},
	{"delete_site", "Siteyi ve tüm dosya/veritabanını KALICI olarak siler. Geri alınamaz. confirm_domain alanına silinecek sitenin alan adını aynen yazmalısınız; kullanıcıdan açık onay almadan çağırmayın.",
		obj(map[string]any{"site_id": intg, "confirm_domain": str}, "site_id", "confirm_domain"),
		toolDelete},
	{"suspend_site", "Siteyi askıya alır: ziyaretçiler 503 'askıya alındı' sayfası görür, PHP havuzu/uygulama servisi durur, zamanlı görevler ve otomatik yedekler atlanır; veri silinmez. confirm=true verilmedikçe SADECE önizleme yapar. Müşteri sitesini kapatır; kullanıcıdan açık onay almadan çağırmayın. reason (en fazla 200 karakter) yalnızca işlem kaydına yazılır.",
		obj(map[string]any{"site_id": intg, "reason": str, "confirm": bol}, "site_id"),
		func(s *Server, a map[string]any) (string, error) { return toolSuspend(s, a, true) }},
	{"resume_site", "Askıdaki siteyi geri açar (havuz/servis, zamanlı görevler ve Caddy yapılandırması eski haline döner). confirm=true verilmedikçe SADECE önizleme yapar; kullanıcıdan açık onay almadan çağırmayın.",
		obj(map[string]any{"site_id": intg, "confirm": bol}, "site_id"),
		func(s *Server, a map[string]any) (string, error) { return toolSuspend(s, a, false) }},
	{"get_audit_log", "Panelin işlem kayıtları (kim, ne zaman, ne yaptı, hangi IP'den). Parametresiz son 100 kaydın dizisi; süzgeç/sayfa verilirse {items,total,page,per_page,pages}. Süzgeçler: q, actor, action (\"site.*\" önek), status (ok|failed), ip, from/to (YYYY-MM-DD veya RFC3339), page, per_page (en çok 500). Salt okunur.",
		obj(map[string]any{"q": str, "actor": str, "action": str, "status": str, "ip": str, "from": str, "to": str, "page": intg, "per_page": intg}),
		func(s *Server, a map[string]any) (string, error) {
			v := url.Values{}
			for _, k := range []string{"q", "actor", "action", "status", "ip", "from", "to"} {
				if x := strArg(a, k); x != "" {
					v.Set(k, x)
				}
			}
			for _, k := range []string{"page", "per_page"} {
				if _, ok := a[k]; ok {
					n, err := intArg(a, k)
					if err != nil {
						return "", err
					}
					v.Set(k, strconv.FormatInt(n, 10))
				}
			}
			p := "/audit"
			if len(v) > 0 {
				p += "?" + v.Encode()
			}
			return s.api("GET", p, nil)
		}},
	{"list_notifications", "Panelin bildirim kutusu: son olaylar (yedek hatası, site kapalı, SSL süresi, güvenlik taraması, disk dolu, bellek yüksek, başarısız girişler). Her kayıtta tür, seviye (info|warn|crit), başlık, ilgili site ve webhook/e-posta gönderim durumu bulunur. limit 1-200 (varsayılan 30), offset isteğe bağlı. Token'da okundu durumu yoktur (hepsi okunmamış görünür). Salt okunur; kanalları ve olay seçimini yalnızca panel yöneticisi arayüzden değiştirir.",
		obj(map[string]any{"limit": intg, "offset": intg}),
		func(s *Server, a map[string]any) (string, error) {
			v := url.Values{}
			if _, ok := a["limit"]; ok {
				n, err := intArg(a, "limit")
				if err != nil {
					return "", err
				}
				v.Set("limit", strconv.FormatInt(n, 10))
			}
			if f, ok := a["offset"].(float64); ok {
				if f < 0 || f != float64(int64(f)) {
					return "", fmt.Errorf("offset sıfır ya da pozitif bir tam sayı olmalı")
				}
				v.Set("offset", strconv.FormatInt(int64(f), 10))
			}
			p := "/notifications"
			if len(v) > 0 {
				p += "?" + v.Encode()
			}
			return s.api("GET", p, nil)
		}},
}

func intArg(a map[string]any, k string) (int64, error) {
	f, ok := a[k].(float64)
	if !ok || f != float64(int64(f)) || f <= 0 {
		return 0, fmt.Errorf("%s pozitif bir tam sayı olmalı", k)
	}
	return int64(f), nil
}

func strArg(a map[string]any, k string) string { s, _ := a[k].(string); return strings.TrimSpace(s) }

func toolCreateSite(s *Server, a map[string]any) (string, error) {
	body := map[string]any{"domain": strArg(a, "domain"), "kind": strArg(a, "kind")}
	for _, k := range []string{"admin_email", "repo_url", "branch"} {
		if v := strArg(a, k); v != "" {
			body[k] = v
		}
	}
	if env, ok := a["env"].(map[string]any); ok {
		body["env"] = env
	}
	confirmed, _ := a["confirm"].(bool)
	body["dry_run"] = !confirmed
	out, err := s.api("POST", "/sites", body)
	if err != nil {
		return "", err
	}
	if !confirmed {
		out += "\n\n(ÖNİZLEME: hiçbir şey kurulmadı. Kurmak için kullanıcıdan onay alıp confirm=true ile tekrar çağırın.)"
	}
	return out, nil
}

func toolDeploy(s *Server, a map[string]any) (string, error) {
	id, err := intArg(a, "site_id")
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if env, ok := a["env"].(map[string]any); ok {
		body["env"] = env
	}
	return s.api("POST", fmt.Sprintf("/sites/%d/deploy", id), body)
}

func toolReadFile(s *Server, a map[string]any) (string, error) {
	id, err := intArg(a, "site_id")
	if err != nil {
		return "", err
	}
	req, _ := http.NewRequest("GET", strings.TrimRight(s.BaseURL, "/")+fmt.Sprintf("/api/v1/sites/%d/files/content?path=%s", id, url.QueryEscape(strArg(a, "path"))), nil)
	req.Header.Set("Authorization", "Bearer "+s.Token)
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 2 * time.Minute}
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("panele ulaşılamadı: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	if resp.StatusCode >= 400 {
		var e struct{ Error string }
		_ = json.Unmarshal(b, &e)
		return "", fmt.Errorf("panel HTTP %d: %s", resp.StatusCode, e.Error)
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", fmt.Errorf("bu bir ikili dosya (%d bayt), metin olarak gösterilemez", len(b))
	}
	out := string(b)
	if len(out) > 100<<10 {
		out = out[:100<<10] + fmt.Sprintf("\n… (kesildi, toplam %d bayt)", len(b))
	}
	return out, nil
}

func toolRestore(s *Server, a map[string]any) (string, error) {
	id, err := intArg(a, "site_id")
	if err != nil {
		return "", err
	}
	if strArg(a, "confirm_domain") == "" {
		return "", fmt.Errorf("confirm_domain gerekli: geri yüklenecek sitenin alan adını aynen yazın")
	}
	return s.api("POST", fmt.Sprintf("/sites/%d/backups/%s/restore", id, url.PathEscape(strArg(a, "name"))),
		map[string]any{"confirm_domain": strArg(a, "confirm_domain")})
}

// toolDelete refuses unless the caller proves intent by repeating the exact domain,
// and re-checks it against the panel so a wrong id cannot delete another site.
func toolDelete(s *Server, a map[string]any) (string, error) {
	id, err := intArg(a, "site_id")
	if err != nil {
		return "", err
	}
	want := strings.ToLower(strArg(a, "confirm_domain"))
	if want == "" {
		return "", fmt.Errorf("confirm_domain gerekli: silinecek sitenin alan adını aynen yazın")
	}
	list, err := s.api("GET", "/sites", nil)
	if err != nil {
		return "", err
	}
	var sites []struct {
		ID     int64  `json:"id"`
		Domain string `json:"domain"`
	}
	if err := json.Unmarshal([]byte(list), &sites); err != nil {
		return "", err
	}
	for _, st := range sites {
		if st.ID == id {
			if st.Domain != want {
				return "", fmt.Errorf("confirm_domain (%s) site #%d ile eşleşmiyor (%s). Silinmedi", want, id, st.Domain)
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d", id), nil)
		}
	}
	return "", fmt.Errorf("site #%d bulunamadı", id)
}

// api performs a request against the panel and returns the response body.
func (s *Server) api(method, path string, body any) (string, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, strings.TrimRight(s.BaseURL, "/")+"/api/v1"+path, rd)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Minute}
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("panele ulaşılamadı: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		var e struct{ Error string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return "", fmt.Errorf("panel HTTP %d: %s", resp.StatusCode, e.Error)
		}
		return "", fmt.Errorf("panel HTTP %d", resp.StatusCode)
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, b, "", "  ") == nil {
		return pretty.String(), nil
	}
	return string(b), nil
}

// Handle processes one JSON-RPC message; it returns nil for notifications.
func (s *Server) Handle(line []byte) []byte {
	var req rpcReq
	if err := json.Unmarshal(line, &req); err != nil {
		return mustJSON(rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
	}
	if len(req.ID) == 0 { // notification
		return nil
	}
	reply := func(result any) []byte { return mustJSON(rpcResp{JSONRPC: "2.0", ID: req.ID, Result: result}) }
	fail := func(code int, msg string) []byte {
		return mustJSON(rpcResp{JSONRPC: "2.0", ID: req.ID, Error: &rpcErr{code, msg}})
	}
	switch req.Method {
	case "initialize":
		return reply(map[string]any{"protocolVersion": protocolVersion,
			"capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo":   map[string]any{"name": "bektos", "version": "0.1.0"}})
	case "ping":
		return reply(map[string]any{})
	case "tools/list":
		return reply(map[string]any{"tools": tools})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return fail(-32602, "invalid params")
		}
		for _, t := range tools {
			if t.Name == p.Name {
				if p.Arguments == nil {
					p.Arguments = map[string]any{}
				}
				text, err := t.handler(s, p.Arguments)
				if err != nil {
					return reply(map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": "Hata: " + err.Error()}}})
				}
				return reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}})
			}
		}
		return fail(-32602, "bilinmeyen araç: "+p.Name)
	}
	return fail(-32601, "method not found")
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// Serve runs the stdio loop (one JSON message per line).
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if resp := s.Handle(line); resp != nil {
			if _, err := out.Write(append(resp, '\n')); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// ToolInfo is the public description of one tool, for callers that drive the tools in-process.
type ToolInfo struct {
	Name        string
	Description string
	Schema      map[string]any
}

// ToolInfos lists the tools whose names are in allow.
func ToolInfos(allow map[string]bool) []ToolInfo {
	var out []ToolInfo
	for _, t := range tools {
		if allow[t.Name] {
			out = append(out, ToolInfo{t.Name, t.Description, t.InputSchema})
		}
	}
	return out
}

// Call runs one tool by name.
func (s *Server) Call(name string, args map[string]any) (string, error) {
	for _, t := range tools {
		if t.Name == name {
			if args == nil {
				args = map[string]any{}
			}
			return t.handler(s, args)
		}
	}
	return "", fmt.Errorf("bilinmeyen araç: %s", name)
}

func toolSuspend(s *Server, a map[string]any, on bool) (string, error) {
	id, err := intArg(a, "site_id")
	if err != nil {
		return "", err
	}
	if confirmed, _ := a["confirm"].(bool); !confirmed {
		list, err := s.api("GET", "/sites", nil)
		if err != nil {
			return "", err
		}
		var all []struct {
			ID     int64  `json:"id"`
			Domain string `json:"domain"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(list), &all); err != nil {
			return "", err
		}
		for _, st := range all {
			if st.ID == id {
				act := "askıya ALINACAK (ziyaretçiler 503 görür, servisler ve yedekler durur)"
				if !on {
					act = "geri AÇILACAK"
				}
				return fmt.Sprintf("ÖNİZLEME: %s (#%d, şu anki durum: %s) %s. Hiçbir şey değiştirilmedi; uygulamak için confirm=true verin.", st.Domain, id, st.Status, act), nil
			}
		}
		return "", fmt.Errorf("site #%d bulunamadı", id)
	}
	path, body := fmt.Sprintf("/sites/%d/resume", id), map[string]any{}
	if on {
		path = fmt.Sprintf("/sites/%d/suspend", id)
		if r := strArg(a, "reason"); r != "" {
			body["reason"] = r
		}
	}
	return s.api("POST", path, body)
}
