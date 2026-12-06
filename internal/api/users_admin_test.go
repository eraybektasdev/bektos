package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type uaEnv struct {
	t   *testing.T
	st  *store.Store
	h   http.Handler
	adm []*http.Cookie
}

func newUAEnv(t *testing.T) *uaEnv {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(st, sites.DryRun{}).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	return &uaEnv{t: t, st: st, h: h, adm: adm}
}

func (e *uaEnv) uid(name string) int64 {
	e.t.Helper()
	u, err := e.st.UserByName(name)
	if err != nil {
		e.t.Fatalf("kullanıcı %s: %v", name, err)
	}
	return u.ID
}

func (e *uaEnv) mk(name, role string) {
	e.t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":"uzun-bir-parola-1","role":%q}`, name, role)
	if rr := do(e.t, e.h, "POST", "/api/v1/users", body, e.adm); rr.Code != 201 {
		e.t.Fatalf("%s oluşturulamadı: %d %s", name, rr.Code, rr.Body)
	}
}

func (e *uaEnv) login(name, pw string) (*http.Cookie, int, string) {
	rr := do(e.t, e.h, "POST", "/api/v1/login", fmt.Sprintf(`{"username":%q,"password":%q}`, name, pw), nil)
	for _, c := range rr.Result().Cookies() {
		if c.Name == cookieName && c.Value != "" {
			return c, rr.Code, rr.Body.String()
		}
	}
	return nil, rr.Code, rr.Body.String()
}

func (e *uaEnv) mustLogin(name string) []*http.Cookie {
	e.t.Helper()
	c, code, body := e.login(name, "uzun-bir-parola-1")
	if c == nil {
		e.t.Fatalf("giriş %s: %d %s", name, code, body)
	}
	return []*http.Cookie{c}
}

func (e *uaEnv) code(ck []*http.Cookie, m, p, body string) int {
	return do(e.t, e.h, m, p, body, ck).Code
}

func decodeInto(t *testing.T, rr interface{ String() string }, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(rr.String()), v); err != nil {
		t.Fatalf("%v: %s", err, rr.String())
	}
}

