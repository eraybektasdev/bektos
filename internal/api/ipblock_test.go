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

// ipProv keeps one configuration per domain and applies the typed operations the way the agent does (same
// sites.* validators), so the API's confirm rules can be tested end to end.
type ipProv struct {
	sites.DryRun
	cfg  map[string]sites.IPBlockConfig
	ops  []string
	last sites.IPBlockOp
	dom  string
	fail bool
}

func (p *ipProv) IPBlock(d string, op sites.IPBlockOp) (sites.IPBlockResult, error) {
	p.ops = append(p.ops, op.Op)
	p.last, p.dom = op, d
	if p.fail {
		return sites.IPBlockResult{}, fmt.Errorf("Caddy yapılandırması geçersiz, değişiklik geri alındı")
	}
	if p.cfg == nil {
		p.cfg = map[string]sites.IPBlockConfig{}
	}
	c, ok := p.cfg[d]
	if !ok {
		c = sites.EmptyIPBlock()
		c.Hotlink.Extensions = sites.DefaultHotlinkExtensions
	}
	put := func(l *[]sites.IPEntry) {
		out := []sites.IPEntry{}
		for _, x := range *l {
			if x.Value != op.Entry.Value {
				out = append(out, x)
			}
		}
		*l = append(out, *op.Entry)
	}
	del := func(l *[]sites.IPEntry) error {
		out := []sites.IPEntry{}
		for _, x := range *l {
			if x.Value != op.Value {
				out = append(out, x)
			}
		}
		if len(out) == len(*l) {
			return fmt.Errorf("bu IP listede yok")
		}
		*l = out
		return nil
	}
	var err error
	switch op.Op {
	case "deny_add":
		put(&c.Deny)
	case "allow_add":
		put(&c.Allow)
	case "deny_del":
		err = del(&c.Deny)
	case "allow_del":
		err = del(&c.Allow)
	case "mode_set":
		c.AllowOnly, c.OnlyPaths = op.AllowOnly, op.Paths
	case "hotlink_set":
		c.Hotlink = *op.Hotlink
	case "get":
	}
	if err == nil && op.Op != "get" {
		c, err = sites.NormIPBlock(c)
	}
	if err != nil {
		return sites.IPBlockResult{}, err
	}
	p.cfg[d] = c
	return sites.IPBlockResult{Steps: []string{"tamam"}, Config: c}, nil
}

