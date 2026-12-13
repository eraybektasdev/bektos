package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// catProv: ajan yerine geçer; katalog işlemlerini kaydeder, kurulum sonucunu girişe göre uydurur.
type catProv struct {
	sites.DryRun
	env      *sites.CatalogEnv // nil = sunucu bilgisi yok (dry-run gibi)
	installs []sites.ExtOp
	depro    []string
	fail     string
	onSite   func(domain string) // kurulum sırasında çalışır (yarış simülasyonu)
}

func (p *catProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	switch op.Op {
	case "catalog.env":
		if p.env == nil {
			return sites.ExtResult{Data: []byte("null")}, nil
		}
		b, _ := json.Marshal(p.env)
		return sites.ExtResult{Data: b}, nil
	case "catalog.install":
		p.installs = append(p.installs, op)
		if p.fail != "" {
			return sites.ExtResult{}, fmt.Errorf("%s", p.fail)
		}
		if p.onSite != nil {
			p.onSite(op.Domain)
		}
		e, _ := sites.CatalogByID(op.Str["app"])
		out := sites.CatalogInstall{App: e.ID, Version: e.Version, SiteKind: e.SiteKind, URL: "https://" + op.Domain + "/", PHPVersion: op.Str["php_version"],
			Credentials: map[string]string{"password": "gizli-parola-123"}}
		b, _ := json.Marshal(out)
		return sites.ExtResult{Data: b, Steps: []string{"kuruldu"}}, nil
	}
	return p.DryRun.Ext(op)
}

func (p *catProv) Deprovision(d string) error { p.depro = append(p.depro, d); return nil }

func goodEnv() *sites.CatalogEnv {
	nc, _ := sites.CatalogByID("nextcloud")
	return &sites.CatalogEnv{PHPDefault: "8.3", Composer: true, Unzip: true, DiskFreeMB: 50000, Modules: map[string][]string{"8.3": nc.Requires.PHPExt}}
}

type catEnv struct {
	t    *testing.T
	st   *store.Store
	prov *catProv
	h    http.Handler
	ck   []*http.Cookie
}

func newCatEnv(t *testing.T, env *sites.CatalogEnv) *catEnv {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &catProv{env: env}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	return &catEnv{t, st, prov, h, ck}
}

