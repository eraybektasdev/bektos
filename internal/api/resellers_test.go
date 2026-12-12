package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// rsUsageProv: disk kullanımı ölçümünü taklit eden sağlayıcı (kb: alan adı -> KiB).
type rsUsageProv struct {
	sites.DryRun
	kb map[string]int64
}

func (p *rsUsageProv) Usage() ([]sites.SiteUsage, error) {
	var out []sites.SiteUsage
	for d, kb := range p.kb {
		out = append(out, sites.SiteUsage{Domain: d, DiskKB: kb})
	}
	return out, nil
}

type rsEnv struct {
	t     *testing.T
	st    *store.Store
	srv   *Server
	h     http.Handler
	admin []*http.Cookie
}

const rsPass = "uzun-bir-parola-1"

func newRSEnv(t *testing.T, prov sites.Provisioner) *rsEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, prov)
	h := srv.Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	return &rsEnv{t: t, st: st, srv: srv, h: h, admin: adm}
}

func (e *rsEnv) req(ck []*http.Cookie, m, p, body string) (int, []byte) {
	e.t.Helper()
	rr := do(e.t, e.h, m, p, body, ck)
	return rr.Code, rr.Body.Bytes()
}

func (e *rsEnv) code(ck []*http.Cookie, m, p, body string) int {
	e.t.Helper()
	c, _ := e.req(ck, m, p, body)
	return c
}

func (e *rsEnv) login(user, pass string) []*http.Cookie {
	e.t.Helper()
	rr := do(e.t, e.h, "POST", "/api/v1/login", fmt.Sprintf(`{"username":%q,"password":%q}`, user, pass), nil)
	if rr.Code != 200 {
		e.t.Fatalf("giriş %s: %d %s", user, rr.Code, rr.Body)
	}
	return rr.Result().Cookies()
}

