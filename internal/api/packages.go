package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

const adminBackCookie = "bektos_admin_back"

func validPackage(p store.Package) error {
	p.Name = strings.TrimSpace(p.Name)
	if len(p.Name) < 2 || len(p.Name) > 40 || strings.ContainsAny(p.Name, "\r\n\x00") {
		return fmt.Errorf("paket adı 2-40 karakter olmalı")
	}
	if p.MaxSites < 0 || p.MaxSites > 1000 {
		return fmt.Errorf("site sayısı 0-1000 olmalı (0 = sınırsız)")
	}
	return sites.ValidateLimits(sites.SiteLimits{MaxChildren: p.PHPWorkers, DBConnections: p.DBConnections, MemoryMB: p.MemoryMB, CPUPercent: p.CPUPercent})
}

func (s *Server) packagesList(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.ListPackages()
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	writeJSON(w, 200, l)
}

func (s *Server) packagesCreate(w http.ResponseWriter, r *http.Request) {
	var p store.Package
	if err := decode(r, &p); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	if err := validPackage(p); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	out, err := s.st.CreatePackage(p)
	if err != nil {
		writeErr(w, 409, "bu adla bir paket var")
		return
	}
	s.audit(r, "package.create", p.Name)
	writeJSON(w, 201, out)
}

func (s *Server) packagesDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("pid"), 10, 64)
	if err != nil {
		writeErr(w, 400, "geçersiz id")
		return
	}
	if err := s.st.DeletePackage(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "paket bulunamadı")
		} else {
			writeErr(w, 409, err.Error())
		}
		return
	}
	s.audit(r, "package.delete", strconv.FormatInt(id, 10))
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

// applyPackage pushes the package's limits to every site the user manages; per-site failures are reported, not fatal.
func (s *Server) applyPackage(userID int64, p *store.Package) []string {
	if p == nil {
		return nil
	}
	ids, _ := s.st.UserSites(userID)
	var notes []string
	for _, id := range ids {
		site, err := s.st.SiteByID(id)
		if err != nil || site.Kind == "static" {
			continue
		}
		num := map[string]int{}
		if site.Kind == "wordpress" {
			num["max_children"], num["db_connections"] = p.PHPWorkers, p.DBConnections
		} else {
			num["memory_mb"], num["cpu_percent"] = p.MemoryMB, p.CPUPercent
		}
		if num["max_children"]+num["db_connections"]+num["memory_mb"]+num["cpu_percent"] == 0 {
			continue
		}
		if _, err := s.prov.Ext(sites.ExtOp{Op: "limits.set", Domain: site.Domain, Num: num}); err != nil {
			notes = append(notes, site.Domain+": "+err.Error())
		}
	}
	return notes
}

// userPackage assigns (or, with 0, removes) a package. The site count is checked against the plan.
func (s *Server) userPackage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	var b struct {
		PackageID int64 `json:"package_id"`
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
	var p *store.Package
	if b.PackageID != 0 {
		if p, err = s.st.PackageByID(b.PackageID); err != nil {
			writeErr(w, 404, "paket bulunamadı")
			return
		}
		if own, _ := s.st.UserSites(id); p.MaxSites > 0 && len(own) > p.MaxSites {
			writeErr(w, 400, fmt.Sprintf("kullanıcının %d sitesi var, bu paket en fazla %d siteye izin veriyor", len(own), p.MaxSites))
			return
		}
	}
	if err := s.st.SetUserPackage(id, b.PackageID); err != nil {
		writeErr(w, 500, "kaydedilemedi")
		return
	}
	s.audit(r, "user.package", u.Username+" "+strconv.FormatInt(b.PackageID, 10))
	writeJSON(w, 200, map[string]any{"status": "ok", "notes": s.applyPackage(id, p)})
}

// impersonate signs the admin in as a client user ("log in as customer"). The admin's own session is kept in
// a second cookie so one click returns to it; both steps are audited.
func (s *Server) impersonate(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	u, err := s.st.UserByID(id)
	if err != nil || u.Role != "client" {
		writeErr(w, 404, "yalnızca müşteri kullanıcıları adına oturum açılabilir")
		return
	}
	if u.Disabled {
		writeErr(w, 400, "hesap askıda; önce etkinleştirin")
		return
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		writeErr(w, 401, "oturum gerekli")
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		writeErr(w, 500, "oturum açılamadı")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: adminBackCookie, Value: c.Value, Path: "/", HttpOnly: true,
		Secure: s.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: int((2 * time.Hour).Seconds())})
	s.audit(r, "impersonate.start", u.Username)
	u.Sites, _ = s.st.UserSites(u.ID)
	writeJSON(w, 200, u)
}

// impersonateStop returns to the admin session saved by impersonate. Anyone without that cookie gets nothing.
func (s *Server) impersonateStop(w http.ResponseWriter, r *http.Request) {
	back, err := r.Cookie(adminBackCookie)
	cur, err2 := r.Cookie(cookieName)
	if err != nil || err2 != nil {
		writeErr(w, 400, "yönetici oturumuna dönülecek bir geçiş yok")
		return
	}
	admin, err := s.st.UserBySession(hashToken(back.Value))
	if err != nil || admin.Role != "admin" {
		writeErr(w, 400, "yönetici oturumunun süresi dolmuş, yeniden giriş yapın")
		return
	}
	if who, e := s.st.UserBySession(hashToken(cur.Value)); e == nil {
		s.auditAs(r, admin.Username, "impersonate.stop", who.Username)
	}
	_ = s.st.DeleteSession(hashToken(cur.Value))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: back.Value, Path: "/", HttpOnly: true,
		Secure: s.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	http.SetCookie(w, &http.Cookie{Name: adminBackCookie, Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, 200, admin)
}
