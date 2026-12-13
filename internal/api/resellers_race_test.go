package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// rsBlockProv: kurulumu test bırakana dek bekleten sağlayıcı (yarış senaryoları için); geri alınan alan adlarını tutar.
type rsBlockProv struct {
	sites.DryRun
	started chan string
	release chan struct{}
	mu      sync.Mutex
	removed []string
}

func newBlockProv() *rsBlockProv {
	return &rsBlockProv{started: make(chan string, 4), release: make(chan struct{})}
}

func (p *rsBlockProv) Provision(r sites.Request) (sites.Result, error) {
	p.started <- r.Domain
	<-p.release
	return sites.DryRun{}.Provision(r)
}

func (p *rsBlockProv) Deprovision(d string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.removed = append(p.removed, d)
	return nil
}

func (p *rsBlockProv) wasRemoved(d string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.removed {
		if x == d {
			return true
		}
	}
	return false
}

func (e *rsEnv) auditOf(action, actor string) []store.AuditEntry {
	e.t.Helper()
	l, err := e.st.ListAudit(5000)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []store.AuditEntry
	for _, x := range l {
		if x.Action == action && (actor == "" || x.Actor == actor) {
			out = append(out, x)
		}
	}
	return out
}

// Site kurulumu sürerken bayi silinemez (iki silme ucu da 409); kurulum bitince site bayiye bağlanır.
func TestResellerDeleteDuringSiteCreate(t *testing.T) {
	prov := newBlockProv()
	e := newRSEnv(t, prov)
	rid, a := e.reseller("bayi-a", 5, 5, 0, 0)
	done := make(chan int, 1)
	go func() {
		done <- do(t, e.h, "POST", "/api/v1/sites", `{"domain":"yaris.example.com","kind":"static"}`, a).Code
	}()
	if d := <-prov.started; d != "yaris.example.com" {
		t.Fatalf("beklenmeyen kurulum: %s", d)
	}
	for _, p := range []string{fmt.Sprintf("/api/v1/resellers/%d", rid), fmt.Sprintf("/api/v1/users/%d", rid)} {
		if c, b := e.req(e.admin, "DELETE", p, ""); c != 409 || !strings.Contains(string(b), "süren") {
			t.Fatalf("kurulum sürerken %s: %d %s (409 beklenir)", p, c, b)
		}
	}
	close(prov.release)
	if c := <-done; c != 201 {
		t.Fatalf("site açılışı: %d", c)
	}
	ids, _ := e.st.ResellerSiteIDs(rid)
	if len(ids) != 1 {
		t.Fatalf("site bayiye bağlanmalı: %v", ids)
	}
	// kurulum bittikten sonra sayaç sıfırlanır: site silinince bayi silinebilir
	own, _ := e.st.SiteByID(ids[0])
	if c := e.code(a, "DELETE", fmt.Sprintf("/api/v1/sites/%d?confirm_domain=%s", ids[0], own.Domain), ""); c != 200 {
		t.Fatalf("site silinemedi: %d", c)
	}
	if c, b := e.req(e.admin, "DELETE", fmt.Sprintf("/api/v1/resellers/%d", rid), ""); c != 200 {
		t.Fatalf("boş bayi silinemedi: %d %s", c, b)
	}
}

// Sahiplik kaydı yazılamazsa (ör. bayi kurulum sırasında yok olduysa) kurulum geri alınır, site kaydı kalmaz.
func TestResellerSiteCreateRollback(t *testing.T) {
	prov := newBlockProv()
	e := newRSEnv(t, prov)
	rid, a := e.reseller("bayi-a", 5, 5, 0, 0)
	done := make(chan []byte, 1)
	codes := make(chan int, 1)
	go func() {
		rr := do(t, e.h, "POST", "/api/v1/sites", `{"domain":"yarim.example.com","kind":"static"}`, a)
		codes <- rr.Code
		done <- rr.Body.Bytes()
	}()
	<-prov.started
	if err := e.st.DeleteUser(rid); err != nil { // API'yi atlayarak: sahiplik yazımı başarısız olsun
		t.Fatal(err)
	}
	close(prov.release)
	if c, b := <-codes, <-done; c != 500 || !strings.Contains(string(b), "geri alındı") {
		t.Fatalf("yarım kurulum: %d %s", c, b)
	}
	if !prov.wasRemoved("yarim.example.com") {
		t.Fatal("kurulum sunucudan geri alınmalı (Deprovision)")
	}
	l, _ := e.st.ListSites()
	for _, s := range l {
		if s.Domain == "yarim.example.com" {
			t.Fatal("sahipsiz site kaydı kalmamalı")
		}
	}
	if f := e.auditOf("site.create.failed", "bayi-a"); len(f) != 1 || !strings.Contains(f[0].Detail, "kurulum geri alındı") {
		t.Fatalf("geri alma denetim kaydı: %+v", f)
	}
}

