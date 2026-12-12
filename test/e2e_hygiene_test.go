// Package e2etest: konteyner e2e betiklerinin (test/e2e-*.sh) bakım düzenini denetler. Betikleri KOŞTURMAZ (docker
// gerekir); yalnız yeni betiğin sözdizimi, çıktı dosyası ve koşturucu ile uyumunu korur. Denetim TEST-GAP-DURUM.
package e2etest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// knownOrphanOut: betiği olmayan eski çıktılar. Yeniden üretilemedikleri için KANIT SAYILMAZ (docs/DURUM.md); yeni
// yetim çıktı eklenemez, bu liste yalnız küçülür.
var knownOrphanOut = map[string]bool{"e2e-https.out": true, "e2e-whmcs.out": true, "e2e2.out": true}

func TestE2EScriptsAreSane(t *testing.T) {
	scripts, _ := filepath.Glob("e2e-*.sh")
	if len(scripts) < 40 {
		t.Fatalf("beklenenden az e2e betiği: %d", len(scripts))
	}
	for _, s := range scripts {
		b, err := os.ReadFile(s)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(b), "#!/usr/bin/env bash") && !strings.HasPrefix(string(b), "#!/bin/bash") {
			t.Errorf("%s: shebang yok", s)
		}
		if out, err := exec.Command("bash", "-n", s).CombinedOutput(); err != nil {
			t.Errorf("%s: sözdizimi hatası: %s", s, out)
		}
	}
}

func TestEveryOutHasAScript(t *testing.T) {
	outs, _ := filepath.Glob("e2e*.out")
	for _, o := range outs {
		if knownOrphanOut[o] {
			continue
		}
		if _, err := os.Stat(strings.TrimSuffix(o, ".out") + ".sh"); err != nil {
			t.Errorf("%s: betiği yok (yetim çıktı kanıt sayılmaz; betiği ekleyin ya da dosyayı silin)", o)
		}
	}
	for o := range knownOrphanOut {
		if _, err := os.Stat(o); err != nil {
			t.Errorf("knownOrphanOut'ta artık var olmayan dosya: %s (listeden çıkarın)", o)
		}
	}
}

func TestE2ERunnerExists(t *testing.T) {
	b, err := os.ReadFile("e2e-all.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if out, err := exec.Command("bash", "-n", "e2e-all.sh").CombinedOutput(); err != nil {
		t.Fatalf("e2e-all.sh sözdizimi: %s", out)
	}
	for _, must := range []string{"e2e-*.sh", "wp.localhost", "app.localhost", `grep -q '^FAIL'`, `[ "$fail" -eq 0 ]`, "e2e-extradb"} {
		if !strings.Contains(s, must) {
			t.Errorf("e2e-all.sh %q içermiyor", must)
		}
	}
	// wp.localhost'u silen betik en sona konmalı
	if sh, _ := os.ReadFile("e2e-extradb.sh"); strings.Contains(string(sh), "DELETE") && !strings.Contains(s, `list="$list e2e-extradb"`) {
		t.Error("e2e-extradb en sona konmamış")
	}
}
