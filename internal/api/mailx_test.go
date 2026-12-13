package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type mailxProv struct {
	sites.DryRun
	ops  []sites.MailOp
	spf  string
	host string
}

func (m *mailxProv) Mail(op sites.MailOp) (sites.MailResult, error) {
	m.ops = append(m.ops, op)
	if op.Local == "bad" {
		return sites.MailResult{}, errors.New("geçersiz")
	}
	p := 10
	host := m.host
	if host == "" {
		host = "mail.example.com"
	}
	spf := m.spf
	if spf == "" {
		spf = "v=spf1 mx -all"
	}
	res := sites.MailResult{Ready: true, Hostname: host, Domains: []sites.MailDomain{{Name: "example.com", Records: []sites.MailRecord{
		{Type: "MX", Name: "example.com", Content: host, Priority: &p},
		{Type: "TXT", Name: "example.com", Content: spf},
		{Type: "TXT", Name: "_dmarc.example.com", Content: "v=DMARC1; p=none; rua=mailto:postmaster@example.com"},
		{Type: "TXT", Name: "bektos._domainkey.example.com", Content: "v=DKIM1; k=rsa; p=ABCDEF123"},
		{Type: "A", Name: host},
	}}}}
	if op.Op == "box_reset" {
		res.Password = "Sifirlanan-Parola-77"
	}
	return res, nil
}

func newMailX(t *testing.T) (*Server, http.Handler, *mailxProv, []*http.Cookie) {
	t.Helper()
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &mailxProv{}
	srv := New(st, prov)
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	return srv, h, prov, ck
}

func TestMailXRoutesAreSessionOnly(t *testing.T) {
	_, h, prov, ck := newMailX(t)
	cases := []struct{ m, p, body, op string }{
		{"PUT", "/api/v1/mail/boxes/quota", `{"domain":"example.com","local":"ali","quota_mb":500}`, "box_quota"},
		{"POST", "/api/v1/mail/boxes/reset", `{"domain":"example.com","local":"ali"}`, "box_reset"},
		{"PUT", "/api/v1/mail/forwards", `{"domain":"example.com","local":"ali","dests":["a@b.com","c@d.com"],"keep_copy":true}`, "fwd_set"},
		{"DELETE", "/api/v1/mail/forwards/example.com/ali", ``, "fwd_del"},
		{"PUT", "/api/v1/mail/autoresponders", `{"domain":"example.com","local":"ali","subject":"Tatil","body":"Dönüyorum","until":"2099-01-01","days":2}`, "auto_set"},
		{"DELETE", "/api/v1/mail/autoresponders/example.com/ali", ``, "auto_del"},
	}
	for _, c := range cases {
		rr := do(t, h, c.m, c.p, c.body, ck)
		if rr.Code != 200 {
			t.Fatalf("%s %s: %d %s", c.m, c.p, rr.Code, rr.Body)
		}
		if got := prov.ops[len(prov.ops)-1]; got.Op != c.op || got.Domain != "example.com" || got.Local != "ali" {
			t.Fatalf("%s: ajana giden işlem %+v", c.p, got)
		}
	}
	if f := prov.ops[2]; len(f.Dests) != 2 || !f.KeepCopy || f.Dests[0] != "a@b.com" {
		t.Fatalf("yönlendirme alanları taşınmadı: %+v", f)
	}
	if a := prov.ops[4]; a.Subject != "Tatil" || a.Body != "Dönüyorum" || a.Until != "2099-01-01" || a.Days != 2 {
		t.Fatalf("otomatik yanıt alanları taşınmadı: %+v", a)
	}
	if q := prov.ops[0]; q.QuotaMB != 500 {
		t.Fatalf("kota taşınmadı: %+v", q)
	}
	// kota oluştururken de verilebilir
	if rr := do(t, h, "POST", "/api/v1/mail/boxes", `{"domain":"example.com","local":"yeni","password":"cok-gizli-parola-1","quota_mb":250}`, ck); rr.Code != 200 || prov.ops[len(prov.ops)-1].QuotaMB != 250 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "PUT", "/api/v1/mail/boxes/quota", `{"domain":"example.com","local":"bad","quota_mb":5}`, ck); rr.Code != 400 {
		t.Fatalf("ajan hatası 400 olmalı: %d", rr.Code)
	}

	// token: okuyabilir (usage, check), hiçbir değiştirme ucuna giremez
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"a","scope":"full"}`, ck).Body.String()
	i := strings.Index(tk, `"token":"`)
	token := tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	try := func(m, p string) int {
		req := httptest.NewRequest(m, p, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if try("GET", "/api/v1/mail/usage") != 200 {
		t.Fatal("token kullanımı okuyabilmeli")
	}
	for _, c := range cases {
		if code := try(c.m, c.p); code != 403 {
			t.Errorf("token ile %s %s yapılabildi: %d", c.m, c.p, code)
		}
	}
}

func TestMailXResetPasswordShownOnceNeverLogged(t *testing.T) {
	_, h, _, ck := newMailX(t)
	req := httptest.NewRequest("POST", "/api/v1/mail/boxes/reset", strings.NewReader(`{"domain":"example.com","local":"ali"}`))
	req.AddCookie(ck[0])
	req.Header.Set("X-Requested-With", "x")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Sifirlanan-Parola-77") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("parola içeren yanıt önbelleğe alınmamalı")
	}
	// the following reads must not repeat it
	if rr := do(t, h, "GET", "/api/v1/mail", "", ck); strings.Contains(rr.Body.String(), "Sifirlanan") {
		t.Fatal("parola durum yanıtında görünmemeli")
	}
}

