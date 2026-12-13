package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// Denetim TEST-GAP-perms: yetki katmanı (roleAllows / resellerAllows / permAllows / siteScopeAllows) kayıtlı TÜM
// rotalar üzerinde sınanır. Yeni bir uç eklenip izin tablosunda unutulursa bu dosyadaki testler kırılır ve geliştiriciyi
// uç için bilinçli bir karar vermeye zorlar. Rotalar OpenAPI belgesinden okunur (recMux her kaydı tutar); yetki
// katmanı, işleyicisi yerine 204 dönen bir nöbetçi ile gerçek `s.auth` üzerinden denenir: yan etki yoktur.

type routeDef struct{ Method, Pattern string }

func (r routeDef) String() string { return r.Method + " " + r.Pattern }

// publicRoutes: s.auth ARKASINDA olmayan tek uçlar (kimlik doğrulaması kendi içlerinde: kurulum belirteci, parola, kanca gizi).
var publicRoutes = map[string]bool{
	"GET /api/v1/health": true, "GET /api/v1/setup": true, "POST /api/v1/setup": true, "POST /api/v1/login": true,
	"POST /api/v1/hooks/deploy/{id}": true, "GET /api/v1/openapi.json": true,
}

// adminOnlyRoutes: resourceOf'un "" döndürdüğü (özel izinli token'ın ASLA erişemediği) kimlik doğrulamalı uçlar.
// Yeni bir uç buraya girmeden resourceOf eşlemesi (ya da bilinçli "yalnız yönetici" kararı) olmadan eklenemez.
var adminOnlyRoutes = []string{
	"DELETE /api/v1/adminer", "DELETE /api/v1/assistant", "DELETE /api/v1/packages/{pid}", "DELETE /api/v1/reseller/customers/{uid}",
	"DELETE /api/v1/resellers/{rid}", "DELETE /api/v1/tokens/{id}", "DELETE /api/v1/users/{uid}", "DELETE /api/v1/users/{uid}/sessions",
	"DELETE /api/v1/users/{uid}/sessions/{sid}",
	"GET /api/v1/adminer", "GET /api/v1/assistant", "GET /api/v1/logins", "GET /api/v1/packages", "GET /api/v1/reseller",
	"GET /api/v1/reseller/customers", "GET /api/v1/resellers", "GET /api/v1/resellers/{rid}", "GET /api/v1/tokens",
	"GET /api/v1/tokens/resources", "GET /api/v1/users", "GET /api/v1/users/{uid}/logins", "GET /api/v1/users/{uid}/sessions",
	"GET /api/v1/wizard/options", "GET /api/v1/wp/update-policy",
	"PATCH /api/v1/reseller", "PATCH /api/v1/reseller/customers/{uid}", "PATCH /api/v1/resellers/{rid}", "PATCH /api/v1/tokens/{id}",
	"PATCH /api/v1/users/{uid}",
	"POST /api/v1/2fa/disable", "POST /api/v1/2fa/enable", "POST /api/v1/2fa/setup", "POST /api/v1/adminer", "POST /api/v1/assistant/chat",
	"POST /api/v1/impersonate/stop", "POST /api/v1/logout", "POST /api/v1/packages", "POST /api/v1/password",
	"POST /api/v1/reseller/customers", "POST /api/v1/resellers", "POST /api/v1/tokens", "POST /api/v1/users",
	"POST /api/v1/users/{uid}/impersonate", "POST /api/v1/users/{uid}/resume", "POST /api/v1/users/{uid}/suspend",
	"PUT /api/v1/assistant", "PUT /api/v1/reseller/customers/{uid}/sites", "PUT /api/v1/users/{uid}/package",
	"PUT /api/v1/users/{uid}/sites", "PUT /api/v1/vuln/key", "PUT /api/v1/wp/update-policy",
}

type permEnv struct {
	t      *testing.T
	s      *Server
	real   http.Handler // gerçek yönlendirici (kimliksiz istek denemeleri için)
	gate   *http.ServeMux
	routes []routeDef
	siteA  int64 // müşterinin sitesi (ve site kısıtlı token'ın sitesi)
	siteB  int64 // kimsenin olmayan başka bir site
	siteR  int64 // bayinin sitesi
	ck     map[string]*http.Cookie
}

