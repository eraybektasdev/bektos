package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// wpkProv is an in-memory agent: it records every typed operation and applies the same shape checks as the agent.
type wpkProv struct {
	sites.DryRun
	ops     []sites.WPKitOp
	domains []string
	fail    string // op name that fails
	nothing bool   // policy_run: no update pending
}

func (p *wpkProv) WPKit(d string, op sites.WPKitOp) (sites.WPKitResult, error) {
	if err := sites.ValidateWPKitOp(op, d); err != nil {
		return sites.WPKitResult{}, err
	}
	if op.Op != "users" || len(p.ops) == 0 || p.ops[len(p.ops)-1].Op != "users" { // the role handler reads the users first
		p.ops = append(p.ops, op)
	}
	p.domains = append(p.domains, d)
	if p.fail == op.Op {
		return sites.WPKitResult{Steps: []string{"güvenlik yedeği alındı (x.tar.gz)"}}, fmt.Errorf("site yüklenemedi. Site önceki haline geri yüklendi")
	}
	switch op.Op {
	case "search":
		return sites.WPKitResult{Items: []sites.WPFound{{Slug: "akismet", Name: "Akismet", Version: "5.0", Rating: 90, Installed: true, Status: "active"}}, HasMore: true}, nil
	case "install":
		return sites.WPKitResult{Steps: []string{"eklenti " + op.Slug + " wordpress.org'dan kuruldu"}}, nil
	case "users":
		return sites.WPKitResult{Users: []sites.WPUser{{ID: 1, Login: "admin", Email: "a@a.com", Roles: []string{"administrator"}}, {ID: 7, Login: "ed", Email: "e@a.com", Roles: []string{"editor"}}}, Total: 2, Roles: []string{"administrator", "editor"}}, nil
	case "user_password":
		return sites.WPKitResult{Password: "Yeni-Gizli-Parola-12345", Login: "ed", Steps: []string{"parola sıfırlandı (ed)"}}, nil
	case "user_role":
		return sites.WPKitResult{Steps: []string{"rol değişti"}}, nil
	case "replace":
		return sites.WPKitResult{Replace: &sites.WPReplaceReport{DryRun: op.DryRun, Total: 6, Rows: []sites.WPReplaceRow{{Table: "wp_options", Column: "option_value", Count: 6, Type: "PHP"}}}, Steps: []string{"tamam"}}, nil
	case "policy_run":
		if p.nothing {
			return sites.WPKitResult{Nothing: true, Steps: []string{"bekleyen güncelleme yok"}}, nil
		}
		return sites.WPKitResult{Steps: []string{"çekirdek güncellendi"}}, nil
	}
	return sites.WPKitResult{}, nil
}

type wpkEnv struct {
	h         http.Handler
	prov      *wpkProv
	adm       []*http.Cookie
	st        *store.Store
	srv       *Server
	wp, other *store.Site
	stat      *store.Site
	cl, vw    []*http.Cookie
	tokenFull string
	tokenRead string
}

