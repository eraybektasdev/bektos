package mcp_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bektos/bektos/internal/api"
	"github.com/bektos/bektos/internal/mcp"
	"github.com/bektos/bektos/internal/sites"
	"github.com/bektos/bektos/internal/store"
)

type trafMCPProv struct{ sites.DryRun }

func (trafMCPProv) Ext(op sites.ExtOp) (sites.ExtResult, error) {
	if op.Op != "traffic.collect" {
		return sites.ExtResult{Data: []byte("null")}, nil
	}
	today := time.Now().UTC().Format("2006-01-02")
	b, _ := json.Marshal(sites.TrafficCollect{Enabled: true, Last: 1788000000, Buckets: []sites.TrafficBucket{
		{Domain: "a.com", Day: today, Requests: 7, Bytes: 700, S2xx: 5, S4xx: 2, Paths: []sites.TrafficPath{{Path: "/", Requests: 7, Bytes: 700}}}}})
	return sites.ExtResult{Data: b}, nil
}

func TestSiteTrafficTool(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(api.New(st, trafMCPProv{}).Handler())
	t.Cleanup(ts.Close)
	mk := func(secret, scope string) *mcp.Server {
		h := sha256.Sum256([]byte(secret))
		_, _ = st.CreateToken("t-"+scope, hex.EncodeToString(h[:]), scope)
		return &mcp.Server{BaseURL: ts.URL, Token: secret}
	}
	full, read := mk("bk_fulltokenfulltokenfulltokenfulltoken", "full"), mk("bk_readtokenreadtokenreadtokenreadtoken", "read")
	var lr result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &lr)
	found := false
	for _, tl := range lr.Result.Tools {
		found = found || tl.Name == "get_site_traffic"
	}
	if !found {
		t.Fatal("get_site_traffic araç listesinde yok")
	}
	call(t, full, "create_site", map[string]any{"domain": "a.com", "kind": "static", "confirm": true})
	out, isErr := call(t, full, "get_site_traffic", map[string]any{"site_id": 1, "days": 30})
	if isErr || !strings.Contains(out, `"days": 30`) || !strings.Contains(out, `"requests": 7`) || !strings.Contains(out, `"top_paths"`) {
		t.Fatalf("%s", out)
	}
	out, isErr = call(t, read, "get_site_traffic", map[string]any{})
	if isErr || !strings.Contains(out, `"a.com"`) || !strings.Contains(out, `"days": 7`) {
		t.Fatalf("özet: %s", out)
	}
	for _, bad := range []string{"remote_ip", "User-Agent", "203.0.113"} {
		if strings.Contains(out, bad) {
			t.Fatalf("IP/UA sızdı: %s", bad)
		}
	}
	if _, isErr := call(t, full, "get_site_traffic", map[string]any{"site_id": 999}); !isErr {
		t.Fatal("olmayan site hata vermeli")
	}
}