func newPermEnv(t *testing.T) *permEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, sites.DryRun{})
	e := &permEnv{t: t, s: s, real: s.Handler(), gate: http.NewServeMux(), ck: map[string]*http.Cookie{}}

	rr := do(t, e.real, "GET", "/api/v1/openapi.json", "", nil)
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &doc); err != nil || len(doc.Paths) == 0 {
		t.Fatalf("rotalar okunamadı: %v", err)
	}
	for p, ops := range doc.Paths {
		for m := range ops {
			e.routes = append(e.routes, routeDef{strings.ToUpper(m), p})
		}
	}
	sort.Slice(e.routes, func(i, j int) bool { return e.routes[i].String() < e.routes[j].String() })

	sentinel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, r := range e.routes {
		if !publicRoutes[r.String()] {
			e.gate.Handle(r.String(), s.auth(sentinel))
		}
	}

	mk := func(name, role string) *store.User {
		u, err := st.CreateUser(name, "x", role)
		if err != nil {
			t.Fatal(err)
		}
		tok := newToken()
		if err := st.CreateSession(hashToken(tok), u.ID, time.Hour); err != nil {
			t.Fatal(err)
		}
		e.ck[name] = &http.Cookie{Name: cookieName, Value: tok}
		return u
	}
	site := func(d string) int64 {
		x, err := st.CreateSite(d, "static", "active", 0, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return x.ID
	}
	e.siteA, e.siteB, e.siteR = site("a.example.com"), site("b.example.com"), site("r.example.com")
	mk("admin", "admin")
	mk("viewer", "viewer")
	cl := mk("client", "client")
	if err := st.SetUserSites(cl.ID, []int64{e.siteA}); err != nil {
		t.Fatal(err)
	}
	ru, err := st.CreateReseller("reseller", "x", "", store.ResellerLimits{MaxSites: 5, MaxClients: 5}, store.Brand{})
	if err != nil {
		t.Fatal(err)
	}
	tok := newToken()
	if err := st.CreateSession(hashToken(tok), ru.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	e.ck["reseller"] = &http.Cookie{Name: cookieName, Value: tok}
	if err := st.AssignSiteToReseller(e.siteR, ru.ID); err != nil {
		t.Fatal(err)
	}
	return e
}

// token: verilen kapsamda token açar ve düz değerini döndürür.
func (e *permEnv) token(scope string, perms map[string]string, siteIDs []int64) string {
	e.t.Helper()
	raw := newToken()
	tk, err := e.s.st.CreateToken("t-"+scope, hashToken(raw), scope)
	if err != nil {
		e.t.Fatal(err)
	}
	if perms != nil {
		if err := e.s.st.SetTokenPerms(tk.ID, perms); err != nil {
			e.t.Fatal(err)
		}
	}
	if siteIDs != nil {
		if err := e.s.st.SetTokenSites(tk.ID, siteIDs); err != nil {
			e.t.Fatal(err)
		}
	}
	return raw
}

// concrete: {id} yerine verilen site kimliği, diğer yer tutucular yerine "x".
func concrete(pattern string, id int64) string {
	p := strings.ReplaceAll(pattern, "{id}", strconv.FormatInt(id, 10))
	for {
		i := strings.Index(p, "{")
		if i < 0 {
			return p
		}
		j := strings.Index(p[i:], "}")
		p = p[:i] + "x" + p[i+j+1:]
	}
}

type cred struct{ cookie, bearer string }

// pass: istek yetki katmanından geçip nöbetçiye ulaştı mı.
func (e *permEnv) pass(c cred, r routeDef, id int64) bool {
	e.t.Helper()
	path := concrete(r.Pattern, id)
	req := httptest.NewRequest(r.Method, path, strings.NewReader(""))
	req.Header.Set("Content-Type", "application/json")
	if c.cookie != "" {
		req.AddCookie(e.ck[c.cookie])
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	w := httptest.NewRecorder()
	e.gate.ServeHTTP(w, req)
	switch w.Code {
	case http.StatusNoContent:
		return true
	case http.StatusForbidden, http.StatusUnauthorized:
		return false
	}
	e.t.Fatalf("%s %s: beklenmeyen yanıt %d %s", r.Method, path, w.Code, w.Body)
	return false
}

func (e *permEnv) authRoutes() []routeDef {
	var out []routeDef
	for _, r := range e.routes {
		if !publicRoutes[r.String()] {
			out = append(out, r)
		}
	}
	return out
}

func seg1(pattern string) string {
	p := strings.TrimPrefix(pattern, "/api/v1/")
	s, _, _ := strings.Cut(p, "/")
	return s
}

func isGet(m string) bool { return m == "GET" || m == "HEAD" }

var ownAccount = map[string]bool{
	"POST /api/v1/logout": true, "GET /api/v1/me": true, "POST /api/v1/password": true, "POST /api/v1/impersonate/stop": true,
	"POST /api/v1/2fa/setup": true, "POST /api/v1/2fa/enable": true, "POST /api/v1/2fa/disable": true,
}

func ownAcct(r routeDef) bool {
	return ownAccount[r.String()] || strings.HasPrefix(r.Pattern, "/api/v1/me/")
}

// Her kayıtlı uç kimliksiz istekte 401 vermeli (yeni bir ucun s.auth sarmalayıcısını unutması).
func TestEveryRouteRequiresAuthentication(t *testing.T) {
	e := newPermEnv(t)
	if len(e.routes) < 150 {
		t.Fatalf("rota sayısı beklenenden az: %d", len(e.routes))
	}
	for _, r := range e.authRoutes() {
		req := httptest.NewRequest(r.Method, concrete(r.Pattern, e.siteA), strings.NewReader(""))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "x")
		w := httptest.NewRecorder()
		e.real.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s kimliksiz istekte %d döndü (401 beklenir): s.auth ile sarılmamış olabilir", r, w.Code)
		}
	}
	for p := range publicRoutes {
		found := false
		for _, r := range e.routes {
			found = found || r.String() == p
		}
		if !found {
			t.Errorf("publicRoutes listesinde kayıtlı olmayan uç: %s", p)
		}
	}
}