func newWPKEnv(t *testing.T) *wpkEnv {
	t.Helper()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &wpkProv{}
	srv := New(st, prov)
	h := srv.Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	b, _ := st.CreateSite("b.example.com", "wordpress", "active", 0, "", "")
	c, _ := st.CreateSite("s.example.com", "static", "active", 0, "", "")
	for _, u := range []string{fmt.Sprintf(`{"username":"musteri","password":"correct-horse-battery","role":"client","sites":[%d]}`, a.ID), `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`} {
		if r := do(t, h, "POST", "/api/v1/users", u, adm); r.Code >= 300 {
			t.Fatal(r.Code, r.Body)
		}
	}
	login := func(n string) []*http.Cookie {
		return do(t, h, "POST", "/api/v1/login", `{"username":"`+n+`","password":"correct-horse-battery"}`, nil).Result().Cookies()
	}
	mk := func(scope string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"t-`+scope+`","scope":"`+scope+`"}`, adm)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	return &wpkEnv{h: h, prov: prov, adm: adm, st: st, srv: srv, wp: a, other: b, stat: c, cl: login("musteri"), vw: login("izleyici"), tokenFull: mk("full"), tokenRead: mk("read")}
}

func (e *wpkEnv) url(s *store.Site, p string) string {
	return fmt.Sprintf("/api/v1/sites/%d/wp/%s", s.ID, p)
}

func (e *wpkEnv) audits(t *testing.T) string {
	l, _ := e.st.ListAudit(200)
	var b strings.Builder
	for _, x := range l {
		b.WriteString(x.Action + " " + x.Detail + "\n")
	}
	return b.String()
}

func TestWPKitValidateBeforeAgent(t *testing.T) {
	e := newWPKEnv(t)
	for _, c := range [][3]string{
		{"GET", "search?type=core&q=abc", ""}, {"GET", "search?type=plugin&q=a", ""}, {"GET", "search?type=plugin", ""}, {"GET", "search?type=plugin&q=--format", ""},
		{"GET", "search?type=plugin&q=" + strings.Repeat("x", 101), ""},
		{"POST", "install", `{"type":"plugin","slug":"https://evil.example/x.zip"}`}, {"POST", "install", `{"type":"plugin","slug":"../x"}`}, {"POST", "install", `{"type":"core","slug":"x"}`},
		{"POST", "install", `{"type":"plugin","slug":"akismet","version":"--force"}`}, {"POST", "install", `{"type":"plugin","slug":"a b"}`}, {"POST", "install", `{"type":"plugin","slug":"akismet","x":1}`},
		{"POST", "users/0/password", `{"confirm_domain":"a.example.com"}`}, {"POST", "users/abc/password", `{"confirm_domain":"a.example.com"}`}, {"POST", "users/-3/role", `{"role":"editor"}`},
		{"POST", "users/7/role", `{"role":"Edit or"}`}, {"POST", "users/7/role", `{"role":"--x"}`}, {"POST", "users/7/role", `{}`},
		{"POST", "searchreplace", `{}`}, {"POST", "searchreplace", `{"search":"ab","replace":"x","dry_run":true}`}, {"POST", "searchreplace", `{"search":"--regex","replace":"x","dry_run":true}`},
		{"POST", "searchreplace", `{"search":"https://a.example.com","replace":"https://z.com","dry_run":true}`}, {"POST", "searchreplace", `{"search":"https://x.com","replace":"https://x.com","dry_run":true}`},
		{"POST", "searchreplace", `{"pairs":[{"search":"aaaa","replace":"b"},{"search":"bbbb","replace":"c"},{"search":"cccc","replace":"d"},{"search":"dddd","replace":"e"},{"search":"eeee","replace":"f"},{"search":"ffff","replace":"g"}],"dry_run":true}`},
		{"PUT", "update-policy", `{"enabled":true,"core":"evil"}`}, {"PUT", "update-policy", `{"enabled":true,"core":"off"}`}, {"PUT", "update-policy", `{"enabled":true,"freq":"hourly"}`},
		{"PUT", "update-policy", `{"enabled":true,"freq":"weekly","weekday":9}`}, {"PUT", "update-policy", `{"enabled":true,"hour":24}`},
	} {
		if r := do(t, e.h, c[0], e.url(e.wp, c[1]), c[2], e.adm); r.Code != 400 {
			t.Errorf("%s %s %s kabul edildi: %d %s", c[0], c[1], c[2], r.Code, r.Body)
		}
	}
	if len(e.prov.ops) != 0 {
		t.Fatalf("geçersiz istek ajana ulaştı: %+v", e.prov.ops)
	}
	// not a WordPress site
	for _, c := range [][2]string{{"GET", "search?type=plugin&q=abc"}, {"GET", "users"}, {"GET", "update-policy"}, {"POST", "install"}, {"POST", "update-policy/run"}} {
		if r := do(t, e.h, c[0], e.url(e.stat, c[1]), `{"type":"plugin","slug":"akismet"}`, e.adm); r.Code != 400 {
			t.Errorf("WordPress olmayan site: %s %s %d", c[0], c[1], r.Code)
		}
	}
	if len(e.prov.ops) != 0 {
		t.Fatal("WordPress olmayan site ajana ulaştı")
	}
}

func TestWPKitSearchAndInstall(t *testing.T) {
	e := newWPKEnv(t)
	r := do(t, e.h, "GET", e.url(e.wp, "search?type=plugin&q=akismet&page=2"), "", e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"slug":"akismet"`) || !strings.Contains(r.Body.String(), `"has_more":true`) || !strings.Contains(r.Body.String(), `"page":2`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[0]; o.Op != "search" || o.Kind != "plugin" || o.Query != "akismet" || o.Page != 2 {
		t.Fatalf("%+v", o)
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "install"), `{"type":"theme","slug":"twentytwentyfive","activate":true}`, e.adm); r.Code != 200 || !strings.Contains(r.Body.String(), "kuruldu") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[1]; o.Op != "install" || o.Kind != "theme" || o.Slug != "twentytwentyfive" || !o.Activate {
		t.Fatalf("%+v", o)
	}
	if !strings.Contains(e.audits(t), "wp.install a.example.com theme twentytwentyfive kur+etkinleştir") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
	// a failing install reports the agent's steps and is audited as failed
	e.prov.fail = "install"
	r = do(t, e.h, "POST", e.url(e.wp, "install"), `{"type":"plugin","slug":"bozuk"}`, e.adm)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "geri yüklendi") || !strings.Contains(r.Body.String(), "güvenlik yedeği") || !strings.Contains(e.audits(t), "wp.install.failed a.example.com plugin bozuk") {
		t.Fatalf("%d %s\n%s", r.Code, r.Body, e.audits(t))
	}
	// a suspended site is read-only
	_ = e.st.SetSiteStatus(e.wp.ID, "suspended")
	n := len(e.prov.ops)
	if r := do(t, e.h, "POST", e.url(e.wp, "install"), `{"type":"plugin","slug":"akismet"}`, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "askıda") || len(e.prov.ops) != n {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "GET", e.url(e.wp, "search?type=plugin&q=akismet"), "", e.adm); r.Code != 200 {
		t.Fatalf("askıdaki sitede arama çalışmalı: %d", r.Code)
	}
}

