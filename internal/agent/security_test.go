package agent

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

type secHost struct {
	*fakeHost
	vhosts   map[string]string
	grep     map[string]string // rule substring -> output
	coreOut  string
	coreErr  bool
	realpath string
	isLink   bool
	clam     bool
}

func (s *secHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	s.fakeHost.cmds = append(s.fakeHost.cmds, c)
	if s.fakeHost.failOn != "" && strings.Contains(c, s.fakeHost.failOn) {
		return "", errString("boom")
	}
	switch name {
	case "test":
		switch {
		case args[0] == "-f" && strings.HasSuffix(args[1], "wp-config.php"):
			return "", nil
		case args[0] == "-f":
			if _, ok := s.files[args[1]]; ok {
				return "", nil
			}
			if strings.Contains(args[1], "/public/") || strings.Contains(args[1], "/current/") {
				return "", nil // the file to quarantine exists
			}
			return "", errNo
		case args[0] == "!":
			if s.isLink {
				return "", errNo
			}
			return "", nil
		case args[0] == "-x" && strings.Contains(args[1], "clamscan"):
			if s.clam {
				return "", nil
			}
			return "", errNo
		}
		return "", nil
	case "ls":
		var n []string
		for f := range s.vhosts {
			n = append(n, f)
		}
		return strings.Join(n, "\n"), nil
	case "cat":
		if v, ok := s.vhosts[args[len(args)-1][strings.LastIndex(args[len(args)-1], "/")+1:]]; ok {
			return v, nil
		}
		return "", errNo
	case "grep":
		for k, v := range s.grep {
			if strings.Contains(c, k) {
				return v, nil
			}
		}
		return "", errNo
	case "runuser":
		if s.coreErr {
			return "", errString("no network")
		}
		return s.coreOut, nil
	case "realpath":
		return s.realpath + "\n", nil
	case "find":
		return "/srv/sites/ornek.com/public/wp-content/uploads/2024/x.php\n", nil
	case "clamscan":
		return "/srv/sites/ornek.com/public/wp-content/y.php: Php.Trojan.Agent FOUND\n", nil
	}
	return "", nil
}

func (s *secHost) WriteFile(p string, d []byte, m os.FileMode) error {
	if i := strings.LastIndex(p, "/"); strings.HasPrefix(p, caddyDir+"/") && s.vhosts != nil {
		if _, ok := s.vhosts[p[i+1:]]; ok {
			s.vhosts[p[i+1:]] = string(d)
		}
	}
	return s.fakeHost.WriteFile(p, d, m)
}

func newSec() (*Linux, *secHost) {
	h := &secHost{fakeHost: newFake(), vhosts: map[string]string{
		"ornek.com.caddy": "ornek.com {\n\troot * /srv/sites/ornek.com/public\n\tphp_fastcgi unix/x.sock\n}\n",
		"app.com.caddy":   "app.com {\n\treverse_proxy 127.0.0.1:3000\n}\n",
	}, grep: map[string]string{}, realpath: "/srv/sites/ornek.com/public/wp-content/y.php"}
	return &Linux{H: h}, h
}

func TestWAFToggleAndRollback(t *testing.T) {
	l, h := newSec()
	res, err := l.Security("", sites.SecurityOp{Op: "waf", Enabled: true})
	if err != nil || !res.WAF {
		t.Fatalf("%v %+v", err, res)
	}
	for f, c := range h.vhosts {
		if !strings.Contains(c, "\t"+wafImport+"\n") {
			t.Fatalf("%s: import yok: %q", f, c)
		}
	}
	if !strings.Contains(h.files[wafSnippet], "(bektos_waf)") {
		t.Fatal("snippet yazılmadı")
	}
	// idempotent: no double import
	if _, err := l.Security("", sites.SecurityOp{Op: "waf", Enabled: true}); err != nil || strings.Count(h.vhosts["ornek.com.caddy"], wafImport) != 1 {
		t.Fatalf("%v", err)
	}
	if res, err = l.Security("", sites.SecurityOp{Op: "waf", Enabled: false}); err != nil || res.WAF || strings.Contains(h.vhosts["app.com.caddy"], wafImport) {
		t.Fatalf("kapatılamadı: %v", err)
	}
	// validate fails -> everything restored
	h.failOn = "caddy validate"
	if _, err := l.Security("", sites.SecurityOp{Op: "waf", Enabled: true}); err == nil {
		t.Fatal("hata beklenir")
	}
	if strings.Contains(h.vhosts["ornek.com.caddy"], wafImport) || h.files[wafSnippet] != "" && l.wafEnabled(context.Background()) {
		t.Fatal("geri alınmadı")
	}
}

