package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) extWrite(w http.ResponseWriter, res sites.ExtResult, _ bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	if len(res.Data) == 0 {
		_, _ = w.Write([]byte("null"))
		return
	}
	_, _ = w.Write(res.Data)
}

func (s *Server) limitsGet(w http.ResponseWriter, r *http.Request) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Ext(sites.ExtOp{Op: "limits.get", Domain: site.Domain})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.extWrite(w, res, false)
}

// limitsSet is for the host only: a customer must not lift their own caps.
func (s *Server) limitsSet(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	var b sites.SiteLimits
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if err := sites.ValidateLimits(b); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	res, err := s.prov.Ext(sites.ExtOp{Op: "limits.set", Domain: site.Domain, Num: map[string]int{
		"max_children": b.MaxChildren, "db_connections": b.DBConnections, "memory_mb": b.MemoryMB, "cpu_percent": b.CPUPercent, "io_weight": b.IOWeight}})
	if err != nil {
		s.st.Audit(userOf(r).Username, "limits.set.failed", site.Domain)
		writeErr(w, 400, err.Error())
		return
	}
	s.st.Audit(userOf(r).Username, "limits.set", site.Domain)
	s.extWrite(w, res, true)
}

func (s *Server) trafficGet(w http.ResponseWriter, r *http.Request) {
	res, err := s.prov.Ext(sites.ExtOp{Op: "traffic"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.extWrite(w, res, false)
}

func (s *Server) servicesGet(w http.ResponseWriter, r *http.Request) {
	res, err := s.prov.Ext(sites.ExtOp{Op: "services"})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.extWrite(w, res, false)
}
