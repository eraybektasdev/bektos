package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// hostProv is an in-memory agent: it keeps the extra addresses per site and records every operation.
type hostProv struct {
	sites.DryRun
	hosts map[string][]sites.HostEntry
	ops   []sites.HostOp
	fail  bool
	certs []sites.CertInfo
}

func (p *hostProv) Hosts(d string, op sites.HostOp) (sites.HostResult, error) {
	if op.Op != "list" {
		p.ops = append(p.ops, op)
	}
	if p.fail && op.Op != "list" {
		return sites.HostResult{}, fmt.Errorf("Caddy yapılandırması geçersiz, değişiklik geri alındı")
	}
	switch op.Op {
	case "add":
		e := sites.HostEntry{Host: op.Host, Kind: op.Kind, Root: op.Root, WWW: sites.HostHasWWW(op.Kind)}
		p.hosts[d] = append(p.hosts[d], e)
	case "set_root":
		for i := range p.hosts[d] {
			if p.hosts[d][i].Host == op.Host {
				p.hosts[d][i].Root = op.Root
			}
		}
	case "del":
		var out []sites.HostEntry
		for _, e := range p.hosts[d] {
			if e.Host != op.Host {
				out = append(out, e)
			}
		}
		p.hosts[d] = out
	}
	list := append([]sites.HostEntry{}, p.hosts[d]...)
	return sites.HostResult{Hosts: list, Steps: []string{"tamam"}, Info: sites.HostInfo{SiteKind: "static", Docroots: true, Public: "/srv/sites/" + d + "/public", Dirs: []string{"a"}}}, nil
}

func (p *hostProv) SSL() ([]sites.CertInfo, error) { return p.certs, nil }

type hostEnv struct {
	h    http.Handler
	prov *hostProv
	ck   []*http.Cookie
	st   *store.Store
	srv  *Server
	id   string
}

const hostSite = "shop.example.com"

func newHostEnv(t *testing.T) *hostEnv {
	t.Helper()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &hostProv{hosts: map[string][]sites.HostEntry{}}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite(hostSite, "static", "active", 0, "", "")
	if _, err := st.CreateSite("diger.example.org", "static", "active", 0, "", ""); err != nil {
		t.Fatal(err)
	}
	return &hostEnv{h, prov, ck, st, srv, fmt.Sprint(a.ID)}
}

func (e *hostEnv) base() string { return "/api/v1/sites/" + e.id + "/hosts" }

func TestHostsEndpointsValidateBeforeAgent(t *testing.T) {
	e := newHostEnv(t)
	for _, b := range []string{
		`{"kind":"subdomain","host":"shop.example.com"}`, `{"kind":"subdomain","host":"www.shop.example.com"}`, `{"kind":"subdomain","host":"x.baska.org"}`,
		`{"kind":"parked","host":"blog.shop.example.com"}`, `{"kind":"parked","host":"park.org","root":"x"}`, `{"kind":"nope","host":"a.shop.example.com"}`,
		`{"kind":"subdomain","host":"a b.shop.example.com"}`, `{"kind":"subdomain","host":"a{x}.shop.example.com"}`, `{"kind":"subdomain","host":"a.shop.example.com","root":"../etc"}`,
		`{"kind":"subdomain","host":"a.shop.example.com","root":"wp-content"}`, `{"kind":"addon","host":"a.net","root":"a\nrespond 200"}`, `{"kind":"addon","host":"a.net","root":".git"}`,
		`{"kind":"subdomain","host":"a.shop.example.com","bilinmeyen":1}`, `{}`, `{"kind":"addon","host":"` + strings.Repeat("a", 64) + `.net"}`,
	} {
		if r := do(t, e.h, "POST", e.base(), b, e.ck); r.Code != 400 {
			t.Errorf("%s kabul edildi: %d", b, r.Code)
		}
	}
	for _, b := range []string{`{"host":"a.shop.example.com","root":"../x"}`, `{"host":"nope","root":"x"}`, `{"host":"a.shop.example.com","root":"wp-admin"}`, `{}`} {
		if r := do(t, e.h, "PUT", e.base(), b, e.ck); r.Code != 400 {
			t.Errorf("PUT %s kabul edildi: %d", b, r.Code)
		}
	}
	for _, q := range []string{"", "?host=", "?host=a%20b", "?host=../x", "?host=a.shop.example.com", "?host=a.shop.example.com&confirm_host=baska.shop.example.com"} {
		if r := do(t, e.h, "DELETE", e.base()+q, "", e.ck); r.Code != 400 {
			t.Errorf("DELETE %s kabul edildi: %d", q, r.Code)
		}
	}
	if len(e.prov.ops) != 0 {
		t.Fatalf("geçersiz istek ajana ulaştı: %v", e.prov.ops)
	}
	if r := do(t, e.h, "GET", "/api/v1/sites/999/hosts", "", e.ck); r.Code != 404 {
		t.Error("olmayan site:", r.Code)
	}
}

