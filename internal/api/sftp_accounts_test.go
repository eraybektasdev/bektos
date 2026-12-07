package api

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type sftpxProv struct {
	sites.DryRun
	ops   []sites.ExtOp
	sweep []sites.SFTPQuotaEvent
	fail  string
}

func (p *sftpxProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	p.ops = append(p.ops, op)
	if p.fail != "" && op.Op == p.fail {
		return sites.ExtResult{}, errString("agent reddetti")
	}
	if op.Op == "sftpx.sweep" {
		b, _ := json.Marshal(p.sweep)
		return sites.ExtResult{Data: b}, nil
	}
	acc := sites.SFTPAccountInfo{Name: op.Str["name"], User: "wabc_" + op.Str["name"], Dir: op.Str["dir"], UsedKB: -1}
	res := sites.SFTPAccountsResult{SSHInstalled: true, Port: 22, Accounts: []sites.SFTPAccountInfo{acc}, Account: &acc, Max: sites.MaxSFTPAccounts}
	if op.Op == "sftpx.add" || op.Op == "sftpx.password" {
		res.Password = "gizli-parola-xyz"
	}
	b, _ := json.Marshal(res)
	return sites.ExtResult{Data: b, Steps: []string{"tamam"}}, nil
}

func TestSFTPAccountsAPI(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &sftpxProv{}
	h := New(st, prov).Handler()
	ck := do(t, h, "POST", "/api/v1/setup", `{"username":"admin","password":"correct-horse-battery"}`, nil).Result().Cookies()
	a, _ := st.CreateSite("a.example.com", "wordpress", "active", 0, "", "")
	b, _ := st.CreateSite("b.example.com", "nextjs", "active", 3001, "https://github.com/x/y", "main")
	base := fmt.Sprintf("/api/v1/sites/%d/sftp/accounts", a.ID)
	last := func() sites.ExtOp { return prov.ops[len(prov.ops)-1] }

	rr := do(t, h, "POST", base, `{"name":"deploy","dir":"public","quota_mb":500,"read_only":true}`, ck)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "gizli-parola-xyz") || last().Domain != "a.example.com" || last().Num["read_only"] != 1 || last().Num["quota_mb"] != 500 || last().Str["auth"] != "password" {
		t.Fatalf("%d %s %+v", rr.Code, rr.Body, last())
	}
	if rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("parola içeren yanıt önbelleğe alınmamalı")
	}
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl ali@laptop"
	if rr := do(t, h, "POST", base, `{"name":"anahtar","dir":"public/uploads","auth":"key","key":"`+key+`"}`, ck); rr.Code != 200 || last().Str["key"] != key {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	// invalid input never reaches the agent
	n := len(prov.ops)
	for _, bad := range []string{
		`{"name":"Deploy","dir":"public"}`, `{"name":"d","dir":"public"}`, `{"name":"deploy"}`, `{"name":"deploy","dir":"../etc"}`, `{"name":"deploy","dir":"/etc"}`,
		`{"name":"deploy","dir":".env"}`, `{"name":"deploy","dir":"public","quota_mb":-1}`, `{"name":"deploy","dir":"public","auth":"x"}`,
		`{"name":"deploy","dir":"public","auth":"key"}`, `{"name":"deploy","dir":"public","auth":"both","key":"command=\"id\" ` + key + `"}`, `{"name":"deploy","dir":"public","evil":1}`,
	} {
		if rr := do(t, h, "POST", base, bad, ck); rr.Code != 400 {
			t.Errorf("%s: %d", bad, rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("geçersiz istek ajana ulaştı")
	}
	// update: only given fields; at least one
	if rr := do(t, h, "PUT", base+"/deploy", `{"read_only":false}`, ck); rr.Code != 200 || last().Op != "sftpx.update" || last().Num["read_only"] != 0 || len(last().Num) != 1 || len(last().Str) != 1 {
		t.Fatalf("%d %s %+v", rr.Code, rr.Body, last())
	}
	if rr := do(t, h, "PUT", base+"/deploy", `{}`, ck); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "PUT", base+"/deploy", `{"dir":"../x"}`, ck); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "PUT", base+"/Bad", `{"quota_mb":5}`, ck); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "POST", base+"/deploy/password", `{}`, ck); rr.Code != 200 || last().Op != "sftpx.password" || !strings.Contains(rr.Body.String(), "gizli-parola-xyz") {
		t.Fatalf("%d", rr.Code)
	}
	if rr := do(t, h, "POST", base+"/deploy/key", `{"key":"junk"}`, ck); rr.Code != 400 {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "POST", base+"/deploy/key", `{"key":"`+key+`"}`, ck); rr.Code != 200 || last().Op != "sftpx.key" {
		t.Fatal(rr.Code)
	}
	if rr := do(t, h, "DELETE", base+"/deploy/key", "", ck); rr.Code != 200 || last().Op != "sftpx.keyclear" {
		t.Fatal(rr.Code)
	}
	// deleting asks for the exact name
	n = len(prov.ops)
	if rr := do(t, h, "DELETE", base+"/deploy", "", ck); rr.Code != 400 || len(prov.ops) != n {
		t.Fatalf("onaysız silme: %d", rr.Code)
	}
	if rr := do(t, h, "DELETE", base+"/deploy?confirm=baska", "", ck); rr.Code != 400 || len(prov.ops) != n {
		t.Fatalf("yanlış onay: %d", rr.Code)
	}
	if rr := do(t, h, "DELETE", base+"/deploy?confirm=deploy", "", ck); rr.Code != 200 || last().Op != "sftpx.delete" {
		t.Fatalf("%d", rr.Code)
	}
	// agent refusals are shown, and audited as failures
	prov.fail = "sftpx.update"
	if rr := do(t, h, "PUT", base+"/deploy", `{"quota_mb":5}`, ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "agent reddetti") {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	prov.fail = ""

	// audit: never the password or key
	rows, _ := st.ListAudit(100)
	seen := map[string]bool{}
	for _, e := range rows {
		seen[e.Action] = true
		if strings.Contains(e.Detail+e.Action, "gizli-parola") || strings.Contains(e.Detail, "AAAAC3Nza") {
			t.Fatalf("gizli bilgi denetim günlüğünde: %+v", e)
		}
	}
	for _, x := range []string{"sftp.account.add", "sftp.account.update", "sftp.account.update.failed", "sftp.account.password", "sftp.account.key.set", "sftp.account.key.clear", "sftp.account.delete"} {
		if !seen[x] {
			t.Errorf("denetim kaydı yok: %s", x)
		}
	}

	// tokens read the list only
	tk := do(t, h, "POST", "/api/v1/tokens", `{"name":"a","scope":"full"}`, ck).Body.String()
	i := strings.Index(tk, `"token":"`)
	token := tk[i+9 : i+9+strings.Index(tk[i+9:], `"`)]
	if rr := bearer(h, "GET", base, "", token); rr.Code != 200 {
		t.Fatalf("liste okunabilmeli: %d", rr.Code)
	}
	n = len(prov.ops)
	for _, m := range [][3]string{{"POST", base, `{"name":"yeni","dir":"public"}`}, {"PUT", base + "/deploy", `{"quota_mb":1}`}, {"POST", base + "/deploy/password", `{}`}, {"DELETE", base + "/deploy?confirm=deploy", ``}, {"POST", base + "/deploy/key", `{"key":"` + key + `"}`}} {
		if rr := bearer(h, m[0], m[1], m[2], token); rr.Code != 403 {
			t.Errorf("%s %s token ile yapılabildi: %d", m[0], m[1], rr.Code)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("token ajana yazma işlemi gönderdi")
	}

	// a client manages the accounts of its own site only; a viewer only reads
	do(t, h, "POST", "/api/v1/users", fmt.Sprintf(`{"username":"musteri","password":"uzun-bir-parola-1","role":"client","sites":[%d]}`, a.ID), ck)
	cli := do(t, h, "POST", "/api/v1/login", `{"username":"musteri","password":"uzun-bir-parola-1"}`, nil).Result().Cookies()
	if rr := do(t, h, "GET", base, "", cli); rr.Code != 200 {
		t.Fatalf("müşteri kendi sitesini görmeli: %d", rr.Code)
	}
	if rr := do(t, h, "POST", base, `{"name":"musteri1","dir":"public"}`, cli); rr.Code != 200 {
		t.Fatalf("müşteri kendi sitesinde hesap açabilmeli: %d", rr.Code)
	}
	other := fmt.Sprintf("/api/v1/sites/%d/sftp/accounts", b.ID)
	if rr := do(t, h, "GET", other, "", cli); rr.Code != 403 {
		t.Fatalf("başka site: %d", rr.Code)
	}
	if rr := do(t, h, "POST", other, `{"name":"x1","dir":"releases"}`, cli); rr.Code != 403 {
		t.Fatalf("başka site: %d", rr.Code)
	}
	do(t, h, "POST", "/api/v1/users", `{"username":"izleyici","password":"uzun-bir-parola-2","role":"viewer"}`, ck)
	vw := do(t, h, "POST", "/api/v1/login", `{"username":"izleyici","password":"uzun-bir-parola-2"}`, nil).Result().Cookies()
	if rr := do(t, h, "GET", base, "", vw); rr.Code != 200 {
		t.Fatalf("izleyici okuyabilmeli: %d", rr.Code)
	}
	if rr := do(t, h, "POST", base, `{"name":"izle1","dir":"public"}`, vw); rr.Code != 403 {
		t.Fatalf("izleyici hesap açamaz: %d", rr.Code)
	}

	// a suspended site accepts nothing that opens access; reading and deleting stay
	if err := st.SetSiteStatus(a.ID, "suspended"); err != nil {
		t.Fatal(err)
	}
	n = len(prov.ops)
	for _, m := range [][3]string{{"POST", base, `{"name":"yeni","dir":"public"}`}, {"PUT", base + "/deploy", `{"quota_mb":1}`}, {"POST", base + "/deploy/password", `{}`}, {"POST", base + "/deploy/key", `{"key":"` + key + `"}`}} {
		if rr := do(t, h, m[0], m[1], m[2], ck); rr.Code != 400 || !strings.Contains(rr.Body.String(), "askıda") {
			t.Errorf("%s %s askıdaki sitede: %d %s", m[0], m[1], rr.Code, rr.Body)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("askıdaki site için ajan çağrıldı")
	}
	if rr := do(t, h, "GET", base, "", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"suspended":true`) {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "DELETE", base+"/deploy?confirm=deploy", "", ck); rr.Code != 200 {
		t.Fatalf("askıdayken silinebilmeli: %d", rr.Code)
	}
}

func TestSFTPQuotaWatch(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	prov := &sftpxProv{sweep: []sites.SFTPQuotaEvent{{Domain: "a.example.com", Name: "deploy", Over: true, UsedMB: 120, QuotaMB: 100}, {Domain: "a.example.com", Name: "eski", Over: false, UsedMB: 5, QuotaMB: 100}}}
	srv := New(st, prov)
	now := time.Now()
	srv.watchSFTPQuota(now)
	rows, _ := st.ListAudit(10)
	var over, ok bool
	for _, e := range rows {
		over = over || (e.Action == "sftp.quota.exceeded" && strings.Contains(e.Detail, "a.example.com deploy 120/100 MB"))
		ok = ok || e.Action == "sftp.quota.ok"
	}
	if !over || !ok {
		t.Fatalf("geçişler denetim kaydına yazılmalı: %+v", rows)
	}
	items, _, _ := st.ListNotifications(1, 10, 0, false)
	found := false
	for _, x := range items {
		found = found || (x.Kind == "sftp_quota" && x.Site == "a.example.com" && strings.Contains(x.Title, "deploy"))
	}
	if !found {
		t.Fatalf("kota bildirimi yok: %+v", items)
	}
	// not again before the interval has passed
	n := len(prov.ops)
	srv.watchSFTPQuota(now.Add(time.Minute))
	if len(prov.ops) != n {
		t.Fatal("aralık dolmadan yeniden denetlendi")
	}
	srv.watchSFTPQuota(now.Add(sftpQuotaEvery + time.Second))
	if len(prov.ops) != n+1 {
		t.Fatal("aralık dolunca denetlenmeli")
	}
	// a failing agent is silent
	prov.fail = "sftpx.sweep"
	srv.watchSFTPQuota(now.Add(3 * sftpQuotaEvery))
}
