// Package mcp exposes the panel's REST API as Model Context Protocol tools over stdio,
// so AI agents can manage sites. Safety rules: writes need an explicit confirmation
// argument, creation previews (dry run) unless confirmed, and everything is bounded
// by the scope of the API token the agent was given.
package mcp

import (
	"bufio"
	"bytes"
	"context"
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
	// Ctx, when set, bounds every request the tools make (the in-panel assistant sets its own deadline here).
	Ctx context.Context
}

func (s *Server) ctx() context.Context {
	if s.Ctx != nil {
		return s.Ctx
	}
	return context.Background()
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
	{"list_app_catalog", "Uygulama kataloğu (salt okunur): WordPress dışında kurulabilen hazır uygulamalar (Nextcloud, Matomo, Laravel iskeleti, statik site şablonları). Her kayıt için ad, sürüm, gereksinimler, bu sunucuya uygunluk (fit.blockers boşsa kurulabilir), kurulum planı ve bu uygulamadan kurulmuş siteler döner. Kaynaklar panele gömülü ve sabittir; serbest adres yoktur.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/catalog", nil) }},
	{"install_catalog_app", "Katalogdan uygulama kurar ve panelde site olarak ekler (alan adı, veritabanı otomatik). confirm=true verilmedikçe SADECE önizleme yapar (plan ve uygunluk; hiçbir şey kurulmaz). app: list_app_catalog'daki id. Kurulum dakikalar sürebilir. Yönetici parolası/veritabanı bilgisi yalnızca bir kez döner, kullanıcıya iletin; saklanmaz. Kurulum için yönetici ya da sites:write izinli token gerekir.",
		obj(map[string]any{"app": str, "domain": str, "php_version": str, "title": str, "admin_user": str, "confirm": bol}, "app", "domain"),
		toolInstallCatalogApp},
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
	{"list_db_tables", "WordPress sitesinin bir veritabanındaki tabloları listeler (ad, motor, satır tahmini, veri/dizin boyutu KB, free_kb = OPTIMIZE ile geri kazanılabilecek boşluk). db: boş/main ana veritabanı, ya da ek veritabanının adı. Salt okunur.",
		obj(map[string]any{"site_id": intg, "db": str}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/db/tables?db=%s", id, url.QueryEscape(strArg(a, "db"))), nil)
		}},
	{"maintain_db_tables", "Veritabanı tablo bakımı. action: check (denetle, salt okunur) | analyze (istatistik) | optimize (sıkıştır, alan geri kazan) | repair (onar). tables: boşsa tüm tablolar, değilse yalnızca bu adlar (en çok 200; adlar canlı listeye karşı doğrulanır). repair tablo dosyalarını yeniden yazar ve okunamayan satırları silebilir: önce otomatik yedek alınır; confirm_domain (sitenin alan adı) ister, kullanıcıdan açık onay almadan vermeyin. Keyfi SQL çalıştırılamaz. Döküm indirme/yükleme MCP'de yoktur (tarayıcı oturumu gerekir).",
		obj(map[string]any{"site_id": intg, "db": str, "action": map[string]any{"type": "string", "enum": []string{"check", "analyze", "optimize", "repair"}},
			"tables": map[string]any{"type": "array", "items": str}, "confirm_domain": str}, "site_id", "action"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			act := strArg(a, "action")
			if act == "repair" && strArg(a, "confirm_domain") == "" {
				return "", fmt.Errorf("confirm_domain gerekli: onarım için sitenin alan adını aynen yazın")
			}
			body := map[string]any{"db": strArg(a, "db"), "action": act}
			if v, ok := a["tables"]; ok {
				body["tables"] = v
			}
			if v := strArg(a, "confirm_domain"); v != "" {
				body["confirm_domain"] = v
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/db/maintain", id), body)
		}},
	{"get_db_privileges", "Sitenin MariaDB kullanıcı-yetki matrisi: her kullanıcı/adres için her veritabanında yetki (all | custom | yok), kullanıcının tam yetki listesi ve uyarılar (başka veritabanına yetki, sunucu geneli yetki, GRANT OPTION, uzak adres). Yalnızca bu sitenin kullanıcıları görünür. Salt okunur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/db/privileges", id), nil)
		}},
	{"get_db_remote_access", "Sitenin veritabanı uzaktan erişim izin listesi: hangi adreslerden bağlanılabileceği (entries), MariaDB'nin ağdan dinleyip dinlemediği (listening; varsayılan kapalı) ve güvenlik duvarı uyarısı. Salt okunur. Uzak hesap açma/silme ve sunucu anahtarı MCP'de yoktur: parola içerir, insanın tarayıcı oturumuyla yapılır; kullanıcıya hangi adımı atacağını söyleyin.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/db/remote", id), nil)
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
	{"list_files", "Sitenin klasörünü listeler (path: site kökünden yol, ör. / veya /wp-content/themes; WordPress ve statik sitelerde web kökü, Node/Next sitelerinde yayındaki güncel sürüm). wp-config.php görünmez. Her girişte izin (mode) görünür.",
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
	{"delete_file", "Sitedeki dosya veya klasörü (içindekilerle) ÇÖP KUTUSUNA taşır; 30 gün içinde restore_trash_item ile geri alınabilir, sonra kendiliğinden silinir. confirm_path alanına yolu aynen yazın; kullanıcıdan onay almadan çağırmayın.",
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
	{"chmod_file", "Dosya ya da klasörün iznini (chmod) değiştirir. mode: üç haneli sekizlik (644, 755…). Kurallar: sahip dosyada en az 6, klasörde 7 olmalı; herkese yazma izni (…2/…3/…6/…7) ve setuid/setgid/sticky verilemez. recursive=true klasörün altındaki her şeye uygular: mode dosyalara, dir_mode (zorunlu) klasörlere. Kullanıcı istemeden izin değiştirmeyin.",
		obj(map[string]any{"site_id": intg, "path": str, "mode": str, "recursive": bol, "dir_mode": str}, "site_id", "path", "mode"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			rec, _ := a["recursive"].(bool)
			return s.api("POST", fmt.Sprintf("/sites/%d/files/chmod", id), map[string]any{"path": strArg(a, "path"), "mode": strArg(a, "mode"), "recursive": rec, "dir_mode": strArg(a, "dir_mode")})
		}},
	{"zip_files", "Sitedeki dosya ve klasörleri yeni bir .zip arşivine sıkıştırır (paths: yollar, to: arşivin yolu, .zip ile bitmeli; var olan dosyanın üzerine yazmaz). Bağlantılar izlenmez, wp-config.php eklenmez. En fazla 200 öğe, 1 GB.",
		obj(map[string]any{"site_id": intg, "paths": map[string]any{"type": "array", "items": str}, "to": str}, "site_id", "paths", "to"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/files/zip", id), map[string]any{"paths": a["paths"], "to": strArg(a, "to")})
		}},
	{"unzip_file", "Sitedeki bir .zip arşivini açar (to boşsa arşivin klasörüne). Var olan dosyaların üzerine YAZMAZ (atlanır; üzerine yazmak MCP'de yok). Sembolik bağlantı içeren, yol hilesi yapan ya da çok büyük (100.000 dosya / 2 GB) arşivler reddedilir.",
		obj(map[string]any{"site_id": intg, "path": str, "to": str}, "site_id", "path"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/files/unzip", id), map[string]any{"path": strArg(a, "path"), "to": strArg(a, "to")})
		}},
	{"list_trash", "Sitenin çöp kutusundaki öğeleri listeler (id, eski yol, tür, boyut, silinme zamanı; en yeni önce). 30 günden eskiler kendiliğinden silinir. Salt okunur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/files/trash", id), nil)
		}},
	{"restore_trash_item", "Çöp kutusundaki bir öğeyi geri getirir (id: list_trash'ten). to verilmezse eski yerine döner; orada aynı adlı bir öğe varsa ya da klasör yoksa hata verir, başka bir to yolu yazın. Kalıcı silme ve çöpü boşaltma MCP'de yoktur.",
		obj(map[string]any{"site_id": intg, "id": str, "to": str}, "site_id", "id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/files/trash/restore", id), map[string]any{"id": strArg(a, "id"), "to": strArg(a, "to")})
		}},
	{"list_sftp_accounts", "Sitenin ek SFTP hesaplarını listeler (ad, giriş adı, kilitli klasör, salt okunur mu, kota ve kullanım, parola/anahtar var mı, kota aşıldı mı) ve bağlantı portunu verir. Salt okunur: hesap açma, parola ve anahtar yönetimi yalnızca tarayıcı oturumuyla yapılır; ajan parola göremez.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/sftp/accounts", id), nil)
		}},
	{"list_backups", "Bir sitenin yedeklerini listeler (en yeni önce). Her yedekte kapsam (scope: all/files/db) görünür. Saklama sayısı site başınadır (varsayılan 7); zamanlaması olmayan siteler günde bir yedeklenir.",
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
	{"create_backup", "Sitenin yedeğini hemen alır (WordPress: dosyalar + veritabanı; Next.js/Node: kod, sürümler, .env). scope: all (varsayılan), files (yalnız dosyalar) veya db (yalnız veritabanı, yalnız WordPress). Mevcut siteyi değiştirmez.",
		obj(map[string]any{"site_id": intg, "scope": map[string]any{"type": "string", "enum": []string{"all", "files", "db"}}}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			body := map[string]any{}
			if v := strArg(a, "scope"); v != "" {
				body["scope"] = v
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/backups", id), body)
		}},
	{"get_backup_schedule", "Sitenin otomatik yedek zamanlamasını verir: açık mı, sıklık (hourly/daily/weekly), saat (UTC), kapsam, saklama sayısı, son çalışma sonucu ve sonraki çalışma. configured=false ise site genel günlük varsayılana tabidir.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/backups/schedule", id), nil)
		}},
	{"set_backup_schedule", "Sitenin otomatik yedek zamanlamasını ve saklama sayısını ayarlar. freq: hourly (every: 1,2,3,4,6,8,12 saatte bir; minute), daily (hour, minute) veya weekly (weekday 0=Pazar…6, hour, minute); zamanlar UTC. scope: all|files|db. keep: sunucuda saklanacak yedek sayısı (1-60). keep mevcut yedek sayısından küçükse eski yedekler bir sonraki yedekte SİLİNİR: önce kullanıcıdan onay alın, ardından confirm_prune=true verin.",
		obj(map[string]any{"site_id": intg, "enabled": bol, "freq": map[string]any{"type": "string", "enum": []string{"hourly", "daily", "weekly"}},
			"every": intg, "hour": map[string]any{"type": "integer", "minimum": 0, "maximum": 23}, "minute": map[string]any{"type": "integer", "minimum": 0, "maximum": 59},
			"weekday": map[string]any{"type": "integer", "minimum": 0, "maximum": 6}, "scope": map[string]any{"type": "string", "enum": []string{"all", "files", "db"}},
			"keep": map[string]any{"type": "integer", "minimum": 1, "maximum": 60}, "confirm_prune": bol}, "site_id", "enabled", "freq", "keep"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			body := map[string]any{}
			for _, k := range []string{"enabled", "freq", "every", "hour", "minute", "weekday", "scope", "keep", "confirm_prune"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/backups/schedule", id), body)
		}},
	{"list_backup_files", "Bir yedeğin içindeki dosya ve klasörleri listeler (bir düzey; yalnızca adlar). path boşsa web kökü, değilse bir klasör yolu. WordPress ve statik siteler için tekil geri yüklemeden önce kullanın.",
		obj(map[string]any{"site_id": intg, "name": str, "path": str}, "site_id", "name"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/backups/%s/files?path=%s", id, url.PathEscape(strArg(a, "name")), url.QueryEscape(strArg(a, "path"))), nil)
		}},
	{"restore_backup_path", "Bir yedekten TEK dosya veya klasörü geri yükler (WordPress ve statik siteler; canlı dosyanın üzerine yazar, klasörler birleştirilir, öncesinde dosyaların güvenlik yedeği alınır). wp-config.php tek başına geri yüklenmez. confirm_domain alanına sitenin alan adını aynen yazmalısınız; kullanıcıdan açık onay almadan çağırmayın.",
		obj(map[string]any{"site_id": intg, "name": str, "path": str, "confirm_domain": str}, "site_id", "name", "path", "confirm_domain"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			if strArg(a, "confirm_domain") == "" {
				return "", fmt.Errorf("confirm_domain gerekli: geri yüklenecek sitenin alan adını aynen yazın")
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/backups/%s/restore-path", id, url.PathEscape(strArg(a, "name"))),
				map[string]any{"path": strArg(a, "path"), "confirm_domain": strArg(a, "confirm_domain")})
		}},
	{"get_redirects", "Sitenin yönlendirme kurallarını (yola dayalı 301/302), özel hata sayfalarını (403/404/500/502/503) ve bakım modu ayarlarını verir; defaults her durum kodu için başlangıç HTML'ini, limits sınırları içerir. Salt okunur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/redirects", id), nil)
		}},
	{"set_redirect", "Sitede bir yola dayalı yönlendirme kuralı ekler ya da (aynı from varsa) değiştirir. from: sitenin yolu (/eski-sayfa; joker, .. ve sorgu yok). to: / ile başlayan yol ya da http(s):// tam adres. code: 301 (kalıcı, varsayılan) | 302 (geçici). prefix=true ise from ve altındaki her yol eşleşir; keep_rest=true ile alttaki kısım hedefe eklenir (yalnız prefix). Caddy yapılandırması doğrulanır, geçersizse otomatik geri alınır. from=\"/\" + prefix tüm siteyi yönlendirir: bunun için confirm_domain (sitenin alan adı) gerekir; kullanıcıdan açık onay almadan vermeyin.",
		obj(map[string]any{"site_id": intg, "from": str, "to": str, "code": map[string]any{"type": "integer", "enum": []int{301, 302}}, "prefix": bol, "keep_rest": bol, "confirm_domain": str}, "site_id", "from", "to"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			body := map[string]any{"from": strArg(a, "from"), "to": strArg(a, "to")}
			for _, k := range []string{"code", "prefix", "keep_rest", "confirm_domain"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/redirects/rules", id), body)
		}},
	{"delete_redirect", "Sitenin bir yönlendirme kuralını (from yoluna göre) siler; ziyaretçiler o yolda yeniden sitenin kendi içeriğini görür.",
		obj(map[string]any{"site_id": intg, "from": str}, "site_id", "from"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/redirects/rules?from=%s", id, url.QueryEscape(strArg(a, "from"))), nil)
		}},
	{"set_error_page", "Sitenin 403/404/500/502/503 durum kodu için özel HTML sayfasını ayarlar (en fazla 64 KB, UTF-8; durum kodu korunur). Web sunucusunun ürettiği hatalar içindir (dosya yok, uygulama/PHP kapalı); WordPress ve uygulamaların kendi ürettiği 404 sayfaları değişmez. Başlangıç şablonları get_redirects çıktısındaki defaults alanındadır.",
		obj(map[string]any{"site_id": intg, "code": map[string]any{"type": "integer", "enum": []int{403, 404, 500, 502, 503}}, "html": str}, "site_id", "code", "html"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			code, err := intArg(a, "code")
			if err != nil {
				return "", err
			}
			html, _ := a["html"].(string)
			return s.api("PUT", fmt.Sprintf("/sites/%d/redirects/pages/%d", id, code), map[string]any{"html": html})
		}},
	{"delete_error_page", "Sitenin bir durum kodu için özel hata sayfasını siler (Caddy'nin varsayılan boş yanıtına döner).",
		obj(map[string]any{"site_id": intg, "code": map[string]any{"type": "integer", "enum": []int{403, 404, 500, 502, 503}}}, "site_id", "code"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			code, err := intArg(a, "code")
			if err != nil {
				return "", err
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/redirects/pages/%d", id, code), nil)
		}},
	{"set_maintenance", "Bakım modunu açar ya da kapatır ve bakım sayfasını ayarlar. enabled=true: ziyaretçiler (allow listesindeki IP'ler hariç) bakım sayfasını 503 + Retry-After ile görür, site AÇILMAZ; confirm_domain alanına sitenin alan adını aynen yazmalısınız ve kullanıcıdan açık onay almadan açmayın. title (en fazla 100), message (en fazla 500; { } ve ` içeremez), style: light|dark, retry_after: 60-86400 sn, allow: en fazla 10 IP/CIDR (kendi IP'nizi eklemeyi unutmayın). Verilmeyen alanlar kayıtlı değerini korur (allow=[] listeyi temizler); kapatınca ayarlar saklanır.",
		obj(map[string]any{"site_id": intg, "enabled": bol, "title": str, "message": str, "style": map[string]any{"type": "string", "enum": []string{"light", "dark"}},
			"retry_after": intg, "allow": map[string]any{"type": "array", "items": str}, "confirm_domain": str}, "site_id", "enabled"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			on, ok := a["enabled"].(bool)
			if !ok {
				return "", fmt.Errorf("enabled true ya da false olmalı")
			}
			if on && strArg(a, "confirm_domain") == "" {
				return "", fmt.Errorf("confirm_domain gerekli: bakıma alınacak sitenin alan adını aynen yazın")
			}
			body := map[string]any{"enabled": on}
			for _, k := range []string{"title", "message", "style", "retry_after", "allow", "confirm_domain"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/redirects/maintenance", id), body)
		}},
	{"get_ipblock", "Sitenin IP engelini (deny: engelli IP/CIDR listesi), izin listesini (allow: engelden muaf; allow_only açıkken tek geçebilenler), allow_only/only_paths kipini ve hotlink korumasını verir. client_ip arayanın kendi adresi, your_status (allow|deny|closed|boş) bu adresin şu an nasıl işlem gördüğüdür; limits sınırları, default_extensions hotlink'in varsayılan dosya türlerini içerir. Salt okunur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/ipblock", id), nil)
		}},
	{"block_ip", "Sitenin web sunucusunda bir IP adresini ya da CIDR aralığını engeller (ziyaretçi 403 alır; panel ve diğer siteler etkilenmez). value: 203.0.113.9 ya da 203.0.113.0/24 ya da IPv6; note: en fazla 60 karakter. İzin listesindeki adresler engelden muaftır. Kendi IP'nizi ya da /8 (IPv6 /32) ve daha geniş bir aralığı engellemek için confirm_domain (sitenin alan adı) gerekir; kullanıcıdan açık onay almadan vermeyin. Tüm internet (/0) engellenemez. Caddy yapılandırması doğrulanır, geçersizse otomatik geri alınır.",
		obj(map[string]any{"site_id": intg, "value": str, "note": str, "confirm_domain": str}, "site_id", "value"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			body := map[string]any{"value": strArg(a, "value"), "note": strArg(a, "note")}
			if v := strArg(a, "confirm_domain"); v != "" {
				body["confirm_domain"] = v
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/ipblock/deny", id), body)
		}},
	{"unblock_ip", "Sitenin engel listesinden bir IP/CIDR girdisini kaldırır (value, listede göründüğü biçimde).",
		obj(map[string]any{"site_id": intg, "value": str}, "site_id", "value"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/ipblock/deny?value=%s", id, url.QueryEscape(strArg(a, "value"))), nil)
		}},
	{"allow_ip", "Sitenin izin listesine bir IP/CIDR ekler: bu adresler engel listesinden muaftır ve set_ip_allow_only açıkken sitenin tek geçebilenleridir (en fazla 50). note: en fazla 60 karakter.",
		obj(map[string]any{"site_id": intg, "value": str, "note": str}, "site_id", "value"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/ipblock/allow", id), map[string]any{"value": strArg(a, "value"), "note": strArg(a, "note")})
		}},
	{"remove_allowed_ip", "Sitenin izin listesinden bir IP/CIDR girdisini kaldırır. allow_only açıkken kendi IP'nizi kapsayan girdiyi kaldırmak için confirm_domain gerekir; açıkken son girdi kaldırılamaz.",
		obj(map[string]any{"site_id": intg, "value": str, "confirm_domain": str}, "site_id", "value"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			q := "value=" + url.QueryEscape(strArg(a, "value"))
			if v := strArg(a, "confirm_domain"); v != "" {
				q += "&confirm_domain=" + url.QueryEscape(v)
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/ipblock/allow?%s", id, q), nil)
		}},
	{"set_ip_allow_only", "\"Yalnız izinli IP'ler\" kipini açar ya da kapatır. allow_only=true: izin listesindeki adresler dışında herkes 403 alır; paths verilirse yalnız o yollar (örn. /wp-admin, /wp-login.php) kapanır, boşsa tüm site kapanır (WordPress'in /wp-admin/admin-ajax.php yolu her zaman açık kalır). Siteyi ziyaretçiye kapatır: izin listesinde en az bir IP olmalı, confirm_domain (alan adı) gerekir; kullanıcıdan açık onay almadan açmayın. Sunucunun kendi IP'si listede yoksa uptime izleme ve WordPress zamanlanmış görevleri tüm site kipinde 403 alabilir.",
		obj(map[string]any{"site_id": intg, "allow_only": bol, "paths": map[string]any{"type": "array", "items": str}, "confirm_domain": str}, "site_id", "allow_only"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			on, ok := a["allow_only"].(bool)
			if !ok {
				return "", fmt.Errorf("allow_only true ya da false olmalı")
			}
			if on && strArg(a, "confirm_domain") == "" {
				return "", fmt.Errorf("confirm_domain gerekli: kısıtlanacak sitenin alan adını aynen yazın")
			}
			body := map[string]any{"allow_only": on}
			for _, k := range []string{"paths", "confirm_domain"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/ipblock/mode", id), body)
		}},
	{"set_hotlink_protection", "Hotlink korumasını açar/kapatır: extensions türündeki dosyalar (varsayılan: resim, video, ses) için Referer'ı başka bir siteden gelen istekler 403 alır. Sitenin kendi alan adı ve alt alan adları her zaman izinlidir; allowed ek izinli alan adlarıdır (her biri alt alan adlarını da kapsar, en fazla 20). block_empty=true Referer'sız (doğrudan) istekleri de engeller. Verilmeyen alanlar kayıtlı değerini korur (extensions=[] varsayılan türler, allowed=[] listeyi temizler); kapatınca ayarlar saklanır. Yalnız sitenin ana adresini kapsar (park/ek alan adlarını değil).",
		obj(map[string]any{"site_id": intg, "enabled": bol, "extensions": map[string]any{"type": "array", "items": str}, "allowed": map[string]any{"type": "array", "items": str}, "block_empty": bol}, "site_id", "enabled"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			on, ok := a["enabled"].(bool)
			if !ok {
				return "", fmt.Errorf("enabled true ya da false olmalı")
			}
			body := map[string]any{"enabled": on}
			for _, k := range []string{"extensions", "allowed", "block_empty"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/ipblock/hotlink", id), body)
		}},
	{"list_hosts", "Sitenin ek adreslerini listeler: alt alan adları (subdomain), park alan adları (parked: ana sitenin aynı içeriğini sunar) ve ek alan adları (addon: kendi belge köküyle). Her adreste belge kökü, SSL sertifika durumu (cert) ve dns:true verilirse DNS durumu (bu sunucuyu gösteriyor mu) görünür. info.dirs belge kökü olarak kullanılabilecek mevcut klasörlerdir. Salt okunur.",
		obj(map[string]any{"site_id": intg, "dns": bol}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			q := ""
			if on, _ := a["dns"].(bool); on {
				q = "?dns=1"
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/hosts%s", id, q), nil)
		}},
	{"add_host", "Siteye bir ek adres ekler. kind: subdomain (ana alan adının altında, örn. blog.ornek.com; kendi belge kökü olur), parked (başka bir alan adı, ana sitenin AYNI içeriğini sunar; belge kökü yok) ya da addon (başka bir alan adı, kendi belge köküyle). root: belge kökü, sitenin public klasörü altında bir klasör (örn. blog ya da siteler/blog; boşsa adresin adıyla yeni klasör açılır; yalnızca subdomain ve addon; WordPress çekirdek klasörleri olamaz). Statik ve WordPress sitelerinde üç tür de, Node/Next.js uygulamalarında yalnızca parked çalışır. Caddy yapılandırması doğrulanır, geçersizse otomatik geri alınır; SSL otomatik alınır (alan adının A kaydı bu sunucuyu göstermeli). dns=true: Cloudflare bağlıysa A kayıtları (adres ve park/ek için www) otomatik eklenir; yönetici ya da dns:write izni gerekir; DNS hatası adresi geri almaz, yanıtta dns_error görünür. parked ve addon yalnızca yönetici oturumu ya da tam yetkili token ile eklenir.",
		obj(map[string]any{"site_id": intg, "kind": map[string]any{"type": "string", "enum": []string{"subdomain", "parked", "addon"}}, "host": str, "root": str, "dns": bol}, "site_id", "kind", "host"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			body := map[string]any{"kind": strArg(a, "kind"), "host": strArg(a, "host")}
			for _, k := range []string{"root", "dns"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("POST", fmt.Sprintf("/sites/%d/hosts", id), body)
		}},
	{"set_host_root", "Bir alt alan adının ya da ek alan adının belge kökünü değiştirir (sitenin public klasörü altında bir klasör; yoksa oluşturulur). Önceki klasördeki dosyalar SİLİNMEZ. Park alan adının belge kökü yoktur.",
		obj(map[string]any{"site_id": intg, "host": str, "root": str}, "site_id", "host", "root"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/hosts", id), map[string]any{"host": strArg(a, "host"), "root": strArg(a, "root")})
		}},
	{"delete_host", "Sitenin bir ek adresini (alt alan adı, park ya da ek alan adı) kaldırır: ziyaretçiler artık o adrese ulaşamaz; belge kökündeki dosyalar SİLİNMEZ. confirm_host alanına adresi aynen yazmalısınız; kullanıcıdan açık onay almadan çağırmayın. dns=true: Cloudflare'deki A/AAAA kayıtları (yalnızca bu sunucuyu gösterenler) da silinir; yönetici ya da dns:write izni gerekir.",
		obj(map[string]any{"site_id": intg, "host": str, "confirm_host": str, "dns": bol}, "site_id", "host", "confirm_host"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			if strArg(a, "confirm_host") == "" {
				return "", fmt.Errorf("confirm_host gerekli: kaldırılacak adresi aynen yazın")
			}
			q := fmt.Sprintf("?host=%s&confirm_host=%s", url.QueryEscape(strArg(a, "host")), url.QueryEscape(strArg(a, "confirm_host")))
			if on, _ := a["dns"].(bool); on {
				q += "&dns=1"
			}
			return s.api("DELETE", fmt.Sprintf("/sites/%d/hosts%s", id, q), nil)
		}},
	{"search_wp_extensions", "WordPress sitesi için wordpress.org'da eklenti ya da tema arar (type: plugin | theme; query: en az 2 karakter; page). Her sonuçta ad, sürüm, puan, kurulum sayısı ve sitede zaten kurulu olup olmadığı (installed, status) bulunur. Salt okunur; kurma MCP'de yoktur (yalnızca panel oturumu).",
		obj(map[string]any{"site_id": intg, "type": map[string]any{"type": "string", "enum": []string{"plugin", "theme"}}, "query": str, "page": intg}, "site_id", "type", "query"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			q := "type=" + url.QueryEscape(strArg(a, "type")) + "&q=" + url.QueryEscape(strArg(a, "query"))
			if p, err := intArg(a, "page"); err == nil && p > 1 {
				q += fmt.Sprintf("&page=%d", p)
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/wp/search?%s", id, q), nil)
		}},
	{"list_wp_users", "WordPress sitesinin kullanıcılarını (kimlik, kullanıcı adı, e-posta, roller) ve sitede tanımlı rolleri listeler. Parola hash'i okunmaz. Salt okunur; parola sıfırlama ve rol değiştirme MCP'de yoktur (yalnızca panel oturumu).",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/wp/users", id), nil)
		}},
	{"preview_wp_search_replace", "WordPress veritabanında arama-değiştirme ÖNİZLEMESİ: hiçbir şey değiştirmez, hangi tabloda/sütunda kaç yerde değişeceğini söyler (serialize veriler güvenle işlenir). search en az 4 karakter, düz metindir (regex yok); sitenin kendi alan adını başka adresle değiştirmek reddedilir. Uygulamak yalnızca panel oturumuyla yapılır (yedek alır, alan adı onayı ister). Tipik kullanım: klonlanmış/staging sitede eski canlı adresi yenisiyle değiştirmek.",
		obj(map[string]any{"site_id": intg, "search": str, "replace": str}, "site_id", "search", "replace"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			rep, _ := a["replace"].(string)
			return s.api("POST", fmt.Sprintf("/sites/%d/wp/searchreplace", id), map[string]any{"search": strArg(a, "search"), "replace": rep, "dry_run": true})
		}},
	{"get_uptime", "Erişilebilirlik geçmişi (salt okunur). site_id verilmezse tüm siteler: şu an açık mı, son 24 saat/7 gün/30 gün çalışma yüzdesi, ortalama yanıt süresi, kesinti sayısı. site_id verilirse o sitenin kesinti listesi, yanıt süresi (ort./p95) ve dilimli seri (days: 1, 7 ya da 30). Ölçüm bu sunucudan yapılır, dış ağdan değil.",
		obj(map[string]any{"site_id": intg, "days": intg}),
		func(s *Server, a map[string]any) (string, error) {
			if _, has := a["site_id"]; !has {
				return s.api("GET", "/uptime", nil)
			}
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			d, _ := a["days"].(float64)
			return s.api("GET", fmt.Sprintf("/sites/%d/uptime?days=%d", id, int(d)), nil)
		}},
	{"list_resellers", "Bayiler (salt okunur, yönetici yetkisi): her bayi için kullanıcı adı, kota (max_sites, max_clients, disk_mb, traffic_gb; 0 = sınırsız), panel adı/logo, müşteri ve site sayısı ve kullanım (usage: sites, clients, disk_mb, traffic_mb bu ay, full = dolan kotalar). Disk ve trafik kotası yalnızca yeni site açılışını engeller; var olan siteleri kesmez. Bayi hesabı açma/silme ve parola MCP'de yoktur: yalnızca insanın tarayıcı oturumuyla yapılır. Salt okunur (read), özel (custom) ve siteye kısıtlı token'lar bu uca erişemez; yalnız tam yetkili token.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/resellers", nil) }},
	{"get_reseller", "Tek bayinin ayrıntısı (salt okunur, yönetici yetkisi; yalnız tam yetkili token): kota, marka, kullanım, müşterileri (atanmış site kimlikleriyle) ve siteleri. reseller_id list_resellers'taki id'dir.", obj(map[string]any{"reseller_id": intg}, "reseller_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "reseller_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/resellers/%d", id), nil)
		}},
	{"set_reseller_limits", "Bayinin kotasını ve/veya beyaz etiketini değiştirir (yalnızca verilen alanlar): max_sites, max_clients, disk_mb, traffic_gb (0 = sınırsız), panel_name (en çok 40 karakter düz ad; boş = varsayılan), logo_url (https adresi; boş = logo yok). confirm=true verilmedikçe SADECE önizleme yapar. Kotayı mevcut kullanımın altına çekmek var olan siteleri/müşterileri silmez, yalnızca yeni açılışı engeller. Kullanıcıdan açık onay almadan çağırmayın.",
		obj(map[string]any{"reseller_id": intg, "max_sites": intg, "max_clients": intg, "disk_mb": intg, "traffic_gb": intg, "panel_name": str, "logo_url": str, "confirm": bol}, "reseller_id"),
		toolResellerLimits},
	{"get_php_versions", "Sunucudaki PHP sürümleri (salt okunur): izinli liste (8.2–8.5), her sürüm için kurulu mu, depoda var mı (available), kurulabilir mi (can_install), varsayılan mı, kaç PHP havuzu kullanıyor (pools: siteler, webmail, Adminer), kaldırılabilir mi (can_remove; değilse remove_block nedeni) ve güvenlik desteği bitiş tarihi (eol); ayrıca Ondřej Surý deposunun durumu (repo), boş disk (disk_free_mb) ve son/çalışan kurma-kaldırma işi (job: state running|done|failed, step, steps, error, output). Yönetici yetkisi gerekir. Depoyu etkinleştirmek MCP'de yoktur: üçüncü taraf bir güven kararıdır, yalnızca insanın tarayıcı oturumuyla yapılır; depo yoksa kullanıcıya PHP yöneticisi ekranını söyleyin.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/system/php", nil) }},
	{"get_php_install_status", "PHP kurma/kaldırma işinin durumu (salt okunur, hafif): job.state running | done | failed, job.step şu an ne yapıldığı, job.error ve kısaltılmış apt çıktısı. İlerleme yüzdesi yoktur; aşamalar vardır. İş bitene kadar birkaç saniye arayla sorulabilir.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/system/php/status", nil) }},
	{"install_php_version", "Sunucuya bir PHP sürümü kurar (php<sürüm>-fpm ve WordPress'in gerektirdiği eklentiler; apt). version yalnızca izinli listeden olabilir (get_php_versions: 8.2, 8.3, 8.4, 8.5 ve depoda varsa); serbest paket adı verilemez. confirm alanına php<sürüm> yazılmalıdır (ör. php8.4); kullanıcıdan açık onay almadan vermeyin. Kurulum önce boş diski denetler (yetersizse reddeder), arka planda dakikalar sürer: istek hemen döner, ilerlemeyi get_php_install_status ile izleyin. Varsayılan php komutu değişmez. Bu işlem site başına PHP sürümünü DEĞİŞTİRMEZ.",
		obj(map[string]any{"version": str, "confirm": str}, "version", "confirm"),
		func(s *Server, a map[string]any) (string, error) {
			return s.api("POST", "/system/php/install", map[string]any{"version": strArg(a, "version"), "confirm": strArg(a, "confirm")})
		}},
	{"remove_php_version", "Kurulu bir PHP sürümünü kaldırır. Hiçbir site, webmail ya da Adminer o sürümü kullanıyorsa, sürüm varsayılan php komutuysa veya sunucudaki tek sürümse REDDEDİLİR (get_php_versions: can_remove, remove_block). confirm alanına php<sürüm> yazılmalıdır (ör. php8.2); kullanıcıdan açık onay almadan vermeyin. Arka planda sürer: ilerlemeyi get_php_install_status ile izleyin. Ayar dosyaları /etc/php altında kalır.",
		obj(map[string]any{"version": str, "confirm": str}, "version", "confirm"),
		func(s *Server, a map[string]any) (string, error) {
			return s.api("POST", "/system/php/remove", map[string]any{"version": strArg(a, "version"), "confirm": strArg(a, "confirm")})
		}},
	{"get_mail", "E-posta durumu (salt okunur): kurulu mu, posta sunucusu adı, alan adları; her alan adında posta kutuları (kota MB, 0 = sınırsız; yönlendirme: hedefler ve kopya tutulup tutulmadığı; otomatik yanıt: konu, bitiş tarihi), takma adlar ve gereken DNS kayıtları. Parola ve parola özeti hiçbir zaman yoktur. Kutu, kota, yönlendirme, otomatik yanıt ve parola sıfırlama MCP'de yoktur: yalnızca insanın tarayıcı oturumuyla yapılır (yönlendirme gelen postayı dışarı taşıyabilir, sıfırlama parola üretir); kullanıcıya ne yapılacağını söyleyin.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/mail", nil) }},
	{"get_mail_usage", "Posta kutularının disk kullanımı (salt okunur): her kutu için used_bytes ve quota_mb (0 = sınırsız). Ölçüm dosya boyutlarından yapılır (yaklaşık); çok kutu varsa birkaç saniye sürebilir.", obj(map[string]any{}),
		func(s *Server, a map[string]any) (string, error) { return s.api("GET", "/mail/usage", nil) }},
	{"check_mail_auth", "Bir posta alan adının e-posta DNS durumunu denetler (salt okunur; DNS sorgusu): MX bu sunucuyu gösteriyor mu, posta sunucusu adının A kaydı, SPF (yetki ve kapanış kuralı), DKIM (DNS'teki anahtar sunucudakiyle aynı mı), DMARC politikası, ters DNS (PTR). Her satır status: ok | warn | fail | unknown, bulunan değerler ve açıklama taşır; en üstte tüm sonucun özeti. Eksik kayıtları yazmak MCP'de yoktur (kullanıcı E-posta sayfasından Cloudflare'e yazdırır ya da kayıtları kendi DNS'ine ekler). Alıcıların gerçek teslim sonucu (spam klasörü) ölçülmez.",
		obj(map[string]any{"domain": str}, "domain"),
		func(s *Server, a map[string]any) (string, error) {
			d := strings.ToLower(strings.TrimSpace(strArg(a, "domain")))
			if d == "" {
				return "", fmt.Errorf("domain gerekli")
			}
			return s.api("GET", "/mail/check/"+url.PathEscape(d), nil)
		}},
	{"get_site_traffic", "Site trafik istatistikleri (salt okunur): istek sayısı, durum kodu dağılımı (2xx/3xx/4xx/5xx/diğer), bant genişliği (yanıt gövdesi baytı), en çok istenen yollar ve günlük seri; days: 7, 30 ya da 90 (varsayılan 7), günler UTC. site_id verilmezse tüm siteler en çok istek alandan başlayarak özet olarak gelir; karşılaştırma tam günlerle yapılır (cmp_requests: bugün hariç son N tam gün, prev_requests: ondan önceki N tam gün) ve days=90 iken önceki dönem saklama süresinin (90 gün) dışında kaldığından ikisi de null olur. Kaynak Caddy erişim günlüğüdür ve yalnız Güvenlik duvarında \"WordPress giriş koruması\" açıkken tutulur: enabled=false ise veri toplanmıyor demektir. IP adresi, User-Agent ve sorgu dizgesi yoktur; bot/IP analizi için bu araç kullanılamaz.",
		obj(map[string]any{"site_id": intg, "days": intg}),
		func(s *Server, a map[string]any) (string, error) {
			d, _ := a["days"].(float64)
			if _, has := a["site_id"]; !has {
				return s.api("GET", fmt.Sprintf("/traffic/sites?days=%d", int(d)), nil)
			}
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/traffic?days=%d", id, int(d)), nil)
		}},
	{"get_wp_update_policy", "WordPress sitesinin otomatik güncelleme politikasını verir: açık mı, çekirdek (off | minor: yalnız küçük sürüm | all), eklentiler, temalar, sıklık/saat (UTC), sonraki çalışma, son sonuç. Salt okunur.",
		obj(map[string]any{"site_id": intg}, "site_id"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			return s.api("GET", fmt.Sprintf("/sites/%d/wp/update-policy", id), nil)
		}},
	{"set_wp_update_policy", "WordPress sitesinin otomatik güncelleme politikasını kaydeder. core: off | minor (yalnız küçük/güvenlik sürümleri, önerilen) | all (büyük sürüm dahil: alan adı onayı confirm_domain ister, kullanıcıdan açık onay almadan vermeyin); plugins/themes: bunları da güncelle; freq: daily | weekly (weekday 0=Pazar); hour 0-23 UTC. Her çalışma önce yedek alır, site bozulursa geri yükler; güncelleme yoksa hiçbir şey yapmaz. enabled=false politikayı kapatır.",
		obj(map[string]any{"site_id": intg, "enabled": bol, "core": map[string]any{"type": "string", "enum": []string{"off", "minor", "all"}}, "plugins": bol, "themes": bol,
			"freq": map[string]any{"type": "string", "enum": []string{"daily", "weekly"}}, "hour": intg, "weekday": intg, "confirm_domain": str}, "site_id", "enabled"),
		func(s *Server, a map[string]any) (string, error) {
			id, err := intArg(a, "site_id")
			if err != nil {
				return "", err
			}
			on, ok := a["enabled"].(bool)
			if !ok {
				return "", fmt.Errorf("enabled true ya da false olmalı")
			}
			body := map[string]any{"enabled": on}
			for _, k := range []string{"core", "plugins", "themes", "freq", "hour", "weekday", "confirm_domain"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return s.api("PUT", fmt.Sprintf("/sites/%d/wp/update-policy", id), body)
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

func toolInstallCatalogApp(s *Server, a map[string]any) (string, error) {
	id := strArg(a, "app")
	if id == "" || len(id) > 40 || strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return "", fmt.Errorf("app: katalogdaki kimlik gerekir (list_app_catalog)")
	}
	body := map[string]any{"domain": strArg(a, "domain")}
	for _, k := range []string{"php_version", "title", "admin_user"} {
		if v := strArg(a, k); v != "" {
			body[k] = v
		}
	}
	confirmed, _ := a["confirm"].(bool)
	body["dry_run"] = !confirmed
	out, err := s.api("POST", "/catalog/"+id+"/install", body)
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
	req, _ := http.NewRequestWithContext(s.ctx(), "GET", strings.TrimRight(s.BaseURL, "/")+fmt.Sprintf("/api/v1/sites/%d/files/content?path=%s", id, url.QueryEscape(strArg(a, "path"))), nil)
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
			return s.api("DELETE", fmt.Sprintf("/sites/%d?confirm_domain=%s", id, url.QueryEscape(st.Domain)), nil)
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
	req, err := http.NewRequestWithContext(s.ctx(), method, strings.TrimRight(s.BaseURL, "/")+"/api/v1"+path, rd)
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
			"serverInfo":   map[string]any{"name": "bektos", "version": "0.1.2"}})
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

func toolResellerLimits(s *Server, a map[string]any) (string, error) {
	id, err := intArg(a, "reseller_id")
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	for _, k := range []string{"max_sites", "max_clients", "disk_mb", "traffic_gb"} {
		if _, has := a[k]; has {
			f, ok := a[k].(float64)
			if !ok || f != float64(int64(f)) || f < 0 {
				return "", fmt.Errorf("%s sıfır ya da pozitif bir tam sayı olmalı", k)
			}
			body[k] = int64(f)
		}
	}
	for _, k := range []string{"panel_name", "logo_url"} {
		if v, has := a[k].(string); has {
			body[k] = strings.TrimSpace(v)
		}
	}
	if len(body) == 0 {
		return "", fmt.Errorf("değiştirilecek alan yok (max_sites, max_clients, disk_mb, traffic_gb, panel_name, logo_url)")
	}
	if confirmed, _ := a["confirm"].(bool); !confirmed {
		cur, err := s.api("GET", fmt.Sprintf("/resellers/%d", id), nil)
		if err != nil {
			return "", err
		}
		var d struct {
			Reseller struct {
				Username   string `json:"username"`
				MaxSites   int64  `json:"max_sites"`
				MaxClients int64  `json:"max_clients"`
				DiskMB     int64  `json:"disk_mb"`
				TrafficGB  int64  `json:"traffic_gb"`
				PanelName  string `json:"panel_name"`
				LogoURL    string `json:"logo_url"`
			} `json:"reseller"`
		}
		if err := json.Unmarshal([]byte(cur), &d); err != nil {
			return "", err
		}
		nb, _ := json.Marshal(body)
		return fmt.Sprintf("ÖNİZLEME: bayi %s (#%d) şu an: site %d, müşteri %d, disk %d MB, trafik %d GB, panel adı %q, logo %q (0 = sınırsız). Uygulanacak değişiklik: %s. Hiçbir şey değiştirilmedi; uygulamak için confirm=true verin.",
			d.Reseller.Username, id, d.Reseller.MaxSites, d.Reseller.MaxClients, d.Reseller.DiskMB, d.Reseller.TrafficGB, d.Reseller.PanelName, d.Reseller.LogoURL, nb), nil
	}
	return s.api("PATCH", fmt.Sprintf("/resellers/%d", id), body)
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
