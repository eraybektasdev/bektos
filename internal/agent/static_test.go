package agent

import (
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func TestProvisionStatic(t *testing.T) {
	h := newFake()
	l := &Linux{H: h}
	res, err := l.Provision(sites.Request{Domain: "statik.example.com", Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if h.files["/srv/sites/statik.example.com/.bektos-static"] == "" || !strings.Contains(h.files["/srv/sites/statik.example.com/public/index.html"], "Siteniz hazır") {
		t.Fatalf("dosyalar yazılmadı: %v", h.files)
	}
	conf := h.files["/etc/caddy/sites/statik.example.com.caddy"]
	if !strings.Contains(conf, "file_server") || strings.Contains(conf, "php_fastcgi") || !strings.Contains(conf, "www.statik.example.com") {
		t.Fatalf("Caddy yapılandırması:\n%s", conf)
	}
	if h.has("mysql") || h.has("php-fpm") {
		t.Fatal("statik site veritabanı ya da PHP istememeli")
	}
	if res.Credentials["login_url"] != "https://statik.example.com/" {
		t.Fatal(res.Credentials)
	}
}

func TestProvisionStaticRollsBack(t *testing.T) {
	h := newFake()
	h.failOn = "caddy validate"
	l := &Linux{H: h}
	if _, err := l.Provision(sites.Request{Domain: "statik.example.com", Kind: "static"}); err == nil {
		t.Fatal("hata beklenir")
	}
	if !h.has("userdel --remove") {
		t.Fatal("kullanıcı geri alınmalı")
	}
}
