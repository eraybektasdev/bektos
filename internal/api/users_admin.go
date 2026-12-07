package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Kullanıcı yönetimi (yönetici): başkasının e-posta/rol/parolası, hesabı askıya alma, açık oturumlar ve giriş geçmişi.
// Hepsi yalnızca tarayıcı oturumuyla ve yönetici rolüyle; token ile çağrılamaz.
// Korumalar: kendinizi kilitleyemezsiniz (askı, rol düşürme, parola); son aktif yönetici düşürülemez, askıya alınamaz, silinemez.

const (
	maxEmailLen    = 254
	maxReasonLen   = 200
	loginsDefault  = 50
	loginsMaxPer   = 200
	loginsMaxPages = 100000
)

var sidRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// cleanEmail: boş (temizle) ya da geçerli bir adres döndürür.
func cleanEmail(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if len(v) > maxEmailLen {
		return "", errors.New("e-posta çok uzun")
	}
	if err := sites.ValidateEmail(v); err != nil {
		return "", errors.New("geçersiz e-posta")
	}
	return v, nil
}

// userDetail: kullanıcı + (müşteriyse) site ataması ve paket.
func (s *Server) userDetail(u *store.User) *store.User {
	u.PasswordHash = ""
	u.PackageID = s.st.UserPackageID(u.ID)
	if u.Role == "client" {
		u.Sites, _ = s.st.UserSites(u.ID)
	}
	return u
}

func (s *Server) userTarget(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	id, ok := s.targetUser(w, r)
	if !ok {
		return nil, false
	}
	u, err := s.st.UserByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "kullanıcı bulunamadı")
		return nil, false
	} else if err != nil {
		writeErr(w, 500, "hata")
		return nil, false
	}
	return u, true
}

// refuse: korumaya takılan işlemi denetim kaydına .failed olarak yazar ve 400 döner.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, action string, target *store.User, msg string) {
	s.audit(r, action+".failed", target.Username+": "+msg)
	writeErr(w, 400, msg)
}

type updateUserReq struct {
	Email    *string `json:"email"`
	Role     *string `json:"role"`
	Password *string `json:"password"`
}

// updateUser: PATCH /users/{uid}. Yalnızca gönderilen alanlar değişir; hepsi doğrulanmadan hiçbiri uygulanmaz.
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	me := userOf(r)
	var b updateUserReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if b.Email == nil && b.Role == nil && b.Password == nil {
		writeErr(w, 400, "değiştirilecek alan yok (email, role, password)")
		return
	}
	var email string
	if b.Email != nil {
		var err error
		if email, err = cleanEmail(*b.Email); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if b.Role != nil && !validRole(*b.Role) {
		writeErr(w, 400, "rol admin, viewer veya client olmalı")
		return
	}
	if b.Password != nil && (len(*b.Password) < 10 || len(*b.Password) > 200) {
		writeErr(w, 400, "parola 10-200 karakter olmalı")
		return
	}
	s.userMu.Lock()
	defer s.userMu.Unlock()
	u, ok := s.userTarget(w, r) // kilit altında okunur: rol/askı kararı bayat olmasın
	if !ok {
		return
	}
	roleChange := b.Role != nil && *b.Role != u.Role
	if roleChange && (u.Role == "reseller" || *b.Role == "reseller") { // bayi rolüne giriş/çıkış kota ve sahiplik kaydı gerektirir
		s.refuse(w, r, "user.update", u, "bayi rolü bu uçtan değiştirilemez; bayi Bayiler sayfasından açılır, müşterisi ve sitesi yokken silinir")
		return
	}
	if roleChange && u.ID == me.ID {
		s.refuse(w, r, "user.update", u, "kendi rolünüzü değiştiremezsiniz (kendinizi kilitlemeyin); başka bir yönetici değiştirsin")
		return
	}
	if b.Password != nil && u.ID == me.ID {
		s.refuse(w, r, "user.update", u, "kendi parolanızı Ayarlar bölümünden (mevcut parolanızla) değiştirin")
		return
	}
	if roleChange && u.Role == "admin" && !u.Disabled {
		if n, _ := s.st.CountActiveRoleExcept("admin", u.ID); n < 1 {
			s.refuse(w, r, "user.update", u, "son yönetici düşürülemez")
			return
		}
	}
	if b.Email != nil && email != "" && !strings.EqualFold(email, u.Email) {
		if other, err := s.st.UserIDByEmail(email); err == nil && other != u.ID {
			writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
			return
		}
	}
	var hash []byte
	if b.Password != nil {
		var err error
		if hash, err = bcrypt.GenerateFromPassword([]byte(*b.Password), bcrypt.DefaultCost); err != nil {
			writeErr(w, 500, "hata")
			return
		}
	}
	var changes []string
	if b.Email != nil && email != u.Email {
		if err := s.st.SetUserEmail(u.ID, email); err != nil {
			if errors.Is(err, store.ErrEmailTaken) {
				writeErr(w, 409, "bu e-posta başka bir hesapta kayıtlı")
				return
			}
			writeErr(w, 500, "kaydedilemedi")
			return
		}
		if email == "" {
			changes = append(changes, "e-posta silindi")
		} else {
			changes = append(changes, "e-posta "+email)
		}
		u.Email = email
	}
	if roleChange {
		if err := s.st.SetUserRole(u.ID, *b.Role); err != nil {
			writeErr(w, 500, "kaydedilemedi")
			return
		}
		if u.Role == "client" { // müşteri olmaktan çıkan hesapta eski site ataması / paket sessizce kalmasın
			_ = s.st.SetUserSites(u.ID, nil)
			_ = s.st.SetUserPackage(u.ID, 0)
			_ = s.st.ClearUserOwner(u.ID) // bayiye bağlı müşteri başka role geçince bayiden de ayrılır
		}
		changes = append(changes, "rol "+u.Role+"→"+*b.Role)
		u.Role = *b.Role
	}
	if b.Password != nil {
		if err := s.st.SetPassword(u.ID, string(hash)); err != nil {
			writeErr(w, 500, "kaydedilemedi")
			return
		}
		_ = s.st.DeleteUserSessions(u.ID) // eski parolayla açılmış oturumlar sürmesin
		changes = append(changes, "parola sıfırlandı, oturumlar kapatıldı")
	}
	if len(changes) == 0 {
		writeJSON(w, 200, s.userDetail(u))
		return
	}
	s.audit(r, "user.update", u.Username+": "+strings.Join(changes, ", "))
	writeJSON(w, 200, s.userDetail(u))
}

