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
