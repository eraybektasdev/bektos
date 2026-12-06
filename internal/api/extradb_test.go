package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type extraProv struct {
	sites.DryRun
	ops []sites.ExtraDBOp
}

func (p *extraProv) ExtraDB(domain string, op sites.ExtraDBOp) (sites.ExtraDBResult, error) {
	p.ops = append(p.ops, op)
	r := sites.ExtraDBResult{DBs: []sites.ExtraDBInfo{{Name: "shop", DB: "wabc_shop", User: "wabc_shop"}}, Max: 5}
	if op.Op == "create" || op.Op == "reset_password" {
		r.Password = "gizli-parola-xyz"
	}
	return r, nil
}

func TestExtraDBAPI(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &extraProv{}
	h := New(st, prov).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	stc, _ := st.CreateSite("s.example.com", "static", "active", 0, "", "")
	base := fmt.Sprintf("/api/v1/sites/%d/db/extra", a.ID)

	rr := do(t, h, "POST", base, `{"name":"shop"}`, adm)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "gizli-parola-xyz") || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s %v", rr.Code, rr.Body, rr.Header())
	}
	if rr = do(t, h, "GET", base, "", adm); rr.Code != 200 || strings.Contains(rr.Body.String(), "password") {
		t.Fatalf("liste parola içermemeli: %d %s", rr.Code, rr.Body)
	}
	n := len(prov.ops)
	for _, bad := range []string{`{"name":"A"}`, `{"name":"a;b"}`, "{\"name\":\"a`b\"}", `{"name":""}`, `{"name":"abcdefghijklmnopq"}`, `{"name":"mysql"}`} {
		if rr = do(t, h, "POST", base, bad, adm); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("geçersiz ad agent'a ulaştı")
	}
	if rr = do(t, h, "POST", base+"/shop/password", `{}`, adm); rr.Code != 200 || !strings.Contains(rr.Body.String(), "password") {
		t.Fatal(rr.Code)
	}
	if rr = do(t, h, "DELETE", base+"/shop", "", adm); rr.Code != 400 {
		t.Fatalf("confirm olmadan silinmemeli: %d", rr.Code)
	}
	if rr = do(t, h, "DELETE", base+"/shop?confirm=other", "", adm); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr = do(t, h, "DELETE", base+"/shop?confirm=shop", "", adm); rr.Code != 200 || prov.ops[len(prov.ops)-1].Op != "delete" {
		t.Fatal(rr.Code)
	}
	if rr = do(t, h, "GET", fmt.Sprintf("/api/v1/sites/%d/db/extra", stc.ID), "", adm); rr.Code != 400 {
		t.Fatalf("statik site: %d", rr.Code)
	}
	rows, _ := st.ListAudit(30)
	seen := false
	for _, e := range rows {
		if strings.Contains(e.Detail+e.Action, "gizli-parola") {
			t.Fatal("parola audit günlüğüne yazılmış")
		}
		if e.Action == "db.extra.create" {
			seen = true
		}
	}
	if !seen {
		t.Error("audit kaydı yok")
	}

	// tokens: read only; even a custom database read+write token cannot mutate (session only)
	mk := func(body string) string {
		tk := do(t, h, "POST", "/api/v1/tokens", body, adm).Body.String()
		i := strings.Index(tk, `"token":"`)
		return tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	}
	try := func(token, m, p string) int {
		req := httptest.NewRequest(m, p, strings.NewReader(`{"name":"shop"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "x")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	for _, token := range []string{mk(`{"name":"r","scope":"read"}`), mk(`{"name":"f","scope":"full"}`)} {
		if try(token, "GET", base) != 200 {
			t.Error("token listeyi okuyabilmeli")
		}
		for _, m := range [][2]string{{"POST", base}, {"POST", base + "/shop/password"}, {"DELETE", base + "/shop?confirm=shop"}} {
			if c := try(token, m[0], m[1]); c != 403 && c != 401 {
				t.Errorf("%v token ile yapılabildi: %d", m, c)
			}
		}
	}
	_ = http.StatusOK
}

func TestExtraDBSuspended(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &extraProv{}
	h := New(st, prov).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	_ = st.SetSiteStatus(a.ID, "suspended")
	base := fmt.Sprintf("/api/v1/sites/%d/db", a.ID)
	n := len(prov.ops)
	for _, c := range [][3]string{{"POST", base + "/extra", `{"name":"x"}`}, {"POST", base + "/extra/x/password", `{}`}, {"DELETE", base + "/extra/x?confirm=x", ""}, {"POST", base + "/clean", `{"op":"spam"}`}} {
		if rr := do(t, h, c[0], c[1], c[2], adm); rr.Code != 400 {
			t.Errorf("%s %s: %d", c[0], c[1], rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("askıdaki site için agent çağrıldı")
	}
	if rr := do(t, h, "GET", base+"/extra", "", adm); rr.Code != 200 {
		t.Fatalf("liste okunabilmeli: %d", rr.Code)
	}
}
