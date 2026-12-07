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

// catMCPProv: ajan yerine geçer; kurulum çağrılarını sayar (gerçek sunucuya dokunmaz).
type catMCPProv struct {
	sites.DryRun
	installs []sites.ExtOp
}

func (p *catMCPProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	switch op.Op {
	case "catalog.env":
		nc, _ := sites.CatalogByID("nextcloud")
		b, _ := json.Marshal(&sites.CatalogEnv{PHPDefault: "8.3", Composer: true, Unzip: true, DiskFreeMB: 50000, Modules: map[string][]string{"8.3": nc.Requires.PHPExt}})
		return sites.ExtResult{Data: b}, nil
	case "catalog.install":
		p.installs = append(p.installs, op)
		e, _ := sites.CatalogByID(op.Str["app"])
		b, _ := json.Marshal(sites.CatalogInstall{App: e.ID, Version: e.Version, SiteKind: e.SiteKind, URL: "https://" + op.Domain + "/", PHPVersion: "8.3",
			Credentials: map[string]string{"password": "tek-seferlik-parola"}})
		return sites.ExtResult{Data: b, Steps: []string{"kuruldu"}}, nil
	}
	return p.DryRun.Ext(op)
}

func (p *catMCPProv) Deprovision(string) error { return nil }

func TestCatalogTools(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &catMCPProv{}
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
	for _, n := range []string{"list_app_catalog", "install_catalog_app"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}

	// salt okunur token listeyi görür
	out, isErr := call(t, read, "list_app_catalog", nil)
	if isErr || !strings.Contains(out, "nextcloud") || !strings.Contains(out, "matomo") {
		t.Fatalf("liste: %s", out)
	}
	if strings.Contains(out, "http://") {
		t.Errorf("katalog çıktısında http:// bağlantı olmamalı")
	}

	// onay yok = yalnız önizleme, hiçbir şey kurulmaz
	out, isErr = call(t, full, "install_catalog_app", map[string]any{"app": "nextcloud", "domain": "bulut.example.com"})
	if isErr || !strings.Contains(out, "ÖNİZLEME") || !strings.Contains(out, `"dry_run": true`) && !strings.Contains(out, `"dry_run":true`) || len(prov.installs) != 0 {
		t.Fatalf("önizleme kurmamalı: %s (kurulum=%d)", out, len(prov.installs))
	}

	// salt okunur token kuramaz
	if out, isErr = call(t, read, "install_catalog_app", map[string]any{"app": "nextcloud", "domain": "bulut.example.com", "confirm": true}); !isErr || !strings.Contains(out, "403") || len(prov.installs) != 0 {
		t.Fatalf("salt okunur token kurmamalı: %s", out)
	}

	// kimlik ve alan adı doğrulanır; adres/özet gibi serbest alanlar yok
	for _, a := range []map[string]any{
		{"app": "../x", "domain": "a.example.com", "confirm": true},
		{"app": "yok-boyle-bir", "domain": "a.example.com", "confirm": true},
		{"app": "nextcloud", "domain": "a b;id", "confirm": true},
		{"app": "nextcloud", "confirm": true},
	} {
		if out, isErr = call(t, full, "install_catalog_app", a); !isErr || len(prov.installs) != 0 {
			t.Fatalf("%v reddedilmeli: %s", a, out)
		}
	}
	var sch struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Properties map[string]any `json:"properties"`
				} `json:"inputSchema"`
			}
		}
	}
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &sch)
	for _, tl := range sch.Result.Tools {
		if tl.Name == "install_catalog_app" {
			for _, bad := range []string{"url", "sha256", "package", "command"} {
				if _, ok := tl.InputSchema.Properties[bad]; ok {
					t.Errorf("install_catalog_app şemasında %q olmamalı", bad)
				}
			}
		}
	}

	// onaylı kurulum: kurulur, parola yalnız yanıtta döner, denetim kaydında yok
	out, isErr = call(t, full, "install_catalog_app", map[string]any{"app": "nextcloud", "domain": "bulut.example.com", "confirm": true})
	if isErr || len(prov.installs) != 1 || !strings.Contains(out, "tek-seferlik-parola") || strings.Contains(out, "ÖNİZLEME") {
		t.Fatalf("kurulum: %s (kurulum=%d)", out, len(prov.installs))
	}
	if prov.installs[0].Domain != "bulut.example.com" || prov.installs[0].Str["app"] != "nextcloud" {
		t.Errorf("ajan çağrısı yanlış: %+v", prov.installs[0])
	}
	if out, _ = call(t, full, "get_audit_log", nil); strings.Contains(out, "tek-seferlik-parola") {
		t.Errorf("parola denetim kaydına sızmış: %s", out)
	}
	if out, _ = call(t, full, "list_sites", nil); !strings.Contains(out, "bulut.example.com") {
		t.Errorf("site panelde yok: %s", out)
	}
}
