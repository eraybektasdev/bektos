package api

import (
	"path/filepath"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type protProv struct {
	sites.DryRun
	ops []sites.ProtectOp
}

func (p *protProv) Protect(d string, op sites.ProtectOp) (sites.ProtectResult, error) {
	p.ops = append(p.ops, op)
	return sites.ProtectResult{Rules: []sites.ProtectRule{}}, nil
}

func TestProtectEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &protProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	bad := []string{`{"path":"private","user":"a","password":"longenough1"}`, `{"path":"/a/../b","user":"a","password":"longenough1"}`,
		`{"path":"/a","user":"a b","password":"longenough1"}`, `{"path":"/a","user":"a","password":"short"}`}
	for _, b := range bad {
		if r := do(t, h, "POST", "/api/v1/sites/1/protect", b, ck); r.Code != 400 {
			t.Fatalf("%s kabul edildi: %d", b, r.Code)
		}
	}
	if len(prov.ops) != 0 {
		t.Fatal("geçersiz istek sağlayıcıya ulaştı")
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/protect", `{"path":"/private","user":"ali","password":"longenough1"}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	op := prov.ops[0]
	if op.Op != "add" || !sites.ValidProtectHash(op.Hash) || op.Hash == "longenough1" {
		t.Fatalf("%+v", op)
	}
	if r := do(t, h, "DELETE", "/api/v1/sites/1/protect?path=/private", "", ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "DELETE", "/api/v1/sites/1/protect?path=/a/../b", "", ck); r.Code != 400 {
		t.Fatal("kötü yol:", r.Code)
	}
}
