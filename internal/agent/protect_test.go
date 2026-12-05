package agent

import (
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

const h60 = "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"

func TestProtectRoundTrip(t *testing.T) {
	conf := caddyConf("a.example.com", "/srv/x", "/run/s.sock")
	rs := []protRule{{"/private", "ali", h60}, {"/", "x", h60}}
	with := withProtect(conf, "a.example.com", rs)
	if !strings.Contains(with, "@bkp0 path /private /private/*") || !strings.Contains(with, "@bkp1 path /*") || !strings.Contains(with, "basic_auth @bkp0 {") {
		t.Fatal(with)
	}
	// block sits inside the real site block, not in the www redirect block
	if strings.Index(with, protBegin) < strings.Index(with, "\na.example.com {\n") {
		t.Fatal("blok yanlış yerde")
	}
	got := parseProtect(with)
	if len(got) != 2 || got[0].Path != "/private" || got[0].User != "ali" || got[0].Hash != h60 {
		t.Fatalf("%+v", got)
	}
	if again := withProtect(with, "a.example.com", rs); again != with {
		t.Fatal("ikinci uygulama aynı olmalı")
	}
	if back := withProtect(with, "a.example.com", nil); back != conf {
		t.Fatalf("temiz geri dönmeli:\n%s", back)
	}
}

func TestProtectValidation(t *testing.T) {
	for _, bad := range []string{"private", "/a/../b", "/a b", "/a*", "/a\nrespond", ""} {
		if sites.ValidProtectPath(bad) {
			t.Errorf("yol %q reddedilmeli", bad)
		}
	}
	if !sites.ValidProtectPath("/wp-admin/") || !sites.ValidProtectPath("/") {
		t.Error("geçerli yol")
	}
	if sites.ValidProtectUser("a b") || sites.ValidProtectUser("a}") || !sites.ValidProtectUser("ali.v-1") {
		t.Error("kullanıcı doğrulaması")
	}
	if sites.ValidProtectHash("plaintext") || sites.ValidProtectHash(h60+"\nx") || !sites.ValidProtectHash(h60) {
		t.Error("özet doğrulaması")
	}
}