// Yeni uç resourceOf'ta unutulursa ya da özel token'a yanlış kaynak düşerse kırılır.
func TestResourceOfClassifiesEveryRoute(t *testing.T) {
	e := newPermEnv(t)
	golden := map[string]bool{}
	for _, g := range adminOnlyRoutes {
		golden[g] = true
	}
	seen := map[string]bool{}
	for _, r := range e.authRoutes() {
		seen[r.String()] = true
		res := resourceOf(concrete(r.Pattern, e.siteA))
		switch {
		case res == "":
			if !golden[r.String()] {
				t.Errorf("%s: resourceOf \"\" döndürüyor (özel token'a kapalı) ama adminOnlyRoutes'ta yok; ucu resourceOf'a ekleyin ya da bilinçli olarak adminOnlyRoutes'a alın", r)
			}
		case res == "open":
		case validResource(res):
			if golden[r.String()] {
				t.Errorf("%s: adminOnlyRoutes'ta ama resourceOf %q döndürüyor; listeyi güncelleyin", r, res)
			}
		default:
			t.Errorf("%s: resourceOf bilinmeyen kaynak döndürdü: %q", r, res)
		}
	}
	for g := range golden {
		if !seen[g] {
			t.Errorf("adminOnlyRoutes'ta kayıtlı olmayan eski uç: %s", g)
		}
	}
}

func TestAdminSessionPassesEverywhere(t *testing.T) {
	e := newPermEnv(t)
	for _, r := range e.authRoutes() {
		if !e.pass(cred{cookie: "admin"}, r, e.siteA) {
			t.Errorf("yönetici oturumu reddedildi: %s", r)
		}
	}
}

func TestViewerSessionIsReadOnly(t *testing.T) {
	e := newPermEnv(t)
	c := cred{cookie: "viewer"}
	for _, r := range e.authRoutes() {
		got := e.pass(c, r, e.siteA)
		switch {
		case ownAcct(r), r.String() == "POST /api/v1/notifications/read":
			if !got {
				t.Errorf("izleyici kendi hesap ucunu kullanamadı: %s", r)
			}
		case !isGet(r.Method):
			if got {
				t.Errorf("izleyici yazma ucuna eriştı: %s", r)
			}
		case strings.HasSuffix(r.Pattern, "/files/content") || strings.HasSuffix(r.Pattern, "/download") || strings.HasSuffix(r.Pattern, "/dump/download"):
			if got {
				t.Errorf("izleyici dosya içeriği/indirme ucuna eriştı: %s", r)
			}
		case seg1(r.Pattern) == "users" || seg1(r.Pattern) == "tokens" || seg1(r.Pattern) == "logins" || strings.HasPrefix(seg1(r.Pattern), "reseller"):
			if got && !ownAcct(r) {
				t.Errorf("izleyici hesap/token/bayi ucunu okudu: %s", r)
			}
		}
	}
	if !e.pass(c, routeDef{"GET", "/api/v1/sites"}, 0) || !e.pass(c, routeDef{"GET", "/api/v1/system"}, 0) {
		t.Error("izleyici temel okuma uçlarına erişebilmeli")
	}
}

