package api

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func TestResourceOfMapsRoutes(t *testing.T) {
	cases := map[string]string{
		"/api/v1/sites": "sites", "/api/v1/sites/3": "sites", "/api/v1/sites/3/deploy": "sites", "/api/v1/sites/3/cron/log": "sites",
		"/api/v1/sites/3/files/content": "files", "/api/v1/sites/3/db/clean": "database", "/api/v1/sites/3/backups/x/restore": "backups",
		"/api/v1/sites/3/scan": "security", "/api/v1/sites/3/quarantine": "security", "/api/v1/vuln/update": "security", "/api/v1/security/waf": "security",
		"/api/v1/remote": "backups", "/api/v1/firewall/jail": "firewall", "/api/v1/mail/boxes": "mail", "/api/v1/dns/zones": "dns", "/api/v1/apps/x/stop": "apps",
		"/api/v1/system/metrics": "server", "/api/v1/updates/apply": "server", "/api/v1/ssl": "server", "/api/v1/audit": "server", "/api/v1/traffic": "server", "/api/v1/services": "server",
		"/api/v1/me": "open", "/api/v1/health": "open",
		"/api/v1/users": "", "/api/v1/tokens": "", "/api/v1/assistant/chat": "", "/api/v1/vuln/key": "", "/api/v1/password": "", "/api/v1/2fa/setup": "",
	}
	for path, want := range cases {
		if got := resourceOf(path); got != want {
			t.Errorf("%s: %q, beklenen %q", path, got, want)
		}
	}
}

func TestPermAllows(t *testing.T) {
	perms := map[string]string{"sites": "read", "backups": "write", "security": "read"}
	chk := func(method, path string, want bool) {
		t.Helper()
		if got := permAllows(perms, httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("%s %s: %v", method, path, got)
		}
	}
	chk("GET", "/api/v1/sites", true)
	chk("POST", "/api/v1/sites", false)
	chk("DELETE", "/api/v1/sites/1", false)
	chk("POST", "/api/v1/sites/1/backups", true)
	chk("POST", "/api/v1/sites/1/scan", true)
	chk("POST", "/api/v1/sites/1/quarantine", false)
	chk("GET", "/api/v1/sites/1/files", false)
	chk("GET", "/api/v1/system", false)
	chk("GET", "/api/v1/users", false)
	chk("GET", "/api/v1/me", true)
}

func TestCustomTokenEnforced(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	h := New(st, sites.DryRun{}).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	for _, bad := range []string{`{"name":"x","scope":"custom","perms":{}}`, `{"name":"x","scope":"custom","perms":{"sites":"none"}}`,
		`{"name":"x","scope":"custom","perms":{"users":"write"}}`, `{"name":"x","scope":"custom","perms":{"sites":"admin"}}`} {
		if r := do(t, h, "POST", "/api/v1/tokens", bad, ck); r.Code != 400 {
			t.Fatalf("%s kabul edildi: %d", bad, r.Code)
		}
	}
	r := do(t, h, "POST", "/api/v1/tokens", `{"name":"ajan","scope":"custom","perms":{"sites":"read","server":"read"}}`, ck)
	if r.Code != 201 {
		t.Fatal(r.Code, r.Body)
	}
	i := strings.Index(r.Body.String(), `"token":"`) + 9
	tok := r.Body.String()[i : i+strings.Index(r.Body.String()[i:], `"`)]
	call := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if c := call("GET", "/api/v1/sites", ""); c != 200 {
		t.Fatal("okuma izni:", c)
	}
	if c := call("GET", "/api/v1/updates", ""); c != 200 {
		t.Fatal("server okuma:", c)
	}
	for _, x := range [][3]string{{"POST", "/api/v1/sites", `{"domain":"a.example.com","kind":"static"}`}, {"GET", "/api/v1/mail", ""}, {"GET", "/api/v1/tokens", ""}, {"POST", "/api/v1/updates/apply", "{}"}} {
		if c := call(x[0], x[1], x[2]); c != 403 {
			t.Errorf("%v: %d (403 beklenir)", x, c)
		}
	}
	if l := do(t, h, "GET", "/api/v1/tokens", "", ck); !strings.Contains(l.Body.String(), `"sites":"read"`) {
		t.Fatal("izinler listede görünmeli:", l.Body)
	}
}
