package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestRoles(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	b, _ := st.CreateSite("b.example.com", "wordpress", "active", 0, "", "")

	mk := func(body string, want int) {
		t.Helper()
		if rr := do(t, h, "POST", "/api/v1/users", body, adm); rr.Code != want {
			t.Fatalf("%s: %d %s", body, rr.Code, rr.Body)
		}
	}
	mk(`{"username":"ab","password":"uzun-bir-parola-1","role":"client"}`, 400)
	mk(`{"username":"musteri","password":"kisa","role":"client"}`, 400)
	mk(`{"username":"musteri","password":"uzun-bir-parola-1","role":"root"}`, 400)
	mk(fmt.Sprintf(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[%d]}`, a.ID), 201)
	mk(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client"}`, 409)
	mk(`{"username":"izleyici","password":"uzun-bir-parola-1","role":"viewer"}`, 201)

	login := func(user string) []*http.Cookie {
		rr := do(t, h, "POST", "/api/v1/login", `{"username":"`+user+`","password":"uzun-bir-parola-1"}`, nil)
		if rr.Code != 200 {
			t.Fatalf("giriş %s: %d %s", user, rr.Code, rr.Body)
		}
		return rr.Result().Cookies()
	}
	cli, view := login("musteri"), login("izleyici")
	code := func(ck []*http.Cookie, m, p, body string) int { return do(t, h, m, p, body, ck).Code }
	sa, sb := fmt.Sprintf("/api/v1/sites/%d", a.ID), fmt.Sprintf("/api/v1/sites/%d", b.ID)

	// client: own site yes, other site no, server-level no
	rr := do(t, h, "GET", "/api/v1/sites", "", cli)
	var list []store.Site
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if rr.Code != 200 || len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("müşteri yalnızca kendi sitesini görmeli: %d %s", rr.Code, rr.Body)
	}
	if c := code(cli, "GET", sa+"/backups", ""); c == 403 {
		t.Fatalf("kendi sitesi yasak: %d", c)
	}
	for _, p := range []string{sb + "/backups", sb + "/files", "/api/v1/firewall", "/api/v1/mail", "/api/v1/users", "/api/v1/tokens", "/api/v1/system/usage", "/api/v1/dns", "/api/v1/notify"} {
		if c := code(cli, "GET", p, ""); c != 403 {
			t.Errorf("müşteri GET %s: %d (403 beklenir)", p, c)
		}
	}
	for _, m := range [][2]string{{"POST", "/api/v1/sites"}, {"DELETE", sa}, {"POST", sa + "/clone"}, {"POST", sa + "/push"}, {"POST", sb + "/backups"}, {"POST", "/api/v1/security/waf"}, {"POST", "/api/v1/tokens"}} {
		if c := code(cli, m[0], m[1], `{}`); c != 403 {
			t.Errorf("müşteri %v: %d (403 beklenir)", m, c)
		}
	}
	if code(cli, "GET", "/api/v1/me", "") != 200 || code(cli, "POST", "/api/v1/logout", "") == 403 {
		t.Fatal("kendi hesabı çalışmalı")
	}
	// viewer: reads, never writes, never file contents / users / tokens
	if code(view, "GET", "/api/v1/sites", "") != 200 || code(view, "GET", "/api/v1/firewall", "") != 200 {
		t.Fatal("izleyici okuyabilmeli")
	}
	for _, m := range [][2]string{{"POST", sa + "/backups"}, {"DELETE", sa}, {"POST", "/api/v1/security/waf"}, {"GET", sa + "/files/content"}, {"GET", "/api/v1/users"}, {"GET", "/api/v1/tokens"}} {
		if c := code(view, m[0], m[1], `{}`); c != 403 {
			t.Errorf("izleyici %v: %d (403 beklenir)", m, c)
		}
	}
	// only admins manage users; admin sees the client's assignment
	if c := code(cli, "POST", "/api/v1/users", `{"username":"x1234","password":"uzun-bir-parola-1","role":"admin"}`); c != 403 {
		t.Fatalf("müşteri yönetici oluşturabildi: %d", c)
	}
	rr = do(t, h, "GET", "/api/v1/users", "", adm)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), fmt.Sprintf(`"sites":[%d]`, a.ID)) || strings.Contains(rr.Body.String(), "password") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// reassign sites: access follows immediately
	var uid int64
	for _, u := range func() []store.User { l, _ := st.ListUsers(); return l }() {
		if u.Username == "musteri" {
			uid = u.ID
		}
	}
	if rr := do(t, h, "PUT", fmt.Sprintf("/api/v1/users/%d/sites", uid), fmt.Sprintf(`{"sites":[%d]}`, b.ID), adm); rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if code(cli, "GET", sb+"/backups", "") == 403 || code(cli, "GET", sa+"/backups", "") != 403 {
		t.Fatal("site ataması anında geçerli olmalı")
	}
	// deleting: not yourself, not the last admin; a deleted user's session dies
	var adminID int64
	l, _ := st.ListUsers()
	for _, u := range l {
		if u.Username == "admin" {
			adminID = u.ID
		}
	}
	if c := code(adm, "DELETE", fmt.Sprintf("/api/v1/users/%d", adminID), ""); c != 400 {
		t.Fatalf("kendini silme: %d", c)
	}
	if c := code(adm, "DELETE", fmt.Sprintf("/api/v1/users/%d", uid), ""); c != 200 {
		t.Fatalf("%d", c)
	}
	if c := code(cli, "GET", "/api/v1/me", ""); c != 401 {
		t.Fatalf("silinen kullanıcının oturumu sürüyor: %d", c)
	}
}
