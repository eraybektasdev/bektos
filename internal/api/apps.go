package api

import (
	"net/http"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) appsDo(w http.ResponseWriter, r *http.Request, op sites.AppOp, audit string) {
	res, err := s.prov.Apps(op)
	if err != nil {
		if audit != "" {
			s.st.Audit(userOf(r).Username, audit+".failed", op.App+" "+op.ID+" "+op.Domain)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.st.Audit(userOf(r).Username, audit, op.App+" "+op.ID+" "+op.Domain)
	}
	writeJSON(w, 200, res)
}

func (s *Server) appsList(w http.ResponseWriter, r *http.Request) {
	s.appsDo(w, r, sites.AppOp{Op: "list"}, "")
}

func (s *Server) appsInstall(w http.ResponseWriter, r *http.Request) {
	var b struct {
		App    string `json:"app"`
		Domain string `json:"domain"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if _, ok := sites.AppBySlug(b.App); !ok {
		writeErr(w, 400, "bilinmeyen uygulama")
		return
	}
	d, err := sites.ValidateDomain(b.Domain)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.appsDo(w, r, sites.AppOp{Op: "install", App: b.App, Domain: d}, "app.install")
}

func (s *Server) appsAction(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("appid")
		if !sites.ValidAppID(id) {
			writeErr(w, 400, "geçersiz uygulama kimliği")
			return
		}
		s.appsDo(w, r, sites.AppOp{Op: op, ID: id, Purge: op == "remove" && r.URL.Query().Get("purge") == "1"}, "app."+op)
	}
}