func TestWPKitUsersPasswordRole(t *testing.T) {
	e := newWPKEnv(t)
	r := do(t, e.h, "GET", e.url(e.wp, "users"), "", e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"login":"ed"`) || !strings.Contains(r.Body.String(), `"roles":["administrator","editor"]`) || !strings.Contains(r.Body.String(), `"limits"`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// password reset: domain typed back, the password appears only in the answer
	n := len(e.prov.ops)
	for _, b := range []string{`{}`, `{"confirm_domain":"b.example.com"}`} {
		if r := do(t, e.h, "POST", e.url(e.wp, "users/7/password"), b, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız sıfırlama: %s %d", b, r.Code)
		}
	}
	if len(e.prov.ops) != n {
		t.Fatal("onaysız sıfırlama ajana ulaştı")
	}
	r = do(t, e.h, "POST", e.url(e.wp, "users/7/password"), `{"confirm_domain":"a.example.com"}`, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Yeni-Gizli-Parola-12345") || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.Op != "user_password" || o.UserID != 7 {
		t.Fatalf("%+v", o)
	}
	a := e.audits(t)
	if !strings.Contains(a, "wp.user.password a.example.com kullanıcı #7") || strings.Contains(a, "Yeni-Gizli") {
		t.Fatalf("denetim kaydı parola içermemeli:\n%s", a)
	}
	// role: a plain change needs no confirmation
	if r := do(t, e.h, "POST", e.url(e.wp, "users/7/role"), `{"role":"author"}`, e.adm); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.Op != "user_role" || o.UserID != 7 || o.Role != "author" {
		t.Fatalf("%+v", o)
	}
	// promoting to administrator and demoting an administrator both need the domain
	for _, c := range [][2]string{{"7", `{"role":"administrator"}`}, {"1", `{"role":"editor"}`}} {
		n = len(e.prov.ops)
		if r := do(t, e.h, "POST", e.url(e.wp, "users/"+c[0]+"/role"), c[1], e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız yönetici rolü: %v %d %s", c, r.Code, r.Body)
		}
		for _, op := range e.prov.ops[n:] {
			if op.Op == "user_role" {
				t.Fatal("onaysız rol değişimi ajana ulaştı")
			}
		}
		body := strings.TrimSuffix(c[1], "}") + `,"confirm_domain":"a.example.com"}`
		if r := do(t, e.h, "POST", e.url(e.wp, "users/"+c[0]+"/role"), body, e.adm); r.Code != 200 {
			t.Errorf("onaylı rol değişimi: %v %d %s", c, r.Code, r.Body)
		}
	}
	if !strings.Contains(e.audits(t), "wp.user.role a.example.com ed → administrator") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "users/99/role"), `{"role":"editor"}`, e.adm); r.Code != 404 {
		t.Fatalf("olmayan kullanıcı: %d", r.Code)
	}
}

func TestWPKitSearchReplace(t *testing.T) {
	e := newWPKEnv(t)
	// preview: no confirmation, reads only
	r := do(t, e.h, "POST", e.url(e.wp, "searchreplace"), `{"search":"https://canli.com","replace":"https://a.example.com","dry_run":true}`, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"dry_run":true`) || !strings.Contains(r.Body.String(), `"total":6`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[0]; !o.DryRun || !o.Precise || len(o.Pairs) != 1 || o.Pairs[0].Search != "https://canli.com" {
		t.Fatalf("%+v", o)
	}
	// apply needs the domain, and is the only way the database changes
	n := len(e.prov.ops)
	for _, b := range []string{`{"search":"https://canli.com","replace":"https://a.example.com"}`, `{"search":"https://canli.com","replace":"https://a.example.com","confirm_domain":"x.com"}`} {
		if r := do(t, e.h, "POST", e.url(e.wp, "searchreplace"), b, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız uygulama: %d %s", r.Code, r.Body)
		}
	}
	if len(e.prov.ops) != n {
		t.Fatal("onaysız uygulama ajana ulaştı")
	}
	pairs := `{"pairs":[{"search":"https://canli.com","replace":"https://a.example.com"},{"search":"//canli.com","replace":"//a.example.com"}],"precise":false,"confirm_domain":"a.example.com"}`
	if r := do(t, e.h, "POST", e.url(e.wp, "searchreplace"), pairs, e.adm); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.DryRun || o.Precise || len(o.Pairs) != 2 {
		t.Fatalf("%+v", o)
	}
	a := e.audits(t)
	if !strings.Contains(a, "wp.searchreplace a.example.com 2 çift, ilk: https://canli.com") {
		t.Fatalf("denetim:\n%s", a)
	}
	// failure: the rollback report comes back
	e.prov.fail = "replace"
	r = do(t, e.h, "POST", e.url(e.wp, "searchreplace"), pairs, e.adm)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "geri yüklendi") || !strings.Contains(e.audits(t), "wp.searchreplace.failed") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	e.prov.fail = ""
	_ = e.st.SetSiteStatus(e.wp.ID, "suspended")
	if r := do(t, e.h, "POST", e.url(e.wp, "searchreplace"), pairs, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "askıda") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "searchreplace"), `{"search":"https://canli.com","replace":"https://a.example.com","dry_run":true}`, e.adm); r.Code != 200 {
		t.Fatalf("askıdaki sitede önizleme çalışmalı: %d", r.Code)
	}
}