func TestUserUpdateAndGuards(t *testing.T) {
	e := newUAEnv(t)
	e.mk("ayse", "viewer")
	e.mk("ali", "admin")
	a, adminID := e.uid("ayse"), e.uid("admin")
	pa := fmt.Sprintf("/api/v1/users/%d", a)

	// doğrulama
	for _, c := range []struct{ body string }{
		{`{}`}, {`{"email":"x"}`}, {`{"email":"a@b"}`}, {`{"role":"root"}`}, {`{"password":"kisa"}`},
		{`{"unknown":1}`}, {`{"email":"` + strings.Repeat("a", 300) + `@example.com"}`},
	} {
		if rr := do(t, e.h, "PATCH", pa, c.body, e.adm); rr.Code != 400 {
			t.Errorf("%s: %d (400 beklenir)", c.body, rr.Code)
		}
	}
	if c := e.code(e.adm, "PATCH", "/api/v1/users/99999", `{"email":"a@example.com"}`); c != 404 {
		t.Fatalf("olmayan kullanıcı: %d", c)
	}
	if c := e.code(e.adm, "PATCH", "/api/v1/users/abc", `{"email":"a@example.com"}`); c != 400 {
		t.Fatalf("geçersiz id: %d", c)
	}

	// e-posta + rol tek istekte
	rr := do(t, e.h, "PATCH", pa, `{"email":"Ayse@Example.com","role":"admin"}`, e.adm)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"email":"Ayse@Example.com"`) || !strings.Contains(rr.Body.String(), `"role":"admin"`) || strings.Contains(rr.Body.String(), "password") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// benzersizlik büyük/küçük harf duyarsız; başka hesap alamaz
	if c := e.code(e.adm, "PATCH", fmt.Sprintf("/api/v1/users/%d", e.uid("ali")), `{"email":"ayse@example.com"}`); c != 409 {
		t.Fatalf("yinelenen e-posta: %d", c)
	}
	if rr := do(t, e.h, "POST", "/api/v1/users", `{"username":"veli","password":"uzun-bir-parola-1","role":"viewer","email":"AYSE@example.com"}`, e.adm); rr.Code != 409 {
		t.Fatalf("oluştururken yinelenen e-posta: %d %s", rr.Code, rr.Body)
	}
	if _, err := e.st.UserByName("veli"); err == nil {
		t.Fatal("409 sonrası yarım hesap kaldı")
	}
	// aynı kişi kendi e-postasını aynen yazabilir; silebilir
	if c := e.code(e.adm, "PATCH", pa, `{"email":"ayse@example.com"}`); c != 200 {
		t.Fatalf("aynı e-posta: %d", c)
	}
	if c := e.code(e.adm, "PATCH", pa, `{"email":""}`); c != 200 {
		t.Fatalf("e-posta silme: %d", c)
	}
	if u, _ := e.st.UserByID(a); u.Email != "" {
		t.Fatal("e-posta silinmedi")
	}

	// parola sıfırlama: eski oturumlar kapanır, yeni parola geçer, eski geçmez
	old := e.mustLogin("ayse")
	if e.code(old, "GET", "/api/v1/me", "") != 200 {
		t.Fatal("oturum çalışmalı")
	}
	if c := e.code(e.adm, "PATCH", pa, `{"password":"yepyeni-parola-22"}`); c != 200 {
		t.Fatalf("parola sıfırlama: %d", c)
	}
	if e.code(old, "GET", "/api/v1/me", "") != 401 {
		t.Fatal("parola sıfırlanınca eski oturum sürüyor")
	}
	if c, _, _ := e.login("ayse", "uzun-bir-parola-1"); c != nil {
		t.Fatal("eski parola hâlâ geçiyor")
	}
	if c, _, _ := e.login("ayse", "yepyeni-parola-22"); c == nil {
		t.Fatal("yeni parola geçmiyor")
	}

	// kendini kilitleme yok: rol, parola, askı
	self := fmt.Sprintf("/api/v1/users/%d", adminID)
	if c := e.code(e.adm, "PATCH", self, `{"role":"viewer"}`); c != 400 {
		t.Fatalf("kendi rolünü düşürme: %d", c)
	}
	if c := e.code(e.adm, "PATCH", self, `{"password":"yepyeni-parola-22"}`); c != 400 {
		t.Fatalf("kendi parolasını panelden değiştirme: %d", c)
	}
	if c := e.code(e.adm, "POST", self+"/suspend", `{}`); c != 400 {
		t.Fatalf("kendini askıya alma: %d", c)
	}
	if c := e.code(e.adm, "PATCH", self, `{"role":"admin","email":"admin@example.com"}`); c != 200 {
		t.Fatalf("aynı rol + e-posta serbest olmalı: %d", c)
	}
	if u, _ := e.st.UserByID(adminID); u.Role != "admin" || u.Email != "admin@example.com" {
		t.Fatalf("%+v", u)
	}
	// reddedilen işlemler denetim kaydında .failed olarak görünür; parola hiçbir kayıtta yok
	l, _ := e.st.ListAudit(200)
	var failed, updated bool
	for _, x := range l {
		failed = failed || x.Action == "user.update.failed" || x.Action == "user.suspend.failed"
		updated = updated || x.Action == "user.update"
		if strings.Contains(x.Detail, "yepyeni") || strings.Contains(x.Detail, "uzun-bir") {
			t.Fatalf("parola denetim kaydına sızdı: %+v", x)
		}
	}
	if !failed || !updated {
		t.Fatalf("denetim kaydı eksik: failed=%v updated=%v", failed, updated)
	}
}

func TestRoleChangeFromClientClearsAssignments(t *testing.T) {
	e := newUAEnv(t)
	site, _ := e.st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	if rr := do(t, e.h, "POST", "/api/v1/users", fmt.Sprintf(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[%d]}`, site.ID), e.adm); rr.Code != 201 {
		t.Fatal(rr.Body)
	}
	id := e.uid("musteri")
	pk, _ := e.st.CreatePackage(store.Package{Name: "mini", MaxSites: 3})
	_ = e.st.SetUserPackage(id, pk.ID)
	cli := e.mustLogin("musteri")
	if e.code(cli, "GET", fmt.Sprintf("/api/v1/sites/%d/backups", site.ID), "") == 403 {
		t.Fatal("müşteri kendi sitesine erişmeli")
	}
	if c := e.code(e.adm, "PATCH", fmt.Sprintf("/api/v1/users/%d", id), `{"role":"viewer"}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if own, _ := e.st.UserSites(id); len(own) != 0 || e.st.UserPackageID(id) != 0 {
		t.Fatalf("müşteri olmaktan çıkınca atama/paket kalmamalı: %v %d", own, e.st.UserPackageID(id))
	}
	// geri müşteri yapılınca eski erişim kendiliğinden geri gelmez
	if c := e.code(e.adm, "PATCH", fmt.Sprintf("/api/v1/users/%d", id), `{"role":"client"}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if e.code(cli, "GET", fmt.Sprintf("/api/v1/sites/%d/backups", site.ID), "") != 403 {
		t.Fatal("eski site ataması sessizce geri geldi")
	}
}

