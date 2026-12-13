package api

import (
	"path/filepath"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type cronProv struct {
	sites.DryRun
	ops []sites.CronOp
}

func (p *cronProv) Cron(d string, op sites.CronOp) (sites.CronResult, error) {
	p.ops = append(p.ops, op)
	return sites.CronResult{Jobs: []sites.CronJob{}}, nil
}

func TestCronWritesAdminOnly(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &cronProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri1","password":"correct-horse-battery","role":"client","sites":[1]}`, ck)
	cc := do(t, h, "POST", "/api/v1/login", `{"username":"musteri1","password":"correct-horse-battery"}`, nil).Result().Cookies()
	reqs := [][3]string{
		{"POST", "/api/v1/sites/1/cron", `{"schedule":"* * * * *","command":"id"}`},
		{"DELETE", "/api/v1/sites/1/cron/abcd1234", ""},
		{"POST", "/api/v1/sites/1/cron/wp", `{"enabled":true}`},
	}
	for _, q := range reqs {
		if r := do(t, h, q[0], q[1], q[2], cc); r.Code != 403 {
			t.Fatalf("client %s %s: %d", q[0], q[1], r.Code)
		}
	}
	if len(prov.ops) != 0 {
		t.Fatal("yetkisiz istek aracıya ulaştı")
	}
	// reads stay open to the site's own client; admin may write
	if r := do(t, h, "GET", "/api/v1/sites/1/cron", "", cc); r.Code != 200 {
		t.Fatalf("client list: %d", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/cron", `{"schedule":"* * * * *","command":"id"}`, ck); r.Code != 200 {
		t.Fatalf("admin add: %d", r.Code)
	}
}
