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

	"github.com/bektos/bektos/internal/store"
)

const rid = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func dnsEnv(t *testing.T) (http.Handler, []*http.Cookie, *[]string, *store.Store) {
	t.Helper()
	cf, calls := fakeCF(t)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	srv := New(st, &sslProv{})
	srv.cfBase = cf.URL
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	if rr := do(t, h, "PUT", "/api/v1/dns", `{"token":"good","server_ip":"203.0.113.5"}`, ck); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	return h, ck, calls, st
}

func countCalls(calls *[]string, prefix string) int {
	n := 0
	for _, c := range *calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func lastAudit(t *testing.T, st *store.Store, sub string) string {
	t.Helper()
	l, _ := st.ListAuditLike(sub, 5)
	if len(l) == 0 {
		t.Fatalf("denetim kaydı yok: %s", sub)
	}
	return l[0].Action + " | " + l[0].Detail
}

func TestDNSUpdateRecord(t *testing.T) {
	h, ck, calls, st := dnsEnv(t)
	path := "/api/v1/dns/zones/" + zid + "/records/" + rid
	good := `{"type":"A","name":"example.com","content":"203.0.113.9","ttl":300,"proxied":false}`
	for _, bad := range []string{
		`{"type":"SOA","name":"example.com","content":"x","ttl":1}`,
		`{"type":"A","name":"example.com","content":"not-an-ip","ttl":1}`,
		`{"type":"A","name":"example.com","content":"2001:db8::1","ttl":1}`,
		`{"type":"AAAA","name":"example.com","content":"1.2.3.4","ttl":1}`,
		`{"type":"A","name":"example.com","content":"1.2.3.4","ttl":5}`,
		`{"type":"TXT","name":"example.com","content":"a\nb","ttl":1}`,
		`{"type":"MX","name":"example.com","content":"mx.example.com","ttl":1}`,
		`{"type":"TXT","name":"example.com","content":"v","ttl":1,"proxied":true}`,
		`yok`,
	} {
		if rr := do(t, h, "PUT", path, bad, ck); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if countCalls(calls, "PUT /zones") != 0 {
		t.Fatal("geçersiz kayıt Cloudflare'e gitmemeli")
	}
	if rr := do(t, h, "PUT", "/api/v1/dns/zones/"+zid+"/records/zz", good, ck); rr.Code != 400 {
		t.Errorf("geçersiz kayıt kimliği: %d", rr.Code)
	}
	if rr := do(t, h, "PUT", "/api/v1/dns/zones/"+strings.Repeat("e", 32)+"/records/"+rid, good, ck); rr.Code != 404 {
		t.Errorf("başka hesabın bölgesi: %d", rr.Code)
	}
	if rr := do(t, h, "PUT", "/api/v1/dns/zones/"+zid+"/records/"+strings.Repeat("d", 32), good, ck); rr.Code != 404 {
		t.Errorf("olmayan kayıt: %d", rr.Code)
	}
	if countCalls(calls, "PUT /zones") != 0 {
		t.Fatal("olmayan kayıt güncellenmemeli")
	}
	rr := do(t, h, "PUT", path, good, ck)
	if rr.Code != 200 || countCalls(calls, "PUT /zones/"+zid+"/dns_records/"+rid) != 1 {
		t.Fatalf("%d %s %v", rr.Code, rr.Body, *calls)
	}
	// görece ad tam ada çevrilir
	rr = do(t, h, "PUT", path, `{"type":"A","name":"@","content":"203.0.113.9","ttl":1}`, ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"name":"example.com"`) {
		t.Fatalf("@ -> bölge adı: %d %s", rr.Code, rr.Body)
	}
	a := lastAudit(t, st, "dns.update")
	if !strings.Contains(a, "1.1.1.1") || !strings.Contains(a, "203.0.113.9") || !strings.Contains(a, "→") {
		t.Fatalf("denetim kaydı eski ve yeni değeri içermeli: %s", a)
	}
	// oturumsuz ve token
	if rr := do(t, h, "PUT", path, good, nil); rr.Code != 401 {
		t.Errorf("oturumsuz: %d", rr.Code)
	}
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"a","scope":"full"}`, ck)
	var out struct{ Token string }
	_ = json.Unmarshal(tk.Body.Bytes(), &out)
	if rr := bearer(h, "PUT", path, good, out.Token); rr.Code != 403 {
		t.Errorf("token DNS kaydını düzenleyememeli: %d", rr.Code)
	}
	if rr := bearer(h, "POST", "/api/v1/dns/zones/"+zid+"/bulk", `{"records":[]}`, out.Token); rr.Code != 403 {
		t.Errorf("token toplu ekleyememeli: %d", rr.Code)
	}
}

func TestDNSUpdateViewerForbidden(t *testing.T) {
	h, ck, _, _ := dnsEnv(t)
	do(t, h, "POST", "/api/v1/users", `{"username":"izleyici","password":"uzun-bir-parola-1","role":"viewer"}`, ck)
	vk := do(t, h, "POST", "/api/v1/login", `{"username":"izleyici","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	if rr := do(t, h, "PUT", "/api/v1/dns/zones/"+zid+"/records/"+rid, `{"type":"A","name":"example.com","content":"1.2.3.4","ttl":1}`, vk); rr.Code != 403 {
		t.Errorf("izleyici düzenleyememeli: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/dns/zones/"+zid+"/bulk", `{"records":[{"type":"TXT","name":"a","content":"b","ttl":1}]}`, vk); rr.Code != 403 {
		t.Errorf("izleyici toplu ekleyemez: %d", rr.Code)
	}
}

func TestDNSBulk(t *testing.T) {
	h, ck, calls, st := dnsEnv(t)
	path := "/api/v1/dns/zones/" + zid + "/bulk"
	post := func(body string) (int, map[string]any) {
		rr := do(t, h, "POST", path, body, ck)
		var m map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &m)
		return rr.Code, m
	}
	if c, _ := post(`{"records":[]}`); c != 400 {
		t.Errorf("boş liste: %d", c)
	}
	var many []string
	for i := 0; i < dnsBulkMax+1; i++ {
		many = append(many, fmt.Sprintf(`{"type":"TXT","name":"t%d","content":"v","ttl":1}`, i))
	}
	if c, _ := post(`{"records":[` + strings.Join(many, ",") + `]}`); c != 400 {
		t.Errorf("çok kayıt: %d", c)
	}
	if rr := do(t, h, "POST", "/api/v1/dns/zones/zz/bulk", `{"records":[{"type":"TXT","name":"a","content":"b","ttl":1}]}`, ck); rr.Code != 400 {
		t.Errorf("geçersiz bölge: %d", rr.Code)
	}
	if rr := do(t, h, "POST", "/api/v1/dns/zones/"+strings.Repeat("e", 32)+"/bulk", `{"records":[{"type":"TXT","name":"a","content":"b","ttl":1}]}`, ck); rr.Code != 404 {
		t.Errorf("başka hesabın bölgesi: %d", rr.Code)
	}
	// biri geçersiz → hiçbiri yazılmaz
	c, m := post(`{"records":[{"type":"TXT","name":"ok","content":"v","ttl":1},{"type":"A","name":"bad","content":"nope","ttl":1},{"type":"TXT","name":"x.other.org.","content":"v","ttl":1}]}`)
	res, _ := m["results"].([]any)
	if c != 400 || len(res) != 3 || res[1].(map[string]any)["status"] != "invalid" || res[2].(map[string]any)["status"] != "invalid" || res[0].(map[string]any)["status"] != "planned" {
		t.Fatalf("%d %v", c, m)
	}
	if countCalls(calls, "POST /zones") != 0 {
		t.Fatal("geçersiz toplu istek hiçbir şey yazmamalı")
	}
	// önizlemede geçersizlik 200 ile satır satır görünür (arayüz bunu gösterir), yine de yazılmaz
	c, m = post(`{"dry_run":true,"records":[{"type":"TXT","name":"ok","content":"v","ttl":1},{"type":"A","name":"bad","content":"nope","ttl":1}]}`)
	if c != 200 || m["invalid"].(float64) != 1 || countCalls(calls, "POST /zones") != 0 {
		t.Fatalf("önizleme geçersiz: %d %v", c, m)
	}
	batch := `[{"type":"A","name":"example.com","content":"1.1.1.1","ttl":1},
		{"type":"A","name":"www","content":"203.0.113.5","ttl":300},
		{"type":"A","name":"WWW.example.com.","content":"203.0.113.5","ttl":300},
		{"type":"MX","name":"@","content":"mx.example.com","ttl":1,"priority":10},
		{"type":"TXT","name":"_dmarc","content":"v=DMARC1; p=none","ttl":1}]`
	// önizleme: yazmaz
	c, m = post(`{"dry_run":true,"records":` + batch + `}`)
	if c != 200 || m["dry_run"] != true || m["planned"].(float64) != 3 || m["skipped"].(float64) != 2 || m["created"].(float64) != 0 {
		t.Fatalf("önizleme: %d %v", c, m)
	}
	if countCalls(calls, "POST /zones") != 0 {
		t.Fatal("önizleme yazmamalı")
	}
	// uygula
	c, m = post(`{"records":` + batch + `}`)
	if c != 200 || m["created"].(float64) != 3 || m["skipped"].(float64) != 2 || m["failed"].(float64) != 0 {
		t.Fatalf("uygulama: %d %v", c, m)
	}
	if n := countCalls(calls, "POST /zones/"+zid+"/dns_records"); n != 3 {
		t.Fatalf("3 kayıt yazılmalıydı: %d", n)
	}
	st1 := m["results"].([]any)
	if st1[0].(map[string]any)["status"] != "exists" || st1[2].(map[string]any)["status"] != "duplicate" || st1[1].(map[string]any)["name"] != "www.example.com" {
		t.Fatalf("durumlar: %v", st1)
	}
	if a := lastAudit(t, st, "dns.bulk"); !strings.Contains(a, "3 eklendi") {
		t.Fatalf("denetim: %s", a)
	}
	// ikinci çalıştırma: hepsi zaten var
	c, m = post(`{"records":` + batch + `}`)
	if c != 200 || m["created"].(float64) != 0 || m["skipped"].(float64) != 5 {
		t.Fatalf("yineleme: %d %v", c, m)
	}
	if n := countCalls(calls, "POST /zones/"+zid+"/dns_records"); n != 3 {
		t.Fatalf("yinelemede yazılmamalı: %d", n)
	}
}

// siteDNS: site 1 ("a.example.com") için dns-check; lookup tablosu verilen yanıtları taklit eder.
func TestSiteDNSCheck(t *testing.T) {
	cf, _ := fakeCF(t)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &sslProv{aliases: []string{"eski.example.org", "proxy.example.com"}}
	srv := New(st, prov)
	srv.cfBase = cf.URL
	srv.localIPs = func() []net.IP { return nil }
	table := map[string][]string{
		"a.example.com":     {"203.0.113.5"},
		"www.a.example.com": {"198.51.100.7"},
		"eski.example.org":  nil,
		"proxy.example.com": {"104.16.0.1"},
	}
	srv.lookupHost = func(ctx context.Context, host string) ([]string, error) {
		v, ok := table[host]
		if !ok {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		if host == "eski.example.org" {
			return nil, &net.DNSError{Err: "timeout", Name: host, IsTimeout: true}
		}
		return v, nil
	}
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, d := range []string{"a.example.com", "b.example.com"} {
		if r := do(t, h, "POST", "/api/v1/sites", `{"domain":"`+d+`","kind":"wordpress","admin_email":"a@b.com"}`, ck); r.Code >= 300 {
			t.Fatal(r.Code, r.Body)
		}
	}
	type resp struct {
		Status   string `json:"status"`
		ServerIP string `json:"server_ip"`
		Rows     []dnsRow
		CFErr    string `json:"cloudflare_error"`
	}
	get := func(path string, cookies []*http.Cookie) (int, resp) {
		rr := do(t, h, "GET", path, "", cookies)
		var o resp
		_ = json.Unmarshal(rr.Body.Bytes(), &o)
		return rr.Code, o
	}
	status := func(o resp) map[string]string {
		m := map[string]string{}
		for _, r := range o.Rows {
			m[r.Domain] = r.Status
		}
		return m
	}
	// sunucu IP'si bilinmiyor → "unknown" (yanlış "uyuşmuyor" demez)
	c, o := get("/api/v1/sites/1/dns-check", ck)
	if c != 200 || o.Status != "unknown" || status(o)["a.example.com"] != "unknown" {
		t.Fatalf("IP yokken: %d %+v", c, o)
	}
	if r := do(t, h, "GET", "/api/v1/sites/abc/dns-check", "", ck); r.Code != 400 {
		t.Errorf("geçersiz id: %d", r.Code)
	}
	if r := do(t, h, "GET", "/api/v1/sites/99/dns-check", "", ck); r.Code != 404 {
		t.Errorf("olmayan site: %d", r.Code)
	}
	if r := do(t, h, "GET", "/api/v1/sites/1/dns-check", "", nil); r.Code != 401 {
		t.Errorf("oturumsuz: %d", r.Code)
	}
	_ = st.SetSetting(dnsIPKey, "203.0.113.5")
	c, o = get("/api/v1/sites/1/dns-check", ck)
	m := status(o)
	if c != 200 || o.Status != "ok" || o.ServerIP != "203.0.113.5" || m["a.example.com"] != "ok" || m["www.a.example.com"] != "mismatch" || m["eski.example.org"] != "error" || m["proxy.example.com"] != "mismatch" {
		t.Fatalf("IP varken (Cloudflare bağlı değil): %d %+v", c, o)
	}
	// Cloudflare bağlı: proxy açık kayıt "proxied" olur (fakeCF: example.com proxied=true)
	_ = st.SetSetting(dnsTokenKey, "good")
	table["a.example.com"] = []string{"198.51.100.99"}
	if rr := do(t, h, "POST", "/api/v1/dns/zones/"+zid+"/records", `{"type":"A","name":"a.example.com","content":"203.0.113.5","ttl":1,"proxied":true}`, ck); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	c, o = get("/api/v1/sites/1/dns-check", ck)
	if c != 200 || o.Status != "proxied" {
		t.Fatalf("proxy: %d %+v", c, o)
	}
	if status(o)["www.a.example.com"] != "mismatch" {
		t.Errorf("proxy olmayan kayıt uyuşmuyor kalmalı: %+v", o.Rows)
	}
	// sunucunun kendi genel adresi de kabul edilir
	_ = st.DeleteSetting(dnsTokenKey)
	_ = st.DeleteSetting(dnsIPKey)
	srv.localIPs = func() []net.IP { return []net.IP{net.ParseIP("198.51.100.99")} }
	if c, o = get("/api/v1/sites/1/dns-check", ck); o.Status != "ok" {
		t.Fatalf("kendi adresi: %d %+v", c, o)
	}
	// müşteri: yalnızca kendi sitesi
	do(t, h, "POST", "/api/v1/users", `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[1]}`, ck)
	cc := do(t, h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	if c, _ = get("/api/v1/sites/1/dns-check", cc); c != 200 {
		t.Errorf("müşteri kendi sitesini görmeli: %d", c)
	}
	if c, _ = get("/api/v1/sites/2/dns-check", cc); c != 403 {
		t.Errorf("müşteri başka siteyi görmemeli: %d", c)
	}
	// site kısıtlı token
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"k","scope":"read","sites":[1]}`, ck)
	var out struct{ Token string }
	_ = json.Unmarshal(tk.Body.Bytes(), &out)
	if rr := bearer(h, "GET", "/api/v1/sites/1/dns-check", "", out.Token); rr.Code != 200 {
		t.Errorf("kısıtlı token kendi sitesi: %d", rr.Code)
	}
	if rr := bearer(h, "GET", "/api/v1/sites/2/dns-check", "", out.Token); rr.Code != 403 {
		t.Errorf("kısıtlı token başka site: %d", rr.Code)
	}
	if resourceOf("/api/v1/sites/1/dns-check") != "sites" {
		t.Error("dns-check 'sites' kaynağına bağlı olmalı")
	}
}
