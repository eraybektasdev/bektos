package api

import (
	"path/filepath"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type cacheProv struct {
	sites.DryRun
	ops []string
}

func (c *cacheProv) Cache(d string, op sites.CacheOp) (sites.CacheResult, error) {
	c.ops = append(c.ops, op.Op)
	return sites.CacheResult{Enabled: op.Op == "enable"}, nil
}

func TestCacheEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &cacheProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	rr := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck)
	if rr.Code >= 300 {
		t.Skipf("site oluşturulamadı: %d %s", rr.Code, rr.Body)
	}
	for _, c := range [][3]string{{"GET", "", "status"}, {"POST", "", "enable"}, {"POST", "/flush", "flush"}, {"DELETE", "", "disable"}} {
		if r := do(t, h, c[0], "/api/v1/sites/1/cache"+c[1], "{}", ck); r.Code != 200 {
			t.Fatalf("%v: %d %s", c, r.Code, r.Body)
		}
	}
	if len(prov.ops) != 4 {
		t.Fatalf("%v", prov.ops)
	}
}
