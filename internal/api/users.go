package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/store"
)

// Roles: admin (everything), viewer (read-only, no file contents), client (only the sites assigned to it,
// never server-level settings, never creating or deleting sites).
func validRole(r string) bool { return r == "admin" || r == "viewer" || r == "client" }

var ownAccountPaths = map[string]bool{
	"/api/v1/logout": true, "/api/v1/me": true, "/api/v1/password": true,
	"/api/v1/impersonate/stop": true, "/api/v1/2fa/setup": true, "/api/v1/2fa/enable": true, "/api/v1/2fa/disable": true,
}

// roleAllows is the single gate for browser sessions; handlers behind it can assume the caller may act on
// the site named in the path.
func (s *Server) roleAllows(u *store.User, r *http.Request) bool {
	if u.Role == "admin" || ownAccountPaths[r.URL.Path] {
		return true
	}
	switch u.Role {
	case "viewer":
		return (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasSuffix(r.URL.Path, "/files/content") &&
			!strings.HasPrefix(r.URL.Path, "/api/v1/users") && !strings.HasPrefix(r.URL.Path, "/api/v1/tokens")
	case "client":
		if r.URL.Path == "/api/v1/sites" && r.Method == http.MethodGet {
			return true // the handler filters the list
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || !strings.HasPrefix(r.URL.Path, "/api/v1/sites/") {
			return false
		}
		p := r.URL.Path
		if r.Method == http.MethodDelete && p == "/api/v1/sites/"+r.PathValue("id") ||
			strings.HasSuffix(p, "/clone") || strings.HasSuffix(p, "/push") {
			return false // creating or removing sites is the host's decision
		}
		own, _ := s.st.UserSites(u.ID)
		for _, x := range own {
			if x == id {
				return true
			}
		}
	}
	return false
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListUsers()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	pk, _ := s.st.UserPackages()
	for i := range l {
		l[i].PackageID = pk[l[i].ID]
		if l[i].Role == "client" {
			l[i].Sites, _ = s.st.UserSites(l[i].ID)
		}
	}
	writeJSON(w, 200, l)
}

type newUserReq struct {
	Username string  `json:"username"`
	Password string  `json:"password"`
	Role     string  `json:"role"`
	Sites    []int64 `json:"sites"`
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var b newUserReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	b.Username = strings.TrimSpace(b.Username)
	if len(b.Username) < 3 || len(b.Username) > 64 || strings.ContainsAny(b.Username, " \t\r\n:/") {
		writeErr(w, 400, "kullanıcı adı 3-64 karakter olmalı, boşluk içermemeli")
		return
	}
	if len(b.Password) < 10 || len(b.Password) > 200 {
		writeErr(w, 400, "parola 10-200 karakter olmalı")
		return
	}
	if !validRole(b.Role) {
		writeErr(w, 400, "rol admin, viewer veya client olmalı")
		return
	}
	if _, err := s.st.UserByName(b.Username); err == nil {
		writeErr(w, 409, "bu kullanıcı adı zaten var")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(b.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	u, err := s.st.CreateUser(b.Username, string(hash), b.Role)
	if err != nil {
		writeErr(w, 500, "kullanıcı oluşturulamadı")
		return
	}
	if b.Role == "client" {
		_ = s.st.SetUserSites(u.ID, b.Sites)
		u.Sites, _ = s.st.UserSites(u.ID)
	}
	s.st.Audit(userOf(r).Username, "user.create", b.Username+" "+b.Role)
	writeJSON(w, 201, u)
}

func (s *Server) targetUser(w http.ResponseWriter, r *http.Request) (id int64, ok bool) {
	id, err := strconv.ParseInt(r.PathValue("uid"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return 0, false
	}
	return id, true
}

func (s *Server) setUserSites(w http.ResponseWriter, r *http.Request) {
	id, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	var b struct {
		Sites []int64 `json:"sites"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	u, err := s.st.UserByID(id)
	if err != nil || u.Role != "client" {
		writeErr(w, 404, "müşteri kullanıcısı bulunamadı")
		return
	}
	var pkg *store.Package
	if pid := s.st.UserPackageID(id); pid != 0 {
		pkg, _ = s.st.PackageByID(pid)
	}
	if pkg != nil && pkg.MaxSites > 0 && len(b.Sites) > pkg.MaxSites {
		writeErr(w, 400, fmt.Sprintf("“%s” paketi en fazla %d siteye izin veriyor", pkg.Name, pkg.MaxSites))
		return
	}
	if err := s.st.SetUserSites(id, b.Sites); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.st.Audit(userOf(r).Username, "user.sites", u.Username)
	s.applyPackage(id, pkg)
	u.Sites, _ = s.st.UserSites(id)
	writeJSON(w, 200, u)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	me := userOf(r)
	u, err := s.st.UserByID(id)
	if err != nil {
		writeErr(w, 404, "kullanıcı bulunamadı")
		return
	}
	if u.ID == me.ID {
		writeErr(w, 400, "kendi hesabınızı silemezsiniz")
		return
	}
	if u.Role == "admin" {
		if n, _ := s.st.CountRole("admin"); n <= 1 {
			writeErr(w, 400, "son yönetici silinemez")
			return
		}
	}
	if err := s.st.DeleteUser(id); err != nil {
		writeErr(w, 500, "silinemedi")
		return
	}
	s.st.Audit(me.Username, "user.delete", u.Username)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
