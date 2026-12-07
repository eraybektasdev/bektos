package mcp_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/mcp"
)

func TestMailReadOnlyTools(t *testing.T) {
	full, read, _ := setup(t)
	var r result
	_ = json.Unmarshal(full.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &r)
	have := map[string]bool{}
	for _, tl := range r.Result.Tools {
		have[tl.Name] = true
		if strings.Contains(tl.Name, "mail") && !strings.HasPrefix(tl.Name, "get_") && !strings.HasPrefix(tl.Name, "check_") {
			t.Errorf("e-posta için yazan araç olmamalı (yalnız tarayıcı oturumu): %s", tl.Name)
		}
	}
	for _, n := range []string{"get_mail", "get_mail_usage", "check_mail_auth"} {
		if !have[n] {
			t.Fatalf("%s yok", n)
		}
	}
	for _, s := range []*mcp.Server{full, read} {
		for _, n := range []string{"get_mail", "get_mail_usage"} {
			if out, isErr := call(t, s, n, map[string]any{}); isErr || !strings.Contains(out, `"domains"`) {
				t.Errorf("%s: %s", n, out)
			}
		}
		// e-posta kurulu değil (DryRun) → API 400 ve anlaşılır ileti
		if out, isErr := call(t, s, "check_mail_auth", map[string]any{"domain": "Example.com"}); !isErr || !strings.Contains(out, "kurulum") {
			t.Errorf("kurulmamışken denetim reddedilmeli: %s", out)
		}
		if _, isErr := call(t, s, "check_mail_auth", map[string]any{}); !isErr {
			t.Error("domain zorunlu")
		}
		// yol kaçırma denemesi başka bir uca gitmemeli
		if out, isErr := call(t, s, "check_mail_auth", map[string]any{"domain": "../usage"}); !isErr || strings.Contains(out, "used_bytes") {
			t.Errorf("%s", out)
		}
	}
}
