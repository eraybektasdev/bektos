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
