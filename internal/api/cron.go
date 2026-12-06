package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func (s *Server) cronSite(w http.ResponseWriter, r *http.Request) *store.Site {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return nil
	}
	site, err := s.st.SiteByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "site bulunamadı")
		return nil
	} else if err != nil {
		writeErr(w, 500, "hata")
		return nil
	}
	if !backupable(site.Kind) {
		writeErr(w, 400, "bu site türü için zamanlı görev yok")
		return nil
	}
	return site
}

func (s *Server) cronDo(w http.ResponseWriter, r *http.Request, op sites.CronOp, audit string) {
	site := s.cronSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Cron(site.Domain, op)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.audit(r, audit, site.Domain+" "+op.ID)
	}
	writeJSON(w, 200, res)
}

func (s *Server) cronList(w http.ResponseWriter, r *http.Request) {
	s.cronDo(w, r, sites.CronOp{Op: "list"}, "")
}

func (s *Server) cronLog(w http.ResponseWriter, r *http.Request) {
	s.cronDo(w, r, sites.CronOp{Op: "log"}, "")
}

// cronAdminOnly: roleAllows lets a client reach every /sites/{id}/... path of their own site, so changing jobs
// (arbitrary commands as the site user) must be checked here.
func cronAdminOnly(w http.ResponseWriter, r *http.Request) bool {
	if userOf(r).Role != "admin" {
		writeErr(w, 403, "zamanlı görevleri yalnızca yönetici değiştirebilir")
		return false
	}
	return true
}

// Adding a job runs a command as the site user, so like secrets it needs a signed-in admin, not a token.
func (s *Server) cronAdd(w http.ResponseWriter, r *http.Request) {
	if !cronAdminOnly(w, r) {
		return
	}
	var j sites.CronJob
	if err := decode(r, &j); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	j.ID = ""
	s.cronDo(w, r, sites.CronOp{Op: "add", Job: &j}, "cron.add")
}

func (s *Server) cronDelete(w http.ResponseWriter, r *http.Request) {
	if !cronAdminOnly(w, r) {
		return
	}
	s.cronDo(w, r, sites.CronOp{Op: "delete", ID: r.PathValue("jid")}, "cron.delete")
}

func (s *Server) cronWP(w http.ResponseWriter, r *http.Request) {
	if !cronAdminOnly(w, r) {
		return
	}
	var b struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	a := "cron.wp.off"
	if b.Enabled {
		a = "cron.wp.on"
	}
	s.cronDo(w, r, sites.CronOp{Op: "wpcron", Enabled: b.Enabled}, a)
}
