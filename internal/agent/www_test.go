package agent

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func nx(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

func TestWWWBlockDroppedOnNXDOMAIN(t *testing.T) {
	h := newFake()
	l := &Linux{H: h, LookupHost: nx}
	if _, err := l.Provision(sites.Request{Domain: "statik.example.com", Kind: "static"}); err != nil {
		t.Fatal(err)
	}
	conf := h.files["/etc/caddy/sites/statik.example.com.caddy"]
	if strings.Contains(conf, "www.statik.example.com") || !strings.HasPrefix(conf, "statik.example.com {") {
		t.Fatalf("www bloğu çıkmalıydı:\n%s", conf)
	}
}

func TestWWWKeptWhenResolvesOrUnknown(t *testing.T) {
	for name, lk := range map[string]func(context.Context, string) ([]string, error){
		"var": func(context.Context, string) ([]string, error) { return []string{"1.2.3.4"}, nil },
		"zaman": func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "timeout", IsTimeout: true}
		},
		"hata":     func(context.Context, string) ([]string, error) { return nil, errors.New("boom") },
		"tanimsiz": nil,
	} {
		h := newFake()
		l := &Linux{H: h, LookupHost: lk}
		if _, err := l.Provision(sites.Request{Domain: "statik.example.com", Kind: "static"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(h.files["/etc/caddy/sites/statik.example.com.caddy"], "www.statik.example.com {") {
			t.Fatalf("%s: www bloğu korunmalı", name)
		}
	}
}

func TestWWWLocalNamesNeverLookedUp(t *testing.T) {
	called := false
	l := &Linux{LookupHost: func(ctx context.Context, h string) ([]string, error) { called = true; return nx(ctx, h) }}
	conf := "www.wp.localhost {\n\tredir https://wp.localhost{uri} permanent\n}\n\nwp.localhost {\n}\n"
	if got := l.maybeWWW(context.Background(), conf, "wp.localhost"); got != conf || called {
		t.Fatalf("yerel ad değişmemeli: %q called=%v", got, called)
	}
}

func TestWithoutWWWBlockAllTemplates(t *testing.T) {
	for _, c := range []string{staticCaddyConf("a.example.com", "/p"), appCaddyConf("a.example.com", 3000), caddyConf("a.example.com", "/p", "/s.sock"), catalogCaddy("nextcloud", "a.example.com", "/p", "/s.sock")} {
		out := withoutWWWBlock(c, "a.example.com")
		if strings.Contains(out, "www.a.example.com") || !strings.HasPrefix(out, "a.example.com {") || !strings.HasSuffix(out, c[strings.Index(c, "\na.example.com {")+1:]) {
			t.Fatalf("beklenmeyen çıktı:\n%s", out)
		}
	}
	if withoutWWWBlock("x.example.com {\n}\n", "a.example.com") != "x.example.com {\n}\n" {
		t.Fatal("blok yoksa değişmemeli")
	}
}