func TestMailXAuditHasNoSecrets(t *testing.T) {
	srv, h, _, ck := newMailX(t)
	do(t, h, "POST", "/api/v1/mail/boxes/reset", `{"domain":"example.com","local":"ali"}`, ck)
	do(t, h, "PUT", "/api/v1/mail/autoresponders", `{"domain":"example.com","local":"ali","subject":"GIZLI-KONU","body":"GIZLI-ILETI-METNI","days":1}`, ck)
	do(t, h, "PUT", "/api/v1/mail/forwards", `{"domain":"example.com","local":"ali","dests":["x@y.com"]}`, ck)
	rows, _ := srv.st.ListAudit(50)
	var actions []string
	for _, a := range rows {
		actions = append(actions, a.Action)
		for _, bad := range []string{"Sifirlanan", "GIZLI-KONU", "GIZLI-ILETI"} {
			if strings.Contains(a.Detail, bad) || strings.Contains(a.Action, bad) {
				t.Fatalf("denetim kaydında gizli veri: %+v", a)
			}
		}
	}
	for _, want := range []string{"mail.box.reset", "mail.auto.set", "mail.forward.set"} {
		if !strings.Contains(strings.Join(actions, " "), want) {
			t.Errorf("denetim kaydı %s yok: %v", want, actions)
		}
	}
}

func TestMailXRoles(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, &mailxProv{}).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	for _, b := range []string{`{"username":"izleyici","password":"uzun-bir-parola-1","role":"viewer"}`, `{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[` + strconv.FormatInt(a.ID, 10) + `]}`} {
		if rr := do(t, h, "POST", "/api/v1/users", b, adm); rr.Code != 201 {
			t.Fatal(rr.Code, rr.Body)
		}
	}
	login := func(u string) []*http.Cookie {
		return do(t, h, "POST", "/api/v1/login", `{"username":"`+u+`","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	}
	view, cli := login("izleyici"), login("musteri")
	for _, p := range []string{"/api/v1/mail/usage", "/api/v1/mail/check/example.com"} {
		if c := do(t, h, "GET", p, "", view).Code; c == 403 {
			t.Errorf("izleyici okuyabilmeli %s: %d", p, c)
		}
		if c := do(t, h, "GET", p, "", cli).Code; c != 403 {
			t.Errorf("müşteri %s okuyamamalı: %d", p, c)
		}
	}
	for _, c := range []struct{ m, p string }{{"PUT", "/api/v1/mail/boxes/quota"}, {"POST", "/api/v1/mail/boxes/reset"}, {"PUT", "/api/v1/mail/forwards"}, {"PUT", "/api/v1/mail/autoresponders"}} {
		if code := do(t, h, c.m, c.p, `{"domain":"example.com","local":"ali"}`, view).Code; code != 403 {
			t.Errorf("izleyici %s %s yapamamalı: %d", c.m, c.p, code)
		}
	}
}

// --- DNS denetimi ---

func checkOf(t *testing.T, body []byte) (string, map[string]mailCheck) {
	t.Helper()
	var out struct {
		Status string      `json:"status"`
		Checks []mailCheck `json:"checks"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err, string(body))
	}
	m := map[string]mailCheck{}
	for _, c := range out.Checks {
		m[c.ID] = c
	}
	return out.Status, m
}

type fakeDNS struct {
	txt  map[string][]string
	mx   []string
	host []string
	ptr  []string
	fail map[string]bool
}