func TestWPKitRolesAndTokens(t *testing.T) {
	e := newWPKEnv(t)
	repl := `{"search":"https://canli.com","replace":"https://a.example.com","dry_run":true}`
	apply := `{"search":"https://canli.com","replace":"https://a.example.com","confirm_domain":"a.example.com"}`
	// read token: reads only
	for _, p := range []string{"search?type=plugin&q=akismet", "users", "update-policy"} {
		if r := bearer(e.h, "GET", e.url(e.wp, p), "", e.tokenRead); r.Code != 200 {
			t.Errorf("salt okunur token GET %s: %d", p, r.Code)
		}
	}
	for _, c := range [][3]string{{"POST", "searchreplace", repl}, {"PUT", "update-policy", `{"enabled":false}`}, {"POST", "install", `{"type":"plugin","slug":"akismet"}`}} {
		if r := bearer(e.h, c[0], e.url(e.wp, c[1]), c[2], e.tokenRead); r.Code != 403 {
			t.Errorf("salt okunur token %s %s: %d", c[0], c[1], r.Code)
		}
	}
	// full token: preview and policy yes; install, password, role and apply need a browser session
	if r := bearer(e.h, "POST", e.url(e.wp, "searchreplace"), repl, e.tokenFull); r.Code != 200 {
		t.Errorf("token önizlemesi: %d %s", r.Code, r.Body)
	}
	if r := bearer(e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":true,"core":"minor"}`, e.tokenFull); r.Code != 200 {
		t.Errorf("token politika: %d %s", r.Code, r.Body)
	}
	n := len(e.prov.ops)
	for _, c := range [][3]string{{"POST", "searchreplace", apply}, {"POST", "install", `{"type":"plugin","slug":"akismet"}`}, {"POST", "users/7/password", `{"confirm_domain":"a.example.com"}`}, {"POST", "users/7/role", `{"role":"author"}`}} {
		if r := bearer(e.h, c[0], e.url(e.wp, c[1]), c[2], e.tokenFull); r.Code != 403 {
			t.Errorf("token %s %s oturum istemeli: %d", c[0], c[1], r.Code)
		}
	}
	if len(e.prov.ops) != n {
		t.Fatal("token ile yazma işlemi ajana ulaştı")
	}
	// viewer: reads, never writes
	for _, p := range []string{"search?type=plugin&q=akismet", "users", "update-policy"} {
		if r := do(t, e.h, "GET", e.url(e.wp, p), "", e.vw); r.Code != 200 {
			t.Errorf("izleyici GET %s: %d", p, r.Code)
		}
	}
	for _, c := range [][3]string{{"POST", "searchreplace", repl}, {"PUT", "update-policy", `{"enabled":false}`}, {"POST", "install", `{"type":"plugin","slug":"akismet"}`}, {"POST", "users/7/password", `{"confirm_domain":"a.example.com"}`}, {"POST", "update-policy/run", `{}`}} {
		if r := do(t, e.h, c[0], e.url(e.wp, c[1]), c[2], e.vw); r.Code != 403 {
			t.Errorf("izleyici %s %s: %d", c[0], c[1], r.Code)
		}
	}
	// client: own site yes, someone else's no
	if r := do(t, e.h, "GET", e.url(e.wp, "users"), "", e.cl); r.Code != 200 {
		t.Errorf("müşteri kendi sitesi: %d", r.Code)
	}
	if r := do(t, e.h, "POST", e.url(e.wp, "users/7/password"), `{"confirm_domain":"a.example.com"}`, e.cl); r.Code != 200 {
		t.Errorf("müşteri kendi sitesinde parola sıfırlar: %d %s", r.Code, r.Body)
	}
	for _, c := range [][2]string{{"GET", "users"}, {"GET", "search?type=plugin&q=akismet"}, {"GET", "update-policy"}, {"POST", "install"}} {
		if r := do(t, e.h, c[0], e.url(e.other, c[1]), `{"type":"plugin","slug":"akismet"}`, e.cl); r.Code != 403 {
			t.Errorf("müşteri başka site %s %s: %d", c[0], c[1], r.Code)
		}
	}
	// anonymous
	if r := do(t, e.h, "GET", e.url(e.wp, "users"), "", nil); r.Code != 401 {
		t.Errorf("anonim: %d", r.Code)
	}
}

