package api

import (
	"net/http"
	"strings"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Site bazlı IP engeli, izin listesi ve hotlink koruması. Doğrulama burada ve ajanda ayrı ayrı yapılır; ajan
// Caddy'yi doğrulayıp başarısızsa değişikliği geri alır. Siteyi ziyaretçilere kapatabilen işlemler (kendi IP'nizi
// ya da çok geniş bir aralığı engellemek, "yalnız izinli IP'ler" kipini açmak) alan adının yazılmasını ister.

// ipView is the answer of GET: the stored configuration plus what the screen needs to help the user.
type ipView struct {
	sites.IPBlockConfig
	ClientIP    string         `json:"client_ip"`   // the caller's own address (to allow it, or to warn before blocking it)
	YourStatus  string         `json:"your_status"` // allow | deny | closed | "" for the caller's address (whole site)
	Suspended   bool           `json:"suspended"`
	Limits      map[string]int `json:"limits"`
	DefaultExts []string       `json:"default_extensions"`
}

func (s *Server) ipView(r *http.Request, site *store.Site, c sites.IPBlockConfig) ipView {
	ip := s.clientIP(r)
	return ipView{IPBlockConfig: c, ClientIP: ip, YourStatus: sites.IPBlockedBy(c, ip, "/"), Suspended: site.Status == "suspended", DefaultExts: sites.DefaultHotlinkExtensions,
		Limits: map[string]int{"deny": sites.MaxIPDeny, "allow": sites.MaxIPAllow, "note": sites.MaxIPNote, "paths": sites.MaxIPOnlyPaths, "extensions": sites.MaxHotExt, "referrers": sites.MaxHotAllowed}}
}

func (s *Server) ipBlockGet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.IPBlock(site.Domain, sites.IPBlockOp{Op: "get"})
	if err != nil {
		writeErr(w, 500, "IP engeli okunamadı: "+err.Error())
		return
	}
	writeJSON(w, 200, s.ipView(r, site, res.Config))
}

// ipBlockDo runs one write operation and audits it.
func (s *Server) ipBlockDo(w http.ResponseWriter, r *http.Request, site *store.Site, op sites.IPBlockOp, audit, detail string) {
	res, err := s.prov.IPBlock(site.Domain, op)
	if err != nil {
		s.audit(r, audit+".failed", site.Domain+" "+detail)
		writeErr(w, 400, err.Error())
		return
	}
	s.audit(r, audit, site.Domain+" "+detail)
	writeJSON(w, 200, map[string]any{"steps": res.Steps, "config": s.ipView(r, site, res.Config)})
}

func (s *Server) ipBlockDeny(w http.ResponseWriter, r *http.Request)  { s.ipBlockAdd(w, r, "deny") }
func (s *Server) ipBlockAllow(w http.ResponseWriter, r *http.Request) { s.ipBlockAdd(w, r, "allow") }