func ipEnv(t *testing.T) (http.Handler, *ipProv, []*http.Cookie, *store.Store) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &ipProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, d := range []string{"a.example.com", "b.example.com"} {
		if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"static"}`, ck); r.Code >= 300 {
			t.Skip("site oluşturulamadı", r.Code)
		}
	}
	return h, prov, ck, st
}

func TestIPBlockEndpointsValidateBeforeAgent(t *testing.T) {
	h, prov, ck, _ := ipEnv(t)
	base := "/api/v1/sites/1/ipblock"
	for _, c := range [][2]string{
		{"/deny", `{"value":"abc"}`}, {"/deny", `{"value":"1.2.3.4; reload"}`}, {"/deny", `{"value":"0.0.0.0/0"}`}, {"/deny", `{"value":"::/0"}`}, {"/deny", `{"value":"224.0.0.1"}`},
		{"/deny", `{"value":"1.2.3.4/33"}`}, {"/deny", `{"value":""}`}, {"/deny", `{"value":"1.2.3.4","note":"a\nb"}`}, {"/deny", `{"value":"1.2.3.4","note":"` + strings.Repeat("x", 61) + `"}`},
		{"/deny", `{"value":"1.2.3.4","bilinmeyen":1}`}, {"/deny", `{}`}, {"/allow", `{"value":"1.2.3.4 5.6.7.8"}`}, {"/allow", `{"value":"{http.request.remote}"}`},
	} {
		if r := do(t, h, "POST", base+c[0], c[1], ck); r.Code != 400 {
			t.Errorf("%s %s kabul edildi: %d", c[0], c[1], r.Code)
		}
	}
	for _, p := range []string{"/deny?value=abc", "/deny", "/allow?value=1.2.3.4%3Breload", "/allow?value=0.0.0.0/0"} {
		if r := do(t, h, "DELETE", base+p, "", ck); r.Code != 400 {
			t.Errorf("DELETE %s kabul edildi: %d", p, r.Code)
		}
	}
	for _, b := range []string{`{"allow_only":true,"paths":["wp-admin"],"confirm_domain":"a.example.com"}`, `{"allow_only":true,"paths":["/a*"]}`, `{"allow_only":true,"paths":["/a/../b"]}`,
		`{"allow_only":true,"paths":["/a b"]}`, `{"allow_only":false,"x":1}`} {
		if r := do(t, h, "PUT", base+"/mode", b, ck); r.Code != 400 {
			t.Errorf("kip kabul edildi: %s %d", b, r.Code)
		}
	}
	for _, b := range []string{`{"enabled":true,"extensions":["jp g"]}`, `{"enabled":true,"extensions":["a|b"]}`, `{"enabled":true,"allowed":["evil.com\nrespond 200"]}`,
		`{"enabled":true,"allowed":["a b.com"]}`, `{"enabled":true,"allowed":["http://x.com"]}`, `{"enabled":true,"confirm_domain":"x"}`} {
		if r := do(t, h, "PUT", base+"/hotlink", b, ck); r.Code != 400 {
			t.Errorf("hotlink kabul edildi: %s %d", b, r.Code)
		}
	}
	if len(prov.ops) != 0 {
		t.Fatalf("geçersiz istek ajana ulaştı: %v", prov.ops)
	}
}

func TestIPBlockEndpointsFlowAndConfirm(t *testing.T) {
	h, prov, ck, st := ipEnv(t)
	base := "/api/v1/sites/2/ipblock" // b.example.com; the test caller is 192.0.2.1
	r := do(t, h, "GET", base, "", ck)
	var v ipView
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &v) != nil || v.ClientIP != "192.0.2.1" || prov.dom != "b.example.com" || v.Limits["deny"] != sites.MaxIPDeny || len(v.DefaultExts) == 0 || v.Deny == nil || v.Allow == nil {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := do(t, h, "POST", base+"/deny", `{"value":"198.51.100.77/24","note":" saldırgan "}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if o := prov.last; o.Op != "deny_add" || o.Entry.Value != "198.51.100.0/24" || o.Entry.Note != "saldırgan" {
		t.Fatalf("kanonik girdi gitmeli: %+v", o.Entry)
	}
	// blocking the caller's own address (or a range holding it) needs the domain typed back
	n := len(prov.ops)
	for _, b := range []string{`{"value":"192.0.2.1"}`, `{"value":"192.0.2.0/24"}`, `{"value":"192.0.2.1","confirm_domain":"a.example.com"}`, `{"value":"192.0.2.1","confirm_domain":""}`} {
		if r := do(t, h, "POST", base+"/deny", b, ck); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız kendi IP engeli kabul edildi: %s %d %s", b, r.Code, r.Body)
		}
	}
	// a very wide range as well
	for _, b := range []string{`{"value":"203.0.0.0/8"}`, `{"value":"2001:db8::/32"}`, `{"value":"100.0.0.0/7"}`} {
		if r := do(t, h, "POST", base+"/deny", b, ck); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız geniş aralık kabul edildi: %s %d", b, r.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("onaysız istek ajana ulaştı")
	}
	if r := do(t, h, "POST", base+"/deny", `{"value":"203.0.0.0/16"}`, ck); r.Code != 200 {
		t.Fatalf("/16 onay istemez: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "POST", base+"/deny", `{"value":"192.0.2.1","confirm_domain":"b.example.com"}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	// the view now tells the caller they are blocked
	json.Unmarshal(do(t, h, "GET", base, "", ck).Body.Bytes(), &v)
	if v.YourStatus != "deny" || len(v.Deny) != 3 {
		t.Fatalf("%+v", v)
	}
	// an allow-list entry always passes, so the status turns to allow
	if r := do(t, h, "POST", base+"/allow", `{"value":"192.0.2.1","note":"ben"}`, ck); r.Code != 200 || prov.last.Op != "allow_add" {
		t.Fatal(r.Code, r.Body)
	}
	json.Unmarshal(do(t, h, "GET", base, "", ck).Body.Bytes(), &v)
	if v.YourStatus != "allow" {
		t.Fatalf("%+v", v)
	}
	if r := do(t, h, "DELETE", base+"/deny?value=192.0.2.1", "", ck); r.Code != 200 || prov.last.Op != "deny_del" || prov.last.Value != "192.0.2.1" {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "DELETE", base+"/deny?value=192.0.2.1", "", ck); r.Code != 400 {
		t.Fatal("olmayan engel silinemez:", r.Code)
	}
	// allow-only mode: needs the domain, and an allowed address
	n = len(prov.ops)
	for _, b := range []string{`{"allow_only":true}`, `{"allow_only":true,"confirm_domain":"a.example.com"}`, `{"allow_only":true,"paths":["/wp-admin"]}`} {
		if r := do(t, h, "PUT", base+"/mode", b, ck); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
			t.Errorf("onaysız kip kabul edildi: %s %d", b, r.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("onaysız kip isteği ajana ulaştı")
	}
	if r := do(t, h, "PUT", base+"/mode", `{"allow_only":true,"paths":["/wp-admin/","/giris"],"confirm_domain":"b.example.com"}`, ck); r.Code != 200 || prov.last.Op != "mode_set" || !prov.last.AllowOnly || len(prov.last.Paths) != 2 || prov.last.Paths[0] != "/wp-admin" {
		t.Fatalf("%d %s %+v", r.Code, r.Body, prov.last)
	}
	// the last allowed address cannot go while the mode is on; the caller's own address needs the domain
	if r := do(t, h, "DELETE", base+"/allow?value=192.0.2.1", "", ck); r.Code != 400 || !strings.Contains(r.Body.String(), "confirm_domain") {
		t.Fatalf("kendi IP'nizi izinli listeden çıkarmak onay ister: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "DELETE", base+"/allow?value=192.0.2.1&confirm_domain=b.example.com", "", ck); r.Code != 400 || !strings.Contains(r.Body.String(), "en az bir") {
		t.Fatalf("son izinli IP silinemez: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "PUT", base+"/mode", `{"allow_only":false,"paths":["/x"]}`, ck); r.Code != 200 || prov.last.AllowOnly || len(prov.last.Paths) != 0 {
		t.Fatalf("kapatmak onay istemez, yollar temizlenir: %d %s %+v", r.Code, r.Body, prov.last)
	}
	// hotlink: no confirm needed; canonical form goes to the agent
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":true,"extensions":[".PNG","jpg"],"allowed":["Partner.example.org"],"block_empty":true}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if hl := prov.last.Hotlink; prov.last.Op != "hotlink_set" || !hl.Enabled || !hl.BlockEmpty || strings.Join(hl.Extensions, ",") != "png,jpg" || hl.Allowed[0] != "partner.example.org" {
		t.Fatalf("%+v", hl)
	}
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":true,"extensions":[]}`, ck); r.Code != 200 || len(prov.last.Hotlink.Extensions) != len(sites.DefaultHotlinkExtensions) {
		t.Fatalf("boş uzantı listesi varsayılanlar: %d %+v", r.Code, prov.last.Hotlink)
	}
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":false}`, ck); r.Code != 200 || prov.last.Hotlink.Enabled {
		t.Fatal(r.Code, r.Body)
	}
	// fields left out keep the saved value: a bare enabled:false must not wipe the settings
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":true,"extensions":["png"],"allowed":["ortak.example.org"],"block_empty":true}`, ck); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":false}`, ck); r.Code != 200 || prov.last.Hotlink.Enabled || strings.Join(prov.last.Hotlink.Extensions, ",") != "png" || len(prov.last.Hotlink.Allowed) != 1 || !prov.last.Hotlink.BlockEmpty {
		t.Fatalf("kapatınca ayarlar korunmalı: %d %+v", r.Code, prov.last.Hotlink)
	}
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":true,"allowed":[],"block_empty":false}`, ck); r.Code != 200 || len(prov.last.Hotlink.Allowed) != 0 || prov.last.Hotlink.BlockEmpty || strings.Join(prov.last.Hotlink.Extensions, ",") != "png" {
		t.Fatalf("boş liste temizler: %d %+v", r.Code, prov.last.Hotlink)
	}
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":true,"extensions":[]}`, ck); r.Code != 200 || len(prov.last.Hotlink.Extensions) != len(sites.DefaultHotlinkExtensions) {
		t.Fatalf("boş uzantı listesi varsayılanlara döner: %d %+v", r.Code, prov.last.Hotlink)
	}
	// audit: every change is recorded
	a, _ := st.ListAudit(60)
	txt := fmt.Sprint(a)
	for _, want := range []string{"ipblock.deny.add", "ipblock.deny.delete", "ipblock.allow.add", "ipblock.mode", "ipblock.hotlink", "198.51.100.0/24 saldırgan"} {
		if !strings.Contains(txt, want) {
			t.Errorf("denetim kaydında %s yok", want)
		}
	}
	// agent failure is shown and audited as failed
	prov.fail = true
	if r := do(t, h, "POST", base+"/deny", `{"value":"198.51.100.9"}`, ck); r.Code != 400 || !strings.Contains(r.Body.String(), "geri alındı") {
		t.Fatal(r.Code, r.Body)
	}
	if a, _ := st.ListAudit(5); !strings.Contains(fmt.Sprint(a), "ipblock.deny.add.failed") {
		t.Fatal("başarısız deneme denetlenmeli")
	}
	if r := do(t, h, "GET", "/api/v1/sites/99/ipblock", "", ck); r.Code != 404 {
		t.Fatal(r.Code)
	}
}

