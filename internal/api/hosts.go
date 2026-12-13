package api

import (
	"net/http"
	"strings"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Alt alan adları, park alan adları ve ek alan adları (bir sitenin ek adresleri). Doğrulama burada ve ajanda ayrı
// ayrı yapılır; ajan Caddy'yi doğrulayıp başarısızsa değişikliği geri alır. Kimlerin ne yapabildiği:
//
//	alt alan adı (ana alan adının altında): siteye erişimi olan herkes (müşteri dahil); izleyici yalnızca okur
//	park ve ek alan adı (başka alan adı):   yönetici oturumu ya da token (başkasının alan adını sahiplenmek ev sahibi kararıdır)
//	DNS otomasyonu (Cloudflare):            yönetici oturumu, tam yetkili ya da dns:write izinli token
//
// Kaldırma, adresi yazarak onaylanır (confirm_host) ve dosyaları SİLMEZ.

type hostRow struct {
	sites.HostEntry
	Docroot string          `json:"docroot,omitempty"` // tam yol (gösterim için)
	Cert    *sites.CertInfo `json:"cert,omitempty"`
	DNS     *dnsRow         `json:"dns,omitempty"` // yalnızca ?dns=1 ile
}

func (s *Server) siteHostList(domain string) ([]sites.HostEntry, error) {
	res, err := s.prov.Hosts(domain, sites.HostOp{Op: "list"})
	return res.Hosts, err
}

// siteHasHost: ad sitenin alt alan adı / park / ek alan adlarından biri mi (www karşılıkları dahil).
func (s *Server) siteHasHost(siteDomain, name string) bool {
	hl, err := s.siteHostList(siteDomain)
	if err != nil {
		return false
	}
	for _, h := range hl {
		if h.Host == name || (h.WWW && "www."+h.Host == name) {
			return true
		}
	}
	return false
}

// callerIsAdminOrToken: yönetici oturumu ya da (kapsamı zaten auth'ta sınırlanmış) bir token.
func callerIsAdminOrToken(r *http.Request) bool {
	return r.Context().Value(scopeKey{}) != nil || userOf(r).Role == "admin"
}

// mayAutomateDNS: Cloudflare kayıtlarını bu istek adına değiştirebilir mi.
func (s *Server) mayAutomateDNS(r *http.Request) bool {
	if r.Context().Value(scopeKey{}) == nil {
		return userOf(r).Role == "admin"
	}
	t, _ := r.Context().Value(tokenKey{}).(*store.Token)
	if t == nil {
		return false
	}
	switch t.Scope {
	case "full":
		return true
	case "custom":
		return t.Perms["dns"] == "write"
	}
	return false
}

func hostNames(e sites.HostEntry) []string {
	if e.WWW {
		return []string{e.Host, "www." + e.Host}
	}
	return []string{e.Host}
}

func (s *Server) hostsView(r *http.Request, site *store.Site, res sites.HostResult, withDNS bool) map[string]any {
	certs := map[string]sites.CertInfo{}
	if all, err := s.prov.SSL(); err == nil {
		for _, c := range all {
			certs[c.Domain] = c
		}
	}
	rows := make([]hostRow, 0, len(res.Hosts))
	for _, h := range res.Hosts {
		row := hostRow{HostEntry: h}
		if h.Root != "" {
			row.Docroot = res.Info.Public + "/" + h.Root
		}
		if c, ok := certs[h.Host]; ok {
			row.Cert = &c
		}
		rows = append(rows, row)
	}
	configured, want := s.expectedIPs()
	if withDNS && len(rows) > 0 {
		drs := make([]dnsRow, len(rows))
		for i, row := range rows {
			drs[i] = dnsRow{Domain: row.Host, Role: row.Kind}
		}
		s.fillDNSRows(r.Context(), drs, want)
		_ = s.markProxied(r, drs)
		for i := range rows {
			if drs[i].Addrs == nil {
				drs[i].Addrs = []string{}
			}
			rows[i].DNS = &drs[i]
		}
	}
	ip, _ := s.st.GetSetting(dnsIPKey)
	auto := s.cf() != nil && ip != "" && s.mayAutomateDNS(r)
	return map[string]any{
		"hosts": rows, "info": res.Info, "suspended": res.Suspended || site.Status == "suspended",
		"server_ip": configured, "dns_automation": auto, "can_manage_domains": callerIsAdminOrToken(r),
		"limits": map[string]int{"hosts": sites.MaxHostsPerSite, "root": sites.MaxHostRoot},
	}
}

func (s *Server) hostsGet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Hosts(site.Domain, sites.HostOp{Op: "list"})
	if err != nil {
		writeErr(w, 500, "ek adresler okunamadı: "+err.Error())
		return
	}
	writeJSON(w, 200, s.hostsView(r, site, res, r.URL.Query().Get("dns") == "1"))
}

