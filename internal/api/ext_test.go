package api

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type extProv struct {
	sites.DryRun
	ops []sites.ExtOp
}

func (e *extProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	e.ops = append(e.ops, op)
	return sites.ExtResult{Data: []byte(`{"ok":true}`)}, nil
}

func TestLimitsEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &extProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	if r := do(t, h, "GET", "/api/v1/sites/1/limits", "", ck); r.Code != 200 || !strings.Contains(r.Body.String(), "true") {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "PUT", "/api/v1/sites/1/limits", `{"max_children":999}`, ck); r.Code != 400 {
		t.Fatal("aralık dışı kabul edildi:", r.Code)
	}
	if r := do(t, h, "PUT", "/api/v1/sites/1/limits", `{"max_children":4,"db_connections":20}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	last := prov.ops[len(prov.ops)-1]
	if last.Op != "limits.set" || last.Domain != "a.example.com" || last.Num["max_children"] != 4 {
		t.Fatalf("%+v", last)
	}
	// a customer may read but never change limits
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri1","password":"correct-horse-battery","role":"client","sites":[1]}`, ck)
	cc := do(t, h, "POST", "/api/v1/login", `{"username":"musteri1","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "GET", "/api/v1/sites/1/limits", "", cc); r.Code != 200 {
		t.Fatal("müşteri okuyabilmeli:", r.Code)
	}
	if r := do(t, h, "PUT", "/api/v1/sites/1/limits", `{"max_children":64}`, cc); r.Code != 403 {
		t.Fatal("müşteri sınır değiştirememeli:", r.Code)
	}
	for _, p := range []string{"/api/v1/traffic", "/api/v1/services"} {
		if r := do(t, h, "GET", p, "", ck); r.Code != 200 {
			t.Fatal(p, r.Code)
		}
	}
}
