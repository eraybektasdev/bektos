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

type dbMCPProv struct {
	sites.DryRun
	ops []sites.DBToolOp
}

func (p *dbMCPProv) DBTools(d string, op sites.DBToolOp) (sites.DBToolResult, error) {
	p.ops = append(p.ops, op)
	r := sites.DBToolResult{DB: "wtest", Steps: []string{"tamam " + d}}
	switch op.Op {
	case "tables":
		r.Tables = []sites.DBTableInfo{{Name: "wp_posts", Engine: "InnoDB", FreeKB: 8}}
	case "maintain":
		r.Results = []sites.DBTableResult{{Table: "wp_posts", Status: "ok", Message: "Tamam"}}
	case "privileges":
		r.Matrix = &sites.DBPrivMatrix{DBs: []sites.DBPrivDB{{Key: "main", Name: "wtest"}}, Users: []sites.DBPrivUser{{User: "wtest", Host: "localhost", Grants: map[string]string{"main": "all"}}}}
	case "remote_list":
		r.Remote = &sites.DBRemoteInfo{Entries: []sites.DBRemoteEntry{}, Max: sites.MaxRemoteEntries}
	}
	return r, nil
}

func TestDBToolsMCP(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &dbMCPProv{}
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
	for _, n := range []string{"list_db_tables", "maintain_db_tables", "get_db_privileges", "get_db_remote_access"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	// no tool may load/dump a database, open remote access or flip the server switch: those carry passwords and data
	for n := range have {
		if strings.Contains(n, "dump") || strings.Contains(n, "import_db") || strings.Contains(n, "remote_access") && n != "get_db_remote_access" || strings.Contains(n, "db_remote") && n != "get_db_remote_access" {
			t.Errorf("yasak araç var: %s", n)
		}
	}
	site, _ := st.CreateSite("a.com", "wordpress", "active", 0, "", "")
	id := int(site.ID)
	if out, isErr := call(t, full, "list_db_tables", map[string]any{"site_id": id, "db": "shop"}); isErr || !strings.Contains(out, "wp_posts") || prov.ops[len(prov.ops)-1].DB != "shop" {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	if out, isErr := call(t, full, "maintain_db_tables", map[string]any{"site_id": id, "action": "optimize", "tables": []any{"wp_posts"}}); isErr || !strings.Contains(out, `"results"`) || prov.ops[len(prov.ops)-1].Action != "optimize" {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	n := len(prov.ops)
	for _, args := range []map[string]any{
		{"site_id": id, "action": "drop"}, {"site_id": id, "action": "optimize", "tables": []any{"a; DROP TABLE b"}}, {"site_id": id, "action": "check", "db": "A;b"},
		{"site_id": id, "action": "repair"}, {"site_id": id, "action": "repair", "confirm_domain": "baska.com"},
	} {
		if out, isErr := call(t, full, "maintain_db_tables", args); !isErr {
			t.Errorf("reddedilmeli: %v %s", args, out)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("geçersiz ya da onaysız istek ajana ulaştı")
	}
	if _, isErr := call(t, full, "maintain_db_tables", map[string]any{"site_id": id, "action": "repair", "confirm_domain": "a.com"}); isErr || prov.ops[len(prov.ops)-1].Action != "repair" {
		t.Fatalf("%+v", prov.ops)
	}
	if out, isErr := call(t, full, "get_db_privileges", map[string]any{"site_id": id}); isErr || !strings.Contains(out, `"grants"`) {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "get_db_remote_access", map[string]any{"site_id": id}); isErr || !strings.Contains(out, `"entries"`) {
		t.Fatalf("%s", out)
	}
	// a read-only token reads but cannot maintain
	for _, name := range []string{"list_db_tables", "get_db_privileges", "get_db_remote_access"} {
		if _, isErr := call(t, read, name, map[string]any{"site_id": id}); isErr {
			t.Errorf("salt okunur token %s okuyabilmeli", name)
		}
	}
	n = len(prov.ops)
	if out, isErr := call(t, read, "maintain_db_tables", map[string]any{"site_id": id, "action": "optimize"}); !isErr || !strings.Contains(out, "403") || len(prov.ops) != n {
		t.Fatalf("salt okunur token bakım yapmamalı: %s", out)
	}
}