// reseller: yönetici oturumuyla bayi açar ve (id, oturum) döndürür.
func (e *rsEnv) reseller(name string, maxSites, maxClients, diskMB, trafficGB int) (int64, []*http.Cookie) {
	e.t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q,"max_sites":%d,"max_clients":%d,"disk_mb":%d,"traffic_gb":%d}`, name, rsPass, maxSites, maxClients, diskMB, trafficGB)
	c, b := e.req(e.admin, "POST", "/api/v1/resellers", body)
	if c != 201 {
		e.t.Fatalf("bayi açılamadı: %d %s", c, b)
	}
	u, err := e.st.UserByName(name)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID, e.login(name, rsPass)
}

func (e *rsEnv) site(ck []*http.Cookie, domain string) int64 {
	e.t.Helper()
	c, b := e.req(ck, "POST", "/api/v1/sites", fmt.Sprintf(`{"domain":%q,"kind":"static"}`, domain))
	if c != 201 {
		e.t.Fatalf("site açılamadı %s: %d %s", domain, c, b)
	}
	var r struct {
		Site store.Site `json:"site"`
	}
	_ = json.Unmarshal(b, &r)
	return r.Site.ID
}

func (e *rsEnv) customer(ck []*http.Cookie, name string) int64 {
	e.t.Helper()
	c, b := e.req(ck, "POST", "/api/v1/reseller/customers", fmt.Sprintf(`{"username":%q,"password":%q}`, name, rsPass))
	if c != 201 {
		e.t.Fatalf("müşteri açılamadı %s: %d %s", name, c, b)
	}
	var u store.User
	_ = json.Unmarshal(b, &u)
	return u.ID
}

func (e *rsEnv) ids(b []byte) []int64 {
	var l []store.Site
	if err := json.Unmarshal(b, &l); err != nil {
		e.t.Fatalf("%v: %s", err, b)
	}
	out := []int64{}
	for _, s := range l {
		out = append(out, s.ID)
	}
	return out
}

func sameIDs(got []int64, want ...int64) bool {
	if len(got) != len(want) {
		return false
	}
	m := map[int64]bool{}
	for _, w := range want {
		m[w] = true
	}
	for _, g := range got {
		if !m[g] {
			return false
		}
	}
	return true
}

// Bayi başka bayinin ya da yöneticinin verisini görmez, kendini yükseltemez, yönetim uçlarına giremez.
func TestResellerIsolationAndEscalation(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	adminSite, _ := e.st.CreateSite("yonetici.example.com", "static", "active", 0, "", "")
	aID, a := e.reseller("bayi-a", 10, 10, 0, 0)
	bID, b := e.reseller("bayi-b", 10, 10, 0, 0)
	sa := e.site(a, "a1.example.com")
	sb := e.site(b, "b1.example.com")
	custA := e.customer(a, "musteri-a")
	custB := e.customer(b, "musteri-b")
	if sa == sb || sa == adminSite.ID {
		t.Fatal("site kimlikleri ayrı olmalı")
	}
	if e.st.SiteReseller(sa) != aID || e.st.SiteReseller(sb) != bID || e.st.UserOwner(custA) != aID || e.st.UserOwner(custB) != bID {
		t.Fatal("sahiplik kaydı yanlış")
	}

	// liste uçları süzülür
	if c, body := e.req(a, "GET", "/api/v1/sites", ""); c != 200 || !sameIDs(e.ids(body), sa) {
		t.Fatalf("bayi A yalnızca kendi sitesini görmeli: %d %s", c, body)
	}
	if c, body := e.req(b, "GET", "/api/v1/sites", ""); c != 200 || !sameIDs(e.ids(body), sb) {
		t.Fatalf("bayi B yalnızca kendi sitesini görmeli: %d %s", c, body)
	}
	if c, body := e.req(e.admin, "GET", "/api/v1/sites", ""); c != 200 || len(e.ids(body)) != 3 {
		t.Fatalf("yönetici üç siteyi de görmeli: %s", body)
	}
	for _, ck := range [][]*http.Cookie{a} {
		var up struct {
			Sites []uptimeRow `json:"sites"`
		}
		_, body := e.req(ck, "GET", "/api/v1/uptime", "")
		_ = json.Unmarshal(body, &up)
		if len(up.Sites) != 1 || up.Sites[0].SiteID != sa {
			t.Fatalf("uptime listesi süzülmeli: %s", body)
		}
		var tr struct {
			Sites []struct {
				SiteID int64 `json:"site_id"`
			} `json:"sites"`
		}
		_, body = e.req(ck, "GET", "/api/v1/traffic/sites", "")
		_ = json.Unmarshal(body, &tr)
		if len(tr.Sites) != 1 || tr.Sites[0].SiteID != sa {
			t.Fatalf("trafik listesi süzülmeli: %s", body)
		}
	}
	if c := e.code(a, "GET", "/api/v1/ssl", ""); c != 200 {
		t.Fatalf("ssl: %d", c)
	}

	// başkasının / yöneticinin / olmayan site: her yöntem 403 (varlık sızmaz)
	for _, id := range []int64{sb, adminSite.ID, 9999} {
		for _, m := range []string{"GET", "DELETE", "PUT", "POST"} {
			for _, suffix := range []string{"", "/backups", "/files", "/db", "/php", "/uptime", "/hosts"} {
				if m == "DELETE" && suffix != "" {
					continue
				}
				// 403: yetki yok. 404/405: böyle bir uç yok (mux, kimlik doğrulamadan önce eşleşmeyen yönteme 405 döner).
				if c := e.code(a, m, fmt.Sprintf("/api/v1/sites/%d%s", id, suffix), `{}`); c != 403 && c != 404 && c != 405 {
					t.Errorf("bayi A %s /sites/%d%s: %d (403 beklenir)", m, id, suffix, c)
				}
			}
		}
	}
	// kendi sitesi serbest; çoğaltma/aktarma/askı değil
	if c := e.code(a, "GET", fmt.Sprintf("/api/v1/sites/%d/backups", sa), ""); c == 403 {
		t.Fatalf("kendi sitesi yasak: %d", c)
	}
	for _, suffix := range []string{"/clone", "/push", "/suspend", "/resume"} {
		if c := e.code(a, "POST", fmt.Sprintf("/api/v1/sites/%d%s", sa, suffix), `{}`); c != 403 {
			t.Errorf("bayi %s: %d (403 beklenir)", suffix, c)
		}
	}

	// yönetim uçları kapalı
	for _, m := range [][2]string{
		{"GET", "/api/v1/users"}, {"POST", "/api/v1/users"}, {"GET", "/api/v1/tokens"}, {"POST", "/api/v1/tokens"}, {"GET", "/api/v1/audit"},
		{"GET", "/api/v1/logins"}, {"GET", "/api/v1/firewall"}, {"GET", "/api/v1/mail"}, {"GET", "/api/v1/dns"}, {"GET", "/api/v1/notify"},
		{"GET", "/api/v1/system/usage"}, {"GET", "/api/v1/packages"}, {"POST", "/api/v1/packages"}, {"GET", "/api/v1/assistant"},
		{"PUT", "/api/v1/dns"}, {"POST", "/api/v1/import"}, {"GET", "/api/v1/catalog"}, {"POST", "/api/v1/catalog/nextcloud/install"},
		{"GET", "/api/v1/resellers"}, {"POST", "/api/v1/resellers"}, {"GET", fmt.Sprintf("/api/v1/resellers/%d", bID)},
		{"PATCH", fmt.Sprintf("/api/v1/resellers/%d", aID)}, {"DELETE", fmt.Sprintf("/api/v1/resellers/%d", bID)},
		{"PATCH", fmt.Sprintf("/api/v1/users/%d", aID)}, {"PUT", fmt.Sprintf("/api/v1/users/%d/sites", custA)},
		{"PUT", fmt.Sprintf("/api/v1/users/%d/package", custA)}, {"DELETE", fmt.Sprintf("/api/v1/users/%d", custA)},
		{"POST", fmt.Sprintf("/api/v1/users/%d/impersonate", custA)}, {"POST", fmt.Sprintf("/api/v1/users/%d/suspend", custA)},
		{"GET", "/api/v1/security/scans"}, {"GET", "/api/v1/updates"}, {"GET", "/api/v1/system"},
	} {
		if c := e.code(a, m[0], m[1], `{}`); c != 403 {
			t.Errorf("bayi %v: %d (403 beklenir)", m, c)
		}
	}
	// kendi hesabı çalışır
	if e.code(a, "GET", "/api/v1/me", "") != 200 || e.code(a, "POST", "/api/v1/logout", "") == 403 {
		t.Fatal("kendi hesabı çalışmalı")
	}
	a = e.login("bayi-a", rsPass)

	// rol alanı kabul edilmez: müşteri hesabı her zaman client
	if c, body := e.req(a, "POST", "/api/v1/reseller/customers", fmt.Sprintf(`{"username":"hile1","password":%q,"role":"admin"}`, rsPass)); c != 400 {
		t.Fatalf("rol alanı reddedilmeli: %d %s", c, body)
	}
	if _, err := e.st.UserByName("hile1"); err == nil {
		t.Fatal("rolü verilen hesap açılmamalı")
	}
	if u, _ := e.st.UserByName("musteri-a"); u == nil || u.Role != "client" {
		t.Fatalf("bayinin müşterisi client olmalı: %+v", u)
	}
	// kota alanlarını bayi değiştiremez (gövdede bilinmeyen alan)
	if c := e.code(a, "PATCH", "/api/v1/reseller", `{"max_sites":9999}`); c != 400 {
		t.Fatalf("bayi kendi kotasını değiştiremez: %d", c)
	}
	if rs, _ := e.st.ResellerByID(aID); rs.MaxSites != 10 {
		t.Fatalf("kota değişti: %+v", rs)
	}

	// başka bayinin müşterisi: 404 (var olmayanla aynı), hiçbir şey değişmez
	for _, c := range []struct{ m, p, body string }{
		{"PATCH", fmt.Sprintf("/api/v1/reseller/customers/%d", custB), `{"password":"yeni-parola-12345"}`},
		{"PUT", fmt.Sprintf("/api/v1/reseller/customers/%d/sites", custB), fmt.Sprintf(`{"sites":[%d]}`, sa)},
		{"DELETE", fmt.Sprintf("/api/v1/reseller/customers/%d", custB), ``},
		{"DELETE", fmt.Sprintf("/api/v1/reseller/customers/%d", adminSite.ID+1000), ``},
		{"PATCH", "/api/v1/reseller/customers/1", `{"password":"yeni-parola-12345"}`}, // 1 = yönetici
	} {
		if code := e.code(a, c.m, c.p, c.body); code != 404 {
			t.Errorf("bayi A %s %s: %d (404 beklenir)", c.m, c.p, code)
		}
	}
	if _, err := e.st.UserByID(custB); err != nil {
		t.Fatal("başka bayinin müşterisi silinmiş")
	}
	if e.code(e.login("musteri-b", rsPass), "GET", "/api/v1/me", "") != 200 {
		t.Fatal("başka bayinin müşterisinin parolası değişmiş olmamalı")
	}
	var mine []store.User
	_, body := e.req(a, "GET", "/api/v1/reseller/customers", "")
	_ = json.Unmarshal(body, &mine)
	if len(mine) != 1 || mine[0].ID != custA {
		t.Fatalf("bayi A yalnızca kendi müşterisini görmeli: %s", body)
	}

	// müşteriye başkasının / yöneticinin sitesi atanamaz; kendi sitesi atanabilir
	for _, bad := range []int64{sb, adminSite.ID, 9999} {
		if c := e.code(a, "PUT", fmt.Sprintf("/api/v1/reseller/customers/%d/sites", custA), fmt.Sprintf(`{"sites":[%d]}`, bad)); c != 400 {
			t.Errorf("site %d atanabildi: %d", bad, c)
		}
	}
	if c := e.code(a, "PUT", fmt.Sprintf("/api/v1/reseller/customers/%d/sites", custA), fmt.Sprintf(`{"sites":[%d,%d]}`, sa, sb)); c != 400 {
		t.Fatalf("karışık liste uygulanmamalı: %d", c)
	}
	if got, _ := e.st.UserSites(custA); len(got) != 0 {
		t.Fatalf("hiçbiri uygulanmamalı: %v", got)
	}
	if c := e.code(a, "PUT", fmt.Sprintf("/api/v1/reseller/customers/%d/sites", custA), fmt.Sprintf(`{"sites":[%d]}`, sa)); c != 200 {
		t.Fatalf("kendi sitesi atanamadı: %d", c)
	}
	cust := e.login("musteri-a", rsPass)
	if c, body := e.req(cust, "GET", "/api/v1/sites", ""); c != 200 || !sameIDs(e.ids(body), sa) {
		t.Fatalf("bayinin müşterisi yalnızca atanan siteyi görmeli: %s", body)
	}
	if e.code(cust, "GET", fmt.Sprintf("/api/v1/sites/%d/backups", sb), "") != 403 || e.code(cust, "POST", "/api/v1/reseller/customers", `{}`) == 201 {
		t.Fatal("müşteri başka siteye/bayi uçlarına erişmemeli")
	}
	if e.code(cust, "GET", "/api/v1/reseller", "") != 403 {
		t.Fatal("müşteri bayi ucuna giremez")
	}

	// yönetici tarafında tutarlılık: bayinin müşterisine sahipsiz site atanamaz; rol geçişleri kapalı
	if c := e.code(e.admin, "PUT", fmt.Sprintf("/api/v1/users/%d/sites", custA), fmt.Sprintf(`{"sites":[%d]}`, adminSite.ID)); c != 400 {
		t.Fatalf("yönetici bayi müşterisine yabancı site atadı: %d", c)
	}
	if c := e.code(e.admin, "PUT", fmt.Sprintf("/api/v1/users/%d/sites", custA), fmt.Sprintf(`{"sites":[%d]}`, sa)); c != 200 {
		t.Fatalf("yönetici bayinin kendi sitesini atayabilmeli: %d", c)
	}
	for _, c := range []struct{ m, p, body string }{
		{"POST", "/api/v1/users", fmt.Sprintf(`{"username":"sahte-bayi","password":%q,"role":"reseller"}`, rsPass)},
		{"PATCH", fmt.Sprintf("/api/v1/users/%d", custA), `{"role":"reseller"}`},
		{"PATCH", fmt.Sprintf("/api/v1/users/%d", aID), `{"role":"admin"}`},
		{"PATCH", fmt.Sprintf("/api/v1/users/%d", aID), `{"role":"client"}`},
	} {
		if code := e.code(e.admin, c.m, c.p, c.body); code != 400 {
			t.Errorf("yönetici %s %s %s: %d (400 beklenir)", c.m, c.p, c.body, code)
		}
	}
	if u, _ := e.st.UserByID(aID); u.Role != "reseller" {
		t.Fatalf("bayi rolü değişmemeli: %s", u.Role)
	}
	// müşterisi/sitesi olan bayi silinemez (iki yol da)
	if c := e.code(e.admin, "DELETE", fmt.Sprintf("/api/v1/resellers/%d", aID), ""); c != 409 {
		t.Fatalf("dolu bayi silindi: %d", c)
	}
	if c := e.code(e.admin, "DELETE", fmt.Sprintf("/api/v1/users/%d", aID), ""); c != 409 {
		t.Fatalf("dolu bayi /users ile silindi: %d", c)
	}
	// müşteri başka role geçerse bayiden ayrılır
	if c := e.code(e.admin, "PATCH", fmt.Sprintf("/api/v1/users/%d", custB), `{"role":"viewer"}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if e.st.UserOwner(custB) != 0 {
		t.Fatal("rol değişince bayi bağı kalkmalı")
	}

	// reddedilen değiştirme denemeleri denetim kaydında görünür
	logs, _ := e.st.ListAudit(500)
	denied := 0
	for _, l := range logs {
		if l.Action == "reseller.denied" && l.Actor == "bayi-a" {
			denied++
		}
	}
	if denied == 0 {
		t.Fatal("yetki yükseltme denemesi denetim kaydına yazılmadı")
	}
	// ... ve aynı ret kayıt şişirmez
	for i := 0; i < 20; i++ {
		e.code(a, "POST", "/api/v1/users", `{}`)
	}
	logs2, _ := e.st.ListAudit(2000)
	n2 := 0
	for _, l := range logs2 {
		if l.Action == "reseller.denied" && l.Actor == "bayi-a" && l.Detail == "POST /api/v1/users" {
			n2++
		}
	}
	if n2 != 1 {
		t.Fatalf("aynı ret bir kez yazılmalı: %d", n2)
	}
}

