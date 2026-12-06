package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestSSLRetry(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"ssl.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Fatal("site oluşturulamadı:", r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", nil); r.Code != 401 {
		t.Fatal("oturumsuz:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/abc/ssl/retry", "{}", ck); r.Code != 400 {
		t.Fatal("geçersiz id:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/99/ssl/retry", "{}", ck); r.Code != 404 {
		t.Fatal("olmayan site:", r.Code)
	}
	n := len(prov.ops)
	r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck)
	if r.Code != 200 || len(prov.ops) != n+1 || prov.ops[n].Op != "ssl.retry" || prov.ops[n].Domain != "ssl.example.com" {
		t.Fatal(r.Code, r.Body, prov.ops)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck); r.Code != 429 {
		t.Fatal("hız sınırı:", r.Code)
	}
	if len(prov.ops) != n+1 {
		t.Fatal("sınırlı istek aracıya ulaştı")
	}
	// token: sessionOnly olduğundan tam yetkili token bile yapamaz
	rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"ajan","scope":"full"}`, ck)
	var out struct{ Token string }
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	req := httptest.NewRequest("POST", "/api/v1/sites/1/ssl/retry", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+out.Token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 && w.Code != 401 {
		t.Fatal("token ile yapılabildi:", w.Code)
	}
}

func TestSSLRetryResource(t *testing.T) {
	if got := resourceOf("/api/v1/sites/3/ssl/retry"); got != "server" {
		t.Fatal(got)
	}
}

func TestSSLListClientFiltered(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, &suspProv{}).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, adm); r.Code >= 300 {
		t.Fatal("site oluşturulamadı:", r.Code, r.Body)
	}
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[1]}`, adm)
	ck := do(t, h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	if r := do(t, h, "GET", "/api/v1/ssl", "", ck); r.Code != 200 {
		t.Fatal("müşteri ssl okuyamadı:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck); r.Code != 403 {
		t.Fatal("müşteri yeniden deneyemez:", r.Code)
	}
}

// sslProv: ssl.retry hatasını ve takma ad listesini taklit eder.
type sslProv struct {
	suspProv
	aliases []string
	certs   []sites.CertInfo
}

func (p *sslProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	if op.Op == "domains.list" {
		var al []map[string]string
		for _, a := range p.aliases {
			al = append(al, map[string]string{"alias": a})
		}
		b, _ := json.Marshal(al)
		return sites.ExtResult{Data: b}, nil
	}
	return p.suspProv.Ext(op)
}
func (p *sslProv) SSL() ([]sites.CertInfo, error) { return p.certs, nil }

func newSSLEnv(t *testing.T, prov *sslProv) (http.Handler, []*http.Cookie) {
	t.Helper()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, d := range []string{"ssl-a.example.com", "ssl-b.example.com"} {
		if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
			t.Fatal("site oluşturulamadı:", r.Code, r.Body)
		}
	}
	return h, ck
}

func TestSSLRetryFailureKeepsQuota(t *testing.T) {
	prov := &sslProv{}
	h, ck := newSSLEnv(t, prov)
	prov.fail = true
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck); r.Code != 400 {
		t.Fatal("hata bekleniyordu:", r.Code)
	}
	prov.fail = false
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck); r.Code != 200 {
		t.Fatal("başarısız denemeden sonra kota tükenmemeli:", r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck); r.Code != 429 {
		t.Fatal("başarılı denemeden sonra 429 bekleniyordu:", r.Code)
	}
}

func TestSSLRetrySuspendedAndAlias(t *testing.T) {
	prov := &sslProv{aliases: []string{"eski.example.org"}}
	h, ck := newSSLEnv(t, prov)
	// takma ad: kendi anahtarı; birincil alan adını engellemez
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", `{"domain":"eski.example.org"}`, ck); r.Code != 200 {
		t.Fatal("takma ad:", r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", `{"domain":"eski.example.org"}`, ck); r.Code != 429 {
		t.Fatal("takma ad hız sınırı:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", "{}", ck); r.Code != 200 {
		t.Fatal("birincil alan adı takma adla engellenmemeli:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/ssl/retry", `{"domain":"baska.example.net"}`, ck); r.Code != 400 {
		t.Fatal("yabancı alan adı:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/2/suspend", "{}", ck); r.Code != 200 {
		t.Fatal("askıya alma:", r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/sites/2/ssl/retry", "{}", ck); r.Code != 400 {
		t.Fatal("askıdaki site 400 olmalı:", r.Code)
	}
}

func TestSSLListClientCannotSeeOthersAliases(t *testing.T) {
	prov := &sslProv{aliases: []string{"eski.example.org"}, certs: []sites.CertInfo{
		{Domain: "ssl-a.example.com", Status: "valid"},
		{Domain: "eski.example.org", Status: "pending"},
		{Domain: "ssl-b.example.com", Status: "valid"},
	}}
	h, adm := newSSLEnv(t, prov)
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[2]}`, adm)
	ck := do(t, h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	r := do(t, h, "GET", "/api/v1/ssl", "", ck)
	// takma ad listesi her siteye aynı döndüğünden yalnızca kendi sitesi + dönen takma ad görünür; site 1 görünmemeli
	if strings.Contains(r.Body.String(), "ssl-a.example.com") {
		t.Fatal("başka müşterinin sertifikası sızdı:", r.Body)
	}
	if !strings.Contains(r.Body.String(), "ssl-b.example.com") {
		t.Fatal("kendi sertifikası yok:", r.Body)
	}
}
