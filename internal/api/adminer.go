package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
)

const adminerHostKey = "adminer_host"

func (s *Server) adminerStatus(w http.ResponseWriter, r *http.Request) {
	host, _ := s.st.GetSetting(adminerHostKey)
	out := map[string]any{"enabled": false, "host": host}
	if host != "" {
		if res, err := s.prov.Ext(sites.ExtOp{Op: "adminer.status", Str: map[string]string{"host": host}}); err == nil {
			_ = json.Unmarshal(res.Data, &out)
		}
	}
	writeJSON(w, 200, out)
}

// adminerEnable publishes Adminer on its own host name behind basic auth. The generated password is shown once.
func (s *Server) adminerEnable(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Host string `json:"host"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	host, err := sites.ValidateDomain(b.Host)
	if err != nil {
		writeErr(w, 400, "geçersiz alan adı; örn. db.alanadiniz.com (A kaydı bu sunucuya yönlenmeli)")
		return
	}
	if l, _ := s.st.ListSites(); true {
		for _, x := range l {
			if x.Domain == host {
				writeErr(w, 409, "bu adla bir site var; Adminer için ayrı bir alt alan adı seçin")
				return
			}
		}
	}
	if old, _ := s.st.GetSetting(adminerHostKey); old != "" && old != host {
		writeErr(w, 409, "Adminer zaten "+old+" adresinde açık; önce kapatın")
		return
	}
	pw := newToken()[:24]
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 10)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	res, err := s.prov.Ext(sites.ExtOp{Op: "adminer.enable", Str: map[string]string{"host": host, "user": "dbadmin", "hash": string(h)}})
	if err != nil {
		s.st.Audit(userOf(r).Username, "adminer.enable.failed", host)
		writeErr(w, 400, err.Error())
		return
	}
	_ = s.st.SetSetting(adminerHostKey, host)
	s.st.Audit(userOf(r).Username, "adminer.enable", host)
	writeJSON(w, 200, map[string]any{"enabled": true, "host": host, "user": "dbadmin", "password": pw, "steps": res.Steps})
}

func (s *Server) adminerDisable(w http.ResponseWriter, r *http.Request) {
	host, _ := s.st.GetSetting(adminerHostKey)
	if host == "" {
		writeJSON(w, 200, map[string]any{"enabled": false})
		return
	}
	res, err := s.prov.Ext(sites.ExtOp{Op: "adminer.disable", Str: map[string]string{"host": host}})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	_ = s.st.SetSetting(adminerHostKey, "")
	s.st.Audit(userOf(r).Username, "adminer.disable", strings.TrimSpace(host))
	writeJSON(w, 200, map[string]any{"enabled": false, "steps": res.Steps})
}
