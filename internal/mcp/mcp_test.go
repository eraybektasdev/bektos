package mcp_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/api"
	"github.com/bektos/bektos/internal/mcp"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

func setup(t *testing.T) (full, read *mcp.Server, st *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(api.New(st, sites.DryRun{}).Handler())
	t.Cleanup(ts.Close)
	mk := func(secret, scope string) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		if _, err := st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope); err != nil {
			t.Fatal(err)
		}
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	return mk("bk_fulltokenfulltokenfulltokenfulltoken", "full"), mk("bk_readtokenreadtokenreadtokenreadtoken", "read"), st
}

type result struct {
	Result struct {
		IsError bool                    `json:"isError"`
		Content []struct{ Text string } `json:"content"`
		Tools   []struct{ Name string } `json:"tools"`
	} `json:"result"`
	Error *struct{ Message string } `json:"error"`
}

func call(t *testing.T, s *mcp.Server, name string, args map[string]any) (string, bool) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	out := s.Handle(b)
	var r result
	if err := json.Unmarshal(out, &r); err != nil || r.Error != nil {
		t.Fatalf("yanıt hatalı: %s", out)
	}
	return r.Result.Content[0].Text, r.Result.IsError
}

func TestProtocol(t *testing.T) {
	full, _, _ := setup(t)
	var r result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &r)
	names := map[string]bool{}
	for _, tl := range r.Result.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"list_sites", "create_site", "deploy_site", "scan_site", "delete_site", "get_audit_log"} {
		if !names[want] {
			t.Errorf("araç eksik: %s", want)
		}
	}
	if out := full.Handle([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); out != nil {
		t.Error("bildirime yanıt verilmemeli")
	}
	if out := full.Handle([]byte(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{}}`)); !strings.Contains(string(out), "protocolVersion") {
		t.Errorf("initialize: %s", out)
	}
	if out := full.Handle([]byte(`nonsense`)); !strings.Contains(string(out), "-32700") {
		t.Errorf("parse hatası beklenirdi: %s", out)
	}
	var e result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"yok"}}`)), &e)
	if e.Error == nil {
		t.Error("bilinmeyen araç hata vermeli")
	}
}

func TestCreatePreviewsUntilConfirmed(t *testing.T) {
	full, _, _ := setup(t)
	out, isErr := call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "wordpress", "admin_email": "a@b.com"})
	if isErr || !strings.Contains(out, "dry_run") || !strings.Contains(out, "ÖNİZLEME") {
		t.Fatalf("onaysız çağrı önizleme olmalı: %s", out)
	}
	if list, _ := call(t, full, "list_sites", nil); strings.Contains(list, "a.com") {
		t.Fatal("önizleme site oluşturmamalı")
	}
	if out, isErr := call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "wordpress", "admin_email": "a@b.com", "confirm": true}); isErr {
		t.Fatalf("onaylı oluşturma: %s", out)
	}
	if list, _ := call(t, full, "list_sites", nil); !strings.Contains(list, "a.com") {
		t.Fatal("site oluşmalı")
	}
}

func TestDeleteNeedsMatchingDomain(t *testing.T) {
	full, _, _ := setup(t)
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	call(t, full, "create_site", map[string]any{"domain": "b.com", "kind": "static", "confirm": true})
	if _, isErr := call(t, full, "delete_site", map[string]any{"site_id": 1}); !isErr {
		t.Fatal("confirm_domain olmadan silinmemeli")
	}
	if out, isErr := call(t, full, "delete_site", map[string]any{"site_id": 1, "confirm_domain": "b.com"}); !isErr || !strings.Contains(out, "eşleşmiyor") {
		t.Fatalf("yanlış alan adıyla silinmemeli: %s", out)
	}
	if _, isErr := call(t, full, "delete_site", map[string]any{"site_id": 1, "confirm_domain": "A.com"}); isErr {
		t.Fatal("doğru alan adıyla (büyük/küçük harf fark etmez) silinmeli")
	}
	if list, _ := call(t, full, "list_sites", nil); strings.Contains(list, "a.com") || !strings.Contains(list, "b.com") {
		t.Fatalf("yalnızca a.com silinmeli: %s", list)
	}
}