func TestHostsEndpointsFlowAudit(t *testing.T) {
	e := newHostEnv(t)
	e.prov.certs = []sites.CertInfo{{Domain: "blog.shop.example.com", Status: "ok", DaysLeft: 80, Issuer: "Let's Encrypt"}}
	r := do(t, e.h, "POST", e.base(), `{"kind":"Subdomain","host":"x"}`, e.ck)
	if r.Code != 400 {
		t.Fatal("tür büyük harfle kabul edilmemeli:", r.Code)
	}
	r = do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"Blog.Shop.Example.com"}`, e.ck)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if o := e.prov.ops[len(e.prov.ops)-1]; o.Op != "add" || o.Host != "blog.shop.example.com" || o.Root != "blog.shop.example.com" || o.Kind != "subdomain" {
		t.Fatalf("kanonik değerler gitmeli: %+v", o)
	}
	var v struct {
		Hosts []struct {
			Host, Kind, Root, Docroot string
			Cert                      *sites.CertInfo
		}
		Info       sites.HostInfo
		DNSAuto    bool `json:"dns_automation"`
		CanDomains bool `json:"can_manage_domains"`
		Steps      []string
		Limits     map[string]int
	}
	if json.Unmarshal(r.Body.Bytes(), &v) != nil || len(v.Hosts) != 1 || v.Hosts[0].Docroot != "/srv/sites/shop.example.com/public/blog.shop.example.com" ||
		v.Hosts[0].Cert == nil || v.Hosts[0].Cert.Status != "ok" || v.DNSAuto || !v.CanDomains || len(v.Steps) == 0 || v.Limits["hosts"] != sites.MaxHostsPerSite {
		t.Fatalf("%s", r.Body)
	}
	if r := do(t, e.h, "POST", e.base(), `{"kind":"parked","host":"park.org"}`, e.ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, e.h, "POST", e.base(), `{"kind":"addon","host":"ek.net","root":"/siteler/ek/"}`, e.ck); r.Code != 200 || e.prov.ops[len(e.prov.ops)-1].Root != "siteler/ek" {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, e.h, "PUT", e.base(), `{"host":"ek.net","root":"yeni"}`, e.ck); r.Code != 200 || e.prov.ops[len(e.prov.ops)-1].Op != "set_root" {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, e.h, "PUT", e.base(), `{"host":"park.org","root":"yeni"}`, e.ck); r.Code != 400 {
		t.Error("park alan adının belge kökü olmaz:", r.Code)
	}
	if r := do(t, e.h, "PUT", e.base(), `{"host":"yok.shop.example.com","root":"yeni"}`, e.ck); r.Code != 404 {
		t.Error("olmayan adres:", r.Code)
	}
	// removal needs the host typed back, and an unknown host is a 404 (not a silent success)
	n := len(e.prov.ops)
	if r := do(t, e.h, "DELETE", e.base()+"?host=park.org", "", e.ck); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_host") || len(e.prov.ops) != n {
		t.Fatalf("onaysız silme: %d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "DELETE", e.base()+"?host=yok.org&confirm_host=yok.org", "", e.ck); r.Code != 404 || len(e.prov.ops) != n {
		t.Fatalf("olmayan adres silme: %d", r.Code)
	}
	if r := do(t, e.h, "DELETE", e.base()+"?host=Park.Org&confirm_host=PARK.org", "", e.ck); r.Code != 200 || e.prov.ops[len(e.prov.ops)-1].Op != "del" || e.prov.ops[len(e.prov.ops)-1].Host != "park.org" {
		t.Fatal(r.Code, r.Body)
	}
	r = do(t, e.h, "GET", e.base(), "", e.ck)
	if r.Code != 200 || strings.Contains(r.Body.String(), "park.org") || !strings.Contains(r.Body.String(), "ek.net") {
		t.Fatal(r.Code, r.Body)
	}
	for _, want := range []string{"host.add |", "host.root |", "host.delete |"} {
		if !strings.Contains(lastAudit(t, e.st, strings.TrimSuffix(want, " |")), strings.TrimSuffix(want, " |")) {
			t.Errorf("denetim kaydı yok: %s", want)
		}
	}
	if !strings.Contains(lastAudit(t, e.st, "host.delete"), "park.org") || !strings.Contains(lastAudit(t, e.st, "host.add"), "ek.net root=siteler/ek") {
		t.Error("denetim ayrıntısı eksik")
	}
	// a failing agent is reported and audited as failed
	e.prov.fail = true
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"x.shop.example.com"}`, e.ck); r.Code != 400 || !strings.Contains(r.Body.String(), "geri alındı") {
		t.Fatal(r.Code, r.Body)
	}
	if !strings.Contains(lastAudit(t, e.st, "host.add.failed"), "x.shop.example.com") {
		t.Error("başarısız ekleme denetlenmeli")
	}
}