// Müşteri ve bayi: yalnız kendi siteleri; sunucu düzeyindeki hiçbir uca ve site oluşturma/silme/taşıma/askıya erişemez.
func TestClientAndResellerAreConfinedToOwnSites(t *testing.T) {
	e := newPermEnv(t)
	listOK := map[string]bool{"GET /api/v1/sites": true, "GET /api/v1/uptime": true, "GET /api/v1/traffic/sites": true, "GET /api/v1/ssl": true}
	// hostOnly: sahip olsa bile yönetici kararı. Bayi kendi sitesini silebilir (docs/bayiler.md); müşteri silemez.
	hostOnly := func(who string, r routeDef) bool {
		return strings.HasSuffix(r.Pattern, "/clone") || strings.HasSuffix(r.Pattern, "/push") ||
			strings.HasSuffix(r.Pattern, "/suspend") || strings.HasSuffix(r.Pattern, "/resume") ||
			(who == "client" && r.String() == "DELETE /api/v1/sites/{id}")
	}
	for _, who := range []struct {
		name       string
		own, other int64
		extra      func(routeDef) bool // role özgü ek izinli uçlar
	}{
		{"client", e.siteA, e.siteB, func(routeDef) bool { return false }},
		{"reseller", e.siteR, e.siteA, func(r routeDef) bool {
			return r.String() == "POST /api/v1/sites" || r.String() == "GET /api/v1/wizard/options" ||
				r.Pattern == "/api/v1/reseller" || strings.HasPrefix(r.Pattern, "/api/v1/reseller/")
		}},
	} {
		c := cred{cookie: who.name}
		for _, r := range e.authRoutes() {
			inSite := strings.HasPrefix(r.Pattern, "/api/v1/sites/{id}")
			got := e.pass(c, r, who.own)
			switch {
			case ownAcct(r), strings.HasPrefix(r.Pattern, "/api/v1/me/"):
				if !got {
					t.Errorf("%s kendi hesap ucunu kullanamadı: %s", who.name, r)
				}
			case who.extra(r), listOK[r.String()]:
				if !got {
					t.Errorf("%s için izinli uç reddedildi: %s", who.name, r)
				}
			case !inSite:
				if got {
					t.Errorf("%s sunucu/yönetici düzeyi uca eriştı: %s", who.name, r)
				}
			case hostOnly(who.name, r):
				if got {
					t.Errorf("%s site oluşturma/silme/taşıma/askı ucuna eriştı: %s", who.name, r)
				}
			default:
				if !got {
					t.Errorf("%s kendi sitesinin ucuna erişemedi: %s", who.name, r)
				}
				if e.pass(c, r, who.other) {
					t.Errorf("%s BAŞKASININ sitesinin ucuna eriştı: %s", who.name, r)
				}
			}
		}
	}
	// bayi uçları müşteriye kapalı
	if e.pass(cred{cookie: "client"}, routeDef{"GET", "/api/v1/reseller/customers"}, 0) {
		t.Error("müşteri bayi uçlarına eriştı")
	}
	if e.pass(cred{cookie: "reseller"}, routeDef{"GET", "/api/v1/resellers"}, 0) {
		t.Error("bayi yönetici bayi listesine eriştı")
	}
}

func TestReadTokenCannotWrite(t *testing.T) {
	e := newPermEnv(t)
	c := cred{bearer: e.token("read", nil, nil)}
	for _, r := range e.authRoutes() {
		got := e.pass(c, r, e.siteA)
		scan := r.Method == "POST" && (strings.HasSuffix(r.Pattern, "/scan") || strings.HasSuffix(r.Pattern, "/malware-scan"))
		if !isGet(r.Method) && !scan && got {
			t.Errorf("salt okunur token yazdı: %s", r)
		}
		if isGet(r.Method) && !got {
			t.Errorf("salt okunur token okuyamadı: %s", r)
		}
	}
}