// Bayi sitesini siler: sahiplik ve müşteri ataması gider; başkasınınkini silemez.
func TestResellerDeleteOwnSite(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	_, a := e.reseller("bayi-a", 5, 5, 0, 0)
	_, b := e.reseller("bayi-b", 5, 5, 0, 0)
	sa := e.site(a, "a1.example.com")
	sb := e.site(b, "b1.example.com")
	c := e.customer(a, "musteri-a")
	e.code(a, "PUT", fmt.Sprintf("/api/v1/reseller/customers/%d/sites", c), fmt.Sprintf(`{"sites":[%d]}`, sa))
	if e.code(a, "DELETE", fmt.Sprintf("/api/v1/sites/%d", sb), "") != 403 {
		t.Fatal("başkasının sitesi silinmemeli")
	}
	if e.code(a, "DELETE", fmt.Sprintf("/api/v1/sites/%d", sa), "") != 400 || e.code(a, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=yanlis.example.com", sa), "") != 400 {
		t.Fatal("alan adı yazılmadan ya da yanlış yazılınca site silinmemeli")
	}
	if _, err := e.st.SiteByID(sa); err != nil {
		t.Fatal("reddedilen silme siteyi etkilememeli")
	}
	if e.code(a, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=a1.example.com", sa), "") != 200 {
		t.Fatal("kendi sitesini silebilmeli")
	}
	if e.st.SiteReseller(sa) != 0 {
		t.Fatal("sahiplik kaydı silinmeli")
	}
	if got, _ := e.st.UserSites(c); len(got) != 0 {
		t.Fatalf("müşteri ataması silinmeli: %v", got)
	}
	if _, err := e.st.SiteByID(sb); err != nil {
		t.Fatal("başka bayinin sitesi duruyor olmalı")
	}
	// artık silinebilir: müşteri sil, bayi sil
	rs, _ := e.st.ListResellers()
	for _, r := range rs {
		if r.Username == "bayi-a" {
			if e.code(a, "DELETE", fmt.Sprintf("/api/v1/reseller/customers/%d", c), "") != 200 {
				t.Fatal("müşteri silinemedi")
			}
			if code := e.code(e.admin, "DELETE", fmt.Sprintf("/api/v1/resellers/%d", r.ID), ""); code != 200 {
				t.Fatalf("boş bayi silinemedi: %d", code)
			}
		}
	}
	if _, err := e.st.UserByName("bayi-a"); err == nil {
		t.Fatal("bayi hesabı silinmeli")
	}
}