func TestCatalogList(t *testing.T) {
	e := newCatEnv(t, goodEnv())
	rr := do(t, e.h, "GET", "/api/v1/catalog", "", e.ck)
	if rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	var out struct {
		Apps []struct {
			ID, Name, Description, Type, Version string
			SiteKind                             string `json:"site_kind"`
			Source                               struct{ Type, URL, SHA256 string }
			Requires                             struct {
				PHPMin string `json:"php_min"`
			}
			Fit struct {
				PHP      []string `json:"php_versions"`
				Blockers []string
			}
			Installed []any
			Plan      []string
		}
		Host struct {
			Known       bool
			PHPVersions []string `json:"php_versions"`
		}
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Apps) != len(sites.Catalog()) || !out.Host.Known || len(out.Host.PHPVersions) != 1 {
		t.Fatalf("%s", rr.Body)
	}
	by := map[string]int{}
	for i, a := range out.Apps {
		by[a.ID] = i
		if a.Name == "" || a.Description == "" || a.Type == "" || a.Version == "" || a.Source.Type == "" || len(a.Plan) == 0 || a.Installed == nil {
			t.Errorf("%s: eksik alan: %+v", a.ID, a)
		}
	}
	nc := out.Apps[by["nextcloud"]]
	if nc.Source.SHA256 == "" || !strings.HasPrefix(nc.Source.URL, "https://") || nc.Requires.PHPMin != "8.3" || len(nc.Fit.PHP) != 1 || len(nc.Fit.Blockers) != 0 {
		t.Fatalf("%+v", nc)
	}
	// Matomo'nun eklentileri bu sunucuda eksik olabilir; Laravel'in composer'ı var: engel yalnızca gerçek eksikten gelir
	if lv := out.Apps[by["laravel"]]; len(lv.Fit.Blockers) == 0 {
		t.Errorf("laravel için tokenizer eklentisi eksik, engel beklenir: %+v", lv.Fit)
	}
	if st := out.Apps[by["static-soon"]]; st.SiteKind != "static" || len(st.Fit.Blockers) != 0 {
		t.Errorf("%+v", st)
	}
	// dry-run sağlayıcı (ajan yok): sunucu bilgisi yok, engel de yok
	h2 := New(e.st, sites.DryRun{}).Handler()
	rr = do(t, h2, "GET", "/api/v1/catalog", "", e.ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"known":false`) || strings.Contains(rr.Body.String(), `"blockers":["`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if r := do(t, e.h, "GET", "/api/v1/catalog", "", nil); r.Code != 401 {
		t.Fatal("oturumsuz:", r.Code)
	}
}

func (e *catEnv) install(id, body string) (int, map[string]any) {
	rr := do(e.t, e.h, "POST", "/api/v1/catalog/"+id+"/install", body, e.ck)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m
}

func TestCatalogInstallFlow(t *testing.T) {
	e := newCatEnv(t, goodEnv())
	for _, c := range []struct {
		id, body string
		want     int
	}{
		{"yok", `{"domain":"a.example.com"}`, 404},
		{"wordpress", `{"domain":"a.example.com"}`, 404},
		{"nextcloud", `{"domain":"kötü alan"}`, 400},
		{"nextcloud", `{}`, 400},
		{"nextcloud", `{"domain":"a.example.com","url":"https://evil.example/x.zip"}`, 400},
		{"nextcloud", `{"domain":"a.example.com","sha256":"00"}`, 400},
		{"nextcloud", `{"domain":"a.example.com","php_version":"8.2"}`, 400},
		{"nextcloud", `{"domain":"a.example.com","php_version":"8.4"}`, 400}, // bu sunucuda kurulu değil
		{"nextcloud", `{"domain":"a.example.com","admin_user":"a b"}`, 400},
		{"nextcloud", `{"domain":"a.example.com","title":"<script>"}`, 400},
		{"static-soon", `{"domain":"a.example.com","php_version":"8.3"}`, 400},
		{"laravel", `{"domain":"a.example.com"}`, 400}, // tokenizer eksik
		{"nextcloud", `{"domain":"a.example.com"`, 400},
	} {
		if code, m := e.install(c.id, c.body); code != c.want {
			t.Errorf("%s %s: %d %v", c.id, c.body, code, m)
		}
	}
	if len(e.prov.installs) != 0 {
		t.Fatalf("geçersiz isteklerde ajan çağrılmamalı: %+v", e.prov.installs)
	}

	// önizleme: hiçbir şey kurulmaz
	code, m := e.install("nextcloud", `{"domain":"Bulut.Example.com","dry_run":true}`)
	if code != 200 || m["dry_run"] != true || m["domain"] != "bulut.example.com" || len(m["plan"].([]any)) < 4 || len(e.prov.installs) != 0 {
		t.Fatalf("%d %v", code, m)
	}
	if l, _ := e.st.ListSites(); len(l) != 0 {
		t.Fatal("önizleme site oluşturdu")
	}

	code, m = e.install("nextcloud", `{"domain":"Bulut.Example.com","title":"Bulut 1","admin_user":"yonetici","php_version":"8.3"}`)
	if code != 201 {
		t.Fatalf("%d %v", code, m)
	}
	site := m["site"].(map[string]any)
	if site["domain"] != "bulut.example.com" || site["kind"] != "php" || site["status"] != "active" {
		t.Fatalf("site olarak görünmeli: %v", site)
	}
	if m["credentials"].(map[string]any)["password"] != "gizli-parola-123" || m["version"] != "35.0.3" || len(m["notes"].([]any)) == 0 || len(m["limits"].([]any)) == 0 {
		t.Fatalf("%v", m)
	}
	op := e.prov.installs[0]
	if op.Domain != "bulut.example.com" || op.Str["app"] != "nextcloud" || op.Str["admin_user"] != "yonetici" || op.Str["title"] != "Bulut 1" || op.Str["php_version"] != "8.3" || len(op.Str) != 4 {
		t.Fatalf("ajana yalnızca doğrulanmış alanlar gitmeli: %+v", op)
	}
	if l, _ := e.st.ListSites(); len(l) != 1 || l[0].Kind != "php" {
		t.Fatalf("%+v", l)
	}
	if got := do(t, e.h, "GET", "/api/v1/audit", "", e.ck).Body.String(); !strings.Contains(got, "catalog.install") || strings.Contains(got, "gizli-parola") {
		t.Fatalf("denetim kaydı: %s", got)
	}
	if rec, _ := e.st.CatalogInstalls(); rec["bulut.example.com"].App != "nextcloud" || rec["bulut.example.com"].Version != "35.0.3" {
		t.Fatalf("%+v", rec)
	}

	// listede "kurulu" görünür; parola hiçbir yerde saklanmaz
	body := do(t, e.h, "GET", "/api/v1/catalog", "", e.ck).Body.String()
	if !strings.Contains(body, `"installed":[{"site_id":`) || strings.Contains(body, "gizli-parola") {
		t.Fatalf("%s", body)
	}

	// aynı alan adı tekrar kurulamaz
	if code, _ := e.install("static-soon", `{"domain":"bulut.example.com"}`); code != 409 {
		t.Fatal("yinelenen alan adı:", code)
	}
	// önizleme de yinelenen alan adını bildirir (önizleme 200 + plan deyip gerçek kurulum 409 ile düşmesin)
	n := len(e.prov.installs)
	if code, m := e.install("static-soon", `{"domain":"Bulut.Example.com","dry_run":true}`); code != 409 || m["plan"] != nil {
		t.Fatalf("önizlemede yinelenen alan adı: %d %v", code, m)
	}
	if len(e.prov.installs) != n {
		t.Fatal("önizleme ajanı çağırmamalı")
	}

	// site silinince kurulum kaydı da gider
	id := int64(site["id"].(float64))
	if r := do(t, e.h, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=bulut.example.com", id), "", e.ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if rec, _ := e.st.CatalogInstalls(); len(rec) != 0 {
		t.Fatalf("kayıt silinmeli: %+v", rec)
	}
	if body := do(t, e.h, "GET", "/api/v1/catalog", "", e.ck).Body.String(); strings.Contains(body, "bulut.example.com") {
		t.Fatal("silinen site listede")
	}
}

func TestCatalogInstallFailures(t *testing.T) {
	e := newCatEnv(t, goodEnv())
	e.prov.fail = "sha256 özeti uyuşmuyor"
	code, m := e.install("nextcloud", `{"domain":"a.example.com"}`)
	if code != 500 || !strings.Contains(fmt.Sprint(m["error"]), "sha256") {
		t.Fatalf("%d %v", code, m)
	}
	if l, _ := e.st.ListSites(); len(l) != 0 {
		t.Fatal("başarısız kurulum site kaydı bırakmamalı")
	}
	if rec, _ := e.st.CatalogInstalls(); len(rec) != 0 {
		t.Fatal("kayıt yazılmamalı")
	}
	if got := do(t, e.h, "GET", "/api/v1/audit", "", e.ck).Body.String(); !strings.Contains(got, "catalog.install.failed") {
		t.Fatalf("başarısızlık denetim kaydında olmalı: %s", got)
	}

	// panel kaydı çakışırsa (yarış) sunucudaki site geri alınır
	e.prov.fail = ""
	e.prov.onSite = func(d string) { _, _ = e.st.CreateSite(d, "static", "active", 0, "", "") }
	if code, _ := e.install("static-soon", `{"domain":"b.example.com"}`); code != 409 {
		t.Fatal("çakışma:", code)
	}
	if len(e.prov.depro) != 1 || e.prov.depro[0] != "b.example.com" {
		t.Fatalf("sahipsiz site geri alınmalı: %v", e.prov.depro)
	}

	// ajanın kurulumdan önceki retleri sözleşmedeki kodla döner, işaret metinden atılır
	e.prov.onSite = nil
	for _, c := range []struct {
		err  error
		want int
		msg  string
	}{
		{sites.CatalogConflictf("c.example.com zaten bir sitenin alt alan adı / park / ek alan adı olarak kullanılıyor"), 409, "alt alan adı"},
		{sites.CatalogRefusedf("Nextcloud kurulamaz: PHP 8.3 gerekir"), 400, "kurulamaz"},
		{fmt.Errorf("kurulum süresi doldu; yapılanlar geri alındı"), 500, "kurulum başarısız: kurulum süresi doldu"},
	} {
		e.prov.fail = c.err.Error()
		code, m := e.install("static-soon", `{"domain":"c.example.com"}`)
		msg := fmt.Sprint(m["error"])
		if code != c.want || !strings.Contains(msg, c.msg) || strings.Contains(msg, "[katalog:") {
			t.Errorf("%v: %d %q", c.err, code, msg)
		}
	}
	e.prov.fail = ""
	if l, _ := e.st.ListSites(); len(l) != 1 { // yalnız çakışma testindeki b.example.com
		t.Fatalf("reddedilen kurulum site kaydı bırakmamalı: %+v", l)
	}

	// sunucu uygun değilse ajan çağrılmaz, nedenler döner
	e2 := newCatEnv(t, &sites.CatalogEnv{Composer: true, Unzip: true, Modules: map[string][]string{"8.2": {"curl"}}})
	code, m = e2.install("nextcloud", `{"domain":"a.example.com"}`)
	if code != 400 || len(m["blockers"].([]any)) == 0 || len(e2.prov.installs) != 0 {
		t.Fatalf("%d %v", code, m)
	}
	// ajan yokken (dry-run) kurulum açıkça reddedilir
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/catalog/static-soon/install", `{"domain":"a.example.com"}`, ck); r.Code != 500 || !strings.Contains(r.Body.String(), "dry-run") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if l, _ := st.ListSites(); len(l) != 0 {
		t.Fatal("dry-run site oluşturmamalı")
	}
}