func TestReadTokenCannotWrite(t *testing.T) {
	full, read, _ := setup(t)
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	if _, isErr := call(t, read, "list_sites", nil); isErr {
		t.Fatal("read token okuyabilmeli")
	}
	if out, isErr := call(t, read, "create_site", map[string]any{"domain": "c.com", "kind": "static", "confirm": true}); !isErr || !strings.Contains(out, "salt okunur") {
		t.Fatalf("read token yazamamalı: %s", out)
	}
	if out, isErr := call(t, read, "delete_site", map[string]any{"site_id": 1, "confirm_domain": "a.com"}); !isErr {
		t.Fatalf("read token silememeli: %s", out)
	}
	bad := &mcp.Server{BaseURL: read.BaseURL, Token: "bk_yanlis"}
	if out, isErr := call(t, bad, "list_sites", nil); !isErr || !strings.Contains(out, "401") {
		t.Fatalf("yanlış token reddedilmeli: %s", out)
	}
}

type suspMCPProv struct {
	sites.DryRun
	ops []string
}

func (p *suspMCPProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	p.ops = append(p.ops, op.Op+" "+op.Domain)
	return sites.ExtResult{}, nil
}

func TestSuspendToolsPreviewUntilConfirmed(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &suspMCPProv{}
	ts := httptest.NewServer(api.New(st, prov).Handler())
	t.Cleanup(ts.Close)
	h := sha256.Sum256([]byte("bk_fulltokenfulltokenfulltokenfulltoken"))
	_, _ = st.CreateToken("t", hex.EncodeToString(h[:]), "full")
	full := &mcp.Server{BaseURL: ts.URL, Token: "bk_fulltokenfulltokenfulltokenfulltoken"}
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	have := map[string]bool{}
	for _, tl := range lr.Result.Tools {
		have[tl.Name] = true
	}
	for _, n := range []string{"suspend_site", "resume_site"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	out, isErr := call(t, full, "suspend_site", map[string]any{"site_id": 1})
	if isErr || !strings.Contains(out, "ÖNİZLEME") || len(prov.ops) != 0 {
		t.Fatalf("onaysız çağrı önizleme olmalı: %s %v", out, prov.ops)
	}
	if _, isErr := call(t, full, "suspend_site", map[string]any{"site_id": 1, "confirm": true, "reason": "test"}); isErr {
		t.Fatal("onaylı askıya alma başarısız")
	}
	if len(prov.ops) != 1 || prov.ops[0] != "suspend.on a.com" {
		t.Fatalf("%v", prov.ops)
	}
	if out, _ := call(t, full, "resume_site", map[string]any{"site_id": 1}); !strings.Contains(out, "ÖNİZLEME") || !strings.Contains(out, "suspended") {
		t.Fatalf("%s", out)
	}
	if _, isErr := call(t, full, "resume_site", map[string]any{"site_id": 1, "confirm": true}); isErr || prov.ops[len(prov.ops)-1] != "suspend.off a.com" {
		t.Fatalf("%v", prov.ops)
	}
}

func TestSiteScopedToken(t *testing.T) {
	full, _, st := setup(t)
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	call(t, full, "create_site", map[string]any{"domain": "b.com", "kind": "static", "confirm": true})
	secret := "bk_scopedtokenscopedtokenscopedtoken00"
	h := sha256.Sum256([]byte(secret))
	tk, err := st.CreateToken("scoped", hex.EncodeToString(h[:]), "full")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetTokenSites(tk.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
	sc := &mcp.Server{BaseURL: full.BaseURL, Token: secret}
	if out, isErr := call(t, sc, "list_sites", nil); isErr || !strings.Contains(out, "a.com") || strings.Contains(out, "b.com") {
		t.Fatalf("yalnızca izinli site: %s", out)
	}
	if out, isErr := call(t, sc, "list_backups", map[string]any{"site_id": 1}); isErr {
		t.Fatalf("izinli site: %s", out)
	}
	if out, isErr := call(t, sc, "list_backups", map[string]any{"site_id": 2}); !isErr || !strings.Contains(out, "403") {
		t.Fatalf("başka site reddedilmeli: %s", out)
	}
	for _, tool := range []string{"get_firewall_status", "get_audit_log"} {
		if _, isErr := call(t, sc, tool, nil); !isErr {
			t.Errorf("%s reddedilmeli", tool)
		}
	}
	if _, isErr := call(t, sc, "create_site", map[string]any{"domain": "c.com", "kind": "static", "confirm": true}); !isErr {
		t.Error("create_site reddedilmeli")
	}
}

func TestExtraDatabasesReadOnlyTool(t *testing.T) {
	full, _, _ := setup(t)
	var r result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &r)
	found := false
	for _, tl := range r.Result.Tools {
		if tl.Name == "list_extra_databases" {
			found = true
		}
		n := tl.Name
		if strings.Contains(n, "extra_data") && n != "list_extra_databases" || strings.Contains(n, "database") && (strings.HasPrefix(n, "create") || strings.HasPrefix(n, "delete") || strings.HasPrefix(n, "reset")) {
			t.Errorf("veritabanı için yazan araç olmamalı: %s", n)
		}
	}
	if !found {
		t.Fatal("list_extra_databases yok")
	}
}

func TestAuditLogToolFilters(t *testing.T) {
	full, _, _ := setup(t)
	out, isErr := call(t, full, "get_audit_log", map[string]any{"status": "failed", "page": 1, "per_page": 5})
	if isErr || !strings.Contains(out, `"items"`) || !strings.Contains(out, `"per_page": 5`) && !strings.Contains(out, `"per_page":5`) {
		t.Fatalf("sayfalı yanıt beklenir: %s", out)
	}
	if out, isErr = call(t, full, "get_audit_log", map[string]any{"per_page": 9999}); !isErr || !strings.Contains(out, "400") {
		t.Fatalf("geçersiz per_page API'de reddedilmeli: %s", out)
	}
	if out, isErr = call(t, full, "get_audit_log", map[string]any{"page": 0}); !isErr {
		t.Fatalf("page=0 reddedilmeli: %s", out)
	}
	if out, isErr = call(t, full, "get_audit_log", nil); isErr || !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("parametresiz dizi dönmeli: %s", out)
	}
}

