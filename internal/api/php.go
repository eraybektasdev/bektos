package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) phpInfo(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.PHP(site.Domain, sites.PHPOp{Op: "info"})
	if err != nil {
		writeErr(w, 500, "PHP bilgisi okunamadı: "+err.Error())
		return
	}
	writeJSON(w, 200, res)
}

type phpSetReq struct {
	Version  string            `json:"version"`
	Settings sites.PHPSettings `json:"settings"`
}

// phpSet changes limits and/or the PHP version. The agent tests the config, probes the site and
// reverts on failure, so a bad choice cannot leave the site down.
func (s *Server) phpSet(w http.ResponseWriter, r *http.Request) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	var b phpSetReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.createMu.Lock()
	defer s.createMu.Unlock()
	res, err := s.prov.PHP(site.Domain, sites.PHPOp{Op: "set", Version: b.Version, Settings: &b.Settings})
	if err != nil {
		s.st.Audit(userOf(r).Username, "php.failed", site.Domain)
		writeErr(w, 400, err.Error())
		return
	}
	s.st.Audit(userOf(r).Username, "php.set", site.Domain+" php"+res.Version)
	writeJSON(w, 200, res)
}
