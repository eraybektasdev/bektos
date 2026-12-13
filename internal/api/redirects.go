package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Site yönlendirmeleri (yola dayalı 301/302), özel hata sayfaları (403/404/500/502/503) ve bakım modu.
// Doğrulama burada ve ajanda ayrı ayrı yapılır; ajan Caddy'yi doğrulayıp başarısızsa değişikliği geri alır.

// redirView is the answer of GET: the stored configuration plus what the screen needs to help the user.
type redirView struct {
	sites.RedirectConfig
	Defaults  map[string]string `json:"defaults"`  // starting HTML per status code
	ClientIP  string            `json:"client_ip"` // the caller's own address (to add it to the maintenance allow-list)
	Suspended bool              `json:"suspended"`
	Limits    map[string]int    `json:"limits"`
	Codes     []int             `json:"codes"`
	// MaintPreview is the maintenance page as the saved settings render it (shown in a sandboxed frame).
	MaintPreview string `json:"maintenance_preview"`
}

func (s *Server) redirView(r *http.Request, site *store.Site, c sites.RedirectConfig) redirView {
	d := map[string]string{}
	for _, code := range sites.ErrorPageCodes {
		d[strconv.Itoa(code)] = sites.DefaultErrorPage(code)
	}
	prev := ""
	if m, err := sites.NormMaintenance(c.Maintenance); err == nil {
		prev = sites.RenderMaintenancePage(m)
	}
	return redirView{RedirectConfig: c, MaintPreview: prev, Defaults: d, ClientIP: s.clientIP(r), Suspended: site.Status == "suspended", Codes: sites.ErrorPageCodes,
		Limits: map[string]int{"rules": sites.MaxRedirectRules, "page_kb": sites.MaxErrorPageBytes / 1024, "title": sites.MaxMaintTitle, "message": sites.MaxMaintMessage,
			"allow": sites.MaxMaintAllow, "retry_min": sites.MinRetryAfter, "retry_max": sites.MaxRetryAfter, "retry_default": sites.DefaultRetryAfter}}
}

func (s *Server) redirectsGet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Redirects(site.Domain, sites.RedirectOp{Op: "get"})
	if err != nil {
		writeErr(w, 500, "yönlendirmeler okunamadı: "+err.Error())
		return
	}
	writeJSON(w, 200, s.redirView(r, site, res.Config))
}

// redirectsDo runs one write operation and audits it (never the page HTML, only what changed).
func (s *Server) redirectsDo(w http.ResponseWriter, r *http.Request, site *store.Site, op sites.RedirectOp, audit, detail string) {
	res, err := s.prov.Redirects(site.Domain, op)
	if err != nil {
		s.audit(r, audit+".failed", site.Domain+" "+detail)
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, audit, site.Domain+" "+detail)
	writeJSON(w, 200, map[string]any{"steps": res.Steps, "config": s.redirView(r, site, res.Config)})
}

func needConfirm(w http.ResponseWriter, site *store.Site, got, what string) bool {
	if strings.TrimSpace(got) != site.Domain {
		writeErr(w, 400, what+": confirm_domain alanına alan adını ("+site.Domain+") yazın")
		return false
	}
	return true
}

func (s *Server) redirectRuleSet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		sites.RedirectRule
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	rule, err := sites.NormRedirectRule(b.RedirectRule)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if rule.Prefix && rule.From == "/" && !needConfirm(w, site, b.ConfirmDomain, "tüm siteyi yönlendiren kural sitenin kendisini erişilemez yapar") {
		return
	}
	s.redirectsDo(w, r, site, sites.RedirectOp{Op: "rule_set", Rule: &rule}, "redirect.set", rule.From+" "+strconv.Itoa(rule.Code)+" "+rule.To)
}

func (s *Server) redirectRuleDel(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	from := r.URL.Query().Get("from")
	if !sites.ValidRedirectFrom(from) {
		writeErr(w, 400, "geçersiz kaynak yol")
		return
	}
	s.redirectsDo(w, r, site, sites.RedirectOp{Op: "rule_del", From: from}, "redirect.delete", from)
}

func pageCode(w http.ResponseWriter, r *http.Request) (int, bool) {
	c, err := strconv.Atoi(r.PathValue("code"))
	if err != nil || !sites.ValidErrorCode(c) {
		writeErr(w, 400, "özel sayfa yalnızca 403, 404, 500, 502 ve 503 için olabilir")
		return 0, false
	}
	return c, true
}

func (s *Server) errorPageSet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	code, ok := pageCode(w, r)
	if !ok {
		return
	}
	var b struct {
		HTML string `json:"html"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if err := sites.ValidateErrorPageHTML(b.HTML); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.redirectsDo(w, r, site, sites.RedirectOp{Op: "page_set", Code: code, HTML: b.HTML}, "errorpage.set", strconv.Itoa(code))
}

func (s *Server) errorPageDel(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	code, ok := pageCode(w, r)
	if !ok {
		return
	}
	s.redirectsDo(w, r, site, sites.RedirectOp{Op: "page_del", Code: code}, "errorpage.delete", strconv.Itoa(code))
}

// maintenancePut saves the settings and switches maintenance on or off. Turning it on takes the whole site offline for
// visitors (503), so it needs the domain typed back (confirm_domain), like a restore does.
func (s *Server) maintenancePut(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		sites.Maintenance
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, err := sites.NormMaintenance(b.Maintenance); err != nil { // invalid input never reaches the agent
		writeErr(w, 400, err.Error())
		return
	}
	if b.Enabled && !needConfirm(w, site, b.ConfirmDomain, "bakım modu ziyaretçilere 503 sayfası gösterir, site açılmaz") {
		return
	}
	// Fields left out keep their saved value (a request that only changes the IP list must not reset the title);
	// an empty "allow" list clears it. Nothing given at all means "use the saved page as it is".
	cur, err := s.prov.Redirects(site.Domain, sites.RedirectOp{Op: "get"})
	if err != nil {
		writeErr(w, 500, "bakım ayarları okunamadı: "+err.Error())
		return
	}
	m := b.Maintenance
	c := cur.Config.Maintenance
	if m.Title == "" {
		m.Title = c.Title
	}
	if m.Message == "" {
		m.Message = c.Message
	}
	if m.Style == "" {
		m.Style = c.Style
	}
	if m.RetryAfter == 0 {
		m.RetryAfter = c.RetryAfter
	}
	if m.Allow == nil {
		m.Allow = c.Allow
	}
	n, err := sites.NormMaintenance(m)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	mp := &n
	if b.Enabled {
		s.redirectsDo(w, r, site, sites.RedirectOp{Op: "maint_on", Maint: mp}, "maintenance.on", "")
		return
	}
	s.redirectsDo(w, r, site, sites.RedirectOp{Op: "maint_off", Maint: mp}, "maintenance.off", "")
}
