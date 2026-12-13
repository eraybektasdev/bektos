package api

import (
	"encoding/json"
	"net/http"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func (s *Server) updDo(w http.ResponseWriter, r *http.Request, op, audit string) {
	res, err := s.prov.SysUpdates(sites.UpdOp{Op: op})
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", "")
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.audit(r, audit, "")
	}
	writeJSON(w, 200, res)
}

func (s *Server) updList(w http.ResponseWriter, r *http.Request)  { s.updDo(w, r, "list", "") }
func (s *Server) updCheck(w http.ResponseWriter, r *http.Request) { s.updDo(w, r, "check", "") }
func (s *Server) updApply(w http.ResponseWriter, r *http.Request) {
	s.updDo(w, r, "apply", "sysupdates.apply")
}

func (s *Server) sslList(w http.ResponseWriter, r *http.Request) {
	c, err := s.prov.SSL()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if c == nil {
		c = []sites.CertInfo{}
	}
	if u, ok := r.Context().Value(ctxKey{}).(*store.User); ok {
		if own, scoped := s.scopedSiteIDs(u); scoped { // müşteri ve bayi yalnızca kendi sitelerinin sertifikalarını görür
			c = s.clientCerts(own, c)
		}
	}
	writeJSON(w, 200, c)
}

// clientCerts müşterinin yalnızca kendi sitelerine (yönlendirme takma adlarına, alt alan adlarına, park ve ek alan adlarına) ait sertifikaları bırakır.
func (s *Server) clientCerts(own []int64, all []sites.CertInfo) []sites.CertInfo {
	allow := map[string]bool{}
	for _, id := range own {
		site, err := s.st.SiteByID(id)
		if err != nil {
			continue
		}
		allow[site.Domain], allow["www."+site.Domain] = true, true
		if res, err := s.prov.Ext(sites.ExtOp{Op: "domains.list", Domain: site.Domain}); err == nil {
			var al []struct {
				Alias string `json:"alias"`
			}
			_ = json.Unmarshal(res.Data, &al)
			for _, a := range al {
				allow[a.Alias], allow["www."+a.Alias] = true, true
			}
		}
		if hl, err := s.siteHostList(site.Domain); err == nil {
			for _, h := range hl {
				allow[h.Host], allow["www."+h.Host] = true, true
			}
		}
	}
	out := []sites.CertInfo{}
	for _, c := range all {
		if allow[c.Domain] {
			out = append(out, c)
		}
	}
	return out
}
