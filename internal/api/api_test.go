package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func do(t *testing.T, h http.Handler, method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == "DELETE" {
		req.Header.Set("X-Requested-With", "x")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestFlow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(st, sites.DryRun{}).Handler()

	if rr := do(t, h, "GET", "/api/v1/sites", "", nil); rr.Code != 401 {
		t.Fatalf("auth olmadan 401 beklenirdi: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"short"}`, nil); rr.Code != 400 {
		t.Fatalf("zayıf parola 400: %d", rr.Code)
	}
	rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil)
	if rr.Code != 201 {
		t.Fatalf("setup: %d %s", rr.Code, rr.Body)
	}
	ck := rr.Result().Cookies()
	if rr := do(t, h, "POST", "/api/v1/setup", `{"username":"x2x","password":"correct-horse-battery"}`, nil); rr.Code != 409 {
		t.Fatalf("ikinci setup 409: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/login", `{"username":"admin","password":"yanlis-parola-1"}`, nil); rr.Code != 401 {
		t.Fatalf("yanlış parola 401: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"../etc","kind":"wordpress"}`, ck); rr.Code != 400 {
		t.Fatalf("path traversal domain reddedilmeli: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"Ornek.com","kind":"wordpress","admin_email":"a@b.com","dry_run":true}`, ck); rr.Code != 200 {
		t.Fatalf("dry-run: %d %s", rr.Code, rr.Body)
	}
	rr = do(t, h, "POST", "/api/v1/sites", `{"domain":"ornek.com","kind":"nextjs","repo_url":"https://github.com/o/app"}`, ck)
	if rr.Code != 201 {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"ornek.com","kind":"nextjs","repo_url":"https://github.com/o/app"}`, ck); rr.Code != 409 {
		t.Fatalf("duplicate 409: %d", rr.Code)
	}
	if rr := do(t, h, "DELETE", "/api/v1/sites/1?confirm_domain=ornek.com", "", ck); rr.Code != 200 {
		t.Fatalf("delete: %d", rr.Code)
	}
	// form-encoded POST (CSRF) engellenmeli
	req := httptest.NewRequest("POST", "/api/v1/login", strings.NewReader("a=b"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 415 {
		t.Fatalf("form post 415: %d", w.Code)
	}
}