func TestHostsSuspendedSite(t *testing.T) {
	e := newHostEnv(t)
	if err := e.st.SetSiteStatus(1, "suspended"); err != nil {
		t.Fatal(err)
	}
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"a.shop.example.com"}`, e.ck); r.Code != 400 || !strings.Contains(r.Body.String(), "askıda") {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, e.h, "GET", e.base(), "", e.ck); r.Code != 200 || !strings.Contains(r.Body.String(), `"suspended":true`) {
		t.Fatal(r.Code, r.Body)
	}
	if len(e.prov.ops) != 0 {
		t.Fatal("askıdaki siteye yazma ajana ulaşmamalı")
	}
}

func TestHostsRolesAndTokens(t *testing.T) {
	e := newHostEnv(t)
	a := e.id
	mkUser := func(name, role string, siteIDs string) []*http.Cookie {
		body := `{"username":"` + name + `","password":"uzun-bir-parola-1","role":"` + role + `"`
		if siteIDs != "" {
			body += `,"sites":[` + siteIDs + `]`
		}
		if rr := do(t, e.h, "POST", "/api/v1/users", body+`}`, e.ck); rr.Code != 201 {
			t.Fatal(rr.Code, rr.Body)
		}
		rr := do(t, e.h, "POST", "/api/v1/login", `{"username":"`+name+`","password":"uzun-bir-parola-1"}`, nil)
		return rr.Result().Cookies()
	}
	cli, view, other := mkUser("musteri", "client", a), mkUser("izleyici", "viewer", ""), mkUser("baska", "client", "2")
	// the customer manages subdomains of the own site, not other people's domains
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"blog.shop.example.com"}`, cli); r.Code != 200 {
		t.Fatalf("müşteri alt alan adı ekleyebilmeli: %d %s", r.Code, r.Body)
	}
	for _, b := range []string{`{"kind":"parked","host":"park.org"}`, `{"kind":"addon","host":"ek.net"}`} {
		if r := do(t, e.h, "POST", e.base(), b, cli); r.Code != 403 {
			t.Errorf("müşteri %s ekleyemez: %d", b, r.Code)
		}
	}
	if r := do(t, e.h, "POST", e.base(), `{"kind":"parked","host":"park.org"}`, e.ck); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := do(t, e.h, "DELETE", e.base()+"?host=park.org&confirm_host=park.org", "", cli); r.Code != 403 {
		t.Errorf("müşteri park alan adını kaldıramaz: %d", r.Code)
	}
	if r := do(t, e.h, "DELETE", e.base()+"?host=blog.shop.example.com&confirm_host=blog.shop.example.com", "", cli); r.Code != 200 {
		t.Errorf("müşteri alt alan adını kaldırabilmeli: %d", r.Code)
	}
	if r := do(t, e.h, "GET", e.base(), "", cli); r.Code != 200 || !strings.Contains(r.Body.String(), `"dns_automation":false`) || !strings.Contains(r.Body.String(), `"can_manage_domains":false`) {
		t.Fatalf("müşteri okuyabilmeli: %d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "GET", e.base(), "", other); r.Code != 403 {
		t.Errorf("başka müşteri: %d", r.Code)
	}
	if r := do(t, e.h, "GET", e.base(), "", view); r.Code != 200 {
		t.Errorf("izleyici okuyabilmeli: %d", r.Code)
	}
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"v.shop.example.com"}`, view); r.Code != 403 {
		t.Errorf("izleyici yazamaz: %d", r.Code)
	}
	// tokens: read-only cannot write, site-scoped cannot touch another site, custom needs sites:write
	te := &tokenEnv{t, e.st, e.srv, e.h, e.ck}
	ro, _ := te.mk(`{"name":"okur","scope":"read"}`, 201)
	full, _ := te.mk(`{"name":"tam","scope":"full"}`, 201)
	scoped, _ := te.mk(`{"name":"tek","scope":"full","sites":[`+a+`]}`, 201)
	cw, _ := te.mk(`{"name":"ozel","scope":"custom","perms":{"sites":"write"}}`, 201)
	body := `{"kind":"addon","host":"ek.net"}`
	if r := bearerFrom(e.h, "GET", e.base(), "", ro, "127.0.0.1:1", ""); r.Code != 200 {
		t.Errorf("okuma token'ı okur: %d", r.Code)
	}
	if r := bearerFrom(e.h, "POST", e.base(), body, ro, "127.0.0.1:1", ""); r.Code != 403 {
		t.Errorf("okuma token'ı yazamaz: %d", r.Code)
	}
	if r := bearerFrom(e.h, "POST", "/api/v1/sites/2/hosts", `{"kind":"parked","host":"x.org"}`, scoped, "127.0.0.1:1", ""); r.Code != 403 {
		t.Errorf("site kısıtlı token başka siteye yazamaz: %d", r.Code)
	}
	if r := bearerFrom(e.h, "POST", e.base(), body, scoped, "127.0.0.1:1", ""); r.Code != 200 {
		t.Errorf("site kısıtlı token kendi sitesine ekler: %d %s", r.Code, r.Body)
	}
	if r := bearerFrom(e.h, "POST", e.base(), `{"kind":"parked","host":"park2.org"}`, cw, "127.0.0.1:1", ""); r.Code != 200 {
		t.Errorf("sites:write token park alan adı ekler: %d %s", r.Code, r.Body)
	}
	if r := bearerFrom(e.h, "POST", e.base(), `{"kind":"subdomain","host":"t.shop.example.com","dns":true}`, cw, "127.0.0.1:1", ""); r.Code != 403 {
		t.Errorf("dns izni olmayan token DNS'e dokunamaz: %d %s", r.Code, r.Body)
	}
	if r := bearerFrom(e.h, "POST", e.base(), `{"kind":"subdomain","host":"t.shop.example.com","dns":true}`, full, "127.0.0.1:1", ""); r.Code != 200 || !strings.Contains(r.Body.String(), "dns_error") {
		t.Errorf("tam yetkili token DNS ister (Cloudflare bağlı değil: dns_error): %d %s", r.Code, r.Body)
	}
	for _, want := range []string{"host.add"} {
		if !strings.Contains(te.auditText(), want) {
			t.Errorf("denetimde %s yok", want)
		}
	}
}

func TestHostsDNSAutomation(t *testing.T) {
	cf, calls := fakeCF(t)
	e := newHostEnv(t)
	e.srv.cfBase = cf.URL
	// Cloudflare not connected: the host is still added and the problem is reported, nothing else breaks
	r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"yok.shop.example.com","dns":true}`, e.ck)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "dns_error") || !strings.Contains(r.Body.String(), "yok.shop.example.com") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if rr := do(t, e.h, "PUT", "/api/v1/dns", `{"token":"good","server_ip":"203.0.113.5"}`, e.ck); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	r = do(t, e.h, "GET", e.base(), "", e.ck)
	if !strings.Contains(r.Body.String(), `"dns_automation":true`) {
		t.Fatalf("otomasyon açık olmalı: %s", r.Body)
	}
	*calls = nil
	r = do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"blog.shop.example.com","dns":true}`, e.ck)
	var out struct {
		DNSSteps []string `json:"dns_steps"`
		DNSError string   `json:"dns_error"`
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil || out.DNSError != "" || len(out.DNSSteps) != 1 || !strings.Contains(out.DNSSteps[0], "blog.shop.example.com için kayıt eklendi") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if countCalls(calls, "POST /zones/"+zid+"/dns_records") != 1 {
		t.Fatalf("alt alan adı için tek kayıt: %v", *calls)
	}
	// parked: host and www; the existing proxied record of the apex is corrected
	*calls = nil
	r = do(t, e.h, "POST", e.base(), `{"kind":"parked","host":"example.com","dns":true}`, e.ck)
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil || out.DNSError != "" || len(out.DNSSteps) != 2 || !strings.Contains(out.DNSSteps[0], "güncellendi") || !strings.Contains(out.DNSSteps[1], "www.example.com için kayıt eklendi") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if lastAudit(t, e.st, "dns.point") == "" {
		t.Fatal()
	}
	// a host outside every zone: added, DNS reported as failed
	r = do(t, e.h, "POST", e.base(), `{"kind":"addon","host":"baska-zone.net","dns":true}`, e.ck)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Cloudflare hesabınızda yok") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// without dns:true Cloudflare is never touched
	*calls = nil
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"dnssiz.shop.example.com"}`, e.ck); r.Code != 200 || countCalls(calls, "") != 0 {
		t.Fatalf("%d %v", r.Code, *calls)
	}
	// delete with dns=1 removes only the records that point at this server
	*calls = nil
	r = do(t, e.h, "DELETE", e.base()+"?host=blog.shop.example.com&confirm_host=blog.shop.example.com&dns=1", "", e.ck)
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil || out.DNSError != "" || len(out.DNSSteps) != 1 || !strings.Contains(out.DNSSteps[0], "A kaydı silindi") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if countCalls(calls, "DELETE /zones/"+zid+"/dns_records/") != 1 {
		t.Fatalf("tek kayıt silinmeli: %v", *calls)
	}
	// the apex record points elsewhere (the fake never applies the PUT), so it must not be deleted; www.example.com
	// was created for this server above and goes
	*calls = nil
	r = do(t, e.h, "DELETE", e.base()+"?host=example.com&confirm_host=example.com&dns=1", "", e.ck)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "example.com: A kaydı başka bir adrese işaret ediyor, dokunulmadı") || countCalls(calls, "DELETE ") != 1 {
		t.Fatalf("başka adrese giden kayıt silinmemeli: %d %s %v", r.Code, r.Body, *calls)
	}
	// the customer can never drive DNS
	cliBody := `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[` + e.id + `]}`
	if rr := do(t, e.h, "POST", "/api/v1/users", cliBody, e.ck); rr.Code != 201 {
		t.Fatal(rr.Code)
	}
	cli := do(t, e.h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	*calls = nil
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"m.shop.example.com","dns":true}`, cli); r.Code != 403 || countCalls(calls, "") != 0 {
		t.Fatalf("müşteri DNS'e dokunamaz: %d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "DELETE", e.base()+"?host=dnssiz.shop.example.com&confirm_host=dnssiz.shop.example.com&dns=1", "", cli); r.Code != 403 || countCalls(calls, "") != 0 {
		t.Fatalf("müşteri DNS silemez: %d %s", r.Code, r.Body)
	}
}

func TestHostsDNSCheckSSLAndClientCerts(t *testing.T) {
	e := newHostEnv(t)
	e.srv.lookupHost = func(_ context.Context, h string) ([]string, error) { return []string{"203.0.113.9"}, nil }
	e.srv.localIPs = func() []net.IP { return []net.IP{net.ParseIP("203.0.113.9")} }
	for _, b := range []string{`{"kind":"subdomain","host":"blog.shop.example.com"}`, `{"kind":"parked","host":"park.org"}`} {
		if r := do(t, e.h, "POST", e.base(), b, e.ck); r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
	}
	e.prov.certs = []sites.CertInfo{{Domain: "blog.shop.example.com", Status: "ok"}, {Domain: "park.org", Status: "pending"}, {Domain: "baska.net", Status: "ok"}}
	// ?dns=1 adds the lookup result to every row
	r := do(t, e.h, "GET", e.base()+"?dns=1", "", e.ck)
	var v struct {
		Hosts []struct {
			Host string
			DNS  *dnsRow
		}
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &v) != nil || len(v.Hosts) != 2 || v.Hosts[0].DNS == nil || v.Hosts[0].DNS.Status != "ok" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "GET", e.base(), "", e.ck); strings.Contains(r.Body.String(), `"dns":{`) {
		t.Error("?dns=1 olmadan arama yapılmamalı")
	}
	// the site's DNS check lists them with their kind as role
	r = do(t, e.h, "GET", "/api/v1/sites/"+e.id+"/dns-check", "", e.ck)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"role":"subdomain"`) || !strings.Contains(r.Body.String(), `"role":"parked"`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// the customer sees the certificates of own addresses only
	cliBody := `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[` + e.id + `]}`
	do(t, e.h, "POST", "/api/v1/users", cliBody, e.ck)
	cli := do(t, e.h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	r = do(t, e.h, "GET", "/api/v1/ssl", "", cli)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "blog.shop.example.com") || !strings.Contains(r.Body.String(), "park.org") || strings.Contains(r.Body.String(), "baska.net") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// ssl retry accepts the addresses of the site, not other names
	if r := do(t, e.h, "POST", "/api/v1/sites/"+e.id+"/ssl/retry", `{"domain":"park.org"}`, e.ck); r.Code != 200 {
		t.Errorf("park alan adı için yeniden deneme: %d %s", r.Code, r.Body)
	}
	if r := do(t, e.h, "POST", "/api/v1/sites/"+e.id+"/ssl/retry", `{"domain":"baska.net"}`, e.ck); r.Code != 400 {
		t.Errorf("siteye ait olmayan ad: %d", r.Code)
	}
}