func TestCatalogPermissions(t *testing.T) {
	e := newCatEnv(t, goodEnv())
	site, _ := e.st.CreateSite("own.example.com", "static", "active", 0, "", "")
	mkUser := func(body string) {
		if rr := do(t, e.h, "POST", "/api/v1/users", body, e.ck); rr.Code != 201 {
			t.Fatal(rr.Code, rr.Body)
		}
	}
	mkUser(fmt.Sprintf(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[%d]}`, site.ID))
	mkUser(`{"username":"izleyici","password":"uzun-bir-parola-1","role":"viewer"}`)
	login := func(u string) []*http.Cookie {
		return do(t, e.h, "POST", "/api/v1/login", `{"username":"`+u+`","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	}
	cli, view := login("musteri"), login("izleyici")
	post := `{"domain":"x.example.com","dry_run":true}`
	for _, c := range []struct {
		name   string
		ck     []*http.Cookie
		method string
		path   string
		want   int
	}{
		{"müşteri liste", cli, "GET", "/api/v1/catalog", 403},
		{"müşteri kurulum", cli, "POST", "/api/v1/catalog/static-soon/install", 403},
		{"izleyici liste", view, "GET", "/api/v1/catalog", 200},
		{"izleyici kurulum", view, "POST", "/api/v1/catalog/static-soon/install", 403},
		{"yönetici kurulum", e.ck, "POST", "/api/v1/catalog/static-soon/install", 200},
	} {
		body := ""
		if c.method == "POST" {
			body = post
		}
		if got := do(t, e.h, c.method, c.path, body, c.ck).Code; got != c.want {
			t.Errorf("%s: %d", c.name, got)
		}
	}
	mkTok := func(body string) string {
		rr := do(t, e.h, "POST", "/api/v1/tokens", body, e.ck)
		if rr.Code != 201 {
			t.Fatalf("%s: %d %s", body, rr.Code, rr.Body)
		}
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	full := mkTok(`{"name":"tam","scope":"full"}`)
	read := mkTok(`{"name":"oku","scope":"read"}`)
	sitesR := mkTok(`{"name":"siteoku","scope":"custom","perms":{"sites":"read"}}`)
	sitesW := mkTok(`{"name":"siteyaz","scope":"custom","perms":{"sites":"write"}}`)
	mailW := mkTok(`{"name":"posta","scope":"custom","perms":{"mail":"write"}}`)
	scoped := mkTok(fmt.Sprintf(`{"name":"tek","scope":"full","sites":[%d]}`, site.ID))
	for _, c := range []struct {
		name, tok, method, path string
		want                    int
	}{
		{"tam liste", full, "GET", "/api/v1/catalog", 200},
		{"tam kurulum", full, "POST", "/api/v1/catalog/static-soon/install", 200},
		{"salt okunur liste", read, "GET", "/api/v1/catalog", 200},
		{"salt okunur kurulum", read, "POST", "/api/v1/catalog/static-soon/install", 403},
		{"siteler:oku liste", sitesR, "GET", "/api/v1/catalog", 200},
		{"siteler:oku kurulum", sitesR, "POST", "/api/v1/catalog/static-soon/install", 403},
		{"siteler:yaz kurulum", sitesW, "POST", "/api/v1/catalog/static-soon/install", 200},
		{"yalnız posta liste", mailW, "GET", "/api/v1/catalog", 403},
		{"yalnız posta kurulum", mailW, "POST", "/api/v1/catalog/static-soon/install", 403},
		{"tek siteye kısıtlı liste", scoped, "GET", "/api/v1/catalog", 403},
		{"tek siteye kısıtlı kurulum", scoped, "POST", "/api/v1/catalog/static-soon/install", 403},
	} {
		body := ""
		if c.method == "POST" {
			body = post
		}
		if got := bearer(e.h, c.method, c.path, body, c.tok).Code; got != c.want {
			t.Errorf("%s: %d", c.name, got)
		}
	}
	if len(e.prov.installs) != 0 {
		t.Fatal("önizleme istekleri kurulum yapmamalı")
	}
}

func TestCatalogRoutesInOpenAPI(t *testing.T) {
	for _, p := range []string{"/api/v1/catalog", "/api/v1/catalog/nextcloud/install"} {
		if got := resourceOf(p); got != "sites" {
			t.Errorf("%s: %q", p, got)
		}
	}
	e := newCatEnv(t, nil)
	body := do(t, e.h, "GET", "/api/v1/openapi.json", "", e.ck).Body.String()
	for _, want := range []string{"/api/v1/catalog", "/api/v1/catalog/{id}/install"} {
		if !strings.Contains(body, want) {
			t.Errorf("%s OpenAPI belgesinde yok", want)
		}
	}
}