func TestSuspendResumeUser(t *testing.T) {
	e := newUAEnv(t)
	e.mk("ayse", "viewer")
	e.mk("musteri", "client")
	a := e.uid("ayse")
	cli := e.mustLogin("musteri")
	view := e.mustLogin("ayse")
	pa := fmt.Sprintf("/api/v1/users/%d", a)

	if e.code(view, "POST", pa+"/suspend", `{}`) != 403 || e.code(cli, "POST", pa+"/suspend", `{}`) != 403 {
		t.Fatal("yönetici dışı askıya alamaz")
	}
	if c := e.code(e.adm, "POST", pa+"/suspend", `{"reason":"`+strings.Repeat("x", 201)+`"}`); c != 400 {
		t.Fatalf("uzun neden: %d", c)
	}
	rr := do(t, e.h, "POST", pa+"/suspend", `{"reason":"ödeme\nbekleniyor"}`, e.adm)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"disabled":true`) || strings.Contains(rr.Body.String(), `\n`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if e.code(view, "GET", "/api/v1/me", "") != 401 {
		t.Fatal("askıdaki hesabın açık oturumu sürüyor")
	}
	c, code, body := e.login("ayse", "uzun-bir-parola-1")
	if c != nil || code != 403 || !strings.Contains(body, `"disabled":true`) {
		t.Fatalf("askıdaki hesap girememeli: %d %s", code, body)
	}
	// yanlış parola nedeni açıklamaz (hesap varlığı sızmaz)
	if _, code, body := e.login("ayse", "yanlis-parola-xx"); code != 401 || strings.Contains(body, "askı") {
		t.Fatalf("yanlış parola: %d %s", code, body)
	}
	// askıdaki müşteri adına oturum açılamaz
	cid := e.uid("musteri")
	if c := e.code(e.adm, "POST", fmt.Sprintf("/api/v1/users/%d/suspend", cid), `{}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if c := e.code(e.adm, "POST", fmt.Sprintf("/api/v1/users/%d/impersonate", cid), `{}`); c != 400 {
		t.Fatalf("askıdaki hesap adına giriş: %d", c)
	}
	// tekrar askıya almak zararsız (idempotent), kayıt şişmez
	n0, _, _ := e.st.QueryAudit(store.AuditFilter{Action: "user.suspend"})
	if c := e.code(e.adm, "POST", pa+"/suspend", `{}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if n1, _, _ := e.st.QueryAudit(store.AuditFilter{Action: "user.suspend"}); len(n1) != len(n0) {
		t.Fatal("tekrarlı askı yeni kayıt üretmemeli")
	}
	// giriş geçmişinde "disabled" nedeni
	lg, _, _ := e.st.QueryLogins(store.LoginFilter{UserID: a, Username: "ayse", Status: "failed"})
	var sawDisabled bool
	for _, l := range lg {
		sawDisabled = sawDisabled || l.Reason == "disabled"
	}
	if !sawDisabled {
		t.Fatalf("disabled nedeni yok: %+v", lg)
	}
	// aç: giriş yeniden çalışır, askı bilgisi temizlenir
	rr = do(t, e.h, "POST", pa+"/resume", `{}`, e.adm)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "disabled") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if c, _, _ := e.login("ayse", "uzun-bir-parola-1"); c == nil {
		t.Fatal("açılan hesap giremiyor")
	}
	// denetim
	for _, act := range []string{"user.suspend", "user.resume"} {
		if l, _, _ := e.st.QueryAudit(store.AuditFilter{Action: act}); len(l) == 0 {
			t.Errorf("%s denetim kaydı yok", act)
		}
	}
	// oturumsuz çağrılamaz
	if c := e.code(nil, "GET", "/api/v1/logins", ""); c != 401 {
		t.Fatalf("%d", c)
	}
}

func TestLastAdminCannotBeLocked(t *testing.T) {
	e := newUAEnv(t)
	e.mk("ali", "admin")
	ali := e.mustLogin("ali")
	a, b := e.uid("admin"), e.uid("ali")
	// iki yönetici aynı anda birbirini düşürmeye çalışır: en az biri aktif yönetici kalmalı
	for i := 0; i < 15; i++ {
		_ = e.st.SetUserRole(a, "admin")
		_ = e.st.SetUserRole(b, "admin")
		_ = e.st.SetUserDisabled(a, false, "")
		_ = e.st.SetUserDisabled(b, false, "")
		var wg sync.WaitGroup
		wg.Add(2)
		act := []string{"suspend", "suspend"}
		if i%2 == 1 {
			act = []string{"role", "role"}
		}
		fire := func(ck []*http.Cookie, target int64, how string) {
			defer wg.Done()
			if how == "suspend" {
				e.code(ck, "POST", fmt.Sprintf("/api/v1/users/%d/suspend", target), `{}`)
			} else {
				e.code(ck, "PATCH", fmt.Sprintf("/api/v1/users/%d", target), `{"role":"viewer"}`)
			}
		}
		go fire(e.adm, b, act[0])
		go fire(ali, a, act[1])
		wg.Wait()
		n := 0
		for _, id := range []int64{a, b} {
			u, _ := e.st.UserByID(id)
			if u.Role == "admin" && !u.Disabled {
				n++
			}
		}
		if n < 1 {
			t.Fatalf("tur %d (%v): aktif yönetici kalmadı", i, act)
		}
		// oturumlar askıda silinmiş olabilir: yeniden aç
		ali = e.mustLoginAfterReset("ali")
		e.adm = e.mustLoginAfterReset("admin")
	}
}

// mustLoginAfterReset: testin sıfırladığı hesabı yönetici olarak açar ve doğrudan yeni bir oturum üretir (bcrypt beklemeden).
func (e *uaEnv) mustLoginAfterReset(name string) []*http.Cookie {
	e.t.Helper()
	id := e.uid(name)
	_ = e.st.SetUserRole(id, "admin")
	_ = e.st.SetUserDisabled(id, false, "")
	tok := newToken()
	if err := e.st.CreateSession(hashToken(tok), id, sessionTTL); err != nil {
		e.t.Fatal(err)
	}
	return []*http.Cookie{{Name: cookieName, Value: tok}}
}

func TestDeleteGuardsCountActiveAdmins(t *testing.T) {
	e := newUAEnv(t)
	e.mk("ali", "admin")
	b := e.uid("ali")
	// askıdaki yönetici silinebilir (aktif yönetici sayısı etkilenmez)
	if c := e.code(e.adm, "POST", fmt.Sprintf("/api/v1/users/%d/suspend", b), `{}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if c := e.code(e.adm, "DELETE", fmt.Sprintf("/api/v1/users/%d", b), ""); c != 200 {
		t.Fatalf("askıdaki yönetici silinemedi: %d", c)
	}
	if n, _ := e.st.CountActiveRoleExcept("admin", 0); n != 1 {
		t.Fatalf("aktif yönetici: %d", n)
	}
	if c := e.code(e.adm, "DELETE", fmt.Sprintf("/api/v1/users/%d", e.uid("admin")), ""); c != 400 {
		t.Fatalf("kendini silme: %d", c)
	}
}

func TestSessionsListAndRevoke(t *testing.T) {
	e := newUAEnv(t)
	e.mk("ayse", "viewer")
	a := e.uid("ayse")
	s1, s2 := e.mustLogin("ayse"), e.mustLogin("ayse")
	pa := fmt.Sprintf("/api/v1/users/%d", a)

	var l []store.Session
	rr := do(t, e.h, "GET", pa+"/sessions", "", e.adm)
	decodeInto(t, rr.Body, &l)
	if rr.Code != 200 || len(l) != 2 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	for _, x := range l {
		if len(x.ID) != 16 || x.IP == "" || x.Current || x.CreatedAt.IsZero() || strings.Contains(rr.Body.String(), s1[0].Value) {
			t.Fatalf("oturum alanları: %+v", x)
		}
	}
	// kullanıcı listesinde açık oturum sayısı
	if rr := do(t, e.h, "GET", "/api/v1/users", "", e.adm); !strings.Contains(rr.Body.String(), `"sessions":2`) {
		t.Fatalf("oturum sayısı: %s", rr.Body)
	}
	// yönetici dışı göremez; geçersiz kimlik 400; bilinmeyen 404
	if e.code(s1, "GET", pa+"/sessions", "") != 403 {
		t.Fatal("izleyici başkasının oturumlarını görmemeli")
	}
	if c := e.code(e.adm, "DELETE", pa+"/sessions/zz", ""); c != 400 {
		t.Fatalf("%d", c)
	}
	if c := e.code(e.adm, "DELETE", pa+"/sessions/0123456789abcdef", ""); c != 404 {
		t.Fatalf("%d", c)
	}
	// tek oturumu sonlandır
	sid := store.SessionID(hashToken(s1[0].Value))
	if c := e.code(e.adm, "DELETE", pa+"/sessions/"+sid, ""); c != 200 {
		t.Fatalf("%d", c)
	}
	if e.code(s1, "GET", "/api/v1/me", "") != 401 || e.code(s2, "GET", "/api/v1/me", "") != 200 {
		t.Fatal("yalnızca seçilen oturum kapanmalı")
	}
	// hepsi
	rr = do(t, e.h, "DELETE", pa+"/sessions", "", e.adm)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"revoked":1`) || e.code(s2, "GET", "/api/v1/me", "") != 401 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if l, _ := e.st.ListSessions(a, ""); len(l) != 0 {
		t.Fatal("oturum kaldı")
	}
	for _, act := range []string{"user.session.revoke", "user.sessions.revoke"} {
		if x, _, _ := e.st.QueryAudit(store.AuditFilter{Action: act}); len(x) == 0 {
			t.Errorf("%s denetim kaydı yok", act)
		}
	}

	// kendi oturumlarım: geçerli işaretli, diğerleri kapatılabilir, geçerli olan kapatılamaz
	o1, o2 := e.mustLogin("ayse"), e.mustLogin("ayse")
	rr = do(t, e.h, "GET", "/api/v1/me/sessions", "", o1)
	l = nil
	decodeInto(t, rr.Body, &l)
	cur := 0
	for _, x := range l {
		if x.Current {
			cur++
			if x.ID != store.SessionID(hashToken(o1[0].Value)) {
				t.Fatal("yanlış oturum işaretli")
			}
		}
	}
	if rr.Code != 200 || len(l) != 2 || cur != 1 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if c := e.code(o1, "DELETE", "/api/v1/me/sessions/"+store.SessionID(hashToken(o1[0].Value)), ""); c != 400 {
		t.Fatalf("geçerli oturumu kapatma: %d", c)
	}
	if c := e.code(o1, "DELETE", "/api/v1/me/sessions/"+store.SessionID(hashToken(o2[0].Value)), ""); c != 200 || e.code(o2, "GET", "/api/v1/me", "") != 401 {
		t.Fatalf("diğer oturum: %d", c)
	}
	o3 := e.mustLogin("ayse")
	rr = do(t, e.h, "DELETE", "/api/v1/me/sessions", "", o1)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"revoked":1`) || e.code(o3, "GET", "/api/v1/me", "") != 401 || e.code(o1, "GET", "/api/v1/me", "") != 200 {
		t.Fatalf("diğer cihazlar: %d %s", rr.Code, rr.Body)
	}
	// başkasının oturumunu /me altından kapatamazsın
	adminSid := store.SessionID(hashToken(e.adm[0].Value))
	if c := e.code(o1, "DELETE", "/api/v1/me/sessions/"+adminSid, ""); c != 404 || e.code(e.adm, "GET", "/api/v1/me", "") != 200 {
		t.Fatalf("başkasının oturumu: %d", c)
	}
	// yönetici kendi hesabında 'tümünü kapat' geçerli oturumunu korur
	rr = do(t, e.h, "DELETE", fmt.Sprintf("/api/v1/users/%d/sessions", e.uid("admin")), "", e.adm)
	if rr.Code != 200 || e.code(e.adm, "GET", "/api/v1/me", "") != 200 {
		t.Fatalf("yönetici kendi oturumunu düşürdü: %d %s", rr.Code, rr.Body)
	}
}