func TestResellerQuotas(t *testing.T) {
	prov := &rsUsageProv{kb: map[string]int64{}}
	e := newRSEnv(t, prov)
	// site kotası
	id, a := e.reseller("bayi-a", 2, 1, 0, 0)
	e.site(a, "a1.example.com")
	e.site(a, "a2.example.com")
	c, body := e.req(a, "POST", "/api/v1/sites", `{"domain":"a3.example.com","kind":"static"}`)
	if c != 403 || !strings.Contains(string(body), "site kotanız dolu") {
		t.Fatalf("site kotası aşıldı: %d %s", c, body)
	}
	if l, _ := e.st.ListSites(); len(l) != 2 {
		t.Fatalf("aşan site oluşmamalı: %d", len(l))
	}
	// kota reddi denetim kaydına yazılır, ön izleme (dry_run) kotaya takılmaz
	if c := e.code(a, "POST", "/api/v1/sites", `{"domain":"a3.example.com","kind":"static","dry_run":true}`); c != 200 {
		t.Fatalf("önizleme: %d", c)
	}
	// müşteri kotası
	e.customer(a, "musteri-1")
	if c, body := e.req(a, "POST", "/api/v1/reseller/customers", fmt.Sprintf(`{"username":"musteri-2","password":%q}`, rsPass)); c != 403 {
		t.Fatalf("müşteri kotası: %d %s", c, body)
	}
	// yönetici kotayı artırınca yeniden açılır
	if c, b := e.req(e.admin, "PATCH", fmt.Sprintf("/api/v1/resellers/%d", id), `{"max_sites":3,"max_clients":2}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	e.site(a, "a3.example.com")
	e.customer(a, "musteri-2")

	// disk kotası: site dizinleri + yedekler
	id2, b := e.reseller("bayi-b", 10, 10, 100, 0) // 100 MB
	e.site(b, "b1.example.com")
	prov.kb["b1.example.com"] = 50 * 1024
	e.srv.mon.usage = nil // önbelleği at
	if c := e.code(b, "POST", "/api/v1/sites", `{"domain":"b2.example.com","kind":"static"}`); c != 201 {
		t.Fatalf("kota dolmadan açılabilmeli: %d", c)
	}
	prov.kb["b1.example.com"] = 120 * 1024
	e.srv.mon.usage = nil
	c, body = e.req(b, "POST", "/api/v1/sites", `{"domain":"b3.example.com","kind":"static"}`)
	if c != 403 || !strings.Contains(string(body), "disk kotanız dolu") {
		t.Fatalf("disk kotası: %d %s", c, body)
	}
	// başkasının diski sayılmaz
	prov.kb["a1.example.com"] = 900 * 1024
	e.srv.mon.usage = nil
	if c := e.code(b, "POST", "/api/v1/sites", `{"domain":"b4.example.com","kind":"static"}`); c != 403 {
		t.Fatalf("hâlâ kendi diski doluyken: %d", c)
	}
	prov.kb["b1.example.com"] = 10 * 1024
	e.srv.mon.usage = nil
	if c := e.code(b, "POST", "/api/v1/sites", `{"domain":"b4.example.com","kind":"static"}`); c != 201 {
		t.Fatalf("başkasının diski bayi B'nin kotasını doldurmamalı: %d", c)
	}

	// trafik kotası: bu ayki bayt
	_, tr := e.reseller("bayi-c", 10, 10, 0, 1) // 1 GB
	e.site(tr, "c1.example.com")
	day := time.Now().UTC().Format("2006-01-02")
	if err := e.st.AddTraffic([]store.TrafficAdd{{Domain: "c1.example.com", Day: day, Requests: 5, Bytes: 2 << 30, S2xx: 5}}, 0, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	c, body = e.req(tr, "POST", "/api/v1/sites", `{"domain":"c2.example.com","kind":"static"}`)
	if c != 403 || !strings.Contains(string(body), "trafik kotanız dolu") {
		t.Fatalf("trafik kotası: %d %s", c, body)
	}
	// başka bayinin trafiği bu bayiyi etkilemez
	if c := e.code(b, "POST", "/api/v1/sites", `{"domain":"b5.example.com","kind":"static"}`); c != 201 {
		t.Fatalf("bayi B etkilenmemeli: %d", c)
	}
	// kullanım bilgisi: bayi kendi kullanımını, yönetici hepsini görür
	var self struct {
		Usage resellerUsage `json:"usage"`
	}
	_, body = e.req(tr, "GET", "/api/v1/reseller", "")
	_ = json.Unmarshal(body, &self)
	if self.Usage.Sites != 1 || self.Usage.TrafficMB != 2048 || len(self.Usage.Full) != 1 || self.Usage.Full[0] != "traffic" {
		t.Fatalf("kullanım: %+v", self.Usage)
	}
	var all struct {
		Resellers []resellerItem `json:"resellers"`
	}
	_, body = e.req(e.admin, "GET", "/api/v1/resellers", "")
	_ = json.Unmarshal(body, &all)
	if len(all.Resellers) != 3 {
		t.Fatalf("yönetici üç bayi görmeli: %s", body)
	}
	_ = id2

	// kota reddi site oluşturma yolunda denetim kaydı bırakır
	logs, _ := e.st.ListAudit(500)
	failed := false
	for _, l := range logs {
		if l.Action == "site.create.failed" && l.Actor == "bayi-c" {
			failed = true
		}
	}
	if !failed {
		t.Fatal("kota reddi denetim kaydına yazılmadı")
	}
	// kota değerleri sınırlı ve zorunlu
	for _, body := range []string{
		fmt.Sprintf(`{"username":"x-bayi","password":%q}`, rsPass), // kota alanları yok
		fmt.Sprintf(`{"username":"x-bayi","password":%q,"max_sites":-1,"max_clients":1,"disk_mb":0,"traffic_gb":0}`, rsPass),
		fmt.Sprintf(`{"username":"x-bayi","password":%q,"max_sites":1,"max_clients":1,"disk_mb":99999999999,"traffic_gb":0}`, rsPass),
		`{"username":"x-bayi","password":"kisa","max_sites":1,"max_clients":1,"disk_mb":0,"traffic_gb":0}`,
	} {
		if c := e.code(e.admin, "POST", "/api/v1/resellers", body); c != 400 {
			t.Errorf("geçersiz bayi gövdesi kabul edildi (%d): %s", c, body)
		}
	}
	if c := e.code(e.admin, "POST", "/api/v1/resellers", fmt.Sprintf(`{"username":"bayi-a","password":%q,"max_sites":1,"max_clients":1,"disk_mb":0,"traffic_gb":0}`, rsPass)); c != 409 {
		t.Fatalf("yinelenen ad: %d", c)
	}
}

// Bayi yalnızca wordpress ve static site açabilir; token'lar bayi uçlarını kullanamaz.
func TestResellerKindsAndTokens(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	aID, a := e.reseller("bayi-a", 5, 5, 0, 0)
	for _, body := range []string{
		`{"domain":"n.example.com","kind":"node","repo_url":"https://github.com/o/r","branch":"main"}`,
		`{"domain":"n.example.com","kind":"nextjs","repo_url":"https://github.com/o/r","branch":"main"}`,
	} {
		if c := e.code(a, "POST", "/api/v1/sites", body); c != 403 {
			t.Errorf("bayi uygulama sitesi açabildi: %d", c)
		}
	}
	if c := e.code(a, "POST", "/api/v1/sites", `{"domain":"w.example.com","kind":"wordpress","admin_email":"a@example.com"}`); c != 201 {
		t.Fatalf("wordpress: %d", c)
	}

	mk := func(body string) string {
		c, b := e.req(e.admin, "POST", "/api/v1/tokens", body)
		if c != 201 {
			t.Fatalf("token: %d %s", c, b)
		}
		var out struct{ Token string }
		_ = json.Unmarshal(b, &out)
		return out.Token
	}
	full := mk(`{"name":"tam","scope":"full"}`)
	read := mk(`{"name":"oku","scope":"read"}`)
	custom := mk(`{"name":"ozel","scope":"custom","perms":{"sites":"write","server":"write"}}`)
	scoped := mk(fmt.Sprintf(`{"name":"kisitli","scope":"full","sites":[%d]}`, 1))
	bear := func(tok, m, p, body string) int { return bearer(e.h, m, p, body, tok).Code }
	lim := fmt.Sprintf("/api/v1/resellers/%d", aID)
	// salt okunur token bayi verisini (e-postalar, müşteri listeleri) okuyamaz: kullanıcı listesi kadar hassas
	for _, p := range []string{"/api/v1/resellers", lim} {
		if c := bear(read, "GET", p, ""); c != 403 {
			t.Fatalf("okuma token'ı %s okuyamamalı: %d", p, c)
		}
	}
	if c := bear(full, "GET", "/api/v1/resellers", ""); c != 200 {
		t.Fatalf("tam token bayi listesini görmeli: %d", c)
	}
	if c := bear(full, "GET", lim, ""); c != 200 {
		t.Fatalf("tam token bayi ayrıntısını görmeli: %d", c)
	}
	if c := bear(read, "PATCH", lim, `{"max_sites":99}`); c != 403 {
		t.Fatalf("okuma token'ı yazamaz: %d", c)
	}
	if c := bear(full, "PATCH", lim, `{"max_sites":7,"panel_name":"Acme Hosting"}`); c != 200 {
		t.Fatalf("tam token kotayı değiştirebilmeli: %d", c)
	}
	if rs, _ := e.st.ResellerByID(aID); rs.MaxSites != 7 || rs.PanelName != "Acme Hosting" {
		t.Fatalf("%+v", rs)
	}
	// hesap açma/silme (parola) ve bayi kendi uçları token'la olmaz
	if c := bear(full, "POST", "/api/v1/resellers", fmt.Sprintf(`{"username":"tok-bayi","password":%q,"max_sites":1,"max_clients":1,"disk_mb":0,"traffic_gb":0}`, rsPass)); c != 403 {
		t.Fatalf("token bayi hesabı açamaz: %d", c)
	}
	if c := bear(full, "DELETE", lim, ""); c != 403 {
		t.Fatalf("token bayi silemez: %d", c)
	}
	for _, p := range []string{"/api/v1/reseller", "/api/v1/reseller/customers"} {
		if c := bear(full, "GET", p, ""); c != 403 {
			t.Errorf("tam token %s: %d (403 beklenir)", p, c)
		}
	}
	if c := bear(full, "POST", "/api/v1/reseller/customers", fmt.Sprintf(`{"username":"tok-musteri","password":%q}`, rsPass)); c != 403 {
		t.Fatalf("token bayi adına müşteri açamaz: %d", c)
	}
	// özel (custom) ve siteye kısıtlı token'lar bayi uçlarına giremez
	for _, tok := range []string{custom, scoped} {
		if c := bear(tok, "GET", "/api/v1/resellers", ""); c != 403 {
			t.Fatalf("özel/kısıtlı token bayi uçlarına giremez: %d", c)
		}
		if c := bear(tok, "PATCH", lim, `{"max_sites":1}`); c != 403 {
			t.Fatalf("özel/kısıtlı token bayi kotası değiştiremez: %d", c)
		}
	}
	// izleyici bayi verisini göremez
	if _, err := e.st.CreateUser("izleyici", mustHash(t), "viewer"); err != nil {
		t.Fatal(err)
	}
	v := e.login("izleyici", rsPass)
	for _, p := range []string{"/api/v1/resellers", "/api/v1/reseller", "/api/v1/reseller/customers", lim} {
		if c := e.code(v, "GET", p, ""); c != 403 {
			t.Errorf("izleyici GET %s: %d (403 beklenir)", p, c)
		}
	}
	// openapi
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	_, body := e.req(nil, "GET", "/api/v1/openapi.json", "")
	_ = json.Unmarshal(body, &doc)
	for _, p := range []string{"/api/v1/resellers", "/api/v1/resellers/{rid}", "/api/v1/reseller", "/api/v1/reseller/customers", "/api/v1/reseller/customers/{uid}", "/api/v1/reseller/customers/{uid}/sites"} {
		if doc.Paths[p] == nil {
			t.Errorf("%s şemada yok", p)
		}
	}
}

// Beyaz etiket: düz metin ve https adresi; tehlikeli girdiler reddedilir; bayi ve müşterisi /me'de markayı görür.
func TestResellerBrandValidationAndMe(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	id, a := e.reseller("bayi-a", 5, 5, 0, 0)
	for _, bad := range []string{
		`<script>alert(1)</script>`, `"><img src=x onerror=alert(1)>`, `Acme<b>`, "Acme\nHosting", `Acme "x"`, `javascript:alert(1)`,
		strings.Repeat("a", 41), `{{7*7}}`, "`ls`", `a;b`, `-baslangic`,
	} {
		body, _ := json.Marshal(map[string]string{"panel_name": bad})
		if c := e.code(a, "PATCH", "/api/v1/reseller", string(body)); c != 400 {
			t.Errorf("panel adı kabul edildi: %q (%d)", bad, c)
		}
		if c := e.code(e.admin, "PATCH", fmt.Sprintf("/api/v1/resellers/%d", id), string(body)); c != 400 {
			t.Errorf("yönetici panel adını kabul etti: %q (%d)", bad, c)
		}
	}
	for _, bad := range []string{
		`javascript:alert(1)`, `data:image/svg+xml;base64,PHN2Zz4=`, `http://example.com/logo.png`, `//example.com/logo.png`, `https://user:pw@example.com/l.png`,
		`https://example.com/l.png"onerror="alert(1)`, `https://example.com/<svg>`, `https://127.0.0.1/l.png`, `https://[::1]/l.png`, `https://localhost/l.png`,
		`https://example.com/a b.png`, `https://example.com/` + strings.Repeat("a", 300), `https://exa mple.com/l.png`, `https://example.com/l.png'`, `ftp://example.com/l.png`,
		`https://intranet/l.png`, "https://example.com/l.png\n<script>",
	} {
		body, _ := json.Marshal(map[string]string{"logo_url": bad})
		if c := e.code(a, "PATCH", "/api/v1/reseller", string(body)); c != 400 {
			t.Errorf("logo adresi kabul edildi: %q (%d)", bad, c)
		}
	}
	if c := e.code(a, "PATCH", "/api/v1/reseller", `{"panel_name":"Acme Hosting & Co.","logo_url":"https://cdn.example.com/acme/logo.png?v=2"}`); c != 200 {
		t.Fatalf("geçerli marka: %d", c)
	}
	cid := e.customer(a, "musteri-a")
	_ = cid
	for _, ck := range [][]*http.Cookie{a, e.login("musteri-a", rsPass)} {
		var me struct {
			Brand *store.Brand `json:"brand"`
		}
		_, body := e.req(ck, "GET", "/api/v1/me", "")
		_ = json.Unmarshal(body, &me)
		if me.Brand == nil || me.Brand.Name != "Acme Hosting & Co." || me.Brand.LogoURL != "https://cdn.example.com/acme/logo.png?v=2" {
			t.Fatalf("me.brand: %s", body)
		}
	}
	// markası olmayan bayinin müşterisi ve yönetici marka görmez
	_, b := e.reseller("bayi-b", 5, 5, 0, 0)
	_ = e.customer(b, "musteri-b")
	for _, ck := range [][]*http.Cookie{b, e.login("musteri-b", rsPass), e.admin} {
		_, body := e.req(ck, "GET", "/api/v1/me", "")
		if strings.Contains(string(body), `"brand"`) {
			t.Fatalf("marka görünmemeli: %s", body)
		}
	}
	// başka bayinin markası sızmaz
	_, body := e.req(b, "GET", "/api/v1/reseller", "")
	if strings.Contains(string(body), "Acme") {
		t.Fatalf("başka bayinin markası: %s", body)
	}
	// markayı temizleme
	if c := e.code(a, "PATCH", "/api/v1/reseller", `{"panel_name":"","logo_url":""}`); c != 200 {
		t.Fatal(c)
	}
	if rs, _ := e.st.ResellerByID(id); rs.PanelName != "" || rs.LogoURL != "" {
		t.Fatalf("%+v", rs)
	}
	// denetim kaydı
	logs, _ := e.st.ListAudit(200)
	got := map[string]bool{}
	for _, l := range logs {
		got[l.Action] = true
	}
	for _, want := range []string{"reseller.create", "reseller.brand", "reseller.customer.create"} {
		if !got[want] {
			t.Errorf("denetim kaydında %s yok: %v", want, got)
		}
	}
}

