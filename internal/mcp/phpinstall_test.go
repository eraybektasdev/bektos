package mcp_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/api"
	"github.com/bektos/bektos/internal/mcp"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type phpMCPProv struct {
	sites.DryRun
	ops []sites.PHPInstallOp
}

func (p *phpMCPProv) PHPInstall(op sites.PHPInstallOp) (sites.PHPInstallResult, error) {
	p.ops = append(p.ops, op)
	if op.Op == "remove" && op.Version == "8.3" {
		return sites.PHPInstallResult{}, fmt.Errorf("PHP 8.3 kaldırılamaz: varsayılan PHP sürümü")
	}
	r := sites.PHPInstallResult{Versions: []sites.PHPVersionInfo{{Version: "8.3", Installed: true, Managed: true, Default: true, RemoveBlock: "varsayılan"}}, DiskNeededMB: sites.PHPInstallMinFreeMB}
	if op.Op == "status" || op.Op == "install" || op.Op == "remove" {
		r.Job = &sites.PHPJob{Action: "install", Version: op.Version, State: "running", Step: "paketler kuruluyor", Steps: []string{}}
	}
	return r, nil
}

func TestPHPVersionTools(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &phpMCPProv{}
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
	for _, n := range []string{"get_php_versions", "get_php_install_status", "install_php_version", "remove_php_version"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	if have["enable_php_repo"] || have["add_php_repo"] {
		t.Error("üçüncü taraf depo MCP'den eklenemez")
	}
	if out, isErr := call(t, full, "get_php_versions", nil); isErr || !strings.Contains(out, `"8.3"`) || !strings.Contains(out, "disk_needed_mb") {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, read, "get_php_install_status", nil); isErr || !strings.Contains(out, "paketler kuruluyor") {
		t.Fatalf("%s", out)
	}
	n := len(prov.ops)
	// confirm word and allow-list are enforced (the server rejects before the agent)
	for _, a := range []map[string]any{{"version": "8.4"}, {"version": "8.4", "confirm": "evet"}, {"version": "7.4", "confirm": "php7.4"}, {"version": "8.4; id", "confirm": "php8.4; id"}} {
		for _, tool := range []string{"install_php_version", "remove_php_version"} {
			if out, isErr := call(t, full, tool, a); !isErr || len(prov.ops) != n {
				t.Fatalf("%s %v reddedilmeli: %s", tool, a, out)
			}
		}
	}
	if out, isErr := call(t, read, "install_php_version", map[string]any{"version": "8.4", "confirm": "php8.4"}); !isErr || !strings.Contains(out, "403") || len(prov.ops) != n {
		t.Fatalf("salt okunur token kurmamalı: %s", out)
	}
	if out, isErr := call(t, full, "install_php_version", map[string]any{"version": "8.4", "confirm": "php8.4"}); isErr || !strings.Contains(out, "running") || prov.ops[len(prov.ops)-1] != (sites.PHPInstallOp{Op: "install", Version: "8.4"}) {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	if out, isErr := call(t, full, "remove_php_version", map[string]any{"version": "8.3", "confirm": "php8.3"}); !isErr || !strings.Contains(out, "varsayılan") {
		t.Fatalf("ajanın reddi iletilmeli: %s", out)
	}
}
