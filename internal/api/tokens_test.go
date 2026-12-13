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

func bearer(h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestTokens(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, scanProv{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	mk := func(scope string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"ajan","scope":"`+scope+`"}`, ck)
		if rr.Code != 201 {
			t.Fatalf("token oluşturma: %d %s", rr.Code, rr.Body)
		}
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if !strings.HasPrefix(out.Token, "bk_") || len(out.Token) < 40 {
			t.Fatalf("token biçimi: %q", out.Token)
		}
		return out.Token
	}
	read, full := mk("read"), mk("full")

	// the secret is shown once and never listed
	if rr := do(t, h, "GET", "/api/v1/tokens", "", ck); strings.Contains(rr.Body.String(), read) || !strings.Contains(rr.Body.String(), `"scope":"read"`) {
		t.Fatalf("liste gizli değeri içermemeli: %s", rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"x","scope":"admin"}`, ck); rr.Code != 400 {
		t.Fatalf("geçersiz scope 400: %d", rr.Code)
	}

	// read token: may read and scan, may not change anything
	if rr := bearer(h, "GET", "/api/v1/sites", "", read); rr.Code != 200 {
		t.Fatalf("read token GET: %d", rr.Code)
	}
	if rr := bearer(h, "POST", "/api/v1/sites", `{"domain":"a.com","kind":"static"}`, read); rr.Code != 403 {
		t.Fatalf("read token POST 403: %d", rr.Code)
	}
	// full token: may change sites (no CSRF header needed for bearer), cannot manage tokens or secrets
	if rr := bearer(h, "POST", "/api/v1/sites", `{"domain":"a.com","kind":"wordpress","admin_email":"a@b.com"}`, full); rr.Code != 201 {
		t.Fatalf("full token POST: %d %s", rr.Code, rr.Body)
	}
	if rr := bearer(h, "POST", "/api/v1/sites/1/scan", `{}`, read); rr.Code != 200 {
		t.Fatalf("read token scan: %d %s", rr.Code, rr.Body)
	}
	if rr := bearer(h, "DELETE", "/api/v1/sites/1", "", read); rr.Code != 403 {
		t.Fatalf("read token DELETE 403: %d", rr.Code)
	}
	for _, c := range []struct{ m, p, b string }{
		{"POST", "/api/v1/tokens", `{"name":"evil","scope":"full"}`},
		{"GET", "/api/v1/tokens", ""},
		{"PUT", "/api/v1/vuln/key", `{"key":"abcdef0123456789abcdef"}`},
	} {
		if rr := bearer(h, c.m, c.p, c.b, full); rr.Code != 403 {
			t.Errorf("full token %s %s 403 olmalı: %d", c.m, c.p, rr.Code)
		}
	}
	// bad token, and revocation
	if rr := bearer(h, "GET", "/api/v1/sites", "", "bk_nope"); rr.Code != 401 {
		t.Fatalf("kötü token 401: %d", rr.Code)
	}
	if rr := do(t, h, "DELETE", "/api/v1/tokens/1", "", ck); rr.Code != 200 {
		t.Fatalf("iptal: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/sites", "", read); rr.Code != 401 {
		t.Fatalf("iptal edilen token 401: %d", rr.Code)
	}
	// audit names the token as the actor
	if rr := do(t, h, "GET", "/api/v1/audit", "", ck); !strings.Contains(rr.Body.String(), "token:ajan") {
		t.Errorf("denetim kaydı token'ı göstermeli: %s", rr.Body)
	}
	_ = sites.DryRun{}
}

func TestSiteScopedToken(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, scanProv{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, d := range []string{"a.com", "b.com"} {
		if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"static"}`, ck); rr.Code != 201 {
			t.Fatalf("site: %d %s", rr.Code, rr.Body)
		}
	}
	mk := func(body string, want int) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, ck)
		if rr.Code != want {
			t.Fatalf("%s -> %d %s", body, rr.Code, rr.Body)
		}
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	mk(`{"name":"x","scope":"full","sites":[]}`, 400)
	mk(`{"name":"x","scope":"full","sites":[9999]}`, 400)
	full := mk(`{"name":"k","scope":"full","sites":[1,1]}`, 201)
	read := mk(`{"name":"r","scope":"read","sites":[1]}`, 201)
	custom := mk(`{"name":"c","scope":"custom","perms":{"sites":"read","server":"read"},"sites":[1]}`, 201)
	open := mk(`{"name":"o","scope":"full"}`, 201)

	if rr := bearer(h, "GET", "/api/v1/sites", "", full); !strings.Contains(rr.Body.String(), "a.com") || strings.Contains(rr.Body.String(), "b.com") {
		t.Fatalf("yalnızca a.com görünmeli: %s", rr.Body)
	}
	if rr := bearer(h, "GET", "/api/v1/sites", "", open); !strings.Contains(rr.Body.String(), "b.com") {
		t.Fatalf("kısıtsız token tüm siteleri görmeli: %s", rr.Body)
	}
	for _, p := range []string{"files", "backups", "cron", "db", "scan", "php"} {
		if rr := bearer(h, "GET", "/api/v1/sites/2/"+p, "", full); rr.Code != 403 {
			t.Errorf("site 2 %s 403 olmalı: %d", p, rr.Code)
		}
	}
	if rr := bearer(h, "GET", "/api/v1/sites/1/backups", "", full); rr.Code != 200 {
		t.Errorf("site 1 backups: %d %s", rr.Code, rr.Body)
	}
	for _, c := range []struct{ m, p string }{{"POST", "/api/v1/sites"}, {"DELETE", "/api/v1/sites/1"}, {"GET", "/api/v1/system/usage"}, {"GET", "/api/v1/audit"}} {
		if rr := bearer(h, c.m, c.p, `{}`, full); rr.Code != 403 {
			t.Errorf("%s %s 403 olmalı: %d", c.m, c.p, rr.Code)
		}
	}
	if rr := bearer(h, "GET", "/api/v1/sites/1/backups", "", read); rr.Code != 200 {
		t.Errorf("read izinli site: %d", rr.Code)
	}
	if rr := bearer(h, "POST", "/api/v1/sites/1/backups", `{}`, read); rr.Code != 403 {
		t.Errorf("read yazamaz: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/updates", "", custom); rr.Code != 403 {
		t.Errorf("custom+kısıt global uç 403: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/me", "", full); !strings.Contains(rr.Body.String(), `"sites":[1]`) {
		t.Errorf("me sites: %s", rr.Body)
	}
	lst := do(t, h, "GET", "/api/v1/tokens", "", ck).Body.String()
	if !strings.Contains(lst, `"sites":[1]`) || strings.Contains(lst, full) {
		t.Errorf("token listesi: %s", lst)
	}

	// site silinince token hiçbir siteye erişemez (boş liste != kısıtsız)
	if rr := do(t, h, "DELETE", "/api/v1/sites/1?confirm_domain=a.com", "", ck); rr.Code != 200 {
		t.Fatalf("site silme: %d %s", rr.Code, rr.Body)
	}
	if rr := bearer(h, "GET", "/api/v1/sites", "", full); strings.Contains(rr.Body.String(), "domain") {
		t.Errorf("boş kapsam site göstermemeli: %s", rr.Body)
	}
	if rr := bearer(h, "GET", "/api/v1/sites/2/files", "", full); rr.Code != 403 {
		t.Errorf("boş kapsam 403: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"c.com","kind":"static"}`, ck); rr.Code != 201 {
		t.Fatalf("yeni site: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/sites/1/backups", "", full); rr.Code != 403 {
		t.Errorf("yeniden kullanılan id erişim vermemeli: %d", rr.Code)
	}
}