// Askıdaki bayi giremez; müşteri parolası sıfırlanınca oturumları kapanır; müşteri e-postası benzersizdir.
func TestResellerCustomerAccountRules(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	aID, a := e.reseller("bayi-a", 5, 5, 0, 0)
	cid := e.customer(a, "musteri-a")
	cust := e.login("musteri-a", rsPass)
	if e.code(cust, "GET", "/api/v1/me", "") != 200 {
		t.Fatal("müşteri girebilmeli")
	}
	if c := e.code(a, "PATCH", fmt.Sprintf("/api/v1/reseller/customers/%d", cid), `{"password":"kisa"}`); c != 400 {
		t.Fatalf("kısa parola: %d", c)
	}
	if c := e.code(a, "PATCH", fmt.Sprintf("/api/v1/reseller/customers/%d", cid), `{"password":"yeni-uzun-parola-1","email":"musteri@example.com"}`); c != 200 {
		t.Fatalf("parola sıfırlama: %d", c)
	}
	if e.code(cust, "GET", "/api/v1/me", "") != 401 {
		t.Fatal("parola sıfırlanınca eski oturum kapanmalı")
	}
	if c := e.code(nil, "POST", "/api/v1/login", fmt.Sprintf(`{"username":"musteri-a","password":%q}`, "yeni-uzun-parola-1")); c != 200 {
		t.Fatalf("yeni parola: %d", c)
	}
	// e-posta başka hesapta kayıtlıysa 409
	if _, err := e.st.CreateUser("baska", mustHash(t), "viewer"); err != nil {
		t.Fatal(err)
	}
	u, _ := e.st.UserByName("baska")
	_ = e.st.SetUserEmail(u.ID, "baska@example.com")
	if c := e.code(a, "PATCH", fmt.Sprintf("/api/v1/reseller/customers/%d", cid), `{"email":"BASKA@example.com"}`); c != 409 {
		t.Fatalf("e-posta çakışması: %d", c)
	}
	if c := e.code(a, "POST", "/api/v1/reseller/customers", fmt.Sprintf(`{"username":"musteri-b","password":%q,"email":"baska@example.com"}`, rsPass)); c != 409 {
		t.Fatalf("e-posta çakışması (oluştur): %d", c)
	}
	if c := e.code(a, "POST", "/api/v1/reseller/customers", fmt.Sprintf(`{"username":"musteri-a","password":%q}`, rsPass)); c != 409 {
		t.Fatalf("yinelenen ad: %d", c)
	}
	if c := e.code(a, "POST", "/api/v1/reseller/customers", `{"username":"ab","password":"uzun-bir-parola-1"}`); c != 400 {
		t.Fatalf("kısa ad: %d", c)
	}
	// yönetici bayiyi askıya alınca oturumu kapanır
	if c := e.code(e.admin, "POST", fmt.Sprintf("/api/v1/users/%d/suspend", aID), `{}`); c != 200 {
		t.Fatalf("%d", c)
	}
	if e.code(a, "GET", "/api/v1/me", "") != 401 {
		t.Fatal("askıdaki bayinin oturumu geçersiz olmalı")
	}
	if c := e.code(nil, "POST", "/api/v1/login", fmt.Sprintf(`{"username":"bayi-a","password":%q}`, rsPass)); c != 403 {
		t.Fatalf("askıdaki bayi giremez: %d", c)
	}
}

