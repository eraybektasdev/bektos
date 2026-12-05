package api

import (
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListTokens()
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, l)
}

// createToken returns the secret exactly once; only its hash is stored.
func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Scope == "" {
		b.Scope = "read"
	}
	if b.Name == "" || len(b.Name) > 60 {
		writeErr(w, 400, "token adı gerekli (en fazla 60 karakter)")
		return
	}
	if b.Scope != "read" && b.Scope != "full" {
		writeErr(w, 400, "scope read veya full olmalı")
		return
	}
	secret := "bk_" + newToken()
	t, err := s.st.CreateToken(b.Name, hashToken(secret), b.Scope)
	if err != nil {
		writeErr(w, 500, "token oluşturulamadı")
		return
	}
	s.st.Audit(userOf(r).Username, "token.create", b.Name+" ("+b.Scope+")")
	writeJSON(w, 201, map[string]any{"token": secret, "info": t})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return
	}
	_ = s.st.DeleteToken(id)
	s.st.Audit(userOf(r).Username, "token.delete", strconv.FormatInt(id, 10))
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}
