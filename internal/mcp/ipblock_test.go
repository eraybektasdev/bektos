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

type ipMCPProv struct {
	sites.DryRun
	ops []sites.IPBlockOp
}

func (p *ipMCPProv) IPBlock(d string, op sites.IPBlockOp) (sites.IPBlockResult, error) {
	p.ops = append(p.ops, op)
	c := sites.EmptyIPBlock()
	c.Hotlink.Extensions = sites.DefaultHotlinkExtensions
	return sites.IPBlockResult{Steps: []string{"tamam " + d}, Config: c}, nil
}

func TestIPBlockTools(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	prov := &ipMCPProv{}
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
	for _, n := range []string{"get_ipblock", "block_ip", "unblock_ip", "allow_ip", "remove_allowed_ip", "set_ip_allow_only", "set_hotlink_protection"} {
		if !have[n] {
			t.Errorf("%s araç listesinde yok", n)
		}
	}
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	if out, isErr := call(t, full, "get_ipblock", map[string]any{"site_id": 1}); isErr || !strings.Contains(out, `"deny"`) || !strings.Contains(out, `"hotlink"`) || !strings.Contains(out, `"client_ip"`) {
		t.Fatalf("%s", out)
	}
	if out, isErr := call(t, full, "block_ip", map[string]any{"site_id": 1, "value": "203.0.113.9/24", "note": "tarayıcı bot"}); isErr || prov.ops[len(prov.ops)-1].Entry.Value != "203.0.113.0/24" {
		t.Fatalf("%s %+v", out, prov.ops)
	}
	n := len(prov.ops)
	for _, v := range []string{"abc", "0.0.0.0/0", "1.2.3.4; x", "::/0"} {
		if out, isErr := call(t, full, "block_ip", map[string]any{"site_id": 1, "value": v}); !isErr || len(prov.ops) != n {
			t.Fatalf("%q reddedilmeli: %s", v, out)
		}
	}
	if _, isErr := call(t, full, "block_ip", map[string]any{"site_id": 1, "value": "10.0.0.0/8"}); !isErr || len(prov.ops) != n {
		t.Fatal("geniş aralık onaysız geçmemeli")
	}
	if _, isErr := call(t, full, "block_ip", map[string]any{"site_id": 1, "value": "10.0.0.0/8", "confirm_domain": "a.com"}); isErr || prov.ops[len(prov.ops)-1].Op != "deny_add" {
		t.Fatalf("%+v", prov.ops)
	}
	n = len(prov.ops)
	if _, isErr := call(t, full, "set_ip_allow_only", map[string]any{"site_id": 1, "allow_only": true}); !isErr || len(prov.ops) != n {
		t.Fatal("allow_only confirm_domain olmadan açılmamalı")
	}
	if _, isErr := call(t, full, "set_ip_allow_only", map[string]any{"site_id": 1, "allow_only": true, "confirm_domain": "baska.com"}); !isErr || len(prov.ops) != n {
		t.Fatal("yanlış alan adı kabul edilmemeli")
	}
	if _, isErr := call(t, full, "set_ip_allow_only", map[string]any{"site_id": 1, "allow_only": true, "confirm_domain": "a.com", "paths": []any{"/wp-admin"}}); isErr || !prov.ops[len(prov.ops)-1].AllowOnly || prov.ops[len(prov.ops)-1].Paths[0] != "/wp-admin" {
		t.Fatalf("%+v", prov.ops)
	}
	if _, isErr := call(t, full, "allow_ip", map[string]any{"site_id": 1, "value": "198.51.100.5", "note": "ofis"}); isErr || prov.ops[len(prov.ops)-1].Op != "allow_add" {
		t.Fatalf("%+v", prov.ops)
	}
	if _, isErr := call(t, full, "set_hotlink_protection", map[string]any{"site_id": 1, "enabled": true, "extensions": []any{"png"}, "allowed": []any{"ortak.example.org"}}); isErr || !prov.ops[len(prov.ops)-1].Hotlink.Enabled {
		t.Fatalf("%+v", prov.ops)
	}
	if _, isErr := call(t, full, "set_hotlink_protection", map[string]any{"site_id": 1, "enabled": true, "allowed": []any{"a b"}}); !isErr {
		t.Fatal("geçersiz alan adı kabul edilmemeli")
	}
	if _, isErr := call(t, full, "unblock_ip", map[string]any{"site_id": 1, "value": "203.0.113.0/24"}); isErr || prov.ops[len(prov.ops)-1].Op != "deny_del" {
		t.Fatalf("%+v", prov.ops)
	}
	if _, isErr := call(t, full, "remove_allowed_ip", map[string]any{"site_id": 1, "value": "198.51.100.5"}); isErr || prov.ops[len(prov.ops)-1].Op != "allow_del" {
		t.Fatalf("%+v", prov.ops)
	}
	// a read-only token reads but cannot change anything
	if _, isErr := call(t, read, "get_ipblock", map[string]any{"site_id": 1}); isErr {
		t.Fatal("salt okunur token okuyabilir")
	}
	n = len(prov.ops)
	for name, args := range map[string]map[string]any{
		"block_ip": {"site_id": 1, "value": "198.51.100.1"}, "unblock_ip": {"site_id": 1, "value": "198.51.100.1"}, "allow_ip": {"site_id": 1, "value": "198.51.100.1"},
		"remove_allowed_ip": {"site_id": 1, "value": "198.51.100.1"}, "set_ip_allow_only": {"site_id": 1, "allow_only": false}, "set_hotlink_protection": {"site_id": 1, "enabled": false},
	} {
		if out, isErr := call(t, read, name, args); !isErr || !strings.Contains(out, "403") {
			t.Errorf("%s salt okunur token ile çalışmamalı: %s", name, out)
		}
	}
	if len(prov.ops) != n {
		t.Fatal("salt okunur token ajana ulaştı")
	}
}
