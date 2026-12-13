package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/store"
	"github.com/bektos/bektos/internal/totp"
)

func recoveryHash(code string) string {
	code = strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(code))
	h := sha256.Sum256([]byte("bektos-recovery:" + code))
	return hex.EncodeToString(h[:])
}

func newRecoveryCodes() (plain, hashes []string) {
	for i := 0; i < 8; i++ {
		b := make([]byte, 5)
		_, _ = rand.Read(b)
		h := hex.EncodeToString(b)
		c := h[:5] + "-" + h[5:]
		plain = append(plain, c)
		hashes = append(hashes, recoveryHash(c))
	}
	return
}

// checkSecondFactor accepts a current TOTP code (each step usable once) or an unused recovery code.
func (s *Server) checkSecondFactor(u *store.User, code string) bool {
	secret, enabled, last, err := s.st.TOTPState(u.ID)
	if err != nil || !enabled {
		return false
	}
	if step, ok := totp.Verify(secret, code, time.Now().Unix(), last); ok {
		return s.st.AdvanceTOTP(u.ID, step)
	}
	return s.st.UseRecovery(u.ID, recoveryHash(code))
}

func (s *Server) passwordOK(u *store.User, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(pw)) == nil
}

func (s *Server) twoFASetup(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if u.TOTPEnabled {
		writeErr(w, 409, "2FA zaten açık; önce kapatın")
		return
	}
	secret, err := totp.NewSecret()
	if err != nil {
		writeErr(w, 500, "rastgele değer üretilemedi")
		return
	}
	if err := s.st.SetTOTPPending(u.ID, secret); err != nil {
		writeErr(w, 500, "hata")
		return
	}
	writeJSON(w, 200, map[string]string{"secret": secret, "uri": totp.URI("bektOS", u.Username, secret)})
}

type codeReq struct {
	Code     string `json:"code"`
	Password string `json:"password,omitempty"`
}

func (s *Server) twoFAEnable(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	ip := s.clientIP(r)
	att, ok := s.reserve(ip, rateUserKey(u.Username)) // denetim + kayıt tek kilitte (kod/parola tahmini)
	if !ok {
		writeErr(w, 429, "çok fazla deneme")
		return
	}
	defer att.ok()
	var b codeReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	secret, enabled, _, err := s.st.TOTPState(u.ID)
	if err != nil || enabled || secret == "" {
		writeErr(w, 400, "önce 2FA kurulumunu başlatın")
		return
	}
	step, ok := totp.Verify(secret, b.Code, time.Now().Unix(), 0)
	if !ok {
		att.fail()
		writeErr(w, 400, "kod hatalı: uygulamadaki 6 haneli kodu girin")
		return
	}
	plain, hashes := newRecoveryCodes()
	if err := s.st.EnableTOTP(u.ID, step, hashes); err != nil {
		writeErr(w, 500, "hata")
		return
	}
	s.auditAs(r, u.Username, "2fa.enable", "")
	writeJSON(w, 200, map[string]any{"recovery_codes": plain})
}

func (s *Server) twoFADisable(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	ip := s.clientIP(r)
	att, ok := s.reserve(ip, rateUserKey(u.Username)) // denetim + kayıt tek kilitte (kod/parola tahmini)
	if !ok {
		writeErr(w, 429, "çok fazla deneme")
		return
	}
	defer att.ok()
	var b codeReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if !u.TOTPEnabled {
		writeErr(w, 400, "2FA zaten kapalı")
		return
	}
	if !s.passwordOK(u, b.Password) || !s.checkSecondFactor(u, b.Code) {
		att.fail()
		writeErr(w, 401, "parola veya kod hatalı")
		return
	}
	_ = s.st.DisableTOTP(u.ID)
	s.auditAs(r, u.Username, "2fa.disable", "")
	writeJSON(w, 200, map[string]string{"status": "disabled"})
}

type pwReq struct {
	Current string `json:"current"`
	New     string `json:"new"`
	Code    string `json:"code,omitempty"`
}

// changePassword needs the current password (and 2FA code), then ends every other session.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	ip := s.clientIP(r)
	att, ok := s.reserve(ip, rateUserKey(u.Username)) // denetim + kayıt tek kilitte (kod/parola tahmini)
	if !ok {
		writeErr(w, 429, "çok fazla deneme")
		return
	}
	defer att.ok()
	var b pwReq
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if msg := passwordProblem(b.New); msg != "" {
		writeErr(w, 400, "yeni "+msg)
		return
	}
	if !s.passwordOK(u, b.Current) || (u.TOTPEnabled && !s.checkSecondFactor(u, b.Code)) {
		att.fail()
		writeErr(w, 401, "mevcut parola veya kod hatalı")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(b.New), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "hata")
		return
	}
	if err := s.st.SetPassword(u.ID, string(hash)); err != nil {
		writeErr(w, 500, "hata")
		return
	}
	_ = s.st.DeleteUserSessions(u.ID)
	if err := s.startSession(w, r, u); err != nil {
		writeErr(w, 500, "oturum açılamadı")
		return
	}
	s.auditAs(r, u.Username, "password.change", ip)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