func TestFullTokenPassesAuthLayer(t *testing.T) {
	e := newPermEnv(t)
	c := cred{bearer: e.token("full", nil, nil)}
	for _, r := range e.authRoutes() {
		if !e.pass(c, r, e.siteA) {
			t.Errorf("tam yetkili token yetki katmanında reddedildi: %s", r)
		}
	}
}

// Özel izinli token: kaynak başına okuma/yazma; sunucu düzeyi ve hesap uçları hiçbir izinle açılmaz.
func TestCustomTokenMatrix(t *testing.T) {
	e := newPermEnv(t)
	// "sites" yazma: başka hiçbir kaynağa (dosya, veritabanı, yedek, e-posta, güvenlik duvarı, sunucu...) dokunamaz.
	c := cred{bearer: e.token("custom", map[string]string{"sites": "write"}, nil)}
	foreign := map[string]bool{"firewall": true, "mail": true, "dns": true, "apps": true, "system": true, "updates": true, "ssl": true,
		"audit": true, "notify": true, "notifications": true, "traffic": true, "services": true, "uptime": true, "remote": true,
		"security": true, "vuln": true}
	subForeign := map[string]bool{"files": true, "db": true, "backups": true, "ssl": true, "scan": true, "malware-scan": true, "quarantine": true, "core-repair": true}
	golden := map[string]bool{}
	for _, g := range adminOnlyRoutes {
		golden[g] = true
	}
	for _, r := range e.authRoutes() {
		got := e.pass(c, r, e.siteA)
		parts := strings.Split(strings.TrimPrefix(r.Pattern, "/api/v1/"), "/")
		forbidden := foreign[parts[0]] || golden[r.String()] ||
			(parts[0] == "sites" && len(parts) >= 3 && subForeign[parts[2]])
		if parts[0] == "me" || r.Pattern == "/api/v1/health" {
			forbidden = false
		}
		if forbidden && got {
			t.Errorf("yalnız 'sites' izinli token başka kaynağa eriştı: %s", r)
		}
		if !forbidden && strings.HasPrefix(r.Pattern, "/api/v1/sites") && !got {
			t.Errorf("'sites' yazma izinli token site ucuna erişemedi: %s", r)
		}
	}
	// "server" okuma: GET geçer, yazma geçmez; site uçları kapalı.
	c = cred{bearer: e.token("custom", map[string]string{"server": "read"}, nil)}
	for _, r := range e.authRoutes() {
		got := e.pass(c, r, e.siteA)
		res := resourceOf(concrete(r.Pattern, e.siteA))
		want := res == "open" || (res == "server" && isGet(r.Method))
		if got != want {
			t.Errorf("'server' okuma token'ı %s: geçti=%v beklenen=%v", r, got, want)
		}
	}
}

// Siteye kısıtlı token: yalnız kendi sitesi, site listesi ve açık uçlar; başka site, site oluşturma/silme ve sunucu uçları kapalı.
func TestSiteScopedTokenMatrix(t *testing.T) {
	e := newPermEnv(t)
	c := cred{bearer: e.token("full", nil, []int64{e.siteA})}
	for _, r := range e.authRoutes() {
		inSite := strings.HasPrefix(r.Pattern, "/api/v1/sites/{id}")
		got := e.pass(c, r, e.siteA)
		res := resourceOf(concrete(r.Pattern, e.siteA))
		hostOnly := strings.HasSuffix(r.Pattern, "/clone") || strings.HasSuffix(r.Pattern, "/push") ||
			strings.HasSuffix(r.Pattern, "/suspend") || strings.HasSuffix(r.Pattern, "/resume") || r.String() == "DELETE /api/v1/sites/{id}"
		switch {
		case res == "open", r.String() == "GET /api/v1/sites":
			if !got {
				t.Errorf("site kısıtlı token açık uca erişemedi: %s", r)
			}
		case !inSite:
			if got {
				t.Errorf("site kısıtlı token site dışı uca eriştı: %s", r)
			}
		case hostOnly:
			if got {
				t.Errorf("site kısıtlı token site oluşturma/silme/taşıma ucuna eriştı: %s", r)
			}
		default:
			if !got {
				t.Errorf("site kısıtlı token kendi sitesine erişemedi: %s", r)
			}
			if e.pass(c, r, e.siteB) {
				t.Errorf("site kısıtlı token BAŞKA siteye eriştı: %s", r)
			}
		}
	}
}