func TestIPBlockEndpointsAccessControl(t *testing.T) {
	h, prov, ck, _ := ipEnv(t)
	base := "/api/v1/sites/1/ipblock"
	mkTok := func(body string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, ck)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Token
	}
	ro := mkTok(`{"name":"okur","scope":"read"}`)
	if rr := bearer(h, "GET", base, "", ro); rr.Code != 200 {
		t.Fatalf("salt okunur token okuyabilir: %d", rr.Code)
	}
	n := len(prov.ops)
	for _, c := range [][3]string{{"POST", "/deny", `{"value":"198.51.100.1"}`}, {"DELETE", "/deny?value=198.51.100.1", ""}, {"POST", "/allow", `{"value":"198.51.100.1"}`},
		{"DELETE", "/allow?value=198.51.100.1", ""}, {"PUT", "/mode", `{"allow_only":false}`}, {"PUT", "/hotlink", `{"enabled":false}`}} {
		if rr := bearer(h, c[0], base+c[1], c[2], ro); rr.Code != 403 {
			t.Errorf("salt okunur token yazamaz: %v %d", c, rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("salt okunur token ajana ulaştı")
	}
	// a custom token with no "sites" permission cannot touch it either; "read" only reads
	cr := mkTok(`{"name":"ozel","scope":"custom","perms":{"sites":"read"}}`)
	cn := mkTok(`{"name":"files","scope":"custom","perms":{"files":"write"}}`)
	if cr == "" || cn == "" {
		t.Fatal("özel izinli token oluşturulamadı")
	}
	if rr := bearer(h, "GET", base, "", cr); rr.Code != 200 {
		t.Errorf("sites:read okuyabilir: %d", rr.Code)
	}
	if rr := bearer(h, "POST", base+"/deny", `{"value":"198.51.100.1"}`, cr); rr.Code != 403 {
		t.Errorf("sites:read yazamaz: %d", rr.Code)
	}
	if rr := bearer(h, "GET", base, "", cn); rr.Code != 403 {
		t.Errorf("sites izni olmayan token okuyamaz: %d", rr.Code)
	}
	// full token restricted to site 2: site 1 is off limits
	scoped := mkTok(`{"name":"tek","scope":"full","sites":[2]}`)
	if scoped == "" {
		t.Skip("site kısıtlı token oluşturulamadı")
	}
	if rr := bearer(h, "POST", base+"/deny", `{"value":"198.51.100.1"}`, scoped); rr.Code != 403 {
		t.Errorf("kısıtlı token başka siteye yazamaz: %d", rr.Code)
	}
	if rr := bearer(h, "POST", "/api/v1/sites/2/ipblock/deny", `{"value":"198.51.100.1"}`, scoped); rr.Code != 200 {
		t.Errorf("kısıtlı token kendi sitesine yazabilir: %d", rr.Code)
	}
	// a client reaches only its own site; a viewer only reads
	for _, u := range []string{`{"username":"musteri","password":"correct-horse-battery","role":"client","sites":[2]}`, `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`} {
		if r := do(t, h, "POST", "/api/v1/users", u, ck); r.Code >= 300 {
			t.Fatal(r.Code, r.Body)
		}
	}
	login := func(name string) []*http.Cookie {
		return do(t, h, "POST", "/api/v1/login", `{"username":"`+name+`","password":"correct-horse-battery"}`, nil).Result().Cookies()
	}
	cl, vw := login("musteri"), login("izleyici")
	if r := do(t, h, "POST", "/api/v1/sites/2/ipblock/deny", `{"value":"198.51.100.2"}`, cl); r.Code != 200 {
		t.Errorf("müşteri kendi sitesine yazabilir: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "POST", base+"/deny", `{"value":"198.51.100.2"}`, cl); r.Code != 403 {
		t.Errorf("müşteri başkasının sitesine yazamaz: %d", r.Code)
	}
	if r := do(t, h, "GET", base, "", cl); r.Code != 403 {
		t.Errorf("müşteri başkasının sitesini okuyamaz: %d", r.Code)
	}
	if r := do(t, h, "GET", base, "", vw); r.Code != 200 {
		t.Errorf("izleyici okuyabilir: %d", r.Code)
	}
	if r := do(t, h, "PUT", base+"/hotlink", `{"enabled":false}`, vw); r.Code != 403 {
		t.Errorf("izleyici yazamaz: %d", r.Code)
	}
	if r := do(t, h, "GET", base, "", nil); r.Code != 401 {
		t.Errorf("oturumsuz: %d", r.Code)
	}
}

func TestOpenAPIListsIPBlockRoutes(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	rr := do(t, h, "GET", "/api/v1/openapi.json", "", nil)
	for _, want := range []string{"/api/v1/sites/{id}/ipblock", "/api/v1/sites/{id}/ipblock/deny", "/api/v1/sites/{id}/ipblock/allow", "/api/v1/sites/{id}/ipblock/mode", "/api/v1/sites/{id}/ipblock/hotlink"} {
		if !strings.Contains(rr.Body.String(), want) {
			t.Errorf("%s şemada yok", want)
		}
	}
}