// hostsGuard: yazma işlemleri için ortak denetim; kişi bu adres türünü yönetebilir mi.
func hostsGuard(w http.ResponseWriter, r *http.Request, site *store.Site, kind string) bool {
	if kind != sites.HostSubdomain && !callerIsAdminOrToken(r) {
		writeErr(w, 403, "park ve ek alan adlarını yalnızca yönetici ekleyip kaldırabilir (alt alan adlarını siz yönetebilirsiniz)")
		return false
	}
	if site.Status == "suspended" {
		writeErr(w, 400, "site askıda; önce geri açın")
		return false
	}
	return true
}

// siteOwningHost: host, sitenin KENDİSİNDEN başka bir sitenin ana alan adının kendisi ya da altındaysa o sitenin alan
// adı. Müşteri kendi alan adının altında alt alan adı açarken başkasına verilmiş bir alt alan adının (blog.x.com
// başka sitedeyse a.blog.x.com) altına sunum yapamaz (AGEN-GUV-4). Yönetici bilerek yapabilir; yeni site açmak da
// aynı yetkidir.
func (s *Server) siteOwningHost(site *store.Site, host string) (string, bool) {
	all, err := s.st.ListSites()
	if err != nil {
		return "", false
	}
	for _, o := range all {
		if o.ID != site.ID && (host == o.Domain || strings.HasSuffix(host, "."+o.Domain)) {
			return o.Domain, true
		}
	}
	return "", false
}