func TestWPKitPolicyEndpoint(t *testing.T) {
	e := newWPKEnv(t)
	r := do(t, e.h, "GET", e.url(e.wp, "update-policy"), "", e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"configured":false`) || !strings.Contains(r.Body.String(), `"core":"minor"`) || !strings.Contains(r.Body.String(), `"enabled":false`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	r = do(t, e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":true,"core":"minor","plugins":true,"freq":"weekly","weekday":2,"hour":5}`, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"configured":true`) || !strings.Contains(r.Body.String(), `"next_run"`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	p, err := e.st.WPPolicyOf(e.wp.ID)
	if err != nil || !p.Enabled || !p.Plugins || p.Themes || p.Freq != "weekly" || p.Weekday != 2 || p.Hour != 5 {
		t.Fatalf("%+v %v", p, err)
	}
	if !strings.Contains(e.audits(t), "wp.policy a.example.com çekirdek=minor eklenti=true tema=false weekly 05:00 g2") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
	// every release, including major ones, needs the domain
	if r := do(t, e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":true,"core":"all"}`, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if p, _ := e.st.WPPolicyOf(e.wp.ID); p.Core != "minor" {
		t.Fatal("onaysız büyük sürüm politikası kaydedildi")
	}
	if r := do(t, e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":true,"core":"all","confirm_domain":"a.example.com"}`, e.adm); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// switching it off needs no confirmation
	if r := do(t, e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":false,"core":"all"}`, e.adm); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
}

func TestWPKitPolicyRunNow(t *testing.T) {
	e := newWPKEnv(t)
	if r := do(t, e.h, "POST", e.url(e.wp, "update-policy/run"), `{}`, e.adm); r.Code != 400 || !strings.Contains(r.Body.String(), "politika") {
		t.Fatalf("politikasız çalıştırma: %d %s", r.Code, r.Body)
	}
	if len(e.prov.ops) != 0 {
		t.Fatal("politikasız çalıştırma ajana ulaştı")
	}
	do(t, e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":true,"core":"minor","plugins":true}`, e.adm)
	r := do(t, e.h, "POST", e.url(e.wp, "update-policy/run"), `{}`, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "çekirdek güncellendi") || !strings.Contains(r.Body.String(), `"nothing":false`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.Op != "policy_run" || o.Core != "minor" || !o.Plugins || o.Themes {
		t.Fatalf("%+v", o)
	}
	if p, _ := e.st.WPPolicyOf(e.wp.ID); p.LastStatus != "ok" || p.LastRun.IsZero() {
		t.Fatalf("%+v", p)
	}
	e.prov.nothing = true
	r = do(t, e.h, "POST", e.url(e.wp, "update-policy/run"), `{}`, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"nothing":true`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if p, _ := e.st.WPPolicyOf(e.wp.ID); p.LastStatus != "nothing" {
		t.Fatalf("%+v", p)
	}
	e.prov.nothing, e.prov.fail = false, "policy_run"
	r = do(t, e.h, "POST", e.url(e.wp, "update-policy/run"), `{}`, e.adm)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "geri yüklendi") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if p, _ := e.st.WPPolicyOf(e.wp.ID); p.LastStatus != "failed" || !strings.Contains(p.LastMsg, "geri yüklendi") {
		t.Fatalf("%+v", p)
	}
	a := e.audits(t)
	if !strings.Contains(a, "wp.policy.run a.example.com güncellendi") || !strings.Contains(a, "wp.policy.run.failed a.example.com") || !strings.Contains(a, "wp.policy.run a.example.com güncelleme yok") {
		t.Fatalf("denetim:\n%s", a)
	}
	// a switched-off, empty policy cannot run
	do(t, e.h, "PUT", e.url(e.wp, "update-policy"), `{"enabled":false,"core":"off"}`, e.adm)
	if r := do(t, e.h, "POST", e.url(e.wp, "update-policy/run"), `{}`, e.adm); r.Code != 400 {
		t.Fatalf("boş politika çalıştı: %d", r.Code)
	}
}

func TestWPKitBulkPolicy(t *testing.T) {
	e := newWPKEnv(t)
	r := do(t, e.h, "GET", "/api/v1/wp/update-policy", "", e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "a.example.com") || !strings.Contains(r.Body.String(), "b.example.com") || strings.Contains(r.Body.String(), "s.example.com") {
		t.Fatalf("yalnız WordPress siteleri listelenmeli: %d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "GET", "/api/v1/wp/update-policy", "", e.vw); r.Code != 200 {
		t.Fatalf("izleyici listeyi görür: %d", r.Code)
	}
	if r := do(t, e.h, "GET", "/api/v1/wp/update-policy", "", e.cl); r.Code != 403 {
		t.Fatalf("müşteri toplu listeyi görmemeli: %d", r.Code)
	}
	body := fmt.Sprintf(`{"site_ids":[%d,%d,%d,9999],"enabled":true,"core":"minor","themes":true}`, e.wp.ID, e.other.ID, e.stat.ID)
	for name, who := range map[string][]*http.Cookie{"izleyici": e.vw, "müşteri": e.cl} {
		if r := do(t, e.h, "PUT", "/api/v1/wp/update-policy", body, who); r.Code != 403 {
			t.Errorf("%s toplu politika yazamaz: %d", name, r.Code)
		}
	}
	r = do(t, e.h, "PUT", "/api/v1/wp/update-policy", body, e.adm)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"applied":["a.example.com","b.example.com"]`) || !strings.Contains(r.Body.String(), "s.example.com (WordPress değil)") || !strings.Contains(r.Body.String(), "#9999 (site yok)") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	for _, s := range []*store.Site{e.wp, e.other} {
		if p, err := e.st.WPPolicyOf(s.ID); err != nil || !p.Enabled || !p.Themes || p.Core != "minor" {
			t.Fatalf("%s: %+v %v", s.Domain, p, err)
		}
	}
	if _, err := e.st.WPPolicyOf(e.stat.ID); err == nil {
		t.Fatal("statik siteye politika yazıldı")
	}
	// all: true covers every WordPress site; a full token may do it, a read token may not
	if r := bearer(e.h, "PUT", "/api/v1/wp/update-policy", `{"all":true,"enabled":true,"core":"off","plugins":true}`, e.tokenFull); r.Code != 200 {
		t.Fatalf("tam token: %d %s", r.Code, r.Body)
	}
	if r := bearer(e.h, "PUT", "/api/v1/wp/update-policy", `{"all":true,"enabled":false}`, e.tokenRead); r.Code != 403 {
		t.Fatalf("salt okunur token: %d", r.Code)
	}
	// every release for every site needs an explicit confirm
	for _, b := range []string{`{"all":true,"enabled":true,"core":"all"}`, `{"all":true,"enabled":true,"core":"all","confirm":"yes"}`, `{"enabled":true}`, `{"all":true,"enabled":true,"core":"evil"}`} {
		if r := do(t, e.h, "PUT", "/api/v1/wp/update-policy", b, e.adm); r.Code != 400 {
			t.Errorf("kabul edildi: %s %d", b, r.Code)
		}
	}
	if r := do(t, e.h, "PUT", "/api/v1/wp/update-policy", `{"all":true,"enabled":true,"core":"all","confirm":"major"}`, e.adm); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if !strings.Contains(e.audits(t), "wp.policy.bulk 2 site:") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
}

func TestWPKitSchedulerRunsDuePolicies(t *testing.T) {
	e := newWPKEnv(t)
	old := time.Now().Add(-72 * time.Hour)
	set := func(s *store.Site, enabled bool) {
		if err := e.st.SetWPPolicy(store.WPPolicy{SiteID: s.ID, Enabled: enabled, Core: "minor", Plugins: true, Freq: "daily", Hour: 4}, old); err != nil {
			t.Fatal(err)
		}
	}
	set(e.wp, true)
	set(e.other, false) // kapalı: çalışmaz
	if n := e.srv.runDueWPPolicies(time.Now()); n != 1 {
		t.Fatalf("yalnız açık ve vadesi gelen politika çalışmalı: %d", n)
	}
	if len(e.prov.ops) != 1 || e.prov.domains[0] != "a.example.com" || e.prov.ops[0].Op != "policy_run" || e.prov.ops[0].Core != "minor" || !e.prov.ops[0].Plugins {
		t.Fatalf("%+v %v", e.prov.ops, e.prov.domains)
	}
	if p, _ := e.st.WPPolicyOf(e.wp.ID); p.LastStatus != "ok" || !p.LastRun.After(old) {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(e.audits(t), "wp.policy.run a.example.com güncellendi") {
		t.Fatalf("denetim:\n%s", e.audits(t))
	}
	// the same planned time is not run twice
	if n := e.srv.runDueWPPolicies(time.Now()); n != 0 || len(e.prov.ops) != 1 {
		t.Fatalf("aynı an iki kez çalıştı: %d", n)
	}
	// a suspended site waits
	_ = e.st.MarkWPPolicyRun(e.wp.ID, old, "ok", "")
	_ = e.st.SetSiteStatus(e.wp.ID, "suspended")
	if n := e.srv.runDueWPPolicies(time.Now()); n != 0 || len(e.prov.ops) != 1 {
		t.Fatalf("askıdaki site güncellendi: %d", n)
	}
	// a failure is recorded, audited and announced
	_ = e.st.SetSiteStatus(e.wp.ID, "active")
	e.prov.fail = "policy_run"
	_ = e.st.MarkWPPolicyRun(e.wp.ID, old, "ok", "")
	if n := e.srv.runDueWPPolicies(time.Now()); n != 1 {
		t.Fatalf("%d", n)
	}
	if p, _ := e.st.WPPolicyOf(e.wp.ID); p.LastStatus != "failed" {
		t.Fatalf("%+v", p)
	}
	nl, _, _ := e.st.ListNotifications(1, 20, 0, false)
	found := false
	for _, x := range nl {
		found = found || (x.Kind == "wp_update" && x.Site == "a.example.com" && x.Level == "crit")
	}
	if !found || !strings.Contains(e.audits(t), "wp.policy.run.failed a.example.com") {
		t.Fatalf("başarısızlık bildirimi/denetimi yok: %+v\n%s", nl, e.audits(t))
	}
	// a deleted or non-WordPress site never breaks the loop
	_ = e.st.DeleteSite(e.other.ID)
	e.prov.fail = ""
	e.srv.runDueWPPolicies(time.Now())
}
