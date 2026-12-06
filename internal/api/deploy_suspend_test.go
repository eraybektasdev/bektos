package api

import (
	"path/filepath"
	"testing"

	"github.com/bektos/bektos/internal/store"
)

// Askıdaki sitede SFTP açma/parola/anahtar, hook etkinleştirme ve dağıtım sunucu tarafında da reddedilir.
func TestSuspendedBlocksDeployAccess(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &suspProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"app.example.com","kind":"node","repo_url":"https://github.com/o/r","branch":"main"}`, ck); r.Code >= 300 {
		t.Skip("site oluşturulamadı", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/sites/1/suspend", "{}", ck); r.Code != 200 {
		t.Fatal("askıya alınamadı:", r.Code, r.Body)
	}
	n := len(prov.ops)
	for _, c := range [][3]string{
		{"POST", "/api/v1/sites/1/sftp", "{}"},
		{"POST", "/api/v1/sites/1/sftp/password", "{}"},
		{"POST", "/api/v1/sites/1/sftp/key", `{"key":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIabc"}`},
		{"POST", "/api/v1/sites/1/hook", "{}"},
		{"POST", "/api/v1/sites/1/deploy", "{}"},
	} {
		if r := do(t, h, c[0], c[1], c[2], ck); r.Code != 400 {
			t.Fatal(c[1], "askıda reddedilmedi:", r.Code, r.Body)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("reddedilen istek aracıya ulaştı:", prov.ops[n:])
	}
	// kapatma ve durum okuma serbest
	if r := do(t, h, "GET", "/api/v1/sites/1/sftp", "", ck); r.Code != 200 {
		t.Fatal("durum:", r.Code)
	}
	if r := do(t, h, "DELETE", "/api/v1/sites/1/sftp", "", ck); r.Code != 200 {
		t.Fatal("kapatma:", r.Code)
	}
}