func TestLoginHistory(t *testing.T) {
	e := newUAEnv(t)
	e.mk("ayse", "viewer")
	e.mk("musteri", "client")
	a := e.uid("ayse")
	e.login("ayse", "yanlis-parola-xx")
	e.login("hayali-kullanici", "yanlis-parola-xx")
	e.mustLogin("ayse")
	pa := fmt.Sprintf("/api/v1/users/%d/logins", a)

	var out struct {
		Items []store.Login `json:"items"`
		Total int           `json:"total"`
		Pages int           `json:"pages"`
	}
	rr := do(t, e.h, "GET", pa, "", e.adm)
	decodeInto(t, rr.Body, &out)
	if rr.Code != 200 || out.Total != 2 || len(out.Items) != 2 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if !out.Items[0].OK || out.Items[1].OK || out.Items[1].Reason != "bad_password" || out.Items[0].IP == "" || out.Items[0].At.IsZero() {
		t.Fatalf("yeniden eskiye, zaman/IP/başarı alanları: %+v", out.Items)
	}
	// süzgeçler
	rr = do(t, e.h, "GET", pa+"?status=failed", "", e.adm)
	out.Items = nil
	decodeInto(t, rr.Body, &out)
	if out.Total != 1 || out.Items[0].OK {
		t.Fatalf("%s", rr.Body)
	}
	rr = do(t, e.h, "GET", pa+"?ip=192.0.2.1&per_page=1", "", e.adm)
	decodeInto(t, rr.Body, &out)
	if out.Total != 2 || out.Pages != 2 || len(out.Items) != 1 {
		t.Fatalf("%s", rr.Body)
	}
	for _, q := range []string{"status=x", "ip=1.2.3", "page=0", "per_page=201", "per_page=abc"} {
		if c := e.code(e.adm, "GET", pa+"?"+q, ""); c != 400 {
			t.Errorf("%s: %d", q, c)
		}
	}
	// tüm kullanıcılar: bilinmeyen kullanıcı adı da görünür; denetim kaydına sahte aktör girmez
	rr = do(t, e.h, "GET", "/api/v1/logins?username=HAYALI-kullanici", "", e.adm)
	out.Items = nil
	decodeInto(t, rr.Body, &out)
	if rr.Code != 200 || out.Total != 1 || out.Items[0].Reason != "unknown_user" || out.Items[0].UserID != 0 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	al, _ := e.st.ListAudit(500)
	for _, x := range al {
		if x.Actor == "hayali-kullanici" {
			t.Fatal("bilinmeyen kullanıcı adı denetim aktörü olmamalı")
		}
	}
	// son giriş zamanı kullanıcı listesinde
	if rr := do(t, e.h, "GET", "/api/v1/users", "", e.adm); !strings.Contains(rr.Body.String(), `"last_login"`) {
		t.Fatalf("last_login yok: %s", rr.Body)
	}
	// kullanıcı adı denetim karakteri içeremez: kayıtta temizlenir ve kısaltılır
	e.login("x\ny"+strings.Repeat("z", 200), "yanlis-parola-xx")
	l, _, _ := e.st.QueryLogins(store.LoginFilter{Status: "failed", Limit: 1})
	if len(l) != 1 || strings.ContainsAny(l[0].Username, "\r\n") || len(l[0].Username) > 64 {
		t.Fatalf("kullanıcı adı temizlenmeli: %q", l[0].Username)
	}

	// yetki: yönetici dışı yönetici uçlarını göremez; herkes kendi geçmişini görür; token kullanamaz
	view, cli := e.mustLogin("ayse"), e.mustLogin("musteri")
	for _, ck := range [][]*http.Cookie{view, cli} {
		for _, p := range []string{pa, "/api/v1/logins", "/api/v1/users/1/sessions"} {
			if c := e.code(ck, "GET", p, ""); c != 403 {
				t.Errorf("%s: %d (403 beklenir)", p, c)
			}
		}
		for _, p := range []string{"/api/v1/me/logins", "/api/v1/me/sessions"} {
			if c := e.code(ck, "GET", p, ""); c != 200 {
				t.Errorf("%s: %d (200 beklenir)", p, c)
			}
		}
	}
	rr = do(t, e.h, "GET", "/api/v1/me/logins", "", cli)
	out.Items = nil
	decodeInto(t, rr.Body, &out)
	for _, x := range out.Items {
		if x.Username != "musteri" {
			t.Fatalf("başkasının girişi sızdı: %+v", x)
		}
	}
	tk := do(t, e.h, "POST", "/api/v1/tokens", `{"name":"tt","scope":"full"}`, e.adm)
	var tr struct {
		Token string `json:"token"`
	}
	decodeInto(t, tk.Body, &tr)
	for _, p := range []string{"/api/v1/logins", "/api/v1/me/sessions", pa} {
		req := newBearer(t, e.h, "GET", p, tr.Token)
		if req != 403 {
			t.Errorf("token ile %s: %d (403 beklenir)", p, req)
		}
	}
}

func TestUserOpenAPIRoutes(t *testing.T) {
	e := newUAEnv(t)
	rr := do(t, e.h, "GET", "/api/v1/openapi.json", "", nil)
	for _, p := range []string{`"/api/v1/users/{uid}"`, `"/api/v1/users/{uid}/suspend"`, `"/api/v1/users/{uid}/resume"`, `"/api/v1/users/{uid}/sessions"`,
		`"/api/v1/users/{uid}/sessions/{sid}"`, `"/api/v1/users/{uid}/logins"`, `"/api/v1/logins"`, `"/api/v1/me/sessions"`, `"/api/v1/me/logins"`} {
		if !strings.Contains(rr.Body.String(), p) {
			t.Errorf("%s şemada yok", p)
		}
	}
}

// newBearer: token ile istek atar, durum kodunu döndürür.
func newBearer(t *testing.T, h http.Handler, method, path, token string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr.Code
}