// Denetim AGEN-GUV-4: müşteri kendi alan adının altında alt alan adı açarken başka bir sitenin (başka kiracının)
// alan adının altına sunum yapamaz; yönetici bilerek yapabilir (yeni site açmakla aynı yetki). Düzeltme olmadan müşteri
// 200 alır.
func TestHostsNotUnderAnotherSitesDomain(t *testing.T) {
	e := newHostEnv(t)
	if _, err := e.st.CreateSite("blog.shop.example.com", "static", "active", 0, "", ""); err != nil { // başka kiracının site'i
		t.Fatal(err)
	}
	if _, err := e.st.CreateSite("hop.example.com", "static", "active", 0, "", ""); err != nil { // benzer ama ayrı: eşleşmemeli
		t.Fatal(err)
	}
	rr := do(t, e.h, "POST", "/api/v1/users", `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[`+e.id+`]}`, e.ck)
	if rr.Code != 201 {
		t.Fatal(rr.Code, rr.Body)
	}
	cli := do(t, e.h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()

	for _, h := range []string{"x.blog.shop.example.com", "blog.shop.example.com"} {
		n := len(e.prov.ops)
		r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"`+h+`"}`, cli)
		if r.Code != 403 || !strings.Contains(r.Body.String(), "başka bir sitenin") || len(e.prov.ops) != n {
			t.Errorf("müşteri %s ekleyememeli: %d %s", h, r.Code, r.Body)
		}
	}
	if r := do(t, e.h, "POST", e.base(), `{"kind":"subdomain","host":"y.shop.example.com"}`, cli); r.Code != 200 {
		t.Errorf("benzer adlı ayrı site engel olmamalı: %d %s", r.Code, r.Body)
	}
	// yönetici: park/ek alan adı olarak başka sitenin alt alan adını bilerek ekleyebilir (kasıtlı; docs/history/audit-2026-12.md AGEN-GUV-4)
	if r := do(t, e.h, "POST", e.base(), `{"kind":"addon","host":"x.diger.example.org"}`, e.ck); r.Code != 200 {
		t.Errorf("yönetici ek alan adı ekleyebilir: %d %s", r.Code, r.Body)
	}
}