func TestListNotificationsTool(t *testing.T) {
	full, read, st := setup(t)
	if _, err := st.AddNotification(store.Notification{Kind: "site_down", Level: "crit", Title: "Site yanıt vermiyor: a.example.com", Site: "a.example.com"}, ""); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*mcp.Server{full, read} {
		out, isErr := call(t, s, "list_notifications", map[string]any{"limit": 5})
		if isErr || !strings.Contains(out, "site_down") || !strings.Contains(out, `"unread"`) {
			t.Fatalf("bildirimler okunabilmeli: %s", out)
		}
	}
	if _, isErr := call(t, full, "list_notifications", map[string]any{"limit": 0}); !isErr {
		t.Error("limit=0 reddedilmeli")
	}
	if out, isErr := call(t, full, "list_notifications", map[string]any{"limit": 500}); !isErr || !strings.Contains(out, "400") {
		t.Errorf("limit>200 API'de reddedilmeli: %s", out)
	}
	if _, isErr := call(t, full, "list_notifications", map[string]any{"offset": -1}); !isErr {
		t.Error("negatif offset reddedilmeli")
	}
	// yazan bildirim aracı yok
	var r result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &r)
	for _, tl := range r.Result.Tools {
		if strings.Contains(tl.Name, "notif") && tl.Name != "list_notifications" {
			t.Errorf("bildirim için yazan araç olmamalı: %s", tl.Name)
		}
	}
}

