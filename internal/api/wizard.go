package api

import (
	"encoding/json"
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

var wpLocales = []map[string]string{
	{"code": "tr_TR", "name": "Türkçe"}, {"code": "en_US", "name": "English (US)"}, {"code": "en_GB", "name": "English (UK)"},
	{"code": "de_DE", "name": "Deutsch"}, {"code": "fr_FR", "name": "Français"}, {"code": "es_ES", "name": "Español"},
	{"code": "it_IT", "name": "Italiano"}, {"code": "nl_NL", "name": "Nederlands"}, {"code": "pt_BR", "name": "Português (Brasil)"},
	{"code": "ru_RU", "name": "Русский"}, {"code": "ar", "name": "العربية"}, {"code": "pl_PL", "name": "Polski"},
}

// wizardOptions feeds the "new site" form: installed PHP versions, installable WordPress releases and languages.
func (s *Server) wizardOptions(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"php": []string{}, "php_default": "", "wp": []string{}}
	if res, err := s.prov.Ext(sites.ExtOp{Op: "wizard.options"}); err == nil && len(res.Data) > 0 {
		var got map[string]any
		if json.Unmarshal(res.Data, &got) == nil && got != nil {
			out = got
		}
	}
	out["locales"] = wpLocales
	writeJSON(w, 200, out)
}

// wpOverview is the read-only WordPress inspection (versions, updates, plugins, themes) for the site screen.
func (s *Server) wpOverview(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	info, err := s.prov.WPInfo(site.Domain)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, info)
}

func (s *Server) wpExt(w http.ResponseWriter, r *http.Request, op sites.ExtOp, audit string) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	op.Domain = site.Domain
	res, err := s.prov.Ext(op)
	if err != nil {
		s.st.Audit(userOf(r).Username, audit+".failed", site.Domain)
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.st.Audit(userOf(r).Username, audit, site.Domain+" "+op.Str["name"]+op.Str["action"]+" "+op.Str["slug"])
	}
	out := map[string]any{"steps": res.Steps}
	if len(res.Data) > 0 {
		var d map[string]any
		if json.Unmarshal(res.Data, &d) == nil {
			for k, v := range d {
				out[k] = v
			}
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) wpSettings(w http.ResponseWriter, r *http.Request) {
	s.wpExt(w, r, sites.ExtOp{Op: "wp.settings"}, "")
}

func (s *Server) wpSetting(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name  string `json:"name"`
		Value bool   `json:"value"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	v := "off"
	if b.Value {
		v = "on"
	}
	s.wpExt(w, r, sites.ExtOp{Op: "wp.setting", Str: map[string]string{"name": b.Name, "value": v}}, "wp.setting")
}

func (s *Server) wpItem(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Action string `json:"action"`
			Slug   string `json:"slug"`
		}
		if err := decode(r, &b); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
		s.wpExt(w, r, sites.ExtOp{Op: "wp." + kind, Str: map[string]string{"action": b.Action, "slug": b.Slug}}, "wp."+kind)
	}
}

func (s *Server) wpLogin(w http.ResponseWriter, r *http.Request) {
	s.wpExt(w, r, sites.ExtOp{Op: "wp.login"}, "wp.login")
}

// domainsExt manages redirect-aliases of a site (any site kind).
func (s *Server) domainsExt(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site := s.backupSite(w, r)
		if site == nil {
			return
		}
		eop := sites.ExtOp{Op: op, Domain: site.Domain, Str: map[string]string{}}
		if op != "domains.list" {
			var b struct {
				Alias string `json:"alias"`
			}
			if err := decode(r, &b); err != nil {
				writeErr(w, 400, "geçersiz istek")
				return
			}
			eop.Str["alias"] = b.Alias
		}
		res, err := s.prov.Ext(eop)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if op != "domains.list" {
			s.st.Audit(userOf(r).Username, op, site.Domain+" "+eop.Str["alias"])
		}
		list := []map[string]string{}
		_ = json.Unmarshal(res.Data, &list)
		writeJSON(w, 200, map[string]any{"aliases": list, "steps": res.Steps})
	}
}

// siteLogs: recent requests and the WordPress debug log of one site.
func (s *Server) siteLogsExt(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Ext(sites.ExtOp{Op: "logs.site", Domain: site.Domain})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var out map[string]any
	if json.Unmarshal(res.Data, &out) != nil || out == nil {
		out = map[string]any{"access_enabled": false, "access": []string{}}
	}
	writeJSON(w, 200, out)
}
