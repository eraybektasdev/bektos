package agent

import (
	"context"
	"os"
	"os/exec"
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
	grepErr  error // grep bu hatayı döndürür (çıktı yine de verilir)
	clamErr  error // clamscan bu hatayı döndürür
	clamOut  *string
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
		if s.grepErr != nil {
			return "", s.grepErr
		}
		for k, v := range s.grep {
			if strings.Contains(c, k) {
				return v, nil
			}
		}
		// gerçek grep: eşleşme yok = çıkış 1 (hata değil, tarama eksik sayılmaz)
		return "", exec.Command("sh", "-c", "exit 1").Run()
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
		if s.clamOut != nil || s.clamErr != nil {
			out := ""
			if s.clamOut != nil {
				out = *s.clamOut
			}
			return out, s.clamErr
		}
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
	if !h.has("mv -n -- /srv/sites/ornek.com/public/wp-content/y.php /var/backups/bektos/ornek.com/quarantine/") || !h.has("install -d -m 0700 -o root -g root /var/backups/bektos") {
		t.Fatalf("%v", h.cmds)
	}
}

func (s *secHost) Remove(p string) error {
	delete(s.files, p)
	return s.fakeHost.Remove(p)
}

// scanProbeHost looks at the agent locks from inside a (slow) grep: the scan runs for minutes on a large site and must
// not hold l.mu then, and a second scan must be refused rather than queued.
type scanProbeHost struct {
	*secHost
	l            *Linux
	probed       bool
	mainFree     bool
	secondScanOK error
}

func (p *scanProbeHost) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if name == "grep" && !p.probed {
		p.probed = true
		if p.l.mu.TryLock() {
			p.mainFree = true
			p.l.mu.Unlock()
		}
		_, p.secondScanOK = p.l.Security("ornek.com", sites.SecurityOp{Op: "scan"})
	}
	return p.secHost.Run(ctx, stdin, name, args...)
}

func TestScanDoesNotHoldAgentLock(t *testing.T) {
	l, h := newSec()
	p := &scanProbeHost{secHost: h, l: l}
	l.H = p
	if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); err != nil {
		t.Fatal(err)
	}
	if !p.probed {
		t.Fatal("grep çalışmadı")
	}
	if !p.mainFree {
		t.Fatal("tarama sürerken genel ajan kilidi (l.mu) tutuluyor: tüm ajan işlemleri bekler")
	}
	if p.secondScanOK == nil {
		t.Fatal("tarama sürerken ikinci tarama reddedilmeli")
	}
	if _, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); err != nil {
		t.Fatalf("tarama bitince kilit serbest kalmalı: %v", err)
	}
}

// AGEN-SAG-2: clamscan/grep hataları ve zaman aşımı yok sayılıp sonuç "temiz" yazılıyordu.
func TestMalwareScanFailuresAreNotClean(t *testing.T) {
	// clamscan çıkış 2 (imza veritabanı yok / G/Ç hatası) ya da öldürüldü (zaman aşımı): temiz değil
	for name, cerr := range map[string]error{"çıkış 2": realExit(t, 2), "öldürüldü/zaman aşımı": errString("signal: killed")} {
		l, h := newSec()
		h.clam, h.clamErr = true, cerr
		empty := ""
		h.clamOut = &empty
		res, err := l.Security("ornek.com", sites.SecurityOp{Op: "scan"})
		if err != nil {
			t.Fatal(err)
		}
		if res.Clam != "error" || !res.Incomplete {
			t.Errorf("%s: Clam=%q Incomplete=%v (error/true beklenir)", name, res.Clam, res.Incomplete)
		}
	}
	// çıkış 1 = virüs bulundu: hata değil
	l, h := newSec()
	h.clam, h.clamErr = true, realExit(t, 1)
	out := "/srv/sites/ornek.com/public/wp-content/y.php: Php.Trojan.Agent FOUND\n"
	h.clamOut = &out
	if res, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); res.Clam != "found" || res.Incomplete {
		t.Errorf("çıkış 1: Clam=%q Incomplete=%v", res.Clam, res.Incomplete)
	}
	// temiz çıkış 0
	l, h = newSec()
	h.clam = true
	empty := ""
	h.clamOut = &empty
	if res, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); res.Clam != "clean" || res.Incomplete {
		t.Errorf("temiz: Clam=%q Incomplete=%v", res.Clam, res.Incomplete)
	}
	// grep: çıkış 1 (eşleşme yok) normal; çıkış 2 ya da zaman aşımı eksik tarama
	l, h = newSec()
	h.grepErr = realExit(t, 1)
	if res, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); res.Incomplete {
		t.Error("grep çıkış 1 (eşleşme yok) eksik tarama sayılmamalı")
	}
	for _, ge := range []error{realExit(t, 2), errString("signal: killed")} {
		l, h = newSec()
		h.grepErr = ge
		if res, _ := l.Security("ornek.com", sites.SecurityOp{Op: "scan"}); !res.Incomplete {
			t.Errorf("grep hatası (%v) eksik tarama sayılmalı", ge)
		}
	}
}
