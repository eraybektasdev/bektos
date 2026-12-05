package agent

import (
	"testing"

	"github.com/bektos/bektos/internal/sites"
)

func TestMaxChildrenRoundTrip(t *testing.T) {
	conf := "[w1]\nuser = w1\npm = ondemand\npm.max_children = 8\npm.process_idle_timeout = 20s\n"
	if parseMaxChildren(conf) != 8 {
		t.Fatal("okunamadı")
	}
	got := withMaxChildren(conf, 3)
	if parseMaxChildren(got) != 3 || got == conf {
		t.Fatal(got)
	}
	if parseMaxChildren(withMaxChildren("[w]\nuser=w\n", 5)) != 5 {
		t.Fatal("satır yoksa eklenmeli")
	}
}

func TestParseShowInt(t *testing.T) {
	out := "MemoryMax=1073741824\nCPUQuotaPerSecUSec=1s\nIOWeight=100\nX=infinity"
	if parseShowInt(out, "MemoryMax") != 1073741824 || parseShowInt(out, "IOWeight") != 100 || parseShowInt(out, "X") != 0 || parseShowInt(out, "Yok") != 0 {
		t.Fatal("ayrıştırma")
	}
}

func TestValidateLimits(t *testing.T) {
	for _, bad := range []sites.SiteLimits{{MaxChildren: 65}, {MaxChildren: -1}, {MemoryMB: 64}, {CPUPercent: 5}, {IOWeight: 20000}, {DBConnections: 500}} {
		if sites.ValidateLimits(bad) == nil {
			t.Errorf("%+v kabul edilmemeli", bad)
		}
	}
	if sites.ValidateLimits(sites.SiteLimits{MaxChildren: 4, MemoryMB: 512, CPUPercent: 50, IOWeight: 100, DBConnections: 10}) != nil || sites.ValidateLimits(sites.SiteLimits{}) != nil {
		t.Fatal("geçerli değerler reddedildi")
	}
}

func TestParseCPUQuota(t *testing.T) {
	for in, want := range map[string]int{"CPUQuotaPerSecUSec=1s": 100, "CPUQuotaPerSecUSec=500ms": 50, "CPUQuotaPerSecUSec=2.5s": 250, "CPUQuotaPerSecUSec=infinity": 0, "": 0} {
		if got := parseCPUQuota(in); got != want {
			t.Errorf("%q: %d", in, got)
		}
	}
}
