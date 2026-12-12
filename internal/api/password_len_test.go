package api

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// bcrypt 72 bayttan uzun parolada hata verir. Eskiden doğrulama 200'e kadar geçiriyor ve
// kullanıcı genel 500 "hata" görüyordu; artık her hesap ucu anlaşılır 400 döner, 72 bayt geçer.
func TestPasswordBcryptLimit(t *testing.T) {
	long := strings.Repeat("a", 73)
	ok72 := strings.Repeat("b", 72)
	multi := strings.Repeat("ş", 37) // 74 bayt, 37 karakter

	// /setup: ilk yönetici
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	for _, pw := range []string{long, multi} {
		if rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"`+pw+`"}`, nil); rr.Code != 400 {
			t.Fatalf("setup %d bayt: %d %s (400 beklenir)", len(pw), rr.Code, rr.Body)
		}
	}
	rr := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"`+ok72+`"}`, nil)
	if rr.Code != 200 && rr.Code != 201 {
		t.Fatalf("setup 72 bayt: %d %s", rr.Code, rr.Body)
	}
	adm := rr.Result().Cookies()

	// POST /users
	for _, pw := range []string{long, multi} {
		if rr := do(t, h, "POST", "/api/v1/users", `{"username":"musteri","password":"`+pw+`","role":"client"}`, adm); rr.Code != 400 {
			t.Fatalf("users %d bayt: %d %s", len(pw), rr.Code, rr.Body)
		}
	}
	if rr := do(t, h, "POST", "/api/v1/users", `{"username":"musteri","password":"`+ok72+`","role":"client"}`, adm); rr.Code != 201 {
		t.Fatalf("users 72 bayt: %d %s", rr.Code, rr.Body)
	}
	u, err := st.UserByName("musteri")
	if err != nil {
		t.Fatal(err)
	}
	// PATCH /users/{id}
	if rr := do(t, h, "PATCH", fmt.Sprintf("/api/v1/users/%d", u.ID), `{"password":"`+long+`"}`, adm); rr.Code != 400 {
		t.Fatalf("users patch: %d %s", rr.Code, rr.Body)
	}
	// POST /password (kendi parolası)
	if rr := do(t, h, "POST", "/api/v1/password", `{"current":"`+ok72+`","new":"`+long+`"}`, adm); rr.Code != 400 {
		t.Fatalf("password: %d %s", rr.Code, rr.Body)
	}
	// POST /resellers
	if rr := do(t, h, "POST", "/api/v1/resellers", `{"username":"bayi1","password":"`+long+`","email":"","max_sites":1,"max_clients":1,"disk_mb":0,"traffic_gb":0}`, adm); rr.Code != 400 {
		t.Fatalf("resellers: %d %s", rr.Code, rr.Body)
	}

	// posta kutusu parolası da aynı sınıra tabi (ajan bcrypt'i)
	if err := sites.ValidMailPassword(long); err == nil {
		t.Fatal("73 baytlık posta parolası reddedilmeli")
	}
	if err := sites.ValidMailPassword(ok72); err != nil {
		t.Fatalf("72 bayt kabul edilmeli: %v", err)
	}
}