func (s *Server) suspendUser(w http.ResponseWriter, r *http.Request) { s.userSuspendToggle(w, r, true) }
func (s *Server) resumeUser(w http.ResponseWriter, r *http.Request)  { s.userSuspendToggle(w, r, false) }

// userSuspendToggle: hesabı askıya alır (giriş yapamaz, oturumları hemen kapanır) ya da açar. Veri korunur.
func (s *Server) userSuspendToggle(w http.ResponseWriter, r *http.Request, on bool) {
	me := userOf(r)
	var b struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &b); err != nil {
			writeErr(w, 400, "geçersiz istek")
			return
		}
	}
	reason := clip(b.Reason, maxReasonLen+1)
	if len([]rune(reason)) > maxReasonLen {
		writeErr(w, 400, "neden en fazla 200 karakter olabilir")
		return
	}
	s.userMu.Lock()
	defer s.userMu.Unlock()
	u, ok := s.userTarget(w, r)
	if !ok {
		return
	}
	act := "user.resume"
	if on {
		act = "user.suspend"
		if u.ID == me.ID {
			s.refuse(w, r, act, u, "kendi hesabınızı askıya alamazsınız")
			return
		}
		if u.Role == "admin" && !u.Disabled {
			if n, _ := s.st.CountActiveRoleExcept("admin", u.ID); n < 1 {
				s.refuse(w, r, act, u, "son yönetici askıya alınamaz")
				return
			}
		}
	}
	if u.Disabled == on { // zaten istenen durumda
		writeJSON(w, 200, s.userDetail(u))
		return
	}
	if err := s.st.SetUserDisabled(u.ID, on, reason); err != nil {
		s.audit(r, act+".failed", u.Username)
		writeErr(w, 500, "durum kaydedilemedi")
		return
	}
	detail := u.Username
	if on && reason != "" {
		detail += ": " + reason
	}
	s.audit(r, act, detail)
	nu, err := s.st.UserByID(u.ID)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, s.userDetail(nu))
}

func currentHash(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return hashToken(c.Value)
	}
	return ""
}

func (s *Server) sessionsOf(w http.ResponseWriter, r *http.Request, uid int64) {
	l, err := s.st.ListSessions(uid, currentHash(r))
	if err != nil {
		writeErr(w, 500, "liste alınamadı")
		return
	}
	writeJSON(w, 200, l)
}

// userSessions: GET /users/{uid}/sessions
func (s *Server) userSessions(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userTarget(w, r)
	if !ok {
		return
	}
	s.sessionsOf(w, r, u.ID)
}

// revokeAll: kullanıcının oturumlarını kapatır; kendi hesabınızda geçerli oturum korunur (çıkış değil, "diğer cihazlar").
func (s *Server) revokeAll(w http.ResponseWriter, r *http.Request, u *store.User, act string) {
	keep := "" // başkasının hesabında hepsi kapanır
	if u.ID == userOf(r).ID {
		keep = currentHash(r)
	}
	n, err := s.st.DeleteUserSessionsExcept(u.ID, keep)
	if err != nil {
		s.audit(r, act+".failed", u.Username)
		writeErr(w, 500, "oturumlar kapatılamadı")
		return
	}
	s.audit(r, act, fmt.Sprintf("%s: %d oturum", u.Username, n))
	writeJSON(w, 200, map[string]int{"revoked": n})
}

