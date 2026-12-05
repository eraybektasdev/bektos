package agent

import (
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func TestParseInstMarksSecurity(t *testing.T) {
	out := `Reading package lists...
Inst libc6 [2.39-0ubuntu8.3] (2.39-0ubuntu8.4 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [arm64])
Inst vim [2:9.1.0016] (2:9.1.0017 Ubuntu:24.04/noble-updates [arm64])
Conf libc6 (2.39-0ubuntu8.4 Ubuntu:24.04/noble-security [arm64])
Inst openssl [3.0.13] (3.0.14 Debian-Security:12/stable-security [amd64])`
	p := parseInst(out)
	if len(p) != 3 || !p[0].Security || !p[1].Security || p[2].Security || p[2].Name != "vim" || p[0].Name != "libc6" || p[0].To != "2.39-0ubuntu8.4" {
		t.Fatalf("%+v", p)
	}
	if len(parseInst("Inst x [1] (2 stable [amd64])\nrm -rf")) != 1 {
		t.Fatal("yalnız Inst satırları")
	}
}

func TestPkgNameGuard(t *testing.T) {
	for _, bad := range []string{"-o", "a b", "x;y", "", "../x", "A"} {
		if pkgNameRe.MatchString(bad) {
			t.Errorf("%q kabul edilmemeli", bad)
		}
	}
	if !pkgNameRe.MatchString("libstdc++6") || !pkgNameRe.MatchString("python3.12") {
		t.Error("geçerli ad reddedildi")
	}
}

func TestSysUpdatesRejectsUnknownOp(t *testing.T) {
	if _, err := (&Linux{H: &fakeHost{}}).SysUpdates(sites.UpdOp{Op: "x"}); err == nil {
		t.Fatal("bilinmeyen işlem")
	}
}
