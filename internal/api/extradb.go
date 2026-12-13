package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

// extraDBDo runs one typed op on a site's additional databases. Writers are serialized (the limit check and
// create must not race). The password is only in the answer to create/reset: never audited, never cached.
func (s *Server) extraDBDo(w http.ResponseWriter, r *http.Request, op sites.ExtraDBOp, audit string) {
	site := s.wpSite(w, r)
	if site == nil {
		return
	}
	if op.Op != "list" {
		if site.Status == "suspended" {
			writeErr(w, 400, "site askıda; önce geri açın")
			return
		}
		if _, err := sites.ValidateExtraDBName(op.Name); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		s.createMu.Lock()
		defer s.createMu.Unlock()
	}
	res, err := s.prov.ExtraDB(site.Domain, op)
	if err != nil {
		if audit != "" {
			s.audit(r, audit+".failed", site.Domain+" "+op.Name)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.audit(r, audit, site.Domain+" "+op.Name) // never the password
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, res)
}

func (s *Server) extraDBList(w http.ResponseWriter, r *http.Request) {
	s.extraDBDo(w, r, sites.ExtraDBOp{Op: "list"}, "")
}

func (s *Server) extraDBCreate(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name string `json:"name"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	s.extraDBDo(w, r, sites.ExtraDBOp{Op: "create", Name: b.Name}, "db.extra.create")
}

func (s *Server) extraDBReset(w http.ResponseWriter, r *http.Request) {
	s.extraDBDo(w, r, sites.ExtraDBOp{Op: "reset_password", Name: r.PathValue("name")}, "db.extra.reset")
}

func (s *Server) extraDBDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if r.URL.Query().Get("confirm") != name {
		writeErr(w, 400, "silmeyi onaylamak için veritabanı adını tam yazın (confirm)")
		return
	}
	s.extraDBDo(w, r, sites.ExtraDBOp{Op: "delete", Name: name}, "db.extra.delete")
}
