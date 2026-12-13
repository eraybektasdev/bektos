package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

// phpProv records the typed PHP version operations and applies the same allow-list as the agent.
type phpProv struct {
	sites.DryRun
	ops  []sites.PHPInstallOp
	fail string
}

func (p *phpProv) PHPInstall(op sites.PHPInstallOp) (sites.PHPInstallResult, error) {
	p.ops = append(p.ops, op)
	if p.fail == op.Op {
		return sites.PHPInstallResult{}, fmt.Errorf("diskte yeterli boş alan yok")
	}
	r := sites.PHPInstallResult{Versions: []sites.PHPVersionInfo{{Version: "8.3", Installed: true, Managed: true, Default: true}}, DiskNeededMB: sites.PHPInstallMinFreeMB}
	if op.Op == "install" || op.Op == "remove" || op.Op == "repo_add" {
		r.Job = &sites.PHPJob{Action: op.Op, Version: op.Version, State: "running", Step: "başlıyor", Steps: []string{}}
	}
	if op.Op == "status" {
		r.Job = &sites.PHPJob{Action: "install", Version: "8.4", State: "done", Step: "tamamlandı", Steps: []string{"PHP 8.4 kuruldu"}}
	}
	return r, nil
}

func TestPHPSystemEndpoints(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &phpProv{}
	h := New(st, prov).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	site, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	for _, u := range []string{fmt.Sprintf(`{"username":"musteri","password":"correct-horse-battery","role":"client","sites":[%d]}`, site.ID), `{"username":"izleyici","password":"correct-horse-battery","role":"viewer"}`} {
		if r := do(t, h, "POST", "/api/v1/users", u, adm); r.Code >= 300 {
			t.Fatal(r.Code, r.Body)
		}
	}
	login := func(n string) []*http.Cookie {
		return do(t, h, "POST", "/api/v1/login", `{"username":"`+n+`","password":"correct-horse-battery"}`, nil).Result().Cookies()
	}
	mk := func(body string) string {
		rr := do(t, h, "POST", "/api/v1/tokens", body, adm)
		var out struct{ Token string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if out.Token == "" {
			t.Fatalf("token yok: %s", rr.Body)
		}
		return out.Token
	}
	cl, vw := login("musteri"), login("izleyici")
	full, read := mk(`{"name":"f","scope":"full"}`), mk(`{"name":"r","scope":"read"}`)
	srvRead := mk(`{"name":"sr","scope":"custom","perms":{"server":"read"}}`)
	siteOnly := mk(fmt.Sprintf(`{"name":"so","scope":"full","sites":[%d]}`, site.ID))
	filesOnly := mk(`{"name":"fo","scope":"custom","perms":{"files":"write"}}`)

	// nobody but an admin (session or a token that auth lets through)
	for name, ck := range map[string][]*http.Cookie{"müşteri": cl, "izleyici": vw, "oturumsuz": nil} {
		for _, c := range [][3]string{{"GET", "", ""}, {"GET", "/status", ""}, {"POST", "/install", `{"version":"8.4","confirm":"php8.4"}`}, {"POST", "/remove", `{"version":"8.2","confirm":"php8.2"}`}, {"POST", "/repo", `{"confirm":"ondrej"}`}} {
			if r := do(t, h, c[0], "/api/v1/system/php"+c[1], c[2], ck); r.Code != 401 && r.Code != 403 {
				t.Errorf("%s %s %s: %d", name, c[0], c[1], r.Code)
			}
		}
	}
	if r := bearer(h, "GET", "/api/v1/system/php", "", siteOnly); r.Code != 403 {
		t.Errorf("siteye kısıtlı token: %d", r.Code)
	}
	if r := bearer(h, "GET", "/api/v1/system/php", "", filesOnly); r.Code != 403 {
		t.Errorf("izinsiz özel token: %d", r.Code)
	}
	if r := bearer(h, "POST", "/api/v1/system/php/install", `{"version":"8.4","confirm":"php8.4"}`, read); r.Code != 403 {
		t.Errorf("salt okunur token kurdu: %d", r.Code)
	}
	if r := bearer(h, "POST", "/api/v1/system/php/install", `{"version":"8.4","confirm":"php8.4"}`, srvRead); r.Code != 403 {
		t.Errorf("server:read token kurdu: %d", r.Code)
	}
	if len(prov.ops) != 0 {
		t.Fatalf("yetkisiz istek ajana ulaştı: %+v", prov.ops)
	}

	// reading: admin session, read token and server:read token
	for _, r := range []*httptest.ResponseRecorder{do(t, h, "GET", "/api/v1/system/php", "", adm), bearer(h, "GET", "/api/v1/system/php", "", read), bearer(h, "GET", "/api/v1/system/php", "", srvRead), bearer(h, "GET", "/api/v1/system/php", "", full)} {
		if r.Code != 200 || !strings.Contains(r.Body.String(), `"8.3"`) {
			t.Fatalf("%d %s", r.Code, r.Body)
		}
	}
	prov.ops = nil
	if r := do(t, h, "GET", "/api/v1/system/php/status", "", adm); r.Code != 200 || !strings.Contains(r.Body.String(), `"state":"done"`) || prov.ops[0].Op != "status" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	prov.ops = nil

	// version allow-list and confirm word are checked before the agent is reached
	for _, b := range []string{`{}`, `{"version":"7.4","confirm":"php7.4"}`, `{"version":"8.4; rm -rf /","confirm":"php8.4; rm -rf /"}`, `{"version":"php8.4","confirm":"phpphp8.4"}`,
		`{"version":"8.4"}`, `{"version":"8.4","confirm":"8.4"}`, `{"version":"8.4","confirm":"php8.3"}`, `{"version":"8.4","confirm":"evet"}`, `{"version":" 8.4","confirm":"php 8.4"}`, `{"version":"8.4","confirm":"php8.4","x":1}`} {
		for _, p := range []string{"install", "remove"} {
			if r := do(t, h, "POST", "/api/v1/system/php/"+p, b, adm); r.Code != 400 {
				t.Errorf("%s %s kabul edildi: %d %s", p, b, r.Code, r.Body)
			}
		}
	}
	for _, b := range []string{`{}`, `{"confirm":"evet"}`, `{"confirm":"php8.4"}`} {
		if r := do(t, h, "POST", "/api/v1/system/php/repo", b, adm); r.Code != 400 {
			t.Errorf("repo %s kabul edildi: %d", b, r.Code)
		}
	}
	if len(prov.ops) != 0 {
		t.Fatalf("geçersiz istek ajana ulaştı: %+v", prov.ops)
	}

	// valid: 202 + the job; tokens may install and remove, the repository only from the browser session
	if r := do(t, h, "POST", "/api/v1/system/php/install", `{"version":"8.4","confirm":"php8.4"}`, adm); r.Code != 202 || !strings.Contains(r.Body.String(), `"state":"running"`) {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := bearer(h, "POST", "/api/v1/system/php/remove", `{"version":"8.2","confirm":"php8.2"}`, full); r.Code != 202 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := bearer(h, "POST", "/api/v1/system/php/repo", `{"confirm":"ondrej"}`, full); r.Code != 403 {
		t.Errorf("token depo ekledi: %d", r.Code)
	}
	if r := do(t, h, "POST", "/api/v1/system/php/repo", `{"confirm":"ondrej"}`, adm); r.Code != 202 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if len(prov.ops) != 3 || prov.ops[0] != (sites.PHPInstallOp{Op: "install", Version: "8.4"}) || prov.ops[1] != (sites.PHPInstallOp{Op: "remove", Version: "8.2"}) || prov.ops[2].Op != "repo_add" {
		t.Fatalf("ajana giden: %+v", prov.ops)
	}

	// an agent refusal is a 400 with its message, and is audited
	prov.fail = "install"
	if r := do(t, h, "POST", "/api/v1/system/php/install", `{"version":"8.5","confirm":"php8.5"}`, adm); r.Code != 400 || !strings.Contains(r.Body.String(), "boş alan") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	l, _ := st.ListAudit(50)
	var b strings.Builder
	for _, x := range l {
		b.WriteString(x.Action + " " + x.Detail + "\n")
	}
	for _, w := range []string{"php.install php8.4", "php.remove php8.2", "php.repo ppa:ondrej/php", "php.install.failed php8.5"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("denetimde %q yok:\n%s", w, b.String())
		}
	}
}
