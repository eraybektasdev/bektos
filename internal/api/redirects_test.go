package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type redirProv struct {
	sites.DryRun
	ops  []string
	last sites.RedirectOp
	dom  string
	fail bool
	cur  *sites.Maintenance // what "get" reports as the saved maintenance settings
}

func (p *redirProv) Redirects(d string, op sites.RedirectOp) (sites.RedirectResult, error) {
	p.ops = append(p.ops, op.Op)
	p.last, p.dom = op, d
	if p.fail {
		return sites.RedirectResult{}, fmt.Errorf("Caddy yapılandırması geçersiz, değişiklik geri alındı")
	}
	m, _ := sites.NormMaintenance(sites.Maintenance{})
	if p.cur != nil {
		m = *p.cur
	}
	return sites.RedirectResult{Steps: []string{"tamam"}, Config: sites.RedirectConfig{Rules: []sites.RedirectRule{}, Pages: []sites.ErrorPage{}, Maintenance: m}}, nil
}

func redirEnv(t *testing.T) (http.Handler, *redirProv, []*http.Cookie, *store.Store) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &redirProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, d := range []string{"a.example.com", "b.example.com"} {
		if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"static"}`, ck); r.Code >= 300 {
			t.Skip("site oluşturulamadı", r.Code)
		}
	}
	return h, prov, ck, st
}

func TestRedirectEndpointsValidateBeforeAgent(t *testing.T) {
	h, prov, ck, _ := redirEnv(t)
	base := "/api/v1/sites/1/redirects"
	for _, b := range []string{
		`{"from":"eski","to":"/y"}`, `{"from":"/a b","to":"/y"}`, `{"from":"/a","to":"//evil.com"}`, `{"from":"/a","to":"/y","code":307}`,
		`{"from":"/a","to":"/y\n}"}`, `{"from":"/a","to":"https://u:p@x.com/"}`, `{"from":"/a","to":"/{x}"}`, `{"from":"/a","to":"/y","bilinmeyen":1}`, `{}`,
		`{"from":"/a","to":"/","prefix":true,"keep_rest":true}`,
	} {
		if r := do(t, h, "PUT", base+"/rules", b, ck); r.Code != 400 {
			t.Errorf("%s kabul edildi: %d", b, r.Code)
		}
	}
	for _, p := range []string{"/pages/418", "/pages/abc", "/pages/200"} {
		if r := do(t, h, "PUT", base+p, `{"html":"<h1>x</h1>"}`, ck); r.Code != 400 {
			t.Errorf("%s kabul edildi: %d", p, r.Code)
		}
		if r := do(t, h, "DELETE", base+p, "", ck); r.Code != 400 {
			t.Errorf("DELETE %s kabul edildi: %d", p, r.Code)
		}
	}
	for _, b := range []string{`{"html":""}`, `{"html":"   "}`, `{"html":"` + strings.Repeat("x", 64*1024+1) + `"}`, `{"html":"a\u0000b"}`} {
		if r := do(t, h, "PUT", base+"/pages/404", b, ck); r.Code != 400 {
			t.Errorf("sayfa kabul edildi (%d bayt): %d", len(b), r.Code)
		}
	}
	for _, b := range []string{`{"enabled":false,"title":"a{b}"}`, `{"enabled":false,"retry_after":5}`, `{"enabled":false,"allow":["1.2.3.4;x"]}`, `{"enabled":false,"style":"neon"}`} {
		if r := do(t, h, "PUT", base+"/maintenance", b, ck); r.Code != 400 {
			t.Errorf("bakım ayarı kabul edildi: %s %d", b, r.Code)
		}
	}
	if r := do(t, h, "DELETE", base+"/rules?from=/a/../b", "", ck); r.Code != 400 {
		t.Error("kötü yol silme:", r.Code)
	}
	if r := do(t, h, "DELETE", base+"/rules", "", ck); r.Code != 400 {
		t.Error("yolsuz silme:", r.Code)
	}
	if len(prov.ops) != 0 {
		t.Fatalf("geçersiz istek ajana ulaştı: %v", prov.ops)
	}
}

func TestRedirectEndpointsFlowAudit(t *testing.T) {
	h, prov, ck, st := redirEnv(t)
	base := "/api/v1/sites/2/redirects"
	r := do(t, h, "GET", base, "", ck)
	var v redirView
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &v) != nil || len(v.Defaults) != 5 || !strings.Contains(v.Defaults["404"], "404") || prov.dom != "b.example.com" || v.Limits["rules"] != sites.MaxRedirectRules {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := do(t, h, "PUT", base+"/rules", `{"from":"/eski/","to":"/yeni","prefix":true,"keep_rest":true}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if o := prov.last; o.Op != "rule_set" || o.Rule.From != "/eski" || o.Rule.Code != 301 || !o.Rule.KeepRest {
		t.Fatalf("kanonik kural gitmeli: %+v", o.Rule)
	}
	// a rule over the whole site needs the domain typed back
	n := len(prov.ops)
	if r := do(t, h, "PUT", base+"/rules", `{"from":"/","to":"https://baska.example.com","prefix":true}`, ck); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") || len(prov.ops) != n {
		t.Fatalf("onaysız tüm-site kuralı: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "PUT", base+"/rules", `{"from":"/","to":"https://baska.example.com","prefix":true,"confirm_domain":"a.example.com"}`, ck); r.Code != 400 || len(prov.ops) != n {
		t.Fatal("başka sitenin alan adı kabul edilmemeli:", r.Code)
	}
	if r := do(t, h, "PUT", base+"/rules", `{"from":"/","to":"https://baska.example.com","prefix":true,"confirm_domain":"b.example.com"}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "DELETE", base+"/rules?from=/eski", "", ck); r.Code != 200 || prov.last.Op != "rule_del" || prov.last.From != "/eski" {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "PUT", base+"/pages/503", `{"html":"<h1>bakım</h1>"}`, ck); r.Code != 200 || prov.last.Op != "page_set" || prov.last.Code != 503 || prov.last.HTML != "<h1>bakım</h1>" {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "DELETE", base+"/pages/503", "", ck); r.Code != 200 || prov.last.Op != "page_del" {
		t.Fatal(r.Code, r.Body)
	}
	// maintenance: switching on needs the domain; off does not; no setting given keeps the saved ones
	n = len(prov.ops)
	for _, b := range []string{`{"enabled":true}`, `{"enabled":true,"confirm_domain":"a.example.com"}`, `{"enabled":true,"title":"x","confirm_domain":""}`} {
		if r := do(t, h, "PUT", base+"/maintenance", b, ck); r.Code != 400 {
			t.Errorf("onaysız bakım açma kabul edildi: %s %d", b, r.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("onaysız bakım isteği ajana ulaştı")
	}
	saved := sites.Maintenance{Title: "Kayıtlı başlık", Message: "Kayıtlı ileti", Style: "dark", RetryAfter: 900, Allow: []string{"198.51.100.1"}}
	prov.cur = &saved
	if r := do(t, h, "PUT", base+"/maintenance", `{"enabled":true,"confirm_domain":"b.example.com"}`, ck); r.Code != 200 || prov.last.Op != "maint_on" || prov.last.Maint == nil || prov.last.Maint.Title != "Kayıtlı başlık" || prov.last.Maint.RetryAfter != 900 || prov.last.Maint.Allow[0] != "198.51.100.1" {
		t.Fatalf("ayar verilmezse kayıtlı ayar kullanılmalı: %d %+v", r.Code, prov.last)
	}
	// only the IP list changes: the rest stays; an empty list clears it
	if r := do(t, h, "PUT", base+"/maintenance", `{"enabled":false,"allow":["203.0.113.5"]}`, ck); r.Code != 200 || prov.last.Op != "maint_off" || prov.last.Maint.Title != "Kayıtlı başlık" || prov.last.Maint.Style != "dark" || len(prov.last.Maint.Allow) != 1 || prov.last.Maint.Allow[0] != "203.0.113.5" {
		t.Fatalf("kısmi güncelleme: %d %+v", r.Code, prov.last.Maint)
	}
	if r := do(t, h, "PUT", base+"/maintenance", `{"enabled":false,"allow":[]}`, ck); r.Code != 200 || prov.last.Maint.Title != "Kayıtlı başlık" || len(prov.last.Maint.Allow) != 0 {
		t.Fatalf("boş liste temizler: %d %+v", r.Code, prov.last.Maint)
	}
	prov.cur = nil
	if r := do(t, h, "PUT", base+"/maintenance", `{"enabled":true,"title":"Güncelleme","message":"Döneceğiz","style":"dark","retry_after":600,"allow":["203.0.113.7","10.1.2.3/8"],"confirm_domain":"b.example.com"}`, ck); r.Code != 200 || prov.last.Maint == nil || prov.last.Maint.Allow[1] != "10.0.0.0/8" || prov.last.Maint.RetryAfter != 600 {
		t.Fatalf("%d %s %+v", r.Code, r.Body, prov.last.Maint)
	}
	if r := do(t, h, "PUT", base+"/maintenance", `{"enabled":false}`, ck); r.Code != 200 || prov.last.Op != "maint_off" || prov.last.Maint == nil {
		t.Fatal(r.Code, r.Body)
	}
	// audit: every change is recorded, the page HTML never is
	a, _ := st.ListAudit(50)
	txt := fmt.Sprint(a)
	for _, want := range []string{"redirect.set", "redirect.delete", "errorpage.set", "errorpage.delete", "maintenance.on", "maintenance.off"} {
		if !strings.Contains(txt, want) {
			t.Errorf("denetim kaydında %s yok", want)
		}
	}
	if strings.Contains(txt, "bakım</h1>") {
		t.Fatal("sayfa içeriği denetim kaydına girmemeli")
	}
	// agent failure is shown and audited as failed
	prov.fail = true
	if r := do(t, h, "PUT", base+"/rules", `{"from":"/a","to":"/b"}`, ck); r.Code != 400 || !strings.Contains(r.Body.String(), "geri alındı") {
		t.Fatal(r.Code, r.Body)
	}
	if a, _ := st.ListAudit(5); !strings.Contains(fmt.Sprint(a), "redirect.set.failed") {
		t.Fatal("başarısız deneme denetlenmeli")
	}
	if r := do(t, h, "GET", "/api/v1/sites/99/redirects", "", ck); r.Code != 404 {
		t.Fatal(r.Code)
	}
}

func TestRedirectEndpointsAccessControl(t *testing.T) {
	h, prov, ck, _ := redirEnv(t)
	base := "/api/v1/sites/1/redirects"
	mkTok := func(body string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	ro := mkTok(`{"name":"okur","scope":"read"}`)
	if rr := bearer(h, "GET", base, "", ro); rr.Code != 200 {
		t.Fatalf("salt okunur token okuyabilir: %d", rr.Code)
	}
	n := len(prov.ops)
	for _, c := range [][3]string{{"PUT", "/rules", `{"from":"/a","to":"/b"}`}, {"DELETE", "/rules?from=/a", ""}, {"PUT", "/pages/404", `{"html":"x"}`}, {"DELETE", "/pages/404", ""}, {"PUT", "/maintenance", `{"enabled":false}`}} {
		if rr := bearer(h, c[0], base+c[1], c[2], ro); rr.Code != 403 {
			t.Errorf("salt okunur token yazamaz: %v %d", c, rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("salt okunur token ajana ulaştı")
	}
	// full token, but restricted to site 2: site 1 is off limits
	scoped := mkTok(`{"name":"tek","scope":"full","sites":[2]}`)
	if scoped == "" {
		t.Skip("site kısıtlı token oluşturulamadı")
	}
	if rr := bearer(h, "PUT", base+"/rules", `{"from":"/a","to":"/b"}`, scoped); rr.Code != 403 {
		t.Errorf("kısıtlı token başka siteye yazamaz: %d", rr.Code)
	}
	if rr := bearer(h, "PUT", "/api/v1/sites/2/redirects/rules", `{"from":"/a","to":"/b"}`, scoped); rr.Code != 200 {
		t.Errorf("kısıtlı token kendi sitesine yazabilir: %d", rr.Code)
	}
	// a client reaches only its own site; a viewer only reads
	for _, u := range []string{`{"username":"musteri","password":"correct-horse-battery","role":"client","sites":[2]}`, `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`} {
		if r := do(t, h, "POST", "/api/v1/users", u, ck); r.Code >= 300 {
			t.Fatal(r.Code, r.Body)
		}
	}
	login := func(name string) []*http.Cookie {
		return do(t, h, "POST", "/api/v1/login", `{"username":"`+name+`","password":"correct-horse-battery"}`, nil).Result().Cookies()
	}
	cl, vw := login("musteri"), login("izleyici")
	if r := do(t, h, "PUT", "/api/v1/sites/2/redirects/rules", `{"from":"/m","to":"/n"}`, cl); r.Code != 200 {
		t.Errorf("müşteri kendi sitesine yazabilir: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "PUT", base+"/rules", `{"from":"/m","to":"/n"}`, cl); r.Code != 403 {
		t.Errorf("müşteri başkasının sitesine yazamaz: %d", r.Code)
	}
	if r := do(t, h, "GET", base, "", cl); r.Code != 403 {
		t.Errorf("müşteri başkasının sitesini okuyamaz: %d", r.Code)
	}
	if r := do(t, h, "GET", base, "", vw); r.Code != 200 {
		t.Errorf("izleyici okuyabilir: %d", r.Code)
	}
	if r := do(t, h, "PUT", base+"/maintenance", `{"enabled":false}`, vw); r.Code != 403 {
		t.Errorf("izleyici yazamaz: %d", r.Code)
	}
	if r := do(t, h, "GET", base, "", nil); r.Code != 401 {
		t.Errorf("oturumsuz: %d", r.Code)
	}
}

func TestOpenAPIListsRedirectRoutes(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	rr := do(t, h, "GET", "/api/v1/openapi.json", "", nil)
	for _, want := range []string{"/api/v1/sites/{id}/redirects", "/api/v1/sites/{id}/redirects/rules", "/api/v1/sites/{id}/redirects/pages/{code}", "/api/v1/sites/{id}/redirects/maintenance"} {
		if !strings.Contains(rr.Body.String(), want) {
			t.Errorf("%s şemada yok", want)
		}
	}
}

func TestProbeTreatsMaintenanceAsUp(t *testing.T) {
	for _, c := range []struct {
		maint bool
		code  int
		down  bool
	}{{true, 503, false}, {false, 503, true}, {true, 500, true}, {false, 200, false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.maint {
				w.Header().Set(maintHeader, "1")
			}
			w.WriteHeader(c.code)
		}))
		_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
		old := probePorts
		probePorts.https, probePorts.http = "1", port // https: nothing listens, so the probe falls back to http
		err := probeLocal(context.Background(), "ornek.example.com")
		probePorts = old
		srv.Close()
		if (err != nil) != c.down {
			t.Errorf("%+v: err=%v", c, err)
		}
	}
}