func (s *Server) hostsAdd(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Kind string `json:"kind"`
		Host string `json:"host"`
		Root string `json:"root"`
		DNS  bool   `json:"dns"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	host, err := sites.NormHostName(site.Domain, b.Kind, b.Host)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	root := ""
	if sites.HostHasRoot(b.Kind) {
		if root, err = sites.NormHostRoot(b.Root, host); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	} else if strings.TrimSpace(b.Root) != "" {
		writeErr(w, 400, "park alan adının belge kökü seçilmez: ana sitenin içeriğini sunar")
		return
	}
	if !hostsGuard(w, r, site, b.Kind) {
		return
	}
	if !callerIsAdminOrToken(r) {
		if other, ok := s.siteOwningHost(site, host); ok {
			writeErr(w, 403, host+" başka bir sitenin ("+other+") alan adının altında; o sitenin ek adresi olarak ekleyin (yönetici dilerse başka siteye de ekleyebilir)")
			return
		}
	}
	if b.DNS && !s.mayAutomateDNS(r) {
		writeErr(w, 403, "DNS otomasyonu için yönetici oturumu ya da dns yazma izni gerekir")
		return
	}
	detail := site.Domain + " " + b.Kind + " " + host
	res, err := s.prov.Hosts(site.Domain, sites.HostOp{Op: "add", Kind: b.Kind, Host: host, Root: root})
	if err != nil {
		s.audit(r, "host.add.failed", detail)
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "host.add", detail+rootNote(root))
	out := s.hostsView(r, site, res, false)
	out["steps"] = res.Steps
	if b.DNS {
		e := sites.HostEntry{Host: host, Kind: b.Kind, WWW: sites.HostHasWWW(b.Kind)}
		ctx, cancel := dnsCtx(r)
		defer cancel()
		steps, derr := s.pointDNS(ctx, hostNames(e)...)
		out["dns_steps"] = steps
		if derr != nil {
			out["dns_error"] = derr.Error() // adres eklendi; yalnızca DNS yazılamadı
			s.audit(r, "dns.point.failed", host)
		} else {
			s.audit(r, "dns.point", host)
		}
	}
	writeJSON(w, 200, out)
}

func rootNote(root string) string {
	if root == "" {
		return ""
	}
	return " root=" + root
}

// hostEntry finds one extra address of the site (404 when it is not one).
func (s *Server) hostEntry(w http.ResponseWriter, site *store.Site, host string) (sites.HostEntry, bool) {
	hl, err := s.siteHostList(site.Domain)
	if err != nil {
		writeErr(w, 500, "ek adresler okunamadı: "+err.Error())
		return sites.HostEntry{}, false
	}
	for _, h := range hl {
		if h.Host == host {
			return h, true
		}
	}
	writeErr(w, 404, "bu adres sitenin ek adresleri arasında yok")
	return sites.HostEntry{}, false
}

func (s *Server) hostsSetRoot(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Host string `json:"host"`
		Root string `json:"root"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	host := strings.ToLower(strings.TrimSpace(b.Host))
	if _, err := sites.ValidateDomain(host); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	root, err := sites.NormHostRoot(b.Root, host)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	e, ok := s.hostEntry(w, site, host)
	if !ok {
		return
	}
	if !sites.HostHasRoot(e.Kind) {
		writeErr(w, 400, "park alan adının belge kökü yoktur: ana sitenin içeriğini sunar")
		return
	}
	if !hostsGuard(w, r, site, e.Kind) {
		return
	}
	detail := site.Domain + " " + host + " root=" + root
	res, err := s.prov.Hosts(site.Domain, sites.HostOp{Op: "set_root", Host: host, Root: root})
	if err != nil {
		s.audit(r, "host.root.failed", detail)
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "host.root", detail)
	out := s.hostsView(r, site, res, false)
	out["steps"] = res.Steps
	writeJSON(w, 200, out)
}

// hostsDel: DELETE /sites/{id}/hosts?host=...&confirm_host=...[&dns=1]. Adres siteden kalkar (ziyaretçiler artık bu
// adrese ulaşamaz); belge kökündeki dosyalar silinmez. dns=1: Cloudflare'deki A/AAAA kayıtları (yalnızca bu sunucuyu
// gösterenler) da silinir.
func (s *Server) hostsDel(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	q := r.URL.Query()
	host := strings.ToLower(strings.TrimSpace(q.Get("host")))
	if _, err := sites.ValidateDomain(host); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if strings.ToLower(strings.TrimSpace(q.Get("confirm_host"))) != host {
		writeErr(w, 400, "adres kaldırılınca ziyaretçiler ona ulaşamaz: confirm_host alanına adresi ("+host+") yazın")
		return
	}
	e, ok := s.hostEntry(w, site, host)
	if !ok {
		return
	}
	if !hostsGuard(w, r, site, e.Kind) {
		return
	}
	withDNS := q.Get("dns") == "1" || q.Get("dns") == "true"
	if withDNS && !s.mayAutomateDNS(r) {
		writeErr(w, 403, "DNS otomasyonu için yönetici oturumu ya da dns yazma izni gerekir")
		return
	}
	detail := site.Domain + " " + e.Kind + " " + host
	res, err := s.prov.Hosts(site.Domain, sites.HostOp{Op: "del", Host: host})
	if err != nil {
		s.audit(r, "host.delete.failed", detail)
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, "host.delete", detail)
	out := s.hostsView(r, site, res, false)
	out["steps"] = res.Steps
	if withDNS {
		ctx, cancel := dnsCtx(r)
		defer cancel()
		steps, derr := s.unpointDNS(ctx, hostNames(e)...)
		out["dns_steps"] = steps
		if derr != nil {
			out["dns_error"] = derr.Error()
			s.audit(r, "dns.unpoint.failed", host)
		} else {
			s.audit(r, "dns.unpoint", host)
		}
	}
	writeJSON(w, 200, out)
}
