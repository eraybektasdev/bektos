package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/store"
)

func TestPackagesAndImpersonation(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &extProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, bad := range []string{`{"name":"x"}`, `{"name":"Mini","php_workers":500}`, `{"name":"Mini","max_sites":-1}`} {
		if r := do(t, h, "POST", "/api/v1/packages", bad, ck); r.Code != 400 {
			t.Fatalf("%s: %d", bad, r.Code)
		}
	}
	if r := do(t, h, "POST", "/api/v1/packages", `{"name":"Mini","max_sites":1,"php_workers":4,"db_connections":20}`, ck); r.Code != 201 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/packages", `{"name":"Mini"}`, ck); r.Code != 409 {
		t.Fatal("aynı ad:", r.Code)
	}
	pk, _ := st.ListPackages()
	s1, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	s2, _ := st.CreateSite("b.example.com", "wordpress", "active", 0, "", "")
	cu := do(t, h, "POST", "/api/v1/users", `{"username":"musteri","password":"uzun-bir-parola-1","role":"client"}`, ck)
	if cu.Code != 201 {
		t.Fatal(cu.Code, cu.Body)
	}
	uid := "2"
	// package with max_sites=1: a second site is refused, the first one gets the limits
	if r := do(t, h, "PUT", "/api/v1/users/"+uid+"/package", `{"package_id":`+itoa(pk[0].ID)+`}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "PUT", "/api/v1/users/"+uid+"/sites", `{"sites":[`+itoa(s1.ID)+`,`+itoa(s2.ID)+`]}`, ck); r.Code != 400 {
		t.Fatalf("paket sınırı aşıldı: %d", r.Code)
	}
	prov.ops = nil
	if r := do(t, h, "PUT", "/api/v1/users/"+uid+"/sites", `{"sites":[`+itoa(s1.ID)+`]}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if len(prov.ops) != 1 || prov.ops[0].Op != "limits.set" || prov.ops[0].Num["max_children"] != 4 || prov.ops[0].Num["db_connections"] != 20 || prov.ops[0].Domain != "a.example.com" {
		t.Fatalf("limitler uygulanmadı: %+v", prov.ops)
	}
	if r := do(t, h, "DELETE", "/api/v1/packages/"+itoa(pk[0].ID), "", ck); r.Code != 409 {
		t.Fatal("kullanılan paket silinmemeli:", r.Code)
	}
	if l := do(t, h, "GET", "/api/v1/users", "", ck); !strings.Contains(l.Body.String(), `"package_id":`+itoa(pk[0].ID)) {
		t.Fatal(l.Body)
	}

	// impersonation
	ir := do(t, h, "POST", "/api/v1/users/"+uid+"/impersonate", `{}`, ck)
	if ir.Code != 200 {
		t.Fatal(ir.Code, ir.Body)
	}
	var cc, back *struct{ n, v string }
	for _, c := range ir.Result().Cookies() {
		switch c.Name {
		case cookieName:
			cc = &struct{ n, v string }{c.Name, c.Value}
		case adminBackCookie:
			back = &struct{ n, v string }{c.Name, c.Value}
		}
	}
	if cc == nil || back == nil {
		t.Fatal("çerezler eksik")
	}
	req := func(method, path string, ck ...*struct{ n, v string }) int {
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		for _, c := range ck {
			r.AddCookie(&http.Cookie{Name: c.n, Value: c.v})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := req("GET", "/api/v1/users", cc, back); c != 403 {
		t.Fatalf("müşteri kullanıcı listesini görmemeli: %d", c)
	}
	if c := req("POST", "/api/v1/users/1/impersonate", cc, back); c != 403 {
		t.Fatalf("müşteri başkası adına geçemez: %d", c)
	}
	if c := req("POST", "/api/v1/impersonate/stop", cc); c != 400 {
		t.Fatalf("geri dönüş çerezi olmadan dönüş: %d", c)
	}
	forged := &struct{ n, v string }{adminBackCookie, "uydurma"}
	if c := req("POST", "/api/v1/impersonate/stop", cc, forged); c != 400 {
		t.Fatalf("sahte çerez: %d", c)
	}
	sr := httptest.NewRequest("POST", "/api/v1/impersonate/stop", strings.NewReader(`{}`))
	sr.Header.Set("Content-Type", "application/json")
	sr.AddCookie(&http.Cookie{Name: cc.n, Value: cc.v})
	sr.AddCookie(&http.Cookie{Name: back.n, Value: back.v})
	sw := httptest.NewRecorder()
	h.ServeHTTP(sw, sr)
	if sw.Code != 200 {
		t.Fatal(sw.Code, sw.Body)
	}
	if c := req("GET", "/api/v1/users", &struct{ n, v string }{cookieName, back.v}); c != 200 {
		t.Fatalf("yönetici oturumu geri gelmeli: %d", c)
	}
	if c := req("GET", "/api/v1/sites", cc); c != 401 {
		t.Fatalf("müşteri oturumu kapanmalı: %d", c)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestAdminerAPI(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &extProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	_, _ = st.CreateSite("site.example.com", "wordpress", "active", 0, "", "")
	for _, bad := range []string{`{"host":"x"}`, `{"host":"a b.example.com"}`, `{"host":"site.example.com"}`} {
		if r := do(t, h, "POST", "/api/v1/adminer", bad, ck); r.Code < 400 {
			t.Fatalf("%s kabul edildi", bad)
		}
	}
	r := do(t, h, "POST", "/api/v1/adminer", `{"host":"db.example.com"}`, ck)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"password":"`) {
		t.Fatal(r.Code, r.Body)
	}
	op := prov.ops[len(prov.ops)-1]
	if op.Op != "adminer.enable" || op.Str["host"] != "db.example.com" || !strings.HasPrefix(op.Str["hash"], "$2") || strings.Contains(r.Body.String(), op.Str["hash"]) {
		t.Fatalf("%+v", op)
	}
	if r := do(t, h, "POST", "/api/v1/adminer", `{"host":"other.example.com"}`, ck); r.Code != 409 {
		t.Fatal("ikinci host:", r.Code)
	}
	if r := do(t, h, "DELETE", "/api/v1/adminer", "", ck); r.Code != 200 || prov.ops[len(prov.ops)-1].Op != "adminer.disable" {
		t.Fatal(r.Code)
	}
	if v, _ := st.GetSetting(adminerHostKey); v != "" {
		t.Fatal("ayar silinmedi")
	}
}
