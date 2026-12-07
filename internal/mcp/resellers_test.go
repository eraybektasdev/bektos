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

// Bayi araçları: yalnızca yönetici ya da tam yetkili token'da çalışır (salt okunur token okuyamaz); yazma önizlemeyle başlar; özel ve siteye kısıtlı token reddedilir.
func TestResellerTools(t *testing.T) {
	full, read, st := setup(t)
	u, err := st.CreateReseller("bayi-a", "h", "", store.ResellerLimits{MaxSites: 3, MaxClients: 2}, store.Brand{})
	if err != nil {
		t.Fatal(err)
	}
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	have := map[string]bool{}
	for _, tl := range lr.Result.Tools {
		have[tl.Name] = true
	}
	for _, n := range []string{"list_resellers", "get_reseller", "set_reseller_limits"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	// hesap açma/silme MCP'de yok (parola içerir)
	for _, n := range []string{"create_reseller", "delete_reseller"} {
		if have[n] {
			t.Errorf("%s MCP'de olmamalı", n)
		}
	}
	out, isErr := call(t, full, "list_resellers", map[string]any{})
	if isErr || !strings.Contains(out, "bayi-a") || !strings.Contains(out, `"max_sites": 3`) {
		t.Fatalf("%v %s", isErr, out)
	}
	if strings.Contains(out, "password") || strings.Contains(out, `"h"`) {
		t.Fatalf("parola özeti sızmamalı: %s", out)
	}
	// salt okunur token bayi verisini (e-postalar, müşteri listeleri) okuyamaz
	if out, isErr := call(t, read, "list_resellers", map[string]any{}); !isErr || strings.Contains(out, "bayi-a") {
		t.Fatalf("okuma token'ı bayi listesini okuyamamalı: %s", out)
	}
	if out, isErr := call(t, read, "get_reseller", map[string]any{"reseller_id": u.ID}); !isErr || strings.Contains(out, "bayi-a") {
		t.Fatalf("okuma token'ı bayi ayrıntısını okuyamamalı: %s", out)
	}
	if out, isErr := call(t, full, "get_reseller", map[string]any{"reseller_id": u.ID}); isErr || !strings.Contains(out, `"clients"`) {
		t.Fatalf("%s", out)
	}
	if _, isErr := call(t, full, "get_reseller", map[string]any{"reseller_id": 9999}); !isErr {
		t.Fatal("olmayan bayi hata vermeli")
	}

	// önizleme: hiçbir şey değişmez
	out, isErr = call(t, full, "set_reseller_limits", map[string]any{"reseller_id": u.ID, "max_sites": 10, "panel_name": "Acme"})
	if isErr || !strings.Contains(out, "ÖNİZLEME") {
		t.Fatalf("onaysız çağrı önizleme olmalı: %s", out)
	}
	if rs, _ := st.ResellerByID(u.ID); rs.MaxSites != 3 || rs.PanelName != "" {
		t.Fatalf("önizleme kayıt değiştirdi: %+v", rs)
	}
	// okuma token'ı yazamaz
	if _, isErr := call(t, read, "set_reseller_limits", map[string]any{"reseller_id": u.ID, "max_sites": 10, "confirm": true}); !isErr {
		t.Fatal("okuma token'ı kotayı değiştirememeli")
	}
	if _, isErr := call(t, full, "set_reseller_limits", map[string]any{"reseller_id": u.ID, "max_sites": 10, "confirm": true}); isErr {
		t.Fatal("onaylı değişiklik başarısız")
	}
	if _, isErr := call(t, full, "set_reseller_limits", map[string]any{"reseller_id": u.ID, "panel_name": "Acme Hosting", "logo_url": "https://cdn.example.com/l.png", "confirm": true}); isErr {
		t.Fatal("marka değişikliği başarısız")
	}
	if rs, _ := st.ResellerByID(u.ID); rs.MaxSites != 10 || rs.MaxClients != 2 || rs.PanelName != "Acme Hosting" {
		t.Fatalf("%+v", rs)
	}
	// doğrulama: tehlikeli ad, http logo, negatif kota, boş çağrı
	for _, args := range []map[string]any{
		{"reseller_id": u.ID, "panel_name": "<script>alert(1)</script>", "confirm": true},
		{"reseller_id": u.ID, "logo_url": "http://example.com/l.png", "confirm": true},
		{"reseller_id": u.ID, "logo_url": "javascript:alert(1)", "confirm": true},
		{"reseller_id": u.ID, "max_sites": -1, "confirm": true},
		{"reseller_id": u.ID, "disk_mb": 1.5, "confirm": true},
		{"reseller_id": u.ID, "confirm": true},
	} {
		if _, isErr := call(t, full, "set_reseller_limits", args); !isErr {
			t.Errorf("geçersiz çağrı kabul edildi: %v", args)
		}
	}
	if rs, _ := st.ResellerByID(u.ID); rs.PanelName != "Acme Hosting" || rs.MaxSites != 10 {
		t.Fatalf("geçersiz çağrı kaydı değiştirdi: %+v", rs)
	}
}

// Özel (custom) token ve siteye kısıtlı token bayi araçlarına erişemez.
func TestResellerToolsRejectCustomAndScopedTokens(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(api.New(st, sites.DryRun{}).Handler())
	t.Cleanup(ts.Close)
	if _, err := st.CreateReseller("bayi-a", "h", "", store.ResellerLimits{}, store.Brand{}); err != nil {
		t.Fatal(err)
	}
	site, _ := st.CreateSite("a.example.com", "static", "active", 0, "", "")
	mk := func(secret, scope string, perms map[string]string, scoped bool) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		tk, err := st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope)
		if err != nil {
			t.Fatal(err)
		}
		if perms != nil {
			_ = st.SetTokenPerms(tk.ID, perms)
		}
		if scoped {
			_ = st.SetTokenSites(tk.ID, []int64{site.ID})
		}
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	custom := mk("bk_customtokencustomtokencustomtoken00", "custom", map[string]string{"sites": "write", "server": "write"}, false)
	scoped := mk("bk_scopedtokenscopedtokenscopedtoken000", "full", nil, true)
	for name, s := range map[string]*mcp.Server{"özel": custom, "kısıtlı": scoped} {
		if _, isErr := call(t, s, "list_resellers", map[string]any{}); !isErr {
			t.Errorf("%s token bayi listesini okuyabildi", name)
		}
		if _, isErr := call(t, s, "set_reseller_limits", map[string]any{"reseller_id": 1, "max_sites": 1, "confirm": true}); !isErr {
			t.Errorf("%s token bayi kotasını değiştirebildi", name)
		}
	}
}