// Kota yarışı: aynı anda gelen istekler son kotayı birlikte aşamaz (kota createMu altında denetlenir).
func TestResellerQuotaConcurrent(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	rid, a := e.reseller("bayi-a", 2, 5, 0, 0)
	const n = 8
	var wg sync.WaitGroup
	codes := make(chan int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes <- do(t, e.h, "POST", "/api/v1/sites", fmt.Sprintf(`{"domain":"es%d.example.com","kind":"static"}`, i), a).Code
		}(i)
	}
	wg.Wait()
	close(codes)
	ok, quota := 0, 0
	for c := range codes {
		switch c {
		case 201:
			ok++
		case 403:
			quota++
		default:
			t.Errorf("beklenmeyen yanıt: %d", c)
		}
	}
	if ok != 2 || quota != n-2 {
		t.Fatalf("eşzamanlı açılış kotayı aştı: %d açıldı, %d reddedildi", ok, quota)
	}
	if ids, _ := e.st.ResellerSiteIDs(rid); len(ids) != 2 {
		t.Fatalf("bayinin site sayısı: %v", ids)
	}
}

// Bayi ret kaydı: farklı yollarla sel yapılsa bile bellek sınırlı kalır, özet yazılır, token ret kaydı etkilenmez,
// pencere dolunca yeni retler yine yazılır.
func TestResellerDenyAuditFlood(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	_, a := e.reseller("bayi-a", 5, 5, 0, 0)
	long := strings.Repeat("9", 5000)
	for i := 0; i < 60; i++ {
		p := fmt.Sprintf("/api/v1/sites/%d/suspend", 1000+i)
		if i == 0 {
			p = "/api/v1/sites/" + long + "/suspend"
		}
		if c := e.code(a, "POST", p, `{}`); c != 403 {
			t.Fatalf("%d: %d", i, c)
		}
	}
	den := e.auditOf("reseller.denied", "bayi-a")
	summaries := 0
	for _, d := range den {
		if len(d.Detail) > 200 {
			t.Fatalf("denetim metni kırpılmalı: %d", len(d.Detail))
		}
		if strings.Contains(d.Detail, "çok sayıda ret") {
			summaries++
		}
	}
	if len(den) != resellerDenyBurst+1 || summaries != 1 {
		t.Fatalf("ret kaydı: %d kayıt, %d özet (beklenen %d + 1)", len(den), summaries, resellerDenyBurst)
	}
	e.srv.mu.Lock()
	b := e.srv.rsDeny["bayi-a"]
	keys, keyLen, tok := len(b.seen), 0, len(e.srv.tokDeny)
	for k := range b.seen {
		keyLen = max(keyLen, len(k))
	}
	e.srv.mu.Unlock()
	if keys > resellerDenyBurst || keyLen > resellerDenyPathLen || tok != 0 {
		t.Fatalf("bellek sınırsız büyüyor: %d anahtar, en uzun %d, token haritası %d", keys, keyLen, tok)
	}

	// bayi seli token retlerini susturmaz
	c, body := e.req(e.admin, "POST", "/api/v1/tokens", `{"name":"ipli","scope":"full","allowed_ips":["10.9.9.9"]}`)
	if c != 201 {
		t.Fatalf("token: %d %s", c, body)
	}
	var tk struct{ Token string }
	_ = json.Unmarshal(body, &tk)
	if c := bearer(e.h, "GET", "/api/v1/sites", "", tk.Token).Code; c != 403 {
		t.Fatalf("IP dışı token: %d", c)
	}
	if len(e.auditOf("token.auth.failed", "")) != 1 {
		t.Fatal("token reddi denetim kaydına yazılmalı")
	}

	// pencere dolunca yeni retler yeniden yazılır
	e.srv.mu.Lock()
	e.srv.rsDeny["bayi-a"].start = time.Now().Add(-tokenDenyWindow - time.Minute)
	e.srv.mu.Unlock()
	e.code(a, "POST", "/api/v1/users", `{}`)
	if n := len(e.auditOf("reseller.denied", "bayi-a")); n != resellerDenyBurst+2 {
		t.Fatalf("yeni pencerede ret yazılmalı: %d", n)
	}
}

// Kota/marka PATCH'i yalnız gerçekten değişen alanları denetim kaydına yazar.
func TestResellerPatchAuditOnlyChanges(t *testing.T) {
	e := newRSEnv(t, sites.DryRun{})
	rid, _ := e.reseller("bayi-a", 5, 5, 0, 0)
	p := fmt.Sprintf("/api/v1/resellers/%d", rid)
	if c := e.code(e.admin, "PATCH", p, `{"panel_name":"Acme","logo_url":""}`); c != 200 {
		t.Fatal(c)
	}
	// arayüz gibi: kota değişir, marka aynen yeniden gönderilir
	if c := e.code(e.admin, "PATCH", p, `{"max_sites":6,"max_clients":5,"disk_mb":0,"traffic_gb":0,"panel_name":"Acme","logo_url":""}`); c != 200 {
		t.Fatal(c)
	}
	up := e.auditOf("reseller.update", "admin")
	if len(up) != 2 || up[0].Detail != "bayi-a: site 6" {
		t.Fatalf("yalnız değişen kota yazılmalı: %+v", up)
	}
	// hiçbir şey değişmediyse kayıt yok
	if c := e.code(e.admin, "PATCH", p, `{"max_sites":6,"panel_name":"Acme"}`); c != 200 {
		t.Fatal(c)
	}
	if n := len(e.auditOf("reseller.update", "admin")); n != 2 {
		t.Fatalf("değişmeyen kayıt yazıldı: %d", n)
	}
}
