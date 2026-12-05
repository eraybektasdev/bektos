package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type sftpProv struct {
	sites.DryRun
	ops []sites.SFTPOp
}

func (p *sftpProv) SFTP(domain string, op sites.SFTPOp) (sites.SFTPResult, error) {
	p.ops = append(p.ops, op)
	if op.Key == "bad" {
		return sites.SFTPResult{}, errString("geçersiz anahtar")
	}
	return sites.SFTPResult{Enabled: true, User: "wabc", Port: 22, Password: "gizli-parola-xyz"}, nil
}

func TestSFTPAPI(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &sftpProv{}
	h := New(st, prov).Handler()
	adm := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	b, _ := st.CreateSite("b.example.com", "wordpress", "active", 0, "", "")
	base := fmt.Sprintf("/api/v1/sites/%d/sftp", a.ID)

	rr := do(t, h, "POST", base, `{}`, adm)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "gizli-parola-xyz") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	rows, _ := st.ListAudit(20)
	for _, e := range rows {
		if strings.Contains(e.Detail+e.Action, "gizli-parola") {
			t.Fatal("parola audit günlüğüne yazılmış")
		}
	}
	if rr := do(t, h, "POST", base+"/key", `{"key":"bad"}`, adm); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "POST", base+"/key", `{"key":"ssh-ed25519 AAAA"}`, adm); rr.Code != 200 || prov.ops[len(prov.ops)-1].Op != "set_key" {
		t.Fatal(rr.Code)
	}
	// agents: read status only (the password is only ever in an answer to a browser session)
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"a","scope":"full"}`, adm).Body.String()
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
	if try("GET", base) != 200 {
		t.Fatal("durum okunabilmeli")
	}
	for _, m := range [][2]string{{"POST", base}, {"POST", base + "/password"}, {"DELETE", base}, {"POST", base + "/key"}} {
		if c := try(m[0], m[1]); c != 403 && c != 401 {
			t.Errorf("%v token ile yapılabildi: %d", m, c)
		}
	}
	// a client manages SFTP of its own site only
	do(t, h, "POST", "/api/v1/users", fmt.Sprintf(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[%d]}`, a.ID), adm)
	cli := do(t, h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	if rr := do(t, h, "POST", base, `{}`, cli); rr.Code != 200 {
		t.Fatalf("müşteri kendi sitesinde açabilmeli: %d", rr.Code)
	}
	if rr := do(t, h, "POST", fmt.Sprintf("/api/v1/sites/%d/sftp", b.ID), `{}`, cli); rr.Code != http.StatusForbidden {
		t.Fatalf("başka site: %d", rr.Code)
	}
}
