package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Uygulama kataloğu (bkz. docs/uygulama-katalogu.md). Katalog panelin kodunda sabittir; bu uçlar yalnızca bir
// girişi seçer. İstemci adres, özet, paket adı ya da komut veremez; gövdede bilinmeyen alanlar da kabul edilmez.

// catalogHost sunucunun kurulabilirlik bilgisini ajandan okur. known=false: ajan yok (dry-run) ya da cevap vermedi;
// bu durumda ön denetim yapılmaz, kesin denetimi ajan kurulum başında yapar.
func (s *Server) catalogHost() (sites.CatalogEnv, bool) {
	res, err := s.prov.Ext(sites.ExtOp{Op: "catalog.env"})
	if err != nil || len(res.Data) == 0 || string(res.Data) == "null" {
		return sites.CatalogEnv{}, false
	}
	var env sites.CatalogEnv
	if json.Unmarshal(res.Data, &env) != nil {
		return sites.CatalogEnv{}, false
	}
	return env, true
}

type catalogInstalled struct {
	SiteID  int64  `json:"site_id"`
	Domain  string `json:"domain"`
	Status  string `json:"status"`
	Version string `json:"version"`
	At      int64  `json:"at"`
}

type catalogItem struct {
	sites.CatalogEntry
	Fit       sites.CatalogFit   `json:"fit"`
	Plan      []string           `json:"plan"`
	Installed []catalogInstalled `json:"installed"`
}

// catalogList: GET /catalog
func (s *Server) catalogList(w http.ResponseWriter, r *http.Request) {
	env, known := s.catalogHost()
	installs, _ := s.st.CatalogInstalls()
	list, _ := s.st.ListSites()
	byDomain := map[string]store.Site{}
	for _, x := range list {
		byDomain[x.Domain] = x
	}
	items := []catalogItem{}
	for _, e := range sites.Catalog() {
		it := catalogItem{CatalogEntry: e, Fit: e.Fit(env, known), Plan: sites.CatalogPlan(e), Installed: []catalogInstalled{}}
		for dom, rec := range installs {
			if site, ok := byDomain[dom]; ok && rec.App == e.ID {
				it.Installed = append(it.Installed, catalogInstalled{SiteID: site.ID, Domain: dom, Status: site.Status, Version: rec.Version, At: rec.At})
			}
		}
		items = append(items, it)
	}
	host := map[string]any{"known": known}
	if known {
		host["php_versions"] = env.PHPVersions()
		host["php_default"] = env.PHPDefault
		host["composer"] = env.Composer
		host["unzip"] = env.Unzip
		host["disk_free_mb"] = env.DiskFreeMB
	}
	writeJSON(w, 200, map[string]any{"apps": items, "host": host,
		"note": "Yalnızca katalogdaki uygulamalar kurulur; serbest adresten indirme yoktur."})
}

type catalogInstallReq struct {
	Domain     string `json:"domain"`
	PHPVersion string `json:"php_version"`
	Title      string `json:"title"`
	AdminUser  string `json:"admin_user"`
	DryRun     bool   `json:"dry_run"`
}

