package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every apt-get run that takes the dpkg lock must wait for it (another dpkg user such as unattended-upgrades is
// common on a fresh server) instead of failing with "Could not get lock", and must not let needrestart restart
// services in the middle of an install. A simulation (`apt-get -s`) takes no lock and is exempt.
func TestAptGetCallsHaveLockTimeout(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, ln := range lines {
			if !strings.Contains(ln, `"apt-get"`) || strings.Contains(ln, `"-s"`) {
				continue
			}
			n++
			call := ln // an argv list may continue on the next line
			if i+1 < len(lines) {
				call += lines[i+1]
			}
			if !strings.Contains(call, "DPkg::Lock::Timeout") {
				t.Errorf("%s:%d: apt-get DPkg::Lock::Timeout olmadan çalışıyor: %s", f, i+1, strings.TrimSpace(ln))
			}
			if !strings.Contains(call, "NEEDRESTART_SUSPEND=1") {
				t.Errorf("%s:%d: NEEDRESTART_SUSPEND=1 yok: %s", f, i+1, strings.TrimSpace(ln))
			}
		}
	}
	if n < 8 {
		t.Fatalf("beklenenden az apt-get çağrısı bulundu (%d): tarama bozuk", n)
	}
}
