package api

import (
	"path/filepath"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type appsProv struct {
	sites.DryRun
	ops []sites.AppOp
}

func (a *appsProv) Apps(op sites.AppOp) (sites.AppResult, error) {
	a.ops = append(a.ops, op)
	return sites.AppResult{Catalog: sites.AppCatalog()}, nil
}

func TestAppsEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &appsProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "GET", "/api/v1/apps", "", ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/apps", `{"app":"nope","domain":"a.example.com"}`, ck); r.Code != 400 {
		t.Fatal("bilinmeyen uygulama:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/apps", `{"app":"n8n","domain":"bad domain"}`, ck); r.Code != 400 {
		t.Fatal("kötü alan adı:", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/apps", `{"app":"n8n","domain":"Flow.Example.com"}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/apps/n8n-abc123/stop", "{}", ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "POST", "/api/v1/apps/n8n-abc123/open", "{}", ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if prov.ops[len(prov.ops)-1].Op != "open" {
		t.Fatalf("open işlemi ajana iletilmedi: %+v", prov.ops[len(prov.ops)-1])
	}
	if r := do(t, h, "POST", "/api/v1/apps/..%2Fx/stop", "{}", ck); r.Code == 200 {
		t.Fatal("geçersiz kimlik kabul edildi")
	}
	last := prov.ops[len(prov.ops)-2]
	if last.Op != "stop" || last.ID != "n8n-abc123" {
		t.Fatalf("%+v", last)
	}
	if got := prov.ops[1].Domain; got != "flow.example.com" {
		t.Fatalf("alan adı normalleşmedi: %s", got)
	}
	gr := do(t, h, "POST", "/api/v1/apps/n8n-abc123/gate", "{}", ck)
	if gr.Code != 200 || prov.ops[len(prov.ops)-1].Op != "gate" || prov.ops[len(prov.ops)-1].ID != "n8n-abc123" {
		t.Fatalf("gate işlemi ajana iletilmedi: %d %+v", gr.Code, prov.ops[len(prov.ops)-1])
	}
}
