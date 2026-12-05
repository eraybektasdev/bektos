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
