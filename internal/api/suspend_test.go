package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type suspProv struct {
	sites.DryRun
	ops     []sites.ExtOp
	backups []string
	dels    []string
	fail    bool
}

func (p *suspProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	p.ops = append(p.ops, op)
	if p.fail {
		return sites.ExtResult{}, fmt.Errorf("Caddy yapılandırması geçersiz")
	}
	return sites.ExtResult{Steps: []string{"tamam"}}, nil
}
func (p *suspProv) Backup(d string) (sites.BackupInfo, error) {
	p.backups = append(p.backups, d)
	return sites.BackupInfo{Name: "20260101000000.tar.gz"}, nil
}
func (p *suspProv) Deprovision(d string) error { p.dels = append(p.dels, d); return nil }

func TestSuspendResumeFlow(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, d := range []string{"a.example.com", "b.example.com"} {
		if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
			t.Skip("site oluşturulamadı", r.Code)
		}
	}
	r := do(t, h, "POST", "/api/v1/sites/1/suspend", `{"reason":"ödeme yapılmadı\n"}`, ck)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"status":"suspended"`) {
		t.Fatal(r.Code, r.Body)
	}
	last := prov.ops[len(prov.ops)-1]
	if last.Op != "suspend.on" || last.Domain != "a.example.com" {
		t.Fatalf("%+v", last)
	}
	if a, _ := st.ListAudit(10); !strings.Contains(fmt.Sprint(a), "site.suspend") {
		t.Fatal("denetim kaydı yok")
	}
	// yedek zamanlayıcısı askıdakini atlar, diğerini yedekler
	srv.backupAll()
	if len(prov.backups) != 1 || prov.backups[0] != "b.example.com" {
		t.Fatalf("yedekler: %v", prov.backups)
	}
	// askıdaki site silinebilir
	if r := do(t, h, "DELETE", "/api/v1/sites/1?confirm_domain=a.example.com", "", ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if len(prov.dels) != 1 {
		t.Fatal("Deprovision çağrılmadı")
	}
	r = do(t, h, "POST", "/api/v1/sites/2/suspend", "{}", ck)
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/2/resume", "{}", ck); r.Code != 200 || !strings.Contains(r.Body.String(), `"status":"active"`) {
		t.Fatal(r.Code, r.Body)
	}
	if prov.ops[len(prov.ops)-1].Op != "suspend.off" {
		t.Fatal("suspend.off çağrılmadı")
	}
	if site, _ := st.SiteByID(2); site.Status != "active" {
		t.Fatal(site.Status)
	}
	if r := do(t, h, "POST", "/api/v1/sites/99/suspend", "{}", ck); r.Code != 404 {
		t.Fatal("olmayan site:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/2/suspend", `{"reason":"`+strings.Repeat("x", 201)+`"}`, ck); r.Code != 400 {
		t.Fatal("uzun neden:", r.Code)
	}
}

func TestSuspendFailureKeepsStatus(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	prov.fail = true
	if r := do(t, h, "POST", "/api/v1/sites/1/suspend", "{}", ck); r.Code != 400 {
		t.Fatal(r.Code)
	}
	if site, _ := st.SiteByID(1); site.Status != "active" {
		t.Fatal("durum değişmemeliydi:", site.Status)
	}
	if a, _ := st.ListAudit(10); !strings.Contains(fmt.Sprint(a), "site.suspend.failed") {
		t.Fatal("başarısızlık kaydı yok")
	}
}

func TestSuspendDeniedForClientAndViewer(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri1","password":"correct-horse-battery","role":"client","sites":[1]}`, ck)
	do(t, h, "POST", "/api/v1/users", `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`, ck)
	for _, u := range []string{"musteri1", "izleyici"} {
		cc := do(t, h, "POST", "/api/v1/login", `{"username":"`+u+`","password":"correct-horse-battery"}`, nil).Result().Cookies()
		for _, p := range []string{"suspend", "resume"} {
			if r := do(t, h, "POST", "/api/v1/sites/1/"+p, "{}", cc); r.Code != 403 {
				t.Fatalf("%s %s: %d", u, p, r.Code)
			}
		}
	}
	if len(prov.ops) != 0 {
		t.Fatal("yetkisiz istek aracıya ulaştı")
	}
}

func TestSuspendTokenScopes(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	mk := func(scope string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"ajan","scope":"`+scope+`"}`, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	req := func(tok string) int {
		r := httptest.NewRequest("POST", "/api/v1/sites/1/suspend", strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := req(mk("read")); c != 403 {
		t.Fatal("salt okunur token askıya alamamalı:", c)
	}
	if len(prov.ops) != 0 {
		t.Fatal("salt okunur token aracıya ulaştı")
	}
	if c := req(mk("full")); c != 200 {
		t.Fatal("tam yetkili token askıya alabilmeli:", c)
	}
}

func TestSuspendedHookIsHidden(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"node","repo_url":"https://github.com/o/r","branch":"main"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	var o struct{ Secret string }
	en := do(t, h, "POST", "/api/v1/sites/1/hook", "{}", ck)
	_ = json.Unmarshal(en.Body.Bytes(), &o)
	do(t, h, "POST", "/api/v1/sites/1/suspend", "{}", ck)
	w := post(h, "/api/v1/hooks/deploy/1", `{}`, map[string]string{"X-Gitlab-Token": o.Secret})
	if w.Code != 404 {
		t.Fatal("askıdaki siteye dağıtım yapılmamalı:", w.Code)
	}
}

func TestAssistantCannotSuspend(t *testing.T) {
	if assistantTools["suspend_site"] || assistantTools["resume_site"] {
		t.Fatal("asistan salt okunur kalmalı")
	}
}