func (f *fakeDNS) install(srv *Server) {
	srv.lookupHost = func(_ context.Context, h string) ([]string, error) {
		if f.fail["host"] {
			return nil, errors.New("zaman aşımı")
		}
		if h == "example.com" || h == "mail.example.com" {
			if f.host == nil {
				return nil, &net.DNSError{IsNotFound: true}
			}
			return f.host, nil
		}
		return nil, &net.DNSError{IsNotFound: true}
	}
	srv.localIPs = func() []net.IP { return nil }
	srv.mailLookup = &mailLookups{
		TXT: func(_ context.Context, n string) ([]string, error) {
			if f.fail[n] {
				return nil, errors.New("SERVFAIL")
			}
			if v, ok := f.txt[n]; ok {
				return v, nil
			}
			return nil, &net.DNSError{IsNotFound: true}
		},
		MX: func(_ context.Context, n string) ([]*net.MX, error) {
			var out []*net.MX
			for _, h := range f.mx {
				out = append(out, &net.MX{Host: h, Pref: 10})
			}
			if len(out) == 0 {
				return nil, &net.DNSError{IsNotFound: true}
			}
			return out, nil
		},
		Addr: func(_ context.Context, ip string) ([]string, error) {
			if len(f.ptr) == 0 {
				return nil, &net.DNSError{IsNotFound: true}
			}
			return f.ptr, nil
		},
	}
}

func healthyDNS() *fakeDNS {
	return &fakeDNS{
		txt: map[string][]string{
			"example.com":                   {"v=spf1 mx -all"},
			"_dmarc.example.com":            {"v=DMARC1; p=quarantine; rua=mailto:postmaster@example.com"},
			"bektos._domainkey.example.com": {"v=DKIM1; k=rsa; p=ABC" + "DEF123"},
		},
		mx: []string{"mail.example.com."}, host: []string{"203.0.113.5"}, ptr: []string{"mail.example.com."},
	}
}

