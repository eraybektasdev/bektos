package api

import (
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/store"
)

// permInfo: izin matrisindeki bir kaynak (arayüz bu katalogdan çizilir; tek doğruluk kaynağı burasıdır).
type permInfo struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Paths string `json:"paths"` // kapsadığı API yolları (bilgi amaçlı)
}

// permCatalog: bir token'ın sınırlanabileceği kaynaklar. Burada olmayan her şey (kullanıcılar, token'lar, 2FA, parola,
// asistan ayarları) özel token'la hiçbir zaman erişilemez. Sıra arayüzdeki sıradır.
var permCatalog = []permInfo{
	{"sites", "Siteler (oluşturma, yayın, PHP, cron, önbellek…)", "/sites, /sites/{id}, deploy, logs, php, cron, cache, hook, protect, redirects (yönlendirme, hata sayfası, bakım modu), ipblock (IP engeli, izin listesi, hotlink), hosts (alt alan adı, park ve ek alan adı), update, clone, push, sftp, suspend/resume, /import, /catalog (uygulama kataloğu ve kurulumu)"},
	{"files", "Dosyalar", "/sites/{id}/files*"},
	{"database", "Veritabanı", "/sites/{id}/db* (tablo bakımı, yetki matrisi, uzak erişim listesi; döküm ve uzak hesap işlemleri yalnızca oturumla)"},
	{"backups", "Yedekler", "/sites/{id}/backups*, /remote*"},
	{"security", "Güvenlik taramaları", "/sites/{id}/scan, malware-scan, quarantine, /security*, /vuln*"},
	{"firewall", "Güvenlik duvarı", "/firewall*"},
	{"mail", "E-posta", "/mail*"},
	{"dns", "Alan adı / DNS", "/dns*"},
	{"apps", "Uygulamalar", "/apps*"},
	{"server", "Sunucu (izleme, güncellemeler, SSL, denetim kaydı)", "/system*, /updates*, /ssl, /audit, /notify*, /notifications*, /traffic*, /services, /uptime"},
}

// permResources: katalogdaki anahtarlar.
var permResources = func() []string {
	out := make([]string, len(permCatalog))
	for i, p := range permCatalog {
		out[i] = p.Key
	}
	return out
}()

// normalizePerms özel token izin matrisini doğrular: yalnızca bilinen kaynaklar, yalnızca none/read/write;
// "none" girdileri atılır (yokluk = yok). En az bir kaynakta okuma/yazma yoksa hata döner.
func normalizePerms(in map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range in {
		if !validResource(k) || !validPerm(v) {
			return nil, errors.New("geçersiz izin: " + clip(k, 40))
		}
		if v != "none" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil, errors.New("en az bir kaynak için izin verin")
	}
	return out, nil
}

func validPerm(v string) bool { return v == "none" || v == "read" || v == "write" }

func validResource(r string) bool {
	for _, x := range permResources {
		if x == r {
			return true
		}
	}
	return false
}

// resourceOf maps an API path to the resource it belongs to ("" = not available to custom tokens).
func resourceOf(path string) string {
	p := strings.Trim(strings.TrimPrefix(path, "/api/v1"), "/")
	seg := strings.Split(p, "/")
	switch seg[0] {
	case "me", "health", "openapi.json", "version":
		return "open"
	case "sites":
		if len(seg) >= 3 {
			switch seg[2] {
			case "files":
				return "files"
			case "db":
				return "database"
			case "backups":
				return "backups"
			case "ssl":
				return "server"
			case "scan", "malware-scan", "quarantine", "core-repair":
				return "security"
			}
		}
		return "sites"
	case "import", "catalog":
		return "sites" // katalogdan kurulum yeni site oluşturur
	case "remote":
		return "backups"
	case "security", "vuln":
		if p == "vuln/key" {
			return ""
		}
		return "security"
	case "firewall", "mail", "dns", "apps":
		return seg[0]
	case "system", "updates", "ssl", "audit", "notify", "notifications", "traffic", "services", "uptime":
		return "server"
	}
	return ""
}

// readish: reads, plus the scans that only look.
func readish(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/scan") || strings.HasSuffix(r.URL.Path, "/malware-scan"))
}

func permAllows(perms map[string]string, r *http.Request) bool {
	res := resourceOf(r.URL.Path)
	if res == "open" {
		return true
	}
	if res == "" {
		return false
	}
	switch perms[res] {
	case "write":
		return true
	case "read":
		return readish(r)
	}
	return false
}

// containsID: id listede mi (müşteri rolü ve site kısıtlı token ortak yardımcısı).
func containsID(l []int64, id int64) bool {
	for _, x := range l {
		if x == id {
			return true
		}
	}
	return false
}

// sitePathID /api/v1/sites/{id}[/...] yolundan site kimliğini çıkarır.
func sitePathID(p string) (int64, bool) {
	p = path.Clean(p)
	rest, ok := strings.CutPrefix(p, "/api/v1/sites/")
	if !ok {
		return 0, false
	}
	seg, _, _ := strings.Cut(rest, "/")
	id, err := strconv.ParseInt(seg, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// siteScopeAllows: siteye kısıtlı token için ek kontrol (permAllows ile VE'lenir). Varsayılan red:
// site yolu olmayan hiçbir uç açık değildir ("open" ve site listesi hariç).
// YENİ site taşıyan uç eklenirse bu fonksiyonu gözden geçirin.
func siteScopeAllows(sites []int64, r *http.Request) bool {
	if resourceOf(r.URL.Path) == "open" {
		return true
	}
	p := path.Clean(r.URL.Path)
	if p == "/api/v1/sites" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		return true // liste işleyicisi süzer
	}
	id, ok := sitePathID(p)
	if !ok {
		return false
	}
	if r.Method == http.MethodDelete && strings.Count(strings.TrimPrefix(p, "/api/v1/sites/"), "/") == 0 ||
		strings.HasSuffix(p, "/clone") || strings.HasSuffix(p, "/push") ||
		strings.HasSuffix(p, "/suspend") || strings.HasSuffix(p, "/resume") {
		return false // site oluşturma/silme/taşıma ana makinenin kararı
	}
	return containsID(sites, id)
}

// filterSites listeyi izinli id kümesine göre süzer.
func filterSites(l []store.Site, set map[int64]bool) []store.Site {
	kept := l[:0:0]
	for _, x := range l {
		if set[x.ID] {
			kept = append(kept, x)
		}
	}
	return kept
}