func TestCheckSiteDNSReadOnlyTool(t *testing.T) {
	full, read, _ := setup(t)
	var r result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &r)
	found := false
	for _, tl := range r.Result.Tools {
		if tl.Name == "check_site_dns" {
			found = true
		}
		if strings.Contains(tl.Name, "dns") && tl.Name != "check_site_dns" {
			t.Errorf("DNS için yazan araç olmamalı: %s", tl.Name)
		}
	}
	if !found {
		t.Fatal("check_site_dns yok")
	}
	// site yok → API 404; okuma token'ı da aracı çağırabilir (salt okunur uç)
	for _, s := range []*mcp.Server{full, read} {
		if out, isErr := call(t, s, "check_site_dns", map[string]any{"site_id": 999}); !isErr || !strings.Contains(out, "404") {
			t.Errorf("olmayan site 404 dönmeli: %s", out)
		}
		if _, isErr := call(t, s, "check_site_dns", map[string]any{}); !isErr {
			t.Error("site_id zorunlu")
		}
	}
}

func TestListScanReportsReadOnlyTool(t *testing.T) {
	full, read, _ := setup(t)
	var r result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &r)
	found := false
	for _, tl := range r.Result.Tools {
		if tl.Name == "list_scan_reports" {
			found = true
		}
		if strings.Contains(tl.Name, "scan_report") && tl.Name != "list_scan_reports" {
			t.Errorf("tarama raporu için yazan araç olmamalı: %s", tl.Name)
		}
	}
	if !found {
		t.Fatal("list_scan_reports yok")
	}
	for _, s := range []*mcp.Server{full, read} {
		out, isErr := call(t, s, "list_scan_reports", nil)
		if isErr || !strings.Contains(out, `"sites"`) || !strings.Contains(out, `"totals"`) {
			t.Fatalf("özet beklenir: %s", out)
		}
	}
}

type redirMCPProv struct {
	sites.DryRun
	ops []sites.RedirectOp
}

func (p *redirMCPProv) Redirects(d string, op sites.RedirectOp) (sites.RedirectResult, error) {
	p.ops = append(p.ops, op)
	m, _ := sites.NormMaintenance(sites.Maintenance{})
	return sites.RedirectResult{Steps: []string{"tamam " + d}, Config: sites.RedirectConfig{Rules: []sites.RedirectRule{}, Pages: []sites.ErrorPage{}, Maintenance: m}}, nil
}