func (s *Server) ipBlockAdd(w http.ResponseWriter, r *http.Request, kind string) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Value         string `json:"value"`
		Note          string `json:"note"`
		ConfirmDomain string `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	e, err := sites.NormIPEntry(sites.IPEntry{Value: b.Value, Note: b.Note})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if kind == "deny" {
		switch {
		case sites.IPCovers(e.Value, s.clientIP(r)):
			if !needConfirm(w, site, b.ConfirmDomain, "bu girdi sizin kendi IP adresinizi ("+s.clientIP(r)+") de engeller") {
				return
			}
		case sites.IPWide(e.Value):
			if !needConfirm(w, site, b.ConfirmDomain, "bu girdi çok geniş bir IP aralığını engeller") {
				return
			}
		}
	}
	s.ipBlockDo(w, r, site, sites.IPBlockOp{Op: kind + "_add", Entry: &e}, "ipblock."+kind+".add", e.Value+" "+e.Note)
}

func (s *Server) ipBlockDenyDel(w http.ResponseWriter, r *http.Request)  { s.ipBlockDel(w, r, "deny") }
func (s *Server) ipBlockAllowDel(w http.ResponseWriter, r *http.Request) { s.ipBlockDel(w, r, "allow") }

func (s *Server) ipBlockDel(w http.ResponseWriter, r *http.Request, kind string) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	v, err := sites.NormIP(r.URL.Query().Get("value"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if kind == "allow" {
		// Taking the caller's own address off the list of a closed site locks the caller out: confirm it.
		cur, err := s.prov.IPBlock(site.Domain, sites.IPBlockOp{Op: "get"})
		if err != nil {
			writeErr(w, 500, "IP engeli okunamadı: "+err.Error())
			return
		}
		if cur.Config.AllowOnly && sites.IPCovers(v, s.clientIP(r)) &&
			!needConfirm(w, site, r.URL.Query().Get("confirm_domain"), "site yalnız izinli IP'lere açık; bu girdi sizin kendi IP adresinizi de kapsıyor") {
			return
		}
	}
	s.ipBlockDo(w, r, site, sites.IPBlockOp{Op: kind + "_del", Value: v}, "ipblock."+kind+".delete", v)
}

// ipBlockMode switches "only the allowed addresses" on or off, for the whole site or for some paths. Turning it on
// closes (part of) the site to everybody else, so it needs the domain typed back.
func (s *Server) ipBlockMode(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		AllowOnly     bool     `json:"allow_only"`
		Paths         []string `json:"paths"`
		ConfirmDomain string   `json:"confirm_domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	paths, err := sites.NormIPPaths(b.Paths)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if b.AllowOnly {
		what := "siteyi izinli listedekiler dışında herkese kapatır"
		if len(paths) > 0 {
			what = strings.Join(paths, ", ") + " yollarını izinli listedekiler dışında herkese kapatır"
		}
		if !needConfirm(w, site, b.ConfirmDomain, what) {
			return
		}
	}
	if !b.AllowOnly {
		paths = nil
	}
	detail := "off"
	if b.AllowOnly {
		detail = "on " + strings.Join(paths, ",")
	}
	s.ipBlockDo(w, r, site, sites.IPBlockOp{Op: "mode_set", AllowOnly: b.AllowOnly, Paths: paths}, "ipblock.mode", strings.TrimSpace(detail))
}

// ipBlockHotlink switches hotlink protection on or off and sets its options. Fields left out keep their saved value
// (a bare {"enabled":false} must not wipe the settings); "extensions":[] means the defaults, "allowed":[] clears.
func (s *Server) ipBlockHotlink(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b struct {
		Enabled    bool     `json:"enabled"`
		Extensions []string `json:"extensions"`
		Allowed    []string `json:"allowed"`
		BlockEmpty *bool    `json:"block_empty"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	h := sites.Hotlink{Enabled: b.Enabled, Extensions: b.Extensions, Allowed: b.Allowed, BlockEmpty: b.BlockEmpty != nil && *b.BlockEmpty}
	if _, err := sites.NormHotlink(h); err != nil { // invalid input never reaches the agent
		writeErr(w, 400, err.Error())
		return
	}
	if b.Extensions == nil || b.Allowed == nil || b.BlockEmpty == nil {
		cur, err := s.prov.IPBlock(site.Domain, sites.IPBlockOp{Op: "get"})
		if err != nil {
			writeErr(w, 500, "IP engeli okunamadı: "+err.Error())
			return
		}
		c := cur.Config.Hotlink
		if b.Extensions == nil {
			h.Extensions = c.Extensions
		}
		if b.Allowed == nil {
			h.Allowed = c.Allowed
		}
		h.BlockEmpty = c.BlockEmpty
	}
	if b.BlockEmpty != nil {
		h.BlockEmpty = *b.BlockEmpty
	}
	n, err := sites.NormHotlink(h)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	n.Enabled = b.Enabled
	detail := "off"
	if n.Enabled {
		detail = "on " + strings.Join(n.Extensions, ",")
	}
	s.ipBlockDo(w, r, site, sites.IPBlockOp{Op: "hotlink_set", Hotlink: &n}, "ipblock.hotlink", detail)
}
