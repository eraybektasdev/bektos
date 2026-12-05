package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) cacheDo(w http.ResponseWriter, r *http.Request, op, audit string) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Cache(site.Domain, sites.CacheOp{Op: op})
	if err != nil {
		if audit != "" {
			s.st.Audit(userOf(r).Username, audit+".failed", site.Domain)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.st.Audit(userOf(r).Username, audit, site.Domain)
	}
	writeJSON(w, 200, res)
}

func (s *Server) cacheStatus(w http.ResponseWriter, r *http.Request) { s.cacheDo(w, r, "status", "") }
func (s *Server) cacheEnable(w http.ResponseWriter, r *http.Request) {
	s.cacheDo(w, r, "enable", "cache.enable")
}
func (s *Server) cacheDisable(w http.ResponseWriter, r *http.Request) {
	s.cacheDo(w, r, "disable", "cache.disable")
}
func (s *Server) cacheFlush(w http.ResponseWriter, r *http.Request) {
	s.cacheDo(w, r, "flush", "cache.flush")
}