func TestRedirectTools(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &redirMCPProv{}
	ts := httptest.NewServer(api.New(st, prov).Handler())
	t.Cleanup(ts.Close)
	mk := func(secret, scope string) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		_, _ = st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope)
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	full, read := mk("bk_fulltokenfulltokenfulltokenfulltoken", "full"), mk("bk_readtokenreadtokenreadtokenreadtoken", "read")
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	have := map[string]bool{}
	for _, tl := range lr.Result.Tools {
		have[tl.Name] = true
	}
	for _, n := range []string{"get_redirects", "set_redirect", "delete_redirect", "set_error_page", "delete_error_page", "set_maintenance"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	if out, isErr := call(t, full, "get_redirects", map[string]any{"site_id": 1}); isErr || !strings.Contains(out, `"defaults"`) || !strings.Contains(out, `"maintenance"`) {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "set_redirect", map[string]any{"site_id": 1, "from": "/eski", "to": "/yeni", "code": 302}); isErr || prov.ops[len(prov.ops)-1].Rule.Code != 302 {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	n := len(prov.ops)
	if out, isErr := call(t, full, "set_redirect", map[string]any{"site_id": 1, "from": "/a", "to": "//evil.com"}); !isErr || len(prov.ops) != n {
		t.Fatalf("geçersiz hedef reddedilmeli: %s", out)
	}
	if _, isErr := call(t, full, "set_redirect", map[string]any{"site_id": 1, "from": "/", "to": "https://x.example.com", "prefix": true}); !isErr || len(prov.ops) != n {
		t.Fatal("tüm site kuralı onaysız geçmemeli")
	}
	if _, isErr := call(t, full, "set_maintenance", map[string]any{"site_id": 1, "enabled": true}); !isErr || len(prov.ops) != n {
		t.Fatal("bakım modu confirm_domain olmadan açılmamalı")
	}
	if _, isErr := call(t, full, "set_maintenance", map[string]any{"site_id": 1, "enabled": true, "confirm_domain": "baska.com"}); !isErr || len(prov.ops) != n {
		t.Fatal("yanlış alan adı kabul edilmemeli")
	}
	if _, isErr := call(t, full, "set_maintenance", map[string]any{"site_id": 1, "enabled": true, "confirm_domain": "a.com", "allow": []any{"203.0.113.7"}}); isErr || prov.ops[len(prov.ops)-1].Op != "maint_on" {
		t.Fatalf("%+v", prov.ops)
	}
	if _, isErr := call(t, full, "set_error_page", map[string]any{"site_id": 1, "code": 404, "html": "<h1>yok</h1>"}); isErr || prov.ops[len(prov.ops)-1].Op != "page_set" {
		t.Fatalf("%+v", prov.ops)
	}
	if _, isErr := call(t, full, "set_error_page", map[string]any{"site_id": 1, "code": 418, "html": "x"}); !isErr {
		t.Fatal("418 kabul edilmemeli")
	}
	if _, isErr := call(t, full, "delete_redirect", map[string]any{"site_id": 1, "from": "/eski"}); isErr || prov.ops[len(prov.ops)-1].Op != "rule_del" {
		t.Fatalf("%+v", prov.ops)
	}
	// a read-only token reads but cannot change anything
	if _, isErr := call(t, read, "get_redirects", map[string]any{"site_id": 1}); isErr {
		t.Fatal("salt okunur token okuyabilir")
	}
	n = len(prov.ops)
	for name, args := range map[string]map[string]any{
		"set_redirect": {"site_id": 1, "from": "/a", "to": "/b"}, "delete_redirect": {"site_id": 1, "from": "/a"}, "set_error_page": {"site_id": 1, "code": 404, "html": "x"},
		"delete_error_page": {"site_id": 1, "code": 404}, "set_maintenance": {"site_id": 1, "enabled": false},
	} {
		if out, isErr := call(t, read, name, args); !isErr || !strings.Contains(out, "403") {
			t.Errorf("%s salt okunur token ile çalışmamalı: %s", name, out)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("salt okunur token ajana ulaştı")
	}
}

type hostMCPProv struct {
	sites.DryRun
	ops []sites.HostOp
}

func (p *hostMCPProv) Hosts(d string, op sites.HostOp) (sites.HostResult, error) {
	if op.Op != "list" {
		p.ops = append(p.ops, op)
	}
	return sites.HostResult{Hosts: []sites.HostEntry{{Host: "blog." + d, Kind: "subdomain", Root: "blog"}}, Steps: []string{"tamam " + d},
		Info: sites.HostInfo{SiteKind: "static", Docroots: true, Public: "/srv/sites/" + d + "/public", Dirs: []string{}}}, nil
}

func TestHostTools(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &hostMCPProv{}
	ts := httptest.NewServer(api.New(st, prov).Handler())
	t.Cleanup(ts.Close)
	mk := func(secret, scope string) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		_, _ = st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope)
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	full, read := mk("bk_fulltokenfulltokenfulltokenfulltoken", "full"), mk("bk_readtokenreadtokenreadtokenreadtoken", "read")
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	have := map[string]bool{}
	for _, tl := range lr.Result.Tools {
		have[tl.Name] = true
	}
	for _, n := range []string{"list_hosts", "add_host", "set_host_root", "delete_host"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	if out, isErr := call(t, full, "list_hosts", map[string]any{"site_id": 1}); isErr || !strings.Contains(out, "blog.a.com") || !strings.Contains(out, `"docroot"`) {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "add_host", map[string]any{"site_id": 1, "kind": "subdomain", "host": "blog.a.com", "root": "blog"}); isErr || prov.ops[len(prov.ops)-1].Op != "add" || prov.ops[len(prov.ops)-1].Root != "blog" {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	n := len(prov.ops)
	for _, args := range []map[string]any{
		{"site_id": 1, "kind": "subdomain", "host": "x.baska.org"}, {"site_id": 1, "kind": "parked", "host": "blog.a.com"}, {"site_id": 1, "kind": "addon", "host": "b.com", "root": "../etc"},
		{"site_id": 1, "kind": "x", "host": "b.com"}, {"site_id": 1, "kind": "parked", "host": "b.com", "root": "klasor"},
	} {
		if out, isErr := call(t, full, "add_host", args); !isErr || len(prov.ops) != n {
			t.Errorf("geçersiz istek reddedilmeli: %v %s", args, out)
		}
	}
	if _, isErr := call(t, full, "set_host_root", map[string]any{"site_id": 1, "host": "blog.a.com", "root": "yeni"}); isErr || prov.ops[len(prov.ops)-1].Op != "set_root" {
		t.Fatalf("%+v", prov.ops)
	}
	// removing needs the address typed back
	n = len(prov.ops)
	if _, isErr := call(t, full, "delete_host", map[string]any{"site_id": 1, "host": "blog.a.com"}); !isErr || len(prov.ops) != n {
		t.Fatal("confirm_host olmadan silinmemeli")
	}
	if _, isErr := call(t, full, "delete_host", map[string]any{"site_id": 1, "host": "blog.a.com", "confirm_host": "baska.a.com"}); !isErr || len(prov.ops) != n {
		t.Fatal("yanlış confirm_host kabul edilmemeli")
	}
	if _, isErr := call(t, full, "delete_host", map[string]any{"site_id": 1, "host": "blog.a.com", "confirm_host": "blog.a.com"}); isErr || prov.ops[len(prov.ops)-1].Op != "del" {
		t.Fatalf("%+v", prov.ops)
	}
	// a read-only token reads but cannot change anything
	if _, isErr := call(t, read, "list_hosts", map[string]any{"site_id": 1}); isErr {
		t.Fatal("salt okunur token okuyabilir")
	}
	n = len(prov.ops)
	for name, args := range map[string]map[string]any{
		"add_host": {"site_id": 1, "kind": "subdomain", "host": "x.a.com"}, "set_host_root": {"site_id": 1, "host": "blog.a.com", "root": "x"},
		"delete_host": {"site_id": 1, "host": "blog.a.com", "confirm_host": "blog.a.com"},
	} {
		if out, isErr := call(t, read, name, args); !isErr || !strings.Contains(out, "403") {
			t.Errorf("%s salt okunur token ile çalışmamalı: %s", name, out)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("salt okunur token ajana ulaştı")
	}
}

type wpkMCPProv struct {
	sites.DryRun
	ops []sites.WPKitOp
}

func (p *wpkMCPProv) WPKit(d string, op sites.WPKitOp) (sites.WPKitResult, error) {
	if err := sites.ValidateWPKitOp(op, d); err != nil {
		return sites.WPKitResult{}, err
	}
	p.ops = append(p.ops, op)
	switch op.Op {
	case "search":
		return sites.WPKitResult{Items: []sites.WPFound{{Slug: "akismet", Name: "Akismet", Installed: true, Status: "active"}}}, nil
	case "users":
		return sites.WPKitResult{Users: []sites.WPUser{{ID: 1, Login: "admin", Roles: []string{"administrator"}}}, Total: 1, Roles: []string{"administrator"}}, nil
	case "replace":
		return sites.WPKitResult{Replace: &sites.WPReplaceReport{DryRun: op.DryRun, Total: 3}}, nil
	}
	return sites.WPKitResult{}, nil
}

func TestWPKitTools(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &wpkMCPProv{}
	ts := httptest.NewServer(api.New(st, prov).Handler())
	t.Cleanup(ts.Close)
	mk := func(secret, scope string) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		_, _ = st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope)
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	full, read := mk("bk_fulltokenfulltokenfulltokenfulltoken", "full"), mk("bk_readtokenreadtokenreadtokenreadtoken", "read")
	site, _ := st.CreateSite("a.com", "wordpress", "active", 0, "", "")
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	have := map[string]bool{}
	for _, tl := range lr.Result.Tools {
		have[tl.Name] = true
	}
	for _, n := range []string{"search_wp_extensions", "list_wp_users", "preview_wp_search_replace", "get_wp_update_policy", "set_wp_update_policy"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	// the dangerous ones are deliberately not tools: install, password reset, role change, applying a replace
	for _, n := range []string{"install_wp_extension", "reset_wp_password", "set_wp_role", "wp_search_replace", "apply_wp_search_replace"} {
		if have[n] {
			t.Errorf("%s MCP'de olmamalı", n)
		}
	}
	id := int(site.ID)
	if out, isErr := call(t, full, "search_wp_extensions", map[string]any{"site_id": id, "type": "plugin", "query": "akismet", "page": 2}); isErr || !strings.Contains(out, "akismet") || prov.ops[0].Page != 2 || prov.ops[0].Query != "akismet" {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	if _, isErr := call(t, full, "search_wp_extensions", map[string]any{"site_id": id, "type": "core", "query": "akismet"}); !isErr {
		t.Fatal("geçersiz tür kabul edildi")
	}
	if out, isErr := call(t, read, "list_wp_users", map[string]any{"site_id": id}); isErr || !strings.Contains(out, `"login": "admin"`) {
		t.Fatalf("salt okunur token kullanıcıları görür: %s", out)
	}
	if out, isErr := call(t, full, "preview_wp_search_replace", map[string]any{"site_id": id, "search": "https://canli.com", "replace": "https://test.a.com"}); isErr || !prov.ops[len(prov.ops)-1].DryRun || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	n := len(prov.ops)
	if _, isErr := call(t, full, "preview_wp_search_replace", map[string]any{"site_id": id, "search": "ab", "replace": "x"}); !isErr || len(prov.ops) != n {
		t.Fatal("kısa arama reddedilmeli")
	}
	// policy: read, set, and the "all" mode needs the domain
	if out, isErr := call(t, read, "get_wp_update_policy", map[string]any{"site_id": id}); isErr || !strings.Contains(out, `"configured": false`) {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "set_wp_update_policy", map[string]any{"site_id": id, "enabled": true, "core": "minor", "plugins": true, "freq": "weekly", "weekday": 1, "hour": 5}); isErr || !strings.Contains(out, `"configured": true`) {
		t.Fatalf("%s", out)
	}
	if p, err := st.WPPolicyOf(site.ID); err != nil || !p.Enabled || !p.Plugins || p.Freq != "weekly" || p.Weekday != 1 || p.Hour != 5 {
		t.Fatalf("%+v %v", p, err)
	}
	if out, isErr := call(t, full, "set_wp_update_policy", map[string]any{"site_id": id, "enabled": true, "core": "all"}); !isErr || !strings.Contains(out, "confirm_domain") {
		t.Fatalf("büyük sürüm onaysız kabul edildi: %s", out)
	}
	if _, isErr := call(t, full, "set_wp_update_policy", map[string]any{"site_id": id, "enabled": true, "core": "all", "confirm_domain": "a.com"}); isErr {
		t.Fatal("onaylı büyük sürüm politikası kabul edilmeli")
	}
	if out, isErr := call(t, read, "set_wp_update_policy", map[string]any{"site_id": id, "enabled": false}); !isErr || !strings.Contains(out, "403") {
		t.Fatalf("salt okunur token politika yazamaz: %s", out)
	}
	if _, isErr := call(t, full, "set_wp_update_policy", map[string]any{"site_id": id, "enabled": "evet"}); !isErr {
		t.Fatal("enabled bool olmalı")
	}
}

type fmMCPProv struct {
	sites.DryRun
	files []sites.FileOp
	ext   []sites.ExtOp
}

func (p *fmMCPProv) Files(_ string, op sites.FileOp) (sites.FileResult, error) {
	p.files = append(p.files, op)
	switch op.Op {
	case "trash":
		return sites.FileResult{Note: "1700000000-abcdef01"}, nil
	case "trash_list":
		return sites.FileResult{Trash: []sites.TrashEntry{{ID: "1700000000-abcdef01", Path: "/a.txt", Type: "file"}}}, nil
	}
	return sites.FileResult{}, nil
}

func (p *fmMCPProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	p.ext = append(p.ext, op)
	return sites.ExtResult{Data: []byte(`{"ssh_installed":true,"port":22,"accounts":[{"name":"deploy","user":"wabc_deploy","dir":"public"}],"max":10}`)}, nil
}

func TestMCPFileManagerAndSFTPAccounts(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &fmMCPProv{}
	ts := httptest.NewServer(api.New(st, prov).Handler())
	t.Cleanup(ts.Close)
	mk := func(secret, scope string) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		_, _ = st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope)
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	full, read := mk("bk_fulltokenfulltokenfulltokenfulltoken", "full"), mk("bk_readtokenreadtokenreadtokenreadtoken", "read")
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	have := map[string]bool{}
	for _, tl := range lr.Result.Tools {
		have[tl.Name] = true
	}
	for _, n := range []string{"chmod_file", "zip_files", "unzip_file", "list_trash", "restore_trash_item", "list_sftp_accounts"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	for _, n := range []string{"purge_trash", "empty_trash", "add_sftp_account", "create_sftp_account", "reset_sftp_password"} {
		if have[n] {
			t.Errorf("%s ajana verilmemeli (kalıcı silme / parola)", n)
		}
	}
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "wordpress", "admin_email": "a@a.com", "confirm": true})
	// delete_file now means "to the trash"
	if out, isErr := call(t, full, "delete_file", map[string]any{"site_id": 1, "path": "/a.txt", "confirm_path": "/a.txt"}); isErr || prov.files[len(prov.files)-1].Op != "trash" {
		t.Fatalf("%s %+v", out, prov.files)
	}
	if out, isErr := call(t, full, "chmod_file", map[string]any{"site_id": 1, "path": "/a.txt", "mode": "640"}); isErr || prov.files[len(prov.files)-1].Mode != "640" {
		t.Fatalf("%s", out)
	}
	n := len(prov.files)
	if _, isErr := call(t, full, "chmod_file", map[string]any{"site_id": 1, "path": "/a.txt", "mode": "777"}); !isErr || len(prov.files) != n {
		t.Fatal("777 reddedilmeli")
	}
	if out, isErr := call(t, full, "zip_files", map[string]any{"site_id": 1, "paths": []any{"/a", "/b"}, "to": "/x.zip"}); isErr || len(prov.files[len(prov.files)-1].Paths) != 2 {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "unzip_file", map[string]any{"site_id": 1, "path": "/x.zip"}); isErr || prov.files[len(prov.files)-1].Overwrite {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "list_trash", map[string]any{"site_id": 1}); isErr || !strings.Contains(out, "1700000000-abcdef01") {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "restore_trash_item", map[string]any{"site_id": 1, "id": "1700000000-abcdef01"}); isErr || prov.files[len(prov.files)-1].Op != "trash_restore" {
		t.Fatalf("%s", out)
	}
	if _, isErr := call(t, full, "restore_trash_item", map[string]any{"site_id": 1, "id": "../../x"}); !isErr {
		t.Fatal("geçersiz kimlik reddedilmeli")
	}
	if out, isErr := call(t, full, "list_sftp_accounts", map[string]any{"site_id": 1}); isErr || !strings.Contains(out, "wabc_deploy") || strings.Contains(out, `"password":`) {
		t.Fatalf("%s", out)
	}
	// a read-only token lists but changes nothing
	n = len(prov.files)
	if _, isErr := call(t, read, "list_trash", map[string]any{"site_id": 1}); isErr {
		t.Fatal("salt okunur token çöp kutusunu görebilir")
	}
	if _, isErr := call(t, read, "list_sftp_accounts", map[string]any{"site_id": 1}); isErr {
		t.Fatal("salt okunur token hesapları görebilir")
	}
	for name, args := range map[string]map[string]any{
		"chmod_file": {"site_id": 1, "path": "/a", "mode": "644"}, "zip_files": {"site_id": 1, "paths": []any{"/a"}, "to": "/y.zip"},
		"unzip_file": {"site_id": 1, "path": "/x.zip"}, "restore_trash_item": {"site_id": 1, "id": "1700000000-abcdef01"},
		"delete_file": {"site_id": 1, "path": "/a", "confirm_path": "/a"},
	} {
		if _, isErr := call(t, read, name, args); !isErr {
			t.Errorf("%s salt okunur token ile çalıştı", name)
		}
	}
	if len(prov.files) != n+0 && prov.files[len(prov.files)-1].Op != "trash_list" {
		t.Fatalf("salt okunur token yazma işlemi yaptı: %+v", prov.files[n:])
	}
}
