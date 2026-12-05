package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type mailProv struct {
	sites.DryRun
	ops []sites.MailOp
}

func (m *mailProv) Mail(op sites.MailOp) (sites.MailResult, error) {
	m.ops = append(m.ops, op)
	if op.Local == "bad" {
		return sites.MailResult{}, errString("geçersiz")
	}
	p := 10
	return sites.MailResult{Ready: true, Hostname: "mail.example.com", Domains: []sites.MailDomain{{Name: "example.com", Records: []sites.MailRecord{
		{Type: "MX", Name: "example.com", Content: "mail.example.com", Priority: &p},
		{Type: "TXT", Name: "example.com", Content: "v=spf1 mx -all"},
		{Type: "A", Name: "mail.example.com"},
	}}}}, nil
}

func TestMailAPI(t *testing.T) {
	cf, _ := fakeCF(t)
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &mailProv{}
	srv := New(st, prov)
	srv.cfBase = cf.URL
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	_ = st.SetSetting(dnsIPKey, "203.0.113.5")

	rr := do(t, h, "GET", "/api/v1/mail", "", ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "203.0.113.5") {
		t.Fatalf("A kaydı sunucu IP'sini taşımalı: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/mail/boxes", `{"domain":"example.com","local":"ali","password":"cok-gizli-parola-1"}`, ck); rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if last := prov.ops[len(prov.ops)-1]; last.Op != "box_add" || last.Password != "cok-gizli-parola-1" {
		t.Fatalf("%+v", last)
	}
	rows, _ := st.ListAudit(50)
	for _, a := range rows {
		if strings.Contains(a.Detail, "cok-gizli") || strings.Contains(a.Action, "cok-gizli") {
			t.Fatal("parola audit günlüğüne yazılmış")
		}
	}
	if rr := do(t, h, "POST", "/api/v1/mail/boxes", `{"domain":"example.com","local":"bad","password":"x"}`, ck); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "DELETE", "/api/v1/mail/boxes/example.com/ali", "", ck); rr.Code != 200 || prov.ops[len(prov.ops)-1].Op != "box_del" {
		t.Fatal(rr.Code)
	}
	// DNS push: needs Cloudflare
	if rr := do(t, h, "POST", "/api/v1/mail/dns", `{"domain":"example.com"}`, ck); rr.Code != 400 {
		t.Fatalf("Cloudflare bağlı değilken: %d", rr.Code)
	}
	_ = st.SetSetting(dnsTokenKey, "good")
	rr = do(t, h, "POST", "/api/v1/mail/dns", `{"domain":"example.com"}`, ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "MX example.com eklendi") || !strings.Contains(rr.Body.String(), "A mail.example.com eklendi") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/api/v1/mail/dns", `{"domain":"nope.org"}`, ck); rr.Code != 404 {
		t.Fatal(rr.Code)
	}
	// tokens: read only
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
	if try("GET", "/api/v1/mail") != 200 {
		t.Fatal("token okuyabilmeli")
	}
	for _, m := range [][2]string{{"POST", "/api/v1/mail/setup"}, {"POST", "/api/v1/mail/boxes"}, {"PUT", "/api/v1/mail/boxes"}, {"DELETE", "/api/v1/mail/domains/example.com"}, {"POST", "/api/v1/mail/dns"}} {
		if c := try(m[0], m[1]); c != 403 && c != 401 {
			t.Errorf("%v token ile yapılabildi: %d", m, c)
		}
	}
	_ = http.StatusOK
}