// userSessionsRevokeAll: DELETE /users/{uid}/sessions
func (s *Server) userSessionsRevokeAll(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userTarget(w, r)
	if !ok {
		return
	}
	s.revokeAll(w, r, u, "user.sessions.revoke")
}

func (s *Server) revokeOne(w http.ResponseWriter, r *http.Request, u *store.User, act string) {
	sid := r.PathValue("sid")
	if !sidRe.MatchString(sid) {
		writeErr(w, 400, "geçersiz oturum kimliği")
		return
	}
	if u.ID == userOf(r).ID && store.SessionID(currentHash(r)) == sid {
		writeErr(w, 400, "bu sizin geçerli oturumunuz; sonlandırmak için çıkış yapın")
		return
	}
	if err := s.st.DeleteSessionByID(u.ID, sid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "oturum bulunamadı (süresi dolmuş ya da kapatılmış olabilir)")
			return
		}
		writeErr(w, 500, "oturum kapatılamadı")
		return
	}
	s.audit(r, act, u.Username+": "+sid)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// userSessionRevoke: DELETE /users/{uid}/sessions/{sid}
func (s *Server) userSessionRevoke(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userTarget(w, r)
	if !ok {
		return
	}
	s.revokeOne(w, r, u, "user.session.revoke")
}

// ---- kendi oturumlarım ----

func (s *Server) mySessions(w http.ResponseWriter, r *http.Request) { s.sessionsOf(w, r, userOf(r).ID) }

func (s *Server) mySessionsRevokeOthers(w http.ResponseWriter, r *http.Request) {
	s.revokeAll(w, r, userOf(r), "session.revoke_others")
}

func (s *Server) mySessionRevoke(w http.ResponseWriter, r *http.Request) {
	s.revokeOne(w, r, userOf(r), "session.revoke")
}

// ---- giriş geçmişi ----

func pageParams(w http.ResponseWriter, r *http.Request) (page, per int, ok bool) {
	q := r.URL.Query()
	page, per = 1, loginsDefault
	var err error
	if v := q.Get("page"); v != "" {
		if page, err = strconv.Atoi(v); err != nil || page < 1 || page > loginsMaxPages {
			writeErr(w, 400, "page 1 veya daha büyük bir sayı olmalı")
			return 0, 0, false
		}
	}
	if v := q.Get("per_page"); v != "" {
		if per, err = strconv.Atoi(v); err != nil || per < 1 || per > loginsMaxPer {
			writeErr(w, 400, fmt.Sprintf("per_page 1 ile %d arasında olmalı", loginsMaxPer))
			return 0, 0, false
		}
	}
	return page, per, true
}

func (s *Server) loginsResp(w http.ResponseWriter, r *http.Request, f store.LoginFilter) {
	q := r.URL.Query()
	switch st := strings.ToLower(q.Get("status")); st {
	case "", "ok", "failed":
		f.Status = st
	default:
		writeErr(w, 400, "status ok veya failed olmalı")
		return
	}
	if ip := strings.TrimSpace(q.Get("ip")); ip != "" {
		p := net.ParseIP(ip)
		if p == nil {
			writeErr(w, 400, "ip geçersiz")
			return
		}
		f.IP = p.String()
	}
	page, per, ok := pageParams(w, r)
	if !ok {
		return
	}
	f.Limit, f.Offset = per, (page-1)*per
	items, total, err := s.st.QueryLogins(f)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "per_page": per, "pages": (total + per - 1) / per})
}

// userLogins: GET /users/{uid}/logins?status=ok|failed&ip=&page=&per_page=
func (s *Server) userLogins(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userTarget(w, r)
	if !ok {
		return
	}
	s.loginsResp(w, r, store.LoginFilter{UserID: u.ID, Username: u.Username})
}

// allLogins: GET /logins?username=&status=&ip=&page=&per_page= (tüm kullanıcılar, bilinmeyen adlarla yapılan denemeler dahil)
func (s *Server) allLogins(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("username"))
	if len(name) > 64 {
		writeErr(w, 400, "username çok uzun")
		return
	}
	s.loginsResp(w, r, store.LoginFilter{Username: name})
}

// myLogins: GET /me/logins (kendi hesabınıza yapılan girişler ve başarısız denemeler)
func (s *Server) myLogins(w http.ResponseWriter, r *http.Request) {
	me := userOf(r)
	s.loginsResp(w, r, store.LoginFilter{UserID: me.ID, Username: me.Username})
}