func TestMaybeWAFOnNewVhost(t *testing.T) {
	l, h := newSec()
	conf := "yeni.com {\n\tphp_fastcgi unix/x\n}\n"
	if l.maybeWAF(context.Background(), conf, "yeni.com") != conf {
		t.Fatal("filtre kapalıyken değişmemeli")
	}
	h.files[wafSnippet] = "x"
	if !strings.Contains(l.maybeWAF(context.Background(), conf, "yeni.com"), wafImport) {
		t.Fatal("filtre açıkken eklenmeli")
	}
}

func TestMalwareScan(t *testing.T) {
	l, h := newSec()
	h.grep["eval[[:space:]]*"] = "/srv/sites/ornek.com/public/wp-content/themes/t/x.php:12:<?php eval(base64_decode('AAAA'));\n"
	h.grep["_(POST|GET"] = "/srv/sites/ornek.com/public/wp-content/uploads/s.php:1:system($_POST['c']);\n/etc/passwd:3:system($_GET[x])\n"
	h.coreOut = "Warning: File doesn't verify against checksum: wp-includes/version.php\nWarning: File should not exist: wp-includes/evil.php\nError: WordPress installation doesn't verify against checksums.\n"
	h.clam = true
	res, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan"})
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, f := range res.Findings {
		rules = append(rules, f.Rule+":"+f.File)
		if strings.HasPrefix(f.File, "/") {
			t.Fatalf("yol göreli olmalı: %s", f.File)
		}
	}
	got := strings.Join(rules, " ")
	for _, want := range []string{"eval-kodlu:wp-content/themes/t/x.php", "girdiyi-calistirma:wp-content/uploads/s.php", "yuklemelerde-php:wp-content/uploads/2024/x.php", "clamav: Php.Trojan.Agent:wp-content/y.php"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q bulunamadı: %s", want, got)
		}
	}
	if strings.Contains(got, "/etc/passwd") {
		t.Fatalf("site dışındaki yol kabul edildi: %s", got)
	}
	if !res.CoreChecked || len(res.CoreModified) != 2 || res.Clam != "found" {
		t.Fatalf("%+v", res)
	}
	// network failure must not read as "clean"
	h.coreErr, h.coreOut = true, ""
	if res, _ = l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); res.CoreChecked {
		t.Fatal("ağ hatasında çekirdek kontrolü yapılmış sayılmamalı")
	}
	if _, err := l.Security("../etc", sites.SecurityOp{Op: "scan"}); err == nil {
		t.Fatal("geçersiz alan adı")
	}
}

func TestQuarantine(t *testing.T) {
	l, h := newSec()
	for _, bad := range []string{"../../etc/passwd", "/etc/passwd", "a//b", "", "a/../b"} {
		if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "quarantine", Path: bad}); err == nil {
			t.Errorf("%q kabul edildi", bad)
		}
	}
	h.realpath = "/etc/shadow" // a symlink resolved elsewhere
	if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "quarantine", Path: "wp-content/y.php"}); err == nil {
		t.Fatal("sembolik bağlantı reddedilmeli")
	}
	h.realpath = "/srv/sites/ornek.com/public/wp-content/y.php"
	res, err := l.Security("ornek.com", sites.SecurityOp{Op: "quarantine", Path: "wp-content/y.php"})
	if err != nil || len(res.Steps) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if !h.has("mv -- /srv/sites/ornek.com/public/wp-content/y.php /var/backups/bektos/ornek.com/quarantine/") || !h.has("install -d -m 0700 -o root -g root /var/backups/bektos") {
		t.Fatalf("%v", h.cmds)
	}
}

func (s *secHost) Remove(p string) error {
	delete(s.files, p)
	return s.fakeHost.Remove(p)
}
