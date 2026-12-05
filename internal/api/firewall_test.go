package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type fwProv struct {
	sites.DryRun
	ops []sites.FirewallOp
}

func (f *fwProv) Firewall(op sites.FirewallOp) (sites.FirewallResult, error) {
	f.ops = append(f.ops, op)
	if op.Op == "apply" && op.Config != nil && len(op.Config.Blocked) > 0 && op.Config.Blocked[0] == "bad" {
		return sites.FirewallResult{}, errString("geçersiz")
	}
	return sites.FirewallResult{Config: sites.FirewallConfig{Ports: []int{}, Blocked: []string{}}, AlwaysOpen: []int{22}, Jails: []sites.F2BJail{}}, nil
}

type errString string

func (e errString) Error() string { return string(e) }

func TestPanelPort(t *testing.T) {
	for addr, want := range map[string]int{"127.0.0.1:8443": 0, "localhost:8443": 0, "[::1]:8443": 0, "0.0.0.0:8443": 8443, ":9000": 9000, "203.0.113.4:8080": 8080, "garbage": 0} {
		if got := PanelPort(addr); got != want {
			t.Errorf("%s: %d != %d", addr, got, want)
		}
	}
}

func TestFirewallEndpointsAreSessionOnly(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &fwProv{}
	srv := New(st, prov)
	srv.PanelPort = 8443
	h := srv.Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()

	if rr := do(t, h, "GET", "/api/v1/firewall", "", nil); rr.Code != 401 {
		t.Fatalf("giriş gerekli: %d", rr.Code)
	}
	if rr := do(t, h, "GET", "/api/v1/firewall", "", ck); rr.Code != 200 {
		t.Fatalf("%d", rr.Code)
	}
	if prov.ops[0].PanelPort != 8443 {
		t.Fatalf("panel portu ajana iletilmeli: %+v", prov.ops[0])
	}
	if rr := do(t, h, "PUT", "/api/v1/firewall", `{"default_deny":true,"ports":[3306]}`, ck); rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	last := prov.ops[len(prov.ops)-1]
	if last.Op != "apply" || !last.Config.DefaultDeny || last.ClientIP == "" {
		t.Fatalf("istemci IP'si iletilmeli: %+v", last)
	}
	if rr := do(t, h, "PUT", "/api/v1/firewall", `{"blocked":["bad"]}`, ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "geçersiz") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	bodies := map[string]string{"/firewall/confirm": `{}`, "/firewall/cancel": `{}`, "/firewall/jail": `{"jail":"sshd","ip":"203.0.113.9","action":"ban"}`, "/firewall/wplogin": `{"enabled":true}`}
	for path, body := range bodies {
		if rr := do(t, h, "POST", "/api/v1"+path, body, ck); rr.Code != 200 {
			t.Errorf("%s: %d %s", path, rr.Code, rr.Body)
		}
	}
	// tokens: read-only status works, every change is refused even for a full-scope token
	rr := do(t, h, "POST", "/api/v1/tokens", `{"name":"ajan","scope":"full"}`, ck)
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &tok); err != nil || tok.Token == "" {
		t.Fatalf("token: %v %s", err, rr.Body)
	}
	doBearer := func(_ *testing.T, h http.Handler, m, path, body, token string) int {
		return bearer(h, m, path, body, token).Code
	}
	n := len(prov.ops)
	if c := doBearer(t, h, "GET", "/api/v1/firewall", "", tok.Token); c != 200 {
		t.Fatalf("token okuyabilmeli: %d", c)
	}
	for _, p := range [][2]string{{"PUT", "/firewall"}, {"POST", "/firewall/confirm"}, {"POST", "/firewall/cancel"}, {"POST", "/firewall/jail"}, {"POST", "/firewall/wplogin"}} {
		if c := doBearer(t, h, p[0], "/api/v1"+p[1], `{"default_deny":true}`, tok.Token); c != 403 && c != 401 {
			t.Errorf("%s %s token ile reddedilmeli: %d", p[0], p[1], c)
		}
	}
	if len(prov.ops) != n+1 {
		t.Fatalf("reddedilen istekler ajana ulaşmamalı: %d", len(prov.ops)-n)
	}
	entries, _ := st.ListAudit(50)
	var sawApply bool
	for _, e := range entries {
		sawApply = sawApply || e.Action == "firewall.apply"
	}
	if !sawApply {
		t.Fatal("denetim kaydı yok")
	}
}
