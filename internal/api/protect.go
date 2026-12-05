package api

import (
	"net/http"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

func (s *Server) protectDo(w http.ResponseWriter, r *http.Request, op sites.ProtectOp, audit string) {
	site := s.backupSite(w, r)
	if site == nil {
		return
	}
	res, err := s.prov.Protect(site.Domain, op)
	if err != nil {
		if audit != "" {
			s.st.Audit(userOf(r).Username, audit+".failed", site.Domain+" "+op.Path)
		}
		writeErr(w, 400, err.Error())
		return
	}
	if audit != "" {
		s.st.Audit(userOf(r).Username, audit, site.Domain+" "+op.Path+" "+op.User) // never the password
	}
	writeJSON(w, 200, res)
}

func (s *Server) protectList(w http.ResponseWriter, r *http.Request) {
	s.protectDo(w, r, sites.ProtectOp{Op: "list"}, "")
}

func (s *Server) protectAdd(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Path     string `json:"path"`
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if !sites.ValidProtectPath(b.Path) {
		writeErr(w, 400, "yol / ile başlamalı (örn. /private); joker ve .. kullanılamaz")
		return
	}
	if !sites.ValidProtectUser(b.User) {
		writeErr(w, 400, "kullanıcı adı harf, rakam, . _ - içerebilir (en fazla 40)")
		return
	}
	if len(b.Password) < 8 || len(b.Password) > 72 {
		writeErr(w, 400, "parola 8-72 karakter olmalı")
		return
	}
	h, err := bcrypt.GenerateFromPassword([]byte(b.Password), 10)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	s.protectDo(w, r, sites.ProtectOp{Op: "add", Path: b.Path, User: b.User, Hash: string(h)}, "protect.add")
}

func (s *Server) protectRemove(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if !sites.ValidProtectPath(p) {
		writeErr(w, 400, "geçersiz yol")
		return
	}
	s.protectDo(w, r, sites.ProtectOp{Op: "remove", Path: p}, "protect.remove")
}