func TestMailDNSCheck(t *testing.T) {
	srv, h, _, ck := newMailX(t)
	_ = srv.st.SetSetting(dnsIPKey, "203.0.113.5")
	get := func() (int, string, map[string]mailCheck, string) {
		rr := do(t, h, "GET", "/api/v1/mail/check/example.com", "", ck)
		if rr.Code != 200 {
			return rr.Code, "", nil, rr.Body.String()
		}
		s, m := checkOf(t, rr.Body.Bytes())
		return 200, s, m, rr.Body.String()
	}

	d := healthyDNS()
	d.install(srv)
	code, status, cs, raw := get()
	if code != 200 || status != "ok" {
		t.Fatalf("her şey yolundayken ok beklenir: %d %s %s", code, status, raw)
	}
	for _, id := range []string{"mx", "host", "spf", "dkim", "dmarc", "ptr"} {
		if cs[id].Status != "ok" {
			t.Errorf("%s: %+v", id, cs[id])
		}
	}

	// her kusur kendi satırında görünür
	d = healthyDNS()
	d.mx = []string{"mx.baska.net."}
	d.txt["example.com"] = []string{"v=spf1 mx -all", "v=spf1 include:_spf.google.com ~all"}
	d.txt["bektos._domainkey.example.com"] = []string{"v=DKIM1; k=rsa; p=ESKIANAHTAR"}
	d.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=none"}
	d.ptr = nil
	d.install(srv)
	_, status, cs, raw = get()
	want := map[string]string{"mx": "fail", "spf": "fail", "dkim": "fail", "dmarc": "warn", "ptr": "warn", "host": "ok"}
	for id, w := range want {
		if cs[id].Status != w {
			t.Errorf("%s: %q beklenir, gelen %+v", id, w, cs[id])
		}
	}
	if status != "fail" || !strings.Contains(cs["spf"].Note, "birden fazla") || !strings.Contains(cs["dkim"].Note, "uyuşmuyor") || len(cs["mx"].Found) != 1 {
		t.Fatalf("%s %s", status, raw)
	}

	// kayıtların hiçbiri yok
	d = &fakeDNS{txt: map[string][]string{}}
	d.install(srv)
	_, status, cs, _ = get()
	for _, id := range []string{"mx", "host", "spf", "dkim", "dmarc"} {
		if cs[id].Status != "fail" {
			t.Errorf("%s yokken fail beklenir: %+v", id, cs[id])
		}
	}
	if status != "fail" || cs["ptr"].Status != "warn" {
		t.Fatalf("%s %+v", status, cs["ptr"])
	}

	// sorgu hatası "yok" sayılmaz: unknown
	d = healthyDNS()
	d.fail = map[string]bool{"_dmarc.example.com": true, "host": true}
	d.install(srv)
	_, status, cs, _ = get()
	if cs["dmarc"].Status != "unknown" || cs["host"].Status != "unknown" || status != "warn" {
		t.Fatalf("hata unknown olmalı: %s %+v %+v", status, cs["dmarc"], cs["host"])
	}

	// sunucu IP'si bilinmiyorsa PTR denenmez ve yanlış alarm verilmez
	_ = srv.st.SetSetting(dnsIPKey, "")
	healthyDNS().install(srv)
	_, _, cs, _ = get()
	if cs["ptr"].Status != "unknown" || cs["host"].Status != "unknown" {
		t.Fatalf("IP yokken unknown beklenir: %+v %+v", cs["ptr"], cs["host"])
	}

	// yalnız posta sunucusuna ekli alan adları sorgulanır (keyfi DNS sorgusu yok)
	if rr := do(t, h, "GET", "/api/v1/mail/check/baska.org", "", ck); rr.Code != 404 {
		t.Fatalf("ekli olmayan alan adı: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/mail/check/example.com", "", nil); rr.Code != 401 {
		t.Fatalf("oturumsuz: %d", rr.Code)
	}
}

func TestMailDNSCheckProxiedHost(t *testing.T) {
	cf, _ := fakeCF(t)
	srv, h, prov, ck := newMailX(t)
	srv.cfBase = cf.URL
	_ = srv.st.SetSetting(dnsTokenKey, "good")
	_ = srv.st.SetSetting(dnsIPKey, "203.0.113.5")
	prov.host = "example.com" // fakeCF'te example.com proxy açık A kaydı
	d := healthyDNS()
	d.host = []string{"104.16.0.1"}
	d.mx = []string{"example.com"}
	d.install(srv)
	rr := do(t, h, "GET", "/api/v1/mail/check/example.com", "", ck)
	_, cs := checkOf(t, rr.Body.Bytes())
	if cs["host"].Status != "fail" || !strings.Contains(cs["host"].Note, "Cloudflare proxy") {
		t.Fatalf("proxy açık posta adı yakalanmalı: %+v", cs["host"])
	}
}

func TestSPFEval(t *testing.T) {
	me := []net.IP{net.ParseIP("203.0.113.5")}
	cases := []struct {
		rec       string
		mxOK, aOK bool
		want      string
		noteHas   string
	}{
		{"v=spf1 mx -all", true, false, "ok", "-all"},
		{"v=spf1 mx -all", false, false, "fail", "yetkili görünmüyor"},
		{"v=spf1 a -all", false, true, "ok", ""},
		{"v=spf1 ip4:203.0.113.5 -all", false, false, "ok", ""},
		{"v=spf1 ip4:203.0.113.0/24 ~all", false, false, "ok", "yumuşak"},
		{"v=spf1 ip4:198.51.100.7 -all", false, false, "fail", ""},
		{"v=spf1 include:_spf.google.com -all", false, false, "warn", "doğrulanamadı"},
		{"v=spf1 redirect=_spf.baska.net", false, false, "warn", "doğrulanamadı"},
		{"v=spf1 mx +all", true, false, "fail", "herkese"},
		{"v=spf1 mx ?all", true, false, "warn", "tarafsız"},
		{"v=spf1 mx", true, false, "warn", ""},
		{"v=spf1 -mx -all", true, false, "fail", ""}, // "-mx" yetki vermez
		{"v=spf1 +ip4:203.0.113.5 -all", false, false, "ok", ""},
		{"v=spf1 -all", false, false, "fail", ""},
	}
	for _, c := range cases {
		got, note := spfEval(c.rec, c.mxOK, c.aOK, me)
		if got != c.want || !strings.Contains(note, c.noteHas) {
			t.Errorf("%q mx=%v a=%v: %s (%s), beklenen %s ~ %q", c.rec, c.mxOK, c.aOK, got, note, c.want, c.noteHas)
		}
	}
}

func TestMailDNSNeverAddsSecondSPF(t *testing.T) {
	cf, _ := fakeCF(t)
	srv, h, prov, ck := newMailX(t)
	srv.cfBase = cf.URL
	_ = srv.st.SetSetting(dnsTokenKey, "good")
	_ = srv.st.SetSetting(dnsIPKey, "203.0.113.5")
	rr := do(t, h, "POST", "/api/v1/mail/dns", `{"domain":"example.com"}`, ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "TXT example.com eklendi") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	prov.spf = "v=spf1 mx a -all" // panelin önerdiği değer değişti; Cloudflare'de eskisi duruyor
	rr = do(t, h, "POST", "/api/v1/mail/dns", `{"domain":"example.com"}`, ck)
	if !strings.Contains(rr.Body.String(), "TXT example.com eklenmedi") || !strings.Contains(rr.Body.String(), "SPF") || strings.Contains(rr.Body.String(), "TXT example.com eklendi") {
		t.Fatalf("ikinci SPF eklenmemeli: %s", rr.Body)
	}
}