func TestResellerStoreAssignRules(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	a, _ := st.CreateReseller("a", "h", "", store.ResellerLimits{}, store.Brand{})
	b, _ := st.CreateReseller("b", "h", "", store.ResellerLimits{}, store.Brand{})
	s1, _ := st.CreateSite("a.example.com", "static", "active", 0, "", "")
	s2, _ := st.CreateSite("b.example.com", "static", "active", 0, "", "")
	if err := st.AssignSiteToReseller(s1.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.AssignSiteToReseller(s1.ID, b.ID); err == nil {
		t.Fatal("site iki bayiye bağlanmamalı")
	}
	_ = st.AssignSiteToReseller(s2.ID, b.ID)
	c, err := st.CreateClientFor(a.ID, "c1", "h", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetClientSitesOf(b.ID, c.ID, []int64{s2.ID}); err == nil {
		t.Fatal("başka bayi müşteriye site atayamaz")
	}
	if err := st.SetClientSitesOf(a.ID, c.ID, []int64{s1.ID, s2.ID}); err == nil {
		t.Fatal("yabancı site kabul edilmemeli")
	}
	if got, _ := st.UserSites(c.ID); len(got) != 0 {
		t.Fatalf("hiçbiri uygulanmamalı: %v", got)
	}
	if err := st.SetClientSitesOf(a.ID, c.ID, []int64{s1.ID, s1.ID}); err != nil {
		t.Fatalf("yinelenen kimlik hata vermemeli: %v", err)
	}
	if got, _ := st.UserSites(c.ID); len(got) != 1 {
		t.Fatalf("%v", got)
	}
}

func mustHash(t *testing.T) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(rsPass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

// Site silme alan adı yazılarak onaylanır (sunucu tarafında zorunlu): eksik/yanlış 400, site yerinde kalır;
// müşteri hesabı siteyi hiç silemez (403); doğru alan adıyla bayi ve yönetici siler.
func TestSiteDeleteNeedsTypedDomain(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	_, a := e.reseller("bayi-a", 5, 5, 0, 0)
	sa := e.site(a, "a1.example.com")
	cu := e.customer(a, "musteri-a")
	e.code(a, "PUT", fmt.Sprintf("/api/v1/reseller/customers/%d/sites", cu), fmt.Sprintf(`{"sites":[%d]}`, sa))
	cust := e.login("musteri-a", rsPass)
	p := fmt.Sprintf("/api/v1/sites/%d", sa)
	for _, q := range []string{"", "?confirm_domain=", "?confirm_domain=baska.example.com", "?confirm=a1.example.com", "?confirm_domain=a1.example.com.evil"} {
		if c := e.code(a, "DELETE", p+q, ""); c != 400 {
			t.Fatalf("bayi %q: %d (400 beklenir)", q, c)
		}
		if c := e.code(e.admin, "DELETE", p+q, ""); c != 400 {
			t.Fatalf("yönetici %q: %d (400 beklenir)", q, c)
		}
	}
	if c := e.code(cust, "DELETE", p+"?confirm_domain=a1.example.com", ""); c != 403 {
		t.Fatalf("müşteri doğru onayla bile silemez: %d", c)
	}
	if _, err := e.st.SiteByID(sa); err != nil {
		t.Fatalf("reddedilen silmeler siteyi bırakmalı: %v", err)
	}
	if c := e.code(a, "DELETE", p+"?confirm_domain=a1.example.com", ""); c != 200 {
		t.Fatalf("bayi doğru alan adıyla silmeli: %d", c)
	}
	sb := e.site(a, "b1.example.com")
	if c := e.code(e.admin, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=b1.example.com", sb), ""); c != 200 {
		t.Fatalf("yönetici doğru alan adıyla silmeli: %d", c)
	}
}
