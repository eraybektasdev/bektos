package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/store"
)

// Roles: admin (everything), viewer (read-only, no file contents), client (only the sites assigned to it,
// never server-level settings, never creating or deleting sites), reseller (own customers and sites within a quota;
// bkz. resellers.go, docs/bayiler.md).
func validRole(r string) bool {
	return r == "admin" || r == "viewer" || r == "client" || r == "reseller"
}

var ownAccountPaths = map[string]bool{
	"/api/v1/logout": true, "/api/v1/me": true, "/api/v1/password": true,
	"/api/v1/impersonate/stop": true, "/api/v1/2fa/setup": true, "/api/v1/2fa/enable": true, "/api/v1/2fa/disable": true,
}

// roleAllows is the single gate for browser sessions; handlers behind it can assume the caller may act on
// the site named in the path.
func (s *Server) roleAllows(u *store.User, r *http.Request) bool {
	if u.Role == "admin" || ownAccountPaths[r.URL.Path] || strings.HasPrefix(r.URL.Path, "/api/v1/me/") {
		return true
	}
	switch u.Role {
	case "viewer":
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/notifications/read" {
			return true // izleyici yalnızca kendi okundu durumunu değiştirir
		}
		return (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasSuffix(r.URL.Path, "/files/content") && !strings.HasSuffix(r.URL.Path, "/download") &&
			!strings.HasPrefix(r.URL.Path, "/api/v1/users") && !strings.HasPrefix(r.URL.Path, "/api/v1/tokens") &&
			!strings.HasPrefix(r.URL.Path, "/api/v1/logins") && !strings.HasPrefix(r.URL.Path, "/api/v1/reseller")
	case "reseller":
		return s.resellerAllows(u, r)
	case "client":
		if r.URL.Path == "/api/v1/sites" && r.Method == http.MethodGet {
			return true // the handler filters the list
		}
		if r.URL.Path == "/api/v1/uptime" && r.Method == http.MethodGet {
			return true // uptimeAll yalnızca müşterinin kendi sitelerini döndürür
		}
		if r.URL.Path == "/api/v1/traffic/sites" && r.Method == http.MethodGet {
			return true // trafficSites yalnızca müşterinin kendi sitelerini döndürür
		}
		if r.URL.Path == "/api/v1/ssl" && r.Method == http.MethodGet {
			return true // sslList yalnızca müşterinin kendi sitelerini döndürür
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || !strings.HasPrefix(r.URL.Path, "/api/v1/sites/") {
			return false
		}
		p := r.URL.Path
		if r.Method == http.MethodDelete && p == "/api/v1/sites/"+r.PathValue("id") ||
			strings.HasSuffix(p, "/clone") || strings.HasSuffix(p, "/push") ||
			strings.HasSuffix(p, "/suspend") || strings.HasSuffix(p, "/resume") {
			return false // creating or removing sites is the host's decision
		}
		own, _ := s.st.UserSites(u.ID)
		return containsID(own, id)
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
	Email    string  `json:"email"`
}

// maxPasswordBytes: bcrypt 72 bayttan uzun parolada ErrPasswordTooLong döner (sessizce kırpmaz).
// Sınır karakter değil BAYT sayar; çok baytlı (UTF-8) karakterler sınırı daha erken doldurur.
const (
	minPasswordBytes = 10
	maxPasswordBytes = 72
)

// passwordProblem: yeni parola kuralı; geçerliyse boş, değilse kullanıcıya gösterilecek 400 mesajı.
// Hesap açan/değiştiren TÜM uçlar bunu kullanır; aksi halde bcrypt hatası genel 500 olurdu.
func passwordProblem(pw string) string {
	if len(pw) < minPasswordBytes || len(pw) > maxPasswordBytes {
		return "parola 10-72 bayt olmalı (Türkçe karakterler 2 bayt sayılır)"
	}
	return ""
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
	if msg := passwordProblem(b.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if !validRole(b.Role) {
		writeErr(w, 400, "rol admin, viewer veya client olmalı")
		return
	}
	if b.Role == "reseller" {
		writeErr(w, 400, "bayi hesabı kota ve marka bilgisiyle Bayiler sayfasından (POST /resellers) açılır")
		return
	}
	email, err := cleanEmail(b.Email)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if _, err := s.st.UserByName(b.Username); err == nil {
		writeErr(w, 409, "bu kullanıcı adı zaten var")
		return
	}
	if email != "" {
		if _, err := s.st.UserIDByEmail(email); err == nil {
			writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
			return
		}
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
	if email != "" {
		if err := s.st.SetUserEmail(u.ID, email); err != nil {
			_ = s.st.DeleteUser(u.ID) // yarım hesap bırakma
			if errors.Is(err, store.ErrEmailTaken) {
				writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
				return
			}
			writeErr(w, 500, "kullanıcı oluşturulamadı")
			return
		}
		u.Email = email
	}
	if b.Role == "client" {
		_ = s.st.SetUserSites(u.ID, b.Sites)
		u.Sites, _ = s.st.UserSites(u.ID)
	}
	s.audit(r, "user.create", b.Username+" "+b.Role)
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
	if owner := s.st.UserOwner(id); owner != 0 { // bayinin müşterisine başka sahibin sitesi atanamaz (bayi onu göremez)
		if bad := s.st.ForeignSitesFor(owner, b.Sites); len(bad) > 0 {
			writeErr(w, 400, "bu müşteri bir bayiye ait; yalnızca o bayinin siteleri atanabilir")
			return
		}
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
	s.audit(r, "user.sites", u.Username)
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
	s.userMu.Lock()
	defer s.userMu.Unlock()
	if u.Role == "reseller" { // müşterisi/sitesi olan bayi silinemez (veri sahipsiz kalmasın)
		if rs, err := s.st.ResellerByID(u.ID); err == nil && (rs.Clients > 0 || rs.Sites > 0) {
			s.audit(r, "user.delete.failed", fmt.Sprintf("%s: bayinin %d müşterisi, %d sitesi var", u.Username, rs.Clients, rs.Sites))
			writeErr(w, 409, fmt.Sprintf("bayinin %d müşterisi ve %d sitesi var; önce onları silin", rs.Clients, rs.Sites))
			return
		}
		if s.resellerCreating(u.ID) { // süren kurulum bitince site bu bayiye bağlanacak (resellers.go)
			s.audit(r, "user.delete.failed", u.Username+": bayinin süren site kurulumu var")
			writeErr(w, 409, "bayinin şu an süren bir site kurulumu var; bitince yeniden deneyin")
			return
		}
	}
	if u.Role == "admin" && !u.Disabled {
		if n, _ := s.st.CountActiveRoleExcept("admin", u.ID); n < 1 {
			writeErr(w, 400, "son yönetici silinemez")
			return
		}
	}
	if err := s.st.DeleteUser(id); err != nil {
		writeErr(w, 500, "silinemedi")
		return
	}
	s.audit(r, "user.delete", u.Username)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