// catalogInstall: POST /catalog/{id}/install  {domain, php_version?, title?, admin_user?, dry_run?}
func (s *Server) catalogInstall(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	e, ok := sites.CatalogByID(id)
	if !sites.ValidCatalogID(id) || !ok {
		writeErr(w, 404, "katalogda böyle bir uygulama yok")
		return
	}
	var b catalogInstallReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	in, err := sites.ValidateCatalogInput(e, sites.CatalogInput{Domain: b.Domain, PHPVersion: strings.TrimSpace(b.PHPVersion), Title: b.Title, AdminUser: strings.TrimSpace(b.AdminUser)})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// yinelenen alan adı önizlemede de bildirilir: önizleme "kurulabilir" deyip gerçek kurulum 409 ile düşmesin
	if existing, _ := s.st.ListSites(); existing != nil {
		for _, x := range existing {
			if x.Domain == in.Domain {
				writeErr(w, 409, "bu alan adı zaten ekli")
				return
			}
		}
	}
	env, known := s.catalogHost()
	fit := e.Fit(env, known)
	if b.DryRun {
		writeJSON(w, 200, map[string]any{"dry_run": true, "app": e.ID, "version": e.Version, "domain": in.Domain, "plan": sites.CatalogPlan(e), "fit": fit, "notes": e.Notes, "limits": e.Limits})
		return
	}
	if len(fit.Blockers) > 0 {
		writeJSON(w, 400, map[string]any{"error": e.Name + " bu sunucuya kurulamaz: " + strings.Join(fit.Blockers, "; "), "blockers": fit.Blockers})
		return
	}
	if known && in.PHPVersion != "" && !hasString(fit.PHP, in.PHPVersion) {
		writeErr(w, 400, "PHP "+in.PHPVersion+" bu uygulama için uygun değil (uygun sürümler: "+strings.Join(fit.PHP, ", ")+")")
		return
	}
	// indirme + açma + composer dakikalar sürebilir: sunucunun küçük yanıtlar için koyduğu yazma süresi uzatılır
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(catalogHTTPLimit))
	s.createMu.Lock() // site oluşturmayla aynı kilit: aynı anda iki kurulum olmaz
	defer s.createMu.Unlock()
	if existing, _ := s.st.ListSites(); existing != nil { // kilit beklerken aynı alan adı eklenmiş olabilir
		for _, x := range existing {
			if x.Domain == in.Domain {
				writeErr(w, 409, "bu alan adı zaten ekli")
				return
			}
		}
	}
	str := map[string]string{"app": e.ID}
	for k, v := range map[string]string{"php_version": in.PHPVersion, "title": in.Title, "admin_user": in.AdminUser} {
		if v != "" {
			str[k] = v
		}
	}
	res, err := s.prov.Ext(sites.ExtOp{Op: "catalog.install", Domain: in.Domain, Str: str})
	if err != nil {
		s.audit(r, "catalog.install.failed", e.ID+" "+in.Domain)
		// ajanın kurulumdan önceki reddi (alan adı alt alan adı/park olarak kullanılıyor: 409, sunucu uygun değil: 400)
		// sözleşmedeki kodla döner; diğer hatalar 500
		code, msg := sites.CatalogErrStatus(err)
		if code == 500 {
			msg = "kurulum başarısız: " + msg
		}
		writeErr(w, code, msg)
		return
	}
	var out sites.CatalogInstall
	if json.Unmarshal(res.Data, &out) != nil || out.App != e.ID {
		_ = s.prov.Deprovision(in.Domain)
		writeErr(w, 500, "kurulum sonucu okunamadı; site geri alındı")
		return
	}
	site, err := s.st.CreateSite(in.Domain, out.SiteKind, "active", 0, "", "")
	if err != nil {
		_ = s.prov.Deprovision(in.Domain) // panel kaydı yoksa sunucuda sahipsiz site kalmasın
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, 409, "bu alan adı zaten ekli")
			return
		}
		writeErr(w, 500, "site kaydedilemedi; kurulum geri alındı")
		return
	}
	_ = s.st.SetCatalogInstall(in.Domain, e.ID, e.Version)
	s.audit(r, "catalog.install", e.ID+" "+e.Version+" "+in.Domain)
	writeJSON(w, 201, map[string]any{"site": site, "app": e.ID, "name": e.Name, "version": e.Version, "url": out.URL, "php_version": out.PHPVersion,
		"steps": res.Steps, "credentials": out.Credentials, "notes": e.Notes, "limits": e.Limits})
}

// catalogHTTPLimit: ajanın kurulum süresiyle (45 dk) uyumlu yazma süresi.
const catalogHTTPLimit = 50 * time.Minute

func hasString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
